//go:build windows

package flock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// transient: Löscht ein anderer Prozess die Sperrdatei gerade, meldet Windows beim Anlegen kurz „Zugriff
// verweigert“ statt „vorhanden“ (Löschen steht noch aus); Virenscanner lösen „wird verwendet“ aus.
func transient(err error) bool {
	const sharingViolation = syscall.Errno(32)
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, sharingViolation)
}

// release löscht die Sperrdatei; hält sie noch jemand kurz offen, mit Wiederholung.
func release(path string) {
	for i := 0; i < 100; i++ {
		if err := os.Remove(path); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// staleAfter: Eine Sperrdatei, die älter ist, stammt von einem abgestürzten Prozess (Einträge dauern ms).
const staleAfter = 2 * time.Minute

// tryLock legt die Sperrdatei exklusiv an (O_EXCL) – ohne zusätzliche Systemschnittstellen.
func tryLock(path string) (func(), bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			if st, e := os.Stat(path); e == nil && time.Since(st.ModTime()) > staleAfter {
				_ = os.Remove(path)
			}
			return nil, false, nil
		}
		return nil, false, err
	}
	fmt.Fprintf(f, "%d\n", os.Getpid())
	f.Close()
	return func() { release(path) }, true, nil
}
