package ui

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestEnglishPlaceholders(t *testing.T) {
	v := regexp.MustCompile(`%(\[\d+\])?[-+# 0]*[\d.*]*[a-zA-Z%]`)
	for de, e := range en {
		a, b := v.FindAllString(de, -1), v.FindAllString(e, -1)
		if len(a) != len(b) {
			t.Errorf("Platzhalter passen nicht: %q → %q", de, e)
		}
	}
}

func TestLang(t *testing.T) {
	defer SetLang("")
	SetLang("")
	if T("Bericht: %s") != "Bericht: %s" || English {
		t.Fatal("Standard muss Deutsch sein")
	}
	SetLang("en_US.UTF-8")
	if got := T("Bericht: %s"); got != "Report: %s" {
		t.Fatalf("T: %q", got)
	}
	if got := T("\nAuswahl: "); got != "\nChoice: " {
		t.Fatalf("T mit Umbruch: %q", got)
	}
	// zusammengesetzte Fehlermeldung samt eingebetteter Teilmeldung
	err := fmt.Errorf("Lesefehler bei %d: %v", 4096, errors.New("Laufwerk reagiert nicht mehr"))
	if got := TE(err.Error()); got != "read error at 4096: drive no longer responds" {
		t.Fatalf("TE: %q", got)
	}
	if got := Tf("Alle Laufwerke gelöscht: %d", 3); got != "All drives wiped: 3" {
		t.Fatalf("Tf: %q", got)
	}
	if got := TE("etwas ganz Unbekanntes"); got != "etwas ganz Unbekanntes" {
		t.Fatalf("Unbekanntes verändert: %q", got)
	}
	if got := TE("Durchgang 2/3 (Zufall)"); got != "Pass 2/3 (random)" {
		t.Fatalf("Fortschritt: %q", got)
	}
}

// Die Übersetzungen stehen als Paarliste (siehe en.go); doppelte deutsche Schlüssel würde – anders als
// bei einem Map-Literal – kein Compiler melden, und der spätere Eintrag gewänne still.
func TestEnglishNoDuplicates(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range enPairs {
		if seen[p[0]] {
			t.Errorf("doppelter Eintrag in en.go: %q", p[0])
		}
		seen[p[0]] = true
		if p[1] == "" {
			t.Errorf("leere englische Fassung für %q", p[0])
		}
	}
}

func TestTEGreedyAlternative(t *testing.T) {
	old, oldLang := English, Lang
	defer func() { English, Lang = old, oldLang }()
	SetLang("fr")
	got := TE("Nullen (1 Durchgang) (zero), NIST SP 800-88 Clear")
	if !strings.Contains(got, "1 passe") || strings.Contains(got, "Durchgang") {
		t.Fatalf("TE: %q", got)
	}
}
