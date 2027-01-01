package usb

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// MultibootConfig ist das GRUB-Menü des Multiboot-Sticks. Es listet alle ISOs
// im Ordner /iso automatisch auf und startet sie per Loopback (ohne Entpacken).
const MultibootConfig = `# Festplatten-Toolkit Multiboot – automatisch erzeugt
insmod part_msdos
insmod part_gpt
insmod fat
insmod exfat
insmod ntfs
insmod iso9660
insmod loopback
insmod regexp
insmod linux
serial --unit=0 --speed=115200
terminal_input console serial
terminal_output console serial
set timeout=10
set default=0
export timeout
export default
set menu_color_highlight=black/light-cyan

for iso in /iso/*.iso /iso/*.ISO /iso/*/*.iso; do
  if [ -f "$iso" ]; then
    regexp --set=1:title '/iso/(.*)' "$iso"
    menuentry "$title" "$iso" {
      set iso_path="$2"
      export iso_path
      loopback loop "$2"
      set root=(loop)
      if [ -f /boot/grub/loopback.cfg ]; then
        configfile /boot/grub/loopback.cfg
      elif [ -f /casper/vmlinuz ]; then
        linux /casper/vmlinuz boot=casper iso-scan/filename="$2" noprompt noeject ---
        initrd /casper/initrd*
      elif [ -f /live/vmlinuz ]; then
        linux /live/vmlinuz boot=live findiso="$2" components ---
        initrd /live/initrd.img
      elif [ -f /arch/boot/x86_64/vmlinuz-linux ]; then
        probe -u $root --set=uuid
        linux /arch/boot/x86_64/vmlinuz-linux img_dev=/dev/disk/by-uuid/$uuid img_loop="$2"
        initrd /arch/boot/x86_64/initramfs-linux.img
      elif [ -f /sysresccd/boot/x86_64/vmlinuz ]; then
        linux /sysresccd/boot/x86_64/vmlinuz img_loop="$2" archisobasedir=sysresccd copytoram
        initrd /sysresccd/boot/x86_64/sysresccd.img
      elif [ -f /isolinux/vmlinuz ]; then
        linux /isolinux/vmlinuz findiso="$2" iso-scan/filename="$2"
        initrd /isolinux/initrd*
      else
        echo "Dieses ISO unterstützt keinen Start aus einer Datei (z. B. Windows-Installations-ISOs)."
        echo "Tipp: Windows-Installationsstick mit 'fpt usb windows ISO GERÄT' erstellen."
        sleep 8
      fi
    }
  fi
done

menuentry "Vom ersten internen Laufwerk starten" {
  set root=(hd1)
  chainloader +1
}
menuentry "Neustart" { reboot }
menuentry "Ausschalten" { halt }
`

// MultibootOptions für die Stick-Erstellung.
type MultibootOptions struct {
	Assets  string   // Ordner mit boot.img, core.img, BOOTX64.EFI, i386-pc/
	Systems []System // jedes bekommt eine eigene Partition
	Stop    *int32
	BinDir  string // fpt-Programme für alle Systeme
	Label   string
}

// MakeMultiboot erstellt einen BIOS- und UEFI-bootfähigen Multiboot-Stick.
func MakeMultiboot(d disk.Device, o MultibootOptions) error {
	need := []string{"boot.img", "core.img", "BOOTX64.EFI"}
	for _, n := range need {
		if _, err := os.Stat(filepath.Join(o.Assets, n)); err != nil {
			return fmt.Errorf("Bootbaustein %s fehlt in %s (erzeugt von scripts/build-live.sh, liegt auch im fpt-Live-ISO unter /fpt-assets)", n, o.Assets)
		}
	}
	if d.SectorSize() != 512 {
		return fmt.Errorf("BIOS-Start von GRUB erfordert 512-Byte-Sektoren")
	}
	// 1) FAT32
	if o.Label == "" {
		o.Label = "FPT-BOOT"
	}
	o.Systems = bootOrder(o.Systems)
	t, err := multibootTable(d, o.Systems)
	if err != nil {
		return err
	}
	w, err := formatStick(d, t, o.Label)
	if err != nil {
		return err
	}
	// 2) Dateien
	put := func(dst string, src string) error { return putFile(w, dst, src) }
	putBytes := func(dst string, b []byte) error { return w.WriteFile(dst, strings.NewReader(string(b)), int64(len(b))) }
	if err := putBytes("/boot/fpt-multiboot.id", []byte("fpt\n")); err != nil {
		return err
	}
	if err := putBytes("/boot/grub/grub.cfg", []byte(multibootConfig(t, o.Systems))); err != nil {
		return err
	}
	if err := put("/EFI/BOOT/BOOTX64.EFI", filepath.Join(o.Assets, "BOOTX64.EFI")); err != nil {
		return err
	}
	// Secure Boot: BOOTX64.EFI ist dann der signierte shim, der grubx64.efi (signiert) lädt;
	// dessen eingebaute Konfiguration findet den Stick notfalls über /.disk/mini-info. Nicht /.disk/info:
	// Daran erkennt der Debian-Installer seine CD und würde diese Partition dafür halten.
	for _, n := range []string{"grubx64.efi", "mmx64.efi"} {
		if fileExists(filepath.Join(o.Assets, n)) {
			if err := put("/EFI/BOOT/"+n, filepath.Join(o.Assets, n)); err != nil {
				return err
			}
		}
	}
	if fileExists(filepath.Join(o.Assets, "grubx64.efi")) {
		if err := putBytes("/.disk/mini-info", []byte("Festplatten-Toolkit Multiboot\n")); err != nil {
			return err
		}
	}
	if err := putGrubModules(w, o.Assets, "i386-pc", "x86_64-efi"); err != nil {
		return err
	}
	if err := w.Mkdir("/iso"); err != nil {
		return err
	}
	for _, s := range o.Systems {
		if s.Windows != "" {
			if err := putWindows(w, s); err != nil {
				return fmt.Errorf("%s: %w", s.Title, err)
			}
		}
	}
	if o.BinDir == "" {
		if exe, err := os.Executable(); err == nil {
			o.BinDir = filepath.Dir(exe)
		}
	}
	if ents, err := os.ReadDir(o.BinDir); err == nil {
		for _, e := range ents {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "fpt") && !strings.HasSuffix(e.Name(), ".iso") {
				if err := put("/fpt/"+e.Name(), filepath.Join(o.BinDir, e.Name())); err != nil {
					return fmt.Errorf("%s kopieren: %v", e.Name(), err)
				}
			}
		}
	}
	readme := "Festplatten-Toolkit Multiboot-Stick\r\n\r\nISO-Dateien einfach in den Ordner 'iso' kopieren – sie erscheinen beim Start automatisch im Menü.\r\n" +
		"Start: BIOS und UEFI, auch mit Secure Boot (signierter shim/GRUB; fremde ISOs starten unter Secure Boot nur, wenn ihr Kernel signiert ist).\r\nProgramme für Windows/Linux/macOS: Ordner 'fpt'.\r\n"
	if err := putBytes("/LIESMICH.txt", []byte(readme)); err != nil {
		return err
	}
	if err := writeSystems(d, t, o.Systems, o.Stop); err != nil {
		return err
	}
	// 3) GRUB für BIOS (boot.img in den MBR, core.img in die Lücke vor der Partition) und die Partitionstabelle
	return finishStick(d, w, t, o.Assets)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
