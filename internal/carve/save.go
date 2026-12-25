package carve

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
)

const (
	savePiece = 4 << 20 // in solchen Stücken wird gelesen und geschrieben
	// saveWhole: Dateien bis zu dieser Größe werden im Speicher geprüft statt noch einmal gelesen
	saveWhole = 32 << 20
	// savePieces: so viele Stücke dürfen auf Prüfsumme und Schreiben warten (64 MiB, auf 32-Bit-Systemen 32)
	savePieces = 8 + 8*(strconv.IntSize/64)
)

// saving ist ein Fund, der noch geschrieben oder geprüft wird. Gelesen wird der Reihe nach, alles andere läuft
// nebenher; übernommen werden die Funde in der Reihenfolge auf dem Laufwerk.
type saving struct {
	fd     Found
	pieces chan []byte
	failed int32 // Schreiben ist gescheitert: nichts mehr liefern
	err    error
	done   chan struct{}
}

// save schreibt den Fund in den Ausgabeordner und prüft ihn im Hintergrund.
func (r *run) save(fd Found, group string) error {
	dir := filepath.Join(r.o.OutDir, group, fd.Ext)
	_ = os.MkdirAll(dir, 0o755)
	fd.Path = filepath.Join(dir, fileName(fd.Offset)+"."+fd.Ext)
	s := &saving{fd: fd, pieces: make(chan []byte), done: make(chan struct{})}
	if fd.Size <= saveWhole {
		n := tokens(fd.Size)
		for i := 0; i < n; i++ {
			r.room <- struct{}{}
		}
		b := make([]byte, fd.Size)
		for p := int64(0); p < fd.Size; p += savePiece {
			readPatched(r.ar, b[p:min64(p+savePiece, fd.Size)], fd.Offset+p)
		}
		go r.finishWhole(s, b, n)
	} else {
		go r.finishPieces(s)
		stopped := r.feed(s)
		close(s.pieces)
		if stopped {
			<-s.done
			_ = os.Remove(fd.Path)
			return errStopped // beim Fortsetzen geht es mit dieser Datei weiter
		}
	}
	r.pend = append(r.pend, s)
	return r.flush(false)
}

// fileName benennt einen Fund nach seinem Sektor. Beginnt er mitten darin, kommt der Abstand dazu – sonst überschrieben sich
// zwei Funde im selben Sektor.
func fileName(off int64) string {
	if off%512 != 0 {
		return fmt.Sprintf("f%012d-%03d", off/512, off%512)
	}
	return fmt.Sprintf("f%012d", off/512)
}

func tokens(size int64) int { return int((size + savePiece - 1) / savePiece) }

// feed liest eine große Datei Stück für Stück; true, wenn dabei angehalten wurde.
func (r *run) feed(s *saving) bool {
	dead := false // das vorige Stück war ganz unlesbar: nicht auch noch jeden Sektor einzeln versuchen
	for p := int64(0); p < s.fd.Size && atomic.LoadInt32(&s.failed) == 0; p += savePiece {
		if r.stop() {
			return true
		}
		r.room <- struct{}{}
		b := make([]byte, min64(savePiece, s.fd.Size-p))
		if k, _ := r.ar.ReadAt(b, s.fd.Offset+p); k < len(b) && !dead {
			dead = readPatched(r.ar, b, s.fd.Offset+p) == 0
		} else if k == len(b) {
			dead = false
		}
		s.pieces <- b
	}
	return false
}

func (r *run) finishWhole(s *saving, b []byte, n int) {
	defer close(s.done)
	h := sha256.Sum256(b)
	s.fd.SHA256 = hex.EncodeToString(h[:])
	if s.err = os.WriteFile(s.fd.Path, b, 0o666); s.err != nil {
		_ = os.Remove(s.fd.Path)
	} else {
		r.judge(&s.fd, memFile(b))
	}
	for i := 0; i < n; i++ {
		<-r.room
	}
}

func (r *run) finishPieces(s *saving) {
	defer close(s.done)
	h := sha256.New()
	f, err := os.Create(s.fd.Path)
	for b := range s.pieces {
		if err == nil {
			h.Write(b)
			_, err = f.Write(b)
		}
		if err != nil {
			atomic.StoreInt32(&s.failed, 1)
		}
		<-r.room
	}
	if f != nil {
		if err == nil && !r.stop() {
			r.judge(&s.fd, f)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if s.err = err; err != nil {
		_ = os.Remove(s.fd.Path)
	}
	s.fd.SHA256 = hex.EncodeToString(h.Sum(nil))
}

// judge prüft die Datei. Ein vollständig dekodiertes Foto belegt einige 10 MB, daher nur wenige zugleich.
func (r *run) judge(fd *Found, f io.ReaderAt) {
	if fd.Health = quickHealth(f, fd.Size, fd.Ext); fd.Health == "" {
		r.sem <- struct{}{}
		fd.Health = fullHealth(f, fd.Size, fd.Ext)
		<-r.sem
	}
	fd.Proof = healthProof(fd.Health)
}

// readPatched liest b ab off und liefert, wie viel davon lesbar war. Der Rest bleibt Null: erst im Ganzen, dann in immer
// kleineren Teilen, damit ein defekter Sektor nicht seine Umgebung mitnimmt.
func readPatched(src Reader, b []byte, off int64) (good int) {
	if k, _ := src.ReadAt(b, off); k == len(b) {
		return k
	}
	if c, ok := src.(*cacheReader); ok {
		src = c.ar // der Puffer würde bei jedem Teil wieder das ganze Fenster versuchen
	}
	for i := range b {
		b[i] = 0
	}
	end := off + int64(len(b))
	part := int64(64 << 10)
	if off/part == (end-1)/part {
		part = 512
	}
	if off/part == (end-1)/part { // ein einziger Sektor
		return 0
	}
	for p := off; p < end; { // an Sektorgrenzen teilen
		next := min64((p/part+1)*part, end)
		good += readPatched(src, b[p-off:next-off], p)
		p = next
	}
	return good
}

// extract schreibt l Bytes ab off der Reihe nach in eine Datei und liefert deren SHA-256.
func extract(src Reader, off, l int64, path string) (string, error) {
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, min64(savePiece, l))
	for p := int64(0); p < l; p += savePiece {
		b := buf[:min64(savePiece, l-p)]
		readPatched(src, b, off+p)
		h.Write(b)
		if _, err := f.Write(b); err != nil {
			f.Close()
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), f.Close()
}
