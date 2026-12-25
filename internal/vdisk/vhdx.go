package vdisk

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

// guidLE wandelt "XXXXXXXX-XXXX-XXXX-XXXX-XXXXXXXXXXXX" in die Windows-Bytefolge.
func guidLE(s string) []byte {
	s = strings.ReplaceAll(s, "-", "")
	b := make([]byte, 16)
	for i := 0; i < 16; i++ {
		fmt.Sscanf(s[2*i:2*i+2], "%02x", &b[i])
	}
	b[0], b[1], b[2], b[3] = b[3], b[2], b[1], b[0]
	b[4], b[5] = b[5], b[4]
	b[6], b[7] = b[7], b[6]
	return b
}

var (
	vhdxBAT      = guidLE("2DC27766-F623-4200-9D64-115E9BFD4A08")
	vhdxMeta     = guidLE("8B7CA206-4790-4B9A-B8FE-575F050F886E")
	vhdxFilePar  = guidLE("CAA16737-FA36-4D43-B3B6-33F0AA44E76B")
	vhdxDiskSize = guidLE("2FA54224-CD1B-4876-B211-5DBED83BF4B8")
	vhdxLogical  = guidLE("8141BF1D-A96F-4709-BA47-F233A8FAAB5F")
	vhdxParent   = guidLE("A8D35F2D-B30B-454D-ABF7-D3D84834AB0C")
)

type vhdx struct {
	f          io.ReaderAt
	blockSize  int64
	chunkRatio int64
	batOff     int64
	batLen     int64
	pages      map[int64][]uint64
	parent     disk.Device
	sector     int64
}

func openVHDX(path string, f io.ReaderAt, fsize int64) (*Device, error) {
	// Region-Tabelle (primär bei 192 KiB, Kopie bei 256 KiB)
	var batOff, batLen, metaOff int64
	for _, ro := range []int64{192 << 10, 256 << 10} {
		rt := make([]byte, 64<<10)
		if readFull(f, rt, ro) != nil || string(rt[:4]) != "regi" {
			continue
		}
		cnt := num.Len(le32(rt, 8))
		if cnt > 2047 {
			continue
		}
		for i := 0; i < cnt; i++ {
			e := rt[16+32*i:]
			switch {
			case bytes.Equal(e[:16], vhdxBAT):
				batOff, batLen = int64(le64(e, 16)), int64(le32(e, 24))
			case bytes.Equal(e[:16], vhdxMeta):
				metaOff = int64(le64(e, 16))
			}
		}
		if batOff > 0 && metaOff > 0 {
			break
		}
	}
	if batOff == 0 || metaOff == 0 {
		return nil, fmt.Errorf("VHDX-Regionstabelle beschädigt")
	}
	mt := make([]byte, 64<<10)
	if err := readFull(f, mt, metaOff); err != nil || string(mt[:8]) != "metadata" {
		return nil, fmt.Errorf("VHDX-Metadaten fehlen")
	}
	v := &vhdx{f: f, sector: 512}
	var size int64
	hasParent := false
	var parentNames []string
	cnt := int(le16(mt, 10))
	for i := 0; i < cnt && 32+32*i+32 <= len(mt); i++ {
		e := mt[32+32*i:]
		item := make([]byte, 32)
		il := num.Len(le32(e, 20))
		if il < 0 || il > 32 { // auf 32 Bit kann int(uint32) negativ werden
			il = 32
		}
		if readFull(f, item[:il], metaOff+int64(le32(e, 16))) != nil {
			continue
		}
		switch {
		case bytes.Equal(e[:16], vhdxFilePar):
			v.blockSize = int64(le32(item, 0))
			hasParent = le32(item, 4)&2 != 0
		case bytes.Equal(e[:16], vhdxDiskSize):
			size = int64(le64(item, 0))
		case bytes.Equal(e[:16], vhdxLogical):
			v.sector = int64(le32(item, 0))
		case bytes.Equal(e[:16], vhdxParent):
			ln := num.Len(le32(e, 20))
			if ln > 0 && ln < 64<<10 {
				raw := make([]byte, ln)
				if readFull(f, raw, metaOff+int64(le32(e, 16))) == nil {
					parentNames = vhdxParentPaths(raw)
				}
			}
		}
	}
	if v.blockSize < 1<<20 || v.blockSize > 256<<20 || size <= 0 || (v.sector != 512 && v.sector != 4096) {
		return nil, fmt.Errorf("unplausible VHDX-Parameter")
	}
	v.chunkRatio = (int64(1) << 23) * v.sector / v.blockSize
	if size > 64<<40 {
		return nil, fmt.Errorf("VHDX größer als 64 TiB – beschädigter Header")
	}
	v.batOff, v.batLen = batOff, batLen
	v.pages = map[int64][]uint64{}
	d := &Device{kind: "VHDX", size: size, sector: int(v.sector), r: v, Info: fmt.Sprintf("VHDX, Blockgröße %d MiB", v.blockSize>>20)}
	if hasParent {
		p, err := openParent(path, parentNames...)
		if err != nil {
			return nil, fmt.Errorf("differenzierende VHDX: %v", err)
		}
		v.parent = p
		d.files = append(d.files, p)
		d.Info += " differenzierend (Eltern: " + p.Path() + ")"
	}
	return d, nil
}

// vhdxParentPaths liest relative/absolute Elternpfade aus dem Parent-Locator.
func vhdxParentPaths(b []byte) []string {
	if len(b) < 20 {
		return nil
	}
	n := int(le16(b, 18))
	vals := map[string]string{}
	for i := 0; i < n && 20+12*i+12 <= len(b); i++ {
		e := b[20+12*i:]
		ko, vo := num.Len(le32(e, 0)), num.Len(le32(e, 4))
		kl, vl := int(le16(e, 8)), int(le16(e, 10))
		// Einzeln gegen die Länge prüfen: ko+kl könnte auf 32 Bit überlaufen, ko/vo dort negativ sein
		if ko < 0 || vo < 0 || ko > len(b)-kl || vo > len(b)-vl {
			continue
		}
		vals[utf16le(b[ko:ko+kl])] = utf16le(b[vo : vo+vl])
	}
	return []string{vals["relative_path"], vals["absolute_win32_path"], vals["volume_path"]}
}

func (v *vhdx) readAt(p []byte, off int64) error {
	return splitBlocks(p, off, v.blockSize, func(blk, in int64, q []byte) error {
		e, err := v.entry(blk + blk/v.chunkRatio)
		if err != nil {
			return err
		}
		state := e & 7
		fo := int64(e>>20) << 20
		switch state {
		case 6: // vollständig vorhanden
			return readData(v.f, q, fo+in)
		case 7: // teilweise vorhanden (differenzierend): Sektor-Bitmap
			if v.parent == nil {
				return readData(v.f, q, fo+in)
			}
			chunk := blk / v.chunkRatio
			bidx := (chunk+1)*(v.chunkRatio+1) - 1
			bm := make([]byte, 1<<20)
			be, err := v.entry(bidx)
			if err != nil {
				return err
			}
			if be&7 == 6 {
				if err := readData(v.f, bm, int64(be>>20)<<20); err != nil { // sonst käme still alles aus dem Elternteil
					return err
				}
			}
			firstSec := (blk % v.chunkRatio) * (v.blockSize / v.sector)
			for s := int64(0); s < int64(len(q)); {
				sec := (in + s) / v.sector
				end := (sec+1)*v.sector - in
				if end > int64(len(q)) {
					end = int64(len(q))
				}
				bit := firstSec + sec
				if bm[bit/8]&(1<<uint(bit%8)) != 0 {
					if err := readData(v.f, q[s:end], fo+in+s); err != nil {
						return err
					}
				} else if err := readParent(v.parent, q[s:end], blk*v.blockSize+in+s); err != nil {
					return err
				}
				s = end
			}
			return nil
		default:
			if v.parent != nil && (state == 0 || state == 1) {
				return readParent(v.parent, q, blk*v.blockSize+in)
			}
			zero(q)
			return nil
		}
	})
}

// entry liest einen BAT-Eintrag (seitenweise gepuffert, auch bei sehr großen Disks). Lässt sich die Tabelle dort
// nicht lesen, ist das ein Fehler: Ein leerer Eintrag hieße, dass der Block nur Nullen enthält.
func (v *vhdx) entry(i int64) (uint64, error) {
	if i < 0 || i*8 >= v.batLen {
		return 0, errCut
	}
	const per = 512
	pg := i / per
	t, ok := v.pages[pg]
	if !ok {
		raw := make([]byte, per*8)
		if left := v.batLen - pg*per*8; left < per*8 {
			raw = raw[:left/8*8]
		}
		if n, err := v.f.ReadAt(raw, v.batOff+pg*per*8); n < len(raw) {
			if err == nil || err == io.EOF {
				err = errCut
			}
			return 0, err
		}
		t = make([]uint64, len(raw)/8)
		for k := range t {
			t[k] = le64(raw, 8*k)
		}
		if len(v.pages) > 4096 {
			v.pages = map[int64][]uint64{}
		}
		v.pages[pg] = t
	}
	if i%per >= int64(len(t)) {
		return 0, errCut
	}
	return t[i%per], nil
}
