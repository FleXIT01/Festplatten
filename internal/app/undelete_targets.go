package app

import (
	"errors"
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
	f := &udFinder{src: src, r: r}
	t, err := part.Read(src)
	if err != nil || len(t.Partitions) == 0 && t.Kind != "gpt" && t.Kind != "mbr" {
		// Partitions-Image, Laufwerk ohne Tabelle – oder die Tabelle ist weg
		whole := []udTarget{{r: r, off: 0, key: 0, label: "ganzes Laufwerk"}}
		if _, err := fsx.OpenAny(r, 0); err == nil || partN != 0 {
			return whole, nil
		}
		f.lost(deep)
		switch {
		case len(f.out) > 0:
			f.warn()
			return f.out, nil
		case len(f.problems) > 0: // gefunden, aber nicht zu öffnen (meist fehlt das Kennwort)
			return nil, errors.New(f.problems[0])
		}
		return whole, nil
	}
	if err := f.table(t, partN); err != nil {
		return nil, err
	}
	if len(f.out) == 0 && partN == 0 {
		f.lost(deep)
	}
	f.warn()
	if len(f.out) == 0 {
		msg := "kein lesbares Dateisystem gefunden"
		switch {
		case t.Kind == "gpt" && len(t.Partitions) == 0:
			msg = "GPT-Partitionstabelle ohne Partitionen – kein lesbares Dateisystem gefunden"
		case len(f.problems) > 0:
			msg = f.problems[0]
		}
		return nil, fmt.Errorf("%s. Weiter mit: „Verlorene Partitionen suchen“ (fpt part scan --deep) oder „Dateien nach Signatur suchen“ (fpt carve) – beides findet auch Reste überschriebener Dateisysteme", msg)
	}
	return f.out, nil
}

type udFinder struct {
	src      disk.Device
	r        fsx.ReaderAt
	out      []udTarget
	problems []string
}

func (f *udFinder) problem(format string, a ...any) {
	f.problems = append(f.problems, fmt.Sprintf(format, a...))
}

func (f *udFinder) warn() {
	for _, p := range f.problems {
		ui.Warn("%s", p)
	}
}

// table nimmt die Partitionen aus der Tabelle (partN: nur diese).
func (f *udFinder) table(t *part.Table, partN int) error {
	found := false
	var avail []string
	for _, p := range t.Partitions {
		avail = append(avail, strconv.Itoa(p.Index))
		if partN != 0 && p.Index != partN {
			continue
		}
		found = true
		off := int64(p.StartLBA) * int64(t.SectorSize)
		if p.FS == nil {
			if !noFSExpected(p) || partN != 0 {
				f.problem("Partition %d (%s, %s): kein bekanntes Dateisystem – überschrieben, formatiert oder unbekannte Verschlüsselung", p.Index, p.TypeName, ui.SI(int64(p.Sectors())*int64(t.SectorSize)))
			}
			continue
		}
		f.add(p.FS, off, fmt.Sprintf("Partition %d", p.Index))
	}
	if partN != 0 && !found {
		return fmt.Errorf("Partition %d gibt es nicht (vorhanden: %s)", partN, strings.Join(avail, ", "))
	}
	return nil
}

// add nimmt ein Dateisystem auf; BitLocker und LUKS werden vorher entsperrt.
func (f *udFinder) add(fs *fsx.Info, off int64, label string) {
	if !fs.Encrypted || fs.Type != "BitLocker" && !strings.HasPrefix(fs.Type, "LUKS") {
		f.out = append(f.out, udTarget{r: f.r, off: off, key: off, label: label})
		return
	}
	if !haveKey() && !ui.IsTerminal(os.Stdin) && fs.Type != "BitLocker" {
		f.problem("%s: %s-verschlüsselt – Kennwort angeben (Feld „Kennwort“ bzw. FPT_KEY)", label, fs.Type)
		return
	}
	v, err := fde.Unlock(f.src, off)
	if err != nil {
		f.problem("%s: %s – %v", label, fs.Type, err)
		return
	}
	ui.OK("%s entsperrt: %s", label, v.Info)
	f.out = append(f.out, udTarget{r: disk.NewAlignedReader(v), off: 0, key: off, label: fmt.Sprintf("%s (%s, entsperrt)", label, fs.Type)})
}

// lost sucht verlorene Partitionen, ohne --deep nur am Laufwerksanfang.
func (f *udFinder) lost(deep bool) {
	end := f.src.Size()
	if deep || end <= quickScanBytes {
		ui.Info("Tiefensuche nach verlorenen Partitionen über das ganze Laufwerk (%s) – das kann dauern …", ui.SI(end))
	} else {
		end = quickScanBytes
		ui.Info("Keine lesbare Partition in der Tabelle – suche verlorene Partitionen in den ersten %s (mehr mit --deep) …", ui.SI(end))
	}
	p := ui.NewProgress("Partitionssuche", end)
	cs, err := part.Scan(f.src, part.ScanOptions{End: end, Deep: deep, Progress: p, Stop: &Stop})
	p.Finish()
	if err != nil {
		return
	}
	for _, c := range part.SelectNonOverlapping(cs) {
		if c.FS == nil || c.FS.Type == "GPT-Laufwerk" {
			continue
		}
		ui.OK("Gefunden: %s bei %s (%s)", c.FS.Type, ui.SI(c.Start), candSize(c))
		f.add(c.FS, c.Start, "verlorene Partition")
	}
}
