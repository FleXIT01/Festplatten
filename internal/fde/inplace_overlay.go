package fde

import (
	"fmt"
	"io"
	"runtime"
	"sort"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// Schreibzugriffe im Speicher sammeln und ein Stück auf mehreren Kernen verschlüsseln.

type extent struct {
	off  int64
	data []byte
}

// overlay: Schreibzugriffe landen im Speicher, gelesen wird zuerst aus ihnen, dann von base (nil = Nullen).
type overlay struct {
	base     disk.Device
	size     int64
	ss, pss  int
	ext      []extent
	capacity int // so groß wird ein neues Stück gleich angelegt
}

func newOverlay(d disk.Device) *overlay {
	ss := d.SectorSize()
	if ss < 512 {
		ss = 512
	}
	return &overlay{size: d.Size(), ss: ss, pss: d.PhysicalSectorSize()}
}

func (o *overlay) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= o.size {
		return 0, io.EOF
	}
	n, eof := len(p), error(nil)
	if off+int64(n) > o.size {
		n, eof = int(o.size-off), io.EOF
	}
	covered := false
	for _, e := range o.ext {
		if off >= e.off && off+int64(n) <= e.off+int64(len(e.data)) {
			covered = true
		}
	}
	if o.base != nil && !covered {
		if err := disk.ReadFull(o.base, p[:n], off); err != nil {
			return 0, err
		}
	} else if !covered {
		for i := range p[:n] {
			p[i] = 0
		}
	}
	for _, e := range o.ext {
		a, b := e.off, e.off+int64(len(e.data))
		if a < off {
			a = off
		}
		if b > off+int64(n) {
			b = off + int64(n)
		}
		if a < b {
			copy(p[a-off:b-off], e.data[a-e.off:])
		}
	}
	return n, eof
}

func (o *overlay) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > o.size {
		return 0, fmt.Errorf("Schreiben außerhalb des Laufwerks (%d+%d)", off, len(p))
	}
	if k := len(o.ext) - 1; k >= 0 && o.ext[k].off+int64(len(o.ext[k].data)) == off {
		o.ext[k].data = append(o.ext[k].data, p...)
		return len(p), nil
	}
	c := o.capacity
	if c < len(p) {
		c = len(p)
	}
	o.ext = append(o.ext, extent{off, append(make([]byte, 0, c), p...)})
	return len(p), nil
}

// ranges liefert die beschriebenen Bereiche zwischen lo und hi, sortiert, zusammengefasst und an 4 KiB ausgerichtet.
func (o *overlay) ranges(lo, hi int64) [][2]int64 {
	var l [][2]int64
	for _, e := range o.ext {
		a, b := e.off&^4095, (e.off+int64(len(e.data))+4095)&^4095
		if a < lo {
			a = lo
		}
		if b > hi {
			b = hi
		}
		if a < b {
			l = append(l, [2]int64{a, b})
		}
	}
	sort.Slice(l, func(i, k int) bool { return l[i][0] < l[k][0] })
	var out [][2]int64
	for _, r := range l {
		if k := len(out) - 1; k >= 0 && r[0] <= out[k][0]+out[k][1] {
			if n := r[1] - out[k][0]; n > out[k][1] {
				out[k][1] = n
			}
			continue
		}
		out = append(out, [2]int64{r[0], r[1] - r[0]})
	}
	return out
}

func (o *overlay) take() []extent { e := o.ext; o.ext = nil; return e }

func (o *overlay) Size() int64 { return o.size }

func (o *overlay) SectorSize() int { return o.ss }

func (o *overlay) PhysicalSectorSize() int { return o.pss }

func (o *overlay) Sync() error { return nil }

func (o *overlay) Close() error { return nil }

func (o *overlay) Path() string { return "journal" }

func (o *overlay) IsFile() bool { return true }

func (o *overlay) Direct() bool { return false }

func (o *overlay) Fd() uintptr { return 0 }

// on liefert dasselbe Volume über einem anderen Laufwerk. BitLocker liest seine verschobenen ersten 8 KiB über das
// Laufwerk, mit dem es geöffnet wurde; hier wird nur geschrieben, deshalb reicht das.
func (v *Volume) on(d disk.Device) *Volume {
	return &Volume{src: d, off: v.off, size: v.size, sectorSize: v.sectorSize, ivOffset: v.ivOffset, ivStep: v.ivStep, c: v.c,
		mapSector: v.mapSector, mapWrite: v.mapWrite, holes: v.holes, kind: v.kind, key: v.key, rw: true}
}

// encryptChunk verschlüsselt plain (ab off im Volume) auf allen Kernen und liefert, was wohin zu schreiben ist.
func (v *Volume) encryptChunk(like *overlay, plain []byte, off int64) ([]extent, error) {
	parts := splitWork(len(plain))
	res := make([][]extent, len(parts))
	errs := make([]error, len(parts))
	var wg sync.WaitGroup
	for i, p := range parts {
		wg.Add(1)
		go func(i int, a, b int) {
			defer wg.Done()
			o := &overlay{size: like.size, ss: like.ss, pss: like.pss, capacity: b - a}
			_, errs[i] = v.on(o).WriteAt(plain[a:b], off+int64(a))
			res[i] = o.ext
		}(i, p[0], p[1])
	}
	wg.Wait()
	var out []extent
	for i := range parts {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, res[i]...)
	}
	return out, nil
}

// splitWork teilt n Bytes an 64-KiB-Grenzen auf die Kerne auf.
func splitWork(n int) [][2]int {
	w := runtime.GOMAXPROCS(0)
	if w > 8 {
		w = 8
	}
	step := (n/w + 65535) &^ 65535
	if step == 0 {
		step = 65536
	}
	var out [][2]int
	for a := 0; a < n; a += step {
		b := a + step
		if b > n {
			b = n
		}
		out = append(out, [2]int{a, b})
	}
	return out
}
