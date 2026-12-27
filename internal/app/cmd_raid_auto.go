package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/raid"
	"github.com/flexit01/festplatten/internal/ui"
)

// raidAuto liest die md-Metadaten der angegebenen Mitglieder (Partitionen/Images), gruppiert sie nach
// Verbund-UUID, sortiert sie nach ihrer Rolle und baut die fertige „raid:md:…“-Angabe. Fehlende
// Mitglieder werden als „missing“ eingesetzt; danach wird beurteilt, ob der Verbund lesbar ist.
func raidAuto(members []string) error {
	if len(members) == 0 {
		return fmt.Errorf("Mitglieder angeben, z. B. fpt raid auto /dev/sdb3 /dev/sdc3 /dev/sdd3")
	}
	type member struct {
		name string
		md   *raid.MDInfo
	}
	groups := map[string][]member{}
	var order []string
	for _, name := range members {
		d, err := disk.Open(name, disk.OpenOptions{})
		if err != nil {
			ui.Warn("%s: %v", name, err)
			continue
		}
		md, err := raid.ReadMD(d)
		d.Close()
		if err != nil {
			ui.Warn("%s: kein md-Superblock – übersprungen", name)
			continue
		}
		if _, ok := groups[md.UUID]; !ok {
			order = append(order, md.UUID)
		}
		groups[md.UUID] = append(groups[md.UUID], member{name, md})
	}
	if len(groups) == 0 {
		return fmt.Errorf("keine RAID-Mitglieder mit Metadaten gefunden (ohne Metadaten: fpt raid detect …)")
	}
	for _, uuid := range order {
		ms := groups[uuid]
		md := ms[0].md
		ui.Header(fmt.Sprintf("RAID-Verbund %s", shortUUID(uuid)))
		ui.Printf("  Name: %s   Level: RAID %d   Mitglieder: %d   Chunk: %s\n", md.Name, md.Level, md.RaidDisks, ui.SI(md.Chunk))
		// nach Rolle einsortieren
		slots := make([]string, md.RaidDisks)
		for i := range slots {
			slots[i] = "missing"
		}
		present := 0
		for _, m := range ms {
			if m.md.Role >= 0 && m.md.Role < md.RaidDisks {
				slots[m.md.Role] = m.name
				present++
				ui.Printf("    Rolle %d: %s (Events %d)\n", m.md.Role, m.name, m.md.Events)
			} else {
				ui.Printf("    Ersatz/defekt: %s\n", m.name)
			}
		}
		missing := md.RaidDisks - present
		spec := "raid:md:" + strings.Join(slots, ",")
		tol := redundancy(md.Level)
		switch {
		case missing == 0:
			ui.OK("Vollständig – zusammensetzbar.")
		case missing <= tol:
			ui.Warn("Fehlende Mitglieder: %d – RAID %d verkraftet bis zu %d. Degradiert lesbar.", missing, md.Level, tol)
		default:
			ui.Err("Fehlende Mitglieder: %d – RAID %d verkraftet nur %d. Nicht vollständig rekonstruierbar.", missing, md.Level, tol)
		}
		ui.Printf("\n  Zusammensetzen/retten:\n    %s\n", ui.Cyan(spec))
		ui.Printf("    fpt undelete \"%s\" --out gerettet\n    fpt image create \"%s\" verbund.img\n", spec, spec)
	}
	return nil
}

func redundancy(level int) int {
	switch level {
	case 1, 5, 10:
		return 1
	case 6:
		return 2
	}
	return 0
}

func shortUUID(u string) string {
	if len(u) > 12 {
		return u[:12] + "…"
	}
	return u
}

var _ = sort.Strings
