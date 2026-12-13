//go:build windows

package app

import (
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/resize"
	"github.com/flexit01/festplatten/internal/ui"
)

var rePhysDrive = regexp.MustCompile(`(?i)physicaldrive(\d+)$`)

// windowsResize verkleinert bzw. vergrößert Partitionen mit den Bordmitteln von Windows
// (Resize-Partition). Windows passt dabei das Dateisystem (NTFS, ReFS) selbst an; Verschieben kann
// Windows nicht – dafür das fpt-Live-System verwenden.
func windowsResize(dev string, t *part.Table, wants []resize.Want, o umbauOpts) error {
	m := rePhysDrive.FindStringSubmatch(dev)
	if m == nil {
		return fmt.Errorf("unter Windows das Laufwerk als \\\\.\\PhysicalDriveN angeben")
	}
	num := m[1]
	ss := uint64(t.SectorSize)
	var steps []string
	type job struct {
		off, size uint64
		idx       int
	}
	var jobs []job
	for _, w := range wants {
		var p *part.Partition
		for i := range t.Partitions {
			if t.Partitions[i].Index == w.Index {
				p = &t.Partitions[i]
			}
		}
		if p == nil {
			return fmt.Errorf("Partition %d gibt es nicht", w.Index)
		}
		if w.Start != 0 && w.Start != p.StartLBA {
			return fmt.Errorf("Verschieben kann Windows nicht – dafür das fpt-Live-System verwenden")
		}
		if w.Sectors == 0 || w.Sectors == p.Sectors() {
			continue
		}
		verb := "vergrößern"
		if w.Sectors < p.Sectors() {
			verb = "verkleinern"
		}
		steps = append(steps, fmt.Sprintf("Partition %d mit Windows-Bordmitteln %s: %s → %s", w.Index, verb, ui.SI(int64(p.Sectors()*ss)), ui.SI(int64(w.Sectors*ss))))
		jobs = append(jobs, job{p.StartLBA * ss, w.Sectors * ss, w.Index})
	}
	if len(jobs) == 0 {
		return fmt.Errorf("nichts zu tun – die gewünschte Aufteilung entspricht der jetzigen")
	}
	if o.asJSON {
		printJSON(map[string]interface{}{"steps": steps, "layout": layoutOf(dev, t), "windows": true})
		return nil
	}
	ui.Println(ui.Bold("Geplanter Umbau:"))
	for i, s := range steps {
		ui.Printf("  %d. %s\n", i+1, s)
	}
	if o.dryRun {
		ui.OK("Nur angezeigt (--dry-run) – nichts verändert.")
		return nil
	}
	if !ui.Confirm("Jetzt ausführen? (vorher eine Datensicherung wird dringend empfohlen)") {
		return fmt.Errorf("abgebrochen")
	}
	for _, j := range jobs {
		script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$p = Get-Partition -DiskNumber %s | Where-Object { $_.Offset -eq %d }
if (-not $p) { throw 'Partition nicht gefunden' }
$s = Get-PartitionSupportedSize -DiskNumber %s -PartitionNumber $p.PartitionNumber
$n = [UInt64]%d
if ($n -gt $s.SizeMax -and ($n - $s.SizeMax) -lt 4MB) { $n = $s.SizeMax }
if ($n -lt $s.SizeMin) { throw ('zu klein - mindestens ' + $s.SizeMin + ' Byte') }
if ($n -gt $s.SizeMax) { throw ('zu groß - höchstens ' + $s.SizeMax + ' Byte') }
Resize-Partition -DiskNumber %s -PartitionNumber $p.PartitionNumber -Size $n
Write-Output ('OK ' + $n)`, num, j.off, num, j.size, num)
		out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
		s := strings.TrimSpace(string(out))
		if err != nil {
			return fmt.Errorf("Partition %d: Windows meldet: %s", j.idx, s)
		}
		if f := strings.Fields(s); len(f) == 2 && f[0] == "OK" {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			ui.OK("Partition %d ist jetzt %s groß.", j.idx, ui.SI(n))
		}
	}
	return nil
}
