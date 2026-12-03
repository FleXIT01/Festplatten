package app

import (
	"fmt"
	"strings"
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
	case "list", "info", "smart", "bootsec", "inventory", "vendor", "update":
		return 1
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
		if len(args) > 1 && (args[1] == "save" || args[1] == "sichern" || args[1] == "kopieren") {
			return 2
		}
		return 1
	case "image":
		if len(args) > 1 && (args[1] == "create" || args[1] == "verify" || args[1] == "erstellen" || args[1] == "pruefen") {
			return 2
		}
		return 3
	case "mobile":
		if len(args) > 1 && (args[1] == "info" || args[1] == "backup") {
			return 2
		}
		return 3
	case "undelete", "carve", "rescue", "repair", "photos", "dbrecover", "vss", "raid", "lvm", "search",
		"unlock", "crack", "findkey", "keyshare", "serve":
		return 2
	}
	return 3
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
