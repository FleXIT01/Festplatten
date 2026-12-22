//go:build !windows

package flock

import (
	"os"
	"syscall"
)

// tryLock nutzt flock: Das Betriebssystem gibt die Sperre auch frei, wenn der Prozess abstürzt.
func tryLock(path string) (func(), bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if err == syscall.EWOULDBLOCK {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, true, nil
}

// transient: Unter Unix gibt es keine vorübergehenden Fehler beim Öffnen der Sperrdatei.
func transient(error) bool { return false }
