package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/raid"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "raid", group: "Datenrettung",
		short: "RAID 0/1/4/5/6/10/JBOD rekonstruieren – auch ohne Metadaten und mit fehlenden Platten",
		usage: `raid auto MITGLIED ...                     (per md-Metadaten gruppieren und zusammensetzen)
       raid detect GERÄT|IMAGE ... [missing]    (Parameter automatisch ermitteln, auch ohne Metadaten)
       raid show SPEZ                            (zusammengesetztes RAID prüfen)
       SPEZ = raid:LEVEL,CHUNK,LAYOUT[,off=OFFSET]:MITGLIED1,MITGLIED2,…   (fehlendes Mitglied: missing)
              raid:md:MITGLIED1,…  (Linux-md/Synology/QNAP-Metadaten verwenden)
       Beispiele: fpt raid detect /dev/sdb /dev/sdc /dev/sdd
                  fpt undelete "raid:5,64K,ls:/dev/sdb,missing,/dev/sdd" --out gerettet
                  fpt image create "raid:md:a.img,b.img,c.img" raid.img`, run: cmdRaid})
}

func cmdRaid(args []string) error {
	c := find("raid")
	fs := flags(c)
	levels := fs.String("levels", "", "nur diese Ebenen probieren, z. B. 5,6")
	chunks := fs.String("chunks", "", "nur diese Chunkgrößen, z. B. 64K,128K")
	top := fs.Int("top", 5, "Anzahl angezeigter Kandidaten")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	switch pos[0] {
	case "detect", "erkennen":
		var devs []disk.Device
		var names []string
		for _, p := range pos[1:] {
			names = append(names, p)
			if p == "missing" || p == "fehlt" {
				devs = append(devs, nil)
				continue
			}
			d, err := disk.Open(p, disk.OpenOptions{})
			if err != nil {
				return err
			}
			defer d.Close()
			devs = append(devs, d)
		}
		o := raid.DetectOptions{Top: *top, Stop: &Stop}
		for _, l := range listFlag(*levels) {
			var v int
			fmt.Sscanf(l, "%d", &v)
			o.Levels = append(o.Levels, v)
		}
		for _, ch := range listFlag(*chunks) {
			v, err := ui.ParseSize(ch)
			if err != nil {
				return err
			}
			o.Chunks = append(o.Chunks, v)
		}
		p := ui.NewCount("Suche", 1)
		o.Progress = func(d, t int64) { p.SetOf("Suche", d, t) }
		cands, notes, err := raid.Detect(devs, names, o)
		p.Finish()
		for _, n := range notes {
			ui.Info("%s", n)
		}
		if err != nil {
			return err
		}
		ui.Header("Wahrscheinlichste RAID-Konfigurationen")
		for i, cd := range cands {
			spec := specOf(cd.Config)
			mark := ""
			if i == 0 {
				mark = ui.Green(ui.T(" ← beste"))
			}
			ui.Printf("\n%d) Punkte %d: %s%s\n   %s\n   %s\n", i+1, cd.Score, raidText(cd.Config), mark, ui.Cyan(spec), ui.Dim(raidReasons(cd.Why)))
		}
		ui.Printf("\nVerwenden mit z. B.: fpt part show \"%s\"\n", specOf(cands[0].Config))
	case "auto", "automatisch":
		return raidAuto(pos[1:])
	case "show", "anzeigen":
		d, err := disk.Open(pos[1], disk.OpenOptions{})
		if err != nil {
			return err
		}
		defer d.Close()
		rd, ok := d.(*raid.Device)
		if !ok {
			return fmt.Errorf("keine RAID-Angabe")
		}
		ui.Printf("  %s\n  Kapazität: %s\n", raidText(rd.Config()), ui.SI(rd.Size()))
		s, why := raid.Score(rd)
		ui.Printf("  Plausibilität: %d (%s)\n", s, raidReasons(why))
		return cmdPart([]string{"show", pos[1]})
	default:
		return fmt.Errorf("unbekannter Unterbefehl %q (auto, detect, show)", pos[0])
	}
	return nil
}

// raidText beschreibt die Zusammenstellung in der gewählten Sprache.
func raidText(c *raid.Config) string { return raidReasons(strings.Split(c.String(), ", ")) }

// raidReasons übersetzt jede Begründung für sich („+6 beide FAT-Kopien identisch“): Als ein Satz passt keine Vorlage.
func raidReasons(why []string) string {
	out := make([]string, len(why))
	for i, w := range why {
		points, text := "", w
		if k := strings.IndexByte(w, ' '); k > 0 && (w[0] == '+' || w[0] == '-') {
			points, text = w[:k+1], w[k+1:]
		}
		out[i] = points + ui.TE(text)
	}
	return strings.Join(out, ", ")
}

func specOf(c *raid.Config) string {
	opts := []string{}
	switch c.Level {
	case -1:
		opts = append(opts, "jbod")
	default:
		opts = append(opts, fmt.Sprint(c.Level))
	}
	if c.Level == 0 || c.Level >= 4 {
		opts = append(opts, fmt.Sprintf("%dK", c.Chunk>>10))
	}
	if c.Level == 4 || c.Level == 5 || c.Level == 6 {
		opts = append(opts, raid.LayoutName(c.Layout))
	}
	if len(c.DataOffset) > 0 && c.DataOffset[0] > 0 {
		opts = append(opts, fmt.Sprintf("off=%dS", c.DataOffset[0]/512))
	}
	return "raid:" + strings.Join(opts, ",") + ":" + strings.Join(c.Names, ",")
}

var _ = os.Stdout
