package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
)

// Ausgabedateien (Berichte, CSV, Zeitachsen, gerettete Dateien) gehen über diese Helfer: liegt das
// Ziel auf einem Laufwerk (Geräteknoten, auch über eine Verknüpfung), gilt die Schreibsperre der
// Rechtestufe (disk.GuardOutput) – genau wie beim Öffnen eines Laufwerks zum Schreiben.

//
// Berichte werden ganz oder gar nicht geschrieben: Nach einem Abbruch oder Stromausfall liegt unter ihrem Namen nichts
// Halbes, und ein älterer Bericht bleibt dann stehen.

func writeOutput(p string, b []byte, perm os.FileMode) error {
	if err := disk.GuardOutput(p); err != nil {
		return err
	}
	if streamOnly(p) {
		return os.WriteFile(p, b, perm)
	}
	return atomicfile.Write(p, b, perm)
}

// writeFileWith schreibt, was fn liefert, und meldet auch Fehler beim Schließen: Ist das Laufwerk voll oder das
// Netzlaufwerk weg, fallen sie oft erst dort auf.
func writeFileWith(p string, fn func(*os.File) error) error {
	if err := disk.GuardOutput(p); err != nil {
		return err
	}
	if streamOnly(p) {
		f, err := os.OpenFile(p, os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		err = fn(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	return atomicfile.Stream(p, 0o644, fn)
}

// streamOnly: /dev/stdout und Ähnliches zeigen auf eine schon offene Ausgabe und dürfen nicht ersetzt werden.
func streamOnly(p string) bool {
	return strings.HasPrefix(p, "/dev/") || strings.HasPrefix(p, "/proc/")
}

// bericht ist eine Ausgabe, die während eines langen Laufs wächst. Unter ihrem Namen liegt sie erst, wenn der Lauf
// durch ist; sonst heißt sie …-UNVOLLSTAENDIG….
type bericht struct {
	*os.File
	tmp, path string
}

func createReport(p string) (*bericht, error) {
	if err := disk.GuardOutput(p); err != nil {
		return nil, err
	}
	tmp, flag := p, os.O_WRONLY|os.O_TRUNC
	if st, err := os.Stat(p); !streamOnly(p) && (err != nil || st.Mode().IsRegular()) {
		tmp, flag = atomicfile.Temp(filepath.Dir(p)), os.O_WRONLY|os.O_CREATE|os.O_EXCL
	}
	f, err := os.OpenFile(tmp, flag, 0o644)
	if err != nil {
		return nil, err
	}
	return &bericht{f, tmp, p}, nil
}

// Write und WriteString nennen in Fehlern den Namen des Berichts statt des Zwischennamens.
func (b *bericht) Write(p []byte) (int, error) {
	n, err := b.File.Write(p)
	return n, atomicfile.Named(err, b.tmp, b.path)
}

func (b *bericht) WriteString(s string) (int, error) { return b.Write([]byte(s)) }

// finish schließt den Bericht und gibt ihm seinen Namen; complete: der Lauf ist durch.
func (b *bericht) finish(complete bool) error {
	if b.tmp == b.path {
		return b.Close()
	}
	name := b.path
	if !complete {
		ext := filepath.Ext(name)
		name = strings.TrimSuffix(name, ext) + "-UNVOLLSTAENDIG" + ext
	}
	if st, err := b.Stat(); !complete && err == nil && st.Size() == 0 {
		_ = b.Close()
		return os.Remove(b.tmp) // nichts drin: nichts liegen lassen
	}
	err := b.Sync()
	if cerr := b.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(b.tmp, name)
	}
	return atomicfile.Named(err, b.tmp, b.path)
}

func openOutput(p string, flag int, perm os.FileMode) (*os.File, error) {
	if err := disk.GuardOutput(p); err != nil {
		return nil, err
	}
	return os.OpenFile(p, flag, perm)
}
