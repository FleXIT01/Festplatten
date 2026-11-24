package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "unlock", aliases: []string{"entsperren", "decrypt"}, group: "Datenrettung",
		short: "BitLocker (Vista–Win11) und LUKS1/2 entschlüsseln – Analyse oder entschlüsseltes Image",
		usage: `unlock QUELLE [--part N | --offset BYTES] [--out ENTSCHLÜSSELT.img] [--info]
       Schlüssel: Eingabe (verdeckt), oder Umgebungsvariable FPT_KEY / FPT_KEYFILE (.BEK)
       BitLocker: Kennwort, 48-stelliger Wiederherstellungsschlüssel oder .BEK-Datei
       Direkt in anderen Befehlen nutzbar: fpt undelete "crypt:/dev/sdb#2" --out gerettet`, run: cmdUnlock})
}

func cmdUnlock(args []string) error {
	c := find("unlock")
	fs := flags(c)
	partN := fs.Int("part", 0, "Partitionsnummer")
	offS := fs.String("offset", "", "Offset des verschlüsselten Volumes")
	out := fs.String("out", "", "entschlüsseltes Image schreiben (.img/.img.gz/.vhd)")
	info := fs.Bool("info", false, "nur Verschlüsselungsinfos anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	d, err := disk.Open(pos[0], disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer d.Close()
	var off int64
	switch {
	case *offS != "":
		if off, err = ui.ParseSize(*offS); err != nil {
			return err
		}
	case *partN > 0:
		if off, err = fde.ResolveOffset(d, fmt.Sprintf("#%d", *partN)); err != nil {
			return err
		}
	default:
		// erste verschlüsselte Partition suchen
		if !fde.IsLUKS(d, 0) && !fde.IsBitLocker(d, 0) {
			if t, err := part.Read(d); err == nil {
				for _, p := range t.Partitions {
					o := int64(p.StartLBA) * int64(t.SectorSize)
					if fde.IsLUKS(d, o) || fde.IsBitLocker(d, o) {
						off = o
						ui.Info("Verschlüsselte Partition %d gefunden", p.Index)
						break
					}
				}
			}
		}
	}
	if *info {
		switch {
		case fde.IsBitLocker(d, off):
			inf, err := fde.InspectBitLocker(d, off)
			if err != nil {
				return err
			}
			fmt.Printf("  BitLocker v%d\n  Verfahren: %s\n  Beschreibung: %s\n  Schutzarten: %s\n", inf.Version, fde.MethodName(inf.Method), inf.Description, strings.Join(inf.Protectors, ", "))
		case fde.IsLUKS(d, off):
			fmt.Println("  LUKS-Container (Details nach Entsperren)")
		default:
			return fmt.Errorf("keine Verschlüsselung bei Offset %d gefunden", off)
		}
		return nil
	}
	v, err := fde.Unlock(d, off)
	if err != nil {
		return err
	}
	ui.OK("%s – entschlüsselte Größe %s", v.Info, ui.SI(v.Size()))
	if *out == "" {
		t, err := part.Read(v)
		if err == nil {
			printTable(t)
		}
		ui.Info("Inhalt nutzen: fpt undelete \"crypt:%s#…\" bzw. --out DATEI.img für ein entschlüsseltes Image", pos[0])
		return nil
	}
	if strings.HasSuffix(strings.ToLower(*out), ".vhd") {
		return fmt.Errorf("für VHD bitte 'fpt image create crypt:… ziel.vhd' verwenden")
	}
	p := ui.NewProgress("Entschlüsseln", v.Size())
	res, err := imaging.CreateImage(v, *out, imaging.Options{Compress: strings.HasSuffix(*out, ".gz"), Progress: p, Stop: &Stop}, &imaging.Meta{Tool: "fpt unlock", Source: v.Path(), Size: v.Size(), SectorSize: 512})
	if err != nil {
		return err
	}
	ui.OK("Entschlüsseltes Image: %s (%s, SHA-256 %s)", *out, ui.SI(res.Bytes), res.SHA256)
	return nil
}
