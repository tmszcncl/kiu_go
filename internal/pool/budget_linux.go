package pool

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const cgroupRoot = "/sys/fs/cgroup"
const usesCPUThrottle = false

func measureBudgetUsage(directory string, active reservation) *float64 {
	return sampleBudgetUsage(directory, active)
}

func limitWorker(directory string, pid int, taskID string, active *cpuBudget) (*cpuBudget, error) {
	var slice string
	var auxiliary []string
	if active == nil {
		percent, err := readBudgetPercent(directory)
		if err != nil {
			return nil, err
		}
		capacity, err := availableLinuxCPUs()
		if err != nil {
			return nil, err
		}
		// systemd expresses CPU quota in microseconds per second of wall time.
		quota := uint64(math.Floor(capacity * float64(percent) * 10000))
		slice = "kiu" + taskID + ".slice"
		auxiliary = []string{"1", slice, "2", "CPUQuotaPerSecUSec", "t", strconv.FormatUint(quota, 10),
			"StopWhenUnneeded", "b", "true"}
		active = &cpuBudget{Percent: percent, CPUs: float64(quota) / 1e6}
	} else {
		slice = filepath.Base(active.Group)
		auxiliary = []string{"0"}
	}
	scope := "kiu" + taskID + ".scope"
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	args := []string{"--user", "call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1",
		"org.freedesktop.systemd1.Manager", "StartTransientUnit", "ssa(sv)a(sa(sv))",
		scope, "fail", "2", "PIDs", "au", "1", strconv.Itoa(pid), "Slice", "s", slice}
	if output, err := exec.CommandContext(ctx, "busctl", append(args, auxiliary...)...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("start CPU-limited systemd scope: %w: %s", err, strings.TrimSpace(string(output)))
	}
	// The D-Bus call queues the start job. Wait for actual membership and
	// verify enforcement before releasing the process gate.
	for {
		group, err := linuxCgroup(pid)
		if err != nil {
			return nil, err
		}
		parent := filepath.Dir(group)
		if filepath.Base(group) == scope && filepath.Base(parent) == slice {
			quota, err := linuxCPUQuota(parent)
			if err == nil && quota > 0 && quota <= active.CPUs+0.00001 {
				return &cpuBudget{Percent: active.Percent, CPUs: quota, Group: parent}, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("could not verify CPU quota for %s in %s", scope, slice)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func linuxCgroup(pid int) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if group, ok := strings.CutPrefix(line, "0::"); ok && filepath.IsAbs(group) {
			return filepath.Join(cgroupRoot, filepath.Clean(group)), nil
		}
	}
	return "", fmt.Errorf("cgroup v2 is unavailable for process %d", pid)
}

func availableLinuxCPUs() (float64, error) {
	capacity := float64(runtime.NumCPU())
	group, err := linuxCgroup(os.Getpid())
	if err != nil {
		return 0, err
	}
	for dir := group; dir != cgroupRoot; dir = filepath.Dir(dir) {
		quota, err := linuxCPUQuota(dir)
		if err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		if quota > 0 {
			capacity = min(capacity, quota)
		}
	}
	return capacity, nil
}

// linuxCPUQuota returns zero when cpu.max explicitly specifies no limit.
func linuxCPUQuota(group string) (float64, error) {
	data, err := os.ReadFile(filepath.Join(group, "cpu.max"))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 {
		return 0, fmt.Errorf("invalid cpu.max in %s", group)
	}
	if fields[0] == "max" {
		return 0, nil
	}
	quota, quotaErr := strconv.ParseUint(fields[0], 10, 64)
	period, periodErr := strconv.ParseUint(fields[1], 10, 64)
	if quotaErr != nil || periodErr != nil || quota == 0 || period == 0 {
		return 0, fmt.Errorf("invalid cpu.max in %s", group)
	}
	return float64(quota) / float64(period), nil
}

func budgetUsageMicros(active reservation) (uint64, error) {
	path := filepath.Join(active.Budget.Group, "cpu.stat")
	if !strings.HasPrefix(path, cgroupRoot+"/") {
		return 0, fmt.Errorf("invalid CPU statistics path %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "usage_usec "); ok {
			return strconv.ParseUint(value, 10, 64)
		}
	}
	return 0, fmt.Errorf("missing usage_usec in %s", path)
}
