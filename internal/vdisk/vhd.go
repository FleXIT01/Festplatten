package vdisk

import (
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/disk"
)

// VHD (Virtual PC / Hyper-V Gen1): fest, dynamisch und differenzierend.
type vhd struct {
	f         io.ReaderAt
	fixed     bool
	blockSize int64
	bitmapLen int64
	bat       []uint32
	parent    disk.Device
}

func be32(b []byte, o int) uint32 { return binary.BigEndian.Uint32(b[o:]) }
func be64(b []byte, o int) uint64 { return binary.BigEndian.Uint64(b[o:]) }
func le32(b []byte, o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
func le64(b []byte, o int) uint64 { return binary.LittleEndian.Uint64(b[o:]) }
func le16(b []byte, o int) uint16 { return binary.LittleEndian.Uint16(b[o:]) }

func utf16be(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i:])
		if u[i] == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

func utf16le(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
		if u[i] == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

func openVHD(path string, f io.ReaderAt, fsize int64) (*Device, error) {
	foot := make([]byte, 512)
	if err := readFull(f, foot, fsize-512); err != nil || string(foot[:8]) != "conectix" {
		// Kopie am Dateianfang (dynamische VHD mit beschädigtem Ende)
		if err := readFull(f, foot, 0); err != nil || string(foot[:8]) != "conectix" {
			return nil, fmt.Errorf("VHD-Fußzeile fehlt")
		}
	}
	size := int64(be64(foot, 48))
	dtype := be32(foot, 60)
	v := &vhd{f: f}
	d := &Device{kind: "VHD", size: size, sector: 512, r: v}
	switch dtype {
	case 2:
		v.fixed = true
		d.Info = "VHD fest"
		if size > fsize {
			return nil, fmt.Errorf("feste VHD ist abgeschnitten")
		}
		return d, nil
	case 3, 4:
	default:
		return nil, fmt.Errorf("unbekannter VHD-Typ %d", dtype)
	}
	hoff := int64(be64(foot, 16))
	h := make([]byte, 1024)
	if err := readFull(f, h, hoff); err != nil || string(h[:8]) != "cxsparse" {
		return nil, fmt.Errorf("dynamischer VHD-Header fehlt")
	}
	tab := int64(be64(h, 16))
	n := int64(be32(h, 28))
	v.blockSize = int64(be32(h, 32))
	if v.blockSize < 512 || v.blockSize > 256<<20 || n <= 0 || n > 1<<24 {
		return nil, fmt.Errorf("unplausible VHD-Parameter")
	}
	v.bitmapLen = (v.blockSize/512/8 + 511) / 512 * 512
	if !tableFits(tab, 4*n, fsize) {
		return nil, fmt.Errorf("VHD-Blocktabelle liegt außerhalb der Datei (beschädigter Header)")
	}
	raw := make([]byte, 4*n)
	if err := readFull(f, raw, tab); err != nil {
		return nil, err
	}
	v.bat = make([]uint32, n)
	for i := range v.bat {
		v.bat[i] = be32(raw, 4*i)
	}
	d.Info = fmt.Sprintf("VHD dynamisch, Blockgröße %d KiB", v.blockSize>>10)
	if dtype == 4 {
		var names []string
		for i := 0; i < 8; i++ {
			e := h[576+24*i:]
			code := string(e[0:4])
			dl := int64(be32(e, 8))
			doff := int64(be64(e, 16))
			if dl <= 0 || dl > 4096 {
				continue
			}
			b := make([]byte, dl)
			if readFull(f, b, doff) != nil {
				continue
			}
			switch code {
			case "W2ru", "W2ku":
				names = append(names, utf16le(b))
			case "MacX", "Mac ":
				names = append(names, string(b))
			}
		}
		names = append(names, utf16be(h[64:576]))
		p, err := openParent(path, names...)
		if err != nil {
			return nil, fmt.Errorf("differenzierende VHD: %v", err)
		}
		v.parent = p
		d.files = append(d.files, p)
		d.Info = "VHD differenzierend (Eltern: " + p.Path() + ")"
	}
	return d, nil
}

func (v *vhd) readAt(p []byte, off int64) error {
	if v.fixed {
		return readFull(v.f, p, off)
	}
	return splitBlocks(p, off, v.blockSize, func(blk, in int64, q []byte) error {
		if blk >= int64(len(v.bat)) || v.bat[blk] == 0xFFFFFFFF {
			if v.parent != nil {
				return readParent(v.parent, q, blk*v.blockSize+in)
			}
			zero(q)
			return nil
		}
		base := int64(v.bat[blk]) * 512
		if v.parent == nil {
			return readFull(v.f, q, base+v.bitmapLen+in)
		}
		// differenzierend: Sektor-Bitmap entscheidet, ob Daten hier oder im Elternteil liegen
		bm := make([]byte, v.bitmapLen)
		if err := readFull(v.f, bm, base); err != nil {
			return err
		}
		for s := int64(0); s < int64(len(q)); {
			sec := (in + s) / 512
			end := (sec+1)*512 - in
			if end > int64(len(q)) {
				end = int64(len(q))
			}
			part := q[s:end]
			if bm[sec/8]&(0x80>>uint(sec%8)) != 0 {
				if err := readFull(v.f, part, base+v.bitmapLen+in+s); err != nil {
					return err
				}
			} else if err := readParent(v.parent, part, blk*v.blockSize+in+s); err != nil {
				return err
			}
			s = end
		}
		return nil
	})
}

func readParent(p disk.Device, q []byte, off int64) error {
	if off >= p.Size() {
		zero(q)
		return nil
	}
	n := len(q)
	if off+int64(n) > p.Size() {
		n = int(p.Size() - off)
		zero(q[n:])
	}
	_, err := p.ReadAt(q[:n], off)
	if err == io.EOF {
		err = nil
	}
	return err
}
