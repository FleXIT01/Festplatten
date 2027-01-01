package app

import (
	"os"
	"runtime"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

// menuActions gehört Zeile für Zeile zu menuItems: Punkt 1 ist der erste Eintrag.
var menuActions = []func(){
	menuList,
	menuInfo,
	menuWipe,
	menuSanitize,
	menuShred,
	menuUndelete,
	menuCarve,
	menuRescue,
	menuImage,
	menuPart,
	menuSmart,
	menuTest,
	menuUSB,
	menuVendor,
	menuCertVerify,
	menuGUI,
	menuCrypt,
	menuRaid,
	menuServe,
	menuRemote,
	menuStation,
	menuClean,
	menuBootSec,
	menuCertSave,
	menuNet,
	menuSupport,
	menuOS,
	menuBackup,
	menuSysRepair,
	menuReport,
}

// menuList ist Menüpunkt 1.
func menuList() {
	runSub("list", "--smart")
}

// menuInfo ist Menüpunkt 2.
func menuInfo() {
	runSub("info", pickDevice("Laufwerk"))
}

// menuWipe ist Menüpunkt 3.
func menuWipe() {
	dev := pickDevice("Zu löschendes Laufwerk (mehrere mit Leerzeichen)")
	printMethods()
	m := ui.Ask("Verfahren (auto = passend zur Laufwerksart)", "auto")
	if _, err := wipe.Get(m); err != nil && m != "auto" {
		ui.Err("%v", err)
		ui.ReadLine("")
		return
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
}

// menuSanitize ist Menüpunkt 4.
func menuSanitize() {
	dev := pickDevice("SSD/NVMe/HDD")
	runSub("sanitize", dev, "--info")
	m := ui.Ask("Verfahren-ID (oder auto, leer = abbrechen)", "auto")
	if m != "" {
		runSub("sanitize", dev, "--method", m)
	}
}

// menuShred ist Menüpunkt 5.
func menuShred() {
	s := ui.Ask("1) Dateien/Ordner shreddern  2) freien Speicher überschreiben", "1")
	if s == "2" {
		runSub("wipe-free", ui.Ask("Ordner/Laufwerk (z. B. D:\\ oder /mnt/usb)", ""))
	} else {
		runSub(append([]string{"shred"}, strings.Fields(ui.Ask("Dateien/Ordner (Leerzeichen-getrennt)", ""))...)...)
	}
}

// menuUndelete ist Menüpunkt 6.
func menuUndelete() {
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
}

// menuCarve ist Menüpunkt 7.
func menuCarve() {
	dev := pickDevice("Quelle")
	t := ui.Ask("Typen (leer = alle; z. B. bilder,office,video)", "")
	out := ui.Ask("Zielordner (NICHT auf der Quelle!)", "fpt-carve")
	args := []string{"carve", dev, out}
	if t != "" {
		args = append(args, "--types", t)
	}
	runSub(args...)
}

// menuRescue ist Menüpunkt 8.
func menuRescue() {
	src := pickDevice("Defektes Laufwerk")
	dst := ui.Ask("Ziel (Image-Datei auf ANDEREM Laufwerk oder Gerät)", "rettung.img")
	runSub("rescue", src, dst, "--retries", ui.Ask("Wiederholungen", "3"))
}

// menuImage ist Menüpunkt 9.
func menuImage() {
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
}

// menuPart ist Menüpunkt 10.
func menuPart() {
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
				return
			}
		}
		runSub(args...)
	}
}

// menuSmart ist Menüpunkt 11.
func menuSmart() {
	dev := pickDevice("Laufwerk")
	runSub("smart", dev, "--log")
	if t := ui.Ask("Selbsttest starten? (short/long, leer = nein)", ""); t != "" {
		args := []string{"smart", dev, "--test", t}
		if t == "short" { // zwei Minuten: gleich zusehen
			args = append(args, "--wait")
		}
		runSub(args...)
	}
}

// menuTest ist Menüpunkt 12.
func menuTest() {
	s := ui.Ask("1) Oberflächentest  2) Benchmark  3) Fälschungstest  4) Laufwerks-Check mit Urteil", "4")
	switch s {
	case "1":
		runSub("surface", pickDevice("Laufwerk"), "--mode", ui.Ask("Modus (read/verify/refresh/remap/write)", "read"))
	case "2":
		runSub("bench", pickDevice("Laufwerk oder Ordner"))
	case "4":
		runSub("check", pickDevice("Laufwerk"))
	case "3":
		runSub("fakecheck", pickDevice("Stick (Gerät = schnell) oder Ordner (= voll)"))
	}
}

// menuUSB ist Menüpunkt 13.
func menuUSB() {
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
		_ = linuxList("amd64")
		systems := ui.Ask("Systeme aus der Liste, mit Komma getrennt, z. B. ubuntu,debian (leer = keine)", "")
		runSub("usb", "multiboot", pickDevice("USB-Stick"), "--system", systems, "--iso", ui.Ask("Eigene ISO-Dateien, z. B. Windows, mit Komma getrennt (leer = keine)", ""))
	default:
		runSub("usb", "kit", pickDevice("USB-Stick oder Ordner"))
	}
}

// menuVendor ist Menüpunkt 14.
func menuVendor() {
	runSub("vendor", pickDevice("Laufwerk"))
}

// menuCertVerify ist Menüpunkt 15.
func menuCertVerify() {
	runSub("cert", "verify", ui.Ask("Zertifikat (.json)", ""))
}

// menuGUI ist Menüpunkt 16.
func menuGUI() {
	runSub("gui")
}

// menuCrypt ist Menüpunkt 17.
func menuCrypt() {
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
}

// menuRaid ist Menüpunkt 18.
func menuRaid() {
	ui.Println("  Mitglieder mit Leerzeichen trennen, fehlende Platte als 'missing'.")
	runSub(append([]string{"raid", "detect"}, strings.Fields(ui.Ask("RAID-Mitglieder (Geräte oder Images)", ""))...)...)
}

// menuServe ist Menüpunkt 19.
func menuServe() {
	if yesNo("Alle Laufwerke freigeben?", true) {
		runSub("serve", "--all")
	} else {
		runSub("serve", pickDevice("Laufwerk"))
	}
}

// menuRemote ist Menüpunkt 20.
func menuRemote() {
	if err := remoteAllowed(); err != nil {
		ui.Warn("%v", err)
		return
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
}

// menuStation ist Menüpunkt 21.
func menuStation() {
	m := ui.Ask("Verfahren (auto = passend zur Laufwerksart)", "auto")
	if yesNo("Jedes ab jetzt angeschlossene Laufwerk wird gelöscht – starten?", false) {
		runSub("station", "--confirm-station", "--method", m)
	}
}

// menuClean ist Menüpunkt 22.
func menuClean() {
	dev := pickDevice("Zu reinigendes Laufwerk")
	fsn := ui.Ask("Neues Dateisystem (fat32, ntfs, exfat, ext4)", "fat32")
	runSub("clean", dev, "--fs", fsn, "--proof")
}

// menuBootSec ist Menüpunkt 23.
func menuBootSec() {
	runSub("bootsec")
	if yesNo("EFI-Partition eines Laufwerks auf auffällige Bootloader prüfen?", true) {
		if dev := pickDevice("Laufwerk"); dev != "" {
			runSub("bootsec", dev)
		}
	}
	if yesNo("Tabelle der Boot-Tasten je Hersteller zeigen?", false) {
		runSub("bootsec", "--keys")
	}
}

// menuCertSave ist Menüpunkt 24.
func menuCertSave() {
	ui.Info("Einen zweiten USB-Stick (FAT32, exFAT oder NTFS) anstecken – nicht den Live-Stick.")
	if dev := pickDevice("USB-Stick für die Zertifikate"); dev != "" {
		runSub("cert", "save", dev)
	}
}

// menuNet ist Menüpunkt 25.
func menuNet() {
	runSub("netz")
	if runningLive() && len(wlanInterfaces()) > 0 && yesNo("Mit einem WLAN verbinden?", false) {
		runSub("netz", "wlan")
	}
	ui.Info("Klappt etwas nicht? Menüpunkt 26 speichert eine Diagnose zum Mitschicken.")
}

// menuSupport ist Menüpunkt 26.
func menuSupport() {
	if runningLive() {
		ui.Info("Einen zweiten USB-Stick (FAT32, exFAT oder NTFS) anstecken – nicht den Live-Stick. Die Datei landet dort; dann am anderen Rechner mitschicken.")
		if dev := pickDevice("USB-Stick für die Diagnose"); dev != "" {
			runSub("support", dev)
		}
		return
	}
	def := downloadsDir()
	if !dirExists(def) {
		def = "."
	}
	if to := ui.Ask("Speichern in (Ordner, Datei.zip oder USB-Stick)", def); to != "" {
		runSub("support", to)
	}
}

// menuOS ist Menüpunkt 27.
func menuOS() {
	if dev := pickDevice("Laufwerk"); dev != "" {
		runSub("os", dev)
	}
}
