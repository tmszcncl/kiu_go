//go:build darwin || linux

package pool

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAdaptiveSlotAdmission(t *testing.T) {
	dir := privateTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "adaptive"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	root := t.TempDir()
	a := filepath.Join(root, "a")
	linked := filepath.Join(root, "a-linked")
	gitDir := filepath.Join(a, ".git", "worktrees", "a-linked")
	for _, path := range []string{linked, gitDir} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: "+gitDir+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0600); err != nil {
		t.Fatal(err)
	}

	register := func(name, cwd string) *Registration {
		t.Helper()
		r, err := Register(ctx, dir, name, "sleep", cwd, os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		})
		return r
	}
	acquire := func(r *Registration, want int) *Lease {
		t.Helper()
		l, err := tryAcquire(ctx, dir, r.Task.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if l != nil {
			t.Cleanup(l.Close)
		}
		if want < 0 {
			if l != nil {
				t.Fatalf("admitted %s unexpectedly", r.Task.Name)
			}
		} else if l == nil || l.slot != poolSlots[want] {
			t.Fatalf("expected slot %d for %s, got %v", want, r.Task.Name, l)
		}
		return l
	}
	reserve := func(l *Lease, r *Registration) func() {
		t.Helper()
		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stop := func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		t.Cleanup(stop)
		if err := l.ReserveTask(cmd.Process.Pid, r); err != nil {
			t.Fatal(err)
		}
		var record reservation
		path := filepath.Join(dir, l.slot.reservation)
		if err := readJSON(path, &record); err != nil {
			t.Fatal(err)
		}
		started := time.Now().Add(-time.Minute)
		record.Task.StartedAt = &started
		if err := atomicJSON(dir, path, record); err != nil {
			t.Fatal(err)
		}
		return stop
	}
	cpu := func(idle uint64) {
		t.Helper()
		boot, err := bootID()
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		window := cpuWindow{BootID: boot, Samples: []cpuSample{
			{At: now.Add(-30 * time.Second), cpuTicks: cpuTicks{Total: 100}},
			{At: now, cpuTicks: cpuTicks{Total: 200, Idle: idle}},
		}}
		if err := atomicJSON(dir, filepath.Join(dir, "cpu-window.json"), window); err != nil {
			t.Fatal(err)
		}
	}
	a1 := register("a1", a)
	l1 := acquire(a1, 0)
	a2 := register("a2", linked)
	if a1.Task.Project != a2.Task.Project {
		t.Fatalf("linked worktree has different project: %q != %q", a1.Task.Project, a2.Task.Project)
	}
	b := register("b", filepath.Join(root, "b"))
	cpu(90)
	acquire(b, -1) // First slot still starting.
	stopA := reserve(l1, a1)

	cpu(20)
	acquire(b, -1)
	cpu(90)
	acquire(a2, -1)
	l2 := acquire(b, 1)
	stopB := reserve(l2, b)
	status, err := ReadStatus(ctx, dir)
	if err != nil || status.RunningCount != 2 || status.Capacity != 2 ||
		status.WaitingCount != 1 || status.Waiting[0].ID != a2.Task.ID {
		t.Fatalf("unexpected status: %+v, %v", status, err)
	}

	// A supervisor crash frees its lock, but its process group still counts.
	l1.Close()
	acquire(a2, -1)
	stopA()
	cpu(90)
	acquire(a2, 0)
	stopB()
}

func TestCPUWindowRequiresFreshContinuousSamples(t *testing.T) {
	start := time.Now()
	var window cpuWindow
	for i := 0; i <= 30; i++ {
		window.add(cpuSample{
			At:       start.Add(time.Duration(i) * time.Second),
			cpuTicks: cpuTicks{Total: uint64(i * 100), Idle: uint64(i * 90)},
		})
	}
	now := start.Add(30 * time.Second)
	if value := window.usage(now); value == nil || *value != 10 {
		t.Fatalf("CPU = %v, want 10%%", value)
	}
	if window.usage(now.Add(4*time.Second)) != nil {
		t.Fatal("accepted stale CPU data")
	}
	window.add(cpuSample{At: now.Add(5 * time.Second), cpuTicks: cpuTicks{Total: 3500, Idle: 3150}})
	if window.usage(now.Add(5*time.Second)) != nil {
		t.Fatal("accepted CPU data after a sampling gap")
	}
}
