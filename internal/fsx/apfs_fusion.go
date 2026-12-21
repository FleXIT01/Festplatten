package fsx

import (
	"bytes"
	"fmt"
	"sort"
)

// Apple Fusion Drive (APFS): ein Container über zwei Geräte – die schnelle Stufe
// (SSD, „Main“) und die langsame Stufe (HDD, „Tier 2“). Blockadressen ab 2^62 Byte
// (FUSION_TIER2_DEVICE_BYTE_ADDR) liegen auf der langsamen Stufe. Was davon gerade
// auf der SSD zwischengespeichert ist, steht im Fusion-Mittelbaum (Tier-2-Block →
// SSD-Block); ist ein Eintrag dort, ist die SSD-Kopie maßgeblich.

// APFSFusionMembers liefert Kandidaten für die andere Stufe eines Fusion Drive
// (von der Anwendung gesetzt: --member, FPT_MEMBERS, alle Laufwerke).
var APFSFusionMembers func() []ReaderAt

const (
	apfsIncompatFusion = 0x100
	apfsTier2Byte      = uint64(1) << 62
)

type apFusionMT struct{ t2, main, n uint64 } // in Blöcken

type apFusion struct {
	main    ReaderAt
	mainOff int64
	t2      ReaderAt // nil: langsame Stufe fehlt
	bs      int64
	mt      []apFusionMT // sortiert nach t2
}

// fusionUUID: Stufe 2 hat dasselbe UUID mit gesetztem niedrigsten Bit.
func fusionUUID(sb []byte) (u []byte, tier2 bool) {
	u = append([]byte(nil), sb[1280:1296]...)
	return u, u[15]&1 == 1
}

func readNXSB(r ReaderAt) []byte {
	b := read(r, 0, 4096)
	if len(b) < 1384 || string(b[32:36]) != "NXSB" {
		return nil
	}
	return b
}

// setupFusion richtet die zweite Stufe ein. Wurde die langsame Stufe geöffnet,
// liefert es (falls gefunden) die schnelle Stufe, mit der neu geöffnet wird.
func (a *APFS) setupFusion(sb []byte, known ReaderAt) (ReaderAt, error) {
	uuid, isT2 := fusionUUID(sb)
	want := append([]byte(nil), uuid...)
	want[15] ^= 1
	other := known
	if other == nil && APFSFusionMembers != nil {
		for _, m := range APFSFusionMembers() {
			if ob := readNXSB(m); ob != nil && le64(ob, 64)&apfsIncompatFusion != 0 {
				if u, _ := fusionUUID(ob); bytes.Equal(u, want) {
					other = m
					break
				}
			}
		}
	}
	if isT2 {
		if other == nil {
			return nil, fmt.Errorf("das ist die langsame Stufe (HDD) eines Fusion Drive – bitte die schnelle Stufe (SSD) als Quelle wählen (die HDD wird über --member gefunden)")
		}
		return other, nil
	}
	f := &apFusion{main: a.r, mainOff: a.off, t2: other, bs: a.bs}
	a.fusion = f
	a.r = f
	if other == nil {
		a.hint = joinNote(a.hint, "Fusion Drive: die langsame Stufe (HDD) wurde nicht gefunden – Dateien, die dort liegen, sind nicht lesbar (HDD mit --member angeben)")
	}
	// Mittelbaum (physischer B-Baum, Schlüssel 8 Byte, Wert 16 Byte)
	if root := le64(sb, 1352); root != 0 {
		a.walkFusionMT(root, 0)
		sort.Slice(f.mt, func(i, j int) bool { return f.mt[i].t2 < f.mt[j].t2 })
	}
	return nil, nil
}

func (a *APFS) walkFusionMT(node uint64, depth int) {
	if depth > 8 || len(a.fusion.mt) > 1<<20 {
		return
	}
	b := a.block(node)
	if b == nil || !validObj(b) {
		return
	}
	es, lvl, ok := nodeEntriesSized(b, int(a.bs), 8, 16)
	if !ok {
		return
	}
	t2Base := apfsTier2Byte / uint64(a.bs)
	for _, e := range es {
		if len(e.key) < 8 {
			continue
		}
		if lvl > 0 {
			if len(e.val) >= 8 {
				a.walkFusionMT(le64(e.val, 0), depth+1)
			}
			continue
		}
		if len(e.val) < 16 {
			continue
		}
		t2 := le64(e.key, 0)
		if t2 >= t2Base {
			t2 -= t2Base
		}
		n := uint64(le32(e.val, 8)) // Länge in Bytes laut Spezifikation
		if n >= uint64(a.bs) {
			n /= uint64(a.bs)
		} else if n == 0 {
			n = 1
		}
		a.fusion.mt = append(a.fusion.mt, apFusionMT{t2: t2, main: le64(e.val, 0), n: n})
	}
}

// fusionBlock: liegt Block n auf der langsamen Stufe (und gibt es die)?
func (a *APFS) fusionBlock(n uint64) bool {
	if a.fusion == nil {
		return false
	}
	base := apfsTier2Byte / uint64(a.bs)
	return n >= base && n-base < a.blocks
}

// cached liefert den SSD-Block für Tier-2-Block blk, falls er zwischengespeichert ist.
func (f *apFusion) cached(blk uint64) (uint64, bool) {
	i := sort.Search(len(f.mt), func(i int) bool { return f.mt[i].t2+f.mt[i].n > blk })
	if i < len(f.mt) && f.mt[i].t2 <= blk {
		return f.mt[i].main + (blk - f.mt[i].t2), true
	}
	return 0, false
}

// ReadAt bildet den Fusion-Adressraum ab: unterhalb 2^62 die SSD, darüber die HDD
// (bzw. deren Zwischenspeicher auf der SSD).
func (f *apFusion) ReadAt(p []byte, off int64) (int, error) {
	rel := off - f.mainOff
	if rel < 0 || uint64(rel) < apfsTier2Byte {
		return f.main.ReadAt(p, off)
	}
	pos := uint64(rel) - apfsTier2Byte
	if len(f.mt) == 0 {
		if f.t2 == nil {
			return 0, fmt.Errorf("Fusion Drive: langsame Stufe fehlt")
		}
		return f.t2.ReadAt(p, int64(pos))
	}
	done := 0
	for done < len(p) {
		cur := pos + uint64(done)
		blk, in := cur/uint64(f.bs), int64(cur%uint64(f.bs))
		n := len(p) - done
		if rest := int(f.bs - in); n > rest {
			n = rest
		}
		var k int
		var err error
		if lba, ok := f.cached(blk); ok {
			k, err = f.main.ReadAt(p[done:done+n], f.mainOff+int64(lba)*f.bs+in)
		} else if f.t2 != nil {
			k, err = f.t2.ReadAt(p[done:done+n], int64(cur))
		} else {
			return done, fmt.Errorf("Fusion Drive: langsame Stufe fehlt")
		}
		done += k
		if err != nil || k < n {
			return done, err
		}
	}
	return done, nil
}

// markFusionMissing kennzeichnet Dateien, deren Daten (teilweise) auf der fehlenden
// langsamen Stufe liegen.
func (a *APFS) markFusionMissing(out []*FileEntry) {
	if a.fusion == nil || a.fusion.t2 != nil {
		return
	}
	base := apfsTier2Byte / uint64(a.bs)
	for _, fe := range out {
		info, _ := fe.extra.(*apFile)
		if info == nil {
			continue
		}
		for _, e := range info.exts {
			if e.phys < base {
				continue
			}
			if _, ok := a.fusion.cached(e.phys - base); ok {
				continue
			}
			fe.Chance = "nicht lesbar (Fusion-HDD fehlt)"
			fe.Note = joinNote(fe.Note, "liegt auf der langsamen Stufe (HDD) des Fusion Drive – HDD mit --member angeben")
			break
		}
	}
}

// offR verschiebt einen Leser um off (die HDD-Stufe beginnt nicht immer bei 0).
type offR struct {
	r   ReaderAt
	off int64
}

func (o *offR) ReadAt(p []byte, off int64) (int, error) { return o.r.ReadAt(p, o.off+off) }
