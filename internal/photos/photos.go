// Package photos ordnet gerettete Dateien: findet Duplikate (gleicher Inhalt) und sortiert Fotos
// nach ihrem Aufnahmedatum (EXIF) in Jahr/Monat-Ordner. Ohne Fremdbibliotheken.
package photos

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
)

// FileInfo beschreibt eine Datei.
type FileInfo struct {
	Path string
	Size int64
	Hash string
}

// DupGroup ist eine Gruppe inhaltsgleicher Dateien.
type DupGroup struct {
	Hash  string
	Size  int64
	Files []string
}

// ErrStopped: vom Benutzer abgebrochen.
var ErrStopped = errors.New("abgebrochen")

// Art sagt, was nicht geklappt hat.
type Art int

const (
	Ordner    Art = iota // Ordner nicht lesbar – was darin liegt, fehlt
	Datei                // Datei nicht lesbar
	Speichern            // das Ziel nimmt diese eine Datei nicht an (Name)
	Original             // kopiert, aber das Original ließ sich nicht löschen
)

// Problem ist eine Datei oder ein Ordner, der nicht bearbeitet werden konnte.
type Problem struct {
	Art  Art
	Path string
	Err  error
}

func walkProblem(p string, fi os.FileInfo, err error) Problem {
	art := Ordner
	if (fi == nil && isPhoto(strings.ToLower(filepath.Ext(p)))) || (fi != nil && !fi.IsDir()) {
		art = Datei
	}
	return Problem{art, p, err}
}

// FindDuplicates sucht inhaltsgleiche Dateien unter root (rekursiv). Erst nach Größe gruppieren,
// dann nur bei gleicher Größe hashen (schnell). Was sich nicht lesen lässt, geht an melde.
func FindDuplicates(root string, progress func(done, total int), stop func() bool, melde func(Problem)) ([]DupGroup, error) {
	if _, err := os.Stat(root); err != nil {
		return nil, err
	}
	bySize := map[int64][]string{}
	total := 0
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			melde(walkProblem(p, fi, err))
		} else if fi.Mode().IsRegular() && fi.Size() > 0 {
			bySize[fi.Size()] = append(bySize[fi.Size()], p)
			total++
		}
		return nil
	})
	byHash := map[string]*DupGroup{}
	done := 0
	for size, files := range bySize {
		if len(files) < 2 {
			done += len(files)
			continue
		}
		for _, f := range files {
			if stop != nil && stop() {
				return nil, ErrStopped
			}
			h, err := hashFile(f)
			done++
			if progress != nil {
				progress(done, total)
			}
			if err != nil {
				melde(Problem{Datei, f, err})
				continue
			}
			key := fmt.Sprintf("%d:%s", size, h)
			g := byHash[key]
			if g == nil {
				g = &DupGroup{Hash: h, Size: size}
				byHash[key] = g
			}
			g.Files = append(g.Files, f)
		}
	}
	var out []DupGroup
	for _, g := range byHash {
		if len(g.Files) > 1 {
			sort.Strings(g.Files)
			out = append(out, *g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	return out, nil
}

// ErrSameFile: beide Namen zeigen auf dieselbe Datei. ErrDiffers: der Inhalt ist nicht (mehr) gleich.
var (
	ErrSameFile = errors.New("dieselbe Datei")
	ErrDiffers  = errors.New("Inhalt nicht gleich")
)

// RemoveDuplicate löscht dup nur, wenn keep eine andere Datei mit genau demselben Inhalt ist. Verglichen wird
// unmittelbar vor dem Löschen, Byte für Byte.
func RemoveDuplicate(keep, dup string) error {
	a, err := os.Lstat(keep)
	if err != nil {
		return err
	}
	b, err := os.Lstat(dup)
	if err != nil {
		return err
	}
	if !a.Mode().IsRegular() || !b.Mode().IsRegular() {
		return ErrDiffers
	}
	if os.SameFile(a, b) {
		return ErrSameFile
	}
	gleich, err := sameContent(keep, dup)
	if err != nil {
		return err
	}
	if !gleich {
		return ErrDiffers
	}
	return os.Remove(dup)
}

func sameContent(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	x, y := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, errA := io.ReadFull(fa, x)
		m, errB := io.ReadFull(fb, y)
		for _, err := range []error{errA, errB} {
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return false, err
			}
		}
		if !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
		if errA != nil {
			return true, nil
		}
	}
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// SortResult hält das Ergebnis einer Sortierung.
type SortResult struct {
	Moved    int // vollständig kopiert bzw. verschoben
	Dated    int // davon mit Aufnahmedatum aus der Datei selbst
	NoDate   int // nach Dateidatum einsortiert
	Skipped  int // Duplikate übersprungen
	Examples []string
}

type sorter struct {
	dst         string
	move, dedup bool
	stop        func() bool
	melde       func(Problem)
	seen        map[string]bool
	r           SortResult
	nl          *atomicfile.Nachlauf // Kopien, die noch auf ihren Namen warten
}

// SortByDate sortiert Bilder und Videos aus src in dst/JJJJ/MM nach Aufnahmedatum (aus der Datei,
// sonst Dateidatum). move=true verschiebt, sonst kopieren. dedup=true überspringt inhaltsgleiche Dateien.
// Was sich nicht lesen oder unter diesem Namen speichern lässt, geht an melde, dann kommt das nächste.
// Ist das Ziel voll oder nicht beschreibbar, endet die Sortierung mit diesem Fehler.
func SortByDate(src, dst string, move, dedup bool, stop func() bool, melde func(Problem)) (*SortResult, error) {
	s := &sorter{dst: dst, move: move, dedup: dedup, stop: stop, melde: melde, seen: map[string]bool{}, nl: atomicfile.NewNachlauf()}
	err := filepath.Walk(src, s.visit)
	for _, f := range s.nl.Wait() { // auch nach einem Abbruch: was fertig kopiert ist, bekommt seinen Namen
		_ = os.Remove(f.Temp)
		s.r.Moved--
		if err == nil && disk.SaysFull(f.Err) {
			err = f.Err
		} else {
			s.melde(Problem{Speichern, f.Path, f.Err})
		}
	}
	return &s.r, err
}

func (s *sorter) visit(p string, fi os.FileInfo, err error) error {
	if s.stop != nil && s.stop() {
		return ErrStopped
	}
	if err != nil {
		s.melde(walkProblem(p, fi, err))
		return nil
	}
	if !fi.Mode().IsRegular() || !isPhoto(strings.ToLower(filepath.Ext(p))) {
		return nil
	}
	return s.photo(p, fi)
}

// photo sortiert eine Datei ein. Ein Fehler als Rückgabe beendet die ganze Sortierung.
func (s *sorter) photo(p string, fi os.FileInfo) error {
	when, dated := shotTime(p)
	if !dated {
		when = fi.ModTime()
	}
	var hash string
	if s.dedup {
		h, err := hashFile(p)
		if err != nil {
			s.melde(Problem{Datei, p, err})
			return nil
		}
		if s.seen[h] {
			s.r.Skipped++
			return nil
		}
		hash = h
	}
	sub := filepath.Join(s.dst, fmt.Sprintf("%04d", when.Year()), fmt.Sprintf("%02d", int(when.Month())))
	if err := os.MkdirAll(sub, 0o755); err != nil {
		return err
	}
	var kept error // Original ließ sich nicht löschen
	target, err := uniqueName(filepath.Join(sub, filepath.Base(p)), s.nl.Taken)
	if err == nil {
		if s.move {
			kept, err = moveFile(p, target, fi.Size())
		} else {
			err = s.copyLater(p, target, fi.Size())
		}
	}
	if err != nil {
		return s.failed(p, err)
	}
	if s.dedup {
		s.seen[hash] = true // erst jetzt: eine gleiche Datei darf nur fehlen, wenn diese angekommen ist
	}
	if dated {
		s.r.Dated++
	} else {
		s.r.NoDate++
	}
	if kept != nil {
		s.melde(Problem{Original, p, kept})
	} else {
		s.r.Moved++
	}
	if len(s.r.Examples) < 5 {
		rel, _ := filepath.Rel(s.dst, target)
		s.r.Examples = append(s.r.Examples, rel)
	}
	return nil
}

// failed entscheidet nach einem Fehler beim Speichern: liegt es an dieser einen Datei (nicht lesbar, Name), geht es
// mit der nächsten weiter, sonst liegt es am Ziel.
func (s *sorter) failed(p string, err error) error {
	if disk.SaysFull(err) {
		return err
	}
	if errors.Is(err, errIncomplete) {
		s.melde(Problem{Datei, p, err})
		return nil
	}
	if _, readErr := hashFile(p); readErr != nil {
		s.melde(Problem{Datei, p, readErr})
		return nil
	}
	if errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.EINVAL) {
		s.melde(Problem{Speichern, p, err})
		return nil
	}
	return err
}

// moveFile benennt um. Über Dateisystemgrenzen wird kopiert und das Original erst gelöscht, wenn die Kopie
// vollständig auf dem Datenträger liegt. kept: die Kopie ist da, das Original ließ sich nicht löschen.
func moveFile(src, dst string, size int64) (kept, err error) {
	if os.Rename(src, dst) == nil {
		return nil, nil
	}
	if err := copyFile(src, dst, size); err != nil {
		return nil, err
	}
	return os.Remove(src), nil
}

func isPhoto(ext string) bool {
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".tif", ".tiff", ".heic", ".heif", ".webp",
		".nef", ".cr2", ".cr3", ".arw", ".dng", ".raf", ".orf", ".rw2", ".mp4", ".mov":
		return true
	}
	return false
}

func uniqueName(p string, taken func(string) bool) (string, error) {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	c := p
	for i := 2; ; i++ {
		if !taken(c) { // zuerst: was noch auf seinen Namen wartet, ist auf der Platte nicht zu sehen
			_, err := os.Stat(c)
			if os.IsNotExist(err) {
				return c, nil
			}
			if err != nil { // z. B. keine Rechte: sonst würde hier endlos weitergezählt
				return "", err
			}
		}
		c = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
}

var errIncomplete = errors.New("Kopie unvollständig")

// copyLater kopiert src neben dst; den Namen dst bekommt die Kopie, sobald sie auf dem Datenträger liegt.
func (s *sorter) copyLater(src, dst string, size int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := atomicfile.Temp(filepath.Dir(dst))
	if err := writeCopy(in, tmp, size, false); err != nil {
		_ = os.Remove(tmp)
		return atomicfile.Named(err, tmp, dst)
	}
	s.nl.Commit(tmp, dst)
	return nil
}

// writeCopy schreibt den Inhalt von in nach path; sync: erst zurückkehren, wenn er auf dem Datenträger liegt.
func writeCopy(in io.Reader, path string, size int64, sync bool) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err == nil && n < size {
		err = errIncomplete
	}
	if err == nil && sync {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

// copyFile kopiert ganz oder gar nicht und kehrt erst zurück, wenn die Kopie auf dem Datenträger liegt.
func copyFile(src, dst string, size int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return atomicfile.Create(dst, func(tmp string) error { return writeCopy(in, tmp, size, true) })
}

// plausible weist Unsinn ab: Aufnahmen vor 1990 oder mehr als einen Tag in der Zukunft
// (nicht gestellte Kamerauhr, beschädigte Datei).
func plausible(t time.Time) bool {
	return t.Year() >= 1990 && t.Before(time.Now().Add(24*time.Hour))
}

// shotTime liest das Aufnahmedatum aus der Datei. ok=false, wenn keins gefunden wird.
func shotTime(path string) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return time.Time{}, false
	}
	if head := readRange(f, 4, 4, 4); isBMFF(string(head)) {
		return bmffTime(f, fi.Size())
	}
	return exifTime(exifText(f, fi.Size()))
}

// exifTime versteht das Datum aus Exif („2006:01:02 15:04:05“, Uhrzeit am Aufnahmeort).
func exifTime(s string) (time.Time, bool) {
	t, err := time.Parse("2006:01:02 15:04:05", s)
	if err != nil || !plausible(t) {
		return time.Time{}, false
	}
	return t, true
}

// exifText erkennt JPEG, TIFF, RAF, PNG und WebP am Anfang und liefert ihr Datum als Exif-Text oder "".
func exifText(f *os.File, size int64) string {
	switch start := string(readRange(f, 0, 12, 12)); {
	case strings.HasPrefix(start, "FUJIFILMCCD"):
		return exifDateTime(rafExif(f, size))
	case strings.HasPrefix(start, "\x89PNG\r\n"):
		return exifDateTime(pngExif(f, size))
	case len(start) == 12 && start[:4] == "RIFF" && start[8:] == "WEBP":
		return exifDateTime(webpExif(f, size))
	}
	br := bufio.NewReader(f)
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil {
		return ""
	}
	var tiff []byte
	switch {
	case head[0] == 0xFF && head[1] == 0xD8: // JPEG: APP1-Segment mit „Exif“ suchen
		tiff = jpegExif(br)
	case (head[0] == 'I' && head[1] == 'I') || (head[0] == 'M' && head[1] == 'M'): // TIFF/RAW
		rest, _ := io.ReadAll(io.LimitReader(br, 256<<10))
		tiff = append(head, rest...)
	}
	return exifDateTime(tiff)
}

func jpegExif(br *bufio.Reader) []byte {
	for {
		b, err := br.ReadByte()
		if err != nil {
			return nil
		}
		if b != 0xFF {
			continue
		}
		marker, err := br.ReadByte()
		if err != nil {
			return nil
		}
		if marker == 0xD9 || marker == 0xDA { // EOI/SOS
			return nil
		}
		var ln [2]byte
		if _, err := io.ReadFull(br, ln[:]); err != nil {
			return nil
		}
		size := int(binary.BigEndian.Uint16(ln[:])) - 2
		if size <= 0 {
			continue
		}
		seg := make([]byte, size)
		if _, err := io.ReadFull(br, seg); err != nil {
			return nil
		}
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return seg[6:]
		}
	}
}

// exifDateTime durchsucht die TIFF-Struktur nach DateTimeOriginal (0x9003) bzw. DateTime (0x0132).
func exifDateTime(t []byte) string {
	if len(t) < 8 {
		return ""
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if t[0] == 'M' {
		bo = binary.BigEndian
	}
	ifd0 := bo.Uint32(t[4:])
	best := ""
	visit := func(off uint32) uint32 {
		if uint64(off)+2 > uint64(len(t)) { // uint64: auf 32-Bit wäre int(0xFFFFFFFF) negativ
			return 0
		}
		n := int(bo.Uint16(t[off:]))
		p := int(off) + 2
		var exifIFD, next uint32
		for i := 0; i < n && p+12 <= len(t); i++ {
			tag := bo.Uint16(t[p:])
			typ := bo.Uint16(t[p+2:])
			cnt := bo.Uint32(t[p+4:])
			valOff := bo.Uint32(t[p+8:])
			switch tag {
			case 0x8769: // Exif-Sub-IFD
				exifIFD = valOff
			case 0x9003, 0x0132: // DateTimeOriginal / DateTime
				if typ == 2 && cnt >= 19 && uint64(valOff)+19 <= uint64(len(t)) {
					s := strings.TrimRight(string(t[valOff:valOff+19]), "\x00 ")
					if tag == 0x9003 || best == "" {
						best = s
					}
				}
			}
			p += 12
		}
		if p+4 <= len(t) {
			next = bo.Uint32(t[p:])
		}
		if exifIFD != 0 {
			return exifIFD
		}
		return next
	}
	sub := visit(ifd0)
	if best == "" && sub != 0 {
		visit(sub)
	}
	return best
}
