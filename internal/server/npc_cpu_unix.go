//go:build linux || darwin

package server

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
)

func npcProcessUsage() (float64, uint64) {
	var r syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
		return -1, 0
	}
	var resident uint64
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile("/proc/self/statm"); err == nil {
			var total uint64
			fmt.Sscan(string(data), &total, &resident)
			resident *= uint64(os.Getpagesize())
		}
	}
	return float64(r.Utime.Nano()+r.Stime.Nano()) / 1e9, resident
}
