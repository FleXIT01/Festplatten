package usb

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/udf"
	"github.com/flexit01/festplatten/internal/ui"
)

// System ist ein Betriebssystem auf dem Multiboot-Stick. Es bekommt eine eigene Partition mit dem unveränderten ISO:
// So gilt die 4-GiB-Grenze von FAT32 nicht, und jedes System findet seine Dateien wie auf einer CD.
type System struct {
	Title string
	Size  int64
	Open  func() (io.ReadCloser, error)
	Check func() error // nach dem Schreiben, z. B. Prüfsumme eines direkten Downloads; darf nil sein
	// Windows ist der Pfad eines Windows-ISOs. Seine Dateien kommen auf die FAT32-Partition, denn nur die liest das Setup.
	Windows string
	// Installer: Debian-Installer. Er nimmt die erste Partition mit /.disk/info, auch wenn sie z. B. zu Ubuntu gehört.
	// Live: Debian Live. Es nimmt die erste Partition mit dem Ordner /live.
	Installer, Live bool
}

// windowsLoader ist der Platz für Microsofts Startdatei: Unter /EFI/BOOT liegt schon die des Sticks.
const windowsLoader = "efi/microsoft/boot/bootmgfw.efi"

// MinMultibootData bleibt auf dem Stick mindestens frei für Startmenü, fpt und eigene Dateien.
const MinMultibootData = 256 << 20

// startMenus sind die Startmenüs, die Linux-ISOs mitbringen, das beste zuerst.
var startMenus = []string{"/boot/grub/grub.cfg", "/boot/grub2/grub.cfg", "/EFI/BOOT/grub.cfg"}

// archKernel und archEntry: Das ISO von Arch hat kein passendes GRUB-Menü, es sucht seine Partition über die Kennung.
const (
	archKernel = "/arch/boot/x86_64/vmlinuz-linux"
	archEntry  = `  elif [ -f /arch/boot/x86_64/vmlinuz-linux ]; then
    probe --set=fpt_uuid --fs-uuid "$root"
    linux /arch/boot/x86_64/vmlinuz-linux archisobasedir=arch archisosearchuuid=$fpt_uuid
    initrd /arch/boot/x86_64/initramfs-linux.img
`
)

// SystemFromISO macht aus einer ISO-Datei ein System für den Multiboot-Stick.
func SystemFromISO(path string) (System, error) {
	d, err := disk.Open(path, disk.OpenOptions{})
	if err != nil {
		return System{}, err
	}
	defer d.Close()
	name := filepath.Base(path)
	f, err := fsx.OpenISO9660(d, 0)
	if err != nil {
		return System{}, fmt.Errorf("%s ist kein ISO-Abbild", name)
	}
	list, err := f.List(false, nil)
	if err != nil {
		return System{}, fmt.Errorf("%s: %w", name, err)
	}
	title := strings.TrimSuffix(name, filepath.Ext(name))
	menu, windows, installer, live := false, false, false, false
	for _, e := range list {
		p := "/" + strings.TrimLeft(filepath.ToSlash(e.Path), "/")
		for _, m := range startMenus {
			menu = menu || strings.EqualFold(p, m)
		}
		menu = menu || p == archKernel
		windows = windows || strings.EqualFold(p, "/sources/boot.wim")
		installer = installer || p == "/.disk/udeb_include"
		live = live || p == "/live/filesystem.squashfs"
	}
	switch {
	case windows:
		info, err := InspectWindowsISO(path)
		if err != nil {
			return System{}, err
		}
		if info.Arch == "arm64" {
			return System{}, fmt.Errorf("%s ist für ARM-Rechner. Der Multiboot-Stick geht nur für PCs mit Intel oder AMD", name)
		}
		return System{Title: title, Size: info.Bytes, Windows: path}, nil
	case !menu:
		return System{}, fmt.Errorf("%s hat kein Startmenü, das der Multiboot-Stick benutzen kann", name)
	}
	return System{Title: title, Size: d.Size(), Installer: installer && !live, Live: live, Open: func() (io.ReadCloser, error) { return os.Open(path) }}, nil
}

// MultibootNeed ist der Platz, den ein Stick mit diesen Systemen mindestens braucht.
func MultibootNeed(list []System) int64 {
	n := int64(MinMultibootData + 2*part.Align)
	for _, s := range list {
		n += systemSpace(s)
	}
	return n
}

// systemSpace ist das ISO auf ganze MiB und dazu 1 MiB für den Eintrag einer logischen Partition.
func systemSpace(s System) int64 { return (s.Size+part.Align-1)/part.Align*part.Align + part.Align }

// CheckSystems prüft vor dem Löschen des Sticks, ob alles darauf passt.
func CheckSystems(stick int64, list []System) error {
	windows := 0
	installer, live := "", ""
	for _, s := range list {
		if s.Windows != "" {
			windows++
		}
		for _, x := range []struct {
			is   bool
			seen *string
		}{{s.Installer, &installer}, {s.Live, &live}} {
			if x.is && *x.seen != "" {
				return fmt.Errorf("%s und %s gehen nicht auf denselben Stick: Beim Start würde eines die Dateien des anderen nehmen", *x.seen, s.Title)
			}
			if x.is {
				*x.seen = s.Title
			}
		}
	}
	if windows > 1 {
		return fmt.Errorf("Auf einen Multiboot-Stick passt nur ein Windows, weil jedes dieselben Dateinamen benutzt")
	}
	if need := MultibootNeed(list); len(list) > 0 && need > stick {
		return fmt.Errorf("Stick zu klein: %s benötigt, %s vorhanden", ui.SI(need), ui.SI(stick))
	}
	return nil
}

// bootOrder legt den Debian-Installer nach vorne, damit er sein eigenes Medium zuerst findet.
func bootOrder(list []System) []System {
	out := append([]System(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Installer && !out[j].Installer })
	return out
}

// multibootTable plant vorne FAT32 und dahinter je System eine Partition.
func multibootTable(d disk.Device, list []System) (*part.Table, error) {
	if err := CheckSystems(d.Size(), list); err != nil {
		return nil, err
	}
	t := part.NewTable(d, "mbr")
	data := int64(0) // ohne Systeme: alles
	if len(list) > 0 {
		data = d.Size()/part.Align*part.Align - 2*part.Align
		for _, s := range list {
			if s.Windows == "" {
				data -= systemSpace(s)
			}
		}
	}
	p, err := t.Add(0, data, "fat32", "")
	if err != nil {
		return nil, err
	}
	p.Bootable = true
	for _, s := range list {
		if s.Windows != "" {
			continue
		}
		if _, err := t.Add(0, (s.Size+part.Align-1)/part.Align*part.Align, "linux", ""); err != nil {
			return nil, fmt.Errorf("%s: %w", s.Title, err)
		}
	}
	return t, nil
}

// grubPart ist die Nummer der i-ten Partition (ab 0) bei GRUB: Logische Partitionen zählen ab 5.
func grubPart(t *part.Table, i int) int {
	if !t.Partitions[i].Logical {
		return i + 1
	}
	n := 5
	for _, p := range t.Partitions[:i] {
		if p.Logical {
			n++
		}
	}
	return n
}

// systemMenu sind die Menüeinträge der Systeme. Jeder öffnet das Startmenü, das das System selbst mitbringt.
func systemMenu(t *part.Table, list []System) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("regexp --set=1:fpt_disk '^([^,]+)' \"$root\"\nexport fpt_disk\n")
	next := 1
	for _, s := range list {
		title := strings.Map(func(r rune) rune {
			if r == '\'' || r < ' ' {
				return -1
			}
			return r
		}, s.Title)
		if s.Windows != "" {
			fmt.Fprintf(&b, "menuentry '%s' {\n  set root=\"$fpt_disk,msdos1\"\n  if [ \"$grub_platform\" = efi ]; then chainloader /%s\n  else insmod ntldr; ntldr /bootmgr\n  fi\n}\n", title, windowsLoader)
			continue
		}
		fmt.Fprintf(&b, "menuentry '%s' {\n  set root=\"$fpt_disk,msdos%d\"\n", title, grubPart(t, next))
		next++
		for j, m := range startMenus {
			word := "elif"
			if j == 0 {
				word = "if"
			}
			fmt.Fprintf(&b, "  %s [ -f %s ]; then configfile %s\n", word, m, m)
		}
		b.WriteString(archEntry + "  fi\n}\n")
	}
	return b.String()
}

// multibootConfig ist das ganze Startmenü: zuerst die Systeme, dann die ISOs im Ordner iso.
func multibootConfig(t *part.Table, list []System) string {
	const mark = "\nfor iso in "
	return strings.Replace(MultibootConfig, mark, "\n"+systemMenu(t, list)+mark[1:], 1)
}

// writeSystems schreibt jedes ISO in seine Partition und liest es zur Kontrolle zurück.
func writeSystems(d disk.Device, t *part.Table, list []System, stop *int32) error {
	next := 1
	for _, s := range list {
		if s.Windows != "" {
			continue
		}
		p := t.Partitions[next]
		next++
		if err := writeSystem(disk.Window(d, int64(p.StartLBA)*512, int64(p.Sectors())*512), s, stop); err != nil {
			return fmt.Errorf("%s: %w", s.Title, err)
		}
		ui.OK("%s ist auf dem Stick und geprüft", s.Title)
	}
	return nil
}

// putWindows kopiert die Dateien eines Windows-ISOs auf die FAT32-Partition.
func putWindows(w *fsx.FATWriter, s System) error {
	f, err := os.Open(s.Windows)
	if err != nil {
		return err
	}
	defer f.Close()
	u, err := udf.Open(f)
	if err != nil {
		return err
	}
	all, err := u.Files()
	if err != nil {
		return err
	}
	var files []*udf.Entry
	for _, e := range all {
		if strings.EqualFold(e.Path, windowsLoader) {
			continue
		}
		if strings.EqualFold(e.Path, "efi/boot/bootx64.efi") {
			c := *e
			c.Path, e = windowsLoader, &c
		}
		files = append(files, e)
	}
	return copyWindows(w, u, files, s.Size, 3800<<20, &WindowsResult{})
}

func writeSystem(w disk.Device, s System, stop *int32) error {
	r, err := s.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := WriteStream(r, w, WriteOptions{Size: s.Size, Verify: true, Stop: stop, Progress: ui.NewProgress(s.Title, s.Size)}); err != nil {
		return err
	}
	if s.Check != nil {
		return s.Check()
	}
	return nil
}
