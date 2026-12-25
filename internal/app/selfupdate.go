package app

import (
	"context"
	"debug/pe"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/updsign"
)

// Selbst aktualisieren: die zur laufenden Fassung passende Datei der Veröffentlichung laden,
// gegen SHA256SUMS.txt derselben Veröffentlichung prüfen, probeweise starten („version“ muss die
// neue Versionsnummer melden) und erst dann das Programm ersetzen. Schlägt ein Schritt fehl,
// bleibt die installierte Fassung unverändert.

// selfExe liefert den Pfad des laufenden Programms (in Tests ersetzbar).
var selfExe = func() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p, nil
}

// updateAssetName: Name der Veröffentlichungsdatei, die die laufende Fassung ersetzt – gleiches
// System, gleiche Architektur, gleiche Bauart (Windows-Fenster- oder Konsolenprogramm, Mac-App,
// „legacy“ für alte Systeme, gebaut mit Go 1.20/1.21).
func updateAssetName(goos, goarch, exe, gover string, winGUI bool) string {
	legacy := ""
	if strings.HasPrefix(gover, "go1.20") || strings.HasPrefix(gover, "go1.21") {
		legacy = "legacy-"
	}
	switch goos {
	case "windows":
		if winGUI {
			return "fpt-gui-windows-" + legacy + goarch + ".exe"
		}
		return "fpt-windows-" + legacy + goarch + ".exe"
	case "linux":
		if goarch == "arm" {
			goarch = "armv7"
		}
		return "fpt-linux-" + legacy + goarch
	case "darwin":
		if strings.Contains(filepath.ToSlash(exe), ".app/Contents/MacOS/") {
			return "fpt-macos-universal" // die Mac-App enthält das Universalprogramm
		}
		return "fpt-macos-" + legacy + goarch
	}
	return ""
}

// exeIsWindowsGUI meldet, ob ein Windows-Programm als Fensterprogramm (ohne Konsole) gebaut ist.
func exeIsWindowsGUI(path string) bool {
	f, err := pe.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return h.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	case *pe.OptionalHeader32:
		return h.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	}
	return false
}

// installPlan: was eine Aktualisierung täte – oder warum sie nicht geht.
type installPlan struct {
	Exe, Asset, AssetURL, SumsURL string
	SigURL                        string
	Problem                       string // leer: Aktualisieren möglich
}

func managedErr(pm, cmd string) error {
	return fmt.Errorf("fpt wurde über %s installiert – bitte dort aktualisieren: %s", pm, cmd)
}

func planInstall(info *updateInfo) installPlan {
	var p installPlan
	exe, err := selfExe()
	if err != nil {
		p.Problem = "Programmpfad unbekannt: " + err.Error()
		return p
	}
	p.Exe = exe
	if pm, cmd := installedBy(exe, os.Getenv, os.ReadFile); pm != "" {
		p.Problem = managedErr(pm, cmd).Error()
		return p
	}
	p.Asset = updateAssetName(runtime.GOOS, runtime.GOARCH, exe, runtime.Version(), runtime.GOOS == "windows" && exeIsWindowsGUI(exe))
	p.AssetURL, p.SumsURL, p.SigURL = info.assets[p.Asset], info.assets["SHA256SUMS.txt"], info.assets[updsign.SigName]
	switch {
	case p.Asset == "" || p.AssetURL == "":
		p.Problem = fmt.Sprintf("Die Veröffentlichung enthält keine passende Datei für dieses System (%s/%s) – bitte von Hand herunterladen.", runtime.GOOS, runtime.GOARCH)
	case p.SumsURL == "":
		p.Problem = "Die Veröffentlichung enthält keine Prüfsummen (SHA256SUMS.txt) – ohne Prüfung wird nicht aktualisiert."
	case p.SigURL == "" && updsign.Required():
		p.Problem = "Die Veröffentlichung ist nicht signiert (SHA256SUMS.txt.sig fehlt) – ohne gültige Signatur wird nicht aktualisiert."
	default:
		f, err := os.CreateTemp(filepath.Dir(exe), ".fpt-update-*")
		if err != nil {
			p.Problem = fmt.Sprintf("Keine Schreibrechte im Programmordner %s – fpt mit Administratorrechten starten oder von Hand aktualisieren.", filepath.Dir(exe))
			return p
		}
		f.Close()
		os.Remove(f.Name())
	}
	return p
}

// verifyNewBinary startet das geladene Programm probeweise; es muss die erwartete Version melden.
var verifyNewBinary = func(path, want string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--no-color", "version")
	cmd.Env = append(os.Environ(), "FPT_NO_ELEVATE=1", "FPT_LANG=de")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("neue Fassung startet nicht: %v", err)
	}
	if !strings.Contains(string(out), " "+want+" ") {
		return fmt.Errorf("neue Fassung meldet nicht Version %s: %s", want, strings.TrimSpace(firstLine(string(out))))
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// installUpdate lädt, prüft und ersetzt. Liefert die installierte Version.
func installUpdate(info *updateInfo) error {
	p := planInstall(info)
	if p.Problem != "" {
		return fmt.Errorf("%s", p.Problem)
	}
	ui.Info("Lade %s (Version %s) …", p.Asset, info.Latest)
	sums, err := fetchSignedSums(p.SumsURL, p.SigURL)
	if err != nil {
		return err
	}
	want := sums[p.Asset]
	if want == "" {
		return fmt.Errorf("%s fehlt in SHA256SUMS.txt – ohne Prüfung wird nicht aktualisiert", p.Asset)
	}
	tmp := p.Exe + ".neu"
	_ = os.Remove(tmp)
	_ = os.Remove(tmp + ".part")
	defer os.Remove(tmp + ".part") // neben dem Programm bleibt nichts liegen
	if err := download(p.AssetURL, tmp, want); err != nil {
		return err
	}
	defer os.Remove(tmp)
	mode := os.FileMode(0o755)
	if st, err := os.Stat(p.Exe); err == nil {
		mode = st.Mode().Perm() | 0o111
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	if err := verifyNewBinary(tmp, info.Latest); err != nil {
		return fmt.Errorf("%v – die installierte Fassung bleibt unverändert", err)
	}
	ui.OK("Neue Fassung gestartet und geprüft: meldet Version %s", info.Latest)
	if err := replaceExe(p.Exe, tmp); err != nil {
		return fmt.Errorf("Programm konnte nicht ersetzt werden: %v – die installierte Fassung bleibt unverändert", err)
	}
	ui.OK("fpt ist jetzt auf Version %s (%s)", info.Latest, p.Exe)
	return nil
}

// replaceExe setzt neu an die Stelle von exe. Unter Windows lässt sich ein laufendes Programm nicht
// überschreiben, wohl aber umbenennen: Die alte Fassung wird zu „….alt“ und beim nächsten Start
// gelöscht. Unter Linux/macOS ersetzt Rename die Datei in einem Schritt; laufende Prozesse behalten
// die alte, bis sie neu starten.
func replaceExe(exe, neu string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(neu, exe)
	}
	old := exe + ".alt"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(neu, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// cleanupOldExe entfernt die beim Aktualisieren unter Windows zurückgelassene alte Fassung.
func cleanupOldExe() {
	if runtime.GOOS != "windows" {
		return
	}
	if exe, err := selfExe(); err == nil {
		_ = os.Remove(exe + ".alt")
	}
}

// packageMarker schreiben die Linux-Pakete (deb, rpm, Arch, Alpine): Inhalt ist der Paketmanager.
const packageMarker = "/usr/share/fpt/paket"

// installedBy erkennt, ob fpt über einen Paketmanager installiert wurde. Dann ersetzt sich fpt nicht
// selbst (der Paketmanager würde es nicht merken), sondern nennt den passenden Befehl.
func installedBy(exe string, getenv func(string) string, readFile func(string) ([]byte, error)) (name, cmd string) {
	low := strings.ToLower(strings.ReplaceAll(exe, `\`, "/"))
	switch {
	case getenv("SNAP_NAME") != "":
		return "Snap", "sudo snap refresh " + getenv("SNAP_NAME")
	case strings.Contains(low, "/cellar/") || strings.Contains(low, "/homebrew/") || strings.Contains(low, "/linuxbrew/"):
		return "Homebrew", "brew upgrade fpt"
	case strings.Contains(low, "/scoop/apps/") || strings.Contains(low, "/scoop/shims/"):
		return "Scoop", "scoop update fpt"
	case strings.Contains(low, "/chocolatey/lib/") || strings.Contains(low, "/chocolatey/bin/"):
		return "Chocolatey", "choco upgrade festplatten-toolkit"
	case strings.Contains(low, "/microsoft/winget/packages/") || strings.Contains(low, "/microsoft/winget/links/"):
		return "winget", "winget upgrade FleXIT01.Festplatten-Toolkit"
	}
	if strings.HasPrefix(low, "/usr/bin/") || strings.HasPrefix(low, "/bin/") {
		if b, err := readFile(packageMarker); err == nil {
			switch strings.TrimSpace(string(b)) {
			case "deb":
				return "apt", "sudo apt update && sudo apt upgrade"
			case "rpm":
				return "dnf/zypper", "sudo dnf upgrade fpt (bzw. sudo zypper update fpt)"
			case "archlinux":
				return "pacman/AUR", "yay -Syu fpt-bin (oder ein anderer AUR-Helfer)"
			case "apk":
				return "apk", "sudo apk upgrade fpt"
			}
			return "einen Paketmanager", "über den Paketmanager des Systems"
		}
	}
	return "", ""
}
