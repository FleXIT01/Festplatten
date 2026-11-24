package raid

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"sort"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// Candidate ist eine bewertete RAID-Konfiguration.
type Candidate struct {
	Config *Config
	Score  int
	Why    []string
}

// DetectOptions schränken die Suche ein.
type DetectOptions struct {
	Levels   []int   // leer = automatisch
	Chunks   []int64 // leer = 4 KiB … 2 MiB
	Offsets  []int64 // leer = automatisch suchen
	Progress func(done, total int64)
	Stop     *int32
	Top      int
}

func readAt(d disk.Device, off int64, n int) []byte {
	if d == nil || off < 0 || off+int64(n) > d.Size() {
		return nil
	}
	b := make([]byte, n)
	if _, err := d.ReadAt(b, off); err != nil {
		return nil
	}
	return b
}

// sampleOffsets liefert gleichmäßig verteilte Prüfpositionen.
func sampleOffsets(size int64, n int) []int64 {
	var out []int64
	for i := 1; i <= n; i++ {
		out = append(out, (size*int64(i)/int64(n+1))/4096*4096)
	}
	return out
}

// guessLevel prüft Spiegelung (RAID 1) und XOR-Parität (RAID 4/5).
func guessLevel(devs []disk.Device) (mirror, parity bool, why string) {
	min := int64(-1)
	present := 0
	for _, d := range devs {
		if d != nil {
			present++
			if min < 0 || d.Size() < min {
				min = d.Size()
			}
		}
	}
	if present < 2 || min <= 0 {
		return false, false, "zu wenige Mitglieder für eine Ebenen-Erkennung"
	}
	eq, xz, nonzero := 0, 0, 0
	for _, off := range sampleOffsets(min, 64) {
		var bs [][]byte
		for _, d := range devs {
			if d != nil {
				if b := readAt(d, off, 4096); b != nil {
					bs = append(bs, b)
				}
			}
		}
		if len(bs) < 2 {
			continue
		}
		allZero := true
		for _, b := range bs {
			if !bytes.Equal(b, make([]byte, 4096)) {
				allZero = false
			}
		}
		if allZero {
			continue
		}
		nonzero++
		same := true
		for _, b := range bs[1:] {
			if !bytes.Equal(b, bs[0]) {
				same = false
			}
		}
		if same {
			eq++
		}
		x := make([]byte, 4096)
		for _, b := range bs {
			for i := range x {
				x[i] ^= b[i]
			}
		}
		if bytes.Equal(x, make([]byte, 4096)) && !same {
			xz++
		}
	}
	if nonzero == 0 {
		return false, false, "Mitglieder enthalten an den Prüfstellen nur Nullen"
	}
	if eq*10 >= nonzero*9 {
		return true, false, fmt.Sprintf("%d/%d Stichproben identisch → Spiegelung (RAID 1)", eq, nonzero)
	}
	if present == len(devs) && xz*10 >= nonzero*7 {
		return false, true, fmt.Sprintf("%d/%d Stichproben XOR = 0 → Parität (RAID 5/4)", xz, nonzero)
	}
	return false, false, fmt.Sprintf("weder Spiegel noch einfache Parität (%d/%d gleich, %d XOR-0)", eq, nonzero, xz)
}

// startSignature erkennt einen Volume-Anfang (MBR/GPT/Bootsektor/Superblock).
func startSignature(b []byte) bool {
	if len(b) < 4096 {
		return false
	}
	if string(b[512:520]) == "EFI PART" {
		return true
	}
	if b[510] == 0x55 && b[511] == 0xAA {
		if fsx.ParseBoot(b[:512]) != nil {
			return true
		}
		// MBR mit plausiblem ersten Eintrag
		for i := 0; i < 4; i++ {
			e := b[446+16*i:]
			if e[4] != 0 && binary.LittleEndian.Uint32(e[8:]) > 0 && (e[0] == 0 || e[0] == 0x80) {
				return true
			}
		}
	}
	return fsx.ParseExtAt(b[1024:]) != nil || string(b[:4]) == "XFSB" || string(b[32:36]) == "NXSB"
}

// findOffsets sucht auf den Mitgliedern den Beginn der Nutzdaten (0, md-Offsets, NAS-Offsets …).
func findOffsets(devs []disk.Device) (offs []int64, first map[int64][]int) {
	first = map[int64][]int{}
	cands := []int64{0, 4096, 8192, 1 << 20, 2 << 20, 64 << 20, 128 << 20, 1 << 30}
	for o := int64(0); o < 8<<20; o += 4096 {
		cands = append(cands, o)
	}
	seen := map[int64]bool{}
	for _, o := range cands {
		if seen[o] {
			continue
		}
		seen[o] = true
		for i, d := range devs {
			if b := readAt(d, o, 4096); b != nil && startSignature(b) {
				first[o] = append(first[o], i)
			}
		}
	}
	for o := range first {
		offs = append(offs, o)
	}
	sort.Slice(offs, func(a, b int) bool { return offs[a] < offs[b] })
	if len(offs) == 0 {
		offs = []int64{0}
	}
	return
}

// parityEvidence prüft die Paritätsrotation inhaltsunabhängig: In Zeilen, in
// denen manche Chunks leer (Null) sind, darf der Paritäts-Chunk nicht leer sein.
func parityEvidence(c *Config) (int, string) {
	if c.Level != 5 && c.Level != 6 && c.Level != 4 {
		return 0, ""
	}
	n := len(c.Members)
	rows := c.MemberSize / c.Chunk
	step := rows/400 + 1
	probe := c.Chunk
	if probe > 4096 {
		probe = 4096
	}
	good, bad := 0, 0
	for r := int64(0); r < rows; r += step {
		pd, _, _ := c.geometry(n, r, 0)
		var zeroMask []bool
		nz := 0
		for i, m := range c.Members {
			if m == nil {
				zeroMask = append(zeroMask, false)
				continue
			}
			// Anfang und Ende des Chunks prüfen
			a := readAt(m, c.DataOffset[i]+r*c.Chunk, int(probe))
			b := readAt(m, c.DataOffset[i]+(r+1)*c.Chunk-probe, int(probe))
			z := a != nil && b != nil && bytes.Equal(a, make([]byte, len(a))) && bytes.Equal(b, make([]byte, len(b)))
			zeroMask = append(zeroMask, z)
			if !z {
				nz++
			}
		}
		if nz == 0 || nz == n {
			continue
		}
		if c.Members[pd] == nil {
			continue
		}
		if zeroMask[pd] {
			bad++
		} else {
			good++
		}
	}
	if good+bad < 3 {
		return 0, ""
	}
	s := (good - 4*bad) * 20 / (good + bad)
	return s, fmt.Sprintf("Paritätsrotation: %d passende, %d widersprechende Zeilen", good, bad)
}

// Score bewertet, wie plausibel ein zusammengesetztes Laufwerk ist.
func Score(d disk.Device) (int, []string) {
	score := 0
	var why []string
	add := func(n int, s string) {
		score += n
		why = append(why, fmt.Sprintf("+%d %s", n, s))
	}
	b0 := readAt(d, 0, 4096)
	if b0 == nil {
		return 0, nil
	}
	starts := []int64{}
	t, err := part.Read(d)
	if err == nil {
		switch t.Kind {
		case "gpt":
			if t.PrimaryOK {
				add(4, "GPT primär gültig")
			}
			if t.BackupOK {
				add(8, "GPT-Sicherung am Ende gültig")
			}
		case "mbr":
			add(1, "MBR")
		}
		for _, p := range t.Partitions {
			if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
				continue
			}
			starts = append(starts, int64(p.StartLBA)*int64(t.SectorSize))
		}
	}
	if len(starts) == 0 {
		starts = []int64{0}
	}
	if len(starts) > 4 {
		starts = starts[:4]
	}
	for _, st := range starts {
		inf := fsx.Detect(d, st)
		if inf == nil {
			continue
		}
		add(2, inf.Type+" am Partitionsanfang")
		score += farChecks(d, st, inf, add)
	}
	return score, why
}

func farChecks(d disk.Device, st int64, inf *fsx.Info, add func(int, string)) int {
	switch inf.Type {
	case "NTFS":
		b := readAt(d, st, 512)
		if b == nil {
			return 0
		}
		bps := int64(binary.LittleEndian.Uint16(b[11:]))
		spc := int64(b[13])
		if spc > 128 {
			spc = 1 << uint(256-spc)
		}
		if inf.Size > 0 {
			if bk := readAt(d, st+inf.Size-bps, 512); bk != nil && fsx.ParseBoot(bk) != nil {
				add(6, "NTFS-Sicherungs-Bootsektor")
			}
		}
		mft := int64(binary.LittleEndian.Uint64(b[0x30:])) * bps * spc
		ok := 0
		for i := 0; i < 8; i++ {
			r := readAt(d, st+mft+int64(i)*1024, 48)
			if r != nil && string(r[:4]) == "FILE" && binary.LittleEndian.Uint32(r[44:]) == uint32(i) {
				ok++
			}
		}
		if ok > 0 {
			add(ok, fmt.Sprintf("%d MFT-Datensätze in richtiger Folge", ok))
		}
	case "ext2", "ext3", "ext4":
		sb := readAt(d, st+1024, 1024)
		if sb == nil {
			return 0
		}
		e := fsx.ParseExtAt(sb)
		if e == nil || e.BlocksPerGroup == 0 {
			return 0
		}
		for _, g := range []int64{1, 3, 5, 7, 9, 25, 27, 49} {
			off := st + (e.FirstDataBlock+g*e.BlocksPerGroup)*e.BlockSize
			if off+1024 > st+inf.Size {
				break
			}
			if x := readAt(d, off, 1024); x != nil {
				if y := fsx.ParseExtAt(x); y != nil && y.GroupNr == g {
					add(3, fmt.Sprintf("ext-Sicherungs-Superblock Gruppe %d", g))
				}
			}
		}
	case "FAT32", "FAT16", "FAT12":
		b := readAt(d, st, 512)
		if b == nil {
			return 0
		}
		bps := int64(binary.LittleEndian.Uint16(b[11:]))
		res := int64(binary.LittleEndian.Uint16(b[14:]))
		fatsz := int64(binary.LittleEndian.Uint16(b[22:]))
		if fatsz == 0 {
			fatsz = int64(binary.LittleEndian.Uint32(b[36:]))
		}
		f1 := readAt(d, st+res*bps, 4096)
		f2 := readAt(d, st+(res+fatsz)*bps, 4096)
		if f1 != nil && f2 != nil && bytes.Equal(f1, f2) && f1[0] >= 0xF0 {
			add(6, "beide FAT-Kopien identisch")
		}
	case "XFS":
		b := readAt(d, st, 512)
		if b == nil {
			return 0
		}
		bs := int64(binary.BigEndian.Uint32(b[4:]))
		ag := int64(binary.BigEndian.Uint32(b[84:]))
		for k := int64(1); k <= 3; k++ {
			if x := readAt(d, st+k*ag*bs, 4); x != nil && string(x) == "XFSB" {
				add(4, fmt.Sprintf("XFS-AG-%d-Superblock", k))
			}
		}
	case "btrfs":
		if x := readAt(d, st+64<<20+0x40, 8); x != nil && string(x) == "_BHRfS_M" {
			add(6, "btrfs-Superblock-Spiegel (64 MiB)")
		}
	case "HFS+", "HFSX":
		if inf.Size > 0 {
			if x := readAt(d, st+inf.Size-1024, 2); x != nil && (string(x) == "H+" || string(x) == "HX") {
				add(6, "HFS+-Alternativ-Header am Ende")
			}
		}
	case "exFAT":
		if x := readAt(d, st+12*512, 512); x != nil && fsx.ParseBoot(x) != nil {
			add(2, "exFAT-Sicherungs-Bootregion")
		}
	}
	return 0
}

func permutations(n int) [][]int {
	var out [][]int
	a := make([]int, n)
	for i := range a {
		a[i] = i
	}
	var rec func(k int)
	rec = func(k int) {
		if k == n {
			out = append(out, append([]int(nil), a...))
			return
		}
		for i := k; i < n; i++ {
			a[k], a[i] = a[i], a[k]
			rec(k + 1)
			a[k], a[i] = a[i], a[k]
		}
	}
	rec(0)
	return out
}

// noClose verhindert, dass Bewertungs-Geräte die Mitglieder schließen.
type noClose struct{ disk.Device }

func (noClose) Close() error { return nil }

// Detect ermittelt RAID-Parameter. devs[i] == nil steht für ein fehlendes Mitglied.
func Detect(devs []disk.Device, names []string, o DetectOptions) ([]Candidate, []string, error) {
	var notes []string
	// 1) md-Metadaten
	var present []disk.Device
	var pnames []string
	for i, d := range devs {
		if d != nil {
			present, pnames = append(present, d), append(pnames, names[i])
		}
	}
	if c, infos, err := AssembleMD(present, pnames); err == nil {
		notes = append(notes, fmt.Sprintf("Linux-md-Metadaten v%s gefunden (Name %q) – Parameter direkt übernommen", infos[0].Version, infos[0].Name))
		if dev, err := New(c); err == nil {
			s, why := Score(dev)
			return []Candidate{{Config: c, Score: s + 100, Why: append([]string{"+100 md-Superblock"}, why...)}}, notes, nil
		}
	}
	n := len(devs)
	if n > 8 {
		return nil, notes, fmt.Errorf("automatische Suche unterstützt bis 8 Mitglieder – Parameter angeben")
	}
	mirror, parity, why := guessLevel(devs)
	notes = append(notes, why)
	levels := o.Levels
	if len(levels) == 0 {
		switch {
		case mirror:
			levels = []int{1}
		case parity:
			levels = []int{5}
		default:
			levels = []int{0, 5, 6, 10, -1}
			if n < 4 {
				levels = []int{0, 5, -1}
			}
		}
	}
	chunks := o.Chunks
	if len(chunks) == 0 {
		chunks = []int64{4 << 10, 8 << 10, 16 << 10, 32 << 10, 64 << 10, 128 << 10, 256 << 10, 512 << 10, 1 << 20, 2 << 20}
	}
	offs := o.Offsets
	var firstMember map[int64][]int
	if len(offs) == 0 {
		offs, firstMember = findOffsets(devs)
		if len(offs) > 6 {
			offs = offs[:6]
		}
	}
	perms := permutations(n)
	wrapped := make([]disk.Device, n)
	for i, d := range devs {
		if d != nil {
			wrapped[i] = noClose{d}
		}
	}
	type job struct {
		lv     int
		chunk  int64
		layout int
		off    int64
		perm   []int
	}
	var jobs []job
	for _, lv := range levels {
		layouts := []int{0}
		cs := chunks
		ps := perms
		switch lv {
		case 5:
			layouts = []int{LeftSymmetric, LeftAsymmetric, RightSymmetric, RightAsymmetric}
		case 6:
			layouts = []int{LeftSymmetric, LeftAsymmetric, RightSymmetric, RightAsymmetric}
		case 10:
			layouts = []int{0x102}
		case 1:
			cs, ps = []int64{0}, perms[:1]
		case -1:
			cs = []int64{0}
		}
		for _, off := range offs {
			for _, ch := range cs {
				for _, la := range layouts {
					for _, p := range ps {
						// Pruning: das Mitglied mit der Startsignatur muss Daten-Chunk 0 tragen
						if fm := firstMember[off]; len(fm) > 0 && (lv == 0 || lv == 5 || lv == -1) {
							pos0 := 0
							if lv == 5 && (la == RightSymmetric || la == RightAsymmetric) {
								pos0 = 1
							}
							ok := false
							for _, m := range fm {
								if p[pos0] == m {
									ok = true
								}
							}
							if !ok {
								continue
							}
						}
						jobs = append(jobs, job{lv, ch, la, off, p})
					}
				}
			}
		}
	}
	var res []Candidate
	for k, j := range jobs {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			break
		}
		if o.Progress != nil && k%32 == 0 {
			o.Progress(int64(k), int64(len(jobs)))
		}
		c := &Config{Level: j.lv, Chunk: j.chunk, Layout: j.layout, Members: make([]disk.Device, n), Names: make([]string, n), DataOffset: make([]int64, n)}
		for pos, m := range j.perm {
			c.Members[pos] = wrapped[m]
			c.Names[pos] = names[m]
			c.DataOffset[pos] = j.off
			if devs[m] == nil {
				c.Names[pos] = "missing"
			}
		}
		dev, err := New(c)
		if err != nil {
			continue
		}
		s, why := Score(dev)
		if ps, pw := parityEvidence(c); pw != "" {
			s += ps
			why = append(why, fmt.Sprintf("%+d %s", ps, pw))
		}
		if s > 0 {
			res = append(res, Candidate{Config: c, Score: s, Why: why})
		}
	}
	if o.Progress != nil {
		o.Progress(int64(len(jobs)), int64(len(jobs)))
	}
	sort.SliceStable(res, func(a, b int) bool { return res[a].Score > res[b].Score })
	top := o.Top
	if top <= 0 {
		top = 5
	}
	if len(res) > top {
		res = res[:top]
	}
	if len(res) == 0 {
		return nil, notes, fmt.Errorf("keine plausible Konfiguration gefunden – Parameter manuell angeben (raid:LEVEL,CHUNK,LAYOUT:…)")
	}
	if len(res) > 1 && res[1].Score == res[0].Score {
		notes = append(notes, "MEHRDEUTIG: mehrere Konfigurationen sind gleich plausibel (zu wenig Inhalt zur Unterscheidung) – Kandidaten einzeln prüfen, z. B. mit 'fpt undelete' oder 'fpt part show'")
	}
	return res, notes, nil
}

var _ = crc32.ChecksumIEEE
