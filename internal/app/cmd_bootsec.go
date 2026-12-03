package app

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/inventory"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "bootsec", aliases: []string{"bootsicherheit", "secureboot"}, group: "Diagnose",
		short: "Boot- und Firmware-Sicherheit: Secure Boot, EFI-Partition prüfen, Tasten zum Booten vom Stick",
		usage: `bootsec [GERÄT] [--keys]
       Zeigt Secure-Boot-Status und Firmware-Version dieses Rechners. Mit GERÄT wird dessen
       EFI-Systempartition (ESP) auf Bootloader-Dateien geprüft – auffällige werden markiert.
       --keys zeigt die Tastenkombinationen je Hersteller, um vom fpt-Stick zu booten.
       Hinweis: Echte Firmware-Schädlinge (im BIOS-/UEFI-Flash) kann KEIN Datenträger-Werkzeug entfernen –
       dafür ein BIOS-Update des Herstellers einspielen und Secure Boot einschalten. Die auf dem Datenträger
       liegenden Bootteile (ESP) entfernt „fpt clean“ bzw. „fpt wipe“ dagegen vollständig.`,
		run: cmdBootsec})
}

// bekannte, legitime EFI-Bootloader-Dateinamen (klein geschrieben). Alles andere
// unter \EFI wird als „prüfen“ markiert – Heuristik, kein Virenscanner.
var knownEFILoaders = map[string]bool{
	"bootx64.efi": true, "bootia32.efi": true, "bootaa64.efi": true, "bootarm.efi": true,
	"grubx64.efi": true, "grubia32.efi": true, "grubaa64.efi": true,
	"shimx64.efi": true, "shimia32.efi": true, "shimaa64.efi": true,
	"mmx64.efi": true, "mmia32.efi": true, "mmaa64.efi": true, "fbx64.efi": true, "fbia32.efi": true,
	"bootmgfw.efi": true, "bootmgr.efi": true, "memtest.efi": true, "mokmanager.efi": true,
	"systemd-bootx64.efi": true, "systemd-bootia32.efi": true, "bootx64.csv": true,
}

// bootKey nennt Menü- und Setup-Taste je Hersteller.
type bootKey struct{ vendor, menu, setup string }

var bootKeys = []bootKey{
	{"Acer", "F12", "F2 oder Entf"},
	{"Apple (Mac)", "Wahltaste ⌥ gedrückt halten", "—"},
	{"Asus", "Esc oder F8", "F2 oder Entf"},
	{"Clevo (Barebone)", "F7", "F2"},
	{"Dell", "F12", "F2"},
	{"Fujitsu", "F12", "F2"},
	{"Gigabyte", "F12", "Entf"},
	{"HP", "F9", "Esc oder F10"},
	{"Huawei / Honor", "F12", "F2"},
	{"Lenovo (IdeaPad)", "F12", "F2"},
	{"Lenovo (ThinkPad)", "F12 (oder Enter beim Start)", "F1; Novo-Knopf"},
	{"LG", "F10", "F2"},
	{"Medion", "F12", "Entf oder F2"},
	{"MSI", "F11", "Entf"},
	{"Microsoft Surface", "Leiser-Taste halten, dann einschalten", "Lauter-Taste halten"},
	{"Samsung", "Esc oder F12", "F2"},
	{"Sony Vaio", "F11 oder Assist-Taste", "F2 oder Assist"},
	{"Toshiba / Dynabook", "F12", "F2"},
	{"Wortmann (Terra)", "F7", "F2 oder Entf"},
}

func cmdBootsec(args []string) error {
	c := find("bootsec")
	fs := flags(c)
	keysOnly := fs.Bool("keys", false, "nur die Boot-Tastentabelle anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *keysOnly {
		printBootKeys()
		return nil
	}

	ui.Header("Boot- und Firmware-Sicherheit")

	// Boot-Modus und Secure Boot (dieser Rechner, bestmöglich).
	mode, sb := bootMode()
	ui.Printf("  Boot-Modus:   %s\n", mode)
	ui.Printf("  Secure Boot:  %s\n", sb)
	if inv := inventory.Collect(); inv != nil {
		fwv := strings.TrimSpace(inv.BIOS)
		if fwv == "" {
			fwv = "unbekannt"
		}
		ui.Printf("  Firmware:     %s\n", fwv)
		if v := strings.TrimSpace(inv.Vendor + " " + inv.Model); v != "" {
			ui.Printf("  Rechner:      %s\n", v)
			if k := lookupBootKey(inv.Vendor); k != nil {
				ui.Printf("  Vom Stick booten: wahrscheinlich %q (Setup: %q)\n", k.menu, k.setup)
			}
		}
	}

	// EFI-Systempartition eines Datenträgers prüfen.
	if len(pos) >= 1 {
		if err := scanESP(pos[0]); err != nil {
			ui.Err("EFI-Partition: %v", err)
		}
	} else {
		ui.Info("Mit „fpt bootsec GERÄT“ die EFI-Systempartition eines Datenträgers auf Bootloader prüfen.")
	}

	ui.Println("")
	ui.Println("Einordnung:")
	ui.Println("  • Auf dem Datenträger liegende Bootteile (EFI-Partition, Bootsektoren) entfernt „fpt clean“")
	ui.Println("    bzw. „fpt wipe“ restlos – damit verschwinden auch dort eingenistete UEFI-Bootkits.")
	ui.Println("  • Ein echter Firmware-Schädling im BIOS-/UEFI-Flash (SPI-Chip) lässt sich damit NICHT entfernen.")
	ui.Println("    Gegenmittel: ein BIOS-Update des Herstellers einspielen und Secure Boot einschalten.")
	ui.Println("  • fpt flasht bewusst keine Firmware – ein falscher Flash macht das Mainboard unbrauchbar.")
	return nil
}

func printBootKeys() {
	ui.Header("Tasten zum Booten vom USB-Stick (je nach Hersteller)")
	ui.Println("  Rechner ausschalten, Stick einstecken, einschalten und die Menü-Taste mehrfach drücken:")
	ui.Println("")
	ui.Printf("  %-22s %-34s %s\n", "Hersteller", "Boot-Menü", "BIOS/Setup")
	ui.Printf("  %-22s %-34s %s\n", "----------", "---------", "----------")
	for _, k := range bootKeys {
		ui.Printf("  %-22s %-34s %s\n", k.vendor, k.menu, k.setup)
	}
	ui.Println("")
	ui.Println("  Tipp: Steht die Taste nicht fest, hilft oft F12. Bei „Fast Boot“/Schnellstart aus Windows:")
	ui.Println("  Umschalt+Neustart → „Ein Gerät verwenden“ → USB. Secure Boot ggf. im Setup kurz ausschalten.")
}

func lookupBootKey(vendor string) *bootKey {
	v := strings.ToLower(vendor)
	for i := range bootKeys {
		key := strings.ToLower(bootKeys[i].vendor)
		head := key
		if j := strings.IndexAny(head, " ("); j > 0 {
			head = head[:j]
		}
		if head != "" && strings.Contains(v, head) {
			return &bootKeys[i]
		}
	}
	return nil
}

// scanESP sucht die EFI-Systempartition und listet die Bootloader; auffällige markiert.
func scanESP(path string) error {
	d, err := openRead(path, false)
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return fmt.Errorf("Partitionstabelle: %v", err)
	}
	efiGUID, _ := part.GPTType("efi")
	var espOff int64 = -1
	for _, p := range t.Partitions {
		if p.TypeGUID == efiGUID || p.Type == 0xEF {
			espOff = int64(p.StartLBA) * int64(t.SectorSize)
			break
		}
	}
	if espOff < 0 {
		ui.Info("Keine EFI-Systempartition gefunden (Legacy-/BIOS-Start oder reines Datenlaufwerk).")
		return nil
	}
	l, err := fsx.OpenAny(disk.NewAlignedReader(d), espOff)
	if err != nil {
		return fmt.Errorf("ESP nicht lesbar: %v", err)
	}
	files, _ := l.List(false, nil)
	var loaders, suspicious []string
	for _, f := range files {
		if f.Dir || !strings.HasSuffix(strings.ToLower(f.Name), ".efi") {
			continue
		}
		loaders = append(loaders, f.Path)
		if !knownEFILoaders[strings.ToLower(f.Name)] {
			suspicious = append(suspicious, f.Path)
		}
	}
	sort.Strings(loaders)
	ui.OK("EFI-Systempartition gefunden – %d Bootloader-Datei(en):", len(loaders))
	for _, p := range loaders {
		mark := ""
		if !knownEFILoaders[strings.ToLower(baseName(p))] {
			mark = "   ⚠ unbekannt – prüfen"
		}
		ui.Printf("    %s%s\n", p, mark)
	}
	if len(suspicious) > 0 {
		ui.Warn("%d unbekannte .efi-Datei(en) – das kann ein Bootkit sein. „fpt clean“ entfernt die ganze EFI-Partition.", len(suspicious))
	} else if len(loaders) > 0 {
		ui.OK("Nur bekannte Bootloader-Namen – unauffällig (keine Garantie; nur eine Namensprüfung).")
	}
	return nil
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// bootMode liest bestmöglich Boot-Modus und Secure-Boot-Status (Linux: efivars).
func bootMode() (mode, secureBoot string) {
	if runtime.GOOS != "linux" {
		return "nur auf dem Linux-Live-System auslesbar", "unbekannt (auf dem Live-System prüfen)"
	}
	if _, err := os.Stat("/sys/firmware/efi"); err != nil {
		return "Legacy/BIOS (kein UEFI)", "entfällt (kein UEFI)"
	}
	mode = "UEFI"
	// SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c: 4 Byte Attribute + 1 Byte Wert.
	const efivars = "/sys/firmware/efi/efivars"
	b, err := os.ReadFile(efivars + "/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c")
	vars, _ := os.ReadDir(efivars)
	switch {
	case os.IsNotExist(err) && len(vars) > 0:
		secureBoot = "nicht vorhanden – diese Firmware bietet kein Secure Boot (oder es ist im BIOS nicht eingerichtet)"
	case err != nil || len(b) < 5:
		secureBoot = "unbekannt (efivars nicht lesbar – als root vom Live-System erneut versuchen)"
	case b[4] == 1:
		secureBoot = "EIN"
	default:
		secureBoot = "AUS – einschalten empfohlen"
	}
	return
}
