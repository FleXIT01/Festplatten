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
	"time"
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

// FindDuplicates sucht inhaltsgleiche Dateien unter root (rekursiv). Erst nach Größe gruppieren,
// dann nur bei gleicher Größe hashen (schnell).
func FindDuplicates(root string, progress func(done, total int), stop func() bool) ([]DupGroup, error) {
	bySize := map[int64][]string{}
	var all []string
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			bySize[fi.Size()] = append(bySize[fi.Size()], p)
			all = append(all, p)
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
				progress(done, len(all))
			}
			if err != nil {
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
	Moved    int
	NoDate   int
	Skipped  int // Duplikate übersprungen
	Examples []string
}

// SortByDate sortiert Bilddateien aus src in dst/JJJJ/MM nach Aufnahmedatum (EXIF, sonst
// Dateidatum). move=true verschiebt, sonst kopieren. dedup=true überspringt inhaltsgleiche Dateien.
func SortByDate(src, dst string, move, dedup bool, stop func() bool) (*SortResult, error) {
	r := &SortResult{}
	seen := map[string]bool{}
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if stop != nil && stop() {
			return ErrStopped
		}
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if !isPhoto(ext) {
			return nil
		}
		when, ok := shotTime(p)
		if !ok {
			when = fi.ModTime()
			r.NoDate++
		}
		sub := filepath.Join(dst, fmt.Sprintf("%04d", when.Year()), fmt.Sprintf("%02d", int(when.Month())))
		if dedup {
			if h, err := hashFile(p); err == nil {
				if seen[h] {
					r.Skipped++
					return nil
				}
				seen[h] = true
			}
		}
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return err
		}
		target := uniqueName(filepath.Join(sub, filepath.Base(p)))
		var e error
		if move {
			e = os.Rename(p, target)
			if e != nil { // über Dateisystemgrenzen: kopieren + löschen
				if e = copyFile(p, target); e == nil {
					os.Remove(p)
				}
			}
		} else {
			e = copyFile(p, target)
		}
		if e != nil {
			return e
		}
		r.Moved++
		if len(r.Examples) < 5 {
			rel, _ := filepath.Rel(dst, target)
			r.Examples = append(r.Examples, rel)
		}
		return nil
	})
	return r, err
}

func isPhoto(ext string) bool {
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".tif", ".tiff", ".heic", ".heif", ".webp",
		".nef", ".cr2", ".cr3", ".arw", ".dng", ".raf", ".orf", ".rw2", ".mp4", ".mov":
		return true
	}
	return false
}

func uniqueName(p string) string {
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s-%d%s", base, i, ext)
		if _, err := os.Stat(c); os.IsNotExist(err) {
			return c
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst) // keine halbe Datei
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// shotTime liest das Aufnahmedatum aus EXIF (JPEG/TIFF). Liefert ok=false, wenn keins gefunden wird.
func shotTime(path string) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	br := bufio.NewReader(f)
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil {
		return time.Time{}, false
	}
	var tiff []byte
	switch {
	case head[0] == 0xFF && head[1] == 0xD8: // JPEG: APP1-Segment mit „Exif“ suchen
		tiff = jpegExif(br)
	case (head[0] == 'I' && head[1] == 'I') || (head[0] == 'M' && head[1] == 'M'): // TIFF/RAW
		rest, _ := io.ReadAll(io.LimitReader(br, 256<<10))
		tiff = append(head, rest...)
	}
	if tiff == nil {
		return time.Time{}, false
	}
	if s := exifDateTime(tiff); s != "" {
		// Format „2006:01:02 15:04:05“
		if t, err := time.Parse("2006:01:02 15:04:05", s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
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
