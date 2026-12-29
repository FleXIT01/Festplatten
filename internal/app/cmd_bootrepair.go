package app

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "bootrepair", aliases: []string{"startreparatur", "bootfix-win"}, group: "Partitionen",
		short: "Windows-Startreparatur: EFI-Bootdateien wiederherstellen (z. B. nach Klonen oder MBR→GPT)",
		usage: `bootrepair GERÄT [--apply]
       Findet die EFI-Systempartition (ESP) und die Windows-Partition, prüft die Boot-Dateien und stellt
       bei Bedarf bootmgfw.efi an den Standard- und Ausweichpfad der ESP wieder her (--apply, Linux+root).
       Den BCD-Speicher baut nur Windows selbst neu auf: in der Wiederherstellung „bcdboot C:\Windows“.`,
		run: cmdBootRepair})
}

func cmdBootRepair(args []string) error {
	c := find("bootrepair")
	fs := flags(c)
	apply := fs.Bool("apply", false, "Bootdateien tatsächlich wiederherstellen (Linux, root)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	var d disk.Device
	if *apply {
		d, _, err = openForWrite(pos[0], false, false)
	} else {
		d, err = openRead(pos[0], false)
	}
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
	if !*apply {
		ui.Info("Mit --apply wird bootmgfw.efi auf die ESP geschrieben (Standardpfad \\EFI\\Microsoft\\Boot\\ und Ausweichpfad \\EFI\\BOOT\\bootx64.efi).")
		ui.Info("Danach den BCD-Speicher in der Windows-Wiederherstellung neu aufbauen: bcdboot C:\\Windows /s S: /f UEFI")
		return nil
	}
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		return fmt.Errorf("--apply braucht Linux und root (die ESP wird eingebunden)")
	}
	if boot == nil {
		return fmt.Errorf("ohne bootmgfw.efi keine Wiederherstellung möglich")
	}
	return applyBoot(disk.ResolvePath(pos[0]), esp, int64(t.SectorSize), boot)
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

// applyBoot bindet die ESP ein und legt die Bootdateien an (Linux+root).
func applyBoot(devPath string, esp *part.Partition, ss int64, boot []byte) error {
	off := int64(esp.StartLBA) * ss
	size := int64(esp.Sectors()) * ss
	loop, err := losetupRegion(devPath, off, size)
	if err != nil {
		return err
	}
	defer exec.Command("losetup", "-d", loop).Run()
	mnt, err := os.MkdirTemp("", "fpt-esp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(mnt)
	if out, err := exec.Command("mount", "-t", "vfat", loop, mnt).CombinedOutput(); err != nil {
		return fmt.Errorf("ESP einbinden: %v\n%s", err, out)
	}
	defer exec.Command("umount", mnt).Run()
	targets := []string{
		filepath.Join(mnt, "EFI", "Microsoft", "Boot", "bootmgfw.efi"),
		filepath.Join(mnt, "EFI", "BOOT", "bootx64.efi"),
	}
	for _, tgt := range targets {
		if err := os.MkdirAll(filepath.Dir(tgt), 0o755); err != nil {
			return err
		}
		if err := atomicfile.Write(tgt, boot, 0o644); err != nil {
			return err
		}
		ui.OK("geschrieben: %s", strings.TrimPrefix(tgt, mnt))
	}
	exec.Command("sync").Run()
	ui.OK("EFI-Bootdateien wiederhergestellt. Jetzt den BCD-Speicher in der Windows-Wiederherstellung neu aufbauen:")
	ui.Println("  bcdboot C:\\Windows /s S: /f UEFI    (S: = EFI-Systempartition)")
	return nil
}
