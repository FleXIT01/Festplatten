package app

import (
	"runtime"
	"syscall"
)

// stayAwake verhindert Energiesparmodus/Ruhezustand, solange ein langer Auftrag läuft (Windows:
// SetThreadExecutionState gilt je Thread – deshalb ein eigener, festgehaltener Thread).
func stayAwake(why string) func() {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	if proc.Find() != nil {
		return func() {}
	}
	const esContinuous, esSystemRequired, esAwaymode = 0x80000000, 0x00000001, 0x00000040
	done := make(chan struct{})
	ok := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		proc.Call(uintptr(esContinuous | esSystemRequired))
		close(ok)
		<-done
		proc.Call(uintptr(esContinuous))
	}()
	<-ok
	return func() { close(done) }
}
