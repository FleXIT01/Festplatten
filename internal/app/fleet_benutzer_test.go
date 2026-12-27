package app

import (
	"os"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ui"
)

// mitEingabe stellt text als Tastatureingabe bereit.
func mitEingabe(t *testing.T, text string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(text)
	w.Close()
	old := os.Stdin
	os.Stdin = r
	ui.ResetInput()
	t.Cleanup(func() {
		os.Stdin = old
		ui.ResetInput()
		r.Close()
	})
}

// Die Wege von „fpt fleet benutzer“, die der große Zentralen-Test nicht geht.
func TestFleetBenutzerSperrenUndKennwort(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_KENNWORT", "")
	erwarte := func(out string, teile ...string) {
		t.Helper()
		for _, w := range teile {
			if !strings.Contains(out, w) {
				t.Errorf("ohne %q:\n%s", w, out)
			}
		}
	}
	erwarte(mustOK(t, "fleet", "benutzer", "--dir", dir), "noch keine Benutzer")

	mitEingabe(t, "sehr-geheimes-kw\nanders\n")
	code, out := runFpt(t, "fleet", "benutzer", "Eva", "Maier", "--rolle", "verwaltung", "--dir", dir)
	if code == 0 {
		t.Fatalf("ungleiche Kennwörter angenommen:\n%s", out)
	}
	erwarte(out, "Kennwörter stimmen nicht überein")

	mitEingabe(t, "sehr-geheimes-kw\nsehr-geheimes-kw\n")
	erwarte(mustOK(t, "fleet", "benutzer", "Eva", "Maier", "--rolle", "verwaltung", "--dir", dir),
		"Kennwort für Eva Maier: ", "Kennwort wiederholen: ", `Benutzer "Eva Maier" angelegt`)

	t.Setenv("FPT_KENNWORT", "sehr-geheimes-kw")
	mustOK(t, "fleet", "benutzer", "Tom", "--rolle", "techniker", "--kunde", "Kunde A", "--dir", dir)
	erwarte(mustOK(t, "fleet", "benutzer", "Tom", "--sperren", "--dir", dir), `Benutzer "Tom" geändert`)
	erwarte(mustOK(t, "fleet", "benutzer", "--dir", dir), "gesperrt", "Kunde A")
	mustOK(t, "fleet", "benutzer", "Tom", "--entsperren", "--alle-kunden", "--dir", dir)
	out = mustOK(t, "fleet", "benutzer", "--dir", dir)
	if strings.Contains(out, "gesperrt") || strings.Contains(out, "Kunde A") {
		t.Errorf("Sperre oder Kunde noch da:\n%s", out)
	}
	if code, out = runFpt(t, "fleet", "benutzer", "niemand", "--entfernen", "--dir", dir); code == 0 {
		t.Errorf("unbekannten Benutzer entfernt:\n%s", out)
	}
}
