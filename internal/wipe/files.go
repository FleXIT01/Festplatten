package wipe

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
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
func ShredFile(path string, m Method, verify bool, keep bool) FileResult {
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
		o := Options{Method: m, Verify: VerifyNone, ChunkSize: 1 << 20}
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
func ShredTree(paths []string, m Method, verify bool, log func(FileResult)) (int, int) {
	ok, fail := 0, 0
	for _, root := range paths {
		st, err := os.Lstat(root)
		if err != nil {
			log(FileResult{Path: root, Error: err.Error()})
			fail++
			continue
		}
		if !st.IsDir() {
			r := ShredFile(root, m, verify, false)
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
			if err != nil {
				log(FileResult{Path: p, Error: err.Error()})
				fail++
				return nil
			}
			if info.IsDir() {
				dirs = append(dirs, p)
				return nil
			}
			r := ShredFile(p, m, verify, false)
			log(r)
			if r.Error == "" {
				ok++
			} else {
				fail++
			}
			return nil
		})
		for i := len(dirs) - 1; i >= 0; i-- {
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

// WipeFreeSpace füllt den freien Speicher eines Dateisystems mit Daten
// (Nullen oder Zufall) und löscht die Füllung anschließend wieder.
// Überschreibt damit Reste bereits gelöschter Dateien (wie BCWipe/cipher /w).
//
// ext4 und XFS halten einen Teil des freien Platzes zurück, auch vor root – dort blieben Altdaten
// stehen. Bei ext4 füllt fpt mit root-Rechten am Schluss auch diese Reserve. reserved: Platz, der
// unerreichbar blieb (soweit das Dateisystem ihn meldet).
func WipeFreeSpace(dir string, random bool, passes int) (total, reserved int64, err error) {
	if passes < 1 {
		passes = 1
	}
	for pass := 0; pass < passes; pass++ {
		workDir, err := os.MkdirTemp(dir, ".fpt-freespace-")
		if err != nil {
			return total, reserved, err
		}
		var gen generator
		if random {
			k := make([]byte, 32)
			_, _ = rand.Read(k)
			gen, _ = newRandGen(k)
		} else {
			gen = newPatternGen([]byte{0}, 4<<20)
		}
		var written int64
		prog := ui.NewProgress(fmt.Sprintf("Freier Speicher, Durchgang %d/%d", pass+1, passes), freeBytes(dir))
		buf := disk.AlignedBuf(4 << 20)
		fileNo := 0
		var ferr error
	outer:
		for {
			f, err := os.Create(filepath.Join(workDir, fmt.Sprintf("fill%05d.bin", fileNo)))
			if err != nil {
				ferr = err
				break
			}
			fileNo++
			var fsize int64
			for fsize < 2<<30 { // 2 GiB pro Datei (FAT32-tauglich unter 4 GiB)
				gen.fill(buf, written)
				n, err := f.Write(buf)
				written += int64(n)
				fsize += int64(n)
				prog.Set(written)
				if err != nil {
					// Platte voll: Rest mit kleinen Blöcken auffüllen
					small := buf[:4096]
					for {
						n, err := f.Write(small)
						written += int64(n)
						if err != nil || n == 0 {
							break
						}
					}
					_ = f.Sync()
					f.Close()
					break outer
				}
			}
			_ = f.Sync()
			f.Close()
		}
		written += fillReserve(dir, workDir, buf[:4096])
		prog.Finish()
		total += written
		// kleine Dateien füllen Restplatz in der MFT/Verzeichnissen
		for i := 0; i < 2000; i++ {
			f, err := os.Create(filepath.Join(workDir, fmt.Sprintf("s%05d", i)))
			if err != nil {
				break
			}
			_, err = f.Write(buf[:700])
			f.Close()
			if err != nil {
				break
			}
		}
		reserved = unusedBytes(dir) // solange die Füllung noch liegt
		if err := os.RemoveAll(workDir); err != nil {
			return total, reserved, err
		}
		if ferr != nil && written == 0 {
			return total, reserved, ferr
		}
	}
	return total, reserved, nil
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
