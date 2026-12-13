//go:build darwin || linux

package pool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

const startupGrace = 10 * time.Second

type slotPaths struct {
	lock, reservation string
}

var poolSlots = [...]slotPaths{
	{"slot.lock", "active.json"},
	{"slot-2.lock", "active-2.json"},
}

type slotState struct {
	slotPaths
	locked bool
	live   bool
	record reservation
}

func (s slotState) occupied() bool { return s.locked || s.live }

func adaptiveEnabled(directory string) (bool, error) {
	file, err := openPrivateFile(filepath.Join(directory, "adaptive"), syscall.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	file.Close()
	return true, nil
}

func trySlotLock(directory string, slot slotPaths) (*os.File, error) {
	file, err := openPrivateFile(filepath.Join(directory, slot.lock), syscall.O_CREAT|syscall.O_RDWR)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return file, nil
	}
	file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
		return nil, nil
	}
	return nil, err
}

// readSlots requires state.lock. A lock with no live reservation represents a
// startup or cleanup transition. Admission waits until the project is known.
func readSlots(directory string) ([2]slotState, error) {
	var slots [2]slotState
	for i, paths := range poolSlots {
		slot := &slots[i]
		slot.slotPaths = paths
		file, err := trySlotLock(directory, paths)
		if err != nil {
			return slots, err
		}
		slot.locked = file == nil
		if file != nil {
			file.Close()
		}
		path := filepath.Join(directory, paths.reservation)
		err = readJSON(path, &slot.record)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = validateReservation(slot.record)
		}
		if err != nil {
			return slots, fmt.Errorf("check %s: %w", path, err)
		}
		boot, err := bootID()
		if err != nil {
			return slots, err
		}
		if boot == slot.record.BootID {
			slot.live, err = GroupAlive(slot.record.PGID)
			if err != nil {
				return slots, err
			}
		}
	}
	return slots, nil
}

func tryAcquire(ctx context.Context, directory, id string, limited bool) (*Lease, error) {
	lock, err := lockState(ctx, directory)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	slots, err := readSlots(directory)
	if err != nil {
		return nil, err
	}
	free := -1
	busyProject := ""
	var startedAt *time.Time
	var active reservation
	activeIDs := make(map[string]bool)
	for i, slot := range slots {
		if !slot.occupied() {
			if free == -1 {
				free = i
			}
			continue
		}
		if !slot.live || slot.record.Task == nil || id == "" {
			return nil, nil
		}
		busyProject = taskProject(*slot.record.Task)
		active = slot.record
		startedAt = slot.record.Task.StartedAt
		activeIDs[slot.record.Task.ID] = true
	}
	if free == -1 {
		return nil, nil
	}
	var rotation []string
	if id != "" {
		if busyProject != "" && limited && active.Budget == nil {
			return nil, nil
		}
		if busyProject != "" && active.Budget == nil {
			enabled, err := adaptiveEnabled(directory)
			if err != nil || !enabled {
				return nil, err
			}
		}
		waiting, err := readWaiting(directory, activeIDs)
		if err != nil {
			return nil, err
		}
		if busyProject != "" && slices.ContainsFunc(waiting, func(t Task) bool { return !t.AdaptiveScheduler }) {
			return nil, nil
		}
		queue, err := readProjectQueue(directory, waiting)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(queue.projects, func(project string) bool { return project != busyProject })
		if i == -1 {
			return nil, nil
		}
		if busyProject != "" {
			if time.Since(*startedAt) < startupGrace || !hasSecondSlotHeadroom(directory, active) {
				return nil, nil
			}
		}
		project := queue.projects[i]
		if queue.tasks[project][0].ID != id {
			return nil, nil
		}
		rotation = append(slices.Delete(queue.projects, i, i+1), project)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slot := slots[free]
	file, err := trySlotLock(directory, slot.slotPaths)
	if err != nil || file == nil {
		return nil, err
	}
	if slot.record.PGID != 0 {
		path := filepath.Join(directory, slot.reservation)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			file.Close()
			return nil, err
		}
	}
	return &Lease{file: file, directory: directory, slot: slot.slotPaths, rotation: rotation, budget: active.Budget}, nil
}
