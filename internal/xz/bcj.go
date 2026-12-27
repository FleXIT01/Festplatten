package xz

import (
	"encoding/binary"
	"fmt"
)

// Zusatzfilter: Manche Packer (SquashFS mit -Xbcj) rechnen vor dem Komprimieren die Sprungziele in Programmen um,
// damit sich gleiche Ziele besser packen lassen. Beim Entpacken muss das zurückgerechnet werden. Von diesen
// Filtern kann das Paket nur den für x86; alle anderen lehnt es ab.

const (
	filterX86   = 0x04
	filterLZMA2 = 0x21
)

// FilterError: die Daten sind mit einem Filter gepackt, den dieses Paket nicht kann.
type FilterError struct{ ID uint64 }

func (e *FilterError) Error() string {
	return fmt.Sprintf("xz: Zusatzfilter %s wird nicht unterstützt", filterName(e.ID))
}

func filterName(id uint64) string {
	names := map[uint64]string{3: "Delta", 4: "x86", 5: "PowerPC", 6: "IA-64", 7: "ARM", 8: "ARM-Thumb", 9: "SPARC", 10: "ARM64", 11: "RISC-V"}
	if n, ok := names[id]; ok {
		return n
	}
	return fmt.Sprintf("0x%X", id)
}

// filterChain liest die Filterliste eines Blockkopfs h ab q (nf Filter). Erlaubt ist: beliebig oft x86, zuletzt
// LZMA2. Liefert die Eigenschaft von LZMA2 und die Startwerte der x86-Filter in der Reihenfolge des Packens.
func filterChain(h []byte, q, nf int) (dictProps byte, starts []uint32, err error) {
	hs := len(h)
	for f := 0; f < nf; f++ {
		id, err := varint(h, &q)
		if err != nil {
			return 0, nil, err
		}
		ps, err := varint(h, &q)
		if err != nil || ps > uint64(hs) || q+int(ps) > hs-4 {
			return 0, nil, ErrCorrupt
		}
		switch {
		case f == nf-1:
			if id != filterLZMA2 {
				return 0, nil, &FilterError{id}
			}
			if ps != 1 {
				return 0, nil, ErrCorrupt
			}
			dictProps = h[q]
		case id != filterX86:
			return 0, nil, &FilterError{id}
		case ps == 0:
			starts = append(starts, 0)
		case ps == 4:
			starts = append(starts, binary.LittleEndian.Uint32(h[q:]))
		default:
			return 0, nil, ErrCorrupt
		}
		q += int(ps)
	}
	return dictProps, starts, nil
}

// x86Decode macht den x86-Filter rückgängig: buf ist ein ganzer entpackter Block, start der Wert aus dem
// Blockkopf. Nach den Befehlen CALL (E8) und JMP (E9) stehen vier Bytes mit dem Sprungziel; der Filter hat daraus
// eine Stelle im Block gemacht, hier wird wieder der Abstand. Nachgebaut nach xz-embedded (xz_dec_bcj.c, frei von
// Urheberrechten); maske merkt sich die E8/E9 der letzten drei Bytes, weil sich solche Befehle überlappen können.
func x86Decode(buf []byte, start uint32) {
	allowed := [8]bool{true, true, true, false, true, false, false, false}
	bit := [8]uint32{0, 1, 2, 2, 3, 3, 3, 3}
	sign := func(b byte) bool { return b == 0x00 || b == 0xFF }
	mask, prev := uint32(0), -1
	for i := 0; i < len(buf)-4; i++ {
		if buf[i]&0xFE != 0xE8 {
			continue
		}
		if d := i - prev; d > 3 {
			mask = 0
		} else if mask = (mask << uint(d-1)) & 7; mask != 0 {
			if !allowed[mask] || sign(buf[i+4-int(bit[mask])]) {
				prev, mask = i, mask<<1|1
				continue
			}
		}
		prev = i
		if !sign(buf[i+4]) {
			mask = mask<<1 | 1
			continue
		}
		src := binary.LittleEndian.Uint32(buf[i+1:])
		var dest uint32
		for {
			dest = src - (start + uint32(i) + 5)
			if mask == 0 {
				break
			}
			j := bit[mask] * 8
			if !sign(byte(dest >> (24 - j))) {
				break
			}
			src = dest ^ (1<<(32-j) - 1)
		}
		dest &= 0x01FFFFFF
		dest |= 0 - (dest & 0x01000000)
		binary.LittleEndian.PutUint32(buf[i+1:], dest)
		i += 4
	}
}
