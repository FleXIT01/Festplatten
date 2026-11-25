// Erzeugt das Programmsymbol (internal/app/web/icon.png, 512×512) – gezeichnet
// aus einfachen Formen mit Kantenglättung, ohne fremde Grafikdateien.
//
// Aufruf: go run ./scripts/mkicon
package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const size = 512

type shape struct {
	in  func(x, y float64) bool
	col func(x, y float64) color.NRGBA
}

func solid(c color.NRGBA) func(x, y float64) color.NRGBA {
	return func(float64, float64) color.NRGBA { return c }
}

func rrect(x0, y0, x1, y1, r float64) func(x, y float64) bool {
	return func(x, y float64) bool {
		if x < x0 || x > x1 || y < y0 || y > y1 {
			return false
		}
		cx := math.Max(x0+r, math.Min(x, x1-r))
		cy := math.Max(y0+r, math.Min(y, y1-r))
		return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
	}
}

func circle(cx, cy, r float64) func(x, y float64) bool {
	return func(x, y float64) bool { return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r }
}

func ring(cx, cy, r0, r1 float64) func(x, y float64) bool {
	return func(x, y float64) bool {
		d := (x-cx)*(x-cx) + (y-cy)*(y-cy)
		return d >= r0*r0 && d <= r1*r1
	}
}

func segment(ax, ay, bx, by, w float64) func(x, y float64) bool {
	return func(x, y float64) bool {
		dx, dy := bx-ax, by-ay
		t := math.Max(0, math.Min(1, ((x-ax)*dx+(y-ay)*dy)/(dx*dx+dy*dy)))
		px, py := ax+t*dx-x, ay+t*dy-y
		return px*px+py*py <= w*w/4
	}
}

func main() {
	hex := func(r, g, b uint8) color.NRGBA { return color.NRGBA{r, g, b, 255} }
	shapes := []shape{
		{rrect(32, 32, 480, 480, 100), func(x, y float64) color.NRGBA { // Hintergrund mit Verlauf
			t := (y - 32) / 448
			mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-t) + float64(b)*t) }
			return hex(mix(0x3b, 0x0a), mix(0x8e, 0x4f), mix(0xf9, 0xb8))
		}},
		{rrect(108, 120, 404, 392, 40), solid(hex(0xf4, 0xf7, 0xfc))}, // Gehäuse
		{circle(256, 236, 92), solid(hex(0xcf, 0xdb, 0xee))},          // Scheibe
		{ring(256, 236, 56, 60), solid(hex(0xb4, 0xc5, 0xe0))},
		{circle(256, 236, 24), solid(hex(0x0a, 0x5f, 0xd0))}, // Nabe
		{segment(360, 150, 292, 246, 16), solid(hex(0x4a, 0x55, 0x63))},
		{circle(360, 150, 20), solid(hex(0x4a, 0x55, 0x63))},
		{circle(292, 246, 11), solid(hex(0x4a, 0x55, 0x63))},
		{rrect(146, 344, 262, 360, 8), solid(hex(0xcf, 0xdb, 0xee))}, // Lüftungsschlitz
		{circle(364, 352, 12), solid(hex(0x2d, 0xa4, 0x4e))},         // Betriebsanzeige
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					fx, fy := float64(x)+(float64(sx)+.5)/ss, float64(y)+(float64(sy)+.5)/ss
					for i := len(shapes) - 1; i >= 0; i-- {
						if shapes[i].in(fx, fy) {
							c := shapes[i].col(fx, fy)
							r, g, b, a = r+float64(c.R), g+float64(c.G), b+float64(c.B), a+1
							break
						}
					}
				}
			}
			if a > 0 {
				img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(255 * a / ss / ss)})
			}
		}
	}
	f, err := os.Create("internal/app/web/icon.png")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(f, img); err != nil {
		panic(err)
	}
}
