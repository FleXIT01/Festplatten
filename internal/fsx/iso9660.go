package fsx

// ISO9660 (CDs, DVDs, ISO-Abbilder): nur lesend. Gelöschte Dateien gibt es dort nicht.
// Alle Zahlen stehen doppelt im Abbild (beide Byte-Reihenfolgen); gelesen wird die erste.

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	isoSector    = 2048
	isoMaxDir    = 8 << 20   // so groß ist kein echtes Verzeichnis
	isoMaxDirs   = 256 << 20 // und so viel haben alle zusammen nie
	isoMaxFiles  = 1000000
	isoMaxDepth  = 64
	isoDirFlag   = 0x02
	isoMoreFlag  = 0x80 // die Datei geht im nächsten Eintrag weiter
	isoAssocFlag = 0x04 // Zusatzdaten (Mac), keine eigene Datei
)

// ISO9660 ist ein geöffnetes CD-Dateisystem.
type ISO9660 struct {
	r    ReaderAt
	off  int64
	bs   int64
	root isoRecord

	// Unlesbar nennt nach List die Ordner, in denen Einträge fehlen können.
	Unlesbar []string
}

// isoRecord ist ein Verzeichniseintrag.
type isoRecord struct {
	lba, size uint32
	flags     byte
	unit      byte // verschachtelt abgelegt (praktisch nie benutzt)
	name      []byte
	modified  time.Time
	system    []byte // Zusatzfeld hinter dem Namen
}

// isoExtent ist ein zusammenhängendes Stück einer Datei.
type isoExtent struct{ pos, size int64 }

type isoFile struct{ extents []isoExtent }

func parseISORecord(b []byte) (isoRecord, bool) {
	if len(b) < 34 || int(b[0]) < 34 || int(b[0]) > len(b) {
		return isoRecord{}, false
	}
	b = b[:b[0]]
	n := int(b[32])
	if n == 0 || 33+n > len(b) {
		return isoRecord{}, false
	}
	rec := isoRecord{lba: le32(b, 2) + uint32(b[1]), size: le32(b, 10), flags: b[25], unit: b[26], name: b[33 : 33+n], modified: isoTime(b[18:25])}
	if start := 33 + n + (n+1)%2; start < len(b) {
		rec.system = b[start:]
	}
	return rec, true
}

// isoTime liest Jahr seit 1900, Monat, Tag, Uhrzeit und Abstand zu UTC in Viertelstunden.
func isoTime(b []byte) time.Time {
	if b[1] < 1 || b[1] > 12 || b[2] < 1 || b[2] > 31 {
		return time.Time{}
	}
	zone := time.FixedZone("", int(int8(b[6]))*15*60)
	return time.Date(1900+int(b[0]), time.Month(b[1]), int(b[2]), int(b[3]), int(b[4]), int(b[5]), 0, zone)
}

// OpenISO9660 öffnet ein CD-Dateisystem ab off.
func OpenISO9660(r ReaderAt, off int64) (*ISO9660, error) {
	pvd := make([]byte, isoSector)
	if _, err := r.ReadAt(pvd, off+16*isoSector); err != nil {
		return nil, fmt.Errorf("ISO9660: Kopf nicht lesbar: %w", err)
	}
	if pvd[0] != 1 || string(pvd[1:6]) != "CD001" {
		return nil, errors.New("kein ISO9660-Dateisystem")
	}
	f := &ISO9660{r: r, off: off, bs: int64(le16(pvd, 128))}
	if f.bs != 512 && f.bs != 1024 && f.bs != isoSector {
		return nil, fmt.Errorf("ISO9660: Blockgröße %d nicht möglich", f.bs)
	}
	root, ok := parseISORecord(pvd[156:190])
	if !ok || root.flags&isoDirFlag == 0 {
		return nil, errors.New("ISO9660: Hauptverzeichnis beschädigt")
	}
	f.root = root
	return f, nil
}

// Kind nennt das Dateisystem.
func (f *ISO9660) Kind() string { return "ISO9660" }

// dirBytes liest den Inhalt eines Verzeichnisses Sektor für Sektor, höchstens bis zum Ende des Abbilds und
// höchstens *budget Bytes. whole=false: etwas fehlt.
func (f *ISO9660) dirBytes(dir isoRecord, budget *int64) (b []byte, whole bool) {
	size := int64(dir.size)
	if size > isoMaxDir || size > *budget {
		return nil, false
	}
	whole = true
	start := f.off + int64(dir.lba)*f.bs
	sector := make([]byte, isoSector)
	for p := int64(0); p < size; p += isoSector {
		s := sector[:minI64(isoSector, size-p)]
		*budget -= int64(len(s))
		n, err := f.r.ReadAt(s, start+p)
		if n < len(s) {
			whole = false
			if err == nil || errors.Is(err, io.EOF) {
				return append(b, s[:n]...), false // dahinter kommt nichts mehr
			}
			clear := s[n:]
			for i := range clear {
				clear[i] = 0
			}
		}
		b = append(b, s...)
	}
	return b, whole
}

// records liest die Einträge eines Verzeichnisses (ohne „.“ und „..“).
func (f *ISO9660) records(b []byte) (out []isoRecord) {
	for p := 0; p < len(b); {
		rec, ok := parseISORecord(b[p:])
		if !ok { // Einträge gehen nie über eine Sektorgrenze, der Rest ist leer
			p = (p/isoSector + 1) * isoSector
			continue
		}
		p += int(b[p])
		if len(rec.name) == 1 && rec.name[0] <= 1 { // „.“ und „..“
			continue
		}
		out = append(out, rec)
	}
	return out
}

// name ist der Dateiname ohne Versionsnummer („;1“).
func (f *ISO9660) name(rec isoRecord) string {
	n := string(rec.name)
	if i := strings.LastIndexByte(n, ';'); i >= 0 {
		n = n[:i]
	}
	return isoClean(strings.TrimSuffix(n, "."))
}

// isoClean macht aus einem Namen vom Datenträger einen, der keinen Pfad verlassen kann.
func isoClean(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 0x20 || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, n)
	if n == "" || n == "." || n == ".." {
		return "_"
	}
	return n
}

// List liefert alle Dateien und Ordner. deletedOnly: auf CDs gibt es nichts Gelöschtes.
func (f *ISO9660) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	f.Unlesbar = nil
	if deletedOnly {
		return nil, nil
	}
	var out []*FileEntry
	type job struct {
		dir   isoRecord
		path  string
		depth int
	}
	queue := []job{{f.root, "", 0}}
	seen := map[uint32]bool{f.root.lba: true} // gegen Schleifen
	budget := int64(isoMaxDirs)
	for len(queue) > 0 && len(out) < isoMaxFiles {
		j := queue[0]
		queue = queue[1:]
		b, whole := f.dirBytes(j.dir, &budget)
		records := f.records(b)
		if !whole {
			if j.depth == 0 && len(records) == 0 {
				return nil, errors.New("ISO9660: Hauptverzeichnis nicht lesbar")
			}
			f.Unlesbar = append(f.Unlesbar, "/"+strings.TrimPrefix(j.path, "/"))
		}
		var last *FileEntry // Datei, die im nächsten Eintrag weitergeht
		for _, rec := range records {
			if rec.flags&isoAssocFlag != 0 {
				continue
			}
			name := f.name(rec)
			e := &FileEntry{ID: uint64(rec.lba), Name: name, Path: j.path + "/" + name, Modified: rec.modified, Chance: "vorhanden", fs: f}
			if rec.flags&isoDirFlag != 0 {
				e.Dir = true
				out = append(out, e)
				if !seen[rec.lba] && j.depth < isoMaxDepth {
					seen[rec.lba] = true
					queue = append(queue, job{rec, e.Path, j.depth + 1})
				}
				continue
			}
			if last != nil && last.Name == name {
				e = last
			} else {
				e.extra = &isoFile{}
				out = append(out, e)
			}
			fi := e.extra.(*isoFile)
			fi.extents = append(fi.extents, isoExtent{f.off + int64(rec.lba)*f.bs, int64(rec.size)})
			e.Size += int64(rec.size)
			if rec.unit != 0 {
				e.Note = "verschachtelt abgelegt – nicht lesbar"
			}
			last = nil
			if rec.flags&isoMoreFlag != 0 {
				last = e
			}
		}
		if progress != nil {
			progress(int64(len(out)), int64(len(out)+len(queue)))
		}
	}
	return out, nil
}

// Recover schreibt den Inhalt einer Datei nach w.
func (f *ISO9660) Recover(fe *FileEntry, w io.Writer) error {
	fi, _ := fe.extra.(*isoFile)
	if fi == nil {
		return errors.New("ISO9660: keine Datei")
	}
	if fe.Note != "" {
		return fmt.Errorf("ISO9660: %s", fe.Note)
	}
	c := newContent(w, fe.Size)
	for _, x := range fi.extents {
		if err := c.copy(f.r, x.pos, x.size); err != nil {
			return err
		}
	}
	return c.finish(false)
}

func init() {
	extraOpeners["ISO9660"] = func(r ReaderAt, off int64) (Lister, error) { return OpenISO9660(r, off) }
}
