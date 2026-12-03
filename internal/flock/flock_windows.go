//go:build windows

package flock

import (
	"fmt"
	"os"
	"time"
)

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
	return func() { _ = os.Remove(path) }, true, nil
}
