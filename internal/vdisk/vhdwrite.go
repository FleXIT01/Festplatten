package vdisk

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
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
// Ein Abbruch über stop oder ein Fehler hinterlässt keine halbe Datei.
func CreateVHD(src disk.Device, path string, dynamic bool, p *ui.Progress, stop *int32) (sum string, err error) {
	err = atomicfile.Create(path, func(tmp string) (err error) {
		sum, err = createVHD(src, tmp, dynamic, p, stop)
		return err
	})
	return sum, err
}

func createVHD(src disk.Device, path string, dynamic bool, p *ui.Progress, stop *int32) (string, error) {
	size := (src.Size() + 511) / 512 * 512
	if size > 2040<<30 {
		return "", fmt.Errorf("VHD unterstützt maximal 2040 GiB – VHDX/Roh-Image verwenden")
	}
	out, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer out.Close()
	r := &vhdSource{src: src, stop: stop, h: sha256.New(), buf: disk.AlignedBuf(vhdBlock)}
	if dynamic {
		err = writeDynamicVHD(out, r, size, p)
	} else {
		err = writeFixedVHD(out, r, size, p)
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(r.h.Sum(nil)), out.Sync()
}

const vhdBlock = 2 << 20

// vhdSource liest die Quelle blockweise und rechnet die Prüfsumme mit.
type vhdSource struct {
	src  disk.Device
	stop *int32
	h    hash.Hash
	buf  []byte
}

// read liefert immer einen ganzen Block; hinter dem Ende der Quelle stehen Nullen.
func (r *vhdSource) read(off int64) ([]byte, error) {
	if r.stop != nil && atomic.LoadInt32(r.stop) != 0 {
		return nil, errors.New("abgebrochen")
	}
	n := int64(vhdBlock)
	if off+n > r.src.Size() {
		n = r.src.Size() - off
	}
	zero(r.buf[n:])
	if err := disk.ReadFull(r.src, r.buf[:n], off); err != nil {
		return nil, err
	}
	r.h.Write(r.buf[:n])
	return r.buf, nil
}

func writeFixedVHD(out io.Writer, r *vhdSource, size int64, p *ui.Progress) error {
	w := bufio.NewWriterSize(out, 4<<20)
	for off := int64(0); off < size; off += vhdBlock {
		b, err := r.read(off)
		if err != nil {
			return err
		}
		if size-off < vhdBlock {
			b = b[:size-off]
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
		if p != nil {
			p.Set(off + int64(len(b)))
		}
	}
	if _, err := w.Write(vhdFooter(size, false)); err != nil {
		return err
	}
	return w.Flush()
}

// writeDynamicVHD lässt leere Blöcke weg. Aufbau: Fußzeile (Kopie), Kopf, Blocktabelle, Blöcke, Fußzeile.
func writeDynamicVHD(out *os.File, r *vhdSource, size int64, p *ui.Progress) error {
	nblk := (size + vhdBlock - 1) / vhdBlock
	bat := bytes.Repeat([]byte{0xFF}, int((nblk*4+511)/512*512))
	bitmap := bytes.Repeat([]byte{0xFF}, 512)
	pos := int64(1536 + len(bat))
	if _, err := out.Seek(pos, io.SeekStart); err != nil {
		return err
	}
	w := bufio.NewWriterSize(out, 4<<20)
	for i := int64(0); i < nblk; i++ {
		b, err := r.read(i * vhdBlock)
		if err != nil {
			return err
		}
		if !allZero(b) {
			binary.BigEndian.PutUint32(bat[4*i:], uint32(pos/512))
			_, _ = w.Write(bitmap) // ein Fehler bleibt im Writer und kommt beim nächsten Schreiben
			if _, err := w.Write(b); err != nil {
				return err
			}
			pos += 512 + vhdBlock
		}
		if p != nil {
			p.Set((i + 1) * vhdBlock)
		}
	}
	foot := vhdFooter(size, true)
	_, _ = w.Write(foot)
	if err := w.Flush(); err != nil {
		return err
	}
	for off, b := range map[int64][]byte{0: foot, 512: vhdDynamicHeader(nblk), 1536: bat} {
		if _, err := out.WriteAt(b, off); err != nil {
			return err
		}
	}
	return nil
}

func vhdDynamicHeader(blocks int64) []byte {
	h := make([]byte, 1024)
	copy(h, "cxsparse")
	binary.BigEndian.PutUint64(h[8:], 0xFFFFFFFFFFFFFFFF)
	binary.BigEndian.PutUint64(h[16:], 1536)
	binary.BigEndian.PutUint32(h[24:], 0x00010000)
	binary.BigEndian.PutUint32(h[28:], uint32(blocks))
	binary.BigEndian.PutUint32(h[32:], vhdBlock)
	var sum uint32 // über den ganzen Kopf, das Feld selbst ist dabei noch null
	for _, c := range h {
		sum += uint32(c)
	}
	binary.BigEndian.PutUint32(h[36:], ^sum)
	return h
}

// allZero vergleicht den Block mit sich selbst, um ein Byte versetzt: Das geht so schnell wie Kopieren.
func allZero(b []byte) bool {
	return len(b) == 0 || b[0] == 0 && bytes.Equal(b[1:], b[:len(b)-1])
}
