package app

import (
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// „part shrink“: Dateisystem und Partition verkleinern (für das Klonen auf eine kleinere SSD).
// Nutzt die Systemwerkzeuge resize2fs (ext2/3/4) bzw. ntfsresize (NTFS) über ein Loop-Gerät, damit
// keine eigene, riskante Verkleinerung nötig ist. Nur Linux mit root.

func cmdPartShrink(c *command, pos []string, wr func() (disk.Device, *disk.Info, error)) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("Verkleinern gibt es nur unter Linux (resize2fs/ntfsresize); unter Windows die Datenträgerverwaltung, unter macOS Festplattendienstprogramm verwenden")
	}
	n, _ := strconv.Atoi(pos[2])
	target := ""
	for i := 3; i < len(pos); i++ {
		target = pos[i]
	}
	if target == "" {
		return fmt.Errorf("Zielgröße angeben, z. B. part shrink GERÄT %d 200G", n)
	}
	size, err := ui.ParseSize(target)
	if err != nil {
		return err
	}
	d, inf, err := wr()
	if err != nil {
		return err
	}
	defer d.Close()
	if d.IsFile() {
		return fmt.Errorf("Verkleinern braucht ein echtes Laufwerk (Loop-Gerät); bei Images zuerst mit losetup einbinden")
	}
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	var p *part.Partition
	for i := range t.Partitions {
		if t.Partitions[i].Index == n {
			p = &t.Partitions[i]
		}
	}
	if p == nil {
		return fmt.Errorf("Partition %d nicht gefunden", n)
	}
	ss := int64(t.SectorSize)
	off := int64(p.StartLBA) * ss
	cur := int64(p.Sectors()) * ss
	if size >= cur {
		return fmt.Errorf("Zielgröße (%s) ist nicht kleiner als die aktuelle Partition (%s)", ui.SI(size), ui.SI(cur))
	}
	fsType := ""
	if p.FS != nil {
		fsType = p.FS.Type
	}
	ui.Header("Partition verkleinern")
	ui.Printf("  Partition %d (%s): %s → %s\n", n, fsType, ui.SI(cur), ui.SI(size))
	for _, tool := range shrinkTools(fsType) {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("Werkzeug %q fehlt – für %s nötig (Paket e2fsprogs bzw. ntfs-3g)", tool, fsType)
		}
	}
	if !ui.ConfirmDestructive(fmt.Sprintf("Dateisystem und Partition %d auf %s verkleinern (vorher sichern!)", n, ui.SI(size)), "JA") {
		return fmt.Errorf("abgebrochen")
	}
	// Loop-Gerät über die Partition
	loop, err := losetupRegion(inf.Path, off, cur)
	if err != nil {
		return err
	}
	defer exec.Command("losetup", "-d", loop).Run()

	switch {
	case fsType == "ext2" || fsType == "ext3" || fsType == "ext4":
		if out, err := exec.Command("e2fsck", "-f", "-y", loop).CombinedOutput(); err != nil {
			// e2fsck liefert >0 auch bei korrigierten Fehlern; nur echte Abbrüche sind fatal
			if ec := exitCode(err); ec > 1 {
				return fmt.Errorf("e2fsck: %v\n%s", err, out)
			}
		}
		blocks := size / 4096
		if out, err := exec.Command("resize2fs", loop, fmt.Sprintf("%dk", blocks*4)).CombinedOutput(); err != nil {
			return fmt.Errorf("resize2fs: %v\n%s", err, out)
		}
	case fsType == "NTFS":
		// ntfsresize fragt sonst nach; --force und Größe in Bytes
		cmd := exec.Command("ntfsresize", "--force", "--size", strconv.FormatInt(size, 10), loop)
		cmd.Stdin = strings.NewReader("y\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("ntfsresize: %v\n%s", err, out)
		}
	default:
		return fmt.Errorf("Verkleinern für %q nicht unterstützt (nur ext2/3/4 und NTFS)", fsType)
	}
	exec.Command("losetup", "-d", loop).Run()

	// Partitionseintrag anpassen
	newSectors := (size + ss - 1) / ss
	p.EndLBA = p.StartLBA + uint64(newSectors) - 1
	if err := part.Write(d, t); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	ui.OK("Partition %d verkleinert auf %s. Jetzt passt der belegte Teil auf ein kleineres Laufwerk:", n, ui.SI(int64(p.Sectors())*ss))
	ui.Printf("  sudo fpt clone %s KLEINERES-LAUFWERK --used-only\n", inf.Path)
	return nil
}

func shrinkTools(fsType string) []string {
	switch fsType {
	case "ext2", "ext3", "ext4":
		return []string{"e2fsck", "resize2fs"}
	case "NTFS":
		return []string{"ntfsresize"}
	}
	return nil
}

// losetupRegion bindet einen Bereich eines Laufwerks als Loop-Gerät ein.
func losetupRegion(path string, off, size int64) (string, error) {
	out, err := exec.Command("losetup", "-f", "--show", "-o", strconv.FormatInt(off, 10), "--sizelimit", strconv.FormatInt(size, 10), path).Output()
	if err != nil {
		return "", fmt.Errorf("losetup: %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func exitCode(err error) int {
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}

var _ = fsx.Detect
