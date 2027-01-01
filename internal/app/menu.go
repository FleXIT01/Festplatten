package app

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "menu", group: "Werkzeuge", short: "Interaktives Menü (Standard ohne Befehl)", usage: "menu",
		run: func([]string) error { return runMenu() }})
}

func pickDevice(prompt string) string {
	list, hidden, _ := listDrives(false)
	ui.Println()
	for i, d := range list {
		sys := ""
		if d.System {
			sys = ui.Red(" [SYSTEM]")
		} else if runningLive() && isLiveMedium(d.Path) {
			sys = ui.Red(" [LIVE-STICK]")
		}
		ui.Printf("  %2d) %-22s %10s  %-8s %s%s\n", i+1, d.Path, ui.SI(d.Size), d.MediaType(), trunc(d.Model, 30), sys)
	}
	if hidden > 0 {
		ui.Info("Ausgeblendete virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder): %d – Gerätepfad direkt eingeben oder „fpt config set show-virtual ja“", hidden)
	}
	s := ui.Ask(ui.T(prompt)+ui.T(" (Nummer, Gerätepfad oder Image-Datei)"), "")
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
	ui.ReadLine(ui.Dim(ui.T("\n[Eingabe] weiter ...")))
}

func atomicReset() { Stop = 0 }

func yesNo(q string, def bool) bool {
	d := "n"
	if def {
		d = "j"
	}
	yes := map[string]string{"de": "j", "en": "y", "fr": "o", "it": "s", "es": "s", "nl": "j", "pl": "t"}[ui.Lang]
	if yes == "" {
		yes = "j"
	}
	if def {
		d = yes
	}
	s := strings.ToLower(ui.Ask(ui.T(q)+" ("+yes+"/n)", d))
	switch s {
	case yes, "j", "ja", "y", "yes", "o", "oui", "s", "si", "sí", "t", "tak":
		return true
	}
	return false
}

// menuItems sind die Punkte des Textmenüs (auch im Live-System). Die Funktionsreferenz (docs/FUNKTIONEN.md)
// wird daraus erzeugt – ein neuer Punkt braucht dort eine Beschreibung (TestFunktionsreferenz).
var menuItems = []string{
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
	"USB-Stick: Linux (PC/ARM) · ISO schreiben · Windows-Installationsstick · Multiboot · Werkzeugstick · zurücksetzen · fpt-Live-Stick aktualisieren",
	"Hersteller & Firmware",
	"Zertifikat prüfen",
	"Browser-Oberfläche starten",
	"Verschlüsselung: BitLocker / LUKS / VeraCrypt / FileVault entschlüsseln · Opal-Laufwerke",
	"RAID rekonstruieren (auch ohne Metadaten, mit fehlenden Platten)",
	"Laufwerke im Netzwerk freigeben (Rettung von einem anderen Rechner)",
	"Oberfläche am Handy oder Laptop bedienen (Fernbedienung, QR-Code)",
	"Löschstation (neu angeschlossene Laufwerke automatisch löschen)",
	"Infizierte/fremde Platte sicher reinigen (überschreiben + neu anlegen, nichts wird eingehängt)",
	"Boot- & Firmware-Sicherheit (Secure Boot, EFI-Partition prüfen, Boot-Tasten)",
	"Zertifikate auf USB-Stick sichern (wichtig im Live-System – es vergisst beim Ausschalten alles)",
	"Netzwerk & WLAN (Kabel, Adresse, fehlende Treiber · im Live-System mit WLAN verbinden)",
	"Diagnose speichern – für Fehlermeldungen (Netzwerk, Treiber, Hardware, Laufwerke; ohne Kennwörter)",
	"Welches Betriebssystem ist auf einem Laufwerk? (Windows, Linux, macOS, Android – nur lesen)",
	"Sichern & Wiederherstellen (Laufwerk sichern, Stände, Dateien holen, zurückspielen)",
	"System startet nicht mehr (Linux oder Windows untersuchen und reparieren, vom Live-Stick)",
	"Berichte ansehen und auf GitHub melden (auch später, vom fpt-Stick)",
}

// langMenuLabel steht in allen Sprachen da – wer die aktuelle nicht lesen kann, findet so die Auswahl.
const langMenuLabel = "Sprache · Language · Langue · Lingua · Idioma · Taal · Język"

// menuLang wechselt die Sprache des Menüs (gilt auch für die aufgerufenen Befehle).
func menuLang() {
	for i, l := range ui.Langs {
		fmt.Printf("  %s %s\n", ui.Cyan(fmt.Sprintf("%d)", i+1)), l[1])
	}
	ch := strings.TrimSpace(ui.ReadLine("> "))
	n, err := strconv.Atoi(ch)
	if err != nil || n < 1 || n > len(ui.Langs) {
		return
	}
	ui.SetLang(ui.Langs[n-1][0])
	os.Setenv("FPT_LANG", ui.Lang)
}

func runMenu() error {
	inMenu = true
	for {
		fmt.Print("\x1b[2J\x1b[H")
		ui.Printf("%s\n", ui.Bold(fmt.Sprintf("═══ %s %s ═══", fpt.AppName, fpt.Version)))
		if !isAdmin() {
			ui.Warn("Ohne Administrator-/Root-Rechte sind keine Laufwerksoperationen möglich.")
		}
		if v := oldWindows(); v != "" {
			ui.Warn("%s bekommt keine Sicherheitsupdates mehr – am besten vom Internet trennen oder den fpt-Live-Stick verwenden.", v)
		}
		items := menuItems
		for i, it := range items {
			ui.Printf("  %s %s\n", ui.Cyan(fmt.Sprintf("%2d)", i+1)), it)
		}
		if runningLive() {
			ui.Printf("  %s %s   %s %s\n", ui.Cyan(" n)"), ui.T("Neustart"), ui.Cyan("a)"), ui.T("Ausschalten"))
		}
		fmt.Printf("  %s %s\n", ui.Cyan(" s)"), langMenuLabel)
		ui.Printf("  %s %s\n", ui.Cyan(" 0)"), ui.T("Beenden"))
		ch := strings.ToLower(strings.TrimSpace(ui.ReadLine("\nAuswahl: ")))
		switch ch {
		case "s":
			menuLang()
			continue
		case "n", "a":
			menuPower(ch)
			continue
		case "0", "q", "exit", "":
			if ch == "" && !ui.InputClosed {
				continue
			}
			return nil
		default:
			if n, err := strconv.Atoi(ch); err == nil && n >= 1 && n <= len(menuActions) {
				menuActions[n-1]()
			}
		}
	}
}

// menuPower startet das Live-System neu (n) oder schaltet es aus (a).
func menuPower(ch string) {
	if !runningLive() {
		return
	}
	what, q := "reboot", "Rechner jetzt neu starten?"
	if ch == "a" {
		what, q = "poweroff", "Rechner jetzt ausschalten?"
	}
	if flushToStick(true); stickSaved() {
		ui.OK("Zertifikate, Nachweise und Berichte sind auf dem fpt-Stick gesichert.")
	} else {
		ui.Warn("Das Live-System vergisst dabei alles – Zertifikate vorher sichern (Punkt 24).")
	}
	if yesNo(q, true) {
		if err := livePower(what); err != nil {
			ui.Warn("%v", err)
			ui.ReadLine("Enter …")
		}
	}
}

// menuBackup ist das Untermenü „Sichern & Wiederherstellen“ (Menüpunkt 28).
func menuBackup() {
	ui.Println()
	for i, t := range []string{"Jetzt sichern", "Stände anzeigen", "Dateien aus Sicherung holen", "Laufwerk zurückspielen", "Sicherung prüfen"} {
		ui.Printf("  %d) %s\n", i+1, ui.T(t))
	}
	ch := strings.TrimSpace(ui.ReadLine(ui.T("\nAuswahl: ")))
	if ch < "1" || ch > "5" || len(ch) != 1 {
		return
	}
	dir := ui.Ask(ui.T("Sicherungsordner (auf einem ANDEREN Laufwerk)"), "")
	if dir == "" {
		return
	}
	switch ch {
	case "1":
		if src := pickDevice("Was sichern?"); src != "" {
			runSub("backup", "run", src, dir)
		}
	case "2":
		runSub("backup", "list", dir)
	case "3":
		stand := ui.Ask(ui.T("Stand (Nummer aus „Stände anzeigen“, leer = neuester)"), "")
		out := ui.Ask(ui.T("Hierhin kopieren"), "")
		if out != "" {
			if stand != "" {
				dir += "@" + stand
			}
			runSub("backup", "files", dir, "--out", out)
		}
	case "4":
		stand := ui.Ask(ui.T("Stand (Nummer, leer = neuester)"), "")
		if dst := pickDevice("Ziel (wird überschrieben)"); dst != "" {
			if stand != "" {
				dir += "@" + stand
			}
			runSub("backup", "restore", dir, dst)
		}
	case "5":
		runSub("backup", "check", dir, "--full")
	}
}
