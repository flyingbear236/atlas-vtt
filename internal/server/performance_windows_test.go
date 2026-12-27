package server

import (
	"syscall"
	"time"
	"unsafe"
)

// Some Windows guests round time.Now to a whole scheduler tick, which
// makes most individual NPC event batches indistinguishable from zero.
func init() {
	profileClock = func() func() time.Duration {
		k := syscall.NewLazyDLL("kernel32.dll")
		counter := k.NewProc("QueryPerformanceCounter")
		var hz int64
		k.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&hz)))
		read := func() int64 { var n int64; counter.Call(uintptr(unsafe.Pointer(&n))); return n }
		origin := read()
		return func() time.Duration { return time.Duration(float64(read()-origin) * 1e9 / float64(hz)) }
	}
}
