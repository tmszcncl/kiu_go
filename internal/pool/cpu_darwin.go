//go:build cgo

package pool

/*
#include <mach/mach.h>
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func hostCPUTicks() (cpuTicks, error) {
	host := C.mach_host_self()
	defer C.mach_port_deallocate(C.mach_task_self_, host)
	var load C.host_cpu_load_info_data_t
	count := C.mach_msg_type_number_t(C.HOST_CPU_LOAD_INFO_COUNT)
	if status := C.host_statistics(host, C.HOST_CPU_LOAD_INFO, C.host_info_t(unsafe.Pointer(&load)), &count); status != C.KERN_SUCCESS {
		return cpuTicks{}, fmt.Errorf("read Mach CPU counters: %d", status)
	}
	var ticks cpuTicks
	for _, value := range load.cpu_ticks {
		ticks.Total += uint64(value)
	}
	ticks.Idle = uint64(load.cpu_ticks[C.CPU_STATE_IDLE])
	return ticks, nil
}
