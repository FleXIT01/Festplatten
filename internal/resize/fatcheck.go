package resize

import (
	"encoding/binary"
	"fmt"
)

// FATHoles sperrt im freien Platz je Eintrag in sizes ein zusammenhängendes Stück: Die Cluster werden als defekt
// markiert, kein System legt dort mehr etwas ab. Geliefert werden die Lagen (Byte ab Beginn des Dateisystems, auf 64 KiB
// ausgerichtet), über das Laufwerk verteilt. Dateien werden nicht angefasst.
func FATHoles(d rw, base int64, sizes []int64) ([]int64, error) {
	if err := FATCheck(d, base); err != nil {
		return nil, err
	}
	v, err := openFATVol(d, base)
	if err != nil {
		return nil, err
	}
	t, err := v.walk()
	if err != nil {
		return nil, err
	}
	heap, end := v.heap*v.bps, v.heap*v.bps+int64(v.count)*v.csz
	var out []int64
	for i, size := range sizes {
		at := v.findHole(t, heap+(end-heap)/int64(len(sizes)+1)*int64(i), size)
		if at < 0 {
			at = v.findHole(t, heap, size)
		}
		if at < 0 {
			return nil, fmt.Errorf("im Dateisystem ist nicht genug zusammenhängender Platz frei – ein paar Dateien löschen oder auslagern und noch einmal versuchen")
		}
		for c := v.clusAt(at); c <= v.clusAt(at+size-1); c++ {
			v.fat[c] = v.bad()
		}
		out = append(out, at)
	}
	var bm []byte
	if v.exfat() {
		if bm, err = t.readBitmap(v); err != nil {
			return nil, err
		}
	}
	marked := int64(0)
	for i, size := range sizes {
		for c := v.clusAt(out[i]); c <= v.clusAt(out[i]+size-1); c++ {
			marked++
			if err := v.markBad(t, bm, c); err != nil {
				return nil, err
			}
		}
	}
	if err := v.io.flush(); err != nil {
		return nil, err
	}
	if err := v.reduceFree(marked); err != nil {
		return nil, err
	}
	if err := syncRW(d); err != nil {
		return nil, err
	}
	return out, FATCheck(d, base)
}

// clusAt ist der Cluster, in dem Byte off (ab Beginn des Dateisystems) liegt.
func (v *fatVol) clusAt(off int64) uint32 { return uint32((off-v.heap*v.bps)/v.csz) + 2 }

// findHole sucht ab from die erste ausgerichtete Lage mit size freien Bytes (−1 = keine).
func (v *fatVol) findHole(t *ftree, from, size int64) int64 {
	const align = 64 << 10
	heap, end := v.heap*v.bps, v.heap*v.bps+int64(v.count)*v.csz
	if from < heap {
		from = heap
	}
	for o := (from + align - 1) &^ (align - 1); o+size <= end; {
		next := int64(-1)
		for c := v.clusAt(o); c <= v.clusAt(o+size-1); c++ {
			if t.owner[c] >= 0 || v.fat[c] == v.bad() {
				next = heap + int64(c-1)*v.csz // Ende dieses Clusters
			}
		}
		if next < 0 {
			return o
		}
		o = (next + align - 1) &^ (align - 1)
	}
	return -1
}

// markBad sperrt Cluster c in jeder FAT und (exFAT) in der Bitmap bm.
func (v *fatVol) markBad(t *ftree, bm []byte, c uint32) error {
	e := make([]byte, v.entSize())
	if v.kind == "FAT16" {
		binary.LittleEndian.PutUint16(e, uint16(v.bad()))
	} else {
		binary.LittleEndian.PutUint32(e, v.bad())
	}
	for f := int64(0); f < v.nfats; f++ {
		if err := v.io.patch(v.base+(v.fatStart+f*v.fatLen)*v.bps+int64(c)*v.entSize(), e); err != nil {
			return err
		}
	}
	if bm == nil {
		return nil
	}
	i := int64(c-2) / 8
	bm[i] |= 1 << ((c - 2) % 8)
	return v.io.patch(v.clusOff(t.objs[t.bitmap].chain[i/v.csz])+i%v.csz, bm[i:i+1])
}

// reduceFree zieht n Cluster von der Zahl der freien Cluster im FSInfo-Sektor ab (nur FAT32).
func (v *fatVol) reduceFree(n int64) error {
	if v.kind != "FAT32" {
		return nil
	}
	o := int64(binary.LittleEndian.Uint16(v.boot[48:]))
	if o <= 0 || o >= 32 {
		return nil
	}
	b, err := v.io.read(v.base+o*v.bps, 512)
	if err != nil {
		return err
	}
	free := int64(le32b(b, 488))
	if le32b(b, 484) != 0x61417272 || free == 0xFFFFFFFF || free < n {
		return nil
	}
	binary.LittleEndian.PutUint32(b[488:], uint32(free-n))
	return v.io.write(v.base+o*v.bps, b)
}

// FATCheck prüft Ketten, Querverweise und (exFAT) die Bitmap, nur lesend.
func FATCheck(d rw, base int64) error {
	v, err := openFATVol(d, base)
	if err != nil {
		return err
	}
	t, err := v.walk()
	if err != nil {
		return err
	}
	if v.exfat() {
		bm, err := t.readBitmap(v)
		if err != nil {
			return err
		}
		for c := uint32(2); c <= v.count+1; c++ {
			set := bm[(c-2)/8]&(1<<((c-2)%8)) != 0
			if !set && t.owner[c] >= 0 {
				return fmt.Errorf("%w (Cluster %d belegt, in der Bitmap aber frei)", errFATBroken, c)
			}
		}
	} else {
		for c := uint32(2); c <= v.count+1; c++ {
			if t.owner[c] >= 0 && v.fat[c] == 0 {
				return fmt.Errorf("%w (Cluster %d belegt, in der FAT aber frei)", errFATBroken, c)
			}
		}
	}
	if t.lost > 0 {
		return fmt.Errorf("%d verlorene Cluster (belegt, aber ohne Datei) – mit chkdsk bzw. fsck reparieren", t.lost)
	}
	return nil
}
