// Package usb erstellt bootfähige USB-Sticks aus ISO-/IMG-Dateien (mit
// Verifikation) und portable fpt-Werkzeugsticks.
package usb

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// InspectISO prüft, ob ein Image direkt von USB booten kann.
func InspectISO(path string) (hybrid bool, efi bool, note string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, false, "", err
	}
	defer f.Close()
	b := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, b)
	b = b[:n]
	if n >= 512 && b[510] == 0x55 && b[511] == 0xAA {
		hybrid = true
	}
	if n >= 1024 && string(b[512:520]) == "EFI PART" {
		efi = true
	}
	if n >= 4096+8 && string(b[4096:4104]) == "EFI PART" {
		efi = true
	}
	if n >= 512 {
		for i := 0; i < 4; i++ {
			if b[446+16*i+4] == 0xEF {
				efi = true
			}
		}
	}
	iso := n >= 0x8006 && string(b[0x8001:0x8006]) == "CD001"
	switch {
	case hybrid:
		note = "Hybrid-Image: direkt bootfähig von USB (BIOS"
		if efi {
			note += " + UEFI"
		}
		note += ")"
	case iso:
		note = "Reines ISO ohne Hybrid-MBR (z. B. Windows-Installationsmedien): wird 1:1 geschrieben, bootet aber evtl. nicht von USB"
	default:
		note = "Rohes Image"
	}
	return
}

// WriteImage schreibt ein ISO/IMG (auch .gz, .xz, .zst, .bz2 – beim Schreiben entpackt) 1:1
// auf den Stick, räumt alte Partitionsreste weg und verifiziert (siehe WriteStream).
func WriteImage(img string, dst disk.Device, verify bool, stop *int32) (*imaging.Result, error) {
	size, known := imaging.UncompressedSize(img)
	if known && size > dst.Size() {
		return nil, fmt.Errorf("Image (%s) ist größer als der Stick (%s)", ui.SI(size), ui.SI(dst.Size()))
	}
	r, _, err := imaging.OpenImageStream(img)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	o := WriteOptions{Verify: verify, Stop: stop, Progress: ui.NewProgress("Schreibe Image", size)}
	if known {
		o.Size = size
	}
	return WriteStream(r, dst, o)
}

// MakeKit partitioniert einen Stick (GPT, FAT32) – plattformneutral mit fpt-eigenem
// Formatierer – und liefert den Partitionsoffset. Das Kopieren der Dateien erfolgt,
// sobald das Betriebssystem die Partition eingehängt hat (CopyKit).
func MakeKit(d disk.Device, label string) (int64, error) {
	t := part.NewTable(d, "mbr")
	p, err := t.Add(0, 0, "fat32", "")
	if err != nil {
		return 0, err
	}
	p.Bootable = true
	if err := part.Write(d, t); err != nil {
		return 0, err
	}
	ss := int64(t.SectorSize)
	off := int64(p.StartLBA) * ss
	size := int64(p.Sectors()) * ss
	if err := fsx.FormatFAT32(d, off, size, int(ss), label, uint32(p.StartLBA)); err != nil {
		return 0, err
	}
	if err := d.Sync(); err != nil {
		return 0, err
	}
	_ = disk.RereadPartitions(d)
	return off, nil
}

// CopyKit kopiert fpt-Binaries (alle Plattformen, falls vorhanden) und
// Anleitungen in ein Zielverzeichnis (z. B. den eingehängten Stick).
func CopyKit(dstDir string, binDir string) ([]string, error) {
	var copied []string
	if binDir == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		binDir = filepath.Dir(exe)
	}
	tdir := filepath.Join(dstDir, "fpt")
	if err := os.MkdirAll(tdir, 0o755); err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(binDir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !(strings.HasPrefix(n, "fpt") || strings.HasSuffix(n, ".md")) {
			continue
		}
		if err := copyFile(filepath.Join(binDir, n), filepath.Join(tdir, n)); err != nil {
			return copied, err
		}
		copied = append(copied, n)
	}
	readme := `Festplatten-Toolkit (fpt) – portabler Werkzeug-Stick
===================================================

Windows 10/11:   fpt\fpt-windows-amd64.exe     (Rechtsklick → Als Administrator ausführen)
Windows 7/8:     fpt\fpt-windows-legacy-amd64.exe  (32 Bit: ...-386.exe)
Linux:           sudo ./fpt/fpt-linux-amd64    (ARM: fpt-linux-arm64 / fpt-linux-armv7,
                 sehr alte Systeme ab Kernel 2.6.32: fpt-linux-legacy-amd64)
macOS (Apple):   sudo ./fpt/fpt-macos-arm64
macOS (Intel):   sudo ./fpt/fpt-macos-amd64    (macOS 10.13–10.15: fpt-macos-legacy-amd64)

Ohne Parameter startet das interaktive Menü. "fpt gui" öffnet die Browser-Oberfläche.
Ordner "zertifikate": Ablage für Löschzertifikate. Ordner "iso": zusätzliche Images.
`
	for _, n := range []string{"iso", "zertifikate"} {
		if err := os.MkdirAll(filepath.Join(dstDir, n), 0o755); err != nil {
			return copied, err
		}
	}
	if err := atomicfile.Write(filepath.Join(dstDir, "LIESMICH.txt"), []byte(strings.ReplaceAll(readme, "\n", "\r\n")), 0o644); err != nil {
		return copied, err
	}
	return copied, nil
}

// copyFile kopiert ganz oder gar nicht: Wird der Stick mittendrin abgezogen, bleibt keine halbe Datei liegen.
func copyFile(src, dst string) error {
	return atomicfile.Create(dst, func(tmp string) error { return copyInto(src, tmp) })
}

func copyInto(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if st, err := in.Stat(); err == nil {
		_ = os.Chmod(dst, st.Mode())
	}
	return out.Close()
}
