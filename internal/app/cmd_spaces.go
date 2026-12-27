package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/spaces"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "spaces", group: "Datenrettung",
		short: "Windows-Speicherplätze (Storage Spaces) lesen: Pool und virtuelle Datenträger anzeigen",
		usage: `spaces show PLATTE [PLATTE …]              (Pool, Datenträger, Ausfallsicherheit, fehlende Platten)
       Quelle in allen Befehlen: spaces:PLATTE1+PLATTE2#NAME, z. B.
         fpt undelete "spaces:/dev/sdb+/dev/sdc+/dev/sdd#Daten" --out gerettet
         fpt image create "spaces:disk1.img+disk2.img#Daten" daten.img
       Unterstützt: einfach, Spiegel (2- und 3-fach), einfache Parität; fehlt eine Platte, liest fpt aus der Kopie bzw. der Parität.
       Nicht: doppelte Parität, Speicherebenen (Tiering). Bei Parität hält Windows frisch geschriebene Daten zuerst
       im Schreibprotokoll – was dort noch nicht verteilt wurde, fehlt beim Lesen mit fpt.
       Nur lesend – am Pool wird nichts verändert.`, run: cmdSpaces})
}

func cmdSpaces(args []string) error {
	c := find("spaces")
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
	p, err := spaces.Open(devs, pos[1:])
	if err != nil {
		return err
	}
	name := p.Name
	if name == "" {
		name = p.GUID
	}
	ui.Header(ui.Tf("Speicherpool %s", name))
	ui.Printf("  %s\n", ui.Tf("Angegebene Platten: %d von %d", len(p.Members), len(p.Members)+len(p.Missing())))
	if m := p.Missing(); len(m) > 0 {
		ui.Warn("fehlende Platten: %s", strings.Join(m, ", "))
	}
	spec := "spaces:" + strings.Join(pos[1:], "+")
	var rows [][]string
	for _, s := range p.Visible() {
		status := ui.T("lesbar")
		if err := p.Status(s); err != nil {
			status = ui.TE(err.Error())
		}
		rows = append(rows, []string{ui.Raw(s.Name), ui.SI(s.Size), ui.T(s.Resiliency.String()), fmt.Sprint(s.Columns), status})
	}
	ui.Table(os.Stdout, []string{ui.T("Datenträger"), ui.T("Größe"), ui.T("Ausfallsicherheit"), ui.T("Spalten"), ui.T("Status")}, rows)
	for _, s := range p.Visible() {
		if s.Resiliency == spaces.Parity {
			ui.Info("Parität: Was Windows noch im Schreibprotokoll hält (frisch geschriebene, kleine Datenmengen), liest fpt nicht mit – gerettete Dateien prüfen")
			break
		}
	}
	for _, s := range p.Visible() {
		if p.Status(s) == nil {
			ui.Info("Verwenden z. B.: fpt undelete \"%s#%s\" --out ZIELORDNER", spec, s.Name)
			break
		}
	}
	return nil
}

// spacesHint: Ist die Quelle eine Platte eines Speicherpools, nennt der Hinweis den Weg dorthin.
func spacesHint(d disk.Device, path string) string {
	if spaces.IsMember(d) {
		return ui.Tf("%s gehört zu einem Windows-Speicherpool – mit 'fpt spaces show %s …' (alle Platten des Pools) anzeigen, dann Quelle \"spaces:PLATTE1+PLATTE2#NAME\"", path, path)
	}
	return ""
}
