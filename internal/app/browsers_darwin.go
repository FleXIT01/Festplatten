package app

import (
	"os"
	"path/filepath"
)

func sessionEnv(string, int) []string { return nil } // nur Linux

func systemBrowsers() []browser {
	home, _, _ := defaultDirs()
	var out []browser
	for _, n := range []string{"Safari", "Firefox", "Google Chrome", "Microsoft Edge", "Brave Browser", "Chromium", "Opera", "Vivaldi", "Arc", "LibreWolf", "Tor Browser", "DuckDuckGo", "Orion", "Zen"} {
		for _, d := range []string{"/Applications", filepath.Join(home, "Applications")} {
			app := filepath.Join(d, n+".app")
			if _, err := os.Stat(app); err == nil {
				out = append(out, browser{ID: n, Name: n, cmd: []string{"open", "-a", app, urlMark}})
				break
			}
		}
	}
	return sortBrowsers(out)
}
