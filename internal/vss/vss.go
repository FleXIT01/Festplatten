// Package vss liest Windows-Volumeschattenkopien (Volume Shadow Copy, „Vorherige Versionen“)
// eines NTFS-Volumes: Katalog, Stores und Blocklisten. Jede Schattenkopie wird als nur lesbares
// Gerät bereitgestellt, das den Stand des Volumes zum Zeitpunkt der Schattenkopie zeigt.
//
// Umgesetzt nach der Lese-Logik von libvshadow (Joachim Metz, LGPL): Blöcke zu 16 KiB, die nach
// der Schattenkopie überschrieben wurden, liegen im Store; Weiterleitungen verweisen auf neuere
// Stores; Überlagerungen ersetzen einzelne 512-Byte-Sektoren.
//
// Quelle in allen Befehlen: vss:VOLUME#N  (N = 1 für die älteste Schattenkopie; VOLUME ist eine
// NTFS-Partition, ein Image davon oder ein ganzes Laufwerk – dann wird die erste Partition mit
// Schattenkopien gewählt).
package vss

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

// GUID {3808876b-c176-4e48-b7ae-04046e6cc752} in der Byte-Reihenfolge auf dem Datenträger
var vssID = []byte{0x6b, 0x87, 0x08, 0x38, 0x76, 0xc1, 0x48, 0x4e, 0xb7, 0xae, 0x04, 0x04, 0x6e, 0x6c, 0xc7, 0x52}

const (
	headerOffset = 0x1e00
	blockSize    = 0x4000 // 16 KiB
	flagForward  = 0x1
	flagOverlay  = 0x2
	flagNotUsed  = 0x4
)

type descriptor struct {
	orig, rel, off int64
	flags, bitmap  uint32
}

// Store ist eine Schattenkopie.
type Store struct {
	Index      int // 1 = älteste
	ID         string
	Created    time.Time
	VolumeSize int64
	listOff    int64
	base       map[int64]descriptor   // je Block (Original-Offset): vollständiger bzw. weitergeleiteter Block
	overlay    map[int64][]descriptor // je Block: Überlagerungen einzelner Sektoren
}

// Volume ist ein NTFS-Volume mit Schattenkopien.
type Volume struct {
	r      io.ReaderAt
	Stores []*Store
	size   int64
}

func guid(b []byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint16(b[4:]), binary.LittleEndian.Uint16(b[6:]), b[8:10], b[10:16])
}

func filetime(v uint64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, (int64(v)-116444736000000000)*100)
}

// Has meldet, ob am Volume-Anfang off ein VSS-Kopf liegt.
func Has(r io.ReaderAt, off int64) bool {
	h := make([]byte, 32)
	if _, err := r.ReadAt(h, off+headerOffset); err != nil {
		return false
	}
	return bytes.Equal(h[:16], vssID) && binary.LittleEndian.Uint32(h[20:]) == 1
}

// Open liest Katalog und Stores des Volumes r (Volume beginnt bei 0).
func Open(r io.ReaderAt, volSize int64) (*Volume, error) {
	h := make([]byte, 128)
	if _, err := r.ReadAt(h, headerOffset); err != nil {
		return nil, err
	}
	if !bytes.Equal(h[:16], vssID) || binary.LittleEndian.Uint32(h[20:]) != 1 {
		return nil, errors.New("keine Schattenkopien auf diesem Volume (kein VSS-Kopf)")
	}
	v := &Volume{r: r, size: volSize}
	cat := int64(binary.LittleEndian.Uint64(h[48:]))
	if cat == 0 {
		return v, nil // VSS eingerichtet, aber keine Schattenkopie vorhanden
	}
	byID := map[string]*Store{}
	var order []*Store
	seen := map[int64]bool{}
	for blk := cat; blk != 0 && !seen[blk] && len(seen) < 1024; {
		seen[blk] = true
		b := make([]byte, blockSize)
		if _, err := r.ReadAt(b, blk); err != nil {
			return nil, fmt.Errorf("VSS-Katalog bei %d: %v", blk, err)
		}
		if !bytes.Equal(b[:16], vssID) || binary.LittleEndian.Uint32(b[20:]) != 2 {
			return nil, fmt.Errorf("VSS-Katalog bei %d beschädigt", blk)
		}
		for e := 128; e+128 <= blockSize; e += 128 {
			ent := b[e : e+128]
			typ := binary.LittleEndian.Uint64(ent)
			if typ != 2 && typ != 3 {
				continue
			}
			id := guid(ent[16:32])
			s := byID[id]
			if s == nil {
				s = &Store{ID: id}
				byID[id] = s
				order = append(order, s)
			}
			if typ == 2 {
				s.VolumeSize = int64(binary.LittleEndian.Uint64(ent[8:]))
				s.Created = filetime(binary.LittleEndian.Uint64(ent[48:]))
			} else {
				s.listOff = int64(binary.LittleEndian.Uint64(ent[8:]))
			}
		}
		blk = int64(binary.LittleEndian.Uint64(b[40:]))
	}
	// älteste zuerst (wie in „Vorherige Versionen“)
	sort.SliceStable(order, func(i, j int) bool { return order[i].Created.Before(order[j].Created) })
	for i, s := range order {
		s.Index = i + 1
		if s.listOff == 0 {
			return nil, fmt.Errorf("Schattenkopie %s ohne Blockliste", s.ID)
		}
		if err := v.readBlockList(s); err != nil {
			return nil, err
		}
		v.Stores = append(v.Stores, s)
	}
	return v, nil
}

func (v *Volume) readBlockList(s *Store) error {
	s.base, s.overlay = map[int64]descriptor{}, map[int64][]descriptor{}
	seen := map[int64]bool{}
	for blk := s.listOff; blk != 0 && !seen[blk] && len(seen) < 1<<16; {
		seen[blk] = true
		b := make([]byte, blockSize)
		if _, err := v.r.ReadAt(b, blk); err != nil {
			return fmt.Errorf("VSS-Blockliste bei %d: %v", blk, err)
		}
		if !bytes.Equal(b[:16], vssID) || binary.LittleEndian.Uint32(b[20:]) != 3 {
			return fmt.Errorf("VSS-Blockliste bei %d beschädigt", blk)
		}
		for e := 128; e+32 <= blockSize; e += 32 {
			d := descriptor{orig: int64(binary.LittleEndian.Uint64(b[e:])), rel: int64(binary.LittleEndian.Uint64(b[e+8:])),
				off: int64(binary.LittleEndian.Uint64(b[e+16:])), flags: binary.LittleEndian.Uint32(b[e+24:]), bitmap: binary.LittleEndian.Uint32(b[e+28:])}
			if d.orig == 0 && d.rel == 0 && d.off == 0 && d.flags == 0 {
				continue
			}
			if d.flags&flagNotUsed != 0 || d.orig%blockSize != 0 {
				continue
			}
			if d.flags&flagOverlay != 0 {
				s.overlay[d.orig] = append(s.overlay[d.orig], d)
			} else {
				s.base[d.orig] = d
			}
		}
		blk = int64(binary.LittleEndian.Uint64(b[40:]))
	}
	return nil
}

// readSector liest den 512-Byte-Sektor bei off (Volume-Offset) so, wie er zur Zeit von Store
// idx (0-basiert) war: zuerst dieser Store, dann die neueren, zuletzt das aktuelle Volume.
func (v *Volume) readSector(p []byte, off int64, idx, depth int) error {
	if depth > 64 {
		return errors.New("VSS: Weiterleitungskette zu lang")
	}
	blk, in := off-off%blockSize, off%blockSize
	for i := idx; i < len(v.Stores); i++ {
		s := v.Stores[i]
		sec := uint(in / 512)
		for j := len(s.overlay[blk]) - 1; j >= 0; j-- { // jüngste Überlagerung gewinnt
			o := s.overlay[blk][j]
			if sec < 32 && o.bitmap&(1<<sec) != 0 {
				_, err := v.r.ReadAt(p, o.off+in)
				return err
			}
		}
		d, ok := s.base[blk]
		if !ok {
			continue
		}
		if d.flags&flagForward != 0 { // Daten liegen dort, wohin der neuere Stand weiterleitet
			return v.readSector(p, d.rel+in, i+1, depth+1)
		}
		_, err := v.r.ReadAt(p, d.off+in)
		return err
	}
	_, err := v.r.ReadAt(p, off)
	return err
}

// Snapshot ist eine Schattenkopie als Gerät.
type Snapshot struct {
	v     *Volume
	idx   int
	size  int64
	name  string
	close func()
}

// Snapshot öffnet Schattenkopie n (1 = älteste).
func (v *Volume) Snapshot(n int) (*Snapshot, error) {
	if n < 1 || n > len(v.Stores) {
		return nil, fmt.Errorf("Schattenkopie %d gibt es nicht (vorhanden: %d)", n, len(v.Stores))
	}
	size := v.Stores[n-1].VolumeSize
	if size <= 0 || (v.size > 0 && size > v.size) {
		size = v.size
	}
	return &Snapshot{v: v, idx: n - 1, size: size}, nil
}

func (s *Snapshot) ReadAt(p []byte, off int64) (int, error) {
	if off >= s.size {
		return 0, io.EOF
	}
	n := 0
	sec := make([]byte, 512)
	for n < len(p) && off < s.size {
		so := off - off%512
		if err := s.v.readSector(sec, so, s.idx, 0); err != nil && err != io.EOF {
			return n, err
		}
		k := copy(p[n:], sec[off-so:])
		n += k
		off += int64(k)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (s *Snapshot) WriteAt([]byte, int64) (int, error) {
	return 0, errors.New("Schattenkopien sind nur lesbar")
}
func (s *Snapshot) Size() int64             { return s.size }
func (s *Snapshot) SectorSize() int         { return 512 }
func (s *Snapshot) PhysicalSectorSize() int { return 512 }
func (s *Snapshot) Sync() error             { return nil }
func (s *Snapshot) Path() string            { return s.name }
func (s *Snapshot) IsFile() bool            { return true }
func (s *Snapshot) Direct() bool            { return false }
func (s *Snapshot) Fd() uintptr             { return 0 }
func (s *Snapshot) Close() error {
	if s.close != nil {
		s.close()
		s.close = nil
	}
	return nil
}

// offsetReader liest ab einem festen Offset (Partition im ganzen Laufwerk).
type offsetReader struct {
	d   disk.Device
	off int64
}

func (o offsetReader) ReadAt(p []byte, off int64) (int, error) { return o.d.ReadAt(p, o.off+off) }

// Locate findet das Volume mit Schattenkopien: direkt am Anfang oder in einer Partition (MBR/GPT).
func Locate(d disk.Device) (start, size int64, err error) {
	r := disk.NewAlignedReader(d)
	if Has(r, 0) {
		return 0, d.Size(), nil
	}
	for _, p := range partitions(r, d.Size()) {
		if Has(r, p[0]) {
			return p[0], p[1], nil
		}
	}
	return 0, 0, errors.New("keine Schattenkopien gefunden (weder am Volume-Anfang noch in einer Partition)")
}

// partitions liest MBR/GPT knapp selbst (ohne Abhängigkeit vom Partitionspaket).
func partitions(r io.ReaderAt, size int64) [][2]int64 {
	b := make([]byte, 512*34)
	if _, err := r.ReadAt(b, 0); err != nil && err != io.EOF {
		return nil
	}
	var out [][2]int64
	if string(b[512:520]) == "EFI PART" {
		n := num.Len(binary.LittleEndian.Uint32(b[512+80:]))
		es := num.Len(binary.LittleEndian.Uint32(b[512+84:]))
		lba := int64(binary.LittleEndian.Uint64(b[512+72:]))
		if es < 128 || es > 4096 || n > 256 { // sonst fordert eine beschädigte Tabelle bis zu 1 TB Speicher an
			return nil
		}
		t := make([]byte, n*es)
		r.ReadAt(t, lba*512)
		for i := 0; i < n; i++ {
			e := t[i*es:]
			s, l := int64(binary.LittleEndian.Uint64(e[32:])), int64(binary.LittleEndian.Uint64(e[40:]))
			if s > 0 && l >= s {
				out = append(out, [2]int64{s * 512, (l - s + 1) * 512})
			}
		}
		return out
	}
	if b[510] == 0x55 && b[511] == 0xAA {
		for i := 0; i < 4; i++ {
			e := b[446+16*i:]
			s, n := int64(binary.LittleEndian.Uint32(e[8:])), int64(binary.LittleEndian.Uint32(e[12:]))
			if e[4] != 0 && e[4] != 0xEE && s > 0 && n > 0 {
				out = append(out, [2]int64{s * 512, n * 512})
			}
		}
	}
	return out
}

// OpenSource öffnet ein Gerät/Image und liefert dessen Schattenkopien.
func OpenSource(src disk.Device) (*Volume, error) {
	start, size, err := Locate(src)
	if err != nil {
		return nil, err
	}
	return Open(offsetReader{src, start}, size)
}

func init() {
	disk.RegisterScheme("vss:", func(spec string, o disk.OpenOptions) (disk.Device, error) {
		s := strings.TrimPrefix(spec, "vss:")
		i := strings.LastIndex(s, "#")
		if i < 0 {
			return nil, errors.New("Schattenkopie-Angabe: vss:VOLUME#N (N = 1 für die älteste; Liste: fpt vss list VOLUME)")
		}
		n, err := strconv.Atoi(s[i+1:])
		if err != nil {
			return nil, fmt.Errorf("ungültige Schattenkopie-Nummer %q", s[i+1:])
		}
		d, err := disk.Open(s[:i], disk.OpenOptions{})
		if err != nil {
			return nil, err
		}
		v, err := OpenSource(d)
		if err != nil {
			d.Close()
			return nil, err
		}
		snap, err := v.Snapshot(n)
		if err != nil {
			d.Close()
			return nil, err
		}
		snap.name, snap.close = spec, func() { d.Close() }
		return snap, nil
	})
}
