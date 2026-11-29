// Package qr erzeugt QR-Codes (ISO/IEC 18004) im Byte-Modus mit Fehlerkorrektur M,
// Versionen 1–10 (bis 213 Bytes) – genug für Etiketten und Adressen. Ohne Fremdbibliotheken.
package qr

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
)

// Code ist ein fertiger QR-Code: Size×Size Module, true = dunkel.
type Code struct {
	Size    int
	Version int
	mod     [][]bool
}

// Black meldet, ob das Modul (x, y) dunkel ist.
func (c *Code) Black(x, y int) bool { return c.mod[y][x] }

// Blockstruktur für Fehlerkorrekturstufe M: EC-Bytes je Block, Blöcke Gruppe 1/2, Datenbytes je Block.
var blocksM = [11]struct{ ec, b1, d1, b2, d2 int }{
	{}, {10, 1, 16, 0, 0}, {16, 1, 28, 0, 0}, {26, 1, 44, 0, 0}, {18, 2, 32, 0, 0}, {24, 2, 43, 0, 0},
	{16, 4, 27, 0, 0}, {18, 4, 31, 0, 0}, {22, 2, 38, 2, 39}, {22, 3, 36, 2, 37}, {26, 4, 43, 1, 44},
}

var alignPos = [11][]int{{}, {}, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}}

// Encode erzeugt den kleinstmöglichen QR-Code für data.
func Encode(data string) (*Code, error) {
	n := len(data)
	eci := 0
	for i := 0; i < n; i++ {
		if data[i] >= 0x80 {
			eci = 12 // UTF-8 kennzeichnen (ECI 26), sonst raten Leser z. B. Shift-JIS
			break
		}
	}
	for v := 1; v <= 10; v++ {
		bl := blocksM[v]
		capBytes := bl.b1*bl.d1 + bl.b2*bl.d2
		cc := 8
		if v >= 10 {
			cc = 16
		}
		if eci+4+cc+8*n <= capBytes*8 {
			return build(v, []byte(data), cc, eci > 0), nil
		}
	}
	return nil, errors.New("Text zu lang für einen QR-Code (höchstens 213 Bytes)")
}

type bits struct {
	b []byte
	n int
}

func (w *bits) put(v uint, k int) {
	for i := k - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>uint(i)&1 == 1 {
			w.b[len(w.b)-1] |= 0x80 >> uint(w.n%8)
		}
		w.n++
	}
}

func build(v int, data []byte, cc int, utf8 bool) *Code {
	bl := blocksM[v]
	capBytes := bl.b1*bl.d1 + bl.b2*bl.d2
	var w bits
	if utf8 {
		w.put(7, 4)  // ECI-Modus
		w.put(26, 8) // UTF-8
	}
	w.put(4, 4) // Byte-Modus
	w.put(uint(len(data)), cc)
	for _, x := range data {
		w.put(uint(x), 8)
	}
	for i := 0; i < 4 && w.n < capBytes*8; i++ {
		w.put(0, 1)
	}
	for w.n%8 != 0 {
		w.put(0, 1)
	}
	for pad := byte(0xEC); len(w.b) < capBytes; pad ^= 0xEC ^ 0x11 {
		w.b = append(w.b, pad)
	}
	// Blöcke, Fehlerkorrektur, Verschachtelung
	var dataBlocks, ecBlocks [][]byte
	off := 0
	for i := 0; i < bl.b1+bl.b2; i++ {
		l := bl.d1
		if i >= bl.b1 {
			l = bl.d2
		}
		d := w.b[off : off+l]
		off += l
		dataBlocks = append(dataBlocks, d)
		ecBlocks = append(ecBlocks, rsEncode(d, bl.ec))
	}
	var final []byte
	maxD := bl.d1
	if bl.d2 > maxD {
		maxD = bl.d2
	}
	for i := 0; i < maxD; i++ {
		for _, d := range dataBlocks {
			if i < len(d) {
				final = append(final, d[i])
			}
		}
	}
	for i := 0; i < bl.ec; i++ {
		for _, e := range ecBlocks {
			final = append(final, e[i])
		}
	}
	size := 17 + 4*v
	best, bestPen := (*Code)(nil), -1
	for mask := 0; mask < 8; mask++ {
		c := place(v, size, final, mask)
		if p := penalty(c); bestPen < 0 || p < bestPen {
			best, bestPen = c, p
		}
	}
	return best
}

// ---------- Reed-Solomon über GF(256), Polynom 0x11D ----------

var gfExp, gfLog [512]int

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = x
		gfLog[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b int) int {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[gfLog[a]+gfLog[b]]
}

func rsEncode(data []byte, n int) []byte {
	gen := []int{1}
	for i := 0; i < n; i++ { // (x - α^i)
		ng := make([]int, len(gen)+1)
		for j, g := range gen {
			ng[j] ^= g
			ng[j+1] ^= gfMul(g, gfExp[i])
		}
		gen = ng
	}
	rem := make([]int, n)
	for _, d := range data {
		f := int(d) ^ rem[0]
		copy(rem, rem[1:])
		rem[n-1] = 0
		for j := 0; j < n; j++ {
			rem[j] ^= gfMul(gen[j+1], f)
		}
	}
	out := make([]byte, n)
	for i, r := range rem {
		out[i] = byte(r)
	}
	return out
}

// ---------- Anordnung ----------

func place(v, size int, data []byte, mask int) *Code {
	m := make([][]bool, size)
	fn := make([][]bool, size) // Funktionsmodule (nicht maskiert, nicht für Daten)
	for i := range m {
		m[i] = make([]bool, size)
		fn[i] = make([]bool, size)
	}
	set := func(x, y int, b bool) { m[y][x] = b; fn[y][x] = true }
	finder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := cx+dx, cy+dy
				if x < 0 || y < 0 || x >= size || y >= size {
					continue
				}
				d := max(abs(dx), abs(dy))
				set(x, y, d != 2 && d != 4)
			}
		}
	}
	finder(3, 3)
	finder(size-4, 3)
	finder(3, size-4)
	for i := 8; i < size-8; i++ {
		set(i, 6, i%2 == 0)
		set(6, i, i%2 == 0)
	}
	ap := alignPos[v]
	for _, ay := range ap {
		for _, ax := range ap {
			if (ax == 6 && ay == 6) || (ax == 6 && ay == ap[len(ap)-1]) || (ay == 6 && ax == ap[len(ap)-1]) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					set(ax+dx, ay+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	// Platz für Format- und Versionsinformation reservieren
	for i := 0; i < 9; i++ {
		fn[8][i], fn[i][8] = true, true
	}
	for i := 0; i < 8; i++ {
		fn[8][size-1-i], fn[size-1-i][8] = true, true
	}
	set(8, size-8, true) // dunkles Modul
	if v >= 7 {
		for i := 0; i < 6; i++ {
			for j := 0; j < 3; j++ {
				fn[i][size-11+j], fn[size-11+j][i] = true, true
			}
		}
	}
	// Daten im Zickzack
	bit := 0
	total := len(data) * 8
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				upward := ((right + 1) & 2) == 0
				y := vert
				if upward {
					y = size - 1 - vert
				}
				if fn[y][x] {
					continue
				}
				b := false
				if bit < total {
					b = data[bit/8]>>(7-uint(bit%8))&1 == 1
					bit++
				}
				if maskBit(mask, x, y) {
					b = !b
				}
				m[y][x] = b
			}
		}
	}
	c := &Code{Size: size, Version: v, mod: m}
	drawFormat(c, mask)
	if v >= 7 {
		drawVersion(c)
	}
	return c
}

func maskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	default:
		return ((x+y)%2+x*y%3)%2 == 0
	}
}

func bch(v, poly, deg int) int {
	r := v << uint(deg)
	pd := 0
	for p := poly; p > 0; p >>= 1 {
		pd++
	}
	for i := 31; i >= deg; i-- {
		if r>>uint(i)&1 == 1 && i-(pd-1) >= 0 {
			r ^= poly << uint(i-(pd-1))
		}
	}
	return v<<uint(deg) | r
}

func drawFormat(c *Code, mask int) {
	f := bch(0<<3|mask, 0x537, 10) ^ 0x5412 // Stufe M = 00
	s := c.Size
	bit := func(i int) bool { return f>>uint(i)&1 == 1 }
	for i := 0; i <= 5; i++ {
		c.mod[i][8] = bit(i)
	}
	c.mod[7][8] = bit(6)
	c.mod[8][8] = bit(7)
	c.mod[8][7] = bit(8)
	for i := 9; i < 15; i++ {
		c.mod[8][14-i] = bit(i)
	}
	for i := 0; i < 8; i++ {
		c.mod[8][s-1-i] = bit(i)
	}
	for i := 8; i < 15; i++ {
		c.mod[s-15+i][8] = bit(i)
	}
	c.mod[s-8][8] = true
}

func drawVersion(c *Code) {
	v := bch(c.Version, 0x1F25, 12)
	s := c.Size
	for i := 0; i < 18; i++ {
		b := v>>uint(i)&1 == 1
		a, bb := i/3, s-11+i%3
		c.mod[a][bb] = b
		c.mod[bb][a] = b
	}
}

func penalty(c *Code) int {
	s, p := c.Size, 0
	for y := 0; y < s; y++ { // Regel 1: Läufe
		for _, horiz := range []bool{true, false} {
			run, prev := 0, false
			for x := 0; x < s; x++ {
				b := c.mod[y][x]
				if !horiz {
					b = c.mod[x][y]
				}
				if x > 0 && b == prev {
					run++
				} else {
					if run >= 5 {
						p += run - 2
					}
					run = 1
				}
				prev = b
			}
			if run >= 5 {
				p += run - 2
			}
		}
	}
	for y := 0; y < s-1; y++ { // Regel 2: 2×2-Blöcke
		for x := 0; x < s-1; x++ {
			b := c.mod[y][x]
			if b == c.mod[y][x+1] && b == c.mod[y+1][x] && b == c.mod[y+1][x+1] {
				p += 3
			}
		}
	}
	pat := []bool{true, false, true, true, true, false, true, false, false, false, false}
	for y := 0; y < s; y++ { // Regel 3: Finder-ähnliche Muster
		for x := 0; x+11 <= s; x++ {
			for _, horiz := range []bool{true, false} {
				m1, m2 := true, true
				for k := 0; k < 11; k++ {
					b := c.mod[y][x+k]
					if !horiz {
						b = c.mod[x+k][y]
					}
					if b != pat[k] {
						m1 = false
					}
					if b != pat[10-k] {
						m2 = false
					}
				}
				if m1 {
					p += 40
				}
				if m2 {
					p += 40
				}
			}
		}
	}
	dark := 0 // Regel 4: Anteil dunkler Module
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			if c.mod[y][x] {
				dark++
			}
		}
	}
	pct := dark * 100 / (s * s)
	p += abs(pct-50) / 5 * 10
	return p
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// SVG liefert den Code als SVG (Ruhezone 4 Module, Kantenlänge px).
func (c *Code) SVG(px int) string {
	n := c.Size + 8
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n, px, px, n, n)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.mod[y][x] {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+4, y+4)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

// Image liefert den Code als Bild (scale Pixel je Modul, Ruhezone 4 Module).
func (c *Code) Image(scale int) image.Image {
	n := (c.Size + 8) * scale
	img := image.NewGray(image.Rect(0, 0, n, n))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.mod[y][x] {
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						img.SetGray((x+4)*scale+dx, (y+4)*scale+dy, color.Gray{})
					}
				}
			}
		}
	}
	return img
}

// Terminal liefert den Code für die Textkonsole (zwei Modulzeilen je Zeichen, ▀▄█).
func (c *Code) Terminal() string {
	var b strings.Builder
	at := func(x, y int) bool { return x >= 0 && y >= 0 && x < c.Size && y < c.Size && c.mod[y][x] }
	for y := -2; y < c.Size+2; y += 2 {
		for x := -2; x < c.Size+2; x++ {
			top, bot := at(x, y), at(x, y+1)
			// hell auf dunklem Terminal: Module invertiert als Leerzeichen, Hintergrund als Block
			switch {
			case !top && !bot:
				b.WriteString("█")
			case top && !bot:
				b.WriteString("▄")
			case !top && bot:
				b.WriteString("▀")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}
