package ui

import "testing"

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
