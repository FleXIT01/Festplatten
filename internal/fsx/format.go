package fsx

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/cp850"
)

// WriterAt ist die minimale Schreibschnittstelle.
type WriterAt interface {
	WriteAt(p []byte, off int64) (int, error)
}

// FormatFAT32 legt ein FAT32-Dateisystem an (eigene Implementierung nach
// Microsoft-Spezifikation; funktioniert auf allen Plattformen ohne Zusatzwerkzeuge).
// off/size in Bytes, hiddenLBA = Startsektor der Partition (für BPB).
func FormatFAT32(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint32) error {
	return FormatFAT32Reserve(w, off, size, bps, label, hiddenLBA, 0)
}

// fat32Geo ist die Aufteilung eines FAT32-Dateisystems, alles in Sektoren.
type fat32Geo struct {
	bps, spc, total, reserved, fatsz, clusters int64
}

const nfats = 2

// newFAT32Geo wählt die Clustergröße nach der Empfehlung von Microsoft und richtet den Datenbereich auf 1 MiB aus.
func newFAT32Geo(size, bps, hidden, reserve int64) (*fat32Geo, error) {
	total := size / bps
	if total > 0xFFFFFFFF {
		return nil, fmt.Errorf("FAT32 unterstützt maximal 2 TiB bei %d-Byte-Sektoren", bps)
	}
	// Clustergröße nach Microsoft-Empfehlung
	var spc int64
	switch mb := size >> 20; {
	case mb < 260:
		spc = 1
	case mb < 8192:
		spc = 8
	case mb < 16384:
		spc = 16
	case mb < 32768:
		spc = 32
	default:
		spc = 64
	}
	spc = spc * 512 / bps
	if spc < 1 {
		spc = 1
	}
	var reserved, fatsz, clusters int64
	for {
		reserved = 32
		if r := reserve / bps; r > reserved {
			reserved = r
		}
		for tries := 0; tries < 8; tries++ {
			tmp1 := total - reserved
			tmp2 := bps/4*spc + nfats/2
			fatsz = (tmp1 + tmp2 - 1) / tmp2
			// Datenbereich auf 1 MiB ausrichten
			dataStart := reserved + nfats*fatsz
			al := int64(1<<20) / bps
			if rem := (hidden + dataStart) % al; rem != 0 && total > 4*al && tries < 7 {
				reserved += al - rem
				continue
			}
			clusters = (total - dataStart) / spc
			break
		}
		if clusters >= 65525 || spc == 1 {
			break
		}
		spc /= 2
	}
	if clusters < 65525 {
		return nil, fmt.Errorf("Partition zu klein für FAT32 (%d Cluster, mind. 65525 nötig – mind. ca. 33 MB)", clusters)
	}
	if clusters > 0x0FFFFFF5 {
		return nil, fmt.Errorf("Partition zu groß für FAT32")
	}
	if reserved > 0xFFFF {
		return nil, fmt.Errorf("FAT32 kann am Anfang höchstens %d KB freihalten", 0xFFFF*bps>>10)
	}
	return &fat32Geo{bps, spc, total, reserved, fatsz, clusters}, nil
}

// boot baut den Startsektor.
func (g *fat32Geo) boot(lbl [11]byte, hiddenLBA uint32) []byte {
	var vid [4]byte
	_, _ = rand.Read(vid[:])
	bs := make([]byte, g.bps)
	copy(bs[0:3], []byte{0xEB, 0x58, 0x90})
	copy(bs[3:11], "MSWIN4.1")
	binary.LittleEndian.PutUint16(bs[11:], uint16(g.bps))
	bs[13] = byte(g.spc)
	binary.LittleEndian.PutUint16(bs[14:], uint16(g.reserved))
	bs[16] = nfats
	bs[21] = 0xF8
	binary.LittleEndian.PutUint16(bs[24:], 63)
	binary.LittleEndian.PutUint16(bs[26:], 255)
	binary.LittleEndian.PutUint32(bs[28:], hiddenLBA)
	binary.LittleEndian.PutUint32(bs[32:], uint32(g.total))
	binary.LittleEndian.PutUint32(bs[36:], uint32(g.fatsz))
	binary.LittleEndian.PutUint32(bs[44:], 2) // Root-Cluster
	binary.LittleEndian.PutUint16(bs[48:], 1) // FSInfo
	binary.LittleEndian.PutUint16(bs[50:], 6) // Backup-Boot
	bs[64] = 0x80
	bs[66] = 0x29
	copy(bs[67:71], vid[:])
	copy(bs[71:82], lbl[:])
	copy(bs[82:90], "FAT32   ")
	// Minimaler Bootcode: Meldung ausgeben und anhalten
	msg := "Kein Betriebssystem auf diesem Datentraeger (fpt FAT32).\r\n"
	code := []byte{0x0E, 0x1F, 0xBE, 0x77, 0x7C, 0xAC, 0x22, 0xC0, 0x74, 0x0B, 0x56, 0xB4, 0x0E, 0xBB, 0x07, 0x00, 0xCD, 0x10, 0x5E, 0xEB, 0xF0, 0x32, 0xE4, 0xCD, 0x16, 0xCD, 0x19, 0xEB, 0xFE}
	copy(bs[90:], code)
	copy(bs[90+len(code):], msg)
	bs[510], bs[511] = 0x55, 0xAA
	return bs
}

// fsinfo baut den Sektor mit der Zahl der freien Cluster.
func (g *fat32Geo) fsinfo() []byte {
	b := make([]byte, g.bps)
	binary.LittleEndian.PutUint32(b[0:], 0x41615252)
	binary.LittleEndian.PutUint32(b[484:], 0x61417272)
	binary.LittleEndian.PutUint32(b[488:], uint32(g.clusters-1))
	binary.LittleEndian.PutUint32(b[492:], 3)
	binary.LittleEndian.PutUint32(b[508:], 0xAA550000)
	return b
}

// FormatFAT32Reserve lässt die ersten reserve Bytes (außer den Bootsektoren) unbenutzt.
func FormatFAT32Reserve(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint32, reserve int64) error {
	return formatFAT32(w, off, size, bps, fatName(label), hiddenLBA, reserve)
}

// FormatFAT32Exact übernimmt den Namen Zeichen für Zeichen. Linux unterscheidet groß und klein, und Ubuntu sucht die
// Startpartition des Raspberry Pi als „system-boot“.
func FormatFAT32Exact(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint32) error {
	lbl := fatName("")
	copy(lbl[:], label+"           ")
	return formatFAT32(w, off, size, bps, lbl, hiddenLBA, 0)
}

func formatFAT32(w WriterAt, off, size int64, bps int, lbl [11]byte, hiddenLBA uint32, reserve int64) error {
	if bps <= 0 {
		bps = 512
	}
	g, err := newFAT32Geo(size, int64(bps), int64(hiddenLBA), reserve)
	if err != nil {
		return err
	}
	bs, info := g.boot(lbl, hiddenLBA), g.fsinfo()
	sec := func(n int64) int64 { return off + n*g.bps }
	if err := writeZeros(w, sec(0), g.reserved*g.bps); err != nil {
		return err
	}
	for _, s := range []struct { // Startsektor und FSInfo, dazu die Sicherung ab Sektor 6
		at   int64
		data []byte
	}{{0, bs}, {1, info}, {6, bs}, {7, info}} {
		if _, err := w.WriteAt(s.data, sec(s.at)); err != nil {
			return err
		}
	}
	first := make([]byte, g.bps)
	binary.LittleEndian.PutUint32(first[0:], 0x0FFFFFF8)
	binary.LittleEndian.PutUint32(first[4:], 0x0FFFFFFF)
	binary.LittleEndian.PutUint32(first[8:], 0x0FFFFFFF)
	for i := int64(0); i < nfats; i++ {
		start := sec(g.reserved + i*g.fatsz)
		if err := writeZeros(w, start, g.fatsz*g.bps); err != nil {
			return err
		}
		if _, err := w.WriteAt(first, start); err != nil {
			return err
		}
	}
	// Stammverzeichnis mit Datenträgername
	root := make([]byte, g.spc*g.bps)
	if lbl != fatName("") {
		copy(root, lbl[:])
		root[11] = 0x08
	}
	_, err = w.WriteAt(root, sec(g.reserved+nfats*g.fatsz))
	return err
}

func writeZeros(w WriterAt, at, n int64) error {
	zero := make([]byte, 1<<20)
	for n > 0 {
		k := int64(len(zero))
		if k > n {
			k = n
		}
		if _, err := w.WriteAt(zero[:k], at); err != nil {
			return err
		}
		at, n = at+k, n-k
	}
	return nil
}

// plain ersetzt Buchstaben, die nicht in jeder DOS-Kodierung an derselben Stelle stehen.
var plain = strings.NewReplacer("Á", "A", "Â", "A", "À", "A", "Ã", "A", "Ą", "A", "Ć", "C", "Č", "C", "Ê", "E", "Ë", "E", "È", "E", "Ę", "E",
	"Í", "I", "Î", "I", "Ï", "I", "Ì", "I", "Ł", "L", "Ń", "N", "Ó", "O", "Ô", "O", "Ò", "O", "Õ", "O", "Ø", "O", "Œ", "OE", "Ś", "S", "Š", "S",
	"Ú", "U", "Û", "U", "Ù", "U", "Ý", "Y", "Ź", "Z", "Ż", "Z", "Ž", "Z", "€", "EUR")

// fatName wandelt einen Datenträgernamen in die 11 Zeichen um, die auf FAT stehen: Großbuchstaben in
// DOS-Kodierung, unerlaubte Zeichen als „_“.
func fatName(label string) (out [11]byte) {
	copy(out[:], "           ")
	if label = strings.TrimSpace(label); label == "" {
		label = "NO NAME"
	}
	n := 0
	for _, r := range plain.Replace(strings.ToUpper(label)) {
		if n == len(out) {
			break
		}
		c, ok := cp850.Byte(r)
		if !ok || c < 0x20 || c == 0x7F || c >= 0x80 && !strings.ContainsRune("ÇÄÅÉÆÖÜÑß", r) || strings.IndexByte("*?.,;:/\\|+=<>[]\"", c) >= 0 {
			c = '_'
		}
		out[n] = c
		n++
	}
	return out
}
