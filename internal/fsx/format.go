package fsx

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strings"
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

// FormatFAT32Reserve lässt die ersten reserve Bytes (außer den Bootsektoren) unbenutzt.
func FormatFAT32Reserve(w WriterAt, off, size int64, bps int, label string, hiddenLBA uint32, reserve int64) error {
	if bps <= 0 {
		bps = 512
	}
	total := size / int64(bps)
	if total > 0xFFFFFFFF {
		return fmt.Errorf("FAT32 unterstützt maximal 2 TiB bei %d-Byte-Sektoren", bps)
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
	spc = spc * 512 / int64(bps)
	if spc < 1 {
		spc = 1
	}
	const nfats = 2
	var reserved, fatsz, clusters int64
	for {
		reserved = 32
		if r := reserve / int64(bps); r > reserved {
			reserved = r
		}
		for tries := 0; tries < 8; tries++ {
			tmp1 := total - reserved
			tmp2 := int64(bps/4)*spc + nfats/2
			fatsz = (tmp1 + tmp2 - 1) / tmp2
			// Datenbereich auf 1 MiB ausrichten
			dataStart := reserved + nfats*fatsz
			al := int64(1<<20) / int64(bps)
			if rem := (int64(hiddenLBA) + dataStart) % al; rem != 0 && total > 4*al && tries < 7 {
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
		return fmt.Errorf("Partition zu klein für FAT32 (%d Cluster, mind. 65525 nötig – mind. ca. 33 MB)", clusters)
	}
	if clusters > 0x0FFFFFF5 {
		return fmt.Errorf("Partition zu groß für FAT32")
	}
	lbl := strings.ToUpper(label)
	if lbl == "" {
		lbl = "NO NAME"
	}
	if len(lbl) > 11 {
		lbl = lbl[:11]
	}
	lbl11 := []byte(fmt.Sprintf("%-11s", lbl))
	var vid [4]byte
	_, _ = rand.Read(vid[:])

	bs := make([]byte, bps)
	copy(bs[0:3], []byte{0xEB, 0x58, 0x90})
	copy(bs[3:11], "MSWIN4.1")
	binary.LittleEndian.PutUint16(bs[11:], uint16(bps))
	bs[13] = byte(spc)
	binary.LittleEndian.PutUint16(bs[14:], uint16(reserved))
	bs[16] = nfats
	bs[21] = 0xF8
	binary.LittleEndian.PutUint16(bs[24:], 63)
	binary.LittleEndian.PutUint16(bs[26:], 255)
	binary.LittleEndian.PutUint32(bs[28:], hiddenLBA)
	binary.LittleEndian.PutUint32(bs[32:], uint32(total))
	binary.LittleEndian.PutUint32(bs[36:], uint32(fatsz))
	binary.LittleEndian.PutUint32(bs[44:], 2) // Root-Cluster
	binary.LittleEndian.PutUint16(bs[48:], 1) // FSInfo
	binary.LittleEndian.PutUint16(bs[50:], 6) // Backup-Boot
	bs[64] = 0x80
	bs[66] = 0x29
	copy(bs[67:71], vid[:])
	copy(bs[71:82], lbl11)
	copy(bs[82:90], "FAT32   ")
	// Minimaler Bootcode: Meldung ausgeben und anhalten
	msg := "Kein Betriebssystem auf diesem Datentraeger (fpt FAT32).\r\n"
	code := []byte{0x0E, 0x1F, 0xBE, 0x77, 0x7C, 0xAC, 0x22, 0xC0, 0x74, 0x0B, 0x56, 0xB4, 0x0E, 0xBB, 0x07, 0x00, 0xCD, 0x10, 0x5E, 0xEB, 0xF0, 0x32, 0xE4, 0xCD, 0x16, 0xCD, 0x19, 0xEB, 0xFE}
	copy(bs[90:], code)
	copy(bs[90+len(code):], msg)
	bs[510], bs[511] = 0x55, 0xAA

	fsinfo := make([]byte, bps)
	binary.LittleEndian.PutUint32(fsinfo[0:], 0x41615252)
	binary.LittleEndian.PutUint32(fsinfo[484:], 0x61417272)
	binary.LittleEndian.PutUint32(fsinfo[488:], uint32(clusters-1))
	binary.LittleEndian.PutUint32(fsinfo[492:], 3)
	binary.LittleEndian.PutUint32(fsinfo[508:], 0xAA550000)

	sec := func(n int64) int64 { return off + n*int64(bps) }
	write := func(at int64, b []byte) error {
		_, err := w.WriteAt(b, at)
		return err
	}
	// Reservierten Bereich nullen
	zero := make([]byte, 1<<20)
	zeroRange := func(start, n int64) error {
		for n > 0 {
			k := int64(len(zero))
			if k > n {
				k = n
			}
			if err := write(start, zero[:k]); err != nil {
				return err
			}
			start += k
			n -= k
		}
		return nil
	}
	if err := zeroRange(sec(0), reserved*int64(bps)); err != nil {
		return err
	}
	for _, s := range [][2]interface{}{{int64(0), bs}, {int64(1), fsinfo}, {int64(6), bs}, {int64(7), fsinfo}} {
		if err := write(sec(s[0].(int64)), s[1].([]byte)); err != nil {
			return err
		}
	}
	// FATs
	for i := int64(0); i < nfats; i++ {
		start := sec(reserved + i*fatsz)
		if err := zeroRange(start, fatsz*int64(bps)); err != nil {
			return err
		}
		f := make([]byte, bps)
		binary.LittleEndian.PutUint32(f[0:], 0x0FFFFFF8)
		binary.LittleEndian.PutUint32(f[4:], 0x0FFFFFFF)
		binary.LittleEndian.PutUint32(f[8:], 0x0FFFFFFF)
		if err := write(start, f); err != nil {
			return err
		}
	}
	// Root-Verzeichnis mit Datenträgername
	root := make([]byte, spc*int64(bps))
	if label != "" {
		copy(root[0:11], lbl11)
		root[11] = 0x08
	}
	return write(sec(reserved+nfats*fatsz), root)
}
