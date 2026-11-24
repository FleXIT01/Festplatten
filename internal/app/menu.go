package app

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

func init() {
	register(&command{name: "menu", group: "Werkzeuge", short: "Interaktives Menü (Standard ohne Befehl)", usage: "menu",
		run: func([]string) error { return runMenu() }})
}

func pickDevice(prompt string) string {
	list, _ := disk.List()
	fmt.Println()
	for i, d := range list {
		sys := ""
		if d.System {
			sys = ui.Red(" [SYSTEM]")
		}
		fmt.Printf("  %2d) %-22s %10s  %-8s %s%s\n", i+1, d.Path, ui.SI(d.Size), d.MediaType(), trunc(d.Model, 30), sys)
	}
	s := ui.Ask(prompt+" (Nummer, Gerätepfad oder Image-Datei)", "")
	if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(list) {
		return list[n-1].Path
	}
	return s
}

func runSub(args ...string) {
	var clean []string
	for _, a := range args {
		if a != "" {
			clean = append(clean, a)
		}
	}
	c := find(clean[0])
	if c == nil {
		return
	}
	atomicReset()
	if err := safeRun(c, clean[1:]); err != nil {
		ui.Err("%v", err)
	}
	ui.ReadLine(ui.Dim("\n[Eingabe] weiter ..."))
}

func atomicReset() { Stop = 0 }

func yesNo(q string, def bool) bool {
	d := "n"
	if def {
		d = "j"
	}
	s := strings.ToLower(ui.Ask(q+" (j/n)", d))
	return s == "j" || s == "ja" || s == "y"
}

func runMenu() error {
	for {
		fmt.Print("\x1b[2J\x1b[H")
		fmt.Printf("%s\n", ui.Bold(fmt.Sprintf("═══ %s %s ═══", fpt.AppName, fpt.Version)))
		if !isAdmin() {
			ui.Warn("Ohne Administrator-/Root-Rechte sind keine Laufwerksoperationen möglich.")
		}
		items := []string{
			"Laufwerke anzeigen",
			"Laufwerk-Details (Partitionen, HPA/DCO, Löschfähigkeiten)",
			"Sicher löschen – Überschreiben nach Standard + Zertifikat",
			"Hardware-Löschung – SSD/NVMe Sanitize, Secure Erase, Crypto Erase",
			"Dateien/Ordner sicher löschen · freien Speicher überschreiben",
			"Gelöschte Dateien wiederherstellen (mit Namen & Ordnern)",
			"Dateien per Signatur suchen (Carving, ohne Dateisystem)",
			"Defektes Laufwerk retten (Image mit Fehlerumgehung)",
			"Klonen · Image erstellen · Image zurückspielen",
			"Partitionen: anzeigen, anlegen, löschen, formatieren, suchen, reparieren",
			"SMART / Gesundheit / Selbsttest",
			"Oberflächentest · Benchmark · Fälschungstest (USB/SD)",
			"USB-Stick: ISO bootfähig schreiben · Werkzeugstick",
			"Hersteller & Firmware",
			"Zertifikat prüfen",
			"Browser-Oberfläche starten",
		}
		for i, it := range items {
			fmt.Printf("  %s %s\n", ui.Cyan(fmt.Sprintf("%2d)", i+1)), it)
		}
		fmt.Printf("  %s Beenden\n", ui.Cyan(" 0)"))
		ch := ui.ReadLine("\nAuswahl: ")
		switch ch {
		case "0", "q", "exit", "":
			if ch == "" {
				continue
			}
			return nil
		case "1":
			runSub("list", "--smart")
		case "2":
			runSub("info", pickDevice("Laufwerk"))
		case "3":
			dev := pickDevice("Zu löschendes Laufwerk (mehrere mit Leerzeichen)")
			printMethods()
			m := ui.Ask("Verfahren", "fpt-secure")
			if _, err := wipe.Get(m); err != nil {
				ui.Err("%v", err)
				ui.ReadLine("")
				continue
			}
			v := ui.Ask("Verifikation (last/all/sample:10/none)", "last")
			op := ui.Ask("Bearbeiter fürs Zertifikat", os.Getenv("FPT_OPERATOR"))
			args := []string{"wipe", "--method", m, "--verify", v, "--remove-hpa"}
			if op != "" {
				args = append(args, "--operator", op)
			}
			devs := strings.Fields(dev)
			if len(devs) > 1 && yesNo("Parallel löschen?", true) {
				args = append(args, "--parallel")
			}
			runSub(append(args, devs...)...)
		case "4":
			dev := pickDevice("SSD/NVMe/HDD")
			runSub("sanitize", dev, "--info")
			m := ui.Ask("Verfahren-ID (oder auto, leer = abbrechen)", "auto")
			if m != "" {
				runSub("sanitize", dev, "--method", m)
			}
		case "5":
			s := ui.Ask("1) Dateien/Ordner shreddern  2) freien Speicher überschreiben", "1")
			if s == "2" {
				runSub("wipe-free", ui.Ask("Ordner/Laufwerk (z. B. D:\\ oder /mnt/usb)", ""))
			} else {
				runSub(append([]string{"shred"}, strings.Fields(ui.Ask("Dateien/Ordner (Leerzeichen-getrennt)", ""))...)...)
			}
		case "6":
			dev := pickDevice("Quelle (Laufwerk oder Image)")
			f := ui.Ask("Filter (z. B. *.jpg, leer = alle)", "")
			out := ui.Ask("Zielordner (leer = nur anzeigen; NICHT auf der Quelle!)", "")
			args := []string{"undelete", dev}
			if f != "" {
				args = append(args, "--filter", f)
			}
			if out != "" {
				args = append(args, "--out", out)
			}
			runSub(args...)
		case "7":
			dev := pickDevice("Quelle")
			t := ui.Ask("Typen (leer = alle; z. B. bilder,office,video)", "")
			out := ui.Ask("Zielordner (NICHT auf der Quelle!)", "fpt-carve")
			args := []string{"carve", dev, out}
			if t != "" {
				args = append(args, "--types", t)
			}
			runSub(args...)
		case "8":
			src := pickDevice("Defektes Laufwerk")
			dst := ui.Ask("Ziel (Image-Datei auf ANDEREM Laufwerk oder Gerät)", "rettung.img")
			runSub("rescue", src, dst, "--retries", ui.Ask("Wiederholungen", "3"))
		case "9":
			s := ui.Ask("1) Klonen  2) Image erstellen  3) Image zurückspielen  4) Image prüfen", "1")
			switch s {
			case "1":
				runSub("clone", pickDevice("Quelle"), pickDevice("Ziel"))
			case "2":
				runSub("image", "create", pickDevice("Quelle"), ui.Ask("Image-Datei (.img oder .img.gz)", "sicherung.img.gz"))
			case "3":
				runSub("image", "restore", ui.Ask("Image-Datei", ""), pickDevice("Ziel"))
			case "4":
				runSub("image", "verify", ui.Ask("Image-Datei", ""))
			}
		case "10":
			dev := pickDevice("Laufwerk")
			runSub("part", "show", dev)
			s := ui.Ask("1) neue Tabelle  2) Partition anlegen  3) löschen  4) formatieren  5) vergrößern  6) verlorene suchen  7) GPT reparieren  8) Bootsektor reparieren  9) Tabelle sichern  0) zurück", "0")
			switch s {
			case "1":
				runSub("part", "create-table", dev, ui.Ask("gpt oder mbr", "gpt"))
			case "2":
				runSub("part", "add", dev, "--size", ui.Ask("Größe (leer = Rest)", ""), "--format", ui.Ask("Dateisystem (fat32, ntfs, ext4, exfat, leer = keins)", ""), "--label", ui.Ask("Name", ""))
			case "3":
				runSub("part", "delete", dev, ui.Ask("Nummer", ""))
			case "4":
				runSub("part", "format", dev, ui.Ask("Nummer", "1"), "--fs", ui.Ask("Dateisystem", "fat32"), "--label", ui.Ask("Name", ""))
			case "5":
				runSub("part", "grow", dev, ui.Ask("Nummer", ""))
			case "6":
				args := []string{"part", "scan", dev}
				if yesNo("Tiefensuche (langsamer)?", false) {
					args = append(args, "--deep")
				}
				runSub(args...)
				if yesNo("Gefundene Partitionen als neue Tabelle schreiben?", false) {
					runSub(append(args, "--write", ui.Ask("gpt oder mbr", "gpt"))...)
				}
			case "7":
				runSub("part", "fix", dev)
			case "8":
				runSub("part", "bootfix", dev, ui.Ask("Nummer", "1"))
			case "9":
				runSub("part", "backup", dev, ui.Ask("Datei", "partitionstabelle.json"))
			}
		case "11":
			dev := pickDevice("Laufwerk")
			runSub("smart", dev, "--log")
			if t := ui.Ask("Selbsttest starten? (short/long, leer = nein)", ""); t != "" {
				runSub("smart", dev, "--test", t)
			}
		case "12":
			s := ui.Ask("1) Oberflächentest  2) Benchmark  3) Fälschungstest", "1")
			switch s {
			case "1":
				runSub("surface", pickDevice("Laufwerk"), "--mode", ui.Ask("Modus (read/verify/refresh/remap/write)", "read"))
			case "2":
				runSub("bench", pickDevice("Laufwerk oder Ordner"))
			case "3":
				runSub("fakecheck", pickDevice("Stick (Gerät = schnell) oder Ordner (= voll)"))
			}
		case "13":
			s := ui.Ask("1) ISO/IMG auf Stick schreiben  2) Werkzeugstick erstellen", "1")
			if s == "1" {
				runSub("usb", "write", ui.Ask("ISO/IMG-Datei", ""), pickDevice("USB-Stick"))
			} else {
				runSub("usb", "kit", pickDevice("USB-Stick oder Ordner"))
			}
		case "14":
			runSub("vendor", pickDevice("Laufwerk"))
		case "15":
			runSub("cert", "verify", ui.Ask("Zertifikat (.json)", ""))
		case "16":
			runSub("gui")
		}
	}
}
