// Package part liest, schreibt, repariert und rekonstruiert MBR- und
// GPT-Partitionstabellen (inkl. Suche verlorener Partitionen).
package part

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"strings"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// GUID im Mixed-Endian-Format von GPT.
type GUID [16]byte

func (g GUID) String() string {
	b := g[:]
	return fmt.Sprintf("%08X-%04X-%04X-%02X%02X-%X", binary.LittleEndian.Uint32(b[0:]), binary.LittleEndian.Uint16(b[4:]),
		binary.LittleEndian.Uint16(b[6:]), b[8], b[9], b[10:16])
}

// IsZero meldet eine leere GUID.
func (g GUID) IsZero() bool { return g == GUID{} }

// ParseGUID liest "XXXXXXXX-XXXX-XXXX-XXXX-XXXXXXXXXXXX".
func ParseGUID(s string) (GUID, error) {
	var g GUID
	s = strings.ToUpper(strings.TrimSpace(s))
	var a uint32
	var b, c uint16
	var d [8]byte
	if _, err := fmt.Sscanf(s, "%08X-%04X-%04X-%02X%02X-%02X%02X%02X%02X%02X%02X", &a, &b, &c, &d[0], &d[1], &d[2], &d[3], &d[4], &d[5], &d[6], &d[7]); err != nil {
		return g, fmt.Errorf("ungültige GUID %q", s)
	}
	binary.LittleEndian.PutUint32(g[0:], a)
	binary.LittleEndian.PutUint16(g[4:], b)
	binary.LittleEndian.PutUint16(g[6:], c)
	copy(g[8:], d[:])
	return g, nil
}

// NewGUID erzeugt eine zufällige GUID (v4).
func NewGUID() GUID {
	var g GUID
	_, _ = rand.Read(g[:])
	g[7] = (g[7] & 0x0f) | 0x40
	g[8] = (g[8] & 0x3f) | 0x80
	return g
}

func mustGUID(s string) GUID {
	g, err := ParseGUID(s)
	if err != nil {
		panic(err)
	}
	return g
}

// Bekannte GPT-Typen.
var gptTypes = []struct {
	alias, guid, name string
}{
	{"efi", "C12A7328-F81F-11D2-BA4B-00A0C93EC93B", "EFI-Systempartition"},
	{"msr", "E3C9E316-0B5C-4DB8-817D-F92DF00215AE", "Microsoft reserviert"},
	{"windows", "EBD0A0A2-B9E5-4433-87C0-68B6B72699C7", "Microsoft Basisdaten (NTFS/FAT/exFAT)"},
	{"winre", "DE94BBA4-06D1-4D40-A16A-BFD50179D6AC", "Windows-Wiederherstellung"},
	{"ldm-meta", "5808C8AA-7E8F-42E0-85D2-E1E90434CFB3", "Windows LDM-Metadaten"},
	{"ldm-data", "AF9B60A0-1431-4F62-BC68-3311714A69AD", "Windows LDM-Daten"},
	{"storage-spaces", "E75CAF8F-F680-4CEE-AFA3-B001E56EFC2D", "Windows Speicherplätze"},
	{"linux", "0FC63DAF-8483-4772-8E79-3D69D8477DE4", "Linux-Dateisystem"},
	{"linux-root-x86-64", "4F68BCE3-E8CD-4DB1-96E7-FBCAF984B709", "Linux root (x86-64)"},
	{"linux-home", "933AC7E1-2EB4-4F13-B844-0E14E2AEF915", "Linux /home"},
	{"swap", "0657FD6D-A4AB-43C4-84E5-0933C84B4F4F", "Linux-Swap"},
	{"lvm", "E6D6D379-F507-44C2-A23C-238F2A3DF928", "Linux LVM"},
	{"raid", "A19D880F-05FC-4D3B-A006-743F0F84911E", "Linux RAID"},
	{"luks", "CA7D7CCB-63ED-4C53-861C-1742536059CC", "Linux LUKS"},
	{"bios-boot", "21686148-6449-6E6F-744E-656564454649", "BIOS-Boot"},
	{"apfs", "7C3457EF-0000-11AA-AA11-00306543ECAC", "Apple APFS"},
	{"hfs", "48465300-0000-11AA-AA11-00306543ECAC", "Apple HFS+"},
	{"apple-boot", "426F6F74-0000-11AA-AA11-00306543ECAC", "Apple Boot (Recovery)"},
	{"zfs", "6A898CC3-1DD2-11B2-99A6-080020736631", "ZFS / Solaris /usr"},
	{"freebsd", "516E7CB6-6ECF-11D6-8FF8-00022D09712B", "FreeBSD UFS"},
	{"chromeos", "FE3A2A5D-4F32-41A7-B725-ACCC3285A309", "ChromeOS Kernel"},
	{"xbootldr", "BC13C2FF-59E6-4262-A352-B275FD6F7172", "Linux erweiterte Boot-Partition"},
}

// GPTType sucht einen Typ per Alias oder GUID.
func GPTType(s string) (GUID, error) {
	for _, t := range gptTypes {
		if strings.EqualFold(t.alias, s) {
			return mustGUID(t.guid), nil
		}
	}
	return ParseGUID(s)
}

// GPTTypeName liefert den Klartextnamen.
func GPTTypeName(g GUID) string {
	s := g.String()
	for _, t := range gptTypes {
		if t.guid == s {
			return t.name
		}
	}
	return s
}

// GPTTypeAliases liefert alle Kurzformen.
func GPTTypeAliases() []string {
	var out []string
	for _, t := range gptTypes {
		out = append(out, t.alias+" – "+t.name)
	}
	return out
}

var mbrTypes = map[byte]string{
	0x00: "leer", 0x01: "FAT12", 0x04: "FAT16 <32M", 0x05: "Erweitert", 0x06: "FAT16", 0x07: "NTFS/exFAT/HPFS",
	0x0B: "FAT32 (CHS)", 0x0C: "FAT32 (LBA)", 0x0E: "FAT16 (LBA)", 0x0F: "Erweitert (LBA)", 0x11: "FAT12 versteckt",
	0x12: "Diagnose/Recovery", 0x17: "NTFS versteckt", 0x1B: "FAT32 versteckt", 0x1C: "FAT32 LBA versteckt",
	0x27: "Windows RE", 0x42: "Windows LDM", 0x82: "Linux-Swap", 0x83: "Linux", 0x85: "Linux erweitert", 0x8E: "Linux LVM",
	0xA5: "FreeBSD", 0xA6: "OpenBSD", 0xA8: "macOS UFS", 0xAB: "macOS Boot", 0xAF: "HFS/HFS+", 0xBE: "Solaris Boot",
	0xDA: "Keine Dateisystemdaten", 0xDE: "Dell Utility", 0xEE: "GPT-Schutz", 0xEF: "EFI-System", 0xFB: "VMware VMFS",
	0xFD: "Linux RAID", 0x27 + 0x80: "",
}

// MBRTypeName liefert den Namen eines MBR-Typs.
func MBRTypeName(t byte) string {
	if n, ok := mbrTypes[t]; ok && n != "" {
		return n
	}
	return fmt.Sprintf("Typ 0x%02X", t)
}

// Partition ist ein Tabelleneintrag.
type Partition struct {
	Index    int       `json:"index"`
	StartLBA uint64    `json:"start_lba"`
	EndLBA   uint64    `json:"end_lba"` // inklusive
	Type     byte      `json:"mbr_type,omitempty"`
	TypeGUID GUID      `json:"-"`
	GUID     GUID      `json:"-"`
	Name     string    `json:"name,omitempty"`
	Attrs    uint64    `json:"attributes,omitempty"`
	Bootable bool      `json:"bootable,omitempty"`
	Logical  bool      `json:"logical,omitempty"`
	FS       *fsx.Info `json:"filesystem,omitempty"`
	TypeName string    `json:"type"`
	TypeID   string    `json:"type_id"`
	GUIDStr  string    `json:"guid,omitempty"`
}

// Sectors liefert die Größe in Sektoren.
func (p *Partition) Sectors() uint64 { return p.EndLBA - p.StartLBA + 1 }

// Table ist eine gelesene Partitionstabelle.
type Table struct {
	Kind        string      `json:"kind"` // gpt, mbr, none
	SectorSize  int         `json:"sector_size"`
	DiskSectors uint64      `json:"disk_sectors"`
	DiskGUID    GUID        `json:"-"`
	DiskGUIDStr string      `json:"disk_guid,omitempty"`
	MBRSig      uint32      `json:"mbr_signature,omitempty"`
	FirstUsable uint64      `json:"first_usable,omitempty"`
	LastUsable  uint64      `json:"last_usable,omitempty"`
	MaxEntries  int         `json:"max_entries,omitempty"`
	EntrySize   int         `json:"entry_size,omitempty"`
	Partitions  []Partition `json:"partitions"`
	Problems    []string    `json:"problems,omitempty"`
	PrimaryOK   bool        `json:"gpt_primary_ok,omitempty"`
	BackupOK    bool        `json:"gpt_backup_ok,omitempty"`
	BackupLBA   uint64      `json:"gpt_backup_lba,omitempty"`
	Hybrid      bool        `json:"hybrid_mbr,omitempty"`
	WholeFS     *fsx.Info   `json:"whole_disk_filesystem,omitempty"`
}

func readLBA(d disk.Device, lba uint64, ss int, n int) ([]byte, error) {
	if ss <= 0 || lba > uint64(1<<62)/uint64(ss) { // Byte-Offset muss in int64 passen
		return nil, fmt.Errorf("LBA %d außerhalb des Laufwerks", lba)
	}
	return disk.ReadSectors(d, int64(lba)*int64(ss), n*ss)
}

// gptHeader ist ein dekodierter GPT-Header.
type gptHeader struct {
	raw        []byte
	myLBA      uint64
	altLBA     uint64
	firstUse   uint64
	lastUse    uint64
	diskGUID   GUID
	entriesLBA uint64
	numEntries uint32
	entrySize  uint32
	entriesCRC uint32
	headerOK   bool
}

func parseGPTHeader(b []byte) *gptHeader {
	if len(b) < 92 || string(b[0:8]) != "EFI PART" {
		return nil
	}
	hs := binary.LittleEndian.Uint32(b[12:])
	// Vergleich in uint64: auf 32-Bit-Systemen würde int(hs) bei Werten ab 2³¹ negativ und die
	// Prüfung unterlaufen – b[:hs] stürzte dann mit „slice bounds out of range“ ab.
	if hs < 92 || uint64(hs) > uint64(len(b)) {
		return nil
	}
	h := &gptHeader{raw: b[:hs]}
	crc := binary.LittleEndian.Uint32(b[16:])
	tmp := make([]byte, hs)
	copy(tmp, b[:hs])
	binary.LittleEndian.PutUint32(tmp[16:], 0)
	h.headerOK = crc32.ChecksumIEEE(tmp) == crc
	h.myLBA = binary.LittleEndian.Uint64(b[24:])
	h.altLBA = binary.LittleEndian.Uint64(b[32:])
	h.firstUse = binary.LittleEndian.Uint64(b[40:])
	h.lastUse = binary.LittleEndian.Uint64(b[48:])
	copy(h.diskGUID[:], b[56:72])
	h.entriesLBA = binary.LittleEndian.Uint64(b[72:])
	h.numEntries = binary.LittleEndian.Uint32(b[80:])
	h.entrySize = binary.LittleEndian.Uint32(b[84:])
	h.entriesCRC = binary.LittleEndian.Uint32(b[88:])
	return h
}

func readGPTEntries(d disk.Device, h *gptHeader, ss int) ([]byte, bool, error) {
	// Eintragsgröße auch nach oben begrenzen (UEFI: 128·2ⁿ, real immer 128) und die Tabelle muss auf
	// dem Laufwerk liegen – sonst forderte ein beschädigter Kopf vor dem Lesen bis zu Gigabytes Speicher an.
	if h.entrySize < 128 || h.entrySize > 4096 || h.numEntries == 0 || h.numEntries > 16384 ||
		h.entriesLBA >= uint64(d.Size())/uint64(ss) {
		return nil, false, fmt.Errorf("unplausible GPT-Eintragsgröße/-anzahl")
	}
	total := int(h.numEntries) * int(h.entrySize)
	n := (total + ss - 1) / ss
	b, err := readLBA(d, h.entriesLBA, ss, n)
	if err != nil {
		return nil, false, err
	}
	b = b[:total]
	return b, crc32.ChecksumIEEE(b) == h.entriesCRC, nil
}

func parseGPTEntries(b []byte, esize int) []Partition {
	var out []Partition
	for i := 0; i*esize+128 <= len(b); i++ {
		e := b[i*esize:]
		var tg GUID
		copy(tg[:], e[0:16])
		if tg.IsZero() {
			continue
		}
		p := Partition{Index: i + 1, TypeGUID: tg}
		copy(p.GUID[:], e[16:32])
		p.StartLBA = binary.LittleEndian.Uint64(e[32:])
		p.EndLBA = binary.LittleEndian.Uint64(e[40:])
		p.Attrs = binary.LittleEndian.Uint64(e[48:])
		u := make([]uint16, 36)
		for k := range u {
			u[k] = binary.LittleEndian.Uint16(e[56+2*k:])
		}
		for k, c := range u {
			if c == 0 {
				u = u[:k]
				break
			}
		}
		p.Name = string(utf16.Decode(u))
		p.TypeName = GPTTypeName(tg)
		p.TypeID = tg.String()
		p.GUIDStr = p.GUID.String()
		out = append(out, p)
	}
	return out
}

// DetectSectorSize prüft, ob ein Image 4K-Sektoren nutzt (GPT bei 4096).
func DetectSectorSize(d disk.Device) int {
	ss := d.SectorSize()
	if !d.IsFile() {
		return ss
	}
	if b, err := disk.ReadSectors(d, 512, 8); err == nil && string(b) == "EFI PART" {
		return 512
	}
	if b, err := disk.ReadSectors(d, 4096, 8); err == nil && string(b) == "EFI PART" {
		return 4096
	}
	return ss
}

// Read liest die Partitionstabelle.
func Read(d disk.Device) (*Table, error) {
	ss := DetectSectorSize(d)
	t := &Table{SectorSize: ss, DiskSectors: uint64(d.Size()) / uint64(ss), Kind: "none"}
	mbr, err := readLBA(d, 0, ss, 1)
	if err != nil {
		return nil, fmt.Errorf("Sektor 0 lesen: %v", err)
	}
	hasMBR := mbr[510] == 0x55 && mbr[511] == 0xAA
	protective := false
	if hasMBR {
		t.MBRSig = binary.LittleEndian.Uint32(mbr[440:])
		nonEE := 0
		for i := 0; i < 4; i++ {
			e := mbr[446+16*i:]
			if e[4] == 0xEE {
				protective = true
			} else if e[4] != 0 {
				nonEE++
			}
		}
		if protective && nonEE > 0 {
			t.Hybrid = true
		}
	}
	// GPT
	var prim, back *gptHeader
	if b, err := readLBA(d, 1, ss, 1); err == nil {
		prim = parseGPTHeader(b)
	}
	lastLBA := t.DiskSectors - 1
	if prim != nil && prim.altLBA > 0 && prim.altLBA <= lastLBA {
		if b, err := readLBA(d, prim.altLBA, ss, 1); err == nil {
			back = parseGPTHeader(b)
		}
		if prim.altLBA != lastLBA {
			t.Problems = append(t.Problems, fmt.Sprintf("GPT-Backup liegt nicht am Laufwerksende (LBA %d statt %d) – nach Klonen auf größeres Laufwerk? 'fpt part fix' behebt das", prim.altLBA, lastLBA))
		}
	}
	if back == nil {
		if b, err := readLBA(d, lastLBA, ss, 1); err == nil {
			back = parseGPTHeader(b)
		}
	}
	if prim != nil || back != nil {
		t.Kind = "gpt"
		use := prim
		if prim != nil && prim.headerOK {
			ents, ok, err := readGPTEntries(d, prim, ss)
			if err == nil && ok {
				t.PrimaryOK = true
				t.Partitions = parseGPTEntries(ents, int(prim.entrySize))
			} else {
				t.Problems = append(t.Problems, "Primäre GPT-Einträge beschädigt (CRC)")
			}
		} else if prim != nil {
			t.Problems = append(t.Problems, "Primärer GPT-Header beschädigt (CRC)")
		} else {
			t.Problems = append(t.Problems, "Primärer GPT-Header fehlt")
		}
		if back != nil && back.headerOK {
			ents, ok, err := readGPTEntries(d, back, ss)
			if err == nil && ok {
				t.BackupOK = true
				t.BackupLBA = back.myLBA
				if !t.PrimaryOK {
					t.Partitions = parseGPTEntries(ents, int(back.entrySize))
					use = back
					t.Problems = append(t.Problems, "Tabelle aus GPT-Sicherung gelesen – 'fpt part fix' stellt die primäre GPT wieder her")
				}
			} else {
				t.Problems = append(t.Problems, "GPT-Sicherungseinträge beschädigt (CRC)")
			}
		} else {
			t.Problems = append(t.Problems, "GPT-Sicherungsheader fehlt oder beschädigt")
		}
		if use == nil {
			use = back
		}
		if use != nil {
			t.DiskGUID = use.diskGUID
			t.DiskGUIDStr = use.diskGUID.String()
			t.FirstUsable, t.LastUsable = use.firstUse, use.lastUse
			t.MaxEntries, t.EntrySize = int(use.numEntries), int(use.entrySize)
		}
		if !protective && hasMBR {
			t.Problems = append(t.Problems, "GPT vorhanden, aber kein Schutz-MBR (0xEE)")
		}
		if !t.PrimaryOK && !t.BackupOK {
			t.Problems = append(t.Problems, "Keine gültige GPT – 'fpt part scan' sucht verlorene Partitionen")
		}
	} else if hasMBR && fsx.ParseBoot(mbr) != nil {
		// Volume-Bootsektor (NTFS/FAT/exFAT) ohne Partitionstabelle
		t.Kind = "superfloppy"
		t.WholeFS = fsx.Detect(d, 0)
	} else if hasMBR {
		t.Kind = "mbr"
		t.Partitions = parseMBR(d, mbr, ss, t)
	}
	if len(t.Partitions) == 0 && t.Kind != "gpt" {
		if inf := fsx.Detect(d, 0); inf != nil && inf.Type != "GPT-Laufwerk" {
			t.Kind = "superfloppy"
			t.WholeFS = inf
		}
	}
	for i := range t.Partitions {
		p := &t.Partitions[i]
		p.FS = fsx.Detect(d, int64(p.StartLBA)*int64(ss))
		if p.EndLBA >= t.DiskSectors {
			t.Problems = append(t.Problems, fmt.Sprintf("Partition %d reicht über das Laufwerksende hinaus", p.Index))
		}
		for j := 0; j < i; j++ {
			q := &t.Partitions[j]
			if p.StartLBA <= q.EndLBA && q.StartLBA <= p.EndLBA && !(q.Type == 0x05 || q.Type == 0x0F || q.Type == 0x85) {
				t.Problems = append(t.Problems, fmt.Sprintf("Partitionen %d und %d überlappen", q.Index, p.Index))
			}
		}
	}
	return t, nil
}

func parseMBR(d disk.Device, mbr []byte, ss int, t *Table) []Partition {
	var out []Partition
	for i := 0; i < 4; i++ {
		e := mbr[446+16*i:]
		typ := e[4]
		start := uint64(binary.LittleEndian.Uint32(e[8:]))
		cnt := uint64(binary.LittleEndian.Uint32(e[12:]))
		if typ == 0 || cnt == 0 {
			continue
		}
		p := Partition{Index: i + 1, Type: typ, StartLBA: start, EndLBA: start + cnt - 1, Bootable: e[0] == 0x80,
			TypeName: MBRTypeName(typ), TypeID: fmt.Sprintf("0x%02X", typ)}
		out = append(out, p)
		if typ == 0x05 || typ == 0x0F || typ == 0x85 {
			out = append(out, parseEBR(d, start, ss, t)...)
		}
	}
	return out
}

func parseEBR(d disk.Device, extStart uint64, ss int, t *Table) []Partition {
	var out []Partition
	cur := extStart
	idx := 5
	seen := map[uint64]bool{}
	for k := 0; k < 128; k++ {
		if seen[cur] {
			t.Problems = append(t.Problems, "Schleife in der Kette erweiterter Partitionen")
			break
		}
		seen[cur] = true
		b, err := readLBA(d, cur, ss, 1)
		if err != nil || b[510] != 0x55 || b[511] != 0xAA {
			t.Problems = append(t.Problems, fmt.Sprintf("EBR bei LBA %d beschädigt", cur))
			break
		}
		e1, e2 := b[446:], b[462:]
		if e1[4] != 0 {
			s := cur + uint64(binary.LittleEndian.Uint32(e1[8:]))
			c := uint64(binary.LittleEndian.Uint32(e1[12:]))
			if c > 0 {
				out = append(out, Partition{Index: idx, Type: e1[4], StartLBA: s, EndLBA: s + c - 1, Logical: true,
					TypeName: MBRTypeName(e1[4]), TypeID: fmt.Sprintf("0x%02X", e1[4]), Bootable: e1[0] == 0x80})
				idx++
			}
		}
		if e2[4] == 0 {
			break
		}
		cur = extStart + uint64(binary.LittleEndian.Uint32(e2[8:]))
	}
	return out
}

var _ = bytes.Equal
