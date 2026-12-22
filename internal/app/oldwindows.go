package app

import (
	"fmt"
	"os"
)

// Windows 7, 8 und 8.1 bekommen keine Sicherheitsupdates mehr. fpt läuft dort mit Go 1.20 (neuere
// Fassungen starten nicht), auch dessen Netzwerk- und TLS-Teil wird nicht mehr gepflegt. Ein im Netz
// erreichbarer Dienst, der Laufwerke löschen darf, hat dort nichts verloren.

// oldWindowsName: Name, wenn die Version keine Sicherheitsupdates mehr bekommt, sonst leer
// (auch bei 0.0 = kein Windows oder unbekannt).
func oldWindowsName(major, minor uint32) string {
	switch {
	case major == 0 || major >= 10:
		return ""
	case major == 6 && minor == 1:
		return "Windows 7 / Server 2008 R2"
	case major == 6 && minor == 2:
		return "Windows 8 / Server 2012"
	case major == 6 && minor == 3:
		return "Windows 8.1 / Server 2012 R2"
	}
	return fmt.Sprintf("Windows (%d.%d)", major, minor)
}

// oldWindows: Name des laufenden, nicht mehr gepflegten Windows, sonst leer.
func oldWindows() string {
	if v := os.Getenv("FPT_SIM_WINDOWS"); v != "" { // für Tests; kann die Sperre nur einschalten
		return v
	}
	return oldWindowsName(windowsVersion())
}

// remoteAllowed: Fernbedienung nur auf Systemen, die noch Sicherheitsupdates bekommen.
func remoteAllowed() error {
	if v := oldWindows(); v != "" {
		return fmt.Errorf("Fernbedienung gesperrt: %s bekommt keine Sicherheitsupdates mehr. Sicher geht es mit dem fpt-Live-Stick: Rechner davon starten, dann Fernbedienung wählen", v)
	}
	return nil
}
