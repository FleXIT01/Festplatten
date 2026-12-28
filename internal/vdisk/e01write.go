package vdisk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/adler32"
	"os"
	"runtime"
	"time"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/num"
	"github.com/flexit01/festplatten/internal/ui"
)

// E01Meta sind die Fallangaben, die in den Header des E01-Abbilds geschrieben werden
// (in EnCase, X-Ways, FTK, Autopsy u. a. sichtbar).
type E01Meta struct {
	Case, Evidence, Description, Examiner, Notes string
	Model, Serial                                string
	Physical                                     bool // Quelle ist ein physisches Laufwerk (nicht Datei)
	Removable                                    bool
	Tool                                         string // z. B. "fpt 2.1.0"
}

// E01Options steuern das Schreiben.
type E01Options struct {
	SegmentSize     int64 // Höchstgröße je Segmentdatei (Standard 1,4 GiB wie EnCase/ewfacquire)
	Level           int   // 0 = unkomprimiert, 1 = schnell (Standard), 9 = beste Kompression
	SectorsPerChunk int   // Standard 64 (32 KiB bei 512-Byte-Sektoren)
	SkipErrors      bool  // unlesbare Sektoren mit Nullen füllen und im Abbild vermerken
	Meta            E01Meta
	Progress        *ui.Progress
	Stop            *int32
}

// E01Range ist ein Bereich unlesbarer Sektoren.
type E01Range struct{ Start, Count int64 }

// E01Result beschreibt das geschriebene Abbild.
type E01Result struct {
	Segments   []string
	Bytes      int64
	MD5, SHA1  string
	SHA256     string
	ReadErrors []E01Range
	Elapsed    time.Duration
}

const (
	e01MaxTable  = 16375 // Einträge je Tabelle (EnCase 6)
	e01DescSize  = 76
	e01DefaultSS = 1503238553 // 1,4 GiB
)

var e01Sig = []byte("EVF\x09\x0d\x0a\xff\x00")

// e01Writer schreibt Abschnitte in Segmentdateien.
type e01Writer struct {
	path    string
	f       *os.File
	off     int64
	seg     int
	files   []string
	created []string
}

func le32b(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }

func (w *e01Writer) openSegment() error {
	if err := w.closeFile(); err != nil {
		return err
	}
	w.seg++
	if w.seg > 14971 { // E01…ZZZ
		return errors.New("zu viele Segmente – größere Segmentgröße wählen")
	}
	name := ewfSegmentName(w.path, w.seg)
	f, err := os.OpenFile(name+segTemp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	w.f, w.off = f, 0
	w.files = append(w.files, name)
	hdr := append(append([]byte{}, e01Sig...), 0x01, 0, 0, 0, 0)
	binary.LittleEndian.PutUint16(hdr[9:], uint16(w.seg))
	return w.write(hdr)
}

// closeFile sichert und schließt das laufende Segment.
func (w *e01Writer) closeFile() error {
	if w.f == nil {
		return nil
	}
	err := w.f.Sync()
	if cerr := w.f.Close(); err == nil {
		err = cerr
	}
	w.f = nil
	return err
}

// segTemp hängt an jedem Segment, bis das ganze Abbild geschrieben ist.
const segTemp = ".fpt-neu"

// commit gibt den fertigen Segmenten ihre Namen, das erste zuletzt: Ohne .E01 ist der Satz erkennbar unfertig.
func (w *e01Writer) commit() error {
	for i := len(w.files) - 1; i >= 0; i-- {
		if err := os.Rename(w.files[i]+segTemp, w.files[i]); err != nil {
			return err
		}
	}
	return nil
}

// discard entfernt nach einem Fehler alle Segmente.
func (w *e01Writer) discard() {
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
	for _, f := range w.files {
		os.Remove(f + segTemp)
	}
}

func (w *e01Writer) write(b []byte) error {
	n, err := w.f.Write(b)
	w.off += int64(n)
	return err
}

// descriptor erzeugt einen Abschnittskopf; next = Beginn des nächsten Abschnitts.
func descriptor(typ string, start, size int64, last bool) []byte {
	d := make([]byte, e01DescSize)
	copy(d, typ)
	next := start + size
	if last {
		next, size = start, 0 // „done“/„next“ zeigen auf sich selbst
	}
	binary.LittleEndian.PutUint64(d[16:], uint64(next))
	binary.LittleEndian.PutUint64(d[24:], uint64(size))
	binary.LittleEndian.PutUint32(d[72:], adler32.Checksum(d[:72]))
	return d
}

func (w *e01Writer) section(typ string, payload []byte) error {
	if err := w.write(descriptor(typ, w.off, int64(e01DescSize+len(payload)), false)); err != nil {
		return err
	}
	return w.write(payload)
}

func (w *e01Writer) closeSection(typ string) error {
	return w.write(descriptor(typ, w.off, 0, true))
}

func zlibBytes(b []byte, level int) []byte {
	var buf bytes.Buffer
	if level < 1 {
		level = 1
	}
	zw, _ := zlib.NewWriterLevel(&buf, level)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}

func e01UTF16(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2+2*len(u))
	b[0], b[1] = 0xFF, 0xFE
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2+2*i:], c)
	}
	return b
}

func e01Clean(s string) string {
	return string(bytes.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, []byte(s)))
}

// headers liefert die Inhalte von header2 (UTF-16) und header (ASCII) wie EnCase 6.
func (m E01Meta) headers(t time.Time) (h2, h1 []byte) {
	c := e01Clean
	osName := runtime.GOOS
	ep := fmt.Sprint(t.Unix())
	s2 := "3\nmain\na\tc\tn\te\tt\tmd\tsn\tav\tov\tm\tu\tp\tdc\n" +
		c(m.Description) + "\t" + c(m.Case) + "\t" + c(m.Evidence) + "\t" + c(m.Examiner) + "\t" + c(m.Notes) + "\t" +
		c(m.Model) + "\t" + c(m.Serial) + "\t" + c(m.Tool) + "\t" + osName + "\t" + ep + "\t" + ep + "\t0\t\n\n" +
		"srce\n0\t1\np\tn\tid\tev\ttb\tlo\tpo\tah\tgu\taq\n0\t0\n\t\t\t\t\t-1\t-1\t\t\t\n\n" +
		"sub\n0\t1\np\tn\tid\tnu\tco\tgu\n0\t0\n\t\t\t\t1\t\n\n"
	ts := fmt.Sprintf("%d %d %d %d %d %d", t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second())
	ascii := func(s string) string { // header (EnCase 1–4) ist reines ASCII
		b := []byte{}
		for _, r := range s {
			if r < 128 {
				b = append(b, byte(r))
			} else {
				b = append(b, '?')
			}
		}
		return string(b)
	}
	s1 := "1\r\nmain\r\nc\tn\ta\te\tt\tav\tov\tm\tu\tp\r\n" +
		ascii(c(m.Case)+"\t"+c(m.Evidence)+"\t"+c(m.Description)+"\t"+c(m.Examiner)+"\t"+c(m.Notes)+"\t"+c(m.Tool)) +
		"\t" + osName + "\t" + ts + "\t" + ts + "\t0\r\n\r\n"
	return e01UTF16(s2), []byte(s1)
}

func volumeSection(m E01Meta, chunks, spc, bps int64, sectors int64, level int, guid []byte) []byte {
	v := make([]byte, 1052)
	if !m.Removable {
		v[0] = 0x01 // fest eingebaut
	}
	binary.LittleEndian.PutUint32(v[4:], uint32(chunks))
	binary.LittleEndian.PutUint32(v[8:], uint32(spc))
	binary.LittleEndian.PutUint32(v[12:], uint32(bps))
	binary.LittleEndian.PutUint64(v[16:], uint64(sectors))
	v[36] = 0x01 // Abbild
	if m.Physical {
		v[36] |= 0x02
	}
	switch {
	case level <= 0:
		v[52] = 0
	case level >= 6:
		v[52] = 2
	default:
		v[52] = 1
	}
	binary.LittleEndian.PutUint32(v[56:], uint32(spc)) // Fehler-Granularität
	copy(v[64:80], guid)
	binary.LittleEndian.PutUint32(v[1048:], adler32.Checksum(v[:1048]))
	return v
}

// E01StoredHashes liest die im Abbild gespeicherten Hashwerte (digest/hash-Abschnitt)
// und die vermerkten Lesefehler aus allen Segmenten.
func E01StoredHashes(path string) (md5hex, sha1hex string, errs []E01Range, err error) {
	for seg := 1; seg < 15000; seg++ {
		name := path
		if seg > 1 {
			name = ewfSegmentName(path, seg)
		}
		f, e := os.Open(name)
		if e != nil {
			return "", "", nil, fmt.Errorf("Segment %d: %v", seg, e)
		}
		st, _ := f.Stat()
		size := st.Size()
		off := int64(13)
		last := false
		for off+e01DescSize <= size {
			d := make([]byte, e01DescSize)
			if readFull(f, d, off) != nil {
				break
			}
			typ := string(bytes.TrimRight(d[:16], "\x00"))
			next := int64(binary.LittleEndian.Uint64(d[16:]))
			switch typ {
			case "digest":
				b := make([]byte, 36)
				if readFull(f, b, off+e01DescSize) == nil {
					md5hex, sha1hex = hex.EncodeToString(b[:16]), hex.EncodeToString(b[16:36])
				}
			case "hash":
				b := make([]byte, 16)
				if readFull(f, b, off+e01DescSize) == nil && md5hex == "" {
					md5hex = hex.EncodeToString(b)
				}
			case "error2":
				h := make([]byte, 4)
				if readFull(f, h, off+e01DescSize) == nil {
					n := num.Len(binary.LittleEndian.Uint32(h))
					if n > 0 && n < 1<<20 {
						ent := make([]byte, 8*n)
						if readFull(f, ent, off+e01DescSize+520) == nil {
							for i := 0; i < n; i++ {
								errs = append(errs, E01Range{int64(binary.LittleEndian.Uint32(ent[8*i:])), int64(binary.LittleEndian.Uint32(ent[8*i+4:]))})
							}
						}
					}
				}
			case "done":
				last = true
			}
			if typ == "done" || typ == "next" || next <= off {
				break
			}
			off = next
		}
		f.Close()
		if last {
			if md5hex == "" {
				return "", "", errs, errors.New("Abbild enthält keine gespeicherten Hashwerte")
			}
			return md5hex, sha1hex, errs, nil
		}
	}
	return "", "", nil, errors.New("kein „done“-Abschnitt gefunden – Abbild unvollständig")
}
