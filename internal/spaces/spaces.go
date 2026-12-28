// Package spaces liest Windows-Speicherplätze (Storage Spaces): Pool-Datenbank auf
// den Mitgliedsplatten finden, virtuelle Datenträger („Spaces“) aus ihren Slabs
// zusammensetzen und als nur lesbares Gerät bereitstellen.
//
// Quelle in allen Befehlen: spaces:PLATTE1+PLATTE2+…#NAME (Platten, Partitionen
// oder Images). Ohne #NAME: der einzige benannte Datenträger im Pool.
//
// Aufbau (aus echten Pools von Windows Server 2025 ermittelt und mit
// Prüfsummen gegengeprüft):
//
//   - Jede Mitgliedsplatte hat eine GPT-Partition vom Typ
//     E75CAF8F-F680-4CEE-AFA3-B001E56EFC2D. Sie beginnt mit „SPACEDB “
//     (Pool-GUID ab 0x20, GUID dieser Platte ab 0x30).
//   - Ab 0x1000 folgt die Pool-Datenbank „SDBC“ aus 64-Byte-Blöcken „SDBB“;
//     ein Datensatz kann sich über mehrere Blöcke erstrecken. Zahlen darin
//     sind „Länge + Big-Endian-Wert“ kodiert.
//   - Datensätze: 2 = Platte (ID, GUID), 3 = Datenträger (ID, GUID, Name,
//     Größe, Ausfallsicherheit, Spalten, Kopien, Interleave),
//     4 = Slab (Datenträger, Zeile, Spalte, Kopie → Platte, Slab auf der Platte).
//   - Slabs sind 256 MB groß; der Datenbereich einer Platte beginnt 512 MB
//     nach dem Anfang der Partition.
package spaces

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

const (
	SlabSize  = 256 << 20
	dataStart = 512 << 20
	dbOffset  = 0x1000
	blockSize = 64
	maxBlocks = 1 << 17
	maxRun    = 1 << 16 // höchstens 16 TiB je Spalte
)

var partType = []byte{0x8f, 0xaf, 0x5c, 0xe7, 0x80, 0xf6, 0xee, 0x4c, 0xaf, 0xa3, 0xb0, 0x01, 0xe5, 0x6e, 0xfc, 0x2d}

// Resiliency: Art der Ausfallsicherheit.
type Resiliency int

const (
	Simple Resiliency = 1
	Mirror Resiliency = 2
	Parity Resiliency = 3
)

func (r Resiliency) String() string {
	switch r {
	case Simple:
		return "einfach"
	case Mirror:
		return "Spiegel"
	case Parity:
		return "Parität"
	}
	return fmt.Sprintf("Art %d", int(r))
}

// Member ist eine Platte des Pools.
type Member struct {
	Name     string
	PoolGUID string
	DiskGUID string
	ID       uint64 // ID in der Pool-Datenbank (0 = unbekannt)
	dev      disk.Device
	part     int64 // Anfang der Speicherplatz-Partition
}

type slab struct {
	row, col, copy uint64
	disk, dslab    uint64
}

// Space ist ein virtueller Datenträger.
type Space struct {
	ID         uint64
	GUID       string
	Name       string
	Size       int64
	Resiliency Resiliency
	Columns    int
	Copies     int
	Redundancy int // Zahl der Platten, die ausfallen dürfen
	Interleave int64
	Parent     uint64 // interne Datenträger (Cache, Journal): zugehöriger Datenträger
	slabs      map[[3]uint64]slab
	rows       uint64
}

// Pool ist ein gelesener Speicherpool.
type Pool struct {
	GUID    string
	Name    string
	Members []*Member
	Spaces  map[uint64]*Space
	disks   map[uint64]string // Platten-ID → GUID
}

func guidStr(b []byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// findPartition liefert den Anfang der Speicherplatz-Partition (oder −1).
func findPartition(d disk.Device) int64 {
	b := make([]byte, 8)
	if n, _ := d.ReadAt(b, 0); n == 8 && string(b) == "SPACEDB " {
		return 0
	}
	for _, ss := range []int64{512, 4096} {
		h := make([]byte, 92)
		if n, _ := d.ReadAt(h, ss); n < 92 || string(h[:8]) != "EFI PART" {
			continue
		}
		lba := int64(binary.LittleEndian.Uint64(h[72:]))
		cnt := int64(binary.LittleEndian.Uint32(h[80:]))
		esz := int64(binary.LittleEndian.Uint32(h[84:]))
		if cnt <= 0 || cnt > 1024 || esz < 128 || esz > 1024 {
			continue
		}
		t := make([]byte, cnt*esz)
		n, _ := d.ReadAt(t, lba*ss)
		for i := int64(0); (i+1)*esz <= int64(n); i++ {
			e := t[i*esz:]
			if bytes.Equal(e[:16], partType) {
				return int64(binary.LittleEndian.Uint64(e[32:])) * ss
			}
		}
	}
	return -1
}

// lv liest eine „Länge + Wert“-Zahl.
func lv(b []byte, i int) (uint64, int, bool) {
	if i >= len(b) {
		return 0, i, false
	}
	n := int(b[i])
	if n > 8 || i+1+n > len(b) {
		return 0, i, false
	}
	var v uint64
	for _, c := range b[i+1 : i+1+n] {
		v = v<<8 | uint64(c)
	}
	return v, i + 1 + n, true
}

type dbRecord struct {
	typ  byte
	data []byte
}

// readDB liest die Pool-Datenbank einer Platte; stamp dient zur Wahl der neuesten.
func readDB(d disk.Device, part int64) ([]dbRecord, uint64, error) {
	h := make([]byte, 0x50)
	if n, _ := d.ReadAt(h, part+dbOffset); n < 0x50 || string(h[:8]) != "SDBC    " {
		return nil, 0, errors.New("keine Pool-Datenbank (SDBC)")
	}
	stamp := binary.BigEndian.Uint64(h[0x48:])
	buf := make([]byte, 1<<20)
	type part2 struct {
		cnt int
		b   []byte
	}
	recs := map[uint32]map[uint16]part2{}
	for base := int64(0); base < maxBlocks*blockSize; base += int64(len(buf)) {
		n, err := d.ReadAt(buf, part+dbOffset+base)
		if err != nil && err != io.EOF { // eine lückenhafte Datenbank würde falsch zugeordnete Daten liefern
			return nil, 0, fmt.Errorf("Pool-Datenbank lesen: %w", err)
		}
		seen := false
		for i := 0; i+blockSize <= n; i += blockSize {
			b := buf[i : i+blockSize]
			if base+int64(i) < 8*blockSize || string(b[:4]) != "SDBB" {
				continue
			}
			seen = true
			first := binary.BigEndian.Uint32(b[8:])
			seq, cnt := binary.BigEndian.Uint16(b[12:]), binary.BigEndian.Uint16(b[14:])
			if first == 0 || cnt == 0 || seq >= cnt {
				continue
			}
			if recs[first] == nil {
				recs[first] = map[uint16]part2{}
			}
			recs[first][seq] = part2{int(cnt), append([]byte(nil), b[16:]...)}
		}
		if !seen || n < len(buf) {
			break
		}
	}
	keys := make([]uint32, 0, len(recs))
	for k := range recs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	var out []dbRecord
	for _, k := range keys {
		ps := recs[k]
		cnt := ps[0].cnt
		if cnt == 0 || len(ps) != cnt {
			continue
		}
		var all []byte
		for i := 0; i < cnt; i++ {
			all = append(all, ps[uint16(i)].b...)
		}
		if len(all) < 8 {
			continue
		}
		l := num.Len(binary.BigEndian.Uint32(all[4:]))
		if l < 0 || 8+l > len(all) {
			continue
		}
		out = append(out, dbRecord{typ: all[0], data: all[8 : 8+l]})
	}
	return out, stamp, nil
}

// Open liest den Pool aus den angegebenen Platten.
func Open(devs []disk.Device, names []string) (*Pool, error) {
	p := &Pool{Spaces: map[uint64]*Space{}, disks: map[uint64]string{}}
	var best []dbRecord
	var bestStamp uint64
	for i, d := range devs {
		off := findPartition(d)
		if off < 0 {
			return nil, fmt.Errorf("%s: keine Speicherplatz-Partition (Storage Spaces) gefunden", names[i])
		}
		h := make([]byte, 0x40)
		if err := disk.ReadFull(d, h, off); err != nil {
			return nil, fmt.Errorf("%s: %w", names[i], err)
		}
		m := &Member{Name: names[i], dev: d, part: off, PoolGUID: guidStr(h[0x20:]), DiskGUID: guidStr(h[0x30:])}
		if p.GUID == "" {
			p.GUID = m.PoolGUID
		} else if p.GUID != m.PoolGUID {
			return nil, fmt.Errorf("%s gehört zu einem anderen Pool (%s statt %s)", names[i], m.PoolGUID, p.GUID)
		}
		p.Members = append(p.Members, m)
		recs, stamp, err := readDB(d, off)
		if err == nil && (best == nil || stamp > bestStamp) {
			best, bestStamp = recs, stamp
		}
	}
	if len(p.Members) == 0 {
		return nil, errors.New("keine Platten angegeben")
	}
	if best == nil {
		return nil, errors.New("Pool-Datenbank auf keiner Platte lesbar")
	}
	for _, r := range best {
		p.record(r)
	}
	for _, m := range p.Members {
		for id, g := range p.disks {
			if g == m.DiskGUID {
				m.ID = id
			}
		}
	}
	for _, s := range p.Spaces {
		s.finish()
	}
	return p, nil
}

func (p *Pool) record(r dbRecord) {
	d := r.data
	switch r.typ {
	case 1: // Pool
		_, i, ok := lv(d, 0)
		if _, i, ok = lv(d, i); !ok || i+18 > len(d) {
			return
		}
		i += 16
		if name, _, ok := u16str(d, i); ok {
			p.Name = name
		}
	case 2: // Platte
		id, i, ok := lv(d, 0)
		if _, i, ok = lv(d, i); !ok || i+16 > len(d) {
			return
		}
		p.disks[id] = guidStr(d[i:])
	case 3: // Datenträger
		id, i, ok := lv(d, 0)
		if _, i, ok = lv(d, i); !ok || i+18 > len(d) {
			return
		}
		s := p.space(id)
		s.GUID = guidStr(d[i:])
		i += 16
		name, i, ok := u16str(d, i)
		if !ok {
			return
		}
		s.Name = name
		_, i, ok = u16str(d, i) // Beschreibung
		if !ok {
			return
		}
		// Größe: erste Zahl mit 4–8 Byte nach den Kennbytes
		for j := i; j < len(d) && j < i+8; j++ {
			if n := int(d[j]); n >= 4 && n <= 8 {
				if v, _, ok := lv(d, j); ok && v%(1<<20) == 0 {
					s.Size = int64(v)
					break
				}
			}
		}
		// Ausfallsicherheit: Art, vier Zahlen (Redundanz, Kopien, …, Spalten),
		// dann log2(Interleave)
		for j := i; j+10 <= len(d); j++ {
			t := d[j]
			if t < 1 || t > 3 {
				continue
			}
			var v [4]uint64
			k, ok := j+1, true
			for x := 0; x < 4 && ok; x++ {
				if d[k] > 1 {
					ok = false
					break
				}
				v[x], k, ok = lv(d, k)
			}
			if !ok || k >= len(d) || d[k] < 12 || d[k] > 30 || v[3] == 0 || v[3] > 64 || v[1] == 0 || v[1] > 8 {
				continue
			}
			s.Resiliency, s.Redundancy, s.Copies, s.Columns, s.Interleave = Resiliency(t), int(v[0]), int(v[1]), int(v[3]), 1<<d[k]
			break
		}
		// zugehöriger Datenträger (bei internen) am Ende
		if s.Name == "" {
			for j := len(d) - 1; j > i; j-- {
				if d[j] == 1 && j+1 < len(d) && j >= 2 && d[j-2] == 1 && d[j-1] == 1 {
					s.Parent = uint64(d[j+1])
					break
				}
			}
		}
	case 4: // Slab
		var v [12]uint64
		i, ok := 0, true
		for x := 0; x < 12 && ok; x++ {
			v[x], i, ok = lv(d, i)
		}
		if !ok {
			return
		}
		// v[4] ist die Länge des Laufs: so viele Zeilen hintereinander,
		// auf der Platte in aufeinanderfolgenden Slabs.
		n := v[4]
		if n == 0 {
			n = 1
		}
		if n > maxRun || v[6] > maxRun {
			return
		}
		s := p.space(v[5])
		for k := uint64(0); k < n; k++ {
			sl := slab{row: v[6] + k, col: v[7], copy: v[8], disk: v[10], dslab: v[11] + k}
			s.slabs[[3]uint64{sl.row, sl.col, sl.copy}] = sl
			if sl.row+1 > s.rows {
				s.rows = sl.row + 1
			}
		}
	}
}

func (p *Pool) space(id uint64) *Space {
	s := p.Spaces[id]
	if s == nil {
		s = &Space{ID: id, slabs: map[[3]uint64]slab{}}
		p.Spaces[id] = s
	}
	return s
}

func u16str(d []byte, i int) (string, int, bool) {
	if i+2 > len(d) {
		return "", i, false
	}
	n := int(binary.BigEndian.Uint16(d[i:]))
	i += 2
	if i+2*n > len(d) {
		return "", i, false
	}
	u := make([]uint16, n)
	for k := range u {
		u[k] = binary.BigEndian.Uint16(d[i+2*k:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00"), i + 2*n, true
}

func (s *Space) finish() {
	cols, copies := 0, 0
	for k := range s.slabs {
		if int(k[1])+1 > cols {
			cols = int(k[1]) + 1
		}
		if int(k[2])+1 > copies {
			copies = int(k[2]) + 1
		}
	}
	if s.Columns == 0 {
		s.Columns = cols
	}
	if s.Copies == 0 {
		s.Copies = copies
	}
	if s.Interleave == 0 {
		s.Interleave = 256 << 10
	}
	if s.Resiliency == 0 {
		s.Resiliency = Simple
		if s.Copies > 1 {
			s.Resiliency = Mirror
		}
	}
	if min := int64(s.rows) * int64(s.dataColumns()) * SlabSize; s.Size == 0 {
		s.Size = min
	}
}

func (s *Space) dataColumns() int {
	if s.Resiliency == Parity && s.Columns > 1 {
		return s.Columns - 1
	}
	return s.Columns
}

// Visible: benannte Datenträger (ohne interne wie Schreibcache und Journal).
func (p *Pool) Visible() []*Space {
	var out []*Space
	for _, s := range p.Spaces {
		if s.Name != "" {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Missing liefert die GUIDs der Platten, die in der Datenbank stehen, aber fehlen.
func (p *Pool) Missing() []string {
	var out []string
	for id, g := range p.disks {
		if p.member(id) == nil {
			out = append(out, g)
		}
	}
	sort.Strings(out)
	return out
}

func (p *Pool) member(id uint64) *Member {
	for _, m := range p.Members {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// Status beschreibt, ob ein Datenträger lesbar ist.
func (p *Pool) Status(s *Space) error {
	if s.Resiliency == Parity {
		if s.Redundancy > 1 {
			return errors.New("doppelte Parität wird nicht unterstützt")
		}
		for r := uint64(0); r < s.rows; r++ {
			missing := 0
			for c := 0; c < s.Columns; c++ {
				sl, has := s.slabs[[3]uint64{r, uint64(c), 0}]
				if has && p.member(sl.disk) == nil {
					missing++
				}
			}
			if missing > 1 {
				return fmt.Errorf("Zeile %d: %d Platten fehlen – Parität verkraftet nur eine", r, missing)
			}
		}
		return nil
	}
	for r := uint64(0); r < s.rows; r++ {
		for c := 0; c < s.Columns; c++ {
			ok := false
			for k := 0; k < s.Copies; k++ {
				if sl, has := s.slabs[[3]uint64{r, uint64(c), uint64(k)}]; has && p.member(sl.disk) != nil {
					ok = true
				}
			}
			if !ok {
				if _, any := s.slabs[[3]uint64{r, uint64(c), 0}]; any || s.Copies > 1 {
					return fmt.Errorf("Zeile %d, Spalte %d: Platte fehlt", r, c)
				}
			}
		}
	}
	return nil
}

// Volume ist ein geöffneter Datenträger (nur lesen).
type Volume struct {
	p    *Pool
	s    *Space
	devs []disk.Device
}

// Volume öffnet einen Datenträger nach Name oder GUID.
func (p *Pool) Volume(name string) (*Volume, error) {
	for _, s := range p.Spaces {
		if s.Name != "" && (strings.EqualFold(s.Name, name) || strings.EqualFold(s.GUID, name)) {
			if err := p.Status(s); err != nil {
				return nil, fmt.Errorf("%s: %v", s.Name, err)
			}
			return &Volume{p: p, s: s}, nil
		}
	}
	return nil, fmt.Errorf("Datenträger %q nicht im Pool", name)
}

// ReadAt liest Daten; nicht belegte Bereiche (schlank bereitgestellt) sind Nullen.
func (v *Volume) ReadAt(b []byte, off int64) (int, error) {
	if off >= v.s.Size {
		return 0, io.EOF
	}
	if v.s.Resiliency == Parity {
		return v.readParity(b, off)
	}
	n := 0
	for n < len(b) && off < v.s.Size {
		il := v.s.Interleave
		cols := int64(v.s.Columns)
		rowSize := cols * SlabSize
		row, r := off/rowSize, off%rowSize
		stripe := r / il
		col := stripe % cols
		within := (stripe/cols)*il + r%il
		c := il - r%il
		if rest := int64(len(b) - n); rest < c {
			c = rest
		}
		if rest := v.s.Size - off; rest < c {
			c = rest
		}
		if err := v.readCol(b[n:n+int(c)], uint64(row), uint64(col), within); err != nil {
			return n, err
		}
		n += int(c)
		off += c
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// parityCol liefert für Streifen k die Paritätsspalte und die Spalte des
// i-ten Datenblocks. Windows ordnet wie RAID 5 „left-symmetric“: die Parität
// wandert von rechts nach links, die Daten folgen ihr reihum. k zählt die
// Streifen fortlaufend über alle Slab-Zeilen des Datenträgers.
func parityCol(k int64, i, cols int) (p, c int) {
	p = cols - 1 - int(k%int64(cols))
	return p, (p + 1 + i) % cols
}

// readParity liest einen Paritäts-Datenträger (einfache Parität). Fehlt eine
// Platte, wird ihr Block aus den übrigen Blöcken des Streifens berechnet.
func (v *Volume) readParity(b []byte, off int64) (int, error) {
	il := v.s.Interleave
	cols := v.s.Columns
	dc := int64(cols - 1)
	rowSize := dc * SlabSize
	n := 0
	for n < len(b) && off < v.s.Size {
		row, r := off/rowSize, off%rowSize
		unit := r / il
		k, i := unit/dc, int(unit%dc)
		_, col := parityCol(row*(SlabSize/il)+k, i, cols)
		within := k*il + r%il
		c := il - r%il
		if rest := int64(len(b) - n); rest < c {
			c = rest
		}
		if rest := v.s.Size - off; rest < c {
			c = rest
		}
		dst := b[n : n+int(c)]
		if err := v.readCol(dst, uint64(row), uint64(col), within); err != nil {
			if err := v.rebuild(dst, uint64(row), col, within); err != nil {
				return n, err
			}
		}
		n += int(c)
		off += c
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// rebuild berechnet einen fehlenden Block als XOR der übrigen Spalten.
func (v *Volume) rebuild(dst []byte, row uint64, miss int, within int64) error {
	for i := range dst {
		dst[i] = 0
	}
	tmp := make([]byte, len(dst))
	for c := 0; c < v.s.Columns; c++ {
		if c == miss {
			continue
		}
		if err := v.readCol(tmp, row, uint64(c), within); err != nil {
			return fmt.Errorf("Zeile %d: zwei Spalten nicht lesbar – Parität reicht nicht", row)
		}
		for i := range dst {
			dst[i] ^= tmp[i]
		}
	}
	return nil
}

func (v *Volume) readCol(b []byte, row, col uint64, within int64) error {
	var lastErr error
	allocated := false
	for k := 0; k < v.s.Copies; k++ {
		sl, ok := v.s.slabs[[3]uint64{row, col, uint64(k)}]
		if !ok {
			continue
		}
		allocated = true
		m := v.p.member(sl.disk)
		if m == nil {
			lastErr = fmt.Errorf("Platte %s fehlt", v.p.disks[sl.disk])
			continue
		}
		at := m.part + dataStart + int64(sl.dslab)*SlabSize + within
		got, err := m.dev.ReadAt(b, at)
		if got == len(b) {
			return nil
		}
		lastErr = err
		if lastErr == nil {
			lastErr = fmt.Errorf("%s: zu kurz gelesen", m.Name)
		}
	}
	if !allocated {
		for i := range b {
			b[i] = 0
		}
		return nil
	}
	return lastErr
}

func (v *Volume) WriteAt([]byte, int64) (int, error) {
	return 0, errors.New("Speicherplätze sind nur lesbar")
}
func (v *Volume) Size() int64             { return v.s.Size }
func (v *Volume) SectorSize() int         { return 512 }
func (v *Volume) PhysicalSectorSize() int { return 4096 }
func (v *Volume) Sync() error             { return nil }
func (v *Volume) Path() string            { return "spaces:" + v.s.Name }
func (v *Volume) IsFile() bool            { return true }
func (v *Volume) Direct() bool            { return false }
func (v *Volume) Fd() uintptr             { return 0 }
func (v *Volume) Close() error {
	for _, d := range v.devs {
		d.Close()
	}
	v.devs = nil
	return nil
}

// Space liefert die Beschreibung des geöffneten Datenträgers.
func (v *Volume) Space() *Space { return v.s }

// ParseSpec zerlegt „spaces:P1+P2#NAME“.
func ParseSpec(spec string) (members []string, name string, err error) {
	s := strings.TrimPrefix(spec, "spaces:")
	if i := strings.LastIndex(s, "#"); i >= 0 {
		s, name = s[:i], s[i+1:]
	}
	for _, m := range strings.Split(s, "+") {
		if m = strings.TrimSpace(m); m != "" {
			members = append(members, m)
		}
	}
	if len(members) == 0 {
		return nil, "", errors.New("Speicherplatz-Angabe: spaces:PLATTE1+PLATTE2…#NAME")
	}
	return members, name, nil
}

// OpenSpec öffnet eine Quelle „spaces:…“.
func OpenSpec(spec string, open func(string) (disk.Device, error)) (*Volume, *Pool, error) {
	members, name, err := ParseSpec(spec)
	if err != nil {
		return nil, nil, err
	}
	var devs []disk.Device
	closeAll := func() {
		for _, d := range devs {
			d.Close()
		}
	}
	for _, m := range members {
		d, err := open(m)
		if err != nil {
			closeAll()
			return nil, nil, err
		}
		devs = append(devs, d)
	}
	p, err := Open(devs, members)
	if err != nil {
		closeAll()
		return nil, nil, err
	}
	if name == "" {
		vis := p.Visible()
		if len(vis) != 1 {
			var ns []string
			for _, s := range vis {
				ns = append(ns, s.Name)
			}
			closeAll()
			return nil, p, fmt.Errorf("der Pool hat %d Datenträger – einen mit #NAME wählen: %s", len(vis), strings.Join(ns, ", "))
		}
		name = vis[0].Name
	}
	v, err := p.Volume(name)
	if err != nil {
		closeAll()
		return nil, p, err
	}
	v.devs = devs
	if v.s.Resiliency != Simple { // Spiegel oder Parität: Eine abgesteckte Platte wird ausgeglichen
		for _, d := range devs {
			disk.Tolerate(d)
		}
	}
	return v, p, nil
}

func init() {
	disk.RegisterScheme("spaces:", func(spec string, o disk.OpenOptions) (disk.Device, error) {
		v, _, err := OpenSpec(spec, func(p string) (disk.Device, error) { return disk.Open(p, disk.OpenOptions{}) })
		return v, err
	})
}

// IsMember meldet, ob d eine Platte eines Speicherpools ist.
func IsMember(d disk.Device) bool { return findPartition(d) >= 0 }
