package raid

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
)

// sourceImage: GPT mit FAT32-Partition, Rest mit Zufallsdaten
func sourceImage(t *testing.T, size int64) *testutil.MemDisk {
	d := testutil.NewMemDisk(size)
	tb := part.NewTable(d, "gpt")
	p, err := tb.Add(0, 0, "windows", "DATEN")
	if err != nil {
		t.Fatal(err)
	}
	if err := part.Write(d, tb); err != nil {
		t.Fatal(err)
	}
	s, n := int64(p.StartLBA)*512, int64(p.Sectors())*512
	if err := fsx.FormatFAT32(d, s, n, 512, "RAID", uint32(p.StartLBA)); err != nil {
		t.Fatal(err)
	}
	rand.Read(d.Data[s+n/2 : s+n/2+4<<20])
	return d
}

// stripe verteilt data auf Mitglieder gemäß c (Gegenstück zum Leser).
func stripe(t *testing.T, c *Config, data []byte, n int, memberSize int64) []*testutil.MemDisk {
	ms := make([]*testutil.MemDisk, n)
	for i := range ms {
		ms[i] = testutil.NewMemDisk(memberSize)
	}
	switch c.Level {
	case 1:
		for _, m := range ms {
			copy(m.Data, data)
		}
		return ms
	case -1:
		per := memberSize
		for i := range ms {
			copy(ms[i].Data, data[int64(i)*per:])
		}
		return ms
	}
	ch := c.Chunk
	nch := int64(len(data)) / ch
	for k := int64(0); k < nch; k++ {
		src := data[k*ch : (k+1)*ch]
		switch c.Level {
		case 0:
			copy(ms[k%int64(n)].Data[(k/int64(n))*ch:], src)
		case 10:
			near := int64(c.Layout & 0xff)
			for cp := int64(0); cp < near; cp++ {
				pos := k*near + cp
				copy(ms[pos%int64(n)].Data[(pos/int64(n))*ch:], src)
			}
		default:
			dd := int64(n - c.parity())
			s := k / dd
			_, _, dk := c.geometry(n, s, int(k%dd))
			copy(ms[dk].Data[s*ch:], src)
		}
	}
	if c.Level == 5 || c.Level == 6 || c.Level == 4 {
		dd := int64(n - c.parity())
		for s := int64(0); s < nch/dd; s++ {
			pd, qd, _ := c.geometry(n, s, 0)
			P := ms[pd].Data[s*ch : (s+1)*ch]
			zero(P)
			var Q []byte
			if qd >= 0 {
				Q = ms[qd].Data[s*ch : (s+1)*ch]
				zero(Q)
			}
			for i := int64(0); i < dd; i++ {
				_, _, dk := c.geometry(n, s, int(i))
				D := ms[dk].Data[s*ch : (s+1)*ch]
				for b := range P {
					P[b] ^= D[b]
				}
				if Q != nil {
					mulXor(Q, D, gfPow(c.slot(n, pd, qd, dk)))
				}
			}
		}
	}
	return ms
}

func devsOf(ms []*testutil.MemDisk) []disk.Device {
	out := make([]disk.Device, len(ms))
	for i, m := range ms {
		out[i] = m
	}
	return out
}

func check(t *testing.T, name string, c *Config, want []byte) {
	d, err := New(c)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	got := make([]byte, len(want))
	// krumme Blockgröße über Chunkgrenzen
	for off := 0; off < len(got); off += 100000 {
		e := off + 100000
		if e > len(got) {
			e = len(got)
		}
		if _, err := d.ReadAt(got[off:e], int64(off)); err != nil {
			t.Fatalf("%s: ReadAt %d: %v", name, off, err)
		}
	}
	if !bytes.Equal(got, want) {
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: Abweichung ab Byte %d", name, i)
			}
		}
	}
}

func TestAllLevelsAndDegraded(t *testing.T) {
	const n = 5
	const member = 8 << 20
	for _, tc := range []struct {
		name   string
		level  int
		layout int
		par    int
	}{
		{"raid0", 0, 0, 0}, {"raid5-ls", 5, LeftSymmetric, 1}, {"raid5-la", 5, LeftAsymmetric, 1}, {"raid5-rs", 5, RightSymmetric, 1},
		{"raid5-ra", 5, RightAsymmetric, 1}, {"raid4", 4, ParityLast, 1}, {"raid6-ls", 6, LeftSymmetric, 2}, {"raid6-la", 6, LeftAsymmetric, 2},
		{"raid6-rs", 6, RightSymmetric, 2}, {"raid6-ra", 6, RightAsymmetric, 2}, {"raid6-pl", 6, ParityLast, 2},
	} {
		cfg := &Config{Level: tc.level, Chunk: 64 << 10, Layout: tc.layout}
		if tc.level == 4 {
			cfg.Layout = ParityLast
		}
		data := make([]byte, int64(n-tc.par)*member)
		rand.Read(data)
		ms := stripe(t, cfg, data, n, member)
		full := &Config{Level: tc.level, Chunk: 64 << 10, Layout: cfg.Layout, Members: devsOf(ms)}
		check(t, tc.name, full, data)
		// alle Kombinationen fehlender Mitglieder bis zur Redundanzgrenze
		for a := 0; a < n && tc.par >= 1; a++ {
			m := devsOf(ms)
			m[a] = nil
			check(t, tc.name+"-ohne1", &Config{Level: tc.level, Chunk: 64 << 10, Layout: cfg.Layout, Members: m}, data)
			for b := a + 1; b < n && tc.par >= 2; b++ {
				m2 := devsOf(ms)
				m2[a], m2[b] = nil, nil
				check(t, tc.name+"-ohne2", &Config{Level: tc.level, Chunk: 64 << 10, Layout: cfg.Layout, Members: m2}, data)
			}
		}
		// Lesefehler auf einem Mitglied werden über Parität ausgeglichen
		if tc.par > 0 {
			ms[1].BadRead[100] = true
			check(t, tc.name+"-lesefehler", full, data)
			delete(ms[1].BadRead, 100)
		}
	}
}

func TestRaid10JBODRaid1(t *testing.T) {
	data := make([]byte, 8<<20)
	rand.Read(data)
	c := &Config{Level: 10, Chunk: 32 << 10, Layout: 0x102}
	ms := stripe(t, c, data, 4, 4<<20)
	m := devsOf(ms)
	m[1] = nil // eine Kopie fehlt
	check(t, "raid10", &Config{Level: 10, Chunk: 32 << 10, Layout: 0x102, Members: m}, data)
	j := stripe(t, &Config{Level: -1}, data, 2, 4<<20)
	check(t, "jbod", &Config{Level: -1, Members: devsOf(j)}, data)
	r1 := stripe(t, &Config{Level: 1}, data, 2, 8<<20)
	r1[0].BadRead[5] = true
	check(t, "raid1", &Config{Level: 1, Members: devsOf(r1)}, data)
}

func TestAutoDetect(t *testing.T) {
	src := sourceImage(t, 48<<20)
	for _, tc := range []struct {
		level, layout int
		chunk         int64
		order         []int
	}{
		{5, LeftSymmetric, 64 << 10, []int{2, 0, 3, 1}},
		{5, RightAsymmetric, 128 << 10, []int{1, 3, 0, 2}},
		{0, 0, 32 << 10, []int{3, 1, 2, 0}},
	} {
		cfg := &Config{Level: tc.level, Chunk: tc.chunk, Layout: tc.layout}
		n := 4
		dataDisks := n - cfg.parity()
		ms := stripe(t, cfg, src.Data, n, int64(len(src.Data))/int64(dataDisks))
		// Reihenfolge verwürfeln, wie bei ausgebauten Platten unbekannter Position
		shuffled := make([]disk.Device, n)
		names := make([]string, n)
		for i, o := range tc.order {
			shuffled[i] = ms[o]
			names[i] = string(rune('A' + o))
		}
		cands, notes, err := Detect(shuffled, names, DetectOptions{})
		if err != nil {
			t.Fatalf("%v (%v)", err, notes)
		}
		best := cands[0].Config
		if best.Level != tc.level || best.Chunk != tc.chunk || (tc.level == 5 && best.Layout != tc.layout) {
			t.Fatalf("erkannt: %s (Score %d), erwartet Level %d Chunk %d Layout %d; Hinweise %v", best, cands[0].Score, tc.level, tc.chunk, tc.layout, notes)
		}
		for pos, nm := range best.Names {
			if nm != string(rune('A'+pos)) {
				t.Fatalf("Reihenfolge falsch: %v", best.Names)
			}
		}
		check(t, "auto", best, src.Data)
	}
}

func TestMDSuperblock(t *testing.T) {
	data := make([]byte, 6<<20)
	rand.Read(data)
	cfg := &Config{Level: 5, Chunk: 64 << 10, Layout: LeftSymmetric}
	ms := stripe(t, cfg, data, 4, 2<<20)
	const dataOff = 1 << 20
	var devs []disk.Device
	for role, m := range ms {
		d := testutil.NewMemDisk(3 << 20)
		copy(d.Data[dataOff:], m.Data)
		sb := d.Data[4096:]
		binary.LittleEndian.PutUint32(sb[0:], mdMagic)
		binary.LittleEndian.PutUint32(sb[4:], 1)
		copy(sb[16:32], []byte("0123456789abcdef"))
		copy(sb[32:], "nas:0")
		binary.LittleEndian.PutUint32(sb[72:], 5)
		binary.LittleEndian.PutUint32(sb[76:], LeftSymmetric)
		binary.LittleEndian.PutUint64(sb[80:], (2<<20)/512)
		binary.LittleEndian.PutUint32(sb[88:], (64<<10)/512)
		binary.LittleEndian.PutUint32(sb[92:], 4)
		binary.LittleEndian.PutUint64(sb[128:], dataOff/512)
		binary.LittleEndian.PutUint64(sb[136:], (2<<20)/512)
		binary.LittleEndian.PutUint32(sb[160:], uint32(role))
		binary.LittleEndian.PutUint64(sb[200:], 42)
		binary.LittleEndian.PutUint32(sb[220:], 4)
		for k := 0; k < 4; k++ {
			binary.LittleEndian.PutUint16(sb[256+2*k:], uint16(k))
		}
		devs = append(devs, d)
	}
	devs[0], devs[3] = devs[3], devs[0]                        // falsche Reihenfolge übergeben
	c, _, err := AssembleMD(devs[:3], []string{"a", "b", "c"}) // ein Mitglied fehlt
	if err != nil {
		t.Fatal(err)
	}
	check(t, "md", c, data)
}

// Beschädigte md-Superblöcke dürfen weder abstürzen noch riesige Speicheranforderungen auslösen.
// (Vorher: Gerätenummer ≥ 2³¹ ergab auf 32 Bit einen negativen Index; „raid_disks“ = 0xFFFFFFFF
// ließ AssembleMD Listen mit 4 Milliarden Einträgen anlegen bzw. auf 32 Bit mit negativer Länge.)
func TestMDSuperblockCorrupt(t *testing.T) {
	sb := func(edit func(b []byte)) *testutil.MemDisk {
		d := testutil.NewMemDisk(1 << 20)
		b := d.Data[4096:]
		binary.LittleEndian.PutUint32(b[0:], mdMagic)
		binary.LittleEndian.PutUint32(b[4:], 1)
		binary.LittleEndian.PutUint32(b[72:], 5)
		binary.LittleEndian.PutUint32(b[88:], 128)
		binary.LittleEndian.PutUint32(b[92:], 4)
		binary.LittleEndian.PutUint32(b[220:], 4)
		edit(b)
		return d
	}
	cases := map[string]func(b []byte){
		"Gerätenummer negativ (32 Bit)": func(b []byte) {
			binary.LittleEndian.PutUint32(b[160:], 0xFFFFFF00)
			binary.LittleEndian.PutUint32(b[220:], 0xFFFFFFFF)
		},
		"raid_disks riesig":   func(b []byte) { binary.LittleEndian.PutUint32(b[92:], 0xFFFFFFFF) },
		"raid_disks null":     func(b []byte) { binary.LittleEndian.PutUint32(b[92:], 0) },
		"Datenoffset negativ": func(b []byte) { binary.LittleEndian.PutUint64(b[128:], 1<<62) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			d := sb(edit)
			c, _, err := AssembleMD([]disk.Device{d}, []string{"a"})
			if err == nil && (len(c.Members) == 0 || len(c.Members) > mdMaxDisks) {
				t.Fatalf("unplausibler Verbund angenommen: %d Mitglieder", len(c.Members))
			}
		})
	}
}

// FuzzMD: beliebige md-Superblöcke (v1.2 an Offset 4096) dürfen weder abstürzen noch einen
// unplausibel großen Verbund liefern.
func FuzzMD(f *testing.F) {
	seed := make([]byte, 4096)
	binary.LittleEndian.PutUint32(seed[0:], mdMagic)
	binary.LittleEndian.PutUint32(seed[4:], 1)
	binary.LittleEndian.PutUint32(seed[72:], 5)
	binary.LittleEndian.PutUint32(seed[88:], 128)
	binary.LittleEndian.PutUint32(seed[92:], 4)
	binary.LittleEndian.PutUint32(seed[160:], 1)
	binary.LittleEndian.PutUint32(seed[220:], 4)
	binary.LittleEndian.PutUint16(seed[258:], 1)
	f.Add(seed)
	f.Fuzz(func(t *testing.T, sb []byte) {
		d := testutil.NewMemDisk(1 << 16)
		copy(d.Data[4096:8192], sb)
		c, _, err := AssembleMD([]disk.Device{d}, []string{"a"})
		if err == nil && (len(c.Members) == 0 || len(c.Members) > mdMaxDisks) {
			t.Fatalf("unplausibler Verbund: %d Mitglieder", len(c.Members))
		}
	})
}
