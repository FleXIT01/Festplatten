package testutil

import (
	"os"
	"os/exec"
	"testing"
)

// Viele Tests vergleichen fpt mit anderen Programmen (qemu-img, cryptsetup, ewfverify …). Fehlt eines, werden sie
// übersprungen. Auf GitHub ist FPT_NEED_TOOLS=1 gesetzt: Dort ist ein fehlendes Programm ein Fehler, sonst fiele
// niemandem auf, dass der Vergleich nie läuft.

func missing(t testing.TB, name string) {
	t.Helper()
	if os.Getenv("FPT_NEED_TOOLS") != "" {
		t.Fatalf("%s fehlt (FPT_NEED_TOOLS verlangt alle Vergleichsprogramme)", name)
	}
}

// Need überspringt den Test, wenn eines der Programme fehlt.
func Need(t testing.TB, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := exec.LookPath(n); err != nil {
			missing(t, n)
			t.Skipf("%s nicht installiert", n)
		}
	}
}

// Has sagt, ob das Programm für eine zusätzliche Prüfung vorhanden ist.
func Has(t testing.TB, name string) bool {
	t.Helper()
	_, err := exec.LookPath(name)
	if err != nil {
		missing(t, name)
	}
	return err == nil
}
