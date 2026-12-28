package cert

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// Der Bericht sagt sachlich, was gefunden wurde, was er nicht weiß – und dass er kein Löschzertifikat ist.
func TestRenderCapacityPDF(t *testing.T) {
	alt := ui.Lang
	ui.SetLang("de")
	defer ui.SetLang(alt)
	base := Capacity{Created: time.Date(2026, 3, 5, 10, 20, 0, 0, time.UTC), ToolVersion: "2.16.0", Model: "Testgerät X", Serial: "SN-1",
		Kind: "USB-Stick / Speicherkarte", Claimed: 4_190_000_000_000, Real: 34_360_000_000, Fake: true}
	// alle Textzeilen des PDFs, aneinandergehängt (WinAnsi → Unicode, soweit es deutsche Texte braucht)
	lines := regexp.MustCompile(`\((.*)\) Tj`)
	text := func(c Capacity) string {
		var out []rune
		for _, m := range lines.FindAllSubmatch(unpackPDF(t, RenderCapacityPDF(&c)), -1) {
			for _, b := range []byte(strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`).Replace(string(m[1]))) {
				out = append(out, rune(b))
			}
			out = append(out, ' ')
		}
		return string(out)
	}
	has := func(s string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("fehlt: %q", w)
			}
		}
	}
	has(text(base), "Kein Löschzertifikat.", "speichert aber nur etwa 34.36 GB", "4.19 TB", "SN-1", "05.03.2026 10:20",
		"2.16.0", "nicht sicher unterscheiden", "zurückgeschrieben", "USB-Stick / Speicherkarte")
	for _, bad := range []string{"ERFOLGREICH", "Signatur", "Unterschrift"} {
		if strings.Contains(text(base), bad) {
			t.Errorf("sieht wie ein Zertifikat aus: %s", bad)
		}
	}
	silent := base
	silent.Silent, silent.Real = true, 0
	has(text(silent), "aufgehört", "unbekannt")
	defect := base
	defect.Fake, defect.Real = false, base.Claimed
	has(text(defect), "Einzelne Stellen", "nicht ermittelt")
	full := base
	full.Full, full.Model, full.Serial, full.BadBytes, full.Lost = true, "", "", 1_000_000, 0
	has(text(full), "Testdaten geschrieben", "Richtig gelesen", "nicht richtig zurück", "nicht ermittelt")
	if strings.Contains(text(full), "Angegebene") {
		t.Error("voller Test nennt die geschriebene Menge als Größe des Laufwerks")
	}
	full.BadBytes = 0
	has(text(full), "ließ sich nicht mehr schreiben")
	full.Silent = true
	has(text(full), "aufgehört zu antworten", "nicht zu Ende")
	if strings.Contains(text(silent), "zurückgeschrieben") {
		t.Error("verstummtes Laufwerk: Zurückschreiben behauptet")
	}
}
