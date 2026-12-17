package server

import "syscall"

func init() {
	npcProcessCPU = func() float64 {
		handle, err := syscall.GetCurrentProcess()
		var creation, exit, kernel, user syscall.Filetime
		if err != nil || syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user) != nil {
			return -1
		}
		ticks := func(t syscall.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
		return float64(ticks(kernel)+ticks(user)) / 1e7
	}
}
