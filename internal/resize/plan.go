// Package resize plant und führt den Umbau von Partitionen aus: verkleinern, vergrößern und verschieben,
// jeweils samt Dateisystem. Der Ablauf ist so gebaut, dass ein Abbruch (auch Stromausfall) an jeder
// Stelle fortgesetzt werden kann: Daten werden in Stücken verschoben, die nie ihre eigene Quelle
// überschreiben, und jeder Fortschritt wird erst nach dem Schreiben auf Platte im Journal vermerkt.
package resize

import (
	"errors"
	"fmt"
	"github.com/flexit01/festplatten/internal/ui"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/part"
)

// ErrProbeSpace: Der Probelauf lief aus dem Platz für die Schattenkopie – das Laufwerk ist unverändert, der
// Umbau aber nicht vorab erprobt.
// ErrNoTools: das nötige Programm fehlt auf diesem System.
var ErrNoTools = errors.New("Werkzeug fehlt")

var ErrProbeSpace = errors.New("zu wenig Platz für die Schattenkopie – Probelauf nicht zu Ende geführt")

// Arten der Schritte.
const (
	StepShrink = "verkleinern"  // Dateisystem verkleinern, dann Tabelleneintrag kürzen
	StepMove   = "verschieben"  // Daten verschieben, Startsektor im Dateisystem anpassen, Tabelleneintrag setzen
	StepGrow   = "vergroessern" // Tabelleneintrag verlängern, dann Dateisystem vergrößern
	StepCheck  = "pruefen"      // Dateisystem am Ende prüfen
)

// Geom ist die Lage einer Partition in Sektoren (Ende inklusive).
type Geom struct {
	Index int    `json:"index"`
	Start uint64 `json:"start"`
	End   uint64 `json:"end"`
}

// Sectors liefert die Anzahl Sektoren.
func (g Geom) Sectors() uint64 { return g.End - g.Start + 1 }

// PartInfo beschreibt eine Partition vor dem Umbau.
type PartInfo struct {
	Geom
	FS    string `json:"fs,omitempty"`
	Label string `json:"label,omitempty"`
	Type  string `json:"type,omitempty"`
}

// Step ist ein Schritt des Umbaus.
type Step struct {
	Kind  string `json:"kind"`
	Index int    `json:"index"`
	FS    string `json:"fs,omitempty"`
	From  Geom   `json:"from"` // Lage vor dem Schritt
	To    Geom   `json:"to"`   // Lage nach dem Schritt
	// Verschieben: Prüfsumme des Inhalts vor dem ersten Schreiben (leer = noch nicht berechnet oder abgeschaltet)
	Hash string `json:"hash,omitempty"`
}

// Text beschreibt den Schritt in einem Satz.
func (s Step) Text(ss int) string {
	size := func(g Geom) string { return humanBytes(int64(g.Sectors()) * int64(ss)) }
	fs := s.FS
	if fs == "" {
		fs = ui.T("unbekanntes Dateisystem")
	}
	switch s.Kind {
	case StepShrink:
		return fmt.Sprintf(ui.T("Partition %d (%s) verkleinern: %s → %s"), s.Index, fs, size(s.From), size(s.To))
	case StepGrow:
		return fmt.Sprintf(ui.T("Partition %d (%s) vergrößern: %s → %s"), s.Index, fs, size(s.From), size(s.To))
	case StepMove:
		dir := ui.T("nach hinten")
		dist := s.To.Start - s.From.Start
		if s.To.Start < s.From.Start {
			dir, dist = ui.T("nach vorn"), s.From.Start-s.To.Start
		}
		return fmt.Sprintf(ui.T("Partition %d (%s, %s) %s um %s verschieben"), s.Index, fs, size(s.From), dir, humanBytes(int64(dist)*int64(ss)))
	case StepCheck:
		return fmt.Sprintf(ui.T("Partition %d (%s) prüfen"), s.Index, fs)
	}
	return s.Kind
}

// Plan ist der vollständige, gespeicherte Umbau eines Laufwerks.
type Plan struct {
	Version    int        `json:"version"`
	Device     string     `json:"device"`
	DiskBytes  int64      `json:"disk_bytes"`
	SectorSize int        `json:"sector_size"`
	Kind       string     `json:"kind"`
	DiskID     string     `json:"disk_id"`
	Before     []PartInfo `json:"before"`
	After      []Geom     `json:"after"`
	Steps      []Step     `json:"steps"`
	Warnings   []string   `json:"warnings,omitempty"`
}

// Want ist die gewünschte Lage einer Partition; 0 heißt „unverändert“.
type Want struct {
	Index   int
	Start   uint64 // Startsektor (0 = bleibt)
	Sectors uint64 // Größe in Sektoren (0 = bleibt)
}

// Caps: was ein Dateisystem kann.
type Caps struct {
	Shrink, Grow bool
}

// FSCaps liefert, was fpt mit einem Dateisystem kann. Verschieben geht immer (Rohkopie).
func FSCaps(fs string) Caps {
	if c, ok := osCaps[normFS(fs)]; ok {
		return c
	}
	switch normFS(fs) {
	case "ext2", "ext3", "ext4", "ntfs", "btrfs", "linux-swap", "fat32", "fat16", "vfat", "exfat":
		return Caps{true, true}
	case "xfs":
		return Caps{false, true}
	}
	return Caps{}
}

// osCaps: Dateisysteme, die nur auf einem bestimmten System mit dessen Werkzeugen gehen (macOS: HFS+, APFS).
var osCaps = map[string]Caps{}

func normFS(fs string) string { return strings.ToLower(strings.TrimSpace(fs)) }

// DiskID kennzeichnet die Tabelle (GPT-GUID bzw. MBR-Signatur).
func DiskID(t *part.Table) string {
	if t.Kind == "gpt" {
		return "gpt:" + t.DiskGUID.String()
	}
	return fmt.Sprintf("mbr:%08x", t.MBRSig)
}

// NewPlan prüft die Wünsche gegen die Tabelle und legt die Schritte in sicherer Reihenfolge fest.
// minSize liefert die kleinstmögliche Größe eines Dateisystems in Byte (nil = nicht prüfen).
func NewPlan(device string, diskBytes int64, t *part.Table, wants []Want, minSize func(p part.Partition) (int64, error)) (*Plan, error) {
	if t.Kind != "gpt" && t.Kind != "mbr" {
		return nil, fmt.Errorf("keine Partitionstabelle (GPT oder MBR) gefunden")
	}
	ss := uint64(t.SectorSize)
	align := uint64(part.Align) / ss
	if align == 0 {
		align = 1
	}
	pl := &Plan{Version: 1, Device: device, DiskBytes: diskBytes, SectorSize: t.SectorSize, Kind: t.Kind, DiskID: DiskID(t)}
	byIdx := map[int]part.Partition{}
	for _, p := range t.Partitions {
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
			continue // erweiterte Partition (Behälter) – wird beim Schreiben neu gebildet
		}
		info := PartInfo{Geom: Geom{p.Index, p.StartLBA, p.EndLBA}, Type: p.TypeName}
		if p.FS != nil {
			info.FS, info.Label = p.FS.Type, p.FS.Label
		}
		pl.Before = append(pl.Before, info)
		byIdx[p.Index] = p
	}
	after := map[int]Geom{}
	for _, b := range pl.Before {
		after[b.Index] = b.Geom
	}
	for _, w := range wants {
		p, ok := byIdx[w.Index]
		if !ok {
			return nil, fmt.Errorf("Partition %d gibt es nicht", w.Index)
		}
		g := after[w.Index]
		n := g.Sectors()
		if w.Start != 0 {
			g.Start = w.Start
		}
		if w.Sectors != 0 {
			n = w.Sectors
		}
		g.End = g.Start + n - 1
		changedSize := n != p.Sectors()
		moved := g.Start != p.StartLBA
		if !changedSize && !moved {
			continue
		}
		if p.Logical {
			return nil, fmt.Errorf("Partition %d ist eine logische Partition (MBR) – die werden nicht umgebaut; vorher in GPT umwandeln (fpt part convert GERÄT gpt)", w.Index)
		}
		if p.TypeID == "bios" || strings.Contains(strings.ToLower(p.TypeName), "bios boot") {
			return nil, fmt.Errorf("Partition %d ist eine BIOS-Boot-Partition – GRUB merkt sich ihre Lage, sie darf nicht verschoben oder verändert werden", w.Index)
		}
		if moved && g.Start%align != 0 {
			return nil, fmt.Errorf("Partition %d: neuer Anfang (Sektor %d) ist nicht auf 1 MiB ausgerichtet", w.Index, g.Start)
		}
		if g.Start < t.FirstUsable || g.End > t.LastUsable || g.End < g.Start {
			return nil, fmt.Errorf("Partition %d: neue Lage (Sektor %d–%d) liegt außerhalb des nutzbaren Bereichs (%d–%d)", w.Index, g.Start, g.End, t.FirstUsable, t.LastUsable)
		}
		fs := ""
		if p.FS != nil {
			fs = p.FS.Type
		}
		c := FSCaps(fs)
		if n < p.Sectors() && !c.Shrink {
			return nil, fmt.Errorf("Partition %d (%s) kann fpt nicht verkleinern – nur verschieben%s", w.Index, fsName(fs), capsHint(fs))
		}
		if n > p.Sectors() && !c.Grow {
			return nil, fmt.Errorf("Partition %d (%s) kann fpt nicht vergrößern – nur verschieben%s", w.Index, fsName(fs), capsHint(fs))
		}
		if n < p.Sectors() && minSize != nil {
			min, err := minSize(p)
			if err != nil {
				return nil, fmt.Errorf("Partition %d: kleinste mögliche Größe nicht ermittelbar: %v", w.Index, err)
			}
			if int64(n)*int64(ss) < min {
				return nil, fmt.Errorf("Partition %d: %s ist zu klein – das Dateisystem braucht mindestens %s", w.Index, humanBytes(int64(n)*int64(ss)), humanBytes(min))
			}
		}
		if moved && t.Kind == "mbr" && normFS(fs) == "ntfs" {
			pl.Warnings = append(pl.Warnings, fmt.Sprintf("Partition %d (NTFS, MBR): Windows merkt sich auf MBR-Laufwerken die Lage seiner Partitionen – startet Windows danach nicht, die Windows-Startreparatur ausführen (fpt bootrepair).", w.Index))
		}
		after[w.Index] = g
	}
	// Endlage: keine Überschneidungen
	var final []Geom
	for _, b := range pl.Before {
		final = append(final, after[b.Index])
	}
	sort.Slice(final, func(i, j int) bool { return final[i].Start < final[j].Start })
	for i := 1; i < len(final); i++ {
		if final[i].Start <= final[i-1].End {
			return nil, fmt.Errorf("Partitionen %d und %d würden sich überschneiden", final[i-1].Index, final[i].Index)
		}
	}
	pl.After = final
	pl.Steps = orderSteps(pl.Before, after)
	if len(pl.Steps) == 0 {
		return nil, fmt.Errorf("nichts zu tun – die gewünschte Aufteilung entspricht der jetzigen")
	}
	if !feasible(pl.Steps) {
		return nil, fmt.Errorf("Umbau in dieser Form nicht möglich: die Partitionen würden sich beim Verschieben gegenseitig blockieren – in mehreren Schritten umbauen")
	}
	return pl, nil
}

func fsName(fs string) string {
	if fs == "" {
		return "unbekanntes Dateisystem"
	}
	return fs
}

func capsHint(fs string) string {
	switch normFS(fs) {
	case "fat12":
		return " (FAT12: nur verschieben)"
	case "bitlocker", "luks", "luks1", "luks2", "veracrypt":
		return " (verschlüsselt: erst entsperren bzw. im System selbst verkleinern)"
	case "apfs", "hfs+", "hfsx":
		return " (unter macOS mit dem Festplattendienstprogramm)"
	}
	return ""
}

// orderSteps legt die Reihenfolge fest: erst verkleinern (an Ort und Stelle), dann verschieben – jeweils
// nur, wenn das Ziel frei ist –, dann vergrößern, zuletzt prüfen.
func orderSteps(before []PartInfo, after map[int]Geom) []Step {
	var steps []Step
	cur := map[int]Geom{}
	fsOf := map[int]string{}
	for _, b := range before {
		cur[b.Index] = b.Geom
		fsOf[b.Index] = b.FS
	}
	changed := map[int]bool{}
	for _, b := range before {
		a := after[b.Index]
		if a.Sectors() < b.Sectors() {
			to := Geom{b.Index, b.Start, b.Start + a.Sectors() - 1}
			steps = append(steps, Step{Kind: StepShrink, Index: b.Index, FS: b.FS, From: b.Geom, To: to})
			cur[b.Index] = to
			changed[b.Index] = true
		}
	}
	pending := map[int]bool{}
	for _, b := range before {
		if after[b.Index].Start != b.Start {
			pending[b.Index] = true
		}
	}
	for len(pending) > 0 {
		progress := false
		var idx []int
		for i := range pending {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for _, i := range idx {
			c := cur[i]
			dst := Geom{i, after[i].Start, after[i].Start + c.Sectors() - 1}
			blocked := false
			for j, o := range cur {
				if j != i && dst.Start <= o.End && o.Start <= dst.End {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			steps = append(steps, Step{Kind: StepMove, Index: i, FS: fsOf[i], From: c, To: dst})
			cur[i] = dst
			delete(pending, i)
			changed[i] = true
			progress = true
		}
		if !progress {
			steps = append(steps, Step{Kind: "blockiert"})
			return steps
		}
	}
	for _, b := range before {
		a := after[b.Index]
		if a.Sectors() > b.Sectors() {
			c := cur[b.Index]
			steps = append(steps, Step{Kind: StepGrow, Index: b.Index, FS: b.FS, From: c, To: Geom{b.Index, c.Start, c.Start + a.Sectors() - 1}})
			changed[b.Index] = true
		}
	}
	for _, b := range before {
		if changed[b.Index] && FSCheckable(b.FS) {
			steps = append(steps, Step{Kind: StepCheck, Index: b.Index, FS: b.FS, From: after[b.Index], To: after[b.Index]})
		}
	}
	return steps
}

func feasible(steps []Step) bool {
	for _, s := range steps {
		if s.Kind == "blockiert" {
			return false
		}
	}
	return true
}

// FSCheckable: Dateisysteme, die fpt nach dem Umbau prüfen kann.
func FSCheckable(fs string) bool {
	switch normFS(fs) {
	case "ext2", "ext3", "ext4", "ntfs", "xfs", "btrfs", "fat32", "fat16", "fat12", "vfat", "exfat":
		return true
	}
	_, ok := osCaps[normFS(fs)] // HFS+/APFS unter macOS
	return ok
}

func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}
