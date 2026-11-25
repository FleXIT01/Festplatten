package vdisk

import (
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"hash/adler32"
	"os"
	"runtime"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/disk"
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
	if w.f != nil {
		if err := w.f.Close(); err != nil {
			return err
		}
	}
	w.seg++
	if w.seg > 14971 { // E01…ZZZ
		return errors.New("zu viele Segmente – größere Segmentgröße wählen")
	}
	name := ewfSegmentName(w.path, w.seg)
	f, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	w.f, w.off = f, 0
	w.files = append(w.files, name)
	hdr := append(append([]byte{}, e01Sig...), 0x01, 0, 0, 0, 0)
	binary.LittleEndian.PutUint16(hdr[9:], uint16(w.seg))
	return w.write(hdr)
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

// CreateE01 schreibt src als forensisches EnCase-6-Abbild (.E01, .E02 …) mit
// Fallangaben, MD5 und SHA-1 im Abbild (prüfbar z. B. mit ewfverify oder EnCase).
func CreateE01(src disk.Device, path string, o E01Options) (*E01Result, error) {
	t0 := time.Now()
	if o.SegmentSize <= 0 {
		o.SegmentSize = e01DefaultSS
	}
	if o.SegmentSize < 1<<20 {
		return nil, errors.New("Segmentgröße mindestens 1 MiB")
	}
	if o.SectorsPerChunk <= 0 {
		o.SectorsPerChunk = 64
	}
	if o.Level < 0 {
		o.Level = 0
	}
	bps := int64(src.SectorSize())
	if bps <= 0 {
		bps = 512
	}
	spc := int64(o.SectorsPerChunk)
	cs := spc * bps
	size := src.Size()
	sectors := size / bps
	if size%bps != 0 {
		sectors++
	}
	nChunks := (sectors + spc - 1) / spc
	guid := make([]byte, 16)
	_, _ = rand.Read(guid)
	vol := volumeSection(o.Meta, nChunks, spc, bps, sectors, o.Level, guid)
	h2, h1 := o.Meta.headers(time.Now())

	w := &e01Writer{path: path}
	res := &E01Result{}
	fail := func(err error) (*E01Result, error) {
		if w.f != nil {
			w.f.Close()
		}
		for _, f := range w.files {
			os.Remove(f)
		}
		return nil, err
	}
	if err := w.openSegment(); err != nil {
		return fail(err)
	}
	for _, s := range []struct {
		typ string
		b   []byte
	}{{"header2", zlibBytes(h2, 9)}, {"header2", zlibBytes(h2, 9)}, {"header", zlibBytes(h1, 9)}, {"volume", vol}} {
		if err := w.section(s.typ, s.b); err != nil {
			return fail(err)
		}
	}
	hMD5, hSHA1, hSHA256 := md5.New(), sha1.New(), sha256.New()
	hashes := []hash.Hash{hMD5, hSHA1, hSHA256}
	buf := make([]byte, cs)
	var errRanges []E01Range
	// Puffer der laufenden „sectors“-Gruppe
	var groupStart int64 // Dateiposition des sectors-Abschnitts
	var entries []uint32
	var groupBytes int64
	startGroup := func() error {
		groupStart = w.off
		entries, groupBytes = entries[:0], 0
		return w.write(make([]byte, e01DescSize)) // Kopf wird beim Abschluss geschrieben
	}
	endGroup := func() error {
		if len(entries) == 0 {
			return nil
		}
		end := w.off
		if _, err := w.f.WriteAt(descriptor("sectors", groupStart, end-groupStart, false), groupStart); err != nil {
			return err
		}
		tb := make([]byte, 24+4*len(entries)+4)
		binary.LittleEndian.PutUint32(tb[0:], uint32(len(entries)))
		binary.LittleEndian.PutUint64(tb[8:], uint64(groupStart))
		binary.LittleEndian.PutUint32(tb[20:], adler32.Checksum(tb[:20]))
		for i, e := range entries {
			binary.LittleEndian.PutUint32(tb[24+4*i:], e)
		}
		binary.LittleEndian.PutUint32(tb[24+4*len(entries):], adler32.Checksum(tb[24:24+4*len(entries)]))
		if err := w.section("table", tb); err != nil {
			return err
		}
		return w.section("table2", tb)
	}
	if err := startGroup(); err != nil {
		return fail(err)
	}
	for c := int64(0); c < nChunks; c++ {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			return fail(errors.New("abgebrochen"))
		}
		off := c * cs
		n := cs
		if off+n > size {
			n = size - off
		}
		b := buf[:n]
		if err := disk.ReadFull(src, b, off); err != nil {
			if !o.SkipErrors {
				return fail(fmt.Errorf("Lesefehler bei %d: %v (mit --skip-errors überspringen)", off, err))
			}
			for s := int64(0); s < n; s += bps { // sektorweise, Unlesbares mit Nullen
				e := s + bps
				if e > n {
					e = n
				}
				if disk.ReadFull(src, b[s:e], off+s) != nil {
					for i := s; i < e; i++ {
						b[i] = 0
					}
					sec := (off + s) / bps
					if k := len(errRanges); k > 0 && errRanges[k-1].Start+errRanges[k-1].Count == sec {
						errRanges[k-1].Count++
					} else {
						errRanges = append(errRanges, E01Range{sec, 1})
					}
				}
			}
		}
		if n < cs { // letzter Chunk: auf volle Sektoren auffüllen (E01 kennt nur ganze Sektoren)
			full := ((n + bps - 1) / bps) * bps
			for i := n; i < full; i++ {
				buf[i] = 0
			}
			b = buf[:full]
		}
		for _, h := range hashes { // Hashwerte über den Abbild-Inhalt (inkl. Auffüllung)
			h.Write(b)
		}
		var data []byte
		compressed := false
		if o.Level > 0 {
			z := zlibBytes(b, o.Level)
			if len(z) < len(b) {
				data, compressed = z, true
			}
		}
		if !compressed { // unkomprimiert: Daten + Adler-32
			data = append(append([]byte{}, b...), le32b(adler32.Checksum(b))...)
		}
		// neue Gruppe bzw. neues Segment nötig?
		need := int64(len(data)) + 2*(e01DescSize+24+4*int64(len(entries)+1)+4) + 3*e01DescSize + 2*1128 + 300
		if len(entries) >= e01MaxTable || w.off-groupStart+int64(len(data)) >= 1<<31-1 || w.off+need > o.SegmentSize {
			if err := endGroup(); err != nil {
				return fail(err)
			}
			if w.off+need > o.SegmentSize {
				if err := w.closeSection("next"); err != nil {
					return fail(err)
				}
				if err := w.openSegment(); err != nil {
					return fail(err)
				}
				if err := w.section("data", vol); err != nil {
					return fail(err)
				}
			}
			if err := startGroup(); err != nil {
				return fail(err)
			}
		}
		e := uint32(w.off - groupStart)
		if compressed {
			e |= 0x80000000
		}
		entries = append(entries, e)
		groupBytes += int64(len(data))
		if err := w.write(data); err != nil {
			return fail(err)
		}
		res.Bytes += n
		if o.Progress != nil {
			o.Progress.Add(n)
		}
	}
	if err := endGroup(); err != nil {
		return fail(err)
	}
	if w.seg == 1 {
		if err := w.section("data", vol); err != nil {
			return fail(err)
		}
	}
	if len(errRanges) > 0 { // error2: unlesbare Bereiche
		hd := make([]byte, 520)
		binary.LittleEndian.PutUint32(hd[0:], uint32(len(errRanges)))
		binary.LittleEndian.PutUint32(hd[516:], adler32.Checksum(hd[:516]))
		ent := make([]byte, 8*len(errRanges))
		for i, r := range errRanges {
			binary.LittleEndian.PutUint32(ent[8*i:], uint32(r.Start))
			binary.LittleEndian.PutUint32(ent[8*i+4:], uint32(r.Count))
		}
		pl := append(append(hd, ent...), le32b(adler32.Checksum(ent))...)
		if err := w.section("error2", pl); err != nil {
			return fail(err)
		}
	}
	md, sh := hMD5.Sum(nil), hSHA1.Sum(nil)
	dg := make([]byte, 80)
	copy(dg, md)
	copy(dg[16:], sh)
	binary.LittleEndian.PutUint32(dg[76:], adler32.Checksum(dg[:76]))
	hs := make([]byte, 36)
	copy(hs, md)
	binary.LittleEndian.PutUint32(hs[32:], adler32.Checksum(hs[:32]))
	for _, s := range []struct {
		typ string
		b   []byte
	}{{"digest", dg}, {"hash", hs}} {
		if err := w.section(s.typ, s.b); err != nil {
			return fail(err)
		}
	}
	if err := w.closeSection("done"); err != nil {
		return fail(err)
	}
	if err := w.f.Close(); err != nil {
		w.f = nil
		return fail(err)
	}
	w.f = nil
	res.Segments = w.files
	res.MD5, res.SHA1, res.SHA256 = hex.EncodeToString(md), hex.EncodeToString(sh), hex.EncodeToString(hSHA256.Sum(nil))
	res.ReadErrors = errRanges
	res.Elapsed = time.Since(t0)
	return res, nil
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
					n := int(binary.LittleEndian.Uint32(h))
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
