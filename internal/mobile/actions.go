package mobile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WipeResult hält das Ergebnis eines Löschvorgangs.
type WipeResult struct {
	Method    string
	Log       []string
	Issued    bool // Reset wurde an das Gerät geschickt
	Encrypted bool // Gerät war verschlüsselt → Werksreset ist eine Krypto-Löschung
	Manual    bool // Nutzer muss am Gerät bestätigen/auslösen
}

// Wipe löst den Werksreset aus. Auf verschlüsselten Geräten (heute die Regel) verwirft der
// Werksreset den Datenschlüssel – das ist eine kryptografische Löschung (NIST „Purge“).
func Wipe(p *Phone) (*WipeResult, error) {
	switch p.Platform {
	case "android":
		return androidWipe(p)
	case "ios":
		return iosWipe(p)
	}
	return nil, fmt.Errorf("unbekannte Plattform")
}

func androidWipe(p *Phone) (*WipeResult, error) {
	if !have(ADB) {
		return nil, fmt.Errorf("adb nicht installiert")
	}
	r := &WipeResult{Method: "Android-Werksreset (Factory Reset)", Encrypted: p.Encrypted == "ja"}
	// Moderne Android-Versionen: FACTORY_RESET-Intent an den MasterClearReceiver
	tries := [][]string{
		{"-s", p.ID, "shell", "am", "broadcast", "-a", "android.intent.action.FACTORY_RESET", "-n", "android/com.android.server.MasterClearReceiver", "--receiver-foreground"},
		{"-s", p.ID, "shell", "am", "broadcast", "-a", "android.intent.action.MASTER_CLEAR"},
	}
	var lastErr error
	for _, a := range tries {
		out, err := run(ADB, a...)
		r.Log = append(r.Log, fmt.Sprintf("adb %s → %s", strings.Join(a[2:5], " "), firstLine(out)))
		if err == nil && !strings.Contains(strings.ToLower(out), "exception") && !strings.Contains(strings.ToLower(out), "permission") {
			r.Issued = true
			return r, nil
		}
		lastErr = err
	}
	// Konnte nicht automatisch ausgelöst werden: am Gerät bestätigen
	r.Manual = true
	r.Log = append(r.Log, "Automatisches Auslösen nicht möglich (Berechtigung) – am Gerät unter Einstellungen → System → Zurücksetzen → Alle Daten löschen bestätigen.")
	_ = lastErr
	return r, nil
}

func iosWipe(p *Phone) (*WipeResult, error) {
	r := &WipeResult{Method: "iOS „Inhalte & Einstellungen löschen“ (Effaceable Storage – Krypto-Löschung)", Encrypted: true, Manual: true}
	r.Log = append(r.Log,
		"iPhone/iPad löschen Apple-seitig immer kryptografisch (der Schlüssel im Effaceable Storage wird verworfen).",
		"fpt kann den Vorgang nicht ohne Apple Configurator / MDM auslösen. Am Gerät: Einstellungen → Allgemein →",
		"„iPhone übertragen/zurücksetzen“ → „Alle Inhalte & Einstellungen löschen“. Vorher aus „Wo ist?“ und dem",
		"Apple-Konto abmelden (sonst Aktivierungssperre). Danach prüft fpt den Zustand erneut.")
	return r, nil
}

// BackupResult hält das Ergebnis einer Sicherung.
type BackupResult struct {
	Dir   string
	Files int
	Bytes int64
	Log   []string
}

// Backup zieht Nutzerdaten auf Dateiebene auf den Rechner. Android: adb pull der üblichen Ordner
// (DCIM, Pictures, Download, Movies, Music, Documents, WhatsApp). iOS: idevicebackup2.
func Backup(p *Phone, dir string) (*BackupResult, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	switch p.Platform {
	case "android":
		return androidBackup(p, dir)
	case "ios":
		return iosBackup(p, dir)
	}
	return nil, fmt.Errorf("unbekannte Plattform")
}

var androidFolders = []string{
	"/sdcard/DCIM", "/sdcard/Pictures", "/sdcard/Movies", "/sdcard/Music",
	"/sdcard/Download", "/sdcard/Documents", "/sdcard/WhatsApp", "/sdcard/Android/media",
}

func androidBackup(p *Phone, dir string) (*BackupResult, error) {
	if !have(ADB) {
		return nil, fmt.Errorf("adb nicht installiert")
	}
	r := &BackupResult{Dir: dir}
	for _, src := range androidFolders {
		if ex, _ := adbShell(p.ID, "ls", "-d", src); !strings.Contains(ex, src) {
			continue // Ordner gibt es nicht
		}
		out, err := run(ADB, "-s", p.ID, "pull", "-a", src, dir)
		r.Log = append(r.Log, fmt.Sprintf("%s: %s", src, firstLine(out)))
		if err != nil {
			continue
		}
	}
	r.Files, r.Bytes = countTree(dir)
	if r.Files == 0 {
		return r, fmt.Errorf("nichts gesichert – USB-Debugging und Dateizugriff am Telefon erlauben")
	}
	return r, nil
}

func iosBackup(p *Phone, dir string) (*BackupResult, error) {
	if !have(IDeviceBak) {
		return nil, fmt.Errorf("idevicebackup2 (libimobiledevice) nicht installiert")
	}
	r := &BackupResult{Dir: dir}
	out, err := run(IDeviceBak, "-u", p.ID, "backup", "--full", dir)
	r.Log = append(r.Log, firstLine(out))
	if err != nil {
		return r, fmt.Errorf("idevicebackup2: %v", err)
	}
	r.Files, r.Bytes = countTree(dir)
	return r, nil
}

func countTree(dir string) (int, int64) {
	var n int
	var b int64
	filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			n++
			b += fi.Size()
		}
		return nil
	})
	return n, b
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	if s == "" {
		return "ok"
	}
	return s
}
