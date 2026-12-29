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

	rockRidge, joliet bool
	skip              int // so viele Bytes gehen den Rock-Ridge-Feldern voran

	// Unlesbar nennt nach List die Ordner, in denen Einträge fehlen können. AusUDF: gezeigt wird das
	// UDF-Verzeichnis, weil dort mehr steht; UDFFehler: es gibt eines, es war aber nicht ganz lesbar.
	Unlesbar  []string
	AusUDF    bool
	UDFFehler error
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

type isoFile struct {
	extents     []isoExtent
	interleaved bool
}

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
	f.chooseNames()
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

// discName macht aus einem Namen vom Datenträger einen, der keinen Pfad verlassen kann.
func discName(n string) string {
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

// isoList sammelt die Einträge beim Durchgehen der Ordner.
type isoList struct {
	f      *ISO9660
	out    []*FileEntry
	queue  []isoJob
	seen   map[uint32]bool // gegen Schleifen
	hidden map[*FileEntry]bool
	budget int64
}

type isoJob struct {
	dir   isoRecord
	entry *FileEntry // nil beim Hauptverzeichnis
	depth int
}

// List liefert alle Dateien und Ordner. deletedOnly: auf CDs gibt es nichts Gelöschtes.
func (f *ISO9660) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	f.Unlesbar, f.AusUDF, f.UDFFehler = nil, false, nil
	if deletedOnly {
		return nil, nil
	}
	l := &isoList{f: f, queue: []isoJob{{dir: f.root}}, seen: map[uint32]bool{f.root.lba: true}, hidden: map[*FileEntry]bool{}, budget: isoMaxDirs}
	for len(l.queue) > 0 && len(l.out) < isoMaxFiles {
		j := l.queue[0]
		l.queue = l.queue[1:]
		if err := l.directory(j); err != nil {
			return nil, err
		}
		if progress != nil {
			progress(int64(len(l.out)), int64(len(l.out)+len(l.queue)))
		}
	}
	out := l.out[:0]
	for _, e := range l.out {
		if !l.hidden[e] {
			out = append(out, e)
		}
	}
	return f.fuller(out), nil
}

// directory liest einen Ordner und nimmt seine Einträge auf.
func (l *isoList) directory(j isoJob) error {
	path := ""
	if j.entry != nil {
		path = j.entry.Path
	}
	b, whole := l.f.dirBytes(j.dir, &l.budget)
	records := l.f.records(b)
	if !whole {
		if j.entry == nil && len(records) == 0 {
			return errors.New("ISO9660: Hauptverzeichnis nicht lesbar")
		}
		l.f.Unlesbar = append(l.f.Unlesbar, "/"+strings.TrimPrefix(path, "/"))
	}
	var last *FileEntry // Datei, die im nächsten Eintrag weitergeht
	moved := 0
	for _, rec := range records {
		x := l.f.extra(rec)
		if x.relocated { // gehört an eine andere Stelle, dort steht ein Verweis
			moved++
			continue
		}
		if rec.flags&isoAssocFlag != 0 || isoSpecial(x.mode) {
			continue
		}
		last = l.entry(j, path, rec, x, last)
	}
	if moved > 0 && moved == len(records) && j.entry != nil {
		l.hidden[j.entry] = true // nur der Ablageplatz für verlegte Ordner
	}
	return nil
}

// isoSpecial: Geräte, Pipes und Sockets sind keine Dateien.
func isoSpecial(mode uint32) bool {
	switch mode & 0xF000 {
	case 0x1000, 0x2000, 0x6000, 0xC000:
		return true
	}
	return false
}

// entry nimmt einen Eintrag auf. Rückgabe: die Datei, falls sie im nächsten Eintrag weitergeht.
func (l *isoList) entry(j isoJob, path string, rec isoRecord, x isoExtra, last *FileEntry) *FileEntry {
	name := l.f.name(rec, x)
	e := &FileEntry{ID: uint64(rec.lba), Name: name, Path: path + "/" + name, Modified: rec.modified, Chance: "vorhanden", fs: l.f}
	if x.child != 0 {
		if dir, ok := l.f.movedDir(x.child); ok {
			dir.modified = rec.modified
			rec, e.ID = dir, uint64(dir.lba)
		} else {
			l.f.Unlesbar = append(l.f.Unlesbar, e.Path)
		}
	}
	if rec.flags&isoDirFlag != 0 {
		e.Dir = true
		l.out = append(l.out, e)
		if !l.seen[rec.lba] && j.depth < isoMaxDepth {
			l.seen[rec.lba] = true
			l.queue = append(l.queue, isoJob{rec, e, j.depth + 1})
		}
		return nil
	}
	if x.link != "" { // nie folgen: gezeigt und gerettet wird nur das Ziel als Text
		e.Resident, e.Size, e.Note = []byte(x.link), int64(len(x.link)), "Verknüpfung → "+x.link
		l.out = append(l.out, e)
		return nil
	}
	if last != nil && last.Name == name {
		e = last
	} else {
		e.extra = &isoFile{}
		l.out = append(l.out, e)
	}
	fi := e.extra.(*isoFile)
	fi.extents = append(fi.extents, isoExtent{l.f.off + int64(rec.lba)*l.f.bs, int64(rec.size)})
	e.Size += int64(rec.size)
	if rec.unit != 0 {
		fi.interleaved = true
		e.Note = "verschachtelt abgelegt – nicht lesbar"
	}
	if rec.flags&isoMoreFlag != 0 {
		return e
	}
	return nil
}

// Position liefert, wo der Inhalt einer Datei liegt, wenn er in einem Stück steht.
func (f *ISO9660) Position(fe *FileEntry) (off int64, ok bool) {
	fi, _ := fe.extra.(*isoFile)
	if fi == nil || fi.interleaved || len(fi.extents) != 1 {
		return 0, false
	}
	return fi.extents[0].pos, true
}

// Recover schreibt den Inhalt einer Datei nach w.
func (f *ISO9660) Recover(fe *FileEntry, w io.Writer) error {
	if fe.Resident != nil {
		_, err := w.Write(fe.Resident)
		return err
	}
	if u, ok := fe.extra.(*udfFile); ok {
		return f.recoverUDF(fe, u, w)
	}
	fi, _ := fe.extra.(*isoFile)
	if fi == nil {
		return errors.New("ISO9660: keine Datei")
	}
	if fi.interleaved {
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
