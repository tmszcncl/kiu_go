//go:build darwin || linux

package pool

import (
	"errors"
	"os"
	"path/filepath"
)

func projectDirectory(cwd string) string {
	for directory := cwd; ; directory = filepath.Dir(directory) {
		// Git uses a directory in ordinary checkouts and a file in worktrees
		// and submodules.
		if info, err := os.Stat(filepath.Join(directory, ".git")); err == nil &&
			(info.IsDir() || info.Mode().IsRegular()) {
			return directory
		}
		if filepath.Dir(directory) == directory {
			return cwd
		}
	}
}

type projectQueue struct {
	projects []string
	tasks    map[string][]Task
}

func readProjectQueue(directory string, waiting []Task) (projectQueue, error) {
	queue := projectQueue{tasks: make(map[string][]Task)}
	if len(waiting) == 0 {
		return queue, nil
	}

	var rotation []string
	err := readLimitedJSON(filepath.Join(directory, "rotation.json"), &rotation, 8<<20)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return queue, err
	}

	var arrivals []string
	for _, task := range waiting {
		project := task.Project
		if project == "" {
			project = projectDirectory(task.Cwd)
		}
		if len(queue.tasks[project]) == 0 {
			arrivals = append(arrivals, project)
		}
		queue.tasks[project] = append(queue.tasks[project], task)
	}

	last := ""
	if len(rotation) != 0 {
		last = rotation[len(rotation)-1]
		rotation = rotation[:len(rotation)-1]
	}
	seen := make(map[string]bool)
	for _, project := range rotation {
		if len(queue.tasks[project]) != 0 && !seen[project] && project != last {
			queue.projects = append(queue.projects, project)
			seen[project] = true
		}
	}
	// Keep projects already waiting ahead of new arrivals. A new project
	// still gets a turn before the most recently served project repeats.
	for _, project := range arrivals {
		if !seen[project] && project != last {
			queue.projects = append(queue.projects, project)
		}
	}
	if len(queue.tasks[last]) != 0 {
		queue.projects = append(queue.projects, last)
	}
	return queue, nil
}

func (q *projectQueue) next() Task {
	project := q.projects[0]
	task := q.tasks[project][0]
	q.tasks[project] = q.tasks[project][1:]
	q.projects = q.projects[1:]
	if len(q.tasks[project]) != 0 {
		q.projects = append(q.projects, project)
	}
	return task
}

// admitTask requires both the slot lock and state.lock.
func admitTask(directory, id string) ([]string, error) {
	waiting, err := readWaiting(directory, "")
	if err != nil {
		return nil, err
	}
	queue, err := readProjectQueue(directory, waiting)
	if err != nil {
		return nil, err
	}
	if len(queue.projects) == 0 {
		return nil, errors.New("no waiting tasks at admission")
	}
	project := queue.projects[0]
	if queue.tasks[project][0].ID != id {
		return nil, nil
	}
	return append(queue.projects[1:], project), nil
}
