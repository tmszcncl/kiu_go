//go:build darwin || linux

package pool

import (
	"path/filepath"
	"time"
)

const (
	cpuWindowLength = 30 * time.Second
	cpuSamplePeriod = time.Second
	cpuMaxSampleGap = 3 * time.Second
	secondSlotCPU   = 50
)

type cpuTicks struct {
	Total uint64
	Idle  uint64
}

type cpuSample struct {
	At time.Time
	cpuTicks
}

type cpuWindow struct {
	BootID  string
	Samples []cpuSample
}

func readCPUWindow(directory string) cpuWindow {
	var window cpuWindow
	if err := readJSON(filepath.Join(directory, "cpu-window.json"), &window); err != nil {
		return cpuWindow{}
	}
	boot, err := bootID()
	if err != nil || boot != window.BootID {
		return cpuWindow{BootID: boot}
	}
	return window
}

func (w cpuWindow) usage(now time.Time) *float64 {
	first, last, ok := w.bounds(now)
	if !ok || last.Total <= first.Total || last.Idle < first.Idle {
		return nil
	}
	total, idle := last.Total-first.Total, last.Idle-first.Idle
	if idle > total {
		return nil
	}
	usage := 100 * float64(total-idle) / float64(total)
	return &usage
}

func (w cpuWindow) bounds(now time.Time) (first, last cpuSample, ok bool) {
	if len(w.Samples) < 2 {
		return first, last, false
	}
	first, last = w.Samples[0], w.Samples[len(w.Samples)-1]
	age := now.Sub(last.At)
	return first, last, age >= 0 && age <= cpuMaxSampleGap && last.At.Sub(first.At) >= cpuWindowLength
}

// Waiters share a bounded sample window under state.lock. Status only reads it.
func sampleCPUWindow(directory string) *float64 {
	now := time.Now()
	window := readCPUWindow(directory)
	if window.BootID == "" {
		boot, err := bootID()
		if err != nil {
			return nil
		}
		window.BootID = boot
	}
	if len(window.Samples) != 0 {
		last := window.Samples[len(window.Samples)-1]
		age := now.Sub(last.At)
		if age >= 0 && age < cpuSamplePeriod {
			return window.usage(now)
		}
	}
	ticks, err := hostCPUTicks()
	if err != nil {
		return nil
	}
	window.add(cpuSample{At: now, cpuTicks: ticks})
	if err := atomicJSON(directory, filepath.Join(directory, "cpu-window.json"), window); err != nil {
		return nil
	}
	return window.usage(now)
}

func (w *cpuWindow) add(sample cpuSample) {
	if len(w.Samples) != 0 {
		last := w.Samples[len(w.Samples)-1]
		gap := sample.At.Sub(last.At)
		if gap <= 0 || gap > cpuMaxSampleGap || sample.Total < last.Total || sample.Idle < last.Idle {
			w.Samples = nil
		}
	}
	w.Samples = append(w.Samples, sample)
	for len(w.Samples) > 1 && sample.At.Sub(w.Samples[1].At) >= cpuWindowLength {
		w.Samples = w.Samples[1:]
	}
}
