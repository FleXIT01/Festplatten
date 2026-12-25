// Package pack komprimiert Datenblöcke als gzip- oder zlib-Strom und spart sich dabei unnütze Arbeit: Leere
// Blöcke werden nur einmal komprimiert, und an Blöcken, die sich nicht verkleinern lassen (Fotos, Videos,
// Verschlüsseltes), wird nicht lange herumgerechnet.
package pack

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"io"
	"math"
)

type resetWriter interface {
	io.WriteCloser
	Reset(io.Writer)
}

// Packer gehört immer nur einem Arbeiter. Die Ergebnisse sind eigenständige Kopien.
type Packer struct {
	gz         bool
	buf        bytes.Buffer
	full, fast resetWriter
	zeros      map[int][]byte
}

// New legt einen Packer an: gz für gzip, sonst zlib. level wie bei gzip (1 schnell – 9 klein, -1 Standard).
func New(gz bool, level int) (*Packer, error) {
	p := &Packer{gz: gz, zeros: map[int][]byte{}}
	var err error
	if p.full, err = p.writer(level); err != nil {
		return nil, err
	}
	if level != flate.BestSpeed && level != flate.NoCompression && level != flate.HuffmanOnly {
		p.fast, err = p.writer(flate.BestSpeed)
	}
	return p, err
}

func (p *Packer) writer(level int) (resetWriter, error) {
	if p.gz {
		return gzip.NewWriterLevel(&p.buf, level)
	}
	return zlib.NewWriterLevel(&p.buf, level)
}

// Pack liefert b komprimiert.
func (p *Packer) Pack(b []byte) []byte {
	zero := isZero(b)
	if z := p.zeros[len(b)]; zero && z != nil {
		return append([]byte(nil), z...)
	}
	z := append([]byte(nil), p.pack(b, zero)...) // pack liefert den Arbeitspuffer
	if zero {
		p.zeros[len(b)] = append([]byte(nil), z...)
	}
	return z
}

func (p *Packer) pack(b []byte, zero bool) []byte {
	if !zero && p.fast != nil && looksRandom(b) {
		if z := p.run(p.fast, b); len(z) >= len(b)-len(b)/32 {
			return z // auch gründlich käme kaum etwas heraus
		}
	}
	return p.run(p.full, b)
}

func (p *Packer) run(w resetWriter, b []byte) []byte {
	p.buf.Reset()
	w.Reset(&p.buf)
	if g, ok := w.(*gzip.Writer); ok {
		g.Extra = memberExtra(0)
	}
	w.Write(b) // bytes.Buffer liefert keine Fehler
	w.Close()
	z := p.buf.Bytes()
	if p.gz {
		copy(z[12:], memberExtra(len(z)))
	}
	return z
}

// Im gzip-Kopf steht die Länge des Teilstroms (Feld „FP“, für andere Programme bedeutungslos). Damit lassen sich
// die Teile einer Datei gleichzeitig entpacken.
func memberExtra(n int) []byte {
	b := []byte{'F', 'P', 4, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(b[4:], uint32(n))
	return b
}

// MemberHeader ist die Zahl der Bytes, die MemberSize braucht.
const MemberHeader = 20

// MemberSize liest aus dem Anfang eines gzip-Teilstroms dessen Länge; ok nur bei Dateien von fpt.
func MemberSize(h []byte) (n int, ok bool) {
	if len(h) < MemberHeader || h[0] != 0x1f || h[1] != 0x8b || h[2] != 8 || h[3] != 4 ||
		!bytes.Equal(h[10:16], []byte{8, 0, 'F', 'P', 4, 0}) {
		return 0, false
	}
	u := binary.LittleEndian.Uint32(h[16:])
	return int(u), u >= MemberHeader+8 && u <= maxMember
}

const maxMember = 64 << 20 // fpt schreibt Teile zu 4 MiB

func isZero(b []byte) bool {
	for len(b) >= 8 {
		if binary.LittleEndian.Uint64(b) != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// looksRandom: Die Bytes sind so gleichmäßig verteilt, dass sich Komprimieren vermutlich nicht lohnt. Geprüft wird
// eine Stichprobe; ob es stimmt, entscheidet danach ein schneller Versuch mit dem ganzen Block.
func looksRandom(b []byte) bool {
	const part = 4096
	if len(b) < part {
		return false
	}
	var h [256]int
	n := 0
	for i := 0; i < 8; i++ { // Anfang bis Ende
		o := (len(b) - part) / 7 * i
		for _, c := range b[o : o+part] {
			h[c]++
		}
		n += part
	}
	e := 0.0
	for _, c := range h {
		if c > 0 {
			f := float64(c) / float64(n)
			e -= f * math.Log2(f)
		}
	}
	return e > 7.8
}
