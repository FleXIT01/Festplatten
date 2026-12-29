package fsx

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

// ReplaceFATFile ersetzt den Inhalt einer Datei im Hauptordner eines FAT32, ohne das Dateisystem einzuhängen.
// Nur Dateien, die es schon gibt: So bleibt alles andere auf dem Stick unberührt.
func ReplaceFATFile(dev interface {
	ReaderAt
	WriterAt
}, off int64, name string, data []byte) error {
	w, err := NewFATWriter(dev, off)
	if err != nil {
		return err
	}
	pos, first, err := w.findRoot(name)
	if err != nil {
		return err
	}
	old := w.chainOf(first)
	need := int((int64(len(data)) + w.cluster - 1) / w.cluster)
	if need == 0 {
		return fmt.Errorf("%s: nicht lesbar", name)
	}
	chain := append([]uint32{}, old...)
	for c := uint32(2); len(chain) < need && c < uint32(len(w.fat)); c++ {
		if w.fat[c] == 0 {
			w.fat[c] = 0x0FFFFFFF
			chain = append(chain, c)
		}
	}
	if len(chain) < need {
		return fmt.Errorf("Auf dem Ziel ist zu wenig Platz")
	}
	for _, c := range chain[need:] {
		w.fat[c] = 0
	}
	chain = chain[:need]
	for i, c := range chain {
		w.fat[c] = 0x0FFFFFFF
		if i+1 < need {
			w.fat[c] = chain[i+1]
		}
	}
	buf := make([]byte, int64(need)*w.cluster)
	copy(buf, data)
	for i, c := range chain {
		if _, err := dev.WriteAt(buf[int64(i)*w.cluster:int64(i+1)*w.cluster], w.clusterOff(c)); err != nil {
			return err
		}
	}
	if err := w.writeFAT(); err != nil {
		return err
	}
	e := read(dev, pos, 32)
	if len(e) != 32 {
		return fmt.Errorf("%s: nicht lesbar", name)
	}
	e = append([]byte{}, e...)
	binary.LittleEndian.PutUint16(e[20:], uint16(chain[0]>>16))
	binary.LittleEndian.PutUint16(e[26:], uint16(chain[0]))
	binary.LittleEndian.PutUint32(e[28:], uint32(len(data)))
	_, err = dev.WriteAt(e, pos)
	return err
}

// ReadFATFile liest eine Datei aus dem Hauptordner eines FAT32.
func ReadFATFile(dev interface {
	ReaderAt
	WriterAt
}, off int64, name string) ([]byte, error) {
	w, err := NewFATWriter(dev, off)
	if err != nil {
		return nil, err
	}
	pos, first, err := w.findRoot(name)
	if err != nil {
		return nil, err
	}
	e := read(dev, pos, 32)
	if len(e) != 32 {
		return nil, fmt.Errorf("%s: nicht lesbar", name)
	}
	size := int64(le32(e, 28))
	var out []byte
	for _, c := range w.chainOf(first) {
		if int64(len(out)) >= size {
			break
		}
		b := read(dev, w.clusterOff(c), int(w.cluster))
		if int64(len(b)) != w.cluster {
			return nil, fmt.Errorf("%s: nicht lesbar", name)
		}
		out = append(out, b...)
	}
	if int64(len(out)) < size {
		return nil, fmt.Errorf("%s: nicht lesbar", name)
	}
	return out[:size], nil
}

func (f *FATWriter) chainOf(c uint32) (chain []uint32) {
	for c >= 2 && c < uint32(len(f.fat)) && len(chain) < len(f.fat) {
		chain = append(chain, c)
		c = f.fat[c]
	}
	return chain
}

// findRoot sucht eine Datei im Hauptordner und liefert die Stelle ihres Eintrags und ihren ersten Cluster.
func (f *FATWriter) findRoot(name string) (pos int64, first uint32, err error) {
	var long [20][]uint16 // Teile des langen Namens nach ihrer Nummer
	reset := func() { long = [20][]uint16{} }
	for _, c := range f.chainOf(f.root) {
		b := read(f.w, f.clusterOff(c), int(f.cluster))
		for o := 0; o+32 <= len(b); o += 32 {
			e := b[o : o+32]
			switch {
			case e[0] == 0:
				return 0, 0, fmt.Errorf("Datei %s nicht gefunden", name)
			case e[0] == 0xE5:
				reset()
			case e[11] == 0x0F:
				if n := int(e[0]&0x3F) - 1; n >= 0 && n < len(long) {
					var u []uint16
					for _, k := range []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30} {
						u = append(u, le16(e, k))
					}
					long[n] = u
				}
			default:
				var u []uint16
				for _, p := range long {
					u = append(u, p...)
				}
				for i, x := range u {
					if x == 0 {
						u = u[:i]
						break
					}
				}
				n := string(utf16.Decode(u))
				if n == "" {
					n = strings.TrimSuffix(strings.TrimSpace(string(e[:8]))+"."+strings.TrimSpace(string(e[8:11])), ".")
				}
				reset()
				if e[11]&0x18 == 0 && strings.EqualFold(n, name) {
					return f.clusterOff(c) + int64(o), uint32(le16(e, 20))<<16 | uint32(le16(e, 26)), nil
				}
			}
		}
	}
	return 0, 0, fmt.Errorf("Datei %s nicht gefunden", name)
}
