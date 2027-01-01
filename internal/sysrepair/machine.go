package sysrepair

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// machine nennt, was beim Starten vom Prozessor abhängt.
type machine struct {
	deb    string // so heißt er bei Debian, Ubuntu und in Go
	rpm    string // so heißt er bei Fedora, openSUSE und Arch
	efi    string // Endung der Startprogramme: grubx64.efi
	target string // Ordner mit den Teilen von GRUB für UEFI
	pe     uint16 // Kennzahl im Kopf eines UEFI-Programms
	bios   bool   // startet auch ohne UEFI
}

var (
	amd64 = machine{"amd64", "x86_64", "x64", "x86_64-efi", 0x8664, true}
	arm64 = machine{"arm64", "aarch64", "aa64", "arm64-efi", 0xAA64, false}
)

func machineOf(arch string) machine {
	if arch == arm64.deb {
		return arm64
	}
	return amd64
}

// boot ist der Name, unter dem jedes UEFI ein Startprogramm ohne eigenen Eintrag findet.
func (m machine) boot() string { return "BOOT" + strings.ToUpper(m.efi) + ".EFI" }

func (m machine) grub() string   { return "grub" + m.efi + ".efi" }
func (m machine) shim() string   { return "shim" + m.efi + ".efi" }
func (m machine) sdboot() string { return "systemd-boot" + m.efi + ".efi" }

// checkPE prüft den Kopf eines UEFI-Programms und ob es zum Prozessor passt.
func (m machine) checkPE(b []byte) bool {
	if len(b) < 0x100 || b[0] != 'M' || b[1] != 'Z' {
		return false
	}
	o := int(binary.LittleEndian.Uint32(b[0x3C:]) & 0xFFFFFF)
	return o+6 < len(b) && string(b[o:o+4]) == "PE\x00\x00" && binary.LittleEndian.Uint16(b[o+4:]) == m.pe
}

var errNoKernel = errors.New("kein Kernel, der Anfang ist zerstört")

// checkARM prüft einen Kernel für ARM (64 Bit). Es gibt ihn roh, mit gzip gepackt und als UEFI-Programm, das sich selbst
// auspackt. known: Es ist einer davon.
func checkARM(f io.ReadSeeker, size int64) (known bool, err error) {
	h := make([]byte, 64)
	if _, err := io.ReadFull(f, h); err != nil {
		return false, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	switch {
	case string(h[56:60]) == "ARM\x64":
		// Die Größe im Kopf zählt auch den Speicher mit, der beim Start leer ist. Sie sagt nichts über die Datei.
		return true, nil
	case h[0] == 'M' && h[1] == 'Z' && string(h[4:8]) == "zimg":
		if want := int64(binary.LittleEndian.Uint32(h[8:])) + int64(binary.LittleEndian.Uint32(h[12:])); size < want {
			return true, fmt.Errorf("abgeschnitten, %d von %d Bytes", size, want)
		}
		return true, nil
	case bytes.HasPrefix(h, []byte("\x1f\x8b")):
		z, err := gzip.NewReader(bufio.NewReader(f))
		if err != nil {
			return true, errNoKernel
		}
		if _, err := io.ReadFull(z, h); err != nil || string(h[56:60]) != "ARM\x64" {
			return true, errNoKernel
		}
		if _, err := io.Copy(io.Discard, z); err != nil { // vergleicht am Ende die Prüfsumme
			return true, errors.New("der gepackte Inhalt ist zerstört")
		}
		return true, nil
	}
	return false, nil
}

// elfNames: Prozessor laut Kopf eines Programms (Kennzahl, 64 Bit).
var elfNames = map[[2]uint16]string{{0x3E, 2}: "amd64", {0xB7, 2}: "arm64", {0x03, 1}: "i386", {0x28, 1}: "armhf", {0xF3, 2}: "riscv64"}

// SystemArch sagt, für welchen Prozessor das System unter root gebaut ist, leer: nicht mehr zu erkennen. Es zählt die
// Mehrheit der Programme, denn einzelne können zerstört sein oder von woanders stammen.
func SystemArch(root string) string {
	votes := map[string]int{}
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/usr/lib/systemd"} {
		for i, f := range glob(root, dir, "*") {
			if i == 400 {
				break
			}
			if a := elfArch(root, f); a != "" {
				votes[a]++
			}
		}
	}
	best := ""
	for a, n := range votes {
		if n > votes[best] || n == votes[best] && a < best {
			best = a
		}
	}
	if best != "" {
		return best
	}
	for d, a := range map[string]string{"x86_64-linux-gnu": "amd64", "aarch64-linux-gnu": "arm64"} {
		if len(glob(root, "/usr/lib/"+d, "*")) > 0 {
			return a
		}
	}
	return ""
}

func elfArch(root, p string) string {
	full, err := pkgrepo.Rooted(root, p)
	if err != nil {
		return ""
	}
	if st, err := os.Stat(full); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(full)
	if err != nil {
		return ""
	}
	defer f.Close()
	var h [20]byte
	if _, err := io.ReadFull(f, h[:]); err != nil || string(h[:4]) != "\x7fELF" {
		return ""
	}
	return elfNames[[2]uint16{binary.LittleEndian.Uint16(h[18:]), uint16(h[4])}]
}

// OtherMachineError: Das System gehört auf einen anderen Rechner als den, der gerade läuft. Seine Programme starten hier
// nicht, also lässt es sich von hier aus nicht reparieren.
type OtherMachineError struct{ System, Here string }

func (e *OtherMachineError) Error() string {
	switch e.System {
	case "arm64":
		return ui.T("dieses System ist für ARM gebaut (z. B. Raspberry Pi), hier läuft ein Rechner mit Intel oder AMD. Starte den ARM-Live-Stick auf dem Gerät selbst")
	case "amd64":
		return ui.T("dieses System ist für Intel oder AMD gebaut, hier läuft ein ARM-Rechner. Starte den normalen Live-Stick auf dem Rechner selbst")
	}
	return ui.Tf("dieses System ist für einen Prozessor gebaut (%s), den die Reparatur nicht kennt", e.System)
}

// checkMachine vergleicht den Prozessor des Systems mit dem, für den repariert werden soll.
func checkMachine(root, here string) error {
	if a := SystemArch(root); a != "" && a != machineOf(here).deb {
		return &OtherMachineError{a, here}
	}
	return nil
}
