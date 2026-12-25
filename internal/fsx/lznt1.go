package fsx

import (
	"encoding/binary"
	"io"
)

// LZNT1 – die Kompression von NTFS („Inhalt komprimieren, um Speicherplatz zu sparen“).
// Eine komprimierte Datei ist in Kompressionseinheiten zu (meist) 16 Clustern geteilt. Je Einheit gilt:
// alle Cluster belegt → unkomprimiert gespeichert; kein Cluster belegt → Nullen; sonst liegen die
// komprimierten Daten in den belegten Clustern am Anfang der Einheit, der Rest ist „sparse“.
// Die komprimierten Daten bestehen aus Blöcken, die je höchstens 4096 Byte ergeben.

// lznt1Decompress entpackt die Blöcke einer Kompressionseinheit nach out (höchstens max Byte).
// Beschädigte Daten führen nicht zum Absturz; der Rest bleibt dann Nullen.
func lznt1Decompress(in []byte, max int) []byte {
	out := make([]byte, 0, max)
	p := 0
	for p+2 <= len(in) && len(out) < max {
		hdr := int(binary.LittleEndian.Uint16(in[p:]))
		if hdr == 0 {
			break
		}
		end := p + (hdr & 0x0FFF) + 3
		if end > len(in) {
			end = len(in)
		}
		data := in[p+2 : end]
		p = end
		start := len(out)
		if hdr&0x8000 == 0 { // unkomprimierter Block
			out = append(out, data...)
		} else if !lznt1Chunk(data, &out, start) {
			break
		}
		// Ein Block steht immer für 4096 Byte – fehlt etwas, sind es Nullen.
		for len(out) < start+4096 && len(out) < max {
			out = append(out, 0)
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// lznt1Chunk entpackt einen komprimierten Block; false bei unplausiblen Rückverweisen.
func lznt1Chunk(data []byte, out *[]byte, start int) bool {
	i := 0
	for i < len(data) {
		flags := data[i]
		i++
		for bit := 0; bit < 8 && i < len(data); bit++ {
			if flags&(1<<uint(bit)) == 0 {
				*out = append(*out, data[i])
				i++
				continue
			}
			if i+2 > len(data) {
				return true
			}
			tok := int(binary.LittleEndian.Uint16(data[i:]))
			i += 2
			pos := len(*out) - start
			// Die Aufteilung Abstand/Länge hängt von der bisherigen Position im Block ab.
			lg := 0
			for x := pos - 1; x >= 0x10; x >>= 1 {
				lg++
			}
			length := (tok & (0xFFF >> uint(lg))) + 3
			off := (tok >> uint(12-lg)) + 1
			if off > pos || pos+length > 4096 {
				return false
			}
			for k := 0; k < length; k++ {
				*out = append(*out, (*out)[len(*out)-off])
			}
		}
	}
	return true
}

// readCompressed schreibt eine NTFS-komprimierte Datei entpackt nach w.
func (n *NTFS) readCompressed(runs []Run, unitClusters int64, w io.Writer, size, tail int64) error {
	if unitClusters <= 0 {
		unitClusters = 16
	}
	// VCN → LCN für jeden Cluster der Datei (−1 = sparse)
	maxCl := size/n.cluster + 2*unitClusters // nie mehr Cluster als die Datei braucht (Schutz vor riesigen sparse Runs)
	var lcns []int64
runs:
	for _, r := range runs {
		for k := int64(0); k < r.Length; k++ {
			if int64(len(lcns)) >= maxCl {
				break runs
			}
			if r.LCN < 0 {
				lcns = append(lcns, -1)
			} else {
				lcns = append(lcns, r.LCN+k)
			}
		}
	}
	unitBytes := unitClusters * n.cluster
	c := newContent(w, size)
	c.valid -= tail
	for u := int64(0); !c.full(); u++ {
		if c.pos >= c.valid {
			return c.finish(true)
		}
		var raw []byte
		var lost int64
		allocated := int64(0)
		for k := u * unitClusters; k < (u+1)*unitClusters && k < int64(len(lcns)); k++ {
			if lcns[k] < 0 {
				continue
			}
			allocated++
			cl := make([]byte, n.cluster)
			lost += readGaps(n.r, cl, n.off+lcns[k]*n.cluster, nil)
			raw = append(raw, cl...)
		}
		var err error
		switch {
		case allocated == 0:
			err = c.zero(unitBytes)
		case lost > 0 && allocated < unitClusters: // Aus einem lückenhaften Paket käme nur Unsinn heraus
			err = c.lose(unitBytes)
		case allocated == unitClusters: // unkomprimiert gespeichert
			c.missing += lost
			err = c.emit(raw)
		default:
			unit := lznt1Decompress(raw, int(unitBytes))
			if err = c.emit(unit); err == nil {
				err = c.zero(unitBytes - int64(len(unit)))
			}
		}
		if err != nil {
			return err
		}
	}
	return c.finish(false)
}
