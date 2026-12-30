package app

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "bootrepair", aliases: []string{"startreparatur", "bootfix-win"}, group: "Partitionen",
		short: "Windows-Startreparatur: Startdateien und Startmenü (BCD) wiederherstellen (z. B. nach Klonen oder MBR→GPT)",
		usage: `bootrepair GERÄT [--apply]
       Prüft, ob Windows davon starten kann, bei UEFI und BIOS. Mit --apply legt fpt fehlende oder beschädigte Startdateien
       und das Startmenü (BCD) neu an, auch wenn die EFI-Partition zerstört ist. Die Dateien kommen aus dem Windows-Ordner
       auf dem Laufwerk, Internet braucht es keines. Zurücknehmen: fpt sysrepair GERÄT --undo.
       Reparieren geht nur unter Linux mit root, am einfachsten vom fpt-Live-Stick.`,
		run: cmdBootRepair})
}

func cmdBootRepair(args []string) error {
	c := find("bootrepair")
	fs := flags(c)
	apply := fs.Bool("apply", false, "Startdateien und Startmenü wiederherstellen (Linux, root)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *apply || runtime.GOOS == "linux" && os.Geteuid() == 0 && runtime.GOARCH == "amd64" {
		return repairWindowsBoot(pos[0], *apply)
	}
	d, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	ui.Header("Windows-Startreparatur")
	var esp, win *part.Partition
	for i := range t.Partitions {
		p := &t.Partitions[i]
		off := int64(p.StartLBA) * int64(t.SectorSize)
		isEFI := strings.EqualFold(p.TypeID, "C12A7328-F81F-11D2-BA4B-00A0C93EC93B") || p.Type == 0xEF
		if p.FS != nil && (p.FS.Type == "FAT32" || p.FS.Type == "FAT16") && (isEFI || p.FS.Label == "EFI" || p.FS.Label == "SYSTEM") {
			esp = p
		} else if isEFI {
			esp = p
		}
		if p.FS != nil && p.FS.Type == "NTFS" && hasWindows(d, off) {
			win = p
		}
	}
	if esp != nil {
		ui.OK("EFI-Systempartition: Partition %d (%s)", esp.Index, ui.SI(int64(esp.Sectors())*int64(t.SectorSize)))
	} else {
		ui.Warn("Keine EFI-Systempartition gefunden – bei UEFI/Windows 11 nötig. Mit „fpt part add GERÄT --size 300M --type efi --format fat32“ anlegen.")
	}
	if win != nil {
		ui.OK("Windows-Partition: Partition %d", win.Index)
	} else {
		ui.Warn("Keine Windows-Partition (NTFS mit \\Windows) gefunden.")
	}
	if esp == nil || win == nil {
		return fmt.Errorf("Startreparatur nicht möglich – ESP und Windows-Partition nötig")
	}
	// bootmgfw.efi aus dem Windows-Dateisystem lesen
	winOff := int64(win.StartLBA) * int64(t.SectorSize)
	boot, err := readWindowsFile(d, winOff, "/Windows/Boot/EFI/bootmgfw.efi")
	if err != nil {
		ui.Warn("bootmgfw.efi auf der Windows-Partition nicht gefunden (%v) – Windows-Installation prüfen.", err)
	} else {
		ui.Info("bootmgfw.efi gefunden (%s).", ui.SI(int64(len(boot))))
	}
	ui.Info("Genau untersuchen und reparieren geht mit Administratorrechten unter Linux, am einfachsten vom fpt-Live-Stick: fpt bootrepair %s --apply", pos[0])
	return nil
}

func hasWindows(d disk.Device, off int64) bool {
	n, err := fsx.OpenNTFS(disk.NewAlignedReader(d), off)
	if err != nil {
		return false
	}
	list, _ := n.List(false, nil)
	for _, f := range list {
		if strings.EqualFold(f.Path, "/Windows") || strings.EqualFold(f.Path, "/Windows/System32") {
			return true
		}
	}
	return false
}

func readWindowsFile(d disk.Device, off int64, path string) ([]byte, error) {
	n, err := fsx.OpenNTFS(disk.NewAlignedReader(d), off)
	if err != nil {
		return nil, err
	}
	list, err := n.List(false, nil)
	if err != nil {
		return nil, err
	}
	for _, f := range list {
		if strings.EqualFold(f.Path, path) {
			var buf bytes.Buffer
			if err := n.Recover(f, &buf); err != nil {
				return nil, err
			}
			return buf.Bytes(), nil
		}
	}
	return nil, fmt.Errorf("%s nicht gefunden", path)
}
