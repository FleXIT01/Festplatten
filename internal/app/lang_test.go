package app

import (
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ui"
)

// Alle Befehle, Gruppen, Aufrufzeilen und Optionen haben eine englische Fassung.
func TestEnglishHelpComplete(t *testing.T) {
	ui.SetLang("en")
	defer ui.SetLang("")
	german := func(s string) bool { return strings.ContainsAny(s, "äöüÄÖÜß") || strings.Contains(s, "GERÄT") }
	for _, g := range groupOrder {
		if ui.T(g) == g {
			t.Errorf("Gruppe ohne Übersetzung: %q", g)
		}
	}
	for _, c := range commands {
		if ui.T(c.short) == c.short {
			t.Errorf("%s: Kurzbeschreibung ohne Übersetzung: %q", c.name, c.short)
		}
		if u := ui.T(c.usage); german(u) {
			t.Errorf("%s: Aufruf ohne Übersetzung: %q", c.name, c.usage)
		}
	}
}

// Standard ist Deutsch; --lang en schaltet um, auch für Fehlermeldungen.
func TestLangSwitch(t *testing.T) {
	defer ui.SetLang("")
	t.Setenv("FPT_LANG", "")
	_, out := runFpt(t, "hpa")
	if !strings.Contains(out, "zu wenige Argumente") {
		t.Fatalf("Standard nicht Deutsch: %q", out)
	}
	_, out = runFpt(t, "--lang", "en", "hpa")
	if !strings.Contains(out, "too few arguments") || !strings.Contains(out, "DEVICE") {
		t.Fatalf("Englisch fehlt: %q", out)
	}
}
