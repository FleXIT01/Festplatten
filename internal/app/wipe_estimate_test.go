package app

import (
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/wipe"
)

// Rechnung der Löschdauer mit festem Lesetempo nachgeprüft.
func TestEstimateWipe(t *testing.T) {
	secure, once := wipe.Methods["fpt-secure"], wipe.Methods["nist-random"]
	cases := []struct {
		name string
		p    *wipePlan
		size int64
		rate float64
		want string
	}{
		// 1 TB bei 200 MB/s = 5000 s je Durchgang; 2 × schreiben + 1 × prüfen = 15000 s = 4 h 10 min,
		// vorsichtig (Schreiben 90 % des Lesetempos): 2/0,9 + 1 = 3,22 → 16111 s → 4 h 30 min (auf 5 min)
		{"HDD", &wipePlan{Class: driveKind{ID: "hdd"}, Overwrite: &secure, Verify: wipe.VerifyLast}, 1e12, 200e6, "ca. 4 h 10 min – 4 h 30 min"},
		// 32 GB Stick, 100 MB/s lesen: 1 × schreiben + vollständig prüfen = 640 s; Schreiben 30 %: 1387 s
		{"USB-Stick", &wipePlan{Class: driveKind{ID: "flash"}, Overwrite: &once, Verify: wipe.VerifyAll}, 32e9, 100e6, "ca. 11 min – 24 min"},
		// ATA Enhanced Erase: das Laufwerk nennt 120 min
		{"ATA Erase", &wipePlan{Class: driveKind{ID: "sshd"}, Hardware: "ata-enhanced-erase",
			caps: &sanitize.Caps{Identify: &ata.Identify{Security: ata.Security{EnhancedEraseMin: 120}}}}, 2e12, 150e6, "ca. 1 h – 2 h (laut Laufwerk bis 120 min"},
		// NVMe Krypto-Löschung: Sekunden; der Ersatzweg (einmal schreiben + prüfen) wird gesondert genannt:
		// 1 TB / 2 GB/s = 500 s, Schreiben 60 %: (1/0,6 + 1) · 500 s = 1333 s → 23 min
		{"NVMe", &wipePlan{Class: driveKind{ID: "nvme"}, Hardware: "nvme-sanitize-crypto",
			Fallback: &wipePlan{Class: driveKind{ID: "nvme"}, Overwrite: &once, Verify: wipe.VerifyAll}}, 1e12, 2e9, "bis 1 min (Krypto-Löschung: Sekunden; gemessenes Lesetempo 2.00 GB/s); falls der Ersatzweg nötig wird: bis zu 23 min mehr"},
		// Stichprobe 10 %: 3600 s je Durchgang; (1 + 0,1) · 3600 = 3960 s → 1 h 10 min; (1/0,9 + 0,1) · 3600 = 4360 s → 1 h 15 min
		{"Stichprobe", &wipePlan{Class: driveKind{ID: "hdd"}, Overwrite: &once, Verify: wipe.VerifySample}, 360e9, 100e6, "ca. 1 h 10 min – 1 h 15 min"},
	}
	for _, c := range cases {
		e := estimateWipe(c.p, c.size, c.rate, 10)
		if got := e.text(c.rate); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, erwartet %q", c.name, got, c.want)
		}
	}
	for d, want := range map[time.Duration]string{30 * time.Second: "unter 1 min", 61 * time.Second: "2 min", 59 * time.Minute: "59 min",
		60 * time.Minute: "1 h", 61 * time.Minute: "1 h 5 min", 150 * time.Minute: "2 h 30 min"} {
		if got := roughDuration(d); got != want {
			t.Errorf("%v: %q, erwartet %q", d, got, want)
		}
	}
}

// Die Vorschau (--plan) nennt die geschätzte Dauer je Laufwerk und insgesamt.
func TestWipePlanShowsDuration(t *testing.T) {
	out := mustOK(t, "wipe", "sim:ata:dauer1:hdd", "sim:nvme:dauer2", "--plan")
	if strings.Count(out, "Geschätzte Dauer:") != 2 || !strings.Contains(out, "Geschätzte Gesamtdauer") || !strings.Contains(out, "gemessenes Lesetempo") && !strings.Contains(out, "unter 1 min") {
		t.Fatalf("Vorschau ohne Dauer:\n%s", out)
	}
}
