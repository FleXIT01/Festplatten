package ui

import (
	"errors"
	"fmt"
	"regexp"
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
	if got := Tf("Alle %d Laufwerke gelöscht", 3); got != "All 3 drives wiped" {
		t.Fatalf("Tf: %q", got)
	}
	if got := TE("etwas ganz Unbekanntes"); got != "etwas ganz Unbekanntes" {
		t.Fatalf("Unbekanntes verändert: %q", got)
	}
	if got := TE("Durchgang 2/3 (Zufall)"); got != "Pass 2/3 (Zufall)" {
		t.Fatalf("Fortschritt: %q", got)
	}
}
