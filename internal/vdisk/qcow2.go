package vdisk

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"os"
	"sync"
)

// QCOW2 (QEMU/KVM/Proxmox): v2/v3, Basis-Images (backing file), komprimierte
// Cluster (deflate), Null-Cluster.
type qcow2 struct {
	f       io.ReaderAt
	cbits   uint
	csize   int64
	l1      []uint64
	l2mu    sync.Mutex
	l2cache map[uint64][]uint64
	backing io.ReaderAt
	bsize   int64
	cache   *blockCache
	extL2   bool
}

const qOffMask = 0x00fffffffffffe00

func openQCOW2(path string, f *os.File, fsize int64) (*Device, error) {
	h := make([]byte, 112)
	if err := readFull(f, h, 0); err != nil {
		return nil, err
	}
	ver := be32(h, 4)
	if ver != 2 && ver != 3 {
		return nil, fmt.Errorf("QCOW-Version %d nicht unterstützt", ver)
	}
	q := &qcow2{f: f, cbits: uint(be32(h, 20)), l2cache: map[uint64][]uint64{}, cache: newCache(16)}
	if q.cbits < 9 || q.cbits > 21 {
		return nil, fmt.Errorf("unplausible Clustergröße")
	}
	q.csize = 1 << q.cbits
	size := int64(be64(h, 24))
	if be32(h, 32) != 0 {
		return nil, fmt.Errorf("verschlüsseltes QCOW2 (AES/LUKS) – zuerst mit 'qemu-img convert' entschlüsseln")
	}
	if ver == 3 {
		inc := be64(h, 72)
		hl := be32(h, 100)
		if inc&(1<<2) != 0 {
			return nil, fmt.Errorf("QCOW2 mit externer Datendatei nicht unterstützt")
		}
		if inc&(1<<3) != 0 && hl > 104 && h[104] != 0 {
			return nil, fmt.Errorf("QCOW2 mit zstd-Kompression nicht unterstützt (deflate wird unterstützt)")
		}
		if inc&(1<<4) != 0 {
			q.extL2 = true
		}
	}
	l1n := int64(be32(h, 36))
	perL1 := q.csize * (q.csize / 8)
	if size > 0 && size < 1<<56 && l1n > size/perL1+16 {
		return nil, fmt.Errorf("unplausible L1-Größe (beschädigter Header)")
	}
	if l1n <= 0 || l1n > 1<<22 {
		return nil, fmt.Errorf("unplausible L1-Größe")
	}
	l1off := int64(be64(h, 40))
	if !tableFits(l1off, 8*l1n, fsize) {
		return nil, fmt.Errorf("L1-Tabelle liegt außerhalb der Datei (beschädigter Header)")
	}
	raw := make([]byte, 8*l1n)
	if err := readFull(f, raw, l1off); err != nil {
		return nil, err
	}
	q.l1 = make([]uint64, l1n)
	for i := range q.l1 {
		q.l1[i] = be64(raw, 8*i)
	}
	d := &Device{kind: "QCOW2", size: size, r: q, Info: fmt.Sprintf("QCOW2 v%d, Cluster %d KiB", ver, q.csize>>10)}
	if bo, bl := int64(be64(h, 8)), int64(be32(h, 16)); bo > 0 && bl > 0 && bl < 4096 {
		name := make([]byte, bl)
		if err := readFull(f, name, bo); err != nil {
			return nil, err
		}
		p, err := openParent(path, string(name))
		if err != nil {
			return nil, fmt.Errorf("QCOW2-Basis-Image: %v", err)
		}
		q.backing, q.bsize = p, p.Size()
		d.files = append(d.files, p)
		d.Info += " mit Basis-Image " + p.Path()
	}
	return d, nil
}

func (q *qcow2) l2(off uint64) ([]uint64, error) {
	q.l2mu.Lock()
	defer q.l2mu.Unlock()
	if t, ok := q.l2cache[off]; ok {
		return t, nil
	}
	n := q.csize / 8
	if q.extL2 {
		n = q.csize / 16
	}
	raw := make([]byte, q.csize)
	if err := readData(q.f, raw, int64(off)); err != nil {
		return nil, err
	}
	t := make([]uint64, n)
	for i := range t {
		if q.extL2 {
			t[i] = be64(raw, 16*i)
		} else {
			t[i] = be64(raw, 8*i)
		}
	}
	if len(q.l2cache) > 1024 {
		q.l2cache = map[uint64][]uint64{}
	}
	q.l2cache[off] = t
	return t, nil
}

func (q *qcow2) readAt(p []byte, off int64) error {
	perL2 := q.csize / 8
	if q.extL2 {
		perL2 = q.csize / 16
	}
	return splitBlocks(p, off, q.csize, func(c, in int64, out []byte) error {
		l1i := c / perL2
		var e uint64
		if l1i < int64(len(q.l1)) {
			if l2off := q.l1[l1i] & qOffMask; l2off != 0 {
				t, err := q.l2(l2off)
				if err != nil {
					return err
				}
				e = t[c%perL2]
			}
		}
		if e&(1<<62) != 0 {
			return q.compressed(e, c, in, out)
		}
		host := e & qOffMask
		if e&1 != 0 && !q.extL2 {
			zero(out)
			return nil
		}
		if host == 0 {
			if q.backing != nil {
				return readFull(q.backing, out, c*q.csize+in)
			}
			zero(out)
			return nil
		}
		return readData(q.f, out, int64(host)+in)
	})
}

func (q *qcow2) compressed(e uint64, c, in int64, out []byte) error {
	data := q.cache.get(c)
	if data == nil {
		x := 62 - (q.cbits - 8)
		hoff := int64(e & ((1 << x) - 1))
		secs := int64((e>>x)&((1<<(q.cbits-8))-1)) + 1
		clen := secs*512 - (hoff & 511)
		if clen <= 0 || clen > 2*q.csize+512 {
			return fmt.Errorf("QCOW2: beschädigter komprimierter Cluster")
		}
		comp := make([]byte, clen)
		if err := readData(q.f, comp, hoff); err != nil {
			return err
		}
		data = make([]byte, q.csize)
		if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(comp)), data); err != nil {
			return fmt.Errorf("QCOW2: beschädigter komprimierter Cluster %d: %v", c, err)
		}
		q.cache.put(c, data)
	}
	copy(out, data[in:])
	return nil
}
