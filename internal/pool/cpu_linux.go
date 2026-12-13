package pool

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

func hostCPUTicks() (cpuTicks, error) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTicks{}, err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return cpuTicks{}, errors.New("invalid aggregate CPU counters")
	}

	// Guest time is already counted in user and nice. Keep I/O wait on
	// the busy side so a disk-bound host does not look fully idle.
	var ticks cpuTicks
	for i, field := range fields[1:9] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuTicks{}, err
		}
		ticks.Total += value
		if i == 3 {
			ticks.Idle = value
		}
	}
	return ticks, nil
}
