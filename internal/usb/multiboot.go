package usb

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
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
        echo "Tipp: mit 'fpt usb write' einzeln auf einen Stick schreiben."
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
	Assets string   // Ordner mit boot.img, core.img, BOOTX64.EFI, i386-pc/
	ISOs   []string // gleich mit kopieren
	BinDir string   // fpt-Programme für alle Systeme
	Label  string
}

// MakeMultiboot erstellt einen BIOS- und UEFI-bootfähigen Multiboot-Stick.
func MakeMultiboot(d disk.Device, o MultibootOptions) error {
	need := []string{"boot.img", "core.img", "BOOTX64.EFI"}
	for _, n := range need {
		if _, err := os.Stat(filepath.Join(o.Assets, n)); err != nil {
			return fmt.Errorf("Bootbaustein %s fehlt in %s (erzeugt von scripts/build-live.sh, liegt auch im fpt-Live-ISO unter /fpt-assets)", n, o.Assets)
		}
	}
	bootImg, _ := os.ReadFile(filepath.Join(o.Assets, "boot.img"))
	core, _ := os.ReadFile(filepath.Join(o.Assets, "core.img"))
	if len(bootImg) != 512 || len(core) < 1024 || len(core) > 2046*512 {
		return fmt.Errorf("Bootbausteine unplausibel")
	}
	ss := int64(d.SectorSize())
	if ss != 512 {
		return fmt.Errorf("BIOS-Start von GRUB erfordert 512-Byte-Sektoren")
	}
	// 1) Partitionstabelle + FAT32
	if o.Label == "" {
		o.Label = "FPT-BOOT"
	}
	t := part.NewTable(d, "mbr")
	p, err := t.Add(0, 0, "fat32", "")
	if err != nil {
		return err
	}
	p.Bootable = true
	if err := part.Write(d, t); err != nil {
		return err
	}
	off := int64(p.StartLBA) * ss
	size := int64(p.Sectors()) * ss
	ui.Info("Formatiere FAT32 (%s) ...", ui.SI(size))
	if err := fsx.FormatFAT32(d, off, size, int(ss), o.Label, uint32(p.StartLBA)); err != nil {
		return err
	}
	// 2) Dateien
	w, err := fsx.NewFATWriter(d, off)
	if err != nil {
		return err
	}
	put := func(dst string, src string) error {
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		st, _ := f.Stat()
		return w.WriteFile(dst, f, st.Size())
	}
	putBytes := func(dst string, b []byte) error { return w.WriteFile(dst, strings.NewReader(string(b)), int64(len(b))) }
	if err := putBytes("/boot/fpt-multiboot.id", []byte("fpt\n")); err != nil {
		return err
	}
	if err := putBytes("/boot/grub/grub.cfg", []byte(MultibootConfig)); err != nil {
		return err
	}
	if err := put("/EFI/BOOT/BOOTX64.EFI", filepath.Join(o.Assets, "BOOTX64.EFI")); err != nil {
		return err
	}
	for _, plat := range []string{"i386-pc", "x86_64-efi"} {
		mods, _ := filepath.Glob(filepath.Join(o.Assets, plat, "*"))
		for _, m := range mods {
			if err := put("/boot/grub/"+plat+"/"+filepath.Base(m), m); err != nil {
				return err
			}
		}
	}
	if lic := filepath.Join(o.Assets, "GRUB-LIZENZ.txt"); fileExists(lic) {
		_ = put("/boot/grub/LIZENZ.txt", lic)
	}
	_ = w.Mkdir("/iso")
	for _, iso := range o.ISOs {
		ui.Info("Kopiere %s ...", filepath.Base(iso))
		if err := put("/iso/"+filepath.Base(iso), iso); err != nil {
			return err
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
				_ = put("/fpt/"+e.Name(), filepath.Join(o.BinDir, e.Name()))
			}
		}
	}
	readme := "Festplatten-Toolkit Multiboot-Stick\r\n\r\nISO-Dateien einfach in den Ordner 'iso' kopieren – sie erscheinen beim Start automatisch im Menü.\r\n" +
		"Start: BIOS und UEFI (Secure Boot ggf. im BIOS deaktivieren).\r\nProgramme für Windows/Linux/macOS: Ordner 'fpt'.\r\n"
	_ = putBytes("/LIESMICH.txt", []byte(readme))
	if err := w.Close(); err != nil {
		return err
	}
	// 3) GRUB für BIOS: boot.img in den MBR, core.img in die Lücke vor der Partition
	if p.StartLBA < uint64(1+(len(core)+511)/512) {
		return fmt.Errorf("zu wenig Platz vor der Partition für den Bootloader")
	}
	mbr, err := disk.ReadSectors(d, 0, 512)
	if err != nil {
		return err
	}
	m := append([]byte(nil), mbr...)
	copy(m[:440], bootImg[:440]) // Partitionstabelle und Signatur bleiben erhalten
	binary.LittleEndian.PutUint64(m[0x5C:], 1)
	m[0x64] = 0xFF
	m[0x66], m[0x67] = 0x90, 0x90 // Laufwerksprüfung aus: BIOS-Laufwerk verwenden (USB)
	coreSecs := (len(core) + 511) / 512
	c := make([]byte, coreSecs*512)
	copy(c, core)
	binary.LittleEndian.PutUint64(c[0x1F4:], 2)
	binary.LittleEndian.PutUint16(c[0x1FC:], uint16(coreSecs-1))
	if err := disk.WriteSectors(d, 512, c); err != nil {
		return err
	}
	if err := disk.WriteSectors(d, 0, m); err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
