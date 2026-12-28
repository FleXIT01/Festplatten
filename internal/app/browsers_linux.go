package app

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// sessionVars: Daran erkennen xdg-open und Browser die Sitzung des Benutzers. Ohne XDG_DATA_DIRS fehlen als Snap oder
// Flatpak installierte Programme – unter Ubuntu ist das der Firefox, geöffnet wurde dann irgendein anderer Browser.
var sessionVars = []string{"XDG_DATA_DIRS", "XDG_CURRENT_DESKTOP", "XDG_CONFIG_DIRS", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_SESSION_TYPE",
	"DESKTOP_SESSION", "KDE_FULL_SESSION", "KDE_SESSION_VERSION", "GNOME_DESKTOP_SESSION_ID", "BROWSER"}

// Dort liegen die Starteinträge, falls die Sitzung nichts verrät.
const defaultDataDirs = "/usr/local/share:/usr/share:/var/lib/snapd/desktop:/var/lib/flatpak/exports/share"

// sessionEnv holt diese Angaben aus einem laufenden Programm des Benutzers: sudo und pkexec löschen sie, wenn fpt mit
// Administratorrechten startet. Nur für Programme, die als dieser Benutzer laufen.
func sessionEnv(proc string, uid int) []string {
	files, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "environ"))
	for _, f := range files {
		st, err := os.Stat(filepath.Dir(f))
		if err != nil {
			continue
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != uid {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if env := pickSession(strings.Split(string(b), "\x00")); env != nil {
			return env
		}
	}
	return []string{"XDG_DATA_DIRS=" + defaultDataDirs}
}

// pickSession: nil, wenn die Umgebung nicht aus der grafischen Sitzung stammt.
func pickSession(environ []string) []string {
	var out []string
	desktop, dirs := false, false
	for _, kv := range environ {
		for _, k := range sessionVars {
			if strings.HasPrefix(kv, k+"=") && len(kv) > len(k)+1 {
				out = append(out, kv)
				desktop = desktop || k == "XDG_CURRENT_DESKTOP"
				dirs = dirs || k == "XDG_DATA_DIRS"
			}
		}
	}
	if !desktop {
		return nil
	}
	if !dirs {
		out = append(out, "XDG_DATA_DIRS="+defaultDataDirs)
	}
	return out
}

func systemBrowsers() []browser {
	home, _ := os.UserHomeDir()
	env := os.Environ()
	if u := desktopUser(); u != nil {
		home, env = u.home, sessionEnv("/proc", u.uid)
	}
	get := func(k string) string {
		for _, kv := range env {
			if strings.HasPrefix(kv, k+"=") {
				return kv[len(k)+1:]
			}
		}
		return ""
	}
	dirs := []string{get("XDG_DATA_HOME")}
	if dirs[0] == "" {
		dirs[0] = filepath.Join(home, ".local", "share")
	}
	dirs = append(dirs, filepath.Join(home, ".local", "share", "flatpak", "exports", "share"))
	dirs = append(dirs, filepath.SplitList(get("XDG_DATA_DIRS"))...)
	dirs = append(dirs, filepath.SplitList(defaultDataDirs)...)
	return desktopBrowsers(dirs, os.ReadFile)
}
