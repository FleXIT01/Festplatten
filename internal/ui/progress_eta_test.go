package ui

import (
	"math"
	"testing"
	"time"
)

// TestETARealistic spielt einstündige Läufe mit wechselnder Geschwindigkeit durch und vergleicht
// die angezeigte Restzeit mit der tatsächlichen.
func TestETARealistic(t *testing.T) {
	defer func(c func() time.Time) { clock = c }(clock)
	defer func(q bool) { Quiet = q }(Quiet)
	Quiet = true
	const total = 64e9
	for _, sc := range []struct {
		name  string
		speed func(frac float64) float64 // Bytes/s an dieser Stelle
		maxAt map[float64]float64        // höchste zulässige Abweichung je Fortschritt
	}{
		{"gleichmäßig", func(float64) float64 { return 20e6 },
			map[float64]float64{0.1: 0.02, 0.5: 0.02, 0.9: 0.02}},
		// Dateien vorne: Herausschreiben + Prüfen bremst, dahinter leer
		{"Dateien im ersten Viertel", func(f float64) float64 {
			if f < 0.25 {
				return 8e6
			}
			return 25e6
		}, map[float64]float64{0.3: 1.2, 0.5: 0.05, 0.75: 0.02, 0.9: 0.02}},
		// Festplatte: außen doppelt so schnell wie innen
		{"Festplatte 2:1", func(f float64) float64 { return 150e6 * (1 - f/2) },
			map[float64]float64{0.1: 0.30, 0.5: 0.25, 0.9: 0.15}},
	} {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		clock = func() time.Time { return now }
		p := NewProgress("x", total)
		var ts []time.Duration        // Zeitpunkt je Prozent
		var etas, avg []time.Duration // neu bzw. früher (Durchschnitt seit Beginn)
		var done float64
		const step = time.Second
		for done < total {
			done += sc.speed(done/total) * step.Seconds()
			now = now.Add(step)
			if done > total {
				done = total
			}
			p.Set(int64(done))
			if pct := int(done * 100 / total); pct >= len(ts) {
				_, _, _, _, eta, _ := p.Snapshot()
				for len(ts) <= pct {
					ts = append(ts, now.Sub(p.start))
					etas = append(etas, eta)
					el := now.Sub(p.start).Seconds()
					avg = append(avg, time.Duration((total-done)/(done/el))*time.Second)
				}
			}
		}
		end := now.Sub(p.start)
		for q, lim := range sc.maxAt {
			i := int(q * 100)
			real := (end - ts[i]).Seconds()
			dev := etas[i].Seconds()/real - 1
			old := avg[i].Seconds()/real - 1
			t.Logf("%s bei %2.0f%%: Restzeit %v, tatsächlich %v (%+.0f%%, früher %+.0f%%)", sc.name, q*100, etas[i], time.Duration(real)*time.Second, dev*100, old*100)
			if math.Abs(dev) > lim {
				t.Errorf("%s bei %.0f%%: Abweichung %+.0f%% (zulässig ±%.0f%%)", sc.name, q*100, dev*100, lim*100)
			}
			if math.Abs(dev) > math.Abs(old)+0.01 {
				t.Errorf("%s bei %.0f%%: schlechter als der Durchschnitt (%+.0f%% statt %+.0f%%)", sc.name, q*100, dev*100, old*100)
			}
		}
	}
}
