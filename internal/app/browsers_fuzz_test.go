package app

import "testing"

// Starteinträge (.desktop) stammen von beliebigen Programmen: Nichts darin darf fpt zum Absturz bringen.
func FuzzDesktopEntry(f *testing.F) {
	f.Add("[Desktop Entry]\nName=Surfer\nExec=surfer %u\nMimeType=x-scheme-handler/https;\n")
	f.Add("[Desktop Entry]\nName=X\nExec=\"/opt/a b/x\" --neu \\\"%U\nMimeType=x-scheme-handler/https")
	f.Add("[Desktop Entry]\nExec=%")
	f.Fuzz(func(t *testing.T, s string) {
		if b, ok := parseDesktopEntry(s); ok && (b.Name == "" || len(b.cmd) == 0) {
			t.Fatalf("Eintrag ohne Name oder Befehl: %q", s)
		}
	})
}
