package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/sanitize"
)

// Ein Stick, der den Befehl ablehnt, ist kein Fehler (Issue #21). „Erfolg gemeldet, Daten noch da“ ist immer einer.
func TestEraseFailure(t *testing.T) {
	for _, c := range []struct {
		name       string
		unverified bool
		r          sanitize.Result
		want       string
	}{
		{"Stick lehnt ab", true, sanitize.Result{Refused: true}, "NICHT UNTERSTÜTZT"},
		{"Verfahren war bestätigt", false, sanitize.Result{Refused: true}, "FEHLER"},
		{"lügende Firmware", true, sanitize.Result{Checked: 256, Unchanged: 256}, "FEHLER"},
		{"Verbindung abgerissen", true, sanitize.Result{Error: "Übertragungsfehler"}, "FEHLER"},
	} {
		if got, _ := eraseFailure(c.unverified, &c.r); got != c.want {
			t.Errorf("%s: %s, erwartet %s", c.name, got, c.want)
		}
	}
}

// Issue #14: fpt decrypt in einen Ordner, den es noch nicht gibt.
func TestDecryptCreatesFolder(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "geheim.luks")
	t.Setenv("FPT_KEY", "Geheim-123!")
	mustOK(t, "encrypt", img, "--size", "32M", "--yes")
	out := filepath.Join(dir, "neu", "tief", "klar.img")
	mustOK(t, "decrypt", img, out)
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("Ziel fehlt: %v", err)
	}
}
