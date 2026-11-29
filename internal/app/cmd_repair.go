package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/repair"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "repair", aliases: []string{"reparieren"}, group: "Datenrettung",
		short: "Abgeschnittene/beschädigte Bilder und Videos reparieren (JPEG, PNG, MP4)",
		usage: "repair DATEI|ORDNER [--out ZIEL] \n" +
			"       Repariert abgeschnittene Aufnahmen (häufig nach Datenrettung): JPEG und PNG bekommen ihre\n" +
			"       Abschlussmarke, Müll vor dem Bildanfang wird entfernt, bei MP4 die Atom-Länge korrigiert.\n" +
			"       Ohne --out werden reparierte Dateien neben das Original gelegt (…-repariert.ext).",
		run: cmdRepair})
}

func cmdRepair(args []string) error {
	c := find("repair")
	fs := flags(c)
	out := fs.String("out", "", "Zielordner (ohne: neben das Original)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	var files []string
	for _, p := range pos {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			ents, _ := os.ReadDir(p)
			for _, e := range ents {
				if !e.IsDir() {
					files = append(files, filepath.Join(p, e.Name()))
				}
			}
		} else {
			files = append(files, p)
		}
	}
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
	}
	var ok, rep, fail int
	for _, f := range files {
		target := strings.TrimSuffix(f, filepath.Ext(f)) + "-repariert" + filepath.Ext(f)
		if *out != "" {
			target = filepath.Join(*out, filepath.Base(f))
		}
		r, err := repair.Repair(f, target)
		if err != nil {
			continue // kein reparierbares Format – still überspringen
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
		_ = target
	}
	ui.OK("%d Mediendateien geprüft, %d repariert", ok, rep)
	if ok == 0 {
		return fmt.Errorf("keine reparierbare Datei gefunden (JPEG, PNG, MP4)")
	}
	return nil
}
