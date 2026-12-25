// Package atomicfile speichert Dateien ganz oder gar nicht: Einstellungen, Schlüssel, Zertifikate, Zwischenstände.
package atomicfile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Write ersetzt path durch b. Nach einem Fehler oder Stromausfall steht dort der alte oder der neue Inhalt, nie ein
// halber; nach der Rückkehr liegt er sicher auf dem Datenträger. Eine vorhandene Datei behält ihre Rechte, eine
// Verknüpfung bleibt eine.
func Write(path string, b []byte, perm os.FileMode) error {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	old, err := os.Stat(path)
	if err == nil && !old.Mode().IsRegular() { // Gerät, Pipe
		return os.WriteFile(path, b, perm)
	}
	r := make([]byte, 4)
	if _, err := rand.Read(r); err != nil {
		return err
	}
	tmp := path + ".tmp" + hex.EncodeToString(r)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil && old != nil {
		err = os.Chmod(tmp, old.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync() // unter Windows nicht möglich, dort genügt das Umbenennen
		d.Close()
	}
	return nil
}

// Create lässt write eine große Datei neben path anlegen und benennt sie erst um, wenn alles geklappt hat. Bei einem
// Fehler oder Abbruch bleibt nichts Halbes liegen, und eine vorhandene Datei gleichen Namens bleibt unberührt.
func Create(path string, write func(tmp string) error) error {
	tmp := path + ".fpt-neu"
	_ = os.Remove(tmp)
	err := write(tmp)
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// rename wartet unter Windows kurz, falls ein Virenscanner die Datei gerade offen hat.
func rename(from, to string) error {
	err := os.Rename(from, to)
	for i := 0; i < 10 && runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission); i++ {
		time.Sleep(30 * time.Millisecond)
		err = os.Rename(from, to)
	}
	return err
}
