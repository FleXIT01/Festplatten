// Package fsx erkennt Dateisysteme anhand ihrer Signaturen und enthält
// Werkzeuge zur Wiederherstellung gelöschter Dateien (NTFS, FAT).
package fsx

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/flexit01/festplatten/internal/cp850"
	"github.com/flexit01/festplatten/internal/num"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ReaderAt ist die minimale Leseschnittstelle.
type ReaderAt interface {
	ReadAt(p []byte, off int64) (int, error)
}

// Info beschreibt ein erkanntes Dateisystem.
type Info struct {
	Type       string `json:"type"`
	Label      string `json:"label,omitempty"`
	UUID       string `json:"uuid,omitempty"`
	Size       int64  `json:"size"` // 0 = unbekannt
	BlockSize  int    `json:"block_size,omitempty"`
	Offset     int64  `json:"offset"`
	Note       string `json:"note,omitempty"`
	Encrypted  bool   `json:"encrypted,omitempty"`
	FromBackup bool   `json:"from_backup,omitempty"`
}

func (i *Info) String() string {
	s := i.Type
	if i.Label != "" {
		s += " „" + i.Label + "“"
	}
	return s
}

const probeLen = 128 << 10

func read(r ReaderAt, off int64, n int) []byte {
	if off < 0 {
		return nil
	}
	b := make([]byte, n)
	k, _ := r.ReadAt(b, off)
	return b[:k]
}

func le16(b []byte, o int) uint16 { return binary.LittleEndian.Uint16(b[o:]) }
func le32(b []byte, o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
func le64(b []byte, o int) uint64 { return binary.LittleEndian.Uint64(b[o:]) }
func be32(b []byte, o int) uint32 { return binary.BigEndian.Uint32(b[o:]) }
func be64(b []byte, o int) uint64 { return binary.BigEndian.Uint64(b[o:]) }

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.TrimSpace(string(b))
}

func uuidLE(b []byte) string {
	return fmt.Sprintf("%08X-%04X-%04X-%02X%02X-%X", le32(b, 0), le16(b, 4), le16(b, 6), b[8], b[9], b[10:16])
}

func uuidBE(b []byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// UTF16 dekodiert UTF-16LE.
func UTF16(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le16(b, 2*i)
	}
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

// ParseBoot wertet einen Bootsektor (NTFS/FAT/exFAT/BitLocker/ReFS) aus.
func ParseBoot(b []byte) *Info {
	if len(b) < 512 {
		return nil
	}
	oem := string(b[3:11])
	bps := int(le16(b, 11))
	validBPS := bps == 512 || bps == 1024 || bps == 2048 || bps == 4096
	switch {
	case oem == "NTFS    " && validBPS && b[510] == 0x55 && b[511] == 0xAA:
		spc := int(b[13])
		if spc > 128 { // NTFS > 64K-Cluster: 2^(256-x)
			spc = 1 << (256 - spc)
		}
		tot := le64(b, 0x28)
		return &Info{Type: "NTFS", Size: int64(tot+1) * int64(bps), BlockSize: bps * spc, UUID: fmt.Sprintf("%016X", le64(b, 0x48))}
	case oem == "EXFAT   ":
		shift := b[108]
		if shift < 9 || shift > 12 {
			return nil
		}
		ss := int64(1) << shift
		return &Info{Type: "exFAT", Size: int64(le64(b, 72)) * ss, BlockSize: int(ss) << b[109], UUID: fmt.Sprintf("%04X-%04X", le16(b, 102), le16(b, 100))}
	case IsBitLockerBoot(b):
		inf := &Info{Type: "BitLocker", Encrypted: true, Note: "BitLocker-verschlüsselt"}
		if oem != "-FVE-FS-" {
			inf.Note = "mit BitLocker To Go verschlüsselt"
		}
		if tot := le64(b, 0x28); tot > 0 && validBPS && oem == "-FVE-FS-" {
			inf.Size = int64(tot+1) * int64(bps)
		}
		return inf
	case string(b[3:7]) == "ReFS":
		inf := &Info{Type: "ReFS"}
		if n, ss := le64(b, 0x18), le32(b, 0x20); ss >= 512 && ss <= 4096 && n < 1<<48 {
			inf.Size = int64(n) * int64(ss)
		}
		return inf
	}
	if b[510] != 0x55 || b[511] != 0xAA || !validBPS {
		return nil
	}
	spc := int(b[13])
	if spc == 0 || spc&(spc-1) != 0 {
		return nil
	}
	nfats := b[16]
	if nfats < 1 || nfats > 2 {
		return nil
	}
	tot := int64(le16(b, 19))
	if tot == 0 {
		tot = int64(le32(b, 32))
	}
	if tot == 0 {
		return nil
	}
	if string(b[0x52:0x5A]) == "FAT32   " || (le16(b, 22) == 0 && le32(b, 36) != 0) {
		return &Info{Type: "FAT32", Size: tot * int64(bps), BlockSize: bps * spc, Label: fatLabel(b[0x47:0x52]), UUID: fmt.Sprintf("%04X-%04X", le16(b, 0x45), le16(b, 0x43))}
	}
	t := string(b[0x36:0x3E])
	if strings.HasPrefix(t, "FAT1") || le16(b, 22) != 0 {
		typ := "FAT16"
		if strings.HasPrefix(t, "FAT12") {
			typ = "FAT12"
		}
		return &Info{Type: typ, Size: tot * int64(bps), BlockSize: bps * spc, Label: fatLabel(b[0x2B:0x36]), UUID: fmt.Sprintf("%04X-%04X", le16(b, 0x29), le16(b, 0x27))}
	}
	return nil
}

func fatLabel(b []byte) string {
	s := string(b)
	if !utf8.Valid(b) {
		s = cp850.String(b)
	}
	s = strings.TrimSpace(s)
	if s == "NO NAME" {
		return ""
	}
	return s
}

// BitLocker To Go: Vor dem verschlüsselten Laufwerk liegt ein kleines FAT32 mit einem Leseprogramm für alte
// Windows-Versionen. Zu erkennen ist es an dieser GUID im Startsektor, dahinter stehen die Metadaten-Offsets.
const bitLockerToGoGUID = "\x3b\xd6\x67\x49\x29\x2e\xd8\x4a\x83\x99\xf6\xa3\x39\xe3\xd0\x01"

// IsBitLockerBoot prüft einen Startsektor auf BitLocker (Festplatte und To Go).
func IsBitLockerBoot(b []byte) bool {
	return len(b) >= 512 && (string(b[3:11]) == "-FVE-FS-" || IsBitLockerToGoBoot(b))
}

// IsBitLockerToGoBoot erkennt einen mit BitLocker To Go verschlüsselten Datenträger.
func IsBitLockerToGoBoot(b []byte) bool {
	return len(b) >= 512 && string(b[3:11]) == "MSWIN4.1" && string(b[424:440]) == bitLockerToGoGUID
}

// Detect erkennt das Dateisystem ab Offset off.
func Detect(r ReaderAt, off int64) *Info {
	b := read(r, off, probeLen)
	if len(b) < 1024 {
		return nil
	}
	inf := detectBuf(b)
	if inf != nil {
		inf.Offset = off
	}
	return inf
}

// InPlaceMagic steht am Anfang eines Laufwerks, solange „Dateien behalten“ (fpt encrypt --keep) noch läuft.
const InPlaceMagic = "FPT-INPLACE-1 "

func detectBuf(b []byte) *Info {
	if bytes.HasPrefix(b, []byte(InPlaceMagic)) {
		return &Info{Type: "Verschlüsselung unterbrochen", Encrypted: true, Note: "fortsetzen mit fpt encrypt --resume, nicht formatieren"}
	}
	if bytes.HasPrefix(b, []byte("LUKS\xba\xbe")) {
		v := binary.BigEndian.Uint16(b[6:])
		return &Info{Type: fmt.Sprintf("LUKS%d", v), UUID: cstr(b[168:208]), Encrypted: true, Note: "LUKS-verschlüsselt", Label: lukslabel(b, v)}
	}
	if bytes.HasPrefix(b, []byte("XFSB")) {
		bs := be32(b, 4)
		return &Info{Type: "XFS", BlockSize: int(bs), Size: int64(be64(b, 8)) * int64(bs), Label: cstr(b[108:120]), UUID: uuidBE(b[32:48])}
	}
	if bytes.HasPrefix(b, []byte("hsqs")) {
		return &Info{Type: "squashfs", Size: int64(le64(b, 40))}
	}
	if inf := ParseBoot(b[:512]); inf != nil {
		return inf
	}
	if len(b) >= 1024+512 {
		sb := b[1024:]
		if le16(sb, 56) == 0xEF53 {
			return parseExt(sb)
		}
		if sig := string(sb[0:2]); sig == "H+" || sig == "HX" {
			bs := be32(sb, 40)
			t := "HFS+"
			if sig == "HX" {
				t = "HFSX"
			}
			return &Info{Type: t, BlockSize: int(bs), Size: int64(be32(sb, 44)) * int64(bs)}
		}
		if le32(sb, 0) == 0xF2F52010 {
			inf := &Info{Type: "F2FS", Note: "Flash-Dateisystem"}
			if lb, n := le32(sb, 16), le64(sb, 36); lb >= 9 && lb <= 16 && n < 1<<44 {
				inf.Size = int64(n) << lb
			}
			return inf
		}
	}
	if string(b[32:36]) == "NXSB" {
		bs := le32(b, 36)
		return &Info{Type: "APFS", BlockSize: int(bs), Size: int64(le64(b, 40)) * int64(bs), UUID: uuidBE(b[72:88])}
	}
	if len(b) >= 600 && string(b[512:520]) == "LABELONE" {
		inf := &Info{Type: "LVM2-PV", Note: "LVM physisches Volume", UUID: cstr(b[512+32 : 512+64])}
		if n := le64(b, 512+64); n < 1<<60 {
			inf.Size = int64(n)
		}
		return inf
	}
	if len(b) >= 4096 && string(b[4086:4096]) == "SWAPSPACE2" {
		last := le32(b, 1024+4)
		return &Info{Type: "Linux-Swap", Size: int64(last+1) * 4096, Label: cstr(b[1024+28 : 1024+44]), UUID: uuidBE(b[1024+12 : 1024+28])}
	}
	if len(b) >= 4096+16 && le32(b, 4096) == 0xa92b4efc {
		return &Info{Type: "Linux-RAID", Note: "mdadm-Mitglied (v1.2)"}
	}
	if len(b) >= 0x10000+0x200 && string(b[0x10040:0x10048]) == "_BHRfS_M" {
		sb := b[0x10000:]
		return &Info{Type: "btrfs", Size: int64(le64(sb, 0x70)), BlockSize: num.Len(le32(sb, 0x90)), Label: cstr(sb[0x12B : 0x12B+256]), UUID: uuidBE(sb[0x20:0x30])}
	}
	if len(b) >= 0x8800 && string(b[0x8001:0x8006]) == "CD001" {
		bs := int64(le16(b, 0x8080))
		return &Info{Type: "ISO9660", Size: int64(le32(b, 0x8050)) * bs, BlockSize: int(bs), Label: cstr(b[0x8028:0x8048])}
	}
	if inf := zfsInfo(b); inf != nil {
		return inf
	}
	if len(b) >= 1024 && string(b[512:520]) == "EFI PART" {
		return &Info{Type: "GPT-Laufwerk", Note: "enthält eigene Partitionstabelle"}
	}
	return nil
}

func lukslabel(b []byte, v uint16) string {
	if v == 2 && len(b) > 0x48+48 {
		return cstr(b[0x18 : 0x18+48])
	}
	return ""
}

func parseExt(sb []byte) *Info {
	bs := int64(1024) << le32(sb, 24)
	blocks := uint64(le32(sb, 4))
	incompat := le32(sb, 0x60)
	if incompat&0x80 != 0 {
		blocks |= uint64(le32(sb, 0x150)) << 32
	}
	t := "ext2"
	if le32(sb, 0x5C)&0x4 != 0 {
		t = "ext3"
	}
	if incompat&0x40 != 0 || incompat&0x200 != 0 {
		t = "ext4"
	}
	return &Info{Type: t, BlockSize: int(bs), Size: int64(blocks) * bs, Label: cstr(sb[120:136]), UUID: uuidBE(sb[104:120])}
}

// ExtSuperblock enthält Felder für die Suche nach Sicherungskopien.
type ExtSuperblock struct {
	BlockSize      int64
	BlocksPerGroup int64
	FirstDataBlock int64
	GroupNr        int64
	Info           *Info
}

// ParseExtAt prüft, ob bei b ein ext-Superblock (auch Sicherungskopie) beginnt.
func ParseExtAt(b []byte) *ExtSuperblock {
	if len(b) < 0x160 || le16(b, 56) != 0xEF53 {
		return nil
	}
	ls := le32(b, 24)
	if ls > 6 {
		return nil
	}
	return &ExtSuperblock{BlockSize: int64(1024) << ls, BlocksPerGroup: int64(le32(b, 32)), FirstDataBlock: int64(le32(b, 20)),
		GroupNr: int64(le16(b, 0x5A)), Info: parseExt(b)}
}
