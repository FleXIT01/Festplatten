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
		usage: `photos sort QUELLE ZIEL [--move] [--keep-dups]   (Fotos nach Jahr/Monat aus EXIF einsortieren)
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
		ui.Header("Fotos sortieren")
		ui.Info("Lese Aufnahmedatum (EXIF) und ordne nach Jahr/Monat …")
		r, err := photos.SortByDate(pos[1], pos[2], *move, !*keepDups, stopped)
		if errors.Is(err, photos.ErrStopped) {
			return fmt.Errorf("abgebrochen – %d Fotos sind schon einsortiert", r.Moved)
		}
		if err != nil {
			return err
		}
		verb := "kopiert"
		if *move {
			verb = "verschoben"
		}
		ui.OK("%d Fotos %s nach %s", r.Moved, verb, pos[2])
		if r.NoDate > 0 {
			ui.Info("%d ohne EXIF-Datum – nach Dateidatum einsortiert", r.NoDate)
		}
		if r.Skipped > 0 {
			ui.Info("%d Duplikate übersprungen", r.Skipped)
		}
		for _, e := range r.Examples {
			ui.Printf("  z. B. %s\n", e)
		}
		return nil

	case "dups", "duplikate":
		ui.Header("Doppelte Dateien")
		p := ui.NewProgress("Prüfe", 0)
		groups, err := photos.FindDuplicates(pos[1], func(done, total int) {
			if total > 0 {
				p.Reset("Prüfe", int64(total))
				p.Set(int64(done))
			}
		}, stopped)
		p.Finish()
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			ui.OK("Keine Duplikate gefunden.")
			return nil
		}
		var wasted int64
		var deleted int
		for _, g := range groups {
			wasted += g.Size * int64(len(g.Files)-1)
			ui.Printf("  %s × %d (%s je)\n", trunc(g.Files[0], 60), len(g.Files), ui.SI(g.Size))
			for _, f := range g.Files[1:] {
				ui.Printf("      = %s\n", f)
				if *del {
					if err := os.Remove(f); err == nil {
						deleted++
					}
				}
			}
		}
		ui.OK("%d Gruppen, %s mehrfach belegt", len(groups), ui.SI(wasted))
		if *del {
			ui.OK("%d Duplikate gelöscht (je Gruppe die erste Datei behalten)", deleted)
		} else {
			ui.Info("Mit --delete werden je Gruppe alle bis auf die erste Datei gelöscht.")
		}
		return nil
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (sort, dups)", pos[0])
}
