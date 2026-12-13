//go:build darwin || linux

package pool

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultBudgetPercent = 75

// A full build's usage can fluctuate around its quota at the edge of a sample.
// Leave a small margin before starting another job.
const secondSlotBudgetFraction = 0.95

type cpuBudget struct {
	Percent int     `json:"percent"`
	CPUs    float64 `json:"cpus"`
	Group   string  `json:"group"`
}

func (b cpuBudget) valid() bool {
	return b.Percent >= 1 && b.Percent <= 100 && b.CPUs > 0 && b.Group != ""
}

func readBudgetPercent(directory string) (int, error) {
	file, err := openPrivateFile(filepath.Join(directory, "cpu-limit"), os.O_RDONLY)
	if os.IsNotExist(err) {
		return defaultBudgetPercent, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 17))
	if err != nil {
		return 0, err
	}
	if len(data) > 16 {
		return 0, fmt.Errorf("%s must contain a CPU percentage from 1 to 100", file.Name())
	}
	value, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || value < 1 || value > 100 {
		return 0, fmt.Errorf("%s must contain a CPU percentage from 1 to 100", file.Name())
	}
	return value, nil
}

func hasSecondSlotHeadroom(directory string, active reservation) bool {
	if active.Budget == nil {
		cpu := sampleCPUWindow(directory)
		return cpu != nil && *cpu < secondSlotCPU
	}
	usage := measureBudgetUsage(directory, active)
	return usage != nil && *usage < active.Budget.CPUs*secondSlotBudgetFraction
}

// A window belongs to a specific active job so a newly started job cannot
// inherit an idle sample from a previous occupant of the slot.
func sampleBudgetUsage(directory string, active reservation) *float64 {
	now := time.Now()
	path := filepath.Join(directory, "budget-window.json")
	window := readBudgetWindow(path, active)
	if len(window.Samples) == 0 || now.Sub(window.Samples[len(window.Samples)-1].At) >= cpuSamplePeriod {
		used, err := budgetUsageMicros(active)
		if err != nil {
			return nil
		}
		window.add(cpuSample{At: now, cpuTicks: cpuTicks{Total: used}})
		if err := atomicJSON(directory, path, window); err != nil {
			return nil
		}
	}
	return budgetUsage(window, now)
}

func readBudgetWindow(path string, active reservation) cpuWindow {
	identity := active.BootID + "/" + active.Task.ID
	var window cpuWindow
	if err := readJSON(path, &window); err != nil || window.BootID != identity {
		return cpuWindow{BootID: identity}
	}
	return window
}

func budgetUsage(window cpuWindow, now time.Time) *float64 {
	first, last, ok := window.bounds(now)
	if !ok || last.Total < first.Total {
		return nil
	}
	usage := float64(last.Total-first.Total) / float64(last.At.Sub(first.At).Microseconds())
	return &usage
}
