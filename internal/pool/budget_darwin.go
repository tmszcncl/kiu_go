package pool

import (
	"errors"
	"runtime"
)

const usesCPUThrottle = true

func limitWorker(directory string, pid int, taskID string, active *cpuBudget) (*cpuBudget, error) {
	if active != nil {
		return active, nil
	}
	percent, err := readBudgetPercent(directory)
	if err != nil {
		return nil, err
	}
	return &cpuBudget{Percent: percent, CPUs: float64(runtime.NumCPU()) * float64(percent) / 100, Group: taskID}, nil
}

func budgetUsageMicros(active reservation) (uint64, error) {
	return 0, errors.New("cgroup counters are unavailable on macOS")
}

func measureBudgetUsage(directory string, active reservation) *float64 {
	// Total host use is a conservative upper bound for the running job.
	percent := sampleCPUWindow(directory)
	if percent == nil {
		return nil
	}
	usage := active.Budget.CPUs * *percent / float64(active.Budget.Percent)
	return &usage
}
