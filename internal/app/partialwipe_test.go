package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Eine Teillöschung (--range / --part) darf NUR den angeforderten Bereich verändern – keine geräteweite
// Firmware-Löschung, kein TRIM über das ganze Laufwerk. Geprüft an allen simulierten Laufwerksarten.
func TestPartialWipeStaysInRange(t *testing.T) {
	releaseSimsAfter(t)
	for _, dev := range []string{"sim:nvme:pr1", "sim:ata:pr2", "sim:ata:hdd:pr3", "sim:ata:stick:pr4"} {
		t.Setenv("FPT_SIM", "1")
		d, _ := openSim(dev)
		before := make([]byte, d.Size())
		if _, err := d.ReadAt(before, 0); err != nil {
			t.Fatal(err)
		}
		start, end := int64(8<<20), int64(12<<20)
		cdir := t.TempDir()
		code, out := runFpt(t, "wipe", dev, "--range", fmt.Sprintf("%d:%d", start, end), "--cert-dir", cdir)
		if code != 0 {
			t.Fatalf("%s: Löschen fehlgeschlagen:\n%s", dev, out)
		}
		after := make([]byte, d.Size())
		if _, err := d.ReadAt(after, 0); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before[:start], after[:start]) || !bytes.Equal(before[end:], after[end:]) {
			t.Fatalf("%s: Daten AUSSERHALB des Bereichs %d–%d verändert – Teillöschung hat mehr gelöscht als verlangt\n%s", dev, start, end, out)
		}
		if bytes.Equal(before[start:end], after[start:end]) {
			t.Fatalf("%s: Bereich selbst nicht gelöscht", dev)
		}
		// Zertifikat muss die Teillöschung ausweisen, nicht „Nutzbereich: ja“
		txts, _ := filepath.Glob(filepath.Join(cdir, "*.txt"))
		if len(txts) == 0 {
			t.Fatalf("%s: kein Zertifikat", dev)
		}
		c, _ := os.ReadFile(txts[0])
		if !strings.Contains(string(c), "NUR Byte") || strings.Contains(string(c), "Purge") {
			t.Fatalf("%s: Zertifikat weist die Teillöschung nicht ehrlich aus:\n%s", dev, c)
		}
	}
	// Geräteweite Optionen sind bei Teillöschung verboten
	for _, extra := range [][]string{{"--quick"}, {"--remove-hpa"}, {"--sanitize-first", "--method", "zero"}} {
		args := append([]string{"wipe", "sim:ata:pr9", "--range", "0:1M"}, extra...)
		if code, out := runFpt(t, args...); code == 0 || !strings.Contains(out, "Teillöschung") {
			t.Fatalf("%v wurde bei Teillöschung angenommen:\n%s", extra, out)
		}
	}
}

// Randfälle aus der Nachprüfung: Ein ausdrücklich verlangter Bereich führt nie zu geräteweiten
// Verfahren – auch nicht, wenn er das ganze Laufwerk umfasst; leere, umgekehrte und zu lange Bereiche
// werden abgelehnt.
func TestPartialWipeRangeEdgeCases(t *testing.T) {
	t.Setenv("FPT_SIM", "1")
	for _, r := range []string{"0:64M", "0:1M", "63M:64M"} {
		code, out := runFpt(t, "wipe", "sim:nvme:edge", "--range", r, "--plan")
		if code != 0 || strings.Contains(out, "Firmware-Löschung „") || !strings.Contains(out, "überschreiben") {
			t.Fatalf("--range %s: Vorschau plant nicht nur Überschreiben:\n%s", r, out)
		}
	}
	for _, r := range []string{"5M:5M", "10M:5M", "0:0", "0:200M", "60M:65M"} {
		if code, out := runFpt(t, "wipe", "sim:nvme:edge", "--range", r, "--plan"); code == 0 {
			t.Fatalf("--range %s angenommen:\n%s", r, out)
		}
	}
}
