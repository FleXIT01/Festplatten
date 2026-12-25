package wipe

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// FileResult beschreibt das Shreddern einer Datei.
type FileResult struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Passes int    `json:"passes"`
	Error  string `json:"error,omitempty"`
}

// ShredFile überschreibt eine Datei nach Verfahren m, benennt sie mehrfach zufällig
// um (löscht den Namen aus dem Verzeichnis), kürzt sie auf 0 und löscht sie.
// stop (darf nil sein) bricht ab; die Datei ist dann teilweise überschrieben, aber noch da.
func ShredFile(path string, m Method, verify, keep bool, stop *int32) FileResult {
	r := FileResult{Path: path, Passes: len(m.Passes)}
	st, err := os.Lstat(path)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	if st.Mode()&os.ModeSymlink != 0 {
		// Nur den Link entfernen, Ziel bleibt unangetastet
		if !keep {
			if err := os.Remove(path); err != nil {
				r.Error = err.Error()
			}
		}
		return r
	}
	if !st.Mode().IsRegular() {
		r.Error = "keine reguläre Datei"
		return r
	}
	r.Size = st.Size()
	// Schreibschutz aufheben (Windows: Attribut ReadOnly)
	_ = os.Chmod(path, 0o600)
	d, err := disk.Open(path, disk.OpenOptions{Write: true})
	if err != nil {
		r.Error = err.Error()
		return r
	}
	if r.Size > 0 {
		// Auf Clustergröße aufrunden, damit auch der "Slack" überschrieben wird
		const cluster = 4096
		padded := (r.Size + cluster - 1) / cluster * cluster
		_ = disk.Grow(d, padded)
		o := Options{Method: m, Verify: VerifyNone, ChunkSize: 1 << 20, Stop: stop}
		if verify {
			o.Verify = VerifyLast
		}
		res := Run(d, o)
		if res.Error != "" {
			d.Close()
			r.Error = res.Error
			return r
		}
	}
	d.Close()
	if keep {
		if err := os.Truncate(path, r.Size); err != nil { // Auffüllung bis zur Clustergrenze wieder entfernen
			r.Error = err.Error()
		}
		return r
	}
	// Truncate + Umbenennen + Löschen
	if f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0); err == nil {
		_ = f.Sync()
		f.Close()
	}
	cur := path
	dir := filepath.Dir(path)
	nameLen := len(filepath.Base(path))
	for i := 0; i < 3; i++ {
		b := make([]byte, (nameLen+1)/2)
		_, _ = rand.Read(b)
		nn := filepath.Join(dir, hex.EncodeToString(b)[:nameLen])
		if os.Rename(cur, nn) == nil {
			cur = nn
		}
	}
	old := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(cur, old, old)
	if err := os.Remove(cur); err != nil {
		r.Error = err.Error()
	}
	return r
}

// ShredTree shreddert Dateien oder Ordner rekursiv.
func ShredTree(paths []string, m Method, verify bool, stop *int32, log func(FileResult)) (int, int) {
	ok, fail := 0, 0
	stopped := (&Options{Stop: stop}).stopped
	for _, root := range paths {
		if stopped() {
			break
		}
		st, err := os.Lstat(root)
		if err != nil {
			log(FileResult{Path: root, Error: err.Error()})
			fail++
			continue
		}
		if !st.IsDir() {
			r := ShredFile(root, m, verify, false, stop)
			log(r)
			if r.Error == "" {
				ok++
			} else {
				fail++
			}
			continue
		}
		var dirs []string
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if stopped() {
				return filepath.SkipDir
			}
			if err != nil {
				log(FileResult{Path: p, Error: err.Error()})
				fail++
				return nil
			}
			if info.IsDir() {
				dirs = append(dirs, p)
				return nil
			}
			r := ShredFile(p, m, verify, false, stop)
			log(r)
			if r.Error == "" {
				ok++
			} else {
				fail++
			}
			return nil
		})
		for i := len(dirs) - 1; i >= 0; i-- {
			if left, err := os.ReadDir(dirs[i]); err != nil || len(left) > 0 {
				continue // noch etwas drin: Der Ordner behält seinen Namen
			}
			b := make([]byte, 6)
			_, _ = rand.Read(b)
			nn := filepath.Join(filepath.Dir(dirs[i]), hex.EncodeToString(b))
			if os.Rename(dirs[i], nn) == nil {
				_ = os.Remove(nn)
			} else {
				_ = os.Remove(dirs[i])
			}
		}
	}
	return ok, fail
}

// QuickWipeSignatures löscht Partitionstabellen und Dateisystem-Signaturen
// (erste und letzte 4 MiB sowie die Anfänge aller Partitionen).
func QuickWipeSignatures(d disk.Device, partStarts []int64) error {
	const span = 4 << 20
	z := disk.AlignedBuf(2 * span)
	write := func(off int64, n int64) error {
		if off < 0 {
			off = 0
		}
		if off+n > d.Size() {
			n = d.Size() - off
		}
		if n <= 0 {
			return nil
		}
		_, err := d.WriteAt(z[:n], off)
		return err
	}
	if err := write(0, span); err != nil {
		return err
	}
	last := (d.Size() - span) / 4096 * 4096
	if err := write(last, d.Size()-last); err != nil {
		return err
	}
	for _, s := range partStarts {
		if err := write(s, 1<<20); err != nil {
			return err
		}
	}
	return d.Sync()
}
