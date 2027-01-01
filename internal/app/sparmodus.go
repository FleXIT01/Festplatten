package app

import (
	"fmt"
	"os"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/ui"
)

// startMem richtet fpt nach dem freien Arbeitsspeicher und sagt es, wenn es deshalb langsamer arbeitet. Die Meldung geht auf
// die Fehlerausgabe, damit --json sauber bleibt.
func startMem() {
	mem.OnTight = func(free int64) {
		fmt.Fprintln(os.Stderr, ui.Yellow("⚠ ")+ui.Tf("Wenig Arbeitsspeicher (%d MB frei): fpt macht weniger gleichzeitig. Das dauert länger, das Ergebnis ist dasselbe.", free>>20))
	}
	mem.Start()
	disk.Unwritten = mem.Unwritten
}
