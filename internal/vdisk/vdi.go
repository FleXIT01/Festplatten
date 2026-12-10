package vdisk

import (
	"fmt"
	"io"
	"os"
)

// VDI (VirtualBox): dynamisch und fest.
type vdi struct {
	f       io.ReaderAt
	blocks  []uint32
	bsize   int64
	extra   int64
	offData int64
}

func openVDI(path string, f *os.File, fsize int64) (*Device, error) {
	h := make([]byte, 0x200)
	if err := readFull(f, h, 0); err != nil {
		return nil, err
	}
	if le32(h, 0x44)>>16 != 1 {
		return nil, fmt.Errorf("VDI-Version %x nicht unterstützt", le32(h, 0x44))
	}
	typ := le32(h, 0x4C)
	if typ == 4 || typ == 3 {
		return nil, fmt.Errorf("differenzierende VDI (Snapshot) – bitte in VirtualBox zusammenführen bzw. 'VBoxManage clonemedium' nutzen")
	}
	v := &vdi{f: f, offData: int64(le32(h, 0x158)), bsize: int64(le32(h, 0x178)), extra: int64(le32(h, 0x17C))}
	size := int64(le64(h, 0x170))
	n := int64(le32(h, 0x180))
	offBlocks := int64(le32(h, 0x154))
	if v.bsize < 512 || v.bsize > 64<<20 || n <= 0 || n > 1<<24 || size <= 0 {
		return nil, fmt.Errorf("unplausible VDI-Parameter")
	}
	if !tableFits(offBlocks, 4*n, fsize) {
		return nil, fmt.Errorf("VDI-Blocktabelle liegt außerhalb der Datei (beschädigter Header)")
	}
	raw := make([]byte, 4*n)
	if err := readFull(f, raw, offBlocks); err != nil {
		return nil, err
	}
	v.blocks = make([]uint32, n)
	for i := range v.blocks {
		v.blocks[i] = le32(raw, 4*i)
	}
	kind := map[uint32]string{1: "dynamisch", 2: "fest"}[typ]
	return &Device{kind: "VDI", size: size, r: v, Info: fmt.Sprintf("VDI %s, Block %d MiB", kind, v.bsize>>20)}, nil
}

func (v *vdi) readAt(p []byte, off int64) error {
	return splitBlocks(p, off, v.bsize, func(b, in int64, q []byte) error {
		if b >= int64(len(v.blocks)) || v.blocks[b] >= 0xFFFFFFFE {
			zero(q)
			return nil
		}
		return readFull(v.f, q, v.offData+int64(v.blocks[b])*(v.bsize+v.extra)+v.extra+in)
	})
}
