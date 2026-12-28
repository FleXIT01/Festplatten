package vdisk

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/adler32"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ordered"
	"github.com/flexit01/festplatten/internal/pack"
)

// e01Batch: So viele Chunks werden auf einmal gelesen und von einem Kern komprimiert.
const e01Batch = 64

// e01Image ist ein Abbild in Arbeit.
type e01Image struct {
	o        E01Options
	src      disk.Device
	size     int64 // Größe der Quelle in Byte
	bps      int64 // Byte je Sektor
	cs       int64 // Byte je Chunk
	w        *e01Writer
	vol      []byte // Inhalt des Abschnitts „volume“ bzw. „data“
	bad      []E01Range
	groupOff int64    // Dateiposition des laufenden Abschnitts „sectors“
	entries  []uint32 // seine Chunks
}

// e01Block sind aufeinanderfolgende Chunks auf dem Weg ins Abbild.
type e01Block struct {
	b      []byte          // aufgefüllt auf ganze Sektoren
	n      int64           // davon aus der Quelle
	hashed *sync.WaitGroup // b wird bis dahin noch für die Prüfsummen gelesen
	chunks []e01Chunk
}

type e01Chunk struct {
	data       []byte
	compressed bool
}

// CreateE01 schreibt src als forensisches EnCase-6-Abbild (.E01, .E02 …) mit
// Fallangaben, MD5 und SHA-1 im Abbild (prüfbar z. B. mit ewfverify oder EnCase).
func CreateE01(src disk.Device, path string, o E01Options) (*E01Result, error) {
	t0 := time.Now()
	m, err := newE01Image(src, path, o)
	if err != nil {
		return nil, err
	}
	res, err := m.create(t0)
	if err == nil {
		err = m.w.commit()
	}
	if err != nil {
		m.w.discard()
		return nil, err
	}
	res.Elapsed = time.Since(t0)
	return res, nil
}

func newE01Image(src disk.Device, path string, o E01Options) (*e01Image, error) {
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
	if _, err := pack.New(false, o.Level); err != nil {
		return nil, err
	}
	m := &e01Image{o: o, src: src, size: src.Size(), bps: int64(src.SectorSize()), w: &e01Writer{path: path}}
	if m.bps <= 0 {
		m.bps = 512
	}
	m.cs = int64(o.SectorsPerChunk) * m.bps
	return m, nil
}

func (m *e01Image) create(now time.Time) (*E01Result, error) {
	guid := make([]byte, 16)
	if _, err := rand.Read(guid); err != nil {
		return nil, err
	}
	sectors := (m.size + m.bps - 1) / m.bps
	chunks := (m.size + m.cs - 1) / m.cs
	m.vol = volumeSection(m.o.Meta, chunks, int64(m.o.SectorsPerChunk), m.bps, sectors, m.o.Level, guid)
	h2, h1 := m.o.Meta.headers(now)
	if err := m.w.openSegment(); err != nil {
		return nil, err
	}
	if err := m.sections(e01Section{"header2", zlibBytes(h2, 9)}, e01Section{"header2", zlibBytes(h2, 9)},
		e01Section{"header", zlibBytes(h1, 9)}, e01Section{"volume", m.vol}); err != nil {
		return nil, err
	}
	hMD5, hSHA1, hSHA256 := md5.New(), sha1.New(), sha256.New()
	if err := m.writeChunks(ordered.NewHashes(hMD5, hSHA1, hSHA256)); err != nil {
		return nil, err
	}
	md, sh := hMD5.Sum(nil), hSHA1.Sum(nil)
	if err := m.finish(md, sh); err != nil {
		return nil, err
	}
	return &E01Result{Segments: m.w.files, Bytes: m.size, MD5: hex.EncodeToString(md), SHA1: hex.EncodeToString(sh),
		SHA256: hex.EncodeToString(hSHA256.Sum(nil)), ReadErrors: m.bad}, nil
}

type e01Section struct {
	typ string
	b   []byte
}

func (m *e01Image) sections(list ...e01Section) error {
	for _, s := range list {
		if err := m.w.section(s.typ, s.b); err != nil {
			return err
		}
	}
	return nil
}

// writeChunks überträgt den Inhalt der Quelle: gelesen und geschrieben wird der Reihe nach, komprimiert auf
// allen Kernen, die Prüfsummen laufen nebenher.
func (m *e01Image) writeChunks(hashes *ordered.Hashes) error {
	defer hashes.Close()
	if err := m.startGroup(); err != nil {
		return err
	}
	batch := e01Batch * m.cs
	free := sync.Pool{New: func() interface{} { return disk.AlignedBuf(int(batch)) }}
	read := func(emit func(e01Block) bool) error {
		for off := int64(0); off < m.size; off += batch {
			if m.o.Stop != nil && atomic.LoadInt32(m.o.Stop) != 0 {
				return errors.New("abgebrochen")
			}
			k := e01Block{n: batch}
			if m.size-off < batch {
				k.n = m.size - off
			}
			buf := free.Get().([]byte)
			if err := m.read(buf[:k.n], off); err != nil {
				return err
			}
			full := (k.n + m.bps - 1) / m.bps * m.bps // E01 kennt nur ganze Sektoren
			for i := k.n; i < full; i++ {
				buf[i] = 0
			}
			k.b = buf[:full]
			k.hashed = hashes.Write(k.b) // über den Inhalt des Abbilds, also samt Auffüllung
			if !emit(k) {
				return nil
			}
		}
		return nil
	}
	write := func(k e01Block) error {
		for _, c := range k.chunks {
			if err := m.addChunk(c); err != nil {
				return err
			}
		}
		if m.o.Progress != nil {
			m.o.Progress.Add(k.n)
		}
		k.hashed.Wait()
		free.Put(k.b[:batch])
		return nil
	}
	if err := ordered.Run(ordered.Workers(), read, m.packer, write); err != nil {
		return err
	}
	return m.endGroup()
}

// read liest einen Block; bei Lesefehlern chunk- und dann sektorweise, Unlesbares wird zu Nullen und vermerkt.
func (m *e01Image) read(b []byte, off int64) error {
	if disk.ReadFull(m.src, b, off) == nil {
		return nil
	}
	n := int64(len(b))
	for p := int64(0); p < n; p += m.cs {
		c := b[p:minInt64(p+m.cs, n)]
		err := disk.ReadFull(m.src, c, off+p)
		if err == nil {
			continue
		}
		if !m.o.SkipErrors {
			return fmt.Errorf("Lesefehler bei %d: %v (mit --skip-errors überspringen)", off+p, err)
		}
		for s := int64(0); s < int64(len(c)); s += m.bps {
			sec := c[s:minInt64(s+m.bps, int64(len(c)))]
			if disk.ReadFull(m.src, sec, off+p+s) == nil {
				continue
			}
			for i := range sec {
				sec[i] = 0
			}
			m.noteBad((off + p + s) / m.bps)
		}
	}
	return nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func (m *e01Image) noteBad(sector int64) {
	if k := len(m.bad); k > 0 && m.bad[k-1].Start+m.bad[k-1].Count == sector {
		m.bad[k-1].Count++
		return
	}
	m.bad = append(m.bad, E01Range{sector, 1})
}

// packer liefert die Arbeit eines Kerns: Chunks komprimieren, wenn sie dadurch kleiner werden.
func (m *e01Image) packer() func(e01Block) e01Block {
	p, _ := pack.New(false, m.o.Level) // Stufe ist in newE01Image geprüft
	return func(k e01Block) e01Block {
		for b := k.b; len(b) > 0; {
			n := minInt64(m.cs, int64(len(b)))
			k.chunks = append(k.chunks, packE01Chunk(p, b[:n], m.o.Level))
			b = b[n:]
		}
		return k
	}
}

func packE01Chunk(p *pack.Packer, b []byte, level int) e01Chunk {
	if level > 0 {
		if z := p.Pack(b); len(z) < len(b) {
			return e01Chunk{z, true}
		}
	}
	d := make([]byte, 0, len(b)+4)
	return e01Chunk{append(append(d, b...), le32b(adler32.Checksum(b))...), false} // Daten und Adler-32
}

// addChunk schreibt einen Chunk und beginnt vorher bei Bedarf eine neue Gruppe oder ein neues Segment.
func (m *e01Image) addChunk(c e01Chunk) error {
	w, n := m.w, int64(len(c.data))
	need := n + 2*(e01DescSize+24+4*int64(len(m.entries)+1)+4) + 3*e01DescSize + 2*1128 + 300
	segmentFull := w.off+need > m.o.SegmentSize
	if segmentFull || len(m.entries) >= e01MaxTable || w.off-m.groupOff+n >= 1<<31-1 {
		if err := m.endGroup(); err != nil {
			return err
		}
		if w.off+need > m.o.SegmentSize {
			if err := m.nextSegment(); err != nil {
				return err
			}
		}
		if err := m.startGroup(); err != nil {
			return err
		}
	}
	e := uint32(w.off - m.groupOff)
	if c.compressed {
		e |= 0x80000000
	}
	m.entries = append(m.entries, e)
	return w.write(c.data)
}

func (m *e01Image) nextSegment() error {
	if err := m.w.closeSection("next"); err != nil {
		return err
	}
	if err := m.w.openSegment(); err != nil {
		return err
	}
	return m.w.section("data", m.vol)
}

func (m *e01Image) startGroup() error {
	m.groupOff, m.entries = m.w.off, m.entries[:0]
	return m.w.write(make([]byte, e01DescSize)) // Kopf wird beim Abschluss geschrieben
}

func (m *e01Image) endGroup() error {
	if len(m.entries) == 0 {
		return nil
	}
	w := m.w
	if _, err := w.f.WriteAt(descriptor("sectors", m.groupOff, w.off-m.groupOff, false), m.groupOff); err != nil {
		return err
	}
	n := len(m.entries)
	tb := make([]byte, 24+4*n+4)
	binary.LittleEndian.PutUint32(tb[0:], uint32(n))
	binary.LittleEndian.PutUint64(tb[8:], uint64(m.groupOff))
	binary.LittleEndian.PutUint32(tb[20:], adler32.Checksum(tb[:20]))
	for i, e := range m.entries {
		binary.LittleEndian.PutUint32(tb[24+4*i:], e)
	}
	binary.LittleEndian.PutUint32(tb[24+4*n:], adler32.Checksum(tb[24:24+4*n]))
	return m.sections(e01Section{"table", tb}, e01Section{"table2", tb})
}

// finish schreibt die Abschnitte nach den Daten: unlesbare Bereiche und Prüfsummen.
func (m *e01Image) finish(md, sh []byte) error {
	if m.w.seg == 1 {
		if err := m.w.section("data", m.vol); err != nil {
			return err
		}
	}
	if len(m.bad) > 0 {
		if err := m.w.section("error2", errorSection(m.bad)); err != nil {
			return err
		}
	}
	dg := make([]byte, 80)
	copy(dg, md)
	copy(dg[16:], sh)
	binary.LittleEndian.PutUint32(dg[76:], adler32.Checksum(dg[:76]))
	hs := make([]byte, 36)
	copy(hs, md)
	binary.LittleEndian.PutUint32(hs[32:], adler32.Checksum(hs[:32]))
	if err := m.sections(e01Section{"digest", dg}, e01Section{"hash", hs}); err != nil {
		return err
	}
	if err := m.w.closeSection("done"); err != nil {
		return err
	}
	return m.w.closeFile()
}

func errorSection(bad []E01Range) []byte {
	hd := make([]byte, 520)
	binary.LittleEndian.PutUint32(hd[0:], uint32(len(bad)))
	binary.LittleEndian.PutUint32(hd[516:], adler32.Checksum(hd[:516]))
	ent := make([]byte, 8*len(bad))
	for i, r := range bad {
		binary.LittleEndian.PutUint32(ent[8*i:], uint32(r.Start))
		binary.LittleEndian.PutUint32(ent[8*i+4:], uint32(r.Count))
	}
	return append(append(hd, ent...), le32b(adler32.Checksum(ent))...)
}
