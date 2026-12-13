//go:build !cgo

package pool

import "errors"

func hostCPUTicks() (cpuTicks, error) {
	return cpuTicks{}, errors.New("Mach CPU counters require cgo")
}
