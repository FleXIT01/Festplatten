package app

import (
	"errors"
	"fmt"
	"os"

	"github.com/flexit01/festplatten/internal/photos"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "photos", aliases: []string{"fotos"}, group: "Datenrettung",
		short: "Gerettete Fotos nach Aufnahmedatum sortieren und Duplikate finden",
		usage: `photos sort QUELLE ZIEL [--move] [--keep-dups]   (Fotos nach Aufnahmedatum in Jahr/Monat einsortieren)
       photos dups ORDNER [--delete]                   (inhaltsgleiche Dateien finden, optional löschen)
       „sort“ kopiert standardmäßig (–-move verschiebt) und überspringt Duplikate (--keep-dups behält sie).`,
		run: cmdPhotos})
}

func cmdPhotos(args []string) error {
	c := find("photos")
	fs := flags(c)
	move := fs.Bool("move", false, "verschieben statt kopieren")
	keepDups := fs.Bool("keep-dups", false, "beim Sortieren Duplikate behalten")
	del := fs.Bool("delete", false, "bei dups: alle bis auf die erste Datei jeder Gruppe löschen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	switch pos[0] {
	case "sort", "sortieren":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		return photosSort(pos[1], pos[2], *move, !*keepDups)
	case "dups", "duplikate":
		return photosDups(pos[1], *del)
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (sort, dups)", pos[0])
}

// photoWarnings: eine Meldung je Art von photos.Problem.
var photoWarnings = [...]string{
	photos.Ordner:    ui.N("Ordner nicht lesbar: %s (%v)"),
	photos.Datei:     ui.N("Datei nicht lesbar: %s (%v)"),
	photos.Speichern: ui.N("Datei nicht gespeichert: %s (%v)"),
	photos.Original:  ui.N("Kopiert, aber Original nicht gelöscht: %s (%v)"),
}

func photosSort(src, dst string, move, dedup bool) error {
	ui.Header("Fotos sortieren")
	if _, err := os.Stat(src); err != nil {
		return err
	}
	ui.Info("Lese Aufnahmedatum und ordne nach Jahr/Monat …")
	var n [len(photoWarnings)]int
	r, err := photos.SortByDate(src, dst, move, dedup, stopped, func(p photos.Problem) {
		n[p.Art]++
		ui.Warn(photoWarnings[p.Art], p.Path, p.Err)
	})
	if errors.Is(err, photos.ErrStopped) {
		return fmt.Errorf("abgebrochen – schon einsortierte Fotos: %d", r.Moved)
	}
	if err != nil {
		return fmt.Errorf("abgebrochen, das Ziel ist voll oder nicht beschreibbar (schon einsortiert: %d): %w", r.Moved, err)
	}
	done := ui.N("Fotos kopiert: %d, nach %s")
	if move {
		done = ui.N("Fotos verschoben: %d, nach %s")
	}
	report := ui.OK
	if n != [len(photoWarnings)]int{} {
		report = ui.Info // kein Haken, wenn etwas fehlt
	}
	report(done, r.Moved, dst)
	if r.Dated > 0 {
		ui.Info("Mit Aufnahmedatum: %d", r.Dated)
	}
	if r.NoDate > 0 {
		ui.Info("Ohne Aufnahmedatum, nach Dateidatum einsortiert: %d", r.NoDate)
	}
	if r.Skipped > 0 {
		ui.Info("Übersprungene Duplikate: %d", r.Skipped)
	}
	for _, e := range r.Examples {
		ui.Printf("  z. B. %s\n", e)
	}
	if n != [len(photoWarnings)]int{} {
		return fmt.Errorf("unvollständig, die Gründe stehen oben – Ordner nicht gelesen: %d, Dateien nicht gelesen oder gespeichert: %d, Originale nicht gelöscht: %d",
			n[photos.Ordner], n[photos.Datei]+n[photos.Speichern], n[photos.Original])
	}
	return nil
}

func photosDups(root string, del bool) error {
	ui.Header("Doppelte Dateien")
	p := ui.NewCount("Prüfe", 0)
	var problems []photos.Problem
	var n [len(photoWarnings)]int
	groups, err := photos.FindDuplicates(root, func(done, total int) {
		if total > 0 {
			p.SetOf("Prüfe", int64(done), int64(total))
		}
	}, stopped, func(pr photos.Problem) { problems = append(problems, pr) })
	p.Finish()
	for _, pr := range problems { // erst nach der Fortschrittsanzeige
		n[pr.Art]++
		ui.Warn(photoWarnings[pr.Art], pr.Path, pr.Err)
	}
	if err != nil {
		return err
	}
	var wasted int64
	var deleted, left int
	for _, g := range groups {
		wasted += g.Size * int64(len(g.Files)-1)
		ui.Printf("  %s × %d (%s je)\n", trunc(g.Files[0], 60), len(g.Files), ui.SI(g.Size))
		for _, f := range g.Files[1:] {
			ui.Printf("      = %s\n", f)
			if !del {
				continue
			}
			if stopped() {
				return fmt.Errorf("abgebrochen – Duplikate gelöscht: %d", deleted)
			}
			switch err := photos.RemoveDuplicate(g.Files[0], f); {
			case err == nil:
				deleted++
			case errors.Is(err, photos.ErrSameFile):
				ui.Info("Nicht gelöscht, dieselbe Datei unter zweitem Namen: %s", f)
			default:
				left++
				ui.Warn("Nicht gelöscht: %s (%v)", f, err)
			}
		}
	}
	complete := len(problems) == 0 && left == 0
	report := ui.OK
	if !complete {
		report = ui.Info
	}
	switch {
	case len(groups) == 0:
		report("Keine Duplikate gefunden.")
	default:
		report("Gruppen: %d, %s mehrfach belegt", len(groups), ui.SI(wasted))
		if del {
			report("Duplikate gelöscht: %d (je Gruppe die erste Datei behalten)", deleted)
		} else {
			ui.Info("Mit --delete werden je Gruppe alle bis auf die erste Datei gelöscht.")
		}
	}
	if !complete {
		return fmt.Errorf("unvollständig, die Gründe stehen oben – Ordner nicht gelesen: %d, Dateien nicht gelesen: %d, Duplikate nicht gelöscht: %d",
			n[photos.Ordner], n[photos.Datei], left)
	}
	return nil
}
