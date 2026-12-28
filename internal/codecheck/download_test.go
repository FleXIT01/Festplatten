package codecheck

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func lies(t *testing.T, datei string) string {
	t.Helper()
	b, err := os.ReadFile("../../" + datei)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Wer unter Windows „Unbekannter Herausgeber“ liest, soll von der Startseite und den READMEs zur Prüfung des
// Downloads kommen, und der Befehl dort muss zu den veröffentlichten Dateien passen.
func TestDownloadPruefen(t *testing.T) {
	seite := lies(t, "scripts/startseite.html")
	for _, c := range []struct{ anleitung, ueberschrift, anker, readme, warnung string }{
		{"docs/ANLEITUNG.md", "### Download prüfen", "docs/ANLEITUNG.md#download-prüfen", "README.md", "„Unbekannter Herausgeber“"},
		{"docs/GUIDE.md", "### Check your download", "docs/GUIDE.md#check-your-download", "README.en.md", "Unknown publisher"},
	} {
		text := lies(t, c.anleitung)
		if !strings.Contains(text, "\n"+c.ueberschrift+"\n") {
			t.Errorf("%s: Abschnitt %q fehlt", c.anleitung, c.ueberschrift)
		}
		for name, quelle := range map[string]string{"Startseite": seite, c.readme: lies(t, c.readme)} {
			if !strings.Contains(quelle, c.anker) || !strings.Contains(quelle, c.warnung) {
				t.Errorf("%s: Hinweis oder Verweis auf %s fehlt", name, c.anker)
			}
		}
		block := regexp.MustCompile("(?s)```powershell\n(cd .*?)\n```").FindStringSubmatch(text)
		if block == nil {
			t.Fatalf("%s: PowerShell-Befehl fehlt", c.anleitung)
		}
		namen := regexp.MustCompile(`fpt-[a-z0-9-]+\.exe`).FindAllString(block[1], -1)
		if len(namen) != 2 || namen[0] != namen[1] || !strings.Contains(lies(t, "scripts/build.sh"), namen[0]) {
			t.Errorf("%s: Befehl nennt %v", c.anleitung, namen)
		}
		if !strings.Contains(block[1], "SHA256SUMS.txt") || !strings.Contains(lies(t, ".github/workflows/release.yml"), "SHA256SUMS.txt") {
			t.Errorf("%s: Prüfsummenliste", c.anleitung)
		}
	}
}
