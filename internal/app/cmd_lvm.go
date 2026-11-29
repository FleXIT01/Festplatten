package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/lvm"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "lvm", group: "Datenrettung",
		short: "Linux-LVM2 lesen (auch Synology SHR, QNAP): Volumegruppen und logische Volumes anzeigen",
		usage: `lvm show PV [PV …]                         (Volumegruppe, logische Volumes, fehlende PVs)
       Quelle in allen Befehlen: lvm:PV1+PV2#VOLUME, z. B.
         fpt undelete "lvm:/dev/sdb3+/dev/sdc3#volume_1" --out gerettet
         fpt image create "lvm:raid:md:/dev/sdb5,/dev/sdc5#volume_1" volume.img   (Synology SHR: LVM auf md-RAID)
       Unterstützt: linear, gestreift, Spiegel (raid1/mirror); nicht: Thin-Volumes, RAID 5/6 innerhalb von LVM`, run: cmdLVM})
}

func cmdLVM(args []string) error {
	c := find("lvm")
	fs := flags(c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	if pos[0] != "show" && pos[0] != "anzeigen" {
		return fmt.Errorf("unbekannter Unterbefehl %q (show)", pos[0])
	}
	var devs []disk.Device
	defer func() {
		for _, d := range devs {
			d.Close()
		}
	}()
	for _, p := range pos[1:] {
		d, err := openRead(p, false)
		if err != nil {
			return err
		}
		devs = append(devs, d)
	}
	vg, err := lvm.Open(devs, pos[1:])
	if err != nil {
		return err
	}
	ui.Header(fmt.Sprintf("LVM-Volumegruppe %s", vg.Name))
	ui.Printf("  Extent-Größe: %s, %d PV(s)\n", ui.IEC(vg.ExtentSize), len(vg.PVs))
	if m := vg.Missing(); len(m) > 0 {
		ui.Warn("fehlende PVs: %s – Volumes darauf sind nicht lesbar; alle PVs der Gruppe angeben", strings.Join(m, ", "))
	}
	spec := "lvm:" + strings.Join(pos[1:], "+")
	var rows [][]string
	for _, n := range vg.Visible() {
		lv := vg.LVs[n]
		types := map[string]bool{}
		for _, s := range lv.Segments {
			types[s.Type] = true
		}
		var tl []string
		for t := range types {
			tl = append(tl, t)
		}
		status := "lesbar"
		if _, err := vg.Volume(n); err != nil {
			status = err.Error()
		}
		rows = append(rows, []string{n, ui.SI(lv.Extents * vg.ExtentSize), strings.Join(tl, ","), fmt.Sprint(len(lv.Segments)), status})
	}
	ui.Table(os.Stdout, []string{"Volume", "Größe", "Art", "Segmente", "Status"}, rows)
	if len(rows) > 0 {
		ui.Info("Verwenden z. B.: fpt undelete \"%s#%s\" --out ZIELORDNER", spec, vg.Visible()[0])
	}
	return nil
}

// lvmHint: Ist die Quelle ein LVM-PV, nennt der Hinweis die passende lvm:-Angabe.
func lvmHint(d disk.Device, path string) string {
	if _, err := lvm.ReadPV(d); err == nil {
		return fmt.Sprintf("%s ist ein LVM-PV – Volumes anzeigen mit 'fpt lvm show %s', dann Quelle \"lvm:%s#VOLUME\"", path, path, path)
	}
	return ""
}
