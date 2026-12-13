package process

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCPUThrottleResumesOnStopAndSurvivesSupervisorEOF(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, controlled := range []bool{true, false} {
		t.Run(fmt.Sprint(controlled), func(t *testing.T) {
			job := exec.Command("sleep", "30")
			job.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := job.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = job.Process.Kill()
				_ = job.Wait()
			}()
			throttle, err := startCPUThrottle(exe, job.Process.Pid, 30)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				throttle.control.Close()
				_ = throttle.process.Kill()
			})
			statePath := fmt.Sprintf("/proc/%d/status", job.Process.Pid)
			waitState := func(stopped bool) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					data, err := os.ReadFile(statePath)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(data), "State:\tT") == stopped {
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Fatalf("job did not reach stopped=%v", stopped)
			}
			waitState(true)
			if controlled {
				throttle.stop()
				waitState(false)
				return
			}
			throttle.control.Close()
			waitState(false)
			waitState(true)
			if err := job.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = job.Wait()
			select {
			case err := <-throttle.done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("throttle survived the job")
			}
		})
	}
}
