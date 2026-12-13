//go:build darwin || linux

package process

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const throttlePeriod = 200 * time.Millisecond

type cpuThrottle struct {
	control *os.File
	process *os.Process
	done    chan error
	pgid    int
}

func startCPUThrottle(executable string, pgid, percent int) (*cpuThrottle, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer read.Close()
	cmd := exec.Command(executable, internalMode, "cpu-throttle", strconv.Itoa(pgid), strconv.Itoa(percent))
	cmd.ExtraFiles = []*os.File{read}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		write.Close()
		return nil, err
	}
	throttle := &cpuThrottle{control: write, process: cmd.Process, done: make(chan error, 1), pgid: pgid}
	go func() { throttle.done <- cmd.Wait() }()
	return throttle, nil
}

func (t *cpuThrottle) stop() {
	_, _ = t.control.Write([]byte{1})
	t.control.Close()
	select {
	case err := <-t.done:
		if err != nil {
			_ = syscall.Kill(-t.pgid, syscall.SIGCONT)
		}
	case <-time.After(time.Second):
		_ = t.process.Kill()
		_ = syscall.Kill(-t.pgid, syscall.SIGCONT)
	}
}

// The helper keeps protecting an orphaned job until its process group exits.
// Workers in the same queue use a common wall-clock phase and percentage.
func runCPUThrottle(control *os.File, args []string) int {
	if len(args) != 2 {
		return 2
	}
	pgid, pidErr := strconv.Atoi(args[0])
	percent, percentErr := strconv.Atoi(args[1])
	if pidErr != nil || percentErr != nil || pgid <= 1 || pgid == syscall.Getpgrp() || percent < 1 || percent > 100 {
		return 2
	}
	done := make(chan struct{})
	go func() {
		var token [1]byte
		if _, err := io.ReadFull(control, token[:]); err == nil && token[0] == 1 {
			close(done)
		}
	}()
	stopped := false
	defer func() {
		if stopped {
			_ = syscall.Kill(-pgid, syscall.SIGCONT)
		}
	}()
	for {
		running, delay := throttlePhase(time.Now(), percent)
		if stopped == running {
			signal := syscall.SIGSTOP
			if running {
				signal = syscall.SIGCONT
			}
			if err := syscall.Kill(-pgid, signal); err != nil {
				if errors.Is(err, syscall.ESRCH) {
					stopped = false
					return 0
				}
				return 1
			}
			stopped = !running
		}
		timer := time.NewTimer(delay)
		select {
		case <-done:
			timer.Stop()
			return 0
		case <-timer.C:
		}
	}
}

func throttlePhase(now time.Time, percent int) (bool, time.Duration) {
	phase := time.Duration(now.UnixNano() % int64(throttlePeriod))
	active := throttlePeriod * time.Duration(percent) / 100
	if phase < active {
		return true, active - phase
	}
	return false, throttlePeriod - phase
}
