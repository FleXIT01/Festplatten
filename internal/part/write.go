package part

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"sort"
	"time"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
)

// Align ist die Standardausrichtung (1 MiB).
const Align = 1 << 20

// NewTable erzeugt eine leere Tabelle ("gpt" oder "mbr").
func NewTable(d disk.Device, kind string) *Table {
	ss := d.SectorSize()
	t := &Table{Kind: kind, SectorSize: ss, DiskSectors: uint64(d.Size()) / uint64(ss)}
	if kind == "gpt" {
		t.DiskGUID = NewGUID()
		t.MaxEntries, t.EntrySize = 128, 128
		es := uint64((128*128 + ss - 1) / ss)
		t.FirstUsable = 2 + es
		t.LastUsable = t.DiskSectors - 1 - es - 1
	} else {
		b := make([]byte, 4)
		_, _ = (randReader{}).Read(b)
		t.MBRSig = binary.LittleEndian.Uint32(b)
		t.FirstUsable = 1
		t.LastUsable = t.DiskSectors - 1
	}
	return t
}

type randReader struct{}

func (randReader) Read(b []byte) (int, error) {
	g := NewGUID()
	return copy(b, g[:]), nil
}

func (t *Table) usableRange() (uint64, uint64) {
	ss := uint64(t.SectorSize)
	if t.Kind == "gpt" {
		es := (128*128 + ss - 1) / ss
		return 2 + es, t.DiskSectors - 2 - es
	}
	return 1, t.DiskSectors - 1
}

// FreeRegions liefert freie, ausgerichtete Bereiche [start,end] in Sektoren.
func (t *Table) FreeRegions() [][2]uint64 {
	first, last := t.usableRange()
	al := uint64(Align / t.SectorSize)
	type iv struct{ s, e uint64 }
	var used []iv
	for _, p := range t.Partitions {
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
			continue
		}
		used = append(used, iv{p.StartLBA, p.EndLBA})
	}
	sort.Slice(used, func(a, b int) bool { return used[a].s < used[b].s })
	var out [][2]uint64
	cur := first
	for _, u := range used {
		s := (cur + al - 1) / al * al
		if u.s > s && u.s-s >= al {
			out = append(out, [2]uint64{s, u.s - 1})
		}
		if u.e+1 > cur {
			cur = u.e + 1
		}
	}
	s := (cur + al - 1) / al * al
	if last > s && last-s+1 >= al {
		out = append(out, [2]uint64{s, last})
	}
	return out
}

// Add fügt eine Partition hinzu. start/size in Bytes (0 = automatisch/Rest).
func (t *Table) Add(start, size int64, typ string, name string) (*Partition, error) {
	ss := int64(t.SectorSize)
	var sLBA, eLBA uint64
	free := t.FreeRegions()
	if len(free) == 0 {
		return nil, fmt.Errorf("kein freier Platz")
	}
	if start > 0 {
		sLBA = uint64(start / ss)
		ok := false
		for _, f := range free {
			if sLBA >= f[0] && sLBA <= f[1] {
				ok = true
				eLBA = f[1]
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("Startposition liegt nicht in freiem Bereich")
		}
	} else {
		found := false
		for _, f := range free {
			if size == 0 || int64(f[1]-f[0]+1)*ss >= size {
				sLBA, eLBA = f[0], f[1]
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("kein freier Bereich mit %d Bytes", size)
		}
	}
	// MBR: ab der 4. Partition logisch (erweiterte Partition) – Platz für den EBR lassen
	logical := false
	if t.Kind == "mbr" && len(t.Partitions) >= 3 {
		logical = true
		if start == 0 {
			al := uint64(Align / ss)
			if sLBA+al >= eLBA {
				return nil, fmt.Errorf("kein Platz für weitere logische Partition")
			}
			sLBA += al
		}
	}
	if size > 0 {
		need := uint64((size + ss - 1) / ss)
		if sLBA+need-1 > eLBA {
			return nil, fmt.Errorf("nicht genug Platz (max. %d Bytes)", int64(eLBA-sLBA+1)*ss)
		}
		eLBA = sLBA + need - 1
	}
	p := Partition{StartLBA: sLBA, EndLBA: eLBA, Name: name, Logical: logical}
	if t.Kind == "gpt" {
		if typ == "" {
			typ = "linux"
		}
		g, err := GPTType(typ)
		if err != nil {
			return nil, err
		}
		p.TypeGUID = g
		p.GUID = NewGUID()
		p.TypeName = GPTTypeName(g)
		p.TypeID = g.String()
		p.GUIDStr = p.GUID.String()
		used := map[int]bool{}
		for _, q := range t.Partitions {
			used[q.Index] = true
		}
		for i := 1; ; i++ {
			if !used[i] {
				p.Index = i
				break
			}
		}
	} else {
		code, err := mbrCode(typ)
		if err != nil {
			return nil, err
		}
		p.Type = code
		p.TypeName = MBRTypeName(code)
		p.TypeID = fmt.Sprintf("0x%02X", code)
		p.Index = len(t.Partitions) + 1
	}
	t.Partitions = append(t.Partitions, p)
	sort.Slice(t.Partitions, func(a, b int) bool { return t.Partitions[a].StartLBA < t.Partitions[b].StartLBA })
	for i := range t.Partitions {
		if t.Partitions[i].StartLBA == sLBA {
			return &t.Partitions[i], nil
		}
	}
	return &p, nil
}

func mbrCode(typ string) (byte, error) {
	aliases := map[string]byte{"": 0x83, "linux": 0x83, "ntfs": 0x07, "exfat": 0x07, "windows": 0x07, "fat32": 0x0C, "fat16": 0x0E,
		"swap": 0x82, "lvm": 0x8E, "raid": 0xFD, "efi": 0xEF, "hfs": 0xAF, "extended": 0x0F}
	if c, ok := aliases[typ]; ok {
		return c, nil
	}
	var v uint
	if _, err := fmt.Sscanf(typ, "0x%x", &v); err == nil && v < 256 {
		return byte(v), nil
	}
	return 0, fmt.Errorf("unbekannter MBR-Typ %q (z. B. linux, ntfs, fat32, swap, 0x83)", typ)
}

// Delete entfernt Partition Nummer idx.
func (t *Table) Delete(idx int) error {
	for i, p := range t.Partitions {
		if p.Index == idx {
			t.Partitions = append(t.Partitions[:i], t.Partitions[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("Auf dem Laufwerk gibt es keine Partition %d", idx)
}

// Write schreibt die Tabelle auf das Gerät.
func Write(d disk.Device, t *Table) error {
	switch t.Kind {
	case "gpt":
		return writeGPT(d, t)
	case "mbr":
		return writeMBR(d, t)
	}
	return fmt.Errorf("Tabellentyp %q nicht schreibbar", t.Kind)
}

func putCHS(b []byte, lba uint64) {
	if lba >= 1024*255*63 {
		b[0], b[1], b[2] = 0xFE, 0xFF, 0xFF
		return
	}
	c := lba / (255 * 63)
	h := (lba / 63) % 255
	s := lba%63 + 1
	b[0] = byte(h)
	b[1] = byte(s) | byte((c>>2)&0xC0)
	b[2] = byte(c)
}

func mbrEntry(b []byte, boot bool, typ byte, start, count uint64) {
	if boot {
		b[0] = 0x80
	} else {
		b[0] = 0
	}
	putCHS(b[1:4], start)
	b[4] = typ
	putCHS(b[5:8], start+count-1)
	if start > 0xFFFFFFFF {
		start = 0xFFFFFFFF
	}
	if count > 0xFFFFFFFF {
		count = 0xFFFFFFFF
	}
	binary.LittleEndian.PutUint32(b[8:], uint32(start))
	binary.LittleEndian.PutUint32(b[12:], uint32(count))
}

func readSector0(d disk.Device, ss int) []byte {
	b, err := disk.ReadSectors(d, 0, ss)
	if err != nil {
		return make([]byte, ss)
	}
	out := make([]byte, ss)
	copy(out, b)
	return out
}

func writeGPT(d disk.Device, t *Table) error {
	ss := t.SectorSize
	last := t.DiskSectors - 1
	n := t.MaxEntries
	if n < 128 {
		n = 128
	}
	if len(t.Partitions) > n {
		n = len(t.Partitions)
	}
	esize := 128
	es := uint64((n*esize + ss - 1) / ss)
	first := 2 + es
	backEnt := last - es
	lastUse := backEnt - 1
	ents := make([]byte, int(es)*ss)
	for _, p := range t.Partitions {
		if p.Index < 1 || p.Index > n {
			return fmt.Errorf("ungültige Partitionsnummer %d", p.Index)
		}
		if p.StartLBA < first || p.EndLBA > lastUse || p.EndLBA < p.StartLBA {
			return fmt.Errorf("Partition %d (LBA %d–%d) liegt außerhalb des nutzbaren Bereichs %d–%d", p.Index, p.StartLBA, p.EndLBA, first, lastUse)
		}
		e := ents[(p.Index-1)*esize:]
		copy(e[0:16], p.TypeGUID[:])
		g := p.GUID
		if g.IsZero() {
			g = NewGUID()
		}
		copy(e[16:32], g[:])
		binary.LittleEndian.PutUint64(e[32:], p.StartLBA)
		binary.LittleEndian.PutUint64(e[40:], p.EndLBA)
		binary.LittleEndian.PutUint64(e[48:], p.Attrs)
		u := utf16.Encode([]rune(p.Name))
		for k := 0; k < len(u) && k < 36; k++ {
			binary.LittleEndian.PutUint16(e[56+2*k:], u[k])
		}
	}
	entCRC := crc32.ChecksumIEEE(ents[:n*esize])
	if t.DiskGUID.IsZero() {
		t.DiskGUID = NewGUID()
	}
	hdr := func(my, alt, entLBA uint64) []byte {
		h := make([]byte, ss)
		copy(h, "EFI PART")
		binary.LittleEndian.PutUint32(h[8:], 0x00010000)
		binary.LittleEndian.PutUint32(h[12:], 92)
		binary.LittleEndian.PutUint64(h[24:], my)
		binary.LittleEndian.PutUint64(h[32:], alt)
		binary.LittleEndian.PutUint64(h[40:], first)
		binary.LittleEndian.PutUint64(h[48:], lastUse)
		copy(h[56:72], t.DiskGUID[:])
		binary.LittleEndian.PutUint64(h[72:], entLBA)
		binary.LittleEndian.PutUint32(h[80:], uint32(n))
		binary.LittleEndian.PutUint32(h[84:], uint32(esize))
		binary.LittleEndian.PutUint32(h[88:], entCRC)
		binary.LittleEndian.PutUint32(h[16:], crc32.ChecksumIEEE(h[:92]))
		return h
	}
	mbr := readSector0(d, ss)
	for i := 446; i < 510; i++ {
		mbr[i] = 0
	}
	mbrEntry(mbr[446:], false, 0xEE, 1, last)
	mbr[510], mbr[511] = 0x55, 0xAA
	w := func(lba uint64, b []byte) error {
		if _, err := d.WriteAt(alignedCopy(b), int64(lba)*int64(ss)); err != nil {
			return fmt.Errorf("Schreiben bei LBA %d: %v", lba, err)
		}
		return nil
	}
	// Erst Sicherung, dann primär (so bleibt bei Abbruch eine Kopie gültig)
	if err := w(backEnt, ents); err != nil {
		return err
	}
	if err := w(last, hdr(last, 1, backEnt)); err != nil {
		return err
	}
	if err := w(2, ents); err != nil {
		return err
	}
	if err := w(1, hdr(1, last, 2)); err != nil {
		return err
	}
	if err := w(0, mbr); err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	return nil
}

func alignedCopy(b []byte) []byte {
	a := disk.AlignedBuf(len(b))
	copy(a, b)
	return a
}

// checkMBRRange: Lässt sich jede Partition in einer MBR-Tabelle ausdrücken, ohne sie selbst zu überdecken?
func checkMBRRange(ps []Partition) error {
	for _, p := range ps {
		if p.StartLBA == 0 { // dort steht die Tabelle selbst, sie zerstörte den Anfang des Dateisystems
			return fmt.Errorf("Partition %d beginnt ganz am Anfang des Laufwerks, dort muss die Partitionstabelle stehen", p.Index)
		}
		if p.EndLBA > 0xFFFFFFFF {
			return fmt.Errorf("MBR unterstützt nur 2 TiB (bei 512-Byte-Sektoren) – GPT verwenden")
		}
	}
	return nil
}

func writeMBR(d disk.Device, t *Table) error {
	ss := t.SectorSize
	mbr := readSector0(d, ss)
	for i := 446; i < 510; i++ {
		mbr[i] = 0
	}
	if t.MBRSig != 0 {
		binary.LittleEndian.PutUint32(mbr[440:], t.MBRSig)
	}
	var prim, logical []Partition
	for _, p := range t.Partitions {
		switch {
		case p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85:
			continue
		case p.Logical:
			logical = append(logical, p)
		default:
			prim = append(prim, p)
		}
	}
	sort.Slice(prim, func(a, b int) bool { return prim[a].StartLBA < prim[b].StartLBA })
	if len(logical) == 0 && len(prim) > 4 {
		logical = prim[3:]
		prim = prim[:3]
	}
	maxPrim := 4
	if len(logical) > 0 {
		maxPrim = 3
	}
	if len(prim) > maxPrim {
		return fmt.Errorf("MBR erlaubt maximal %d primäre Partitionen", maxPrim)
	}
	if err := checkMBRRange(append(prim, logical...)); err != nil {
		return err
	}
	slot := 0
	for _, p := range prim {
		mbrEntry(mbr[446+16*slot:], p.Bootable, p.Type, p.StartLBA, p.Sectors())
		slot++
	}
	type ebr struct {
		lba uint64
		b   []byte
	}
	var ebrs []ebr
	if len(logical) > 0 {
		sort.Slice(logical, func(a, b int) bool { return logical[a].StartLBA < logical[b].StartLBA })
		extStart := logical[0].StartLBA - 1
		al := uint64(Align / ss)
		if logical[0].StartLBA > al {
			extStart = logical[0].StartLBA - al
		}
		for _, p := range prim {
			if p.EndLBA >= extStart && p.StartLBA <= logical[len(logical)-1].EndLBA {
				extStart = logical[0].StartLBA - 1
			}
		}
		extEnd := logical[len(logical)-1].EndLBA
		mbrEntry(mbr[446+16*slot:], false, 0x0F, extStart, extEnd-extStart+1)
		for i, p := range logical {
			lba := p.StartLBA - 1
			if i == 0 {
				lba = extStart
			}
			if i > 0 && lba <= logical[i-1].EndLBA {
				return fmt.Errorf("keine Lücke für EBR vor logischer Partition bei LBA %d", p.StartLBA)
			}
			b := make([]byte, ss)
			mbrEntry(b[446:], p.Bootable, p.Type, p.StartLBA-lba, p.Sectors())
			binary.LittleEndian.PutUint32(b[446+8:], uint32(p.StartLBA-lba))
			if i+1 < len(logical) {
				next := logical[i+1].StartLBA - 1
				mbrEntry(b[462:], false, 0x05, next-extStart, logical[i+1].EndLBA-next+1)
				binary.LittleEndian.PutUint32(b[462+8:], uint32(next-extStart))
			}
			b[510], b[511] = 0x55, 0xAA
			ebrs = append(ebrs, ebr{lba, b})
		}
	}
	mbr[510], mbr[511] = 0x55, 0xAA
	for _, e := range ebrs {
		if _, err := d.WriteAt(alignedCopy(e.b), int64(e.lba)*int64(ss)); err != nil {
			return err
		}
	}
	if _, err := d.WriteAt(alignedCopy(mbr), 0); err != nil {
		return err
	}
	// alte GPT-Reste entfernen, sonst bevorzugen manche Systeme die GPT
	z := make([]byte, ss)
	if b, _ := disk.ReadSectors(d, int64(ss), 8); string(b) == "EFI PART" {
		_, _ = d.WriteAt(alignedCopy(z), int64(ss))
	}
	if err := d.Sync(); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	return nil
}

// Fix repariert GPT (primär aus Sicherung oder umgekehrt, Sicherung ans Ende).
func Fix(d disk.Device) (*Table, []string, error) {
	t, err := Read(d)
	if err != nil {
		return nil, nil, err
	}
	var actions []string
	if t.Kind != "gpt" {
		return t, nil, fmt.Errorf("Reparatur benötigt eine GPT (gefunden: %s) – für MBR 'fpt part scan' nutzen", t.Kind)
	}
	if !t.PrimaryOK && !t.BackupOK {
		return t, nil, fmt.Errorf("weder primäre noch Sicherungs-GPT gültig – 'fpt part scan --write' rekonstruiert die Tabelle")
	}
	if !t.PrimaryOK {
		actions = append(actions, "Primäre GPT aus Sicherung wiederhergestellt")
	}
	if !t.BackupOK {
		actions = append(actions, "GPT-Sicherung neu geschrieben")
	}
	if t.BackupLBA != 0 && t.BackupLBA != t.DiskSectors-1 {
		actions = append(actions, "GPT-Sicherung an das Laufwerksende verschoben")
	}
	actions = append(actions, "Schutz-MBR und Prüfsummen erneuert")
	if err := writeGPT(d, t); err != nil {
		return t, actions, err
	}
	nt, err := Read(d)
	return nt, actions, err
}

// ---------- Sicherung / Wiederherstellung ----------

// Backup ist eine Tabellensicherung.
type Backup struct {
	Tool        string      `json:"tool"`
	Created     time.Time   `json:"created"`
	Device      string      `json:"device"`
	SectorSize  int         `json:"sector_size"`
	DiskSectors uint64      `json:"disk_sectors"`
	Kind        string      `json:"kind"`
	Chunks      []BackupRaw `json:"chunks"`
	Table       *Table      `json:"table"`
}

// BackupRaw ist ein gesicherter Sektorbereich.
type BackupRaw struct {
	LBA  uint64 `json:"lba"`
	Data string `json:"data"` // base64
}

// SaveBackup sichert alle Tabellen-Sektoren in eine JSON-Datei.
func SaveBackup(d disk.Device, path string) (*Backup, error) {
	t, err := Read(d)
	if err != nil {
		return nil, err
	}
	ss := t.SectorSize
	bk := &Backup{Tool: "fpt", Created: time.Now(), Device: d.Path(), SectorSize: ss, DiskSectors: t.DiskSectors, Kind: t.Kind, Table: t}
	add := func(lba uint64, n int) {
		b, err := disk.ReadSectors(d, int64(lba)*int64(ss), n*ss)
		if err == nil {
			bk.Chunks = append(bk.Chunks, BackupRaw{LBA: lba, Data: base64.StdEncoding.EncodeToString(b)})
		}
	}
	head := 34 * 512 / ss
	if head < 2 {
		head = 2
	}
	if t.FirstUsable > 0 && int(t.FirstUsable) > head && t.FirstUsable < 4096 {
		head = int(t.FirstUsable)
	}
	add(0, head)
	if t.Kind == "gpt" {
		tail := head - 1
		add(t.DiskSectors-uint64(tail), tail)
	}
	for _, p := range t.Partitions {
		if p.Logical {
			add(p.StartLBA-1, 1)
		}
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
			add(p.StartLBA, 1)
		}
	}
	b, _ := json.MarshalIndent(bk, "", "  ")
	return bk, atomicfile.Write(path, b, 0o644)
}

// RestoreBackup schreibt eine Sicherung zurück.
func RestoreBackup(d disk.Device, path string, force bool) (*Backup, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var bk Backup
	if err := json.Unmarshal(b, &bk); err != nil {
		return nil, fmt.Errorf("Das ist keine Sicherung einer Partitionstabelle (%v)", err)
	}
	if bk.SectorSize != d.SectorSize() && !d.IsFile() {
		return nil, fmt.Errorf("Sektorgröße passt nicht (%d ≠ %d)", bk.SectorSize, d.SectorSize())
	}
	cur := uint64(d.Size()) / uint64(bk.SectorSize)
	if cur != bk.DiskSectors && !force {
		return nil, fmt.Errorf("Laufwerksgröße weicht ab (%d ≠ %d Sektoren) – mit --force trotzdem (danach 'fpt part fix')", cur, bk.DiskSectors)
	}
	for _, c := range bk.Chunks {
		data, err := base64.StdEncoding.DecodeString(c.Data)
		if err != nil {
			return nil, err
		}
		lba := c.LBA
		if lba >= bk.DiskSectors/2 && cur != bk.DiskSectors {
			lba = lba + cur - bk.DiskSectors
		}
		if _, err := d.WriteAt(alignedCopy(data), int64(lba)*int64(bk.SectorSize)); err != nil {
			return nil, err
		}
	}
	if err := d.Sync(); err != nil {
		return nil, err
	}
	_ = disk.RereadPartitions(d)
	return &bk, nil
}
