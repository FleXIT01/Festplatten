package ui

import (
	"regexp"
	"testing"
)

// Weitere Sprachen übersetzen die englische Fassung; fehlt eine Übersetzung, bleibt es Englisch.
func TestOtherLanguageFallback(t *testing.T) {
	defer SetLang("")
	register("xx", [][2]string{{"Report: %s", "Rapport : %s"}, {"drive no longer responds", "le disque ne répond plus"}, {"read error at %d: %v", "erreur de lecture à %d : %v"}})
	defer delete(others, "xx")
	Langs = append(Langs, [2]string{"xx", "Test"})
	defer func() { Langs = Langs[:len(Langs)-1] }()
	SetLang("xx_XX.UTF-8")
	if Lang != "xx" || !English {
		t.Fatalf("Lang=%q English=%v", Lang, English)
	}
	if got := T("Bericht: %s"); got != "Rapport : %s" {
		t.Fatalf("T: %q", got)
	}
	if got := TE("Lesefehler bei 4096: Laufwerk reagiert nicht mehr"); got != "erreur de lecture à 4096 : le disque ne répond plus" {
		t.Fatalf("TE: %q", got)
	}
	if got := Tf("Alle Laufwerke gelöscht: %d", 3); got != "All drives wiped: 3" { // ohne Übersetzung: Englisch
		t.Fatalf("Rückfall Englisch: %q", got)
	}
	if got := TEFor("de", "Bericht: x"); got != "Bericht: x" {
		t.Fatalf("TEFor de: %q", got)
	}
}

func TestLangOf(t *testing.T) {
	for in, want := range map[string]string{"": "de", "C": "de", "C.UTF-8": "de", "POSIX": "de", "de_AT.UTF-8": "de", "fr_CA": "fr",
		"pl_PL.UTF-8": "pl", "nl_BE@euro": "nl", "ja_JP.UTF-8": "en", "en_GB": "en", "es-MX": "es", "it": "it"} {
		if got := langOf(in); got != want {
			t.Errorf("langOf(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

// Platzhalter der weiteren Sprachen passen zur englischen Fassung.
func TestOtherLanguagePlaceholders(t *testing.T) {
	v := regexp.MustCompile(`%(\[\d+\])?[-+# 0]*[\d.*]*[a-zA-Z%]`)
	strip := regexp.MustCompile(`\[\d+\]`)
	for lang, m := range others {
		for e, x := range m {
			a, b := v.FindAllString(e, -1), v.FindAllString(x, -1)
			if len(a) != len(b) {
				t.Errorf("%s: Platzhalter passen nicht: %q → %q", lang, e, x)
				continue
			}
			ca := map[string]int{}
			for _, p := range a {
				ca[strip.ReplaceAllString(p, "")]++
			}
			for _, p := range b {
				ca[strip.ReplaceAllString(p, "")]--
			}
			for p, n := range ca {
				if n != 0 {
					t.Errorf("%s: Platzhalter %s passt nicht: %q → %q", lang, p, e, x)
				}
			}
		}
	}
}
