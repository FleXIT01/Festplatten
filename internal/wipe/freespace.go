package wipe

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// ErrFreeSpaceStopped: WipeFreeSpace wurde angehalten; ein Teil des freien Platzes ist nicht überschrieben.
var ErrFreeSpaceStopped = errors.New("abgebrochen – der freie Speicher ist nicht vollständig überschrieben")

// WipeFreeSpace füllt den freien Speicher eines Dateisystems mit Daten
// (Nullen oder Zufall) und löscht die Füllung anschließend wieder.
// Überschreibt damit Reste bereits gelöschter Dateien (wie BCWipe/cipher /w).
//
// ext4 und XFS halten einen Teil des freien Platzes zurück, auch vor root – dort blieben Altdaten
// stehen. Bei ext4 füllt fpt mit root-Rechten am Schluss auch diese Reserve. reserved: Platz, der
// unerreichbar blieb (soweit das Dateisystem ihn meldet).
//
// Erfolg heißt: Das Dateisystem war in jedem Durchgang wirklich voll. Endet das Füllen aus einem anderen
// Grund (Ein-/Ausgabefehler, Laufwerk abgezogen, stop), kommt ein Fehler zurück.
func WipeFreeSpace(dir string, random bool, passes int, stop *int32) (total, reserved int64, err error) {
	if passes < 1 {
		passes = 1
	}
	for pass := 0; pass < passes; pass++ {
		var gen generator = newPatternGen([]byte{0}, 4<<20)
		if random {
			k := make([]byte, 32)
			if _, err := rand.Read(k); err != nil {
				return total, reserved, err
			}
			if gen, err = newRandGen(k); err != nil {
				return total, reserved, err
			}
		}
		written, rest, err := fillPass(dir, gen, fmt.Sprintf("Freier Speicher, Durchgang %d/%d", pass+1, passes), stop)
		total += written
		reserved = rest
		if err != nil {
			return total, reserved, err
		}
	}
	return total, reserved, nil
}

// fillPass füllt das Dateisystem einmal und räumt die Füllung in jedem Fall wieder weg.
func fillPass(dir string, gen generator, label string, stop *int32) (written, reserved int64, err error) {
	workDir, err := os.MkdirTemp(dir, ".fpt-freespace-")
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if rerr := os.RemoveAll(workDir); err == nil {
			err = rerr
		}
	}()
	prog := ui.NewProgress(label, freeBytes(dir))
	defer prog.Finish()
	buf := disk.AlignedBuf(4 << 20)
	for n := 0; ; n++ {
		k, err := fillOne(filepath.Join(workDir, fmt.Sprintf("fill%05d.bin", n)), gen, buf, written, prog, stop)
		written += k
		if disk.IsFull(err) {
			break
		}
		if err != nil {
			return written, 0, err
		}
	}
	if written == 0 && freeBytes(dir) > int64(len(buf)) {
		return 0, 0, fmt.Errorf("in %s lässt sich nichts schreiben, obwohl Platz frei ist (Kontingent?)", dir)
	}
	written += fillReserve(dir, workDir, buf[:4096], stop)
	fillSmall(workDir, buf[:700])
	if stop != nil && atomic.LoadInt32(stop) != 0 {
		return written, 0, ErrFreeSpaceStopped
	}
	return written, unusedBytes(dir), nil // gemessen, solange die Füllung noch liegt
}

const fillFileSize = 2 << 30 // je Datei; FAT32 kann höchstens 4 GiB

type fillFile interface {
	io.WriteCloser
	Sync() error
}

// createFill ist austauschbar, damit Tests Laufwerksfehler nachstellen können.
var createFill = func(name string) (fillFile, error) { return os.Create(name) }

// fillOne schreibt eine Fülldatei. Ist das Dateisystem voll, liefert es diesen Fehler (disk.IsFull).
func fillOne(name string, gen generator, buf []byte, pos int64, prog *ui.Progress, stop *int32) (size int64, err error) {
	f, err := createFill(name)
	if err != nil {
		return 0, err
	}
	defer func() {
		// Schreibfehler zeigen sich oft erst hier; sie gehen vor „voll“.
		for _, e := range []error{f.Sync(), f.Close()} {
			if e != nil && (err == nil || disk.IsFull(err)) {
				err = e
			}
		}
	}()
	for size < fillFileSize {
		if stop != nil && atomic.LoadInt32(stop) != 0 {
			return size, ErrFreeSpaceStopped
		}
		gen.fill(buf, pos+size)
		n, err := f.Write(buf)
		size += int64(n)
		prog.Set(pos + size)
		for small := buf[:4096]; disk.IsFull(err); { // Rest mit kleinen Blöcken auffüllen
			n, serr := f.Write(small)
			size += int64(n)
			if serr != nil || n == 0 {
				if serr != nil {
					err = serr
				}
				return size, err
			}
		}
		if err != nil {
			return size, err
		}
	}
	return size, nil
}

// fillSmall legt viele kleine Dateien an: Sie füllen Restplatz in der MFT und in Verzeichnissen.
func fillSmall(workDir string, b []byte) {
	for i := 0; i < 2000; i++ {
		if os.WriteFile(filepath.Join(workDir, fmt.Sprintf("s%05d", i)), b, 0o600) != nil {
			return
		}
	}
}
