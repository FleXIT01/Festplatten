package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// Rechtestufen der Oberfläche (vor allem für die Fernbedienung im Netz). Der Server setzt sie selbst durch –
// ein Zugangsschlüssel allein berechtigt dann nicht mehr zu jedem Befehl.
//
//	lesen  – nur ansehen und Diagnose (nichts wird geschrieben, kein Laufwerk verändert)
//	retten – zusätzlich Daten retten/sichern; geschrieben werden nur neue Dateien, nie die Quelle
//	alles  – auch Löschen, Partitionieren, Klonen, Firmware (Standard, wie bisher)
var rightsLevels = map[string]int{"lesen": 1, "retten": 2, "alles": 3}

// commandLevel ordnet einen Aufruf der nötigen Stufe zu. Unbekanntes gilt als „alles“ (sicherer Standard).
func commandLevel(args []string) int {
	if len(args) == 0 {
		return 3
	}
	has := func(flag string) bool {
		for _, a := range args[1:] {
			if a == flag || strings.HasPrefix(a, flag+"=") {
				return true
			}
		}
		return false
	}
	c := find(args[0])
	if c == nil {
		return 3
	}
	switch c.name {
	case "update":
		if has("--install") {
			return 3 // ersetzt das Programm selbst
		}
		return 1
	case "list", "info", "smart", "advise", "bootsec", "inventory", "vendor", "os":
		return 1
	case "sysrepair":
		if has("--submit") {
			return 1
		}
		return 3
	case "hwtest":
		if has("--destructive") {
			return 3
		}
		return 1
	case "surface":
		for i, a := range args {
			if (a == "--mode" && i+1 < len(args) && args[i+1] != "read") || (strings.HasPrefix(a, "--mode=") && a != "--mode=read") {
				return 3
			}
		}
		return 1
	case "cert":
		if len(args) > 1 && (args[1] == "save" || args[1] == "sichern" || args[1] == "kopieren" || args[1] == "timestamp" || args[1] == "zeitstempel") {
			return 2 // legt Dateien an bzw. fragt einen fremden Dienst an
		}
		return 1
	case "image":
		if len(args) > 1 && (args[1] == "create" || args[1] == "verify" || args[1] == "erstellen" || args[1] == "pruefen") {
			if writesToDevice("image", args) {
				return 3
			}
			return 2
		}
		return 3
	case "backup":
		sub := ""
		if len(args) > 1 {
			sub = args[1]
		}
		switch sub {
		case "list", "ls", "liste", "staende", "check", "pruefe", "prüfen":
			return 1
		case "schedule", "zeitplan", "plan":
			if len(args) > 2 && (args[2] == "list" || args[2] == "ls" || args[2] == "liste") {
				return 1
			}
			return 3 // richtet einen Systemdienst ein bzw. entfernt ihn
		case "run", "jetzt", "start", "init", "prune", "aufraeumen", "aufräumen", "files", "dateien", "export", "create", "erstellen", "verify", "pruefen":
			if writesToDevice("backup", args) {
				return 3
			}
			return 2
		}
		return 3 // restore (überschreibt ein Laufwerk), run-job
	case "support":
		if has("--force") {
			return 3 // auch ein Nicht-USB-Laufwerk einhängen und beschreiben
		}
		return 2 // legt eine ZIP-Datei an (auf einem USB-Stick wie „cert save“: einhängen, Datei schreiben)
	case "mobile":
		if len(args) > 1 && (args[1] == "info" || args[1] == "backup") {
			return 2
		}
		return 3
	case "unlock":
		if has("--remove") || has("-remove") || writesToDevice(c.name, args) {
			return 3 // entschlüsselt das Laufwerk selbst
		}
		return 2
	case "undelete", "carve", "rescue", "rescue-report", "repair", "photos", "thumbs", "dbrecover", "vss", "raid", "lvm", "spaces", "search",
		"crack", "findkey", "keyshare", "serve":
		if writesToDevice(c.name, args) {
			return 3 // Ziel ist ein Laufwerk: überschreibt dessen Inhalt – das ist kein „Retten“ mehr
		}
		return 2
	}
	return 3
}

// rightsWriteGuard liefert für eingeschränkte Stufen die Schreibsperre für Laufwerke (siehe disk.WriteGuard).
// Die Oberfläche gibt ihre Stufe jedem Auftrag als FPT_RIGHTS mit; der Browser kann diese Variable nicht
// setzen (jobEnvVars lässt nur eine feste Liste durch). So gilt die Stufe dort, wo wirklich geschrieben
// wird – unabhängig davon, wie die Argumente aussehen.
func rightsWriteGuard(rights string) func(string) error {
	if rights != "lesen" && rights != "retten" {
		return nil
	}
	return func(path string) error {
		return fmt.Errorf("Rechtestufe „%s“: %s wird nicht beschrieben – Schreiben auf Laufwerke erlaubt nur die Stufe „alles“", rights, path)
	}
}

// isDevTarget: Wäre p beim Schreiben ein Laufwerk? Wie disk.Open aufgelöst (Kurzformen wie „sdb“,
// „disk2“, „3“ oder „E:“, Verknüpfungen, Geräteknoten) – nicht nur nach dem Pfadanfang.
func isDevTarget(p string) bool {
	return isDev(p) || simEnabled(p) || disk.IsDeviceTarget(p)
}

// writesToDevice erkennt Rettungs-/Sicherungsaufrufe, deren ZIEL ein Laufwerk ist: rescue QUELLE /dev/sdX,
// image create QUELLE /dev/sdX oder ein Ausgabe-/Mapziel wie --out /dev/sdX. Gelesen werden darf jedes
// Laufwerk; beschrieben wird es nur mit der Stufe „alles“. Das ist die frühe, verständliche Ablehnung;
// verbindlich durchgesetzt wird die Stufe im Auftrag selbst (rightsWriteGuard).
// readOnlyDevFlags: Optionen, die ein Laufwerk nur LESEN (weitere RAID-/Pool-Mitglieder,
// Datenträger für Modell/SMART im Rettungsbericht, Referenzaufnahme).
var readOnlyDevFlags = map[string]bool{"member": true, "device": true, "ref": true}

// outputFlags: Optionen, die eine Ausgabedatei/-ziel nehmen.
var outputFlags = map[string]bool{"out": true, "o": true, "output": true, "map": true, "mapfile": true, "dest": true, "ziel": true,
	"bodyfile": true, "timeline": true, "timeline-html": true, "csv": true, "html": true, "report": true, "png": true, "log": true, "wipe-cert": true, "files": true}

func writesToDevice(cmd string, args []string) bool {
	var pos []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
			// Getrennter Wert („--out /dev/sdb“) nur bei Optionen, die sicher einen Wert haben –
			// sonst würde ein Schalter wie --all die Quelle als Wert schlucken.
			if !hasVal && outputFlags[name] && i+1 < len(args) {
				i++
				val, hasVal = args[i], true
			}
			// Jede Option mit Laufwerk als Wert gilt als Schreibziel (auch künftige in der Form
			// --x=/dev/sdb), außer den wenigen, die ein Laufwerk nur lesen.
			if hasVal && !readOnlyDevFlags[name] && isDevTarget(val) {
				return true
			}
			continue
		}
		pos = append(pos, a)
	}
	switch cmd {
	case "rescue": // rescue QUELLE ZIEL
		return len(pos) > 1 && isDevTarget(pos[1])
	case "image": // image create QUELLE ZIEL
		return len(pos) > 2 && isDevTarget(pos[2])
	case "backup": // backup export|create STAND ZIEL
		return len(pos) > 2 && pos[0] != "run" && isDevTarget(pos[2])
	}
	return false
}

// rightsAllow prüft einen Aufruf gegen die Stufe; die Fehlermeldung nennt, was fehlt.
func rightsAllow(rights string, args []string) error {
	have := rightsLevels[rights]
	if have == 0 {
		have = 3
	}
	if need := commandLevel(args); need > have {
		names := map[int]string{1: "lesen", 2: "retten", 3: "alles"}
		return fmt.Errorf("nicht erlaubt: „fpt %s“ braucht die Rechtestufe „%s“, diese Oberfläche hat „%s“", strings.Join(args, " "), names[need], rights)
	}
	return nil
}
