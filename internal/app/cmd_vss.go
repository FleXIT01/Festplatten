package app

import (
	"fmt"
	"os"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vss"
)

func init() {
	register(&command{name: "vss", aliases: []string{"schattenkopien"}, group: "Datenrettung",
		short: "Windows-Schattenkopien („Vorherige Versionen“) auflisten und als Quelle lesen",
		usage: `vss list QUELLE                 (NTFS-Partition, Image oder ganzes Laufwerk)
       Quelle in allen Befehlen: vss:QUELLE#N (1 = älteste), z. B.
         fpt undelete "vss:/dev/sdb2#1" --all --out frueherer-stand
         fpt image create "vss:laptop.img#2" stand-2.img`, run: cmdVSS})
}

func cmdVSS(args []string) error {
	c := find("vss")
	fs := flags(c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	if pos[0] != "list" && pos[0] != "liste" {
		return fmt.Errorf("unbekannter Unterbefehl %q (list)", pos[0])
	}
	d, err := disk.Open(pos[1], disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer d.Close()
	v, err := vss.OpenSource(d)
	if err != nil {
		return err
	}
	ui.Header("Schattenkopien")
	if len(v.Stores) == 0 {
		ui.Info("Schattenkopien sind eingerichtet, aber keine vorhanden")
		return nil
	}
	var rows [][]string
	for _, s := range v.Stores {
		rows = append(rows, []string{fmt.Sprint(s.Index), s.Created.Local().Format("02.01.2006 15:04"), ui.SI(s.VolumeSize), s.ID})
	}
	ui.Table(os.Stdout, []string{"Nr", "Erstellt", "Größe", "Kennung"}, rows)
	ui.Info("Dateien eines früheren Stands: fpt undelete \"vss:%s#%d\" --all --out ZIELORDNER", pos[1], v.Stores[0].Index)
	return nil
}
