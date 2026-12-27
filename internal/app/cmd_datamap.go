package app

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/datamap"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "datamap", aliases: []string{"datenkarte", "entropy"}, group: "Datenrettung",
		short: "Datenkarte: wo auf dem Datenträger Text, Fotos/Videos, Verschlüsseltes, Leeres liegt",
		usage: `datamap QUELLE [--html KARTE.html] [--png KARTE.png] [--csv BEREICHE.csv] [--quick] [--start 0] [--end 0] [--json]
       Teilt Laufwerk oder Abbild in 64-KiB-Blöcke und bestimmt je Block die Art der Daten – ohne
       Dateisystem, auch nach Formatieren oder Löschen: Nullen, gelöschter Flash (FF), fast leer/Muster,
       Text, Binärdaten, komprimiert (Fotos, Videos, ZIP/Office), zufällig/verschlüsselt, nicht lesbar.
       Grundlage: Entropie und χ²-Test der Bytehäufigkeiten. Zeigt Anteile und die größten Bereiche;
       --html schreibt eine Karte mit Legende (Position beim Zeigen mit der Maus), --png nur das Bild,
       --csv alle Bereiche. --quick wertet nur eine gleichmäßige Stichprobe von 65 536 Blöcken aus
       (Minuten statt Stunden). Nützlich vor dem Carving (wo lohnt es sich?), zum Erkennen verschlüsselter
       Bereiche und zur Sichtkontrolle nach dem Löschen. Liest nur.`,
		run: cmdDatamap})
}

func cmdDatamap(args []string) error {
	c := find("datamap")
	fs := flags(c)
	htmlOut := fs.String("html", "", "Karte als HTML-Seite schreiben")
	pngOut := fs.String("png", "", "Karte als PNG-Bild schreiben")
	csvOut := fs.String("csv", "", "alle Bereiche als CSV schreiben")
	quick := fs.Bool("quick", false, "nur Stichprobe (65 536 gleichmäßig verteilte Blöcke)")
	startS := fs.String("start", "0", "Startoffset (Bytes)")
	endS := fs.String("end", "0", "Endoffset (0 = Ende)")
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	d, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer d.Close()
	size := d.Size()
	start, end, err := datamapRange(*startS, *endS, size)
	if err != nil {
		return err
	}
	var step int64
	if *quick {
		const samples = 65536
		step = (end - start + samples - 1) / samples
		step = (step + datamap.Block - 1) / datamap.Block * datamap.Block
	}
	var csvW *bufio.Writer
	if *csvOut != "" {
		f, err := createOutput(*csvOut)
		if err != nil {
			return err
		}
		defer f.Close()
		csvW = bufio.NewWriter(f)
		csvW.WriteString(datamap.CSVHeader)
	}
	if !*asJSON {
		ui.Header(ui.Tf("Datenkarte %s", pos[0]))
	}
	t0 := time.Now()
	opt := datamap.Options{Start: start, End: end, Step: step, Stop: stopped}
	var p *ui.Progress
	if !*asJSON { // JSON-Ausgabe ohne Fortschrittsbalken
		p = ui.NewProgress("Auswerten", end-start)
		opt.Progress = p.Set
	}
	if csvW != nil {
		opt.OnRegion = func(r datamap.Region) { csvW.WriteString(datamap.CSVRow(r)) }
	}
	m, err := datamap.Scan(d, size, opt)
	if p != nil {
		p.Finish()
	}
	if err != nil {
		return err
	}
	if csvW != nil {
		if err := csvW.Flush(); err != nil {
			return err
		}
	}
	if err := writeDatamap(m, pos[0], *htmlOut, *pngOut); err != nil {
		return err
	}
	if *asJSON {
		printJSON(datamapJSON(pos[0], size, start, end, m))
	} else {
		printDatamap(m)
		done := ui.OK
		if m.Stopped {
			done = ui.Info
		}
		done("Ausgewertet: %s in %s", ui.Bytes(m.Scanned()), time.Since(t0).Round(time.Second))
		for _, f := range []string{*htmlOut, *pngOut, *csvOut} {
			if f != "" {
				ui.Info("Geschrieben: %s", f)
			}
		}
	}
	if m.Stopped {
		return fmt.Errorf("abgebrochen – nur der Anfang wurde ausgewertet")
	}
	return nil
}

// datamapRange liest --start/--end; ein Ende von 0 oder hinter dem Laufwerk heißt „bis zum Schluss“.
func datamapRange(startS, endS string, size int64) (start, end int64, err error) {
	if start, err = ui.ParseSize(startS); err != nil {
		return 0, 0, err
	}
	if end, err = ui.ParseSize(endS); err != nil {
		return 0, 0, err
	}
	if end <= 0 || end > size {
		end = size
	}
	if start < 0 || start >= end {
		return 0, 0, fmt.Errorf("leerer Bereich (Start %d, Ende %d)", start, end)
	}
	return start, end, nil
}

// writeDatamap schreibt die Karte als HTML-Seite und PNG-Bild (leerer Name = nicht gewünscht).
func writeDatamap(m *datamap.Map, src, htmlOut, pngOut string) error {
	if htmlOut != "" {
		if err := writeFileWith(htmlOut, func(f *os.File) error { return m.WriteHTML(f, src, time.Now()) }); err != nil {
			return err
		}
	}
	if pngOut != "" {
		if err := writeFileWith(pngOut, func(f *os.File) error { return m.WritePNG(f) }); err != nil {
			return err
		}
	}
	return nil
}

func datamapJSON(source string, size, start, end int64, m *datamap.Map) map[string]interface{} {
	shares := map[string]int64{}
	for k := datamap.Class(0); k < datamap.NumClasses; k++ {
		shares[k.Key()] = m.Bytes[k]
	}
	var regs []map[string]interface{}
	for _, r := range m.Largest {
		regs = append(regs, map[string]interface{}{"start": r.Start, "end": r.End, "class": r.Class.Key()})
	}
	return map[string]interface{}{"source": source, "size": size, "start": start, "end": end, "step": m.Step,
		"blocks": m.Blocks, "block": datamap.Block, "bytes": shares, "largest": regs, "stopped": m.Stopped}
}

func printDatamap(m *datamap.Map) {
	scanned := m.Scanned()
	if m.Step > datamap.Block {
		ui.Info("Stichprobe: Blöcke: %d, je %s einer – Anteile hochgerechnet", m.Blocks, ui.Bytes(m.Step))
	}
	if scanned == 0 {
		return
	}
	var rows [][]string
	for k := datamap.Class(0); k < datamap.NumClasses; k++ {
		if m.Bytes[k] == 0 {
			continue
		}
		pc := float64(m.Bytes[k]) * 100 / float64(scanned)
		bar := strings.Repeat("█", int(pc/5+0.5))
		rows = append(rows, []string{ui.T(k.Name()), fmt.Sprintf("%5.1f %%", pc), ui.Bytes(m.Bytes[k]), bar})
	}
	ui.Table(os.Stdout, []string{ui.T("Art"), ui.T("Anteil"), ui.T("Größe"), ""}, rows)
	ui.Printf("\n%s\n", ui.T("Größte zusammenhängende Bereiche:"))
	for i, r := range m.Largest {
		if i >= 12 || i >= 3 && (r.End-r.Start)*200 < scanned { // ab 0,5 % (die ersten drei immer)
			break
		}
		ui.Printf("  %-24s %14d – %-14d (%s)\n", ui.T(r.Class.Name()), r.Start, r.End, ui.Bytes(r.End-r.Start))
	}
	ui.Printf("\n%s\n", ui.T("Deutung:"))
	for k := datamap.Class(0); k < datamap.NumClasses; k++ {
		if m.Bytes[k]*100 >= scanned { // ab 1 %
			ui.Printf("  • %s: %s\n", ui.T(k.Name()), ui.T(k.Hint()))
		}
	}
}

// writeFileWith legt path an und meldet auch Fehler beim Schließen: Ist das Laufwerk voll oder das Netzlaufwerk
// weg, fallen sie oft erst dort auf.
func writeFileWith(path string, fn func(*os.File) error) error {
	f, err := createOutput(path)
	if err != nil {
		return err
	}
	if err := fn(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeTemp legt b als neue Datei in dir ab und liefert ihren Namen.
func writeTemp(dir, pattern string, b []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
