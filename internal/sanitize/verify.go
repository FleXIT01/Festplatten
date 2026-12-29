package sanitize

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"math"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/wipe"
)

// CoverageConfidence liefert die obere Schranke f des unerkannt gebliebenen
// Anteils eines Datenträgers, wenn n zufällige, gleichverteilte Stichproben
// gezogen wurden und keine davon noch Daten trug. Grundlage ist die
// Wahrscheinlichkeit, bei n unabhängigen Stichproben einen Anteil f komplett zu
// verfehlen: (1−f)^n. Setzt man das gleich (1−conf), ergibt sich
// f = 1 − (1−conf)^(1/n). Beispiel: 500 Stichproben, 0 Funde → zu 99 % sicher,
// dass höchstens ~0,9 % des Datenträgers noch Daten trägt.
func CoverageConfidence(n int, conf float64) float64 {
	if n <= 0 {
		return 1
	}
	if conf <= 0 {
		return 0
	}
	if conf >= 1 {
		conf = 0.999999
	}
	return 1 - math.Pow(1-conf, 1/float64(n))
}

// Probe hält Fingerabdrücke zufälliger Blöcke vor einer Hardware-Löschung. Nach
// der Löschung darf kein Block mit echtem Inhalt mehr unverändert sein – sonst
// hat die Firmware Erfolg gemeldet, ohne zu löschen („lügende Firmware“).
type Probe struct {
	Offsets []int64
	Sums    [][32]byte
	Markers int    // davon selbst geschriebene Marker
	Note    string // Einschränkung (z. B. Marker nicht sicher geschrieben)
}

const probeBlock = 4096

// TakeProbe liest n zufällige Blöcke (nicht vorhersagbar, crypto/rand). Blöcke,
// die nur aus einem einzigen Bytewert bestehen (z. B. leer), werden übersprungen,
// weil sie nach einer Löschung zufällig gleich aussehen können.
func TakeProbe(d disk.Device, n int) *Probe {
	p := &Probe{}
	blocks := d.Size() / probeBlock
	if blocks <= 0 {
		return p
	}
	buf := disk.AlignedBuf(probeBlock)
	for tries := 0; len(p.Offsets) < n && tries < n*4; tries++ {
		off := wipe.RandIndex(blocks) * probeBlock
		if _, err := d.ReadAt(buf, off); err != nil || uniform(buf) {
			continue
		}
		p.Offsets = append(p.Offsets, off)
		p.Sums = append(p.Sums, sha256.Sum256(buf))
	}
	return p
}

func uniform(b []byte) bool {
	for _, c := range b {
		if c != b[0] {
			return false
		}
	}
	return true
}

// AddMarkers schreibt n Blöcke mit Zufallsinhalt an zufällige Stellen und nimmt sie in die
// Kontrolle auf. So lässt sich die Löschung auch auf leeren Laufwerken nachweisen: Nach einer
// echten Firmware-Löschung darf kein Marker mehr lesbar sein.
func (p *Probe) AddMarkers(d disk.Device, n int) int {
	blocks := d.Size() / probeBlock
	if blocks <= 0 {
		return 0
	}
	buf := disk.AlignedBuf(probeBlock)
	added := 0
	used := map[int64]bool{}
	for _, o := range p.Offsets {
		used[o] = true
	}
	for tries := 0; added < n && tries < n*4; tries++ {
		off := wipe.RandIndex(blocks) * probeBlock
		if used[off] {
			continue
		}
		if _, err := rand.Read(buf); err != nil {
			break
		}
		if _, err := d.WriteAt(buf, off); err != nil {
			continue
		}
		used[off] = true
		p.Offsets = append(p.Offsets, off)
		p.Sums = append(p.Sums, sha256.Sum256(buf))
		added++
	}
	if err := d.Sync(); err != nil {
		p.Note = "Marker nicht sicher geschrieben (Sync: " + err.Error() + ")"
	} else if err := disk.FlushCache(d); err != nil {
		p.Note = "Cache nach dem Setzen der Marker nicht geleert (" + err.Error() + ")"
	}
	p.Markers += added
	return added
}

// Unchanged zählt, wie viele der Stichproben nach der Löschung noch denselben Inhalt haben.
func (p *Probe) Unchanged(d disk.Device) (unchanged, checked int) {
	buf := disk.AlignedBuf(probeBlock)
	for i, off := range p.Offsets {
		if _, err := d.ReadAt(buf, off); err != nil {
			continue
		}
		checked++
		if sha256.Sum256(buf) == p.Sums[i] {
			unchanged++
		}
	}
	return
}

// RunVerified führt Run aus und prüft danach die Stichproben. Meldet die Firmware
// Erfolg, obwohl Daten unverändert sind, wird das Ergebnis auf FEHLGESCHLAGEN gesetzt.
func RunVerified(d disk.Device, c *Caps, method, password string, owPasses int) *Result {
	if _, err := Usable(c, method); err != nil || CheckWholeDrive(d) != nil {
		return Run(d, c, method, password, owPasses) // lehnt ab, bevor Marker geschrieben werden
	}
	probe := TakeProbe(d, 256)
	probe.AddMarkers(d, 64)
	r := Run(d, c, method, password, owPasses)
	r.Markers = probe.Markers
	if !r.Success {
		return r
	}
	if err := disk.FlushCache(d); err != nil {
		r.Log = append(r.Log, "Cache vor der Kontrolle nicht geleert ("+err.Error()+") – Kontrolle eingeschränkt")
	}
	if probe.Note != "" {
		r.Log = append(r.Log, probe.Note+" – Kontrolle eingeschränkt")
	}
	unchanged, checked := probe.Unchanged(d)
	r.Checked, r.Unchanged = checked, unchanged
	switch {
	case len(probe.Offsets) == 0:
		r.Log = append(r.Log, "Fingerabdruck-Kontrolle: keine Stichproben möglich")
	case checked == 0:
		r.Log = append(r.Log, fmt.Sprintf("Fingerabdruck-Kontrolle: Von %d Stichproben ließ sich nach der Löschung keine lesen – die Löschung ist nicht nachgewiesen", len(probe.Offsets)))
	case unchanged > 0:
		r.Success = false
		r.Error = fmt.Sprintf("Firmware meldete Erfolg, aber %d von %d Stichproben sind unverändert – Daten wurden NICHT gelöscht", unchanged, checked)
		r.Log = append(r.Log, "FEHLER: "+r.Error)
	default:
		r.Log = append(r.Log, fmt.Sprintf("Fingerabdruck-Kontrolle: alle %d Stichproben verändert (davon %d vorher geschriebene Marker)", checked, probe.Markers))
	}
	return r
}
