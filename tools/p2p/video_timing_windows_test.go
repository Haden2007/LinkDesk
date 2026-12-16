package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows Go runtime can report identical timestamps for hundreds of
// microseconds. Use QPC only for observation; the scheduler under test still
// sees exactly the clock used by the installed version.
func init() {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	counter := kernel.NewProc("QueryPerformanceCounter")
	frequency := kernel.NewProc("QueryPerformanceFrequency")
	var hz int64
	if ok, _, _ := frequency.Call(uintptr(unsafe.Pointer(&hz))); ok == 0 || hz <= 0 {
		return
	}
	origin := time.Now()
	read := func() int64 {
		var n int64
		if ok, _, _ := counter.Call(uintptr(unsafe.Pointer(&n))); ok == 0 {
			panic("QueryPerformanceCounter failed")
		}
		return n
	}
	start := read()
	traceTime = func() time.Time {
		ticks := read() - start
		return origin.Add(time.Duration(ticks/hz)*time.Second + time.Duration(ticks%hz)*time.Second/time.Duration(hz))
	}
}
