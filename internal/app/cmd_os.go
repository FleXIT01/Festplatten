package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/osdetect"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "os", aliases: []string{"system", "betriebssystem"}, group: "Laufwerke",
		short: "Zeigen, welches Betriebssystem auf einem Laufwerk installiert ist (Windows, Linux, macOS, Android)",
		usage: `os QUELLE [--part N] [--json]
       Liest je Partition: Windows (Version, Edition, Build, Computername, Installationsdatum),
       Linux (Distribution, Rechnername, Kernel), macOS (Version, Build), Android, Start- und
       Wiederherstellungspartitionen. Verschlüsselte Partitionen werden benannt (BitLocker → Windows,
       LUKS → Linux, FileVault → macOS); mit Kennwort (FPT_KEY) werden sie entsperrt und gelesen.
       Liest nur – schreibt nichts.`, run: cmdOS})
}

// osPart ist das Ergebnis für eine Partition.
type osPart struct {
	Index   int               `json:"partition,omitempty"`
	Offset  int64             `json:"offset"`
	Size    int64             `json:"size,omitempty"`
	FS      string            `json:"filesystem,omitempty"`
	Label   string            `json:"label,omitempty"`
	Systems []osdetect.Result `json:"systems,omitempty"`
	Note    string            `json:"note,omitempty"`
}

func cmdOS(args []string) error {
	c := find("os")
	fs := flags(c)
	partN := fs.Int("part", 0, "nur diese Partition")
	asJSON := fs.Bool("json", false, "Ergebnis als JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *asJSON {
		ui.Quiet = true
	}
	src, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer src.Close()
	parts, err := detectOS(src, *partN)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(parts)
		return nil
	}
	var found []string
	for _, p := range parts {
		head := p.label()
		switch {
		case len(p.Systems) > 0:
			for i, s := range p.Systems {
				if i == 0 {
					ui.Printf("%s\n", head)
				}
				s.Name = ui.T(s.Name)
				ui.OK("%s", s.Title())
				for _, d := range s.Details {
					ui.Printf("      %s: %s\n", ui.T(d.K), trList(d.V))
				}
				if s.Family != "boot" && s.Family != "recovery" {
					found = append(found, s.Title())
				}
			}
		case p.Note != "":
			ui.Printf("%s\n", head)
			ui.Info("%s", p.Note)
		}
	}
	ui.Printf("\n")
	if len(found) == 0 {
		ui.Info("Kein Betriebssystem gefunden – reines Datenlaufwerk, leer, oder verschlüsselt (siehe oben).")
	} else {
		ui.OK("Auf dem Laufwerk: %s", strings.Join(countSame(found), " · "))
	}
	return nil
}

func (p osPart) label() string {
	var b []string
	if p.FS != "" {
		b = append(b, p.FS)
	}
	if p.Label != "" {
		b = append(b, "„"+p.Label+"“")
	}
	if p.Size > 0 {
		b = append(b, ui.SI(p.Size))
	}
	if p.Index > 0 {
		return ui.T("Partition") + fmt.Sprintf(" %d (%s)", p.Index, strings.Join(b, ", "))
	}
	return strings.Join(b, ", ")
}

// detectOS wertet jede Partition (bzw. das ganze Laufwerk ohne Tabelle) aus.
func detectOS(src disk.Device, partN int) ([]osPart, error) {
	r := disk.NewAlignedReader(src)
	var parts []osPart
	t, err := part.Read(src)
	if err != nil || len(t.Partitions) == 0 && t.Kind != "gpt" && t.Kind != "mbr" {
		p := osPart{Size: src.Size()}
		if inf := fsx.Detect(r, 0); inf != nil {
			p.FS, p.Label = inf.Type, inf.Label
		}
		inspectOS(src, r, 0, &p)
		return []osPart{p}, nil
	}
	found := false
	for _, tp := range t.Partitions {
		if partN != 0 && tp.Index != partN {
			continue
		}
		found = true
		off := int64(tp.StartLBA) * int64(t.SectorSize)
		p := osPart{Index: tp.Index, Offset: off, Size: int64(tp.Sectors()) * int64(t.SectorSize), FS: tp.TypeName}
		if tp.FS != nil {
			p.FS, p.Label = tp.FS.Type, tp.FS.Label
		}
		if tp.FS == nil {
			if strings.Contains(tp.TypeName, "Speicherplätze") {
				p.Note = ui.T("Windows-Speicherpool – Systeme darin mit „fpt os spaces:PLATTE1+PLATTE2#NAME“ prüfen (Datenträger: fpt spaces show)")
			} else if !noFSExpected(tp) {
				p.Note = ui.T("kein bekanntes Dateisystem")
			}
		} else {
			inspectOS(src, r, off, &p)
		}
		parts = append(parts, p)
	}
	if partN != 0 && !found {
		return nil, fmt.Errorf("Partition %d gibt es nicht", partN)
	}
	return parts, nil
}

// encHint: was eine verschlüsselte Partition vermutlich enthält.
var encHint = map[string]string{
	"BitLocker": "BitLocker-verschlüsselt – vermutlich Windows. Zum Lesen den Wiederherstellungsschlüssel als Kennwort angeben (FPT_KEY).",
	"LUKS1":     "LUKS-verschlüsselt – vermutlich Linux. Zum Lesen das Kennwort angeben (FPT_KEY).",
	"LUKS2":     "LUKS-verschlüsselt – vermutlich Linux. Zum Lesen das Kennwort angeben (FPT_KEY).",
}

func inspectOS(src disk.Device, r fsx.ReaderAt, off int64, p *osPart) {
	inf := fsx.Detect(r, off)
	if inf == nil {
		return
	}
	if inf.Encrypted && (inf.Type == "BitLocker" || strings.HasPrefix(inf.Type, "LUKS")) {
		if !haveKey() {
			p.Note = ui.T(encHint[inf.Type])
			return
		}
		v, err := fde.Unlock(src, off)
		if err != nil {
			p.Note = ui.T(encHint[inf.Type]) + " – " + err.Error()
			return
		}
		r, off = disk.NewAlignedReader(v), 0
		if i := fsx.Detect(r, 0); i != nil {
			p.FS = inf.Type + " → " + i.Type
		}
	}
	switch inf.Type {
	case "LVM2-PV":
		p.Note = ui.T("Linux-LVM – Systeme darin mit „fpt os lvm:GERÄT#VOLUME“ prüfen (Volumes: fpt lvm show)")
		return
	case "Linux-RAID":
		p.Note = ui.T("Linux-RAID-Mitglied – das RAID als Quelle angeben (raid:md:MITGLIED1,MITGLIED2,…)")
		return
	case "swap", "Linux-Swap":
		return
	}
	l, err := fsx.OpenBrowse(r, off)
	if err != nil {
		if !strings.Contains(err.Error(), "nicht unterstützt") {
			p.Note = err.Error()
		}
		return
	}
	if a, ok := l.(*fsx.APFS); ok {
		inspectAPFS(a, p)
		return
	}
	res, err := osdetect.Inspect(l)
	if err != nil {
		p.Note = err.Error()
		return
	}
	p.Systems = res
}

// inspectAPFS durchsucht alle Volumes eines APFS-Containers (macOS: System, Daten, Preboot …).
func inspectAPFS(a *fsx.APFS, p *osPart) {
	encrypted := 0
	for _, v := range a.VolumeList() {
		if err := a.SelectVolume(v.Index); err != nil {
			continue
		}
		if a.Encrypted() {
			if !haveKey() || a.Unlock(os.Getenv("FPT_KEY")) != nil {
				encrypted++
				continue
			}
		}
		res, err := osdetect.Inspect(a)
		if err != nil {
			continue
		}
		for _, s := range res {
			dup := false
			for _, o := range p.Systems {
				dup = dup || o.Title() == s.Title()
			}
			if !dup {
				if s.Family == "macos" && v.Name != "" {
					s.Details = append(s.Details, osdetect.KV{K: "Volume", V: v.Name})
				}
				p.Systems = append(p.Systems, s)
			}
		}
	}
	if len(p.Systems) == 0 && encrypted > 0 {
		p.Note = ui.T("FileVault-verschlüsselt – vermutlich macOS. Zum Lesen das Kennwort angeben (FPT_KEY).")
	}
}

// trList übersetzt jeden Eintrag einer mit „, “ getrennten Liste einzeln (z. B. die Starteinträge).
func trList(v string) string {
	parts := strings.Split(v, ", ")
	for i, p := range parts {
		parts[i] = ui.T(p)
	}
	return strings.Join(parts, ", ")
}

// countSame fasst gleiche Einträge zusammen („macOS … (2×)“), Reihenfolge bleibt.
func countSame(list []string) []string {
	n := map[string]int{}
	var order []string
	for _, x := range list {
		if n[x] == 0 {
			order = append(order, x)
		}
		n[x]++
	}
	for i, x := range order {
		if n[x] > 1 {
			order[i] = fmt.Sprintf("%s (%d×)", x, n[x])
		}
	}
	return order
}
