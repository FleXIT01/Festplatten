package raid

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/ordered"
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

// Detect ermittelt RAID-Parameter. devs[i] == nil steht für ein fehlendes Mitglied.
func Detect(devs []disk.Device, names []string, o DetectOptions) ([]Candidate, []string, error) {
	var notes []string
	if c, note := detectMD(devs, names); c != nil {
		return []Candidate{*c}, []string{note}, nil
	}
	n := len(devs)
	if n > 8 {
		return nil, notes, fmt.Errorf("automatische Suche unterstützt bis 8 Mitglieder – Parameter angeben")
	}
	s := &search{o: o, devs: devs, names: names, members: make([]*cachedMember, n), chunks: o.Chunks, offs: o.Offsets}
	why := s.plan()
	notes = append(notes, why)
	res := s.run()
	stopped := o.Stop != nil && atomic.LoadInt32(o.Stop) != 0
	if stopped {
		notes = append(notes, "Suche angehalten – es wurden nicht alle Kombinationen geprüft")
	}
	if len(res) == 0 {
		return nil, notes, fmt.Errorf("keine plausible Konfiguration gefunden – Parameter manuell angeben (raid:LEVEL,CHUNK,LAYOUT:…)")
	}
	if len(res) > 1 && res[1].Score == res[0].Score {
		notes = append(notes, "MEHRDEUTIG: mehrere Konfigurationen sind gleich plausibel (zu wenig Inhalt zur Unterscheidung) – Kandidaten einzeln prüfen, z. B. mit 'fpt undelete' oder 'fpt part show'")
	}
	return res, notes, nil
}

// detectMD: Linux-md beschreibt sich selbst, dort gibt es nichts zu raten.
func detectMD(devs []disk.Device, names []string) (*Candidate, string) {
	var present []disk.Device
	var pnames []string
	for i, d := range devs {
		if d != nil {
			present, pnames = append(present, d), append(pnames, names[i])
		}
	}
	c, infos, err := AssembleMD(present, pnames)
	if err != nil {
		return nil, ""
	}
	dev, err := New(c)
	if err != nil {
		return nil, ""
	}
	s, why := Score(dev)
	return &Candidate{Config: c, Score: s + 100, Why: append([]string{"+100 md-Superblock"}, why...)},
		fmt.Sprintf("Linux-md-Metadaten v%s gefunden (Name %q) – Parameter direkt übernommen", infos[0].Version, infos[0].Name)
}

type rowKey struct{ chunk, off int64 }

// search probiert alle plausiblen Kombinationen durch.
type search struct {
	o       DetectOptions
	devs    []disk.Device
	names   []string
	members []*cachedMember
	levels  []int
	chunks  []int64
	offs    []int64
	rows    map[rowKey]*rowTable
	first   map[int64][]int // Mitglieder, die ab diesem Offset wie ein Volume-Anfang aussehen
}

type job struct {
	lv     int
	chunk  int64
	layout int
	off    int64
	perm   []int
}

// plan legt fest, was geprüft wird, und liefert die Begründung.
func (s *search) plan() string {
	for i, d := range s.devs {
		if d != nil {
			s.members[i] = newCachedMember(d)
		}
	}
	st := measureLevel(s.devs)
	lv, why := st.levels()
	if s.levels = lv; len(s.o.Levels) > 0 {
		s.levels = s.o.Levels
	}
	if len(s.chunks) == 0 {
		for _, k := range []int64{64, 512, 128, 256, 32, 16, 1024, 8, 4, 2048} { // Übliches zuerst: gilt bei Gleichstand
			s.chunks = append(s.chunks, k<<10)
		}
	}
	if len(s.offs) == 0 {
		if s.offs, s.first = findOffsets(s.devs); len(s.offs) > 6 {
			s.offs = s.offs[:6]
		}
	}
	s.rows = map[rowKey]*rowTable{}
	for _, off := range s.offs {
		for _, ch := range s.chunks {
			s.rows[rowKey{ch, off}] = &rowTable{}
		}
	}
	return why
}

// jobs ruft f für jede Kombination auf, bis f false liefert.
func (s *search) jobs(f func(job) bool) {
	perms := permutations(len(s.devs))
	for _, lv := range s.levels {
		layouts, chunks, ps := []int{0}, s.chunks, perms
		switch lv {
		case 5, 6:
			layouts = []int{LeftSymmetric, LeftAsymmetric, RightSymmetric, RightAsymmetric}
		case 10:
			layouts = []int{0x102}
		case 1:
			chunks, ps = []int64{0}, perms[:1]
		case -1:
			chunks = []int64{0}
		}
		for _, off := range s.offs {
			for _, ch := range chunks {
				for _, la := range layouts {
					for _, p := range ps {
						if j := (job{lv, ch, la, off, p}); s.plausible(j) && !f(j) {
							return
						}
					}
				}
			}
		}
	}
}

// plausible siebt ohne Lesen aus: Doppeltes und Reihenfolgen, bei denen der Volume-Anfang nicht vorne liegt.
func (s *search) plausible(j job) bool {
	last := -1
	for _, m := range j.perm { // fehlende Mitglieder sind untereinander austauschbar
		if s.devs[m] == nil {
			if m < last {
				return false
			}
			last = m
		}
	}
	n, pos := len(j.perm), 0
	switch j.lv {
	case 1:
		return true
	case 5, 6:
		c := Config{Level: j.lv, Layout: j.layout}
		_, _, pos = c.geometry(n, 0, 0)
	case 10:
		for i := 0; n%2 == 0 && i < n; i += 2 { // die zwei Spiegelhälften ebenso
			if j.perm[i] > j.perm[i+1] {
				return false
			}
		}
	}
	fm := s.first[j.off]
	if len(fm) == 0 || s.devs[j.perm[pos]] == nil { // fehlt genau dieses Mitglied, trägt höchstens die Parität die Signatur
		return true
	}
	for _, m := range fm {
		if j.perm[pos] == m {
			return true
		}
	}
	return false
}

const (
	firstRound = 20000 // so viele Kombinationen kommen in die genaue Prüfung
	deepPoints = 60
)

// run siebt zuerst alle Kombinationen grob und prüft die besten dann genau. Beste zuerst, bei Gleichstand in der
// Reihenfolge der Suche.
func (s *search) run() []Candidate {
	total := int64(0)
	s.jobs(func(job) bool { total++; return true })
	tried := s.each(total, firstRound, func(emit func(job) bool) { s.jobs(emit) }, s.try)
	jobs := make([]job, len(tried))
	for i, t := range tried {
		jobs[i] = t.job
	}
	top := s.o.Top
	if top <= 0 {
		top = 5
	}
	best := s.each(int64(len(jobs)), top, func(emit func(job) bool) {
		for _, j := range jobs {
			if !emit(j) {
				return
			}
		}
	}, s.verify)
	var res []Candidate
	for _, t := range best {
		res = append(res, t.Candidate)
	}
	return res
}

type rated struct {
	Candidate
	job job
}

// each bewertet Kombinationen auf allen Kernen und behält die besten.
func (s *search) each(total int64, limit int, produce func(func(job) bool), rate func(job) *rated) []rated {
	var res []rated
	trim := func() {
		sort.SliceStable(res, func(a, b int) bool { return res[a].Score > res[b].Score })
		if len(res) > limit {
			res = res[:limit]
		}
	}
	done := int64(0)
	_ = ordered.Run(ordered.Workers(), func(emit func(job) bool) error {
		produce(func(j job) bool { return (s.o.Stop == nil || atomic.LoadInt32(s.o.Stop) == 0) && emit(j) })
		return nil
	}, func() func(job) *rated { return rate }, func(c *rated) error {
		if done%256 == 0 && s.o.Progress != nil {
			s.o.Progress(done, total)
		}
		done++
		if c != nil {
			if res = append(res, *c); len(res) > 2*limit+1000 {
				trim()
			}
		}
		return nil
	})
	if s.o.Progress != nil {
		s.o.Progress(done, total)
	}
	trim()
	return res
}

func (s *search) config(j job) *Config {
	n := len(j.perm)
	c := &Config{Level: j.lv, Chunk: j.chunk, Layout: j.layout, Members: make([]disk.Device, n), Names: make([]string, n), DataOffset: make([]int64, n)}
	for pos, m := range j.perm {
		c.Names[pos], c.DataOffset[pos] = "missing", j.off
		if s.members[m] != nil {
			c.Members[pos], c.Names[pos] = s.members[m], s.names[m]
		}
	}
	return c
}

func (s *search) rowsOf(j job) []rowInfo {
	t := s.rows[rowKey{j.chunk, j.off}]
	if t == nil || j.lv < 4 || j.lv > 6 {
		return nil
	}
	t.once.Do(func() { t.load(s.devs, j.chunk, j.off) })
	return t.rows
}

// try bewertet eine Kombination grob (nil: passt nicht).
func (s *search) try(j job) *rated {
	c := s.config(j)
	dev, err := New(c)
	if err != nil {
		return nil
	}
	score, why := Score(dev)
	if ps, pw := parityEvidence(c, s.rowsOf(j), j.perm); pw != "" {
		score += ps
		why = append(why, fmt.Sprintf("%+d %s", ps, pw))
	}
	if score <= 0 {
		return nil
	}
	return &rated{Candidate{Config: c, Score: score, Why: why}, j}
}

// verify prüft zusätzlich Strukturen, die ihre eigene Lage kennen, und rechnet bei RAID 6 Q nach.
func (s *search) verify(j job) *rated {
	r := s.try(j)
	if r == nil {
		return nil
	}
	add := func(good, bad int, text string) {
		if good+bad >= 3 {
			p := (good - 2*bad) * deepPoints / (good + bad)
			r.Score += p
			r.Why = append(r.Why, fmt.Sprintf("%+d "+text, p, good, good+bad))
		}
	}
	good, bad := qEvidence(r.Config, s.rowsOf(j))
	add(good, bad, "zweite Parität: %d von %d Zeilen stimmen")
	dev, err := New(r.Config)
	if err != nil {
		return nil
	}
	good, bad = 0, 0
	for _, st := range volumeStarts(dev) {
		g, b := fsx.Evidence(dev, st)
		good, bad = good+g, bad+b
	}
	add(good, bad, "Dateisystem: %d von %d geprüften Strukturen liegen richtig")
	if r.Score <= 0 {
		return nil
	}
	return r
}

// volumeStarts liefert, wo auf d Dateisysteme beginnen (höchstens vier).
func volumeStarts(d disk.Device) []int64 {
	var out []int64
	if t, err := part.Read(d); err == nil {
		for _, p := range t.Partitions {
			if p.Type != 0x05 && p.Type != 0x0F && p.Type != 0x85 && len(out) < 4 {
				out = append(out, int64(p.StartLBA)*int64(t.SectorSize))
			}
		}
	}
	if len(out) == 0 {
		return []int64{0}
	}
	return out
}
