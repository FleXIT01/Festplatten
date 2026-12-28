package app

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// #33: --unfreeze darf den Rechner nur in den Standby schicken, wenn das Laufwerk gesperrt ist; sonst läuft alles normal.
func TestSanitizeUnfreeze(t *testing.T) {
	for _, c := range []struct {
		dev  string
		ok   bool
		want []string
	}{
		{"sim:ata", true, []string{"Standby ist nicht nötig", "abgeschlossen"}},
		{"sim:nvme", true, []string{"Standby ist nicht nötig", "abgeschlossen"}},
		{"sim:ata:frozen", true, []string{"abgeschlossen"}},
		{"sim:ata:frozen:nosan", true, []string{"abgeschlossen"}},
		{"sim:ata:eis:nosan", false, []string{"frozen"}},
		{"sim:ata:stick", false, []string{"Standby ist nicht nötig", "NICHT gelöscht", "unbestätigt", "Sicher löschen"}},
		{"sim:ata:nohw", false, []string{"kein nutzbares Löschverfahren", "Sicher löschen"}},
	} {
		// macOS lässt keine Hardware-Befehle durch: Dort wird dem Stick gar kein Verfahren angeboten
		if runtime.GOOS == "darwin" && c.dev == "sim:ata:stick" {
			c.want = []string{"Standby ist nicht nötig", "kein nutzbares Löschverfahren", "Sicher löschen"}
		}
		dir := t.TempDir()
		code, out := runFpt(t, "sanitize", c.dev+":"+filepath.Base(dir)+"u", "--unfreeze", "--cert-dir", dir)
		if (code == 0) != c.ok {
			t.Errorf("%s: Exit %d\n%s", c.dev, code, out)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: %q fehlt\n%s", c.dev, w, out)
			}
		}
		if strings.Contains(out, "wird jetzt kurz schwarz") {
			t.Errorf("%s: Standby ausgelöst", c.dev)
		}
	}
}
