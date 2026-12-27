package app

import (
	"encoding/csv"
	"fmt"
	"github.com/flexit01/festplatten/internal/csvsafe"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/dbrec"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "dbrecover", aliases: []string{"db-retten"}, group: "Datenrettung",
		short: "Beschädigte Datenbanken auslesen (SQLite) – rettet Datensätze, die ein Treiber ablehnt",
		usage: `dbrecover DATEI.sqlite [--out tabelle.csv] [--max 0]
       Liest alle Tabellenseiten einer SQLite-Datei (auch bei zerstörtem Schema) und gibt die Datensätze
       aus. Für Outlook-PST/OST und Exchange-EDB die ganze Datei per „fpt carve“/„fpt undelete“ retten und
       im jeweiligen Programm öffnen.`,
		run: cmdDBRecover})
}

func cmdDBRecover(args []string) error {
	c := find("dbrecover")
	fs := flags(c)
	out := fs.String("out", "", "Ergebnis als CSV speichern (sonst kurze Übersicht)")
	max := fs.Int("max", 0, "höchstens so viele Datensätze (0 = alle)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if err := disk.GuardOutput(*out); err != nil { // vor der Arbeit: Ausgabe auf ein Laufwerk nur mit vollen Rechten
		return err
	}
	res, err := dbrec.RecoverSQLite(pos[0], *max)
	if err != nil {
		return err
	}
	ui.Header("SQLite-Rettung")
	ui.Printf("  Seitengröße: %d   Seiten: %d   gerettete Datensätze: %d\n", res.PageSize, res.Pages, len(res.Rows))
	if len(res.Tables) > 0 {
		var names []string
		for n := range res.Tables {
			names = append(names, n)
		}
		ui.Info("Gefundene Tabellen/Indizes: %s", strings.Join(names, ", "))
	}
	if *out != "" {
		if err := writeFileWith(*out, func(f *os.File) error {
			w := csv.NewWriter(f)
			for _, r := range res.Rows {
				_ = w.Write(csvsafe.Row(append([]string{fmt.Sprint(r.Page), fmt.Sprint(r.RowID)}, r.Values...)))
			}
			w.Flush()
			return w.Error()
		}); err != nil {
			return err
		}
		ui.OK("Datensätze geschrieben: %d, nach %s (Spalten: Seite, RowID, Werte …)", len(res.Rows), *out)
		return nil
	}
	shown := 0
	for _, r := range res.Rows {
		if shown >= 20 {
			ui.Info("… (%d weitere – mit --out als CSV speichern)", len(res.Rows)-shown)
			break
		}
		ui.Printf("  [%d] %s\n", r.RowID, trunc(strings.Join(r.Values, " | "), 100))
		shown++
	}
	if len(res.Rows) == 0 {
		return fmt.Errorf("keine Datensätze lesbar")
	}
	return nil
}
