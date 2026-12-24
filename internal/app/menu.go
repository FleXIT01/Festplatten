package app

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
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
		ui.Info("%d virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder) ausgeblendet – Gerätepfad direkt eingeben oder „fpt config set show-virtual ja“", hidden)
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
			if !runningLive() {
				continue
			}
			what, q := "reboot", "Rechner jetzt neu starten?"
			if ch == "a" {
				what, q = "poweroff", "Rechner jetzt ausschalten?"
			}
			ui.Warn("Das Live-System vergisst dabei alles – Zertifikate vorher sichern (Punkt 24).")
			if yesNo(q, true) {
				if err := livePower(what); err != nil {
					ui.Warn("%v", err)
					ui.ReadLine("Enter …")
				}
			}
			continue
		case "28":
			menuBackup()
		case "27":
			if dev := pickDevice("Laufwerk"); dev != "" {
				runSub("os", dev)
			}
		case "25":
			runSub("netz")
			if runningLive() && len(wlanInterfaces()) > 0 && yesNo("Mit einem WLAN verbinden?", false) {
				runSub("netz", "wlan")
			}
			ui.Info("Klappt etwas nicht? Menüpunkt 26 speichert eine Diagnose zum Mitschicken.")
		case "26":
			if runningLive() {
				ui.Info("Einen zweiten USB-Stick (FAT32, exFAT oder NTFS) anstecken – nicht den Live-Stick. Die Datei landet dort; dann am anderen Rechner mitschicken.")
				if dev := pickDevice("USB-Stick für die Diagnose"); dev != "" {
					runSub("support", dev)
				}
				break
			}
			def := downloadsDir()
			if !dirExists(def) {
				def = "."
			}
			if to := ui.Ask("Speichern in (Ordner, Datei.zip oder USB-Stick)", def); to != "" {
				runSub("support", to)
			}
		case "0", "q", "exit", "":
			if ch == "" && !ui.InputClosed {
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
			m := ui.Ask("Verfahren (auto = passend zur Laufwerksart)", "auto")
			if _, err := wipe.Get(m); err != nil && m != "auto" {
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
			s := ui.Ask("1) neue Tabelle  2) Partition anlegen  3) löschen  4) formatieren  5) vergrößern  6) verlorene suchen  7) GPT reparieren  8) Bootsektor reparieren  9) Tabelle sichern  u) umbauen (verschieben/Größe)  c) C: vergrößern  p) Platz schaffen  f) Umbau fortsetzen  0) zurück", "0")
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
			case "u", "c", "p", "f":
				var args []string
				switch s {
				case "u":
					ui.Println(ui.T("Je Partition NR:start=…,size=… – z. B. 3:size=200G 4:start=-200G,size=max (Größen mit M/G, size=max bis zum Nachbarn)"))
					args = append([]string{"part", "umbau", dev}, strings.Fields(ui.Ask("Änderungen", ""))...)
				case "c":
					args = []string{"part", "ausdehnen", dev, ui.Ask("Nummer (leer = größte)", "")}
				case "p":
					args = []string{"part", "platz", dev, ui.Ask("Wie viel Platz (z. B. 100G)", ""), ui.Ask("Nummer (leer = größte)", "")}
				case "f":
					args = []string{"part", "umbau", dev, "--resume"}
				}
				if runningLive() {
					args = append(args, "--journal", pickDevice("Zweiter USB-Stick für das Journal (schützt bei Stromausfall)"))
				}
				if s != "f" {
					runSub(append(append([]string{}, args...), "--dry-run")...)
					if !yesNo("So umbauen?", false) {
						break
					}
				}
				runSub(args...)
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
			s := ui.Ask("1) ISO/IMG auf Stick schreiben  2) Windows-Installationsstick  3) Multiboot-Stick  4) Werkzeugstick  5) Linux-Stick (laden + prüfen)  6) Stick wieder normal nutzbar machen  7) fpt-Live-Stick aktualisieren", "5")
			switch s {
			case "5":
				_ = linuxList(ui.Ask("Zielrechner: amd64 (PC), arm64 (Raspberry Pi 3/4/5, ARM), armhf (ältere Pi) – leer = alle", ""))
				runSub("usb", "linux", ui.Ask("System (Name aus der Liste) oder eigene Datei", "ubuntu"), pickDevice("USB-Stick oder SD-Karte"))
			case "6":
				runSub("usb", "reset", pickDevice("USB-Stick"))
			case "7":
				// ohne Laufwerksangabe sucht fpt den angesteckten fpt-Live-Stick (im Live-System: den eigenen)
				if runningLive() && len(lanIPsFn()) == 0 {
					waitWLANDrivers()
					if len(wlanInterfaces()) > 0 && yesNo("Noch keine Netzwerkverbindung – jetzt mit einem WLAN verbinden?", true) {
						runSub("netz", "wlan")
					}
				}
				runSub("usb", "update")
			case "1":
				runSub("usb", "write", ui.Ask("ISO/IMG-Datei", ""), pickDevice("USB-Stick"))
			case "2":
				runSub("usb", "windows", ui.Ask("Windows-ISO", ""), pickDevice("USB-Stick"))
			case "3":
				runSub("usb", "multiboot", pickDevice("USB-Stick"), "--iso", ui.Ask("ISO-Dateien gleich mitkopieren (Komma-getrennt, leer = keine)", ""))
			default:
				runSub("usb", "kit", pickDevice("USB-Stick oder Ordner"))
			}
		case "14":
			runSub("vendor", pickDevice("Laufwerk"))
		case "15":
			runSub("cert", "verify", ui.Ask("Zertifikat (.json)", ""))
		case "16":
			runSub("gui")
		case "17":
			s := ui.Ask("1) BitLocker/LUKS/VeraCrypt/FileVault prüfen  2) entschlüsseltes Image erstellen  3) Opal-Status  4) Opal entsperren  5) Opal PSID-Werksreset  6) Laufwerk verschlüsseln  7) Dateien entschlüsselt kopieren  8) im Dateimanager öffnen  9) wieder schließen", "1")
			switch s {
			case "1":
				runSub("unlock", pickDevice("Laufwerk oder Image"))
			case "2":
				runSub("unlock", pickDevice("Laufwerk oder Image"), "--out", ui.Ask("Ziel-Image", "entschluesselt.img"))
			case "3":
				runSub("opal", pickDevice("Laufwerk"))
			case "4":
				runSub("opal", pickDevice("Laufwerk"), "--unlock", "--user", ui.Ask("Benutzer", "Admin1"))
			case "5":
				runSub("opal", pickDevice("Laufwerk"), "--psid-revert", ui.Ask("PSID vom Etikett", ""))
			case "6":
				def, kinds := "1", []string{"veracrypt", "luks", "bitlocker", "apfs"}
				if runtime.GOOS == "linux" {
					def = "2"
				}
				q := "1) VeraCrypt (alle Systeme)  2) LUKS2 (Linux)  3) BitLocker (für Windows)  4) APFS (Mac)"
				if runtime.GOOS == "windows" { // nur hier verschlüsselt das System selbst, ohne zu löschen
					q = "1) VeraCrypt (alle Systeme)  2) LUKS2 (Linux)  3) BitLocker (Windows, Daten bleiben)  4) APFS (Mac)"
				}
				k := ui.Ask(q, def)
				if i := strings.Index("1234", k); len(k) == 1 && i >= 0 {
					args := []string{"encrypt", pickDevice("Laufwerk"), "--type", kinds[i]}
					if kinds[i] != "apfs" && yesNo("Dateien auf dem Laufwerk behalten? (nein = alles löschen und neu anlegen)", true) {
						args = append(args, "--keep")
					}
					runSub(args...)
				}
			case "7":
				runSub("unlock", pickDevice("Laufwerk oder Image"), "--files", ui.Ask("Zielordner", "entschluesselt"))
			case "8":
				runSub("unlock", pickDevice("Laufwerk oder Image"), "--mount")
			case "9":
				runSub("unlock", pickDevice("Laufwerk oder Image"), "--lock")
			}
		case "18":
			ui.Println("  Mitglieder mit Leerzeichen trennen, fehlende Platte als 'missing'.")
			runSub(append([]string{"raid", "detect"}, strings.Fields(ui.Ask("RAID-Mitglieder (Geräte oder Images)", ""))...)...)
		case "19":
			if yesNo("Alle Laufwerke freigeben?", true) {
				runSub("serve", "--all")
			} else {
				runSub("serve", pickDevice("Laufwerk"))
			}
		case "20":
			if err := remoteAllowed(); err != nil {
				ui.Warn("%v", err)
				break
			}
			ui.Println("  Rechte der Fernbedienung: alles (auch löschen) · retten (Daten retten, nichts löschen) · lesen (nur ansehen)")
			r := strings.ToLower(ui.Ask("Rechte", "alles"))
			if rightsLevels[r] == 0 {
				r = "alles"
			}
			if runningLive() && len(lanIPsFn()) == 0 {
				waitWLANDrivers()
				if len(wlanInterfaces()) > 0 && yesNo("Noch keine Netzwerkverbindung – jetzt mit einem WLAN verbinden?", true) {
					runSub("netz", "wlan")
				}
			}
			runSub("gui", "--remote", "--rights", r)
		case "21":
			m := ui.Ask("Verfahren (auto = passend zur Laufwerksart)", "auto")
			if yesNo("Jedes ab jetzt angeschlossene Laufwerk wird gelöscht – starten?", false) {
				runSub("station", "--confirm-station", "--method", m)
			}
		case "22":
			dev := pickDevice("Zu reinigendes Laufwerk")
			fsn := ui.Ask("Neues Dateisystem (fat32, ntfs, exfat, ext4)", "fat32")
			runSub("clean", dev, "--fs", fsn, "--proof")
		case "23":
			runSub("bootsec")
			if yesNo("EFI-Partition eines Laufwerks auf auffällige Bootloader prüfen?", true) {
				if dev := pickDevice("Laufwerk"); dev != "" {
					runSub("bootsec", dev)
				}
			}
			if yesNo("Tabelle der Boot-Tasten je Hersteller zeigen?", false) {
				runSub("bootsec", "--keys")
			}
		case "24":
			ui.Info("Einen zweiten USB-Stick (FAT32, exFAT oder NTFS) anstecken – nicht den Live-Stick.")
			if dev := pickDevice("USB-Stick für die Zertifikate"); dev != "" {
				runSub("cert", "save", dev)
			}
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
