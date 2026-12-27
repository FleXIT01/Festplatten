package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/repair"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "repair", aliases: []string{"reparieren"}, group: "Datenrettung",
		short: "Beschädigte Bilder, Videos und Archive reparieren (JPEG, PNG, MP4/MOV, ZIP/Office)",
		usage: "repair DATEI|ORDNER [--out ZIEL] [--ref REFERENZ.mp4]\n" +
			"       Repariert abgeschnittene Aufnahmen (häufig nach Datenrettung): JPEG und PNG bekommen ihre\n" +
			"       Abschlussmarke, Müll vor dem Bildanfang wird entfernt, bei MP4 die Atom-Länge korrigiert.\n" +
			"       Teilrettung: JPEG mit Neustartmarken – nur beschädigte Abschnitte werden grau, der Rest bleibt\n" +
			"       unverändert; PNG und ungepackte ZIP-Einträge – einzelne gekippte Bits über die CRC-32 zurück;\n" +
			"       ZIP/docx/xlsx/… – alle Einträge mit stimmender Prüfsumme in ein neues Archiv (auch ohne Verzeichnis).\n" +
			"       --ref: Videos ohne Index (Kamera/Handy beim Filmen ausgegangen) mit einer heilen Aufnahme\n" +
			"       desselben Geräts mit denselben Einstellungen neu aufbauen (H.264/HEVC, PCM-Ton).\n" +
			"       Ohne --out werden reparierte Dateien neben das Original gelegt (…-repariert.ext).",
		run: cmdRepair})
}

func cmdRepair(args []string) error {
	c := find("repair")
	fs := flags(c)
	out := fs.String("out", "", "Zielordner (ohne: neben das Original)")
	refFile := fs.String("ref", "", "heile Referenzaufnahme desselben Geräts (MP4/MOV) – baut fehlende Video-Indizes neu auf")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	files, unreadable, err := repairInputs(pos)
	if err != nil {
		return err
	}
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
	}
	if *refFile != "" {
		if _, err := os.Stat(*refFile); err != nil {
			return fmt.Errorf("Referenz: %v", err)
		}
	}
	var ok, rep, fail, broken int
	for _, f := range files {
		if stopped() {
			return fmt.Errorf("abgebrochen – Mediendateien geprüft: %d, repariert: %d", ok, rep)
		}
		target := strings.TrimSuffix(f, filepath.Ext(f)) + "-repariert" + filepath.Ext(f)
		if *out != "" {
			target = filepath.Join(*out, filepath.Base(f))
		}
		if *refFile != "" && repair.NeedsIndex(f) {
			info, err := repair.RebuildMP4(f, *refFile, target)
			if err != nil {
				ui.Warn("%s: %v", filepath.Base(f), err)
				if disk.SaysFull(err) {
					return fmt.Errorf("abgebrochen – Mediendateien geprüft: %d, repariert: %d: %w", ok, rep, err)
				}
				fail++
				continue
			}
			ok++
			rep++
			reorder := ""
			if info.Reordered {
				reorder = ui.T(", B-Frames geordnet")
			}
			ui.Printf("  %s  [%s] %s\n", filepath.Base(f), info.Codec, ui.Tf("Index neu aufgebaut: Bilder: %d (Schlüsselbilder: %d), %.1f s%s", info.Frames, info.Keyframes, info.Seconds, reorder))
			switch {
			case info.AudioSamples > 0:
				ui.Printf("      %s\n", ui.T("Ton (PCM) übernommen"))
			case info.AudioNote != "":
				ui.Printf("      %s\n", info.AudioNote)
			}
			ui.Printf("      → %s\n", target)
			continue
		}
		r, err := repair.Repair(f, target)
		if errors.Is(err, repair.ErrFormat) {
			continue // still überspringen
		}
		if err != nil {
			ui.Err("%s: %v", filepath.Base(f), err)
			if disk.SaysFull(err) {
				return fmt.Errorf("abgebrochen – %d Mediendateien geprüft, %d repariert: %w", ok, rep, err)
			}
			broken++
			continue
		}
		ok++
		status := ui.T("unverändert")
		if r.Repaired {
			rep++
			status = ui.T("repariert")
		}
		openable := ui.T("nein")
		if r.Openable {
			openable = ui.T("ja")
		}
		if !r.Openable && r.Repaired {
			fail++
		}
		ui.Printf("  %s  [%s] %s  (%s, öffenbar: %s)\n", filepath.Base(f), r.Kind, status, r.Action, openable)
	}
	err = repairResult(ok, rep, fail, broken, *refFile != "")
	if unreadable > 0 { // was darin liegt, wurde nicht geprüft
		return fmt.Errorf("Nicht lesbare Ordner: %d, die Gründe stehen oben", unreadable)
	}
	return err
}

// repairResult meldet das Ergebnis; ohne eine einzige geprüfte Datei gibt es keinen Haken.
func repairResult(ok, rep, fail, broken int, withRef bool) error {
	if ok > 0 {
		ui.OK("Mediendateien geprüft: %d, repariert: %d", ok, rep)
	}
	if broken > 0 {
		return fmt.Errorf("Nicht bearbeitbare Dateien: %d, die Gründe stehen oben", broken)
	}
	if ok == 0 && withRef && fail > 0 {
		return fmt.Errorf("Video-Index ließ sich nicht neu aufbauen (siehe oben)")
	}
	if ok == 0 {
		return fmt.Errorf("keine reparierbare Datei gefunden (JPEG, PNG, MP4, ZIP/Office)")
	}
	return nil
}

// repairInputs liefert die angegebenen Dateien, bei Ordnern deren Dateien (ohne Unterordner), und die Zahl der
// Ordner, die sich nicht (vollständig) lesen ließen.
func repairInputs(pos []string) (files []string, unreadable int, err error) {
	for _, p := range pos {
		st, err := os.Stat(p)
		if err != nil {
			return nil, 0, err
		}
		if st.IsDir() {
			ents, err := os.ReadDir(p)
			if err != nil {
				ui.Err("Ordner nicht lesbar: %s (%v)", p, err)
				unreadable++
			}
			for _, e := range ents {
				if !e.IsDir() {
					files = append(files, filepath.Join(p, e.Name()))
				}
			}
		} else {
			files = append(files, p)
		}
	}
	return files, unreadable, nil
}
