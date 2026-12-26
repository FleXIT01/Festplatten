package ui

import (
	"strings"
	"testing"
)

// Wer keine deutsche Tastatur hat, muss trotzdem bestätigen können – und nur mit dem richtigen Wort.
func TestConfirmed(t *testing.T) {
	alt := Lang
	defer SetLang(alt)
	for _, c := range []struct {
		lang, token, input string
		want               bool
	}{
		{"de", "LÖSCHEN", "LÖSCHEN", true},
		{"de", "LÖSCHEN", "LOESCHEN", true},
		{"de", "LÖSCHEN", "löschen", false},
		{"de", "LÖSCHEN", "ERASE", false},
		{"de", "LÖSCHEN", "", false},
		{"de", "JA", "J", false},
		{"en", "LÖSCHEN", "ERASE", true},
		{"en", "LÖSCHEN", "LÖSCHEN", true}, // vorhandene Skripte und Anleitungen gelten weiter
		{"en", "LÖSCHEN", "YES", false},
		{"en", "JA", "YES", true},
		{"en", "UPDATE", "UPDATE", true},
		{"en", "DCO", "ERASE", false},
		{"es", "JA", "SI", true},
		{"fr", "SCHREIBEN", "ECRIRE", true},
		{"pl", "LÖSCHEN", "WYMAZ", true},
		{"pl", "LÖSCHEN", "WYMAŻ", true},
		{"pl", "REINIGEN", "WYMAŻ", false},
	} {
		SetLang(c.lang)
		if got := confirmed(c.input, c.token); got != c.want {
			t.Errorf("%s: %q für %s: %v, erwartet %v", c.lang, c.input, c.token, got, c.want)
		}
	}
	for _, l := range Langs {
		if m := confirmWords[l[0]]; l[0] != "de" && len(m) != len(confirmWords["en"]) {
			t.Errorf("%s: Bestätigungswörter fehlen", l[0])
		}
	}
}

// Wer eine Partitionstabelle umwandelt, darf nicht lesen, dass alle Daten verloren gehen.
func TestConfirmRiskySagtNichtAllesWeg(t *testing.T) {
	defer func(y bool) { AssumeYes = y }(AssumeYes)
	AssumeYes = true
	out := captured(t, func() { ConfirmRisky("JA", "Tabelle ändern") })
	if strings.Contains(out, "Alle Daten") || !strings.Contains(out, "vorher sichern") {
		t.Fatalf("falsche Warnung: %q", out)
	}
	if out = captured(t, func() { ConfirmDestructive("JA", "löschen") }); !strings.Contains(out, "Alle Daten auf dem Ziel") {
		t.Fatalf("Warnung fehlt: %q", out)
	}
}

// Eingefärbte Texte werden übersetzt wie andere, und die Farbe bleibt.
func TestFarbigerTextWirdUebersetzt(t *testing.T) {
	defer SetLang("de")
	SetLang("en")
	in := "\x1b[32;1mverfügbar\x1b[0m"
	want := "\x1b[32;1mavailable\x1b[0m"
	if T(in) != want || TE(in) != want {
		t.Fatalf("%q / %q", T(in), TE(in))
	}
}

func TestFortschrittUeberDemEnde(t *testing.T) {
	p := NewProgress("x", 100)
	p.silent = true
	p.Set(800)
	if _, done, total, _, _, _ := p.Snapshot(); done != total {
		t.Fatalf("%d von %d", done, total)
	}
}

// Namen des Nutzers bleiben, wie sie sind: Der Ordner „gerettet“ heißt auch im englischen fpt so.
func TestEigeneNamenBleiben(t *testing.T) {
	old, oldL := English, Lang
	English, Lang = true, "en"
	defer func() { English, Lang = old, oldL; Keep() }()
	if got := Tf("%s", "gerettet"); got != "recovered" {
		t.Fatalf("Vorbedingung: %q", got)
	}
	Keep("--out", "gerettet", "--label=Zufall", "-q")
	for _, n := range []string{"gerettet", "Zufall"} {
		if got := Tf("%s", n); got != n {
			t.Errorf("%q wurde zu %q", n, got)
		}
	}
	if got := TE("abgebrochen"); got != "cancelled" {
		t.Error("andere Texte müssen weiter übersetzt werden")
	}
}
