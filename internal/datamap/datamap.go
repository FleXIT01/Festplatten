// Package datamap erstellt eine Karte eines Datenträgers nach Art der Daten: Nullen, gelöschter Flash
// (FF), Muster, Text, Binärdaten, komprimierte und zufällige (verschlüsselte) Daten. Grundlage sind
// Shannon-Entropie und der χ²-Test der Bytehäufigkeiten je 64-KiB-Block – ohne Dateisystem, auch auf
// formatierten, gelöschten oder verschlüsselten Datenträgern.
package datamap

import (
	"errors"
	"io"
	"math"
	"sort"
	"unicode/utf8"
)

// Block ist die Größe eines ausgewerteten Blocks. Bei 64 KiB trennt der χ²-Test komprimierte von
// zufälligen Daten zuverlässig (je Byte-Wert 256 Erwartungstreffer); bei kleineren Blöcken nicht mehr.
const Block = 64 << 10

// Class ist die Art der Daten eines Blocks.
type Class uint8

const (
	Unreadable Class = iota // Lesefehler
	Zero                    // nur Nullbytes
	FF                      // nur 0xFF (gelöschter Flash-Speicher)
	Sparse                  // fast leer oder gleichförmiges Muster
	Text                    // Text (ASCII, UTF-8, UTF-16)
	Binary                  // Programme, Datenbanken, Verwaltungsdaten, unkomprimierte Bilder/Töne
	Compressed              // ZIP, Office, JPEG, Video, gzip, zstd …
	Random                  // zufällig: verschlüsselt oder sehr stark komprimiert (xz, 7z)
	NumClasses
)

// Name ist die deutsche Bezeichnung (Ausgabe, CSV, Karte).
func (c Class) Name() string {
	return [...]string{"nicht lesbar", "Nullen", "FF (gelöschter Flash)", "fast leer/Muster", "Text",
		"Binärdaten", "komprimiert", "zufällig/verschlüsselt"}[c]
}

// Key ist der feste Bezeichner für maschinenlesbare Ausgaben (JSON).
func (c Class) Key() string {
	return [...]string{"unreadable", "zero", "ff", "sparse", "text", "binary", "compressed", "random"}[c]
}

// Color ist die Farbe auf der Karte (RGB).
func (c Class) Color() [3]uint8 {
	return [...][3]uint8{{214, 39, 40}, {238, 238, 238}, {190, 190, 190}, {158, 218, 229}, {44, 160, 44},
		{31, 119, 180}, {255, 127, 14}, {123, 50, 148}}[c]
}

// Hint erklärt, was die Art für eine Rettung bedeutet.
func (c Class) Hint() string {
	return [...]string{
		"Sektoren nicht lesbar – zuerst mit fpt rescue sichern",
		"leer oder mit Nullen gelöscht – hier ist nichts mehr",
		"gelöschter Flash-Speicher (SSD/Stick nach TRIM oder Löschung) – hier ist nichts mehr",
		"fast leer, Füllmuster oder Verwaltungsdaten mit wenig Inhalt",
		"Texte, Quelltexte, Protokolle, HTML/XML – gut per Suche und Carving zu retten",
		"Programme, Datenbanken, Dateisystem-Verwaltung, unkomprimierte Bilder und Töne",
		"Fotos, Videos, Musik, ZIP/Office, gzip/zstd – Carving lohnt sich",
		"verschlüsselt (BitLocker, VeraCrypt, LUKS, FileVault) oder sehr stark komprimiert (xz, 7z)",
	}[c]
}

// chiRandom ist die Schwelle für „zufällig“: χ² mit 255 Freiheitsgraden, Mittel 255, Streuung 22,6;
// 360 liegt 4,6 Streuungen darüber. Gemessen bei 64 KiB: Zufall und AES höchstens 295,
// gzip/zstd/bzip2 meist deutlich über 360, JPEG um 4800. xz ist von Zufall nicht unterscheidbar.
const chiRandom = 360

// chiPerByte trennt komprimierte (≤ 0,3) von unkomprimierten Daten mit hoher Entropie (Rauschen in
// WAV/BMP: 0,7–0,8), jeweils χ² je Byte.
const chiPerByte = 0.3

// Stats sind die Kennzahlen eines Blocks.
type Stats struct {
	Entropy float64 // Bit je Byte (0–8)
	Chi2    float64 // χ² der Bytehäufigkeiten gegen Gleichverteilung
}

// Classify bestimmt die Art eines Blocks.
func Classify(b []byte) (Class, Stats) {
	var h [256]int
	for _, c := range b {
		h[c]++
	}
	n := len(b)
	if n == 0 {
		return Zero, Stats{}
	}
	if h[0] == n {
		return Zero, Stats{}
	}
	if h[0xFF] == n {
		return FF, Stats{}
	}
	st := stats(&h, n)
	if isText(b, &h) {
		return Text, st
	}
	switch {
	case st.Entropy < 2:
		return Sparse, st
	case st.Entropy >= 7 && n >= 16<<10 && st.Chi2 <= chiRandom:
		return Random, st
	case st.Entropy >= 7 && n >= 16<<10 && st.Chi2/float64(n) <= chiPerByte:
		return Compressed, st
	case st.Entropy >= 7.9 && n < 16<<10:
		return Random, st // zu kurz für den χ²-Test: nur nach Entropie
	}
	return Binary, st
}

func stats(h *[256]int, n int) Stats {
	e, chi, exp := 0.0, 0.0, float64(n)/256
	for _, c := range h {
		if c > 0 {
			p := float64(c) / float64(n)
			e -= p * math.Log2(p)
		}
		d := float64(c) - exp
		chi += d * d / exp
	}
	return Stats{Entropy: e, Chi2: chi}
}

// isText erkennt Text: mindestens 90 % druckbare Zeichen (ASCII, gültiges UTF-8) im Teil vor den
// abschließenden Nullen (Dateiende im Cluster) oder UTF-16LE (Windows).
func isText(b []byte, h *[256]int) bool {
	end := len(b)
	for end > 0 && b[end-1] == 0 {
		end--
	}
	if end < 64 {
		return false
	}
	t := b[:end]
	print := 0
	for c := 0x20; c < 0x7F; c++ {
		print += h[c]
	}
	print += h['\n'] + h['\r'] + h['\t']
	hi := 0
	for c := 0x80; c < 0x100; c++ {
		hi += h[c]
	}
	if hi > 0 && hi*4 < end { // UTF-8 nur, wenn gültig (Anfang/Ende des Blocks dürfen angeschnitten sein)
		s, e := 0, len(t)
		for i := 0; i < 3 && s < e && !utf8.RuneStart(t[s]); i++ {
			s++
		}
		for i := 0; i < 3 && e > s && !utf8.Valid(t[s:e]); i++ {
			e--
		}
		if utf8.Valid(t[s:e]) {
			print += hi
		}
	}
	if print*10 >= end*9 {
		return true
	}
	// UTF-16LE: jedes zweite Byte 0, dazwischen druckbar
	u := 0
	for i := 0; i+1 < end; i += 2 {
		c := t[i]
		if t[i+1] == 0 && (c >= 0x20 && c < 0x7F || c == '\n' || c == '\r' || c == '\t') {
			u++
		}
	}
	return u*10 >= (end/2)*9
}

// Region ist ein zusammenhängender Bereich gleicher Art.
type Region struct {
	Start, End int64
	Class      Class
}

// Options steuern die Auswertung.
type Options struct {
	Start, End int64 // Bereich (End 0 = bis zum Ende)
	Step       int64 // Abstand der ausgewerteten Blöcke (0 = lückenlos); größer = Stichprobe
	Width      int   // größte Breite der Karte in Bildpunkten (Standard 512; sonst möglichst quadratisch)
	MaxPixels  int   // höchstens so viele Bildpunkte (Standard 512×512)
	// Progress wird nach jedem Block mit der bearbeiteten Strecke aufgerufen; Stop bricht ab.
	Progress func(done int64)
	Stop     func() bool
	// OnRegion erhält jeden abgeschlossenen Bereich (für CSV); Bereiche gleicher Art sind zusammengefasst.
	OnRegion func(Region)
}

// Map ist das Ergebnis.
type Map struct {
	Size       int64 // Größe der Quelle
	Start, End int64
	Step       int64             // Abstand der Blöcke
	Blocks     int64             // ausgewertete Blöcke
	Bytes      [NumClasses]int64 // Anteil je Art (hochgerechnet bei Stichprobe)
	Width      int               // Breite der Karte
	PerPixel   int64             // Blöcke je Bildpunkt
	Pixels     []Class           // je Bildpunkt die häufigste Art
	Mixed      []bool            // Bildpunkt enthält mehrere Arten
	Largest    []Region          // größte Bereiche je Art (absteigend), höchstens 40
	Stopped    bool              // abgebrochen
	counts     [][NumClasses]uint32
	largestMin [NumClasses]int64
}

// Scan wertet r aus.
func Scan(r io.ReaderAt, size int64, o Options) (*Map, error) {
	if o.End <= 0 || o.End > size {
		o.End = size
	}
	if o.Start < 0 || o.Start >= o.End {
		return nil, errors.New("leerer Bereich")
	}
	if o.Step < Block {
		o.Step = Block
	}
	if o.Width <= 0 {
		o.Width = 512
	}
	if o.MaxPixels <= 0 {
		o.MaxPixels = 512 * 512
	}
	m := &Map{Size: size, Start: o.Start, End: o.End, Step: o.Step, Width: o.Width}
	total := (o.End - o.Start + o.Step - 1) / o.Step
	m.PerPixel = (total + int64(o.MaxPixels) - 1) / int64(o.MaxPixels)
	if m.PerPixel < 1 {
		m.PerPixel = 1
	}
	np := (total + m.PerPixel - 1) / m.PerPixel
	if sq := int64(math.Ceil(math.Sqrt(float64(np)))); sq < int64(m.Width) { // möglichst quadratisch
		m.Width = int(sq)
	}
	m.counts = make([][NumClasses]uint32, np)
	buf := make([]byte, Block)
	var cur *Region
	flush := func() {
		if cur == nil {
			return
		}
		m.addLargest(*cur)
		if o.OnRegion != nil {
			o.OnRegion(*cur)
		}
	}
	for i := int64(0); i < total; i++ {
		if o.Stop != nil && o.Stop() {
			m.Stopped = true
			break
		}
		at := o.Start + i*o.Step
		n := int64(Block)
		if at+n > o.End {
			n = o.End - at
		}
		b := buf[:n]
		var cl Class
		if _, err := r.ReadAt(b, at); err != nil && !(errors.Is(err, io.EOF) && at+n >= size) {
			cl = Unreadable
		} else {
			cl, _ = Classify(b)
		}
		span := o.Step // Stichprobe: der Block steht für die ganze Strecke bis zum nächsten
		if at+span > o.End {
			span = o.End - at
		}
		m.Blocks++
		m.Bytes[cl] += span
		m.counts[i/m.PerPixel][cl]++
		if cur != nil && cur.Class == cl && cur.End == at {
			cur.End = at + span
		} else {
			flush()
			cur = &Region{Start: at, End: at + span, Class: cl}
		}
		if o.Progress != nil {
			o.Progress(at + span - o.Start)
		}
	}
	flush()
	m.finish()
	return m, nil
}

// addLargest merkt sich je Art die 8 größten Bereiche.
func (m *Map) addLargest(r Region) {
	const keep = 8
	sz := r.End - r.Start
	if sz <= m.largestMin[r.Class] {
		return
	}
	m.Largest = append(m.Largest, r)
	cnt, min := 0, int64(math.MaxInt64)
	out := m.Largest[:0]
	sort.SliceStable(m.Largest, func(i, j int) bool { return m.Largest[i].End-m.Largest[i].Start > m.Largest[j].End-m.Largest[j].Start })
	for _, x := range m.Largest {
		if x.Class != r.Class {
			out = append(out, x)
			continue
		}
		if cnt < keep {
			out = append(out, x)
			cnt++
			if s := x.End - x.Start; s < min {
				min = s
			}
		}
	}
	m.Largest = out
	if cnt == keep {
		m.largestMin[r.Class] = min
	}
}

func (m *Map) finish() {
	m.Pixels = make([]Class, len(m.counts))
	m.Mixed = make([]bool, len(m.counts))
	for i, c := range m.counts {
		best, kinds := Class(0), 0
		for k := Class(0); k < NumClasses; k++ {
			if c[k] > 0 {
				kinds++
			}
			if c[k] > c[best] {
				best = k
			}
		}
		// Lesefehler immer zeigen, auch wenn sie im Bildpunkt in der Minderheit sind
		if c[Unreadable] > 0 {
			best = Unreadable
		}
		m.Pixels[i] = best
		m.Mixed[i] = kinds > 1
	}
	m.counts = nil
	sort.SliceStable(m.Largest, func(i, j int) bool { return m.Largest[i].End-m.Largest[i].Start > m.Largest[j].End-m.Largest[j].Start })
	if len(m.Largest) > 40 {
		m.Largest = m.Largest[:40]
	}
}

// Scanned ist die ausgewertete (bzw. bei Stichprobe vertretene) Strecke.
func (m *Map) Scanned() int64 {
	var s int64
	for _, b := range m.Bytes {
		s += b
	}
	return s
}

// Offset ist der Anfang des Bereichs, den Bildpunkt i darstellt.
func (m *Map) Offset(i int) int64 { return m.Start + int64(i)*m.PerPixel*m.Step }
