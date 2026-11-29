package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "writeblock", aliases: []string{"schreibschutz"}, group: "Datenrettung",
		short: "Software-Schreibschutz für ein Laufwerk (forensisch: vor dem Sichern nichts verändern)",
		usage: `writeblock GERÄT [--off] [--status]
       Setzt den Schreibschutz des Betriebssystems für das Laufwerk und alle Partitionen (Linux: Kernel,
       Windows: Datenträgerattribut). Bleibt bis --off bzw. Neuanschließen. Auch: --write-block bei
       image create und rescue. Ein Hardware-Schreibblocker bleibt die sicherste Wahl.`, run: cmdWriteBlock})
}

func cmdWriteBlock(args []string) error {
	c := find("writeblock")
	fs := flags(c)
	off := fs.Bool("off", false, "Schreibschutz aufheben")
	status := fs.Bool("status", false, "nur anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *status {
		ro, err := disk.IsReadOnly(pos[0])
		if err != nil {
			return err
		}
		if ro {
			ui.OK("%s ist schreibgeschützt", pos[0])
		} else {
			ui.Info("%s ist nicht schreibgeschützt", pos[0])
		}
		return nil
	}
	return writeBlock(pos[0], !*off)
}

// writeBlock setzt bzw. entfernt den Software-Schreibschutz und protokolliert ihn in der Fallakte.
func writeBlock(dev string, on bool) error {
	if !isDev(disk.ResolvePath(dev)) {
		return fmt.Errorf("%s ist kein Laufwerk – Schreibschutz nur für Geräte", dev)
	}
	done, err := disk.SetReadOnly(dev, on)
	if err != nil {
		return fmt.Errorf("Schreibschutz: %v", err)
	}
	if on {
		ui.OK("Schreibschutz aktiv: %s", strings.Join(done, ", "))
		ui.Info("Aufheben mit: fpt writeblock %s --off", dev)
		caseLog("schreibschutz", "Software-Schreibschutz gesetzt: "+strings.Join(done, ", "), map[string]string{"geraet": dev})
	} else {
		ui.OK("Schreibschutz aufgehoben: %s", strings.Join(done, ", "))
		caseLog("schreibschutz", "Software-Schreibschutz aufgehoben: "+strings.Join(done, ", "), map[string]string{"geraet": dev})
	}
	return nil
}
