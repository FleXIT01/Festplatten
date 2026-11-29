package app

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// udTarget ist ein zu durchsuchendes Dateisystem.
type udTarget struct {
	r     fsx.ReaderAt
	off   int64  // Offset des Dateisystems in r
	key   int64  // Offset für Auswahlschlüssel und Anzeige (Lage auf dem Laufwerk)
	label string // z. B. „Partition 2 (BitLocker, entsperrt)“
}

// quickScanBytes: so weit sucht „Gelöschte Dateien suchen“ selbst nach verlorenen Partitionen,
// wenn die Tabelle nichts Lesbares enthält (typische Startpunkte von Windows, macOS, Linux).
const quickScanBytes = 2 << 30

// msrPartition: Partitionen, die planmäßig kein Dateisystem tragen.
func noFSExpected(p part.Partition) bool {
	switch strings.ToUpper(p.TypeID) {
	case "E3C9E316-0B5C-4DB8-817D-F92DF00215AE", // Microsoft reserviert
		"21686148-6449-6E6F-744E-656564454649": // BIOS-Boot
		return true
	}
	return false
}

func haveKey() bool { return os.Getenv("FPT_KEY") != "" || os.Getenv("FPT_KEYFILE") != "" }

// undeleteTargets bestimmt die Dateisysteme eines Laufwerks oder Images. Statt das ganze Laufwerk
// blind als Dateisystem zu öffnen, werden Partitionen ausgewertet, verschlüsselte entsperrt und –
// wenn nichts Lesbares übrig bleibt – verlorene Partitionen am Laufwerksanfang gesucht.
func undeleteTargets(src disk.Device, r fsx.ReaderAt, partN int, deep bool) ([]udTarget, error) {
	whole := []udTarget{{r: r, off: 0, key: 0, label: "ganzes Laufwerk"}}
	t, err := part.Read(src)
	if err != nil {
		return whole, nil
	}
	if len(t.Partitions) == 0 && t.Kind != "gpt" && t.Kind != "mbr" {
		return whole, nil // Partitions-Image bzw. Laufwerk ohne Tabelle
	}
	var out []udTarget
	var problems []string
	{
		found := false
		var avail []string
		for _, p := range t.Partitions {
			avail = append(avail, strconv.Itoa(p.Index))
			if partN != 0 && p.Index != partN {
				continue
			}
			found = true
			off := int64(p.StartLBA) * int64(t.SectorSize)
			size := ui.SI(int64(p.Sectors()) * int64(t.SectorSize))
			switch {
			case p.FS == nil:
				if !noFSExpected(p) || partN != 0 {
					problems = append(problems, fmt.Sprintf("Partition %d (%s, %s): kein bekanntes Dateisystem – überschrieben, formatiert oder unbekannte Verschlüsselung", p.Index, p.TypeName, size))
				}
			case p.FS.Encrypted && (p.FS.Type == "BitLocker" || strings.HasPrefix(p.FS.Type, "LUKS")):
				if !haveKey() && !ui.IsTerminal(os.Stdin) && p.FS.Type != "BitLocker" {
					problems = append(problems, fmt.Sprintf("Partition %d: %s-verschlüsselt – Kennwort angeben (Feld „Kennwort“ bzw. FPT_KEY)", p.Index, p.FS.Type))
					continue
				}
				v, err := fde.Unlock(src, off)
				if err != nil {
					problems = append(problems, fmt.Sprintf("Partition %d: %s – %v", p.Index, p.FS.Type, err))
					continue
				}
				ui.OK("Partition %d entsperrt: %s", p.Index, v.Info)
				out = append(out, udTarget{r: disk.NewAlignedReader(v), off: 0, key: off, label: fmt.Sprintf("Partition %d (%s, entsperrt)", p.Index, p.FS.Type)})
			default:
				out = append(out, udTarget{r: r, off: off, key: off, label: fmt.Sprintf("Partition %d", p.Index)})
			}
		}
		if partN != 0 && !found {
			return nil, fmt.Errorf("Partition %d gibt es nicht (vorhanden: %s)", partN, strings.Join(avail, ", "))
		}
	}
	if len(out) == 0 && partN == 0 {
		// nichts Lesbares in der Tabelle: verlorene Partitionen am Laufwerksanfang suchen
		scanEnd := int64(quickScanBytes)
		if deep || src.Size() <= quickScanBytes {
			scanEnd = src.Size()
			ui.Info("Tiefensuche nach verlorenen Partitionen über das ganze Laufwerk (%s) – das kann dauern …", ui.SI(src.Size()))
		} else {
			ui.Info("Keine lesbare Partition in der Tabelle – suche verlorene Partitionen in den ersten %s (mehr mit --deep) …", ui.SI(quickScanBytes))
		}
		p := ui.NewProgress("Partitionssuche", scanEnd)
		cs, err := part.Scan(src, part.ScanOptions{End: scanEnd, Deep: deep, Progress: p, Stop: &Stop})
		p.Finish()
		if err == nil {
			for _, c := range part.SelectNonOverlapping(cs) {
				if c.FS == nil || c.FS.Type == "GPT-Laufwerk" {
					continue
				}
				ui.OK("Gefunden: %s bei %s (%s)", c.FS.Type, ui.SI(c.Start), ui.SI(c.Size))
				out = append(out, udTarget{r: r, off: c.Start, key: c.Start, label: "verlorene Partition"})
			}
		}
	}
	for _, p := range problems {
		ui.Warn("%s", p)
	}
	if len(out) == 0 {
		msg := "kein lesbares Dateisystem gefunden"
		switch {
		case t.Kind == "gpt" && len(t.Partitions) == 0:
			msg = "GPT-Partitionstabelle ohne Partitionen – kein lesbares Dateisystem gefunden"
		case len(problems) > 0:
			msg = problems[0]
		}
		return nil, fmt.Errorf("%s. Weiter mit: „Verlorene Partitionen suchen“ (fpt part scan --deep) oder „Dateien nach Signatur suchen“ (fpt carve) – beides findet auch Reste überschriebener Dateisysteme", msg)
	}
	return out, nil
}
