package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "advise", aliases: []string{"berater", "rescue-advice"}, group: "Datenrettung",
		short: "Rettungsberater: aus SMART, Laufwerksart, Rettungskarte und Geräuschen die richtige Vorgehensweise ableiten",
		usage: "advise GERÄT [--map DATEI.map] [--noise keins|klicken|schleifen|piepen|summen] [--json]\n" +
			"       Liest nur (SMART, Mapdatei) – verändert nichts. Mit --map wird zusätzlich ein laufender oder\n" +
			"       abgeschlossener Rettungsvorgang ausgewertet.",
		run: cmdAdvise})
}

// advice ist eine Empfehlung des Rettungsberaters, nach Dringlichkeit geordnet.
type advice struct {
	Level string `json:"level"` // STOPP, DRINGEND, WICHTIG, HINWEIS, OK
	Text  string `json:"text"`
	Cmd   string `json:"cmd,omitempty"`
}

var adviceRank = map[string]int{"STOPP": 0, "DRINGEND": 1, "WICHTIG": 2, "HINWEIS": 3, "OK": 4}

type adviceInput struct {
	Path     string
	Info     *disk.Info
	Smart    *smart.Report // nil: nicht lesbar
	SmartErr error
	Map      *rescue.Map // nil: keine Rettungskarte
	Noise    string
}

// adviseRescue leitet Empfehlungen ab – vorsichtig: Im Zweifel gilt ein Laufwerk als gefährdet.
func adviseRescue(in adviceInput) []advice {
	var out []advice
	add := func(level, text, cmd string) { out = append(out, advice{level, text, cmd}) }
	media := "unbekannt"
	if in.Info != nil {
		media = in.Info.MediaType()
	}
	hdd := media == "HDD" || media == "unbekannt"
	ssd := media == "SSD" || media == "NVMe-SSD"
	img := fmt.Sprintf("fpt rescue %s /anderes/laufwerk/abbild.img --fs-first --slow-ms 500", in.Path)
	failing := false

	switch in.Noise {
	case "klicken", "schleifen", "kratzen":
		add("STOPP", ui.T("Klicken/Schleifen deutet auf einen Kopf- oder Oberflächenschaden. Strom sofort trennen – jeder weitere Betrieb kann die Magnetschicht zerstören. Bei wichtigen Daten: Datenrettungslabor mit Reinraum, keine Software-Versuche."), "")
		failing = true
	case "piepen", "summen":
		add("STOPP", ui.T("Piepen/Summen ohne Hochlaufen: Motor oder Köpfe kleben (häufig nach Sturz). Nicht wiederholt einschalten – Datenrettungslabor."), "")
		failing = true
	}

	r := in.Smart
	if r == nil {
		if in.Info != nil && (in.Info.Transport == "usb" || in.Info.Removable) {
			add("WICHTIG", ui.T("SMART nicht lesbar – der USB-Adapter gibt die Werte vermutlich nicht weiter. Platte wenn möglich direkt per SATA/NVMe anschließen; bis dahin wie ein gefährdetes Laufwerk behandeln (zuerst ein Abbild)."), img)
		} else {
			add("WICHTIG", ui.T("SMART nicht lesbar – Zustand unbekannt. Wie ein gefährdetes Laufwerk behandeln: zuerst ein Abbild ziehen, dann mit dem Abbild arbeiten."), img)
		}
	} else {
		if r.CRCErrors > 0 {
			add("WICHTIG", ui.Tf("%d UDMA-CRC-Fehler: Übertragungsfehler an Kabel, Adapter oder Steckplatz – nicht an der Platte. Vor der Rettung Kabel/Adapter tauschen, sonst entstehen scheinbare Lesefehler.", r.CRCErrors), "")
		}
		bad := r.Pending + r.Uncorrect
		switch {
		case ssd && r.Health == "SCHLECHT":
			add("DRINGEND", ui.Tf("SSD meldet einen kritischen Zustand (%s). SSDs fallen oft ohne weitere Vorwarnung ganz aus – Daten jetzt kopieren, nichts mehr darauf schreiben.", strings.Join(r.Reasons, "; ")), img)
			failing = true
		case hdd && (bad > 0 || r.Reallocated > 0 || r.Health == "SCHLECHT"):
			add("DRINGEND", ui.Tf("Defekte Sektoren (%d schwebend, %d nicht korrigierbar, %d neu zugewiesen): Die Platte verschlechtert sich mit jeder Betriebsstunde. Sofort ein Abbild ziehen – zuerst Dateisystem und belegte Bereiche, langsame Stellen vorerst überspringen.", r.Pending, r.Uncorrect, r.Reallocated), img)
			failing = true
			if bad >= 100 || r.Health == "SCHLECHT" {
				add("WICHTIG", ui.T("Viele defekte Sektoren: direkt lesen (kurze Zeitgrenze statt minutenlanger Wiederholungen im Laufwerk) und hängende Platten automatisch aus- und einschalten."),
					fmt.Sprintf("fpt rescue %s /anderes/laufwerk/abbild.img --fs-first --direct --timeout-ms 2000 --retries 1 --power-cycle auto", in.Path))
			}
		case r.Health == "VORSICHT":
			add("WICHTIG", ui.Tf("SMART zeigt Auffälligkeiten (%s). Wichtige Daten zuerst sichern.", strings.Join(r.Reasons, "; ")), img)
		}
		if t := r.TemperatureC; (hdd && t >= 55) || (!hdd && t >= 70) {
			add("WICHTIG", ui.Tf("Temperatur %d °C – Laufwerk kühlen (Lüfter, frei liegend) und bei langen Rettungen Pausen einlegen.", t), "")
		}
	}

	if m := in.Map; m != nil && m.Size > 0 {
		t := m.Totals()
		done := t[rescue.Finished]
		badB := t[rescue.BadSector]
		open := t[rescue.NonTried] + t[rescue.NonTrimmed] + t[rescue.NonScraped]
		pct := float64(done) * 100 / float64(m.Size)
		switch {
		case open == 0 && badB == 0:
			add("OK", ui.T("Rettungskarte: vollständig gerettet. Ab jetzt nur noch mit dem Abbild arbeiten – das Laufwerk nicht weiter belasten."), "fpt undelete /anderes/laufwerk/abbild.img")
		case open > 0:
			add("HINWEIS", ui.Tf("Rettungskarte: %.2f %% gerettet, %s noch offen – mit demselben Befehl und derselben Mapdatei fortsetzen (setzt genau dort fort).", pct, ui.SI(open)), "")
		}
		if errs := m.Errors(); errs > 0 {
			if errs > 1000 && pct < 50 {
				add("DRINGEND", ui.Tf("%d Fehlerbereiche über die ganze Platte verteilt bei erst %.0f %% Fortschritt – typisch für einen schwachen Lesekopf. Jede Stunde Betrieb kann ihn ganz ausfallen lassen; bei wichtigen Daten jetzt ins Labor.", errs, pct), "")
				failing = true
			} else if badB > 0 {
				add("HINWEIS", ui.Tf("%d Fehlerbereiche (%s unlesbar). Weitere Versuche erst, wenn alles Lesbare gerettet ist: mehr Wiederholungen, rückwärts lesen.", errs, ui.SI(badB)),
					fmt.Sprintf("fpt rescue %s /anderes/laufwerk/abbild.img --retries 5 --reverse", in.Path))
			}
		}
	}

	if ssd {
		add("HINWEIS", ui.T("Gelöschte Dateien auf SSD: Nach dem Löschen gibt das Betriebssystem die Blöcke per TRIM frei – dort liefert die SSD meist nur noch Nullen. Papierkorb, Schattenkopien/Snapshots und Sicherungen zuerst prüfen."), "")
	}
	if failing && hdd {
		add("HINWEIS", ui.T("Nicht tun: kein chkdsk/fsck, keine Oberflächentests, nicht defragmentieren, nichts auf die Platte schreiben, nicht wiederholt ein- und ausschalten, nicht einfrieren."), "")
	}
	if r != nil && r.Health == "GUT" && in.Map == nil && !hasLevel(out, "STOPP", "DRINGEND", "WICHTIG") {
		add("OK", ui.T("SMART unauffällig. Gelöschte Dateien direkt suchen; bei unersetzlichen Daten trotzdem zuerst ein Abbild ziehen."), "fpt undelete "+in.Path)
	}
	// nach Dringlichkeit, sonst in Reihenfolge der Prüfung
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && adviceRank[out[j].Level] < adviceRank[out[j-1].Level]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func hasLevel(a []advice, levels ...string) bool {
	for _, x := range a {
		for _, l := range levels {
			if x.Level == l {
				return true
			}
		}
	}
	return false
}

func cmdAdvise(args []string) error {
	c := find("advise")
	fs := flags(c)
	mapFile := fs.String("map", "", "Mapdatei eines Rettungsvorgangs (fpt rescue / GNU ddrescue) mit auswerten")
	noise := fs.String("noise", "", "Geräusch des Laufwerks: keins, klicken, schleifen, piepen, summen")
	asJSON := fs.Bool("json", false, "Empfehlungen als JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	switch *noise {
	case "", "keins", "klicken", "schleifen", "kratzen", "piepen", "summen":
	default:
		return fmt.Errorf("--noise: keins, klicken, schleifen, piepen oder summen")
	}
	in := adviceInput{Path: pos[0], Noise: *noise}
	if simEnabled(pos[0]) {
		_, in.Info = openSim(pos[0])
	} else {
		in.Info = disk.InfoFor(pos[0])
	}
	if in.Noise == "" || in.Noise == "keins" { // bei mechanischen Geräuschen das Laufwerk nicht weiter ansprechen
		if d, err := openRead(pos[0], false); err == nil {
			in.Smart, in.SmartErr = smart.Read(d)
			if in.Smart != nil && in.Info.Size == 0 {
				in.Info.Size = d.Size()
			}
			d.Close()
		} else {
			in.SmartErr = err
		}
		if in.SmartErr != nil {
			in.Smart = nil
		}
	}
	if *mapFile != "" {
		size := int64(0)
		if in.Info != nil {
			size = in.Info.Size
		}
		m, err := rescue.LoadMap(*mapFile, size)
		if err != nil {
			return fmt.Errorf("Mapdatei: %v", err)
		}
		if m.Size == 0 && len(m.Regions) > 0 {
			m.Size = m.Regions[len(m.Regions)-1].End()
		}
		in.Map = m
	}
	out := adviseRescue(in)
	if *asJSON {
		printJSON(out)
		return nil
	}
	ui.Header(ui.Tf("Rettungsberater: %s", pos[0]))
	if in.Info != nil {
		ui.Printf("  Laufwerk: %s\n", describe(in.Info))
	}
	if in.Smart != nil {
		ui.Printf("  SMART:    %s\n", colorHealth(in.Smart.Health))
	}
	ui.Println()
	for _, a := range out {
		switch a.Level {
		case "STOPP", "DRINGEND":
			ui.Err("%s: %s", ui.T(a.Level), a.Text)
		case "WICHTIG":
			ui.Warn("%s", a.Text)
		case "OK":
			ui.OK("%s", a.Text)
		default:
			ui.Info("%s", a.Text)
		}
		if a.Cmd != "" {
			ui.Printf("      → %s\n", a.Cmd)
		}
	}
	return nil
}
