package server

import (
	"fmt"
	"os"
	"syscall"
)

func npcProcessUsage() (float64, uint64) {
	var usage syscall.Rusage
	cpu := -1.0
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) == nil {
		cpu = float64(usage.Utime.Nano()+usage.Stime.Nano()) / 1e9
	}
	var total, resident uint64
	if data, err := os.ReadFile("/proc/self/statm"); err == nil {
		fmt.Sscan(string(data), &total, &resident)
	}
	return cpu, resident * uint64(os.Getpagesize())
}
