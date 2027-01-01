package usb

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/udf"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wim"
)

// WindowsGrubConfig startet Windows Setup im BIOS-Modus über GRUB (ntldr lädt bootmgr).
const WindowsGrubConfig = `# Festplatten-Toolkit – Windows-Setup im BIOS-Modus
insmod part_msdos
insmod fat
insmod ntldr
serial --unit=0 --speed=115200
terminal_output console serial
set root=(hd0,msdos1)
echo "Starte Windows Setup (bootmgr) ..."
ntldr /bootmgr
boot
`

// WindowsInfo beschreibt ein Windows-Installationsmedium.
type WindowsInfo struct {
	Label      string
	Files      int
	Bytes      int64
	UEFI       bool   // /efi/boot/bootx64.efi (oder bootaa64/bootia32) vorhanden
	BIOS       bool   // /bootmgr vorhanden
	Image      string // sources/install.wim bzw. .esd
	ImageSize  int64
	NeedsSplit bool
	Arch       string // amd64, arm64 oder x86, laut Startdatei
	Answers    bool   // das ISO bringt schon eine autounattend.xml mit
}

const fat32Max = 4<<30 - 1

// InspectWindowsISO prüft, ob ein ISO ein Windows-Installationsmedium (UDF) ist.
func InspectWindowsISO(path string) (*WindowsInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !udf.Is(f) {
		return nil, fmt.Errorf("Das ist keine Windows-Installations-ISO (kein UDF-Dateisystem darin)")
	}
	u, err := udf.Open(f)
	if err != nil {
		return nil, err
	}
	files, err := u.Files()
	if err != nil {
		return nil, err
	}
	inf := &WindowsInfo{Label: u.Label}
	for _, e := range files {
		if e.Dir {
			continue
		}
		inf.Files++
		inf.Bytes += e.Size
		p := strings.ToLower(e.Path)
		switch {
		case p == "bootmgr":
			inf.BIOS = true
		case strings.HasPrefix(p, "efi/boot/boot") && strings.HasSuffix(p, ".efi"):
			inf.UEFI = true
			switch p {
			case "efi/boot/bootx64.efi":
				inf.Arch = "amd64"
			case "efi/boot/bootaa64.efi":
				inf.Arch = "arm64"
			case "efi/boot/bootia32.efi":
				if inf.Arch == "" {
					inf.Arch = "x86"
				}
			}
		case p == "autounattend.xml":
			inf.Answers = true
		case p == "sources/install.wim" || p == "sources/install.esd":
			inf.Image, inf.ImageSize = e.Path, e.Size
			inf.NeedsSplit = e.Size > fat32Max
		}
	}
	if inf.Image == "" && !inf.BIOS {
		return nil, fmt.Errorf("kein Windows-Installationsmedium (sources/install.wim und bootmgr fehlen)")
	}
	return inf, nil
}

// WindowsOptions für MakeWindows.
type WindowsOptions struct {
	Assets     string // GRUB-Bausteine für BIOS-Start (leer = nur UEFI)
	Label      string
	SplitLimit int64  // Teilgröße für install.swm (0 = 3,8 GiB)
	Scheme     string // mbr (Standard: UEFI und BIOS) oder gpt (nur UEFI)
	Answers    []byte // autounattend.xml, leer = keine
	Repair     string // Reparatur-Stick: fpt für Windows, das nach dem Start von selbst läuft (Pfad, leer = keiner)
	RepairLang string // Sprache dafür
}

// prepareStick formatiert eine FAT32-Partition über den ganzen Stick. Die Tabelle t dazu schreibt erst finishStick, wenn
// alles andere am Stick ist (siehe part.Blank).
func prepareStick(d disk.Device, scheme, label string) (*fsx.FATWriter, *part.Table, error) {
	t := part.NewTable(d, scheme)
	typ := "fat32"
	if scheme == "gpt" {
		typ = "windows"
	}
	p, err := t.Add(0, 0, typ, "")
	if err != nil {
		return nil, nil, err
	}
	p.Bootable = scheme == "mbr"
	w, err := formatStick(d, t, label)
	return w, t, err
}

// formatStick räumt den Stick für die geplante Tabelle leer und formatiert die erste Partition mit FAT32.
func formatStick(d disk.Device, t *part.Table, label string) (*fsx.FATWriter, error) {
	if err := part.Blank(d, t); err != nil {
		return nil, err
	}
	p, ss := &t.Partitions[0], int64(d.SectorSize())
	off, size := int64(p.StartLBA)*ss, int64(p.Sectors())*ss
	ui.Info("Formatiere FAT32 (%s) ...", ui.SI(size))
	if err := fsx.FormatFAT32(d, off, size, int(ss), label, uint32(p.StartLBA)); err != nil {
		return nil, err
	}
	return fsx.NewFATWriter(sectorRW{d}, off)
}

// finishStick schließt das Dateisystem ab, schreibt mit assets den Startcode für BIOS und trägt zuletzt die Partition ein.
func finishStick(d disk.Device, w *fsx.FATWriter, t *part.Table, assets string) error {
	if err := w.Close(); err != nil {
		return err
	}
	if assets != "" {
		if err := installGrubBIOS(d, &t.Partitions[0], assets); err != nil {
			return err
		}
	}
	return part.Write(d, t)
}

// installGrubBIOS schreibt boot.img in den MBR und core.img in die Lücke vor der Partition.
func installGrubBIOS(d disk.Device, p *part.Partition, assets string) error {
	bootImg, err1 := os.ReadFile(filepath.Join(assets, "boot.img"))
	core, err2 := os.ReadFile(filepath.Join(assets, "core.img"))
	if err1 != nil || err2 != nil || len(bootImg) != 512 || len(core) < 1024 || len(core) > 2046*512 {
		return fmt.Errorf("Bootbausteine (boot.img/core.img) fehlen oder sind unplausibel")
	}
	if d.SectorSize() != 512 {
		return fmt.Errorf("BIOS-Start von GRUB erfordert 512-Byte-Sektoren")
	}
	coreSecs := (len(core) + 511) / 512
	if p.StartLBA < uint64(1+coreSecs) {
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
	c := make([]byte, coreSecs*512)
	copy(c, core)
	binary.LittleEndian.PutUint64(c[0x1F4:], 2)
	binary.LittleEndian.PutUint16(c[0x1FC:], uint16(coreSecs-1))
	if err := disk.WriteSectors(d, 512, c); err != nil {
		return err
	}
	return disk.WriteSectors(d, 0, m)
}

// putGrubModules kopiert die GRUB-Module (BIOS) auf den Stick.
func putGrubModules(w *fsx.FATWriter, assets string, plats ...string) error {
	for _, plat := range plats {
		mods, _ := filepath.Glob(filepath.Join(assets, plat, "*"))
		for _, m := range mods {
			if err := putFile(w, "/boot/grub/"+plat+"/"+filepath.Base(m), m); err != nil {
				return err
			}
		}
	}
	if lic := filepath.Join(assets, "GRUB-LIZENZ.txt"); fileExists(lic) {
		return putFile(w, "/boot/grub/LIZENZ.txt", lic)
	}
	return nil
}

// putRepair legt fpt auf den Stick und daneben die Datei, mit der Windows Setup es startet (siehe WindowsSetup.Repair).
func putRepair(w *fsx.FATWriter, o WindowsOptions) error {
	if err := putFile(w, "/fpt/fpt.exe", o.Repair); err != nil {
		return err
	}
	cmd := "@echo off\r\nset FPT_LANG=" + o.RepairLang + "\r\n\"%~dp0fpt.exe\" sysrepair --stick\r\n"
	return w.WriteFile("/fpt/reparatur.cmd", strings.NewReader(cmd), int64(len(cmd)))
}

func putFile(w *fsx.FATWriter, dst, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return w.WriteFile(dst, f, st.Size())
}

// MakeWindows erstellt aus einem Windows-Installations-ISO einen bootfähigen
// Stick: FAT32 (UEFI startet direkt, Secure Boot bleibt möglich), BIOS-Start
// über GRUB/ntldr, install.wim > 4 GiB wird verlustfrei in .swm-Teile geteilt.
func MakeWindows(d disk.Device, iso string, o WindowsOptions) (res WindowsResult, err error) {
	err = makeWindows(d, iso, o, &res)
	return res, err
}

// WindowsResult fasst zusammen, was auf den Stick geschrieben wurde.
type WindowsResult struct {
	BIOS  bool // GRUB/ntldr für BIOS-Start eingerichtet
	Parts int  // Anzahl .swm-Teile (0 = nicht geteilt)
}

func makeWindows(d disk.Device, iso string, o WindowsOptions, res *WindowsResult) error {
	f, err := os.Open(iso)
	if err != nil {
		return err
	}
	defer f.Close()
	u, err := udf.Open(f)
	if err != nil {
		return err
	}
	files, err := u.Files()
	if err != nil {
		return err
	}
	var total int64
	ownGrub := false
	for _, e := range files {
		total += e.Size
		if strings.EqualFold(e.Path, "boot/grub/grub.cfg") {
			ownGrub = true
		}
	}
	if total+64<<20 > d.Size() {
		return fmt.Errorf("Stick zu klein: %s benötigt, %s vorhanden", ui.SI(total+64<<20), ui.SI(d.Size()))
	}
	if o.Label == "" {
		o.Label = "WIN-SETUP"
	}
	if o.SplitLimit <= 0 {
		o.SplitLimit = 3800 << 20
	}
	bios := o.Assets != "" && fileExists(filepath.Join(o.Assets, "core.img"))
	if bios && ownGrub {
		ui.Warn("Das ISO bringt eine eigene boot/grub/grub.cfg mit – BIOS-Start über GRUB/ntldr wird nicht eingerichtet.")
		bios = false
	}
	if o.Scheme == "" {
		o.Scheme = "mbr"
	}
	bios = bios && o.Scheme == "mbr"
	w, t, err := prepareStick(d, o.Scheme, o.Label)
	if err != nil {
		return err
	}
	if err := copyWindows(w, u, files, total, o.SplitLimit, res); err != nil {
		return err
	}
	if len(o.Answers) > 0 {
		if err := w.WriteFile("/autounattend.xml", bytes.NewReader(o.Answers), int64(len(o.Answers))); err != nil {
			return err
		}
	}
	if o.Repair != "" {
		if err := putRepair(w, o); err != nil {
			return err
		}
	}
	if bios {
		if err := putGrubModules(w, o.Assets, "i386-pc"); err != nil {
			return err
		}
		if err := w.WriteFile("/boot/grub/grub.cfg", strings.NewReader(WindowsGrubConfig), int64(len(WindowsGrubConfig))); err != nil {
			return err
		}
	}
	assets := ""
	if bios {
		assets = o.Assets
	}
	if err := finishStick(d, w, t, assets); err != nil {
		return err
	}
	res.BIOS = bios
	return nil
}

// copyWindows kopiert alle Dateien des ISO; eine zu große install.wim wird dabei geteilt.
func copyWindows(w *fsx.FATWriter, u *udf.FS, files []*udf.Entry, total, splitLimit int64, res *WindowsResult) error {
	prog := ui.NewProgress("Kopieren", total)
	var done int64
	for _, e := range files {
		if e.Dir {
			if err := w.Mkdir("/" + e.Path); err != nil {
				return err
			}
			continue
		}
		lp := strings.ToLower(e.Path)
		if e.Size > fat32Max || (lp == "sources/install.wim" && e.Size > splitLimit) {
			if !strings.HasSuffix(lp, ".wim") {
				return fmt.Errorf("%s ist größer als 4 GiB und kein WIM – auf FAT32 nicht speicherbar", e.Path)
			}
			src := u.Open(e)
			parts, err := wim.PlanSplit(src, e.Size, splitLimit, strings.TrimSuffix(filepath.Base(e.Path), filepath.Ext(e.Path))+".swm")
			if err != nil {
				return fmt.Errorf("%s teilen: %v", e.Path, err)
			}
			ui.Info("%s (%s) wird in %d Teile aufgeteilt", e.Path, ui.SI(e.Size), len(parts))
			res.Parts = len(parts)
			dir := filepath.ToSlash(filepath.Dir(e.Path))
			for _, pt := range parts {
				if err := w.WriteFile("/"+dir+"/"+pt.Name, &progReader{r: pt.Reader(src), p: prog, done: &done}, pt.Size); err != nil {
					return err
				}
			}
			continue
		}
		if err := w.WriteFile("/"+e.Path, &progReader{r: io.NewSectionReader(u.Open(e), 0, e.Size), p: prog, done: &done}, e.Size); err != nil {
			return err
		}
	}
	prog.Finish()
	return nil
}

type progReader struct {
	r    io.Reader
	p    *ui.Progress
	done *int64
}

func (r *progReader) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	*r.done += int64(n)
	r.p.Set(*r.done)
	return n, err
}
