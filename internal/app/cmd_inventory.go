package app

import (
	"github.com/flexit01/festplatten/internal/inventory"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "inventory", aliases: []string{"inventar", "rechner"}, group: "Diagnose",
		short: "Rechner-Inventar: Hersteller, Modell, Seriennummer, Prozessor, Arbeitsspeicher, Akku-Zustand",
		usage: "inventory [--json]   (in Löschzertifikaten mit --computer, im Live-System/bei der Flottenlöschung automatisch)", run: cmdInventory})
}

func cmdInventory(args []string) error {
	c := find("inventory")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	inv := inventory.Collect()
	if *asJSON {
		printJSON(inv)
		return nil
	}
	ui.Header("Rechner-Inventar")
	lines := inventory.Lines(inv)
	if len(lines) == 0 {
		ui.Warn("keine Hardware-Angaben lesbar (unter Linux: als root ausführen für Seriennummer und Speichermodule)")
	}
	for _, l := range lines {
		ui.Printf("  %-18s %s\n", ui.T(l[0])+":", l[1])
	}
	return nil
}
