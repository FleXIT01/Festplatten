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
		return Named(err, tmp, path)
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
		return Named(err, tmp, path)
	}
	syncDir(path)
	return nil
}

// WriteNew speichert b als neue Datei: ganz oder gar nicht, und nie über eine vorhandene. Gibt es path schon, ist
// der Fehler os.ErrExist.
func WriteNew(path string, b []byte, perm os.FileMode) error {
	r := make([]byte, 4)
	if _, err := rand.Read(r); err != nil {
		return err
	}
	tmp := path + ".tmp" + hex.EncodeToString(r)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return Named(err, tmp, path)
	}
	defer os.Remove(tmp)
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = place(tmp, path)
	}
	if err != nil {
		return Named(err, tmp, path)
	}
	syncDir(path)
	return nil
}

// link: in Tests ersetzbar.
var link = os.Link

// place gibt tmp den Namen path, falls der noch frei ist. Eine feste Verknüpfung kann das in einem Schritt; auf
// FAT, exFAT und manchen Netzlaufwerken gibt es keine, dort wird zuerst nachgesehen und dann umbenannt.
func place(tmp, path string) error {
	err := link(tmp, path)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return &os.PathError{Op: "create", Path: path, Err: os.ErrExist}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return rename(tmp, path)
}

// syncDir sichert den neuen Namen; unter Windows nicht möglich, dort genügt das Umbenennen.
func syncDir(path string) {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// Create lässt write eine große Datei neben path anlegen und benennt sie erst um, wenn alles geklappt hat und sie
// auf dem Datenträger liegt. Bei einem Fehler oder Abbruch bleibt nichts Halbes liegen, und eine vorhandene Datei
// gleichen Namens bleibt unberührt.
func Create(path string, write func(tmp string) error) error {
	tmp := path + ".fpt-neu"
	if len(filepath.Base(tmp)) > 200 { // sonst wäre der Name für das Dateisystem zu lang
		tmp = Temp(filepath.Dir(path))
	}
	_ = os.Remove(tmp)
	err := write(tmp)
	if err == nil {
		err = Finish(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return Named(err, tmp, path)
	}
	return nil
}

// Finish gibt einer fertig geschriebenen, geschlossenen Datei ihren Namen: erst auf den Datenträger, dann umbenennen.
func Finish(tmp, path string) error {
	err := flush(tmp)
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		return Named(err, tmp, path)
	}
	syncDir(path)
	return nil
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
