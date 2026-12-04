package app

import (
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

// Löschdauer vor dem Start schätzen: Das Lesetempo wird an Anfang, Mitte und Ende kurz gemessen (bei
// Festplatten innen deutlich langsamer als außen), Schreiben wird je Laufwerksart eher langsamer
// angenommen (SSDs nach dem Schreibpuffer, USB-Sticks schreiben oft nur ein Drittel so schnell, wie sie
// lesen). Firmware-Löschungen: die Zeitangabe des Laufwerks (ATA Secure Erase) bzw. Erfahrungswerte.

// measureReadRate liest an drei Stellen je bis zu 16 MiB (höchstens etwa 0,6 s je Stelle) und liefert
// Byte pro Sekunde; 0 = nicht messbar.
func measureReadRate(d disk.Device, start, end int64) float64 {
	if end-start < 1<<20 {
		return 0
	}
	buf := disk.AlignedBuf(4 << 20)
	var n int64
	var took time.Duration
	for _, frac := range []float64{0, 0.5, 1} {
		off := start + int64(float64(end-start-16<<20)*frac)
		if off < start {
			off = start
		}
		off -= off % 4096
		t0 := time.Now()
		for k := 0; k < 4 && off < end; k++ {
			b := buf
			if rest := end - off; rest < int64(len(b)) {
				b = b[:rest-rest%512]
			}
			if len(b) == 0 {
				break
			}
			m, err := d.ReadAt(b, off)
			n += int64(m)
			off += int64(m)
			if err != nil || time.Since(t0) > 600*time.Millisecond {
				break
			}
		}
		took += time.Since(t0)
	}
	if n == 0 || took <= 0 {
		return 0
	}
	return float64(n) / took.Seconds()
}

// writeFactor: Schreibtempo im Verhältnis zum gemessenen Lesetempo (vorsichtige Annahme).
func writeFactor(kind string) float64 {
	switch kind {
	case "flash", "usb-unknown":
		return 0.3
	case "ssd", "nvme", "usb-ssd":
		return 0.6
	}
	return 0.9
}

// wipeEstimate ist die Schätzung für ein Laufwerk.
type wipeEstimate struct {
	Min, Max time.Duration // Spanne: Schreiben so schnell wie Lesen … vorsichtige Annahme
	Steps    []string      // Bestandteile, lesbar
	Fallback time.Duration // zusätzlich, falls der Ersatzweg nötig wird (0 = keiner)
}

// hwEraseTime schätzt eine Firmware-Löschung.
func hwEraseTime(p *wipePlan, size int64, rate float64) (lo, hi time.Duration, how string) {
	id := p.Hardware
	switch {
	case strings.Contains(id, "crypto"):
		return 2 * time.Second, time.Minute, "Krypto-Löschung: Sekunden"
	case id == "ata-enhanced-erase" || id == "ata-secure-erase":
		if c := p.caps; c != nil && c.Identify != nil {
			m := c.Identify.Security.NormalEraseMin
			if id == "ata-enhanced-erase" {
				m = c.Identify.Security.EnhancedEraseMin
			}
			if m > 0 {
				d := time.Duration(m) * time.Minute
				return d / 2, d, ui.Tf("laut Laufwerk bis %d min", m)
			}
		}
	case strings.Contains(id, "block") || id == "nvme-format-erase":
		return 10 * time.Second, 5 * time.Minute, "Blocklöschung: meist unter 5 min"
	}
	if rate > 0 { // Überschreiben durch die Firmware: etwa ein Schreibdurchgang
		w := time.Duration(float64(size) / rate * float64(time.Second))
		return w, time.Duration(float64(w) / writeFactor(p.Class.ID)), "Firmware überschreibt einmal"
	}
	return 0, 0, ""
}

// overwriteTime: Durchgänge schreiben plus Prüfen.
func overwriteTime(p *wipePlan, size int64, rate float64, samplePct float64) (lo, hi time.Duration, how string) {
	if p.Overwrite == nil || rate <= 0 {
		return 0, 0, ""
	}
	passes := len(p.Overwrite.Passes)
	reads := 0.0
	switch p.Verify {
	case wipe.VerifyAll:
		reads = float64(passes)
	case wipe.VerifyLast, "":
		reads = 1
	case wipe.VerifySample:
		reads = samplePct / 100
	}
	sec := float64(size) / rate
	lo = time.Duration((float64(passes) + reads) * sec * float64(time.Second))
	hi = time.Duration((float64(passes)/writeFactor(p.Class.ID) + reads) * sec * float64(time.Second))
	how = ui.Tf("%d × schreiben", passes)
	if reads > 0 {
		how += " + " + ui.T("prüfen")
	}
	return lo, hi, how
}

// estimateWipe schätzt die Dauer eines Plans für size Byte bei gemessenem Lesetempo rate (Byte/s).
func estimateWipe(p *wipePlan, size int64, rate float64, samplePct float64) wipeEstimate {
	var e wipeEstimate
	if p.Hardware != "" {
		lo, hi, how := hwEraseTime(p, size, rate)
		e.Min, e.Max = e.Min+lo, e.Max+hi
		if how != "" {
			e.Steps = append(e.Steps, ui.T(how))
		}
	}
	lo, hi, how := overwriteTime(p, size, rate, samplePct)
	e.Min, e.Max = e.Min+lo, e.Max+hi
	if how != "" {
		e.Steps = append(e.Steps, how)
	}
	if p.Fallback != nil {
		_, fhi, _ := overwriteTime(p.Fallback, size, rate, samplePct)
		e.Fallback = fhi
	}
	return e
}

// roughDuration rundet für die Anzeige: unter einer Minute, Minuten, ab einer Stunde auf 5 Minuten.
func roughDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return ui.T("unter 1 min")
	case d < time.Hour:
		return ui.Tf("%d min", int((d+time.Minute-1)/time.Minute))
	}
	m := int((d + 5*time.Minute - 1) / (5 * time.Minute) * 5)
	if m%60 == 0 {
		return ui.Tf("%d h", m/60)
	}
	return ui.Tf("%d h %d min", m/60, m%60)
}

func (e wipeEstimate) text(rate float64) string {
	if e.Max <= 0 {
		return ""
	}
	s := ui.Tf("ca. %s (%s; gemessenes Lesetempo %s/s)", durationSpan(e.Min, e.Max), strings.Join(e.Steps, ", "), ui.SI(int64(rate)))
	if e.Min < time.Minute { // „bis 3 min“ – ohne „ca.“
		s = ui.Tf("%s (%s; gemessenes Lesetempo %s/s)", durationSpan(e.Min, e.Max), strings.Join(e.Steps, ", "), ui.SI(int64(rate)))
	}
	if e.Max < time.Minute {
		s = ui.Tf("unter 1 min (%s)", strings.Join(e.Steps, ", "))
	}
	if e.Fallback >= time.Minute {
		s += "; " + ui.Tf("falls der Ersatzweg nötig wird: bis zu %s mehr", roughDuration(e.Fallback))
	}
	return s
}

// durationSpan: „2 h 10 min – 2 h 40 min“ oder nur ein Wert, wenn beide gleich gerundet sind.
func durationSpan(lo, hi time.Duration) string {
	a, b := roughDuration(lo), roughDuration(hi)
	if a == b {
		return a
	}
	if lo < time.Minute {
		return ui.Tf("bis %s", b)
	}
	return a + " – " + b
}
