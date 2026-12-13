//go:build darwin || linux

package pool

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBudgetAdmissionUsesCurrentQueueHeadroom(t *testing.T) {
	dir := privateTempDir(t)
	active := reservation{
		BootID: "boot", Task: &Task{ID: "first"},
		Budget: &cpuBudget{Percent: 75, CPUs: 6, Group: "test"},
	}
	path := filepath.Join(dir, "budget-window.json")
	now := time.Now()
	writeWindow := func(jobID string, cpuSeconds uint64) {
		t.Helper()
		window := cpuWindow{BootID: "boot/" + jobID, Samples: []cpuSample{
			{At: now.Add(-30 * time.Second), cpuTicks: cpuTicks{Total: 10}},
			{At: now, cpuTicks: cpuTicks{Total: 10 + cpuSeconds*1_000_000}},
		}}
		if err := atomicJSON(dir, path, window); err != nil {
			t.Fatal(err)
		}
	}
	writeWindow("first", 180) // Six busy CPUs out of six.
	if hasSecondSlotHeadroom(dir, active) {
		t.Fatal("admitted a second job while the queue was at its limit")
	}
	writeWindow("first", 96) // 40% of an eight-thread machine.
	if !hasSecondSlotHeadroom(dir, active) {
		t.Fatal("blocked a second job despite idle capacity in the queue")
	}
	writeWindow("previous", 0)
	if window := readBudgetWindow(path, active); len(window.Samples) != 0 {
		t.Fatal("reused measurements from a different job")
	}
}
