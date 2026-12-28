// Package raid setzt Software- und Hardware-RAIDs aus einzelnen Laufwerken
// oder Images virtuell zusammen (RAID 0/1/4/5/6/10, JBOD) – auch mit fehlenden
// Mitgliedern (Rekonstruktion über Parität) und ohne Metadaten.
package raid

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// Layouts für RAID 5/6 (Nummern wie in Linux-md).
const (
	LeftAsymmetric  = 0
	RightAsymmetric = 1
	LeftSymmetric   = 2 // md-Standard
	RightSymmetric  = 3
	ParityFirst     = 4 // RAID 4 / „parity on first disk“
	ParityLast      = 5 // RAID 4 / „parity on last disk“
)

// LayoutNames ordnet Kurzformen zu.
var LayoutNames = map[string]int{
	"left-asymmetric": LeftAsymmetric, "la": LeftAsymmetric,
	"right-asymmetric": RightAsymmetric, "ra": RightAsymmetric,
	"left-symmetric": LeftSymmetric, "ls": LeftSymmetric,
	"right-symmetric": RightSymmetric, "rs": RightSymmetric,
	"parity-first": ParityFirst, "pf": ParityFirst,
	"parity-last": ParityLast, "pl": ParityLast,
}

// LayoutName liefert den Namen eines Layouts.
func LayoutName(l int) string {
	return map[int]string{0: "left-asymmetric", 1: "right-asymmetric", 2: "left-symmetric", 3: "right-symmetric", 4: "parity-first", 5: "parity-last"}[l]
}

// Config beschreibt ein RAID.
type Config struct {
	Level      int   // -1 = JBOD/linear, 0, 1, 4, 5, 6, 10
	Chunk      int64 // Bytes
	Layout     int   // RAID 5/6 Layout; RAID 10: md-Layout (near | far<<8 | offset<<16)
	DataOffset []int64
	MemberSize int64 // genutzte Bytes je Mitglied (0 = Minimum)
	Members    []disk.Device
	Names      []string
}

// String beschreibt die Konfiguration.
func (c *Config) String() string {
	lv := fmt.Sprintf("RAID %d", c.Level)
	if c.Level == -1 {
		lv = "JBOD"
	}
	s := lv + ", " + fmt.Sprintf("%d Mitglieder", len(c.Members))
	if c.Level == 0 || c.Level >= 4 {
		s += fmt.Sprintf(", Chunk %d KiB", c.Chunk>>10)
	}
	if c.Level == 5 || c.Level == 6 || c.Level == 4 {
		s += ", " + LayoutName(c.Layout)
	}
	if c.Level == 10 {
		s += fmt.Sprintf(", near=%d far=%d", c.Layout&0xff, (c.Layout>>8)&0xff)
	}
	missing := 0
	for _, m := range c.Members {
		if m == nil {
			missing++
		}
	}
	if missing > 0 {
		s += ", " + fmt.Sprintf("%d fehlend (wird rekonstruiert)", missing)
	}
	return s
}

// Device ist das zusammengesetzte RAID.
type Device struct {
	c       *Config
	n       int
	size    int64
	mu      sync.Mutex
	scratch [][]byte
	Errors  int64 // Lesefehler, die über Redundanz ausgeglichen wurden
}

func (c *Config) parity() int {
	switch c.Level {
	case 4, 5:
		return 1
	case 6:
		return 2
	}
	return 0
}

// New prüft die Konfiguration und liefert das virtuelle Laufwerk.
func New(c *Config) (*Device, error) {
	n := len(c.Members)
	if n == 0 {
		return nil, fmt.Errorf("keine Mitglieder")
	}
	if len(c.DataOffset) < n {
		c.DataOffset = append(c.DataOffset, make([]int64, n-len(c.DataOffset))...)
	}
	missing := 0
	ms := int64(-1)
	for i, m := range c.Members {
		if m == nil {
			missing++
			continue
		}
		s := m.Size() - c.DataOffset[i]
		if ms < 0 || s < ms {
			ms = s
		}
	}
	if ms <= 0 {
		return nil, fmt.Errorf("keine lesbaren Mitglieder")
	}
	if c.MemberSize > 0 && c.MemberSize < ms {
		ms = c.MemberSize
	}
	for _, m := range c.Members {
		if m != nil && c.Level > 0 { // Spiegel oder Parität: Ein abgestecktes Mitglied wird ausgeglichen
			disk.Tolerate(m)
		}
	}
	switch c.Level {
	case -1, 0:
		if missing > 0 && c.Level == 0 {
			return nil, fmt.Errorf("RAID 0 ohne Redundanz: fehlende Mitglieder können nicht ersetzt werden (Rest per Carving retten)")
		}
	case 1:
		if missing == n {
			return nil, fmt.Errorf("alle Spiegel fehlen")
		}
	case 4, 5, 6:
		if n < c.parity()+2 {
			return nil, fmt.Errorf("RAID %d braucht mindestens %d Mitglieder", c.Level, c.parity()+2)
		}
		if missing > c.parity() {
			return nil, fmt.Errorf("RAID %d verkraftet höchstens %d fehlende Mitglieder (fehlend: %d)", c.Level, c.parity(), missing)
		}
		if c.Level == 4 && c.Layout != ParityFirst {
			c.Layout = ParityLast
		}
	case 10:
		if c.Layout == 0 {
			c.Layout = 0x102 // near=2
		}
	default:
		return nil, fmt.Errorf("RAID-Level %d nicht unterstützt", c.Level)
	}
	if c.Level != 1 && c.Level != -1 {
		if c.Chunk < 512 || c.Chunk&(c.Chunk-1) != 0 {
			return nil, fmt.Errorf("Chunkgröße muss eine Zweierpotenz ≥ 512 sein")
		}
		ms = ms / c.Chunk * c.Chunk
	}
	d := &Device{c: c, n: n}
	switch c.Level {
	case -1:
		for i, m := range c.Members {
			if m == nil {
				return nil, fmt.Errorf("JBOD-Mitglied %d fehlt", i+1)
			}
			d.size += m.Size() - c.DataOffset[i]
		}
	case 0:
		d.size = ms * int64(n)
	case 1:
		d.size = ms
	case 4, 5, 6:
		d.size = ms * int64(n-c.parity())
	case 10:
		near, far := c.Layout&0xff, (c.Layout>>8)&0xff
		if near < 1 {
			near = 1
		}
		if far < 1 {
			far = 1
		}
		copies := int64(near * far)
		d.size = ms * int64(n) / copies / c.Chunk * c.Chunk
	}
	c.MemberSize = ms
	d.scratch = make([][]byte, n+2)
	return d, nil
}

// geometry liefert für RAID 5/6 die Positionen von P, Q und Datenplatte i in Zeile s.
func (c *Config) geometry(n int, s int64, i int) (pd, qd, dd int) {
	sm := int(s % int64(n))
	qd = -1
	if c.Level == 6 {
		switch c.Layout {
		case LeftAsymmetric, RightAsymmetric:
			if c.Layout == LeftAsymmetric {
				pd = n - 1 - sm
			} else {
				pd = sm
			}
			qd = pd + 1
			dd = i
			if pd == n-1 {
				dd++
				qd = 0
			} else if dd >= pd {
				dd += 2
			}
		case LeftSymmetric, RightSymmetric:
			if c.Layout == LeftSymmetric {
				pd = n - 1 - sm
			} else {
				pd = sm
			}
			qd = (pd + 1) % n
			dd = (pd + 2 + i) % n
		case ParityFirst:
			pd, qd, dd = 0, 1, i+2
		default: // ParityLast
			pd, qd, dd = n-2, n-1, i
		}
		return
	}
	switch c.Layout {
	case LeftAsymmetric:
		pd = n - 1 - sm
		dd = i
		if dd >= pd {
			dd++
		}
	case RightAsymmetric:
		pd = sm
		dd = i
		if dd >= pd {
			dd++
		}
	case LeftSymmetric:
		pd = n - 1 - sm
		dd = (pd + 1 + i) % n
	case RightSymmetric:
		pd = sm
		dd = (pd + 1 + i) % n
	case ParityFirst:
		pd, dd = 0, i+1
	default:
		pd, dd = n-1, i
	}
	return
}

// slot liefert den Q-Koeffizienten-Index (Reihenfolge ab Q+1, wie Linux-md).
func (c *Config) slot(n, pd, qd, disk int) int {
	k := 0
	for j := 1; j < n; j++ {
		x := (qd + j) % n
		if x == pd || x == qd {
			continue
		}
		if x == disk {
			return k
		}
		k++
	}
	return -1
}

func (d *Device) buf(i int, n int) []byte {
	if cap(d.scratch[i]) < n {
		d.scratch[i] = make([]byte, n)
	}
	return d.scratch[i][:n]
}

func (d *Device) readMember(i int, p []byte, off int64) error {
	m := d.c.Members[i]
	if m == nil {
		return fmt.Errorf("Mitglied %d fehlt", i+1)
	}
	return disk.ReadFull(m, p, d.c.DataOffset[i]+off)
}

func (d *Device) ReadAt(p []byte, off int64) (int, error) {
	if off >= d.size {
		return 0, io.EOF
	}
	n := len(p)
	var eof error
	if off+int64(n) > d.size {
		n = int(d.size - off)
		eof = io.EOF
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.read(p[:n], off); err != nil {
		return 0, err
	}
	return n, eof
}

func (d *Device) read(p []byte, off int64) error {
	c := d.c
	switch c.Level {
	case -1:
		for len(p) > 0 {
			base := int64(0)
			done := false
			for i, m := range c.Members {
				sz := m.Size() - c.DataOffset[i]
				if off < base+sz {
					k := base + sz - off
					if k > int64(len(p)) {
						k = int64(len(p))
					}
					if err := d.readMember(i, p[:k], off-base); err != nil {
						return err
					}
					p, off = p[k:], off+k
					done = true
					break
				}
				base += sz
			}
			if !done {
				zero(p)
				return nil
			}
		}
		return nil
	case 1:
		var last error
		for i := range c.Members {
			if c.Members[i] == nil {
				continue
			}
			if err := d.readMember(i, p, off); err == nil {
				return nil
			} else {
				last = err
				d.Errors++
			}
		}
		return fmt.Errorf("alle Spiegel unlesbar: %v", last)
	}
	for len(p) > 0 {
		chunk := off / c.Chunk
		in := off % c.Chunk
		k := c.Chunk - in
		if k > int64(len(p)) {
			k = int64(len(p))
		}
		if err := d.readChunk(chunk, in, p[:k]); err != nil {
			return err
		}
		p, off = p[k:], off+k
	}
	return nil
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func (d *Device) readChunk(chunk, in int64, q []byte) error {
	c := d.c
	n := d.n
	switch c.Level {
	case 0:
		m := int(chunk % int64(n))
		row := chunk / int64(n)
		return d.readMember(m, q, row*c.Chunk+in)
	case 10:
		near, far := c.Layout&0xff, (c.Layout>>8)&0xff
		offsetLayout := c.Layout&0x10000 != 0
		if near < 1 {
			near = 1
		}
		if far < 1 {
			far = 1
		}
		var last error
		for f := 0; f < far; f++ {
			for k := 0; k < near; k++ {
				pos := chunk*int64(near) + int64(k)
				dev := int(pos % int64(n))
				row := pos / int64(n)
				if f > 0 {
					if offsetLayout {
						dev = (dev + f*near) % n
						row = row*int64(far) + int64(f)
					} else {
						dev = (dev + f*near) % n
						row += int64(f) * (c.MemberSize / c.Chunk / int64(far))
					}
				} else if offsetLayout {
					row = row * int64(far)
				}
				if c.Members[dev] == nil {
					continue
				}
				if err := d.readMember(dev, q, row*c.Chunk+in); err == nil {
					return nil
				} else {
					last = err
					d.Errors++
				}
			}
		}
		return fmt.Errorf("keine lesbare Kopie des Chunks %d: %v", chunk, last)
	}
	// RAID 4/5/6
	dataDisks := int64(n - c.parity())
	stripe := chunk / dataDisks
	idx := int(chunk % dataDisks)
	pd, qd, dd := c.geometry(n, stripe, idx)
	moff := stripe*c.Chunk + in
	if c.Members[dd] != nil {
		if err := d.readMember(dd, q, moff); err == nil {
			return nil
		}
		d.Errors++
	}
	return d.reconstruct(stripe, moff, pd, qd, dd, q)
}

// reconstruct berechnet einen fehlenden/unlesbaren Datenblock aus der Parität.
func (d *Device) reconstruct(stripe, moff int64, pd, qd, target int, q []byte) error {
	c := d.c
	n := d.n
	L := len(q)
	// Verfügbare Platten der Zeile einlesen
	avail := make([][]byte, n)
	var bad []int
	for i := 0; i < n; i++ {
		if i == target {
			bad = append(bad, i)
			continue
		}
		b := d.buf(i, L)
		if c.Members[i] == nil || d.readMember(i, b, moff) != nil {
			bad = append(bad, i)
			continue
		}
		avail[i] = b
	}
	if c.Level != 6 {
		if len(bad) > 1 || avail[pd] == nil {
			return fmt.Errorf("Zeile %d: zu viele fehlende Mitglieder für die Paritätsrekonstruktion", stripe)
		}
		zero(q)
		for i := 0; i < n; i++ {
			if avail[i] != nil {
				for k := range q {
					q[k] ^= avail[i][k]
				}
			}
		}
		return nil
	}
	if len(bad) > 2 {
		return fmt.Errorf("Zeile %d: mehr als zwei Mitglieder fehlen", stripe)
	}
	other := -1
	for _, b := range bad {
		if b != target {
			other = b
		}
	}
	// Fall 1: nur Datenplatte fehlt, oder zweite fehlende ist Q → über P
	if avail[pd] != nil && (other == -1 || other == qd) {
		zero(q)
		for i := 0; i < n; i++ {
			if avail[i] != nil && i != qd {
				for k := range q {
					q[k] ^= avail[i][k]
				}
			}
		}
		return nil
	}
	if avail[qd] == nil {
		return fmt.Errorf("Zeile %d: P und Q nicht verfügbar", stripe)
	}
	x := c.slot(n, pd, qd, target)
	// Q' = Q ⊕ Σ g^slot · D (vorhandene Daten)
	qx := d.buf(n, L)
	copy(qx, avail[qd])
	for i := 0; i < n; i++ {
		if avail[i] != nil && i != pd && i != qd {
			mulXor(qx, avail[i], gfPow(c.slot(n, pd, qd, i)))
		}
	}
	if other == pd {
		// Daten + P fehlen: D_x = Q' · g^-x
		copy(q, qx)
		mulInPlace(q, gfInv(gfPow(x)))
		return nil
	}
	// zwei Datenplatten fehlen
	y := c.slot(n, pd, qd, other)
	px := d.buf(n+1, L)
	copy(px, avail[pd])
	for i := 0; i < n; i++ {
		if avail[i] != nil && i != pd && i != qd {
			for k := range px {
				px[k] ^= avail[i][k]
			}
		}
	}
	// D_x = (g^(y-x) ⊕ 1)^-1 · (g^(y-x)·P' ⊕ g^-x·Q')   [aus P'=Dx⊕Dy, Q'=g^x Dx ⊕ g^y Dy]
	gyx := gfPow(y - x)
	den := gfInv(gyx ^ 1)
	a := gfMul(gyx, den)
	b := gfMul(gfInv(gfPow(x)), den)
	zero(q)
	mulXor(q, px, a)
	mulXor(q, qx, b)
	return nil
}

func (d *Device) WriteAt(p []byte, off int64) (int, error) {
	return 0, fmt.Errorf("RAID-Rekonstruktion ist nur lesend – Ergebnis mit 'fpt image create' sichern")
}
func (d *Device) Size() int64             { return d.size }
func (d *Device) SectorSize() int         { return 512 }
func (d *Device) PhysicalSectorSize() int { return 512 }
func (d *Device) Sync() error             { return nil }
func (d *Device) Path() string            { return "raid:" + strings.Join(d.c.Names, ",") }
func (d *Device) IsFile() bool            { return true }
func (d *Device) Direct() bool            { return false }
func (d *Device) Fd() uintptr             { return 0 }
func (d *Device) Close() error {
	for _, m := range d.c.Members {
		if m != nil {
			m.Close()
		}
	}
	return nil
}

// Config liefert die Konfiguration.
func (d *Device) Config() *Config { return d.c }
