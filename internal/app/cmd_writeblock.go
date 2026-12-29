package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "writeblock", aliases: []string{"schreibschutz"}, group: "Datenrettung",
		short: "Software-Schreibschutz für ein Laufwerk (forensisch: vor dem Sichern nichts verändern)",
		usage: `writeblock GERÄT [--off] [--status] [--full] [--cert-dir ORDNER]
       Setzt den Schreibschutz des Betriebssystems für das Laufwerk und alle Partitionen (Linux: Kernel,
       Windows: Datenträgerattribut). Bleibt bis --off bzw. Neuanschließen. Auch: --write-block bei
       image create und rescue. Ein Hardware-Schreibblocker bleibt die sicherste Wahl.
       Protokoll: fpt prüft, dass der Schutz wirkt (Status je Partition, abgewiesener Schreibversuch), und
       nimmt einen Fingerabdruck (SHA-256 über 16 Stellen, mit --full über das ganze Laufwerk). Bei --off wird
       noch geschützt erneut gemessen; daraus entsteht ein signiertes Schreibschutz-Protokoll (Ergebnis
       UNVERÄNDERT/VERÄNDERT, prüfbar mit fpt cert verify).`, run: cmdWriteBlock})
}

func cmdWriteBlock(args []string) error {
	c := find("writeblock")
	fs := flags(c)
	off := fs.Bool("off", false, "Schreibschutz aufheben")
	status := fs.Bool("status", false, "nur anzeigen")
	full := fs.Bool("full", false, "Fingerabdruck über das ganze Laufwerk statt Stichproben (dauert)")
	cm := certFlags(fs)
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
	return writeBlockProto(pos[0], !*off, *full, cm())
}

// writeBlock setzt bzw. entfernt den Software-Schreibschutz (mit Protokoll, Zertifikat im Standardordner).
func writeBlock(dev string, on bool) error {
	cm := certFlags(flags(find("writeblock")))()
	return writeBlockProto(dev, on, false, cm)
}

// writeBlockProto setzt bzw. entfernt den Software-Schreibschutz, protokolliert ihn in der Fallakte
// und führt das Schreibschutz-Protokoll (Fingerabdruck vorher/nachher, signiert beim Aufheben).
func writeBlockProto(dev string, on, full bool, cm certMeta) error {
	if !isDev(disk.ResolvePath(dev)) {
		return fmt.Errorf("%s ist kein Laufwerk – Schreibschutz nur für Geräte", dev)
	}
	var st *wbState
	if !on {
		var err error
		if st, err = wbFinish(dev); err != nil {
			ui.Warn("%v", err)
		}
	}
	done, err := disk.SetReadOnly(dev, on)
	if err != nil {
		return fmt.Errorf("Schreibschutz: %v", err)
	}
	if on {
		ui.OK("Schreibschutz aktiv: %s", strings.Join(done, ", "))
		ui.Info("Aufheben mit: fpt writeblock %s --off", dev)
		caseLog("schreibschutz", "Software-Schreibschutz gesetzt: "+strings.Join(done, ", "), map[string]string{"geraet": dev})
		if err := wbStart(dev, done, full); err != nil {
			ui.Warn("Schreibschutz-Protokoll: %v", err)
		}
	} else {
		ui.OK("Schreibschutz aufgehoben: %s", strings.Join(done, ", "))
		caseLog("schreibschutz", "Software-Schreibschutz aufgehoben: "+strings.Join(done, ", "), map[string]string{"geraet": dev})
		if st != nil {
			st.Events = append(st.Events, wbEvent{Time: time.Now(), Event: "Schreibschutz aufgehoben", Detail: strings.Join(done, ", ")})
			d, certErr := openRead(dev, false)
			if certErr == nil {
				certErr = wbWriteProtocol(st, d, cm)
				d.Close()
			}
			_ = os.Remove(wbStatePath(dev))
			if !st.Unchanged {
				return fmt.Errorf("das Laufwerk hat sich während des Schreibschutzes verändert (Fingerabdruck weicht ab)")
			}
			ui.OK("Laufwerk während des Schreibschutzes unverändert (Fingerabdruck identisch)")
			return certLost(nil, certErr)
		}
	}
	return nil
}
