package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "support", aliases: []string{"diagnose"}, group: "Werkzeuge",
		short: "Diagnose speichern (Netzwerk, Hardware mit Treibern, Kernel-Meldungen, Laufwerke) für Fehlermeldungen",
		usage: "support [--out ZIEL] [--force] [ZIEL]\n       Sammelt Version, Boot-Modus, Netzwerkkarten mit Treiber und Zustand, Geräte ohne Treiber,\n       Kernel-Meldungen, Laufwerke und Einstellungen (ohne Kennwörter und Schlüssel) in eine ZIP-Datei.\n       ZIEL: Datei, vorhandener Ordner (Name automatisch) oder – Linux – ein USB-Stick, z. B. /dev/sdb.\n       Ohne ZIEL landet fpt-diagnose-RECHNER-ZEIT.zip im aktuellen Ordner.",
		run:   cmdSupport})
	register(&command{name: "update", aliases: []string{"version"}, group: "Werkzeuge",
		short: "Version anzeigen, online auf eine neuere Fassung prüfen und selbst aktualisieren",
		usage: "update [--check|--install]\n       Zeigt die installierte Version. Mit --check wird die neueste Veröffentlichung abgefragt und verglichen –\n       standardmäßig aus dem GitHub-Projekt, oder aus einer eigenen Quelle (fpt config set update-url …).\n       Mit --install wird die passende neue Fassung geladen, gegen SHA256SUMS.txt geprüft, probeweise\n       gestartet und erst dann an die Stelle des Programms gesetzt.",
		run:   cmdUpdate})
}

func cmdSupport(args []string) error {
	c := find("support")
	fs := flags(c)
	out := fs.String("out", "", "Ziel: ZIP-Datei, Ordner oder (Linux) USB-Stick")
	force := fs.Bool("force", false, "auch ein Nicht-USB-Laufwerk als Ziel zulassen")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *out == "" && len(rest) > 0 {
		*out = rest[0]
	}
	where, err := saveDiagnosis(*out, *force)
	if err != nil {
		return err
	}
	ui.OK("Diagnose gespeichert: %s", where)
	ui.Info("Sie enthält keine Kennwörter, Schlüssel oder Dateiinhalte – vor dem Versenden gern prüfen (normale ZIP-Datei mit Textdateien).")
	ui.Info("Auf GitHub melden (kostenloses Konto), die ZIP-Datei dort ins Textfeld ziehen: %s", hwRepo+"/issues/new/choose")
	return nil
}

// defaultUpdateURL: ohne eigene Einstellung wird die neueste Veröffentlichung im GitHub-Projekt
// abgefragt. Gesendet wird nur eine gewöhnliche Anfrage (keine Benutzer- oder Projektdaten).
const defaultUpdateURL = "https://api.github.com/repos/flexit01/festplatten/releases/latest"

// updateInfo ist das Ergebnis einer Update-Prüfung.
type updateInfo struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	URL     string `json:"url"`
	Notes   string `json:"notes,omitempty"`
	Newer   bool   `json:"newer"`
	// Selbst aktualisieren (nur wenn Newer): passende Datei bzw. warum es nicht geht
	Asset          string `json:"asset,omitempty"`
	Install        bool   `json:"install"`
	InstallProblem string `json:"installProblem,omitempty"`

	assets map[string]string // Dateiname → Download-Adresse
}

// updateSource liefert die eingestellte Update-URL oder die Standardquelle.
func updateSource() string {
	if u := config.Load().UpdateURL; u != "" {
		return u
	}
	return defaultUpdateURL
}

// checkUpdate fragt die Update-Quelle ab und vergleicht mit der laufenden Version.
func checkUpdate(url string) (*updateInfo, error) {
	if url == "" {
		url = updateSource()
	}
	if err := secureURL(url); err != nil {
		return nil, err
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	// GitHub verlangt einen User-Agent; ein neutraler Name ohne Benutzer-/Projektdaten genügt.
	req.Header.Set("User-Agent", "fpt-update-check")
	req.Header.Set("Accept", "application/vnd.github+json")
	cl := &http.Client{Timeout: 15 * time.Second, CheckRedirect: dlClient.CheckRedirect}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Update-Prüfung fehlgeschlagen: %v", err)
	}
	defer resp.Body.Close()
	// Die GitHub-Abfrage „neueste Veröffentlichung“ liefert 404, solange es noch keine gibt – das ist kein
	// Fehler, sondern bedeutet: nichts Neueres vorhanden.
	if resp.StatusCode == 404 && strings.Contains(url, "api.github.com") {
		return &updateInfo{Current: fpt.Version, Latest: "", Newer: false}, nil
	}
	// GitHub begrenzt die Abfragen je Internetanschluss und Stunde (Firmennetz, Mobilfunk: viele teilen sich einen).
	if (resp.StatusCode == 403 || resp.StatusCode == 429) && strings.Contains(url, "api.github.com") {
		return nil, errors.New("GitHub nimmt von diesem Internetanschluss gerade keine weiteren Abfragen an – bitte in einer Stunde noch einmal versuchen")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Update-Quelle antwortete mit %d", resp.StatusCode)
	}
	var raw map[string]interface{}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("Update-Quelle lieferte kein gültiges JSON: %v", err)
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, _ := raw[k].(string); s != "" {
				return s
			}
		}
		return ""
	}
	latest := strings.TrimPrefix(str("version", "tag_name"), "v")
	if latest == "" {
		return nil, fmt.Errorf("Update-Quelle lieferte keine Version")
	}
	assets := map[string]string{}
	if list, ok := raw["assets"].([]interface{}); ok {
		for _, a := range list {
			if m, ok := a.(map[string]interface{}); ok {
				n, _ := m["name"].(string)
				u, _ := m["browser_download_url"].(string)
				if n != "" && secureURL(u) == nil {
					assets[n] = u
				}
			}
		}
	}
	notes := str("notes", "body")
	if len(notes) > 1500 { // nur eine kurze Zusammenfassung zeigen
		notes = notes[:1500] + "…"
	}
	info := &updateInfo{
		Current: fpt.Version,
		Latest:  latest,
		URL:     str("html_url", "url"), // GitHub: „url“ ist die API-Adresse, „html_url“ die Seite zum Herunterladen
		Notes:   strings.TrimSpace(notes),
		Newer:   newerVersion(latest, fpt.Version),
		assets:  assets,
	}
	if info.Newer {
		p := planInstall(info)
		info.Asset, info.Install, info.InstallProblem = p.Asset, p.Problem == "", p.Problem
	}
	return info, nil
}

func cmdUpdate(args []string) error {
	c := find("update")
	fs := flags(c)
	check := fs.Bool("check", false, "online auf eine neuere Version prüfen")
	install := fs.Bool("install", false, "neuere Version herunterladen, Prüfsumme prüfen und das Programm ersetzen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	ui.Printf("%s %s (%s/%s)\n", fpt.AppName, fpt.Version, runtime.GOOS, runtime.GOARCH)
	if !*check && !*install {
		return nil
	}
	if *install { // über einen Paketmanager installiert: gleich dorthin verweisen, das geht auch ohne Internet
		if exe, err := selfExe(); err == nil {
			if pm, cmd := installedBy(exe, os.Getenv, os.ReadFile); pm != "" {
				return managedErr(pm, cmd)
			}
		}
	}
	if config.Load().UpdateURL == "" {
		ui.Info("Prüfe die Standardquelle (GitHub-Veröffentlichungen). Eine eigene Quelle: „fpt config set update-url <URL>“.")
	}
	info, err := checkUpdate("")
	if err != nil {
		return err
	}
	if info.Newer && *install {
		ui.OK("Neue Version verfügbar: %s (installiert: %s)", info.Latest, info.Current)
		return installUpdate(info)
	}
	if info.Newer {
		ui.OK("Neue Version verfügbar: %s (installiert: %s)", info.Latest, info.Current)
		if info.URL != "" {
			ui.Printf("  %s\n", info.URL)
		}
		if info.Notes != "" {
			ui.Println("\nNeuerungen:")
			for _, line := range strings.Split(info.Notes, "\n") {
				ui.Printf("  %s\n", line)
			}
		}
	} else if info.Latest == "" {
		ui.OK("Keine Veröffentlichung gefunden – die installierte Fassung (%s) ist die neueste bekannte.", info.Current)
	} else {
		ui.OK("fpt ist aktuell (%s).", info.Current)
	}
	return nil
}

// newerVersion vergleicht x.y.z (fehlende Teile = 0).
func newerVersion(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(strings.TrimFunc(pa[i], func(r rune) bool { return r < '0' || r > '9' }))
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(strings.TrimFunc(pb[i], func(r rune) bool { return r < '0' || r > '9' }))
		}
		if x != y {
			return x > y
		}
	}
	return false
}
