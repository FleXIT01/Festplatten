package vdisk

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// vhdGeometry berechnet CHS nach der VHD-Spezifikation.
func vhdGeometry(sectors int64) (c uint16, h, s byte) {
	if sectors > 65535*16*255 {
		sectors = 65535 * 16 * 255
	}
	var spt, heads, cth int64
	if sectors >= 65535*16*63 {
		spt, heads = 255, 16
		cth = sectors / spt
	} else {
		spt = 17
		cth = sectors / spt
		heads = (cth + 1023) / 1024
		if heads < 4 {
			heads = 4
		}
		if cth >= heads*1024 || heads > 16 {
			spt, heads = 31, 16
			cth = sectors / spt
		}
		if cth >= heads*1024 {
			spt, heads = 63, 16
			cth = sectors / spt
		}
	}
	return uint16(cth / heads), byte(heads), byte(spt)
}

func vhdFooter(size int64, dynamic bool) []byte {
	f := make([]byte, 512)
	copy(f, "conectix")
	binary.BigEndian.PutUint32(f[8:], 2)
	binary.BigEndian.PutUint32(f[12:], 0x00010000)
	if dynamic {
		binary.BigEndian.PutUint64(f[16:], 512)
	} else {
		binary.BigEndian.PutUint64(f[16:], 0xFFFFFFFFFFFFFFFF)
	}
	binary.BigEndian.PutUint32(f[24:], uint32(time.Since(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).Seconds()))
	copy(f[28:], "fpt ")
	binary.BigEndian.PutUint32(f[32:], 0x00010000)
	copy(f[36:], "Wi2k")
	binary.BigEndian.PutUint64(f[40:], uint64(size))
	binary.BigEndian.PutUint64(f[48:], uint64(size))
	c, h, s := vhdGeometry(size / 512)
	binary.BigEndian.PutUint16(f[56:], c)
	f[58], f[59] = h, s
	if dynamic {
		binary.BigEndian.PutUint32(f[60:], 3)
	} else {
		binary.BigEndian.PutUint32(f[60:], 2)
	}
	_, _ = rand.Read(f[68:84])
	binary.BigEndian.PutUint32(f[64:], vhdChecksum(f))
	return f
}

func vhdChecksum(b []byte) uint32 {
	var sum uint32
	for i, c := range b {
		if i >= 64 && i < 68 {
			continue
		}
		sum += uint32(c)
	}
	return ^sum
}

// CreateFixedVHD legt eine neue, leere VHD fester Größe an und öffnet ihren Inhalt zum Beschreiben. Windows öffnet
// solche Dateien mit einem Doppelklick.
func CreateFixedVHD(path string, size int64) (disk.Device, error) {
	size = (size + 1<<20 - 1) &^ (1<<20 - 1)
	if size > 2040<<30 {
		return nil, fmt.Errorf("VHD unterstützt maximal 2040 GiB – VHDX/Roh-Image verwenden")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err = f.WriteAt(vhdFooter(size, false), size); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	var d disk.Device
	if err == nil {
		d, err = disk.OpenRaw(path, disk.OpenOptions{Write: true})
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return &fixedVHD{Device: d, size: size}, nil
}

// fixedVHD blendet den Fußteil der Datei aus.
type fixedVHD struct {
	disk.Device
	size int64
}

func (v *fixedVHD) Size() int64 { return v.size }

// CreateVHD schreibt src als VHD (dynamisch = nur belegte 2-MiB-Blöcke).
// Liefert SHA-256 des Inhalts.
func CreateVHD(src disk.Device, path string, dynamic bool, p *ui.Progress) (string, error) {
	size := (src.Size() + 511) / 512 * 512
	if size > 2040<<30 {
		return "", fmt.Errorf("VHD unterstützt maximal 2040 GiB – VHDX/Roh-Image verwenden")
	}
	out, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer out.Close()
	h := sha256.New()
	const bs = 2 << 20
	buf := disk.AlignedBuf(bs)
	read := func(off int64) ([]byte, error) {
		n := int64(bs)
		if off+n > src.Size() {
			n = src.Size() - off
		}
		b := buf[:bs]
		zero(b)
		if err := disk.ReadFull(src, b[:n], off); err != nil {
			return nil, err
		}
		h.Write(b[:n])
		return b, nil
	}
	foot := vhdFooter(size, dynamic)
	if !dynamic {
		w := bufio.NewWriterSize(out, 4<<20)
		for off := int64(0); off < src.Size(); off += bs {
			b, err := read(off)
			if err != nil {
				return "", err
			}
			n := int64(bs)
			if off+n > size {
				n = size - off
			}
			if _, err := w.Write(b[:n]); err != nil {
				return "", err
			}
			if p != nil {
				p.Set(off + n)
			}
		}
		if _, err := w.Write(foot); err != nil {
			return "", err
		}
		if err := w.Flush(); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), out.Sync()
	}
	nblk := (size + bs - 1) / bs
	batBytes := (nblk*4 + 511) / 512 * 512
	dh := make([]byte, 1024)
	copy(dh, "cxsparse")
	binary.BigEndian.PutUint64(dh[8:], 0xFFFFFFFFFFFFFFFF)
	binary.BigEndian.PutUint64(dh[16:], 1536)
	binary.BigEndian.PutUint32(dh[24:], 0x00010000)
	binary.BigEndian.PutUint32(dh[28:], uint32(nblk))
	binary.BigEndian.PutUint32(dh[32:], bs)
	// Prüfsumme über den gesamten Header (Feld bei 36 genullt)
	tmp := append([]byte{}, dh...)
	binary.BigEndian.PutUint32(tmp[36:], 0)
	var sum uint32
	for _, c := range tmp {
		sum += uint32(c)
	}
	binary.BigEndian.PutUint32(dh[36:], ^sum)
	bat := make([]byte, batBytes)
	for i := range bat {
		bat[i] = 0xFF
	}
	dataStart := int64(1536) + batBytes
	pos := dataStart
	bitmap := make([]byte, 512)
	for i := range bitmap {
		bitmap[i] = 0xFF
	}
	if _, err := out.Seek(dataStart, 0); err != nil {
		return "", err
	}
	w := bufio.NewWriterSize(out, 4<<20)
	for i := int64(0); i < nblk; i++ {
		b, err := read(i * bs)
		if err != nil {
			return "", err
		}
		allZero := true
		for _, c := range b {
			if c != 0 {
				allZero = false
				break
			}
		}
		if !allZero {
			binary.BigEndian.PutUint32(bat[4*i:], uint32(pos/512))
			w.Write(bitmap)
			if _, err := w.Write(b); err != nil {
				return "", err
			}
			pos += 512 + bs
		}
		if p != nil {
			p.Set((i + 1) * bs)
		}
	}
	w.Write(foot)
	if err := w.Flush(); err != nil {
		return "", err
	}
	for off, b := range map[int64][]byte{0: foot, 512: dh, 1536: bat} {
		if _, err := out.WriteAt(b, off); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), out.Sync()
}
