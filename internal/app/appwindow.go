package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// appBrowsers liefert Chromium-basierte Browser, die ein eigenes App-Fenster
// (ohne Adressleiste) öffnen können – in bevorzugter Reihenfolge.
func appBrowsers() []string {
	var c []string
	switch runtime.GOOS {
	case "windows":
		for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
			if base == "" {
				continue
			}
			c = append(c,
				filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
				filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(base, `BraveSoftware\Brave-Browser\Application\brave.exe`),
				filepath.Join(base, `Chromium\Application\chrome.exe`))
		}
	case "darwin":
		home, _ := os.UserHomeDir()
		for _, base := range []string{"/Applications", filepath.Join(home, "Applications")} {
			c = append(c,
				filepath.Join(base, "Google Chrome.app/Contents/MacOS/Google Chrome"),
				filepath.Join(base, "Microsoft Edge.app/Contents/MacOS/Microsoft Edge"),
				filepath.Join(base, "Chromium.app/Contents/MacOS/Chromium"),
				filepath.Join(base, "Brave Browser.app/Contents/MacOS/Brave Browser"))
		}
	default:
		for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable", "brave-browser", "brave"} {
			if p, err := exec.LookPath(n); err == nil {
				c = append(c, p)
			}
		}
		for _, p := range []string{"/snap/bin/chromium", "/var/lib/flatpak/exports/bin/com.google.Chrome", "/var/lib/flatpak/exports/bin/org.chromium.Chromium"} {
			c = append(c, p)
		}
	}
	var out []string
	for _, p := range c {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			out = append(out, p)
		}
	}
	if b := os.Getenv("FPT_BROWSER"); b != "" {
		out = append([]string{b}, out...)
	}
	return out
}

// openAppWindow startet ein eigenes Programmfenster mit separatem Profil
// (damit es ein eigener Prozess ist: Fenster schließen = Prozessende).
func openAppWindow(url, tmp string) (*exec.Cmd, error) {
	list := appBrowsers()
	if len(list) == 0 {
		return nil, errors.New("kein App-fähiger Browser gefunden")
	}
	profile := filepath.Join(tmp, "fenster-profil")
	_ = os.MkdirAll(profile, 0o755)
	args := []string{"--app=" + url, "--user-data-dir=" + profile, "--window-size=1320,900",
		"--no-first-run", "--no-default-browser-check", "--disable-features=Translate,MediaRouter",
		"--disable-extensions", "--disable-sync", "--class=fpt"}
	if extra := strings.Fields(os.Getenv("FPT_BROWSER_ARGS")); len(extra) > 0 {
		args = append(args, extra...) // z. B. --kiosk oder für automatische Tests --headless=new
	}
	cmd := asDesktopUser(list[0], args...)
	if cmd.Path == "sudo" || strings.HasSuffix(cmd.Path, "/sudo") {
		_ = chownTree(profile) // Profil gehört dem angemeldeten Benutzer
	} else if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		cmd.Args = append(cmd.Args, "--no-sandbox") // Chromium startet als root nur ohne Sandbox
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}
