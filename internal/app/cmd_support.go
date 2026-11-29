package app

import (
	"archive/zip"
	"encoding/json"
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
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "support", group: "Werkzeuge",
		short: "Support-Paket schnüren (Systeminfo, Laufwerksliste, Einstellungen) für Fehlerberichte",
		usage: "support [--out fpt-support.zip]\n       Sammelt Version, Betriebssystem, Laufwerksliste und Einstellungen (ohne Geheimnisse) in eine ZIP-Datei.",
		run:   cmdSupport})
	register(&command{name: "update", aliases: []string{"version"}, group: "Werkzeuge",
		short: "Version anzeigen und (wenn eine Update-URL eingestellt ist) auf neuere Fassung prüfen",
		usage: "update [--check]\n       Zeigt die installierte Version. Mit --check und gesetzter Update-URL (fpt config set update-url …)\n       wird die neueste Version abgefragt und verglichen.",
		run:   cmdUpdate})
}

func cmdSupport(args []string) error {
	c := find("support")
	fs := flags(c)
	out := fs.String("out", "fpt-support.zip", "Ziel-ZIP")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err == nil {
			_, _ = io.WriteString(w, content)
		}
	}
	var info strings.Builder
	fmt.Fprintf(&info, "Festplatten-Toolkit (fpt)\nVersion: %s\nBetriebssystem: %s/%s\nGo: %s\nZeit: %s\n",
		fpt.Version, runtime.GOOS, runtime.GOARCH, runtime.Version(), time.Now().Format(time.RFC3339))
	cfg := config.Load()
	fmt.Fprintf(&info, "\nEinstellungen (%s):\n", config.Path())
	for _, kv := range cfg.Masked() {
		fmt.Fprintf(&info, "  %-18s %s\n", kv[0]+":", kv[1])
	}
	add("system.txt", info.String())

	// Laufwerksliste (ohne tiefe Zugriffe)
	var disks strings.Builder
	ds, err := disk.List()
	if err != nil {
		fmt.Fprintf(&disks, "Laufwerke konnten nicht gelesen werden: %v\n", err)
	} else {
		for _, d := range ds {
			fmt.Fprintf(&disks, "%s  %s  %s  %s  SN %s  %s\n", d.Path, ui.SI(d.Size), d.MediaType(), d.Model, d.Serial, d.Transport)
		}
	}
	add("laufwerke.txt", disks.String())

	// Umgebungsvariablen mit FPT_ (Werte nur Länge, keine Geheimnisse)
	var env strings.Builder
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "FPT_") {
			k := e[:strings.IndexByte(e, '=')]
			v := e[len(k)+1:]
			if strings.Contains(strings.ToUpper(k), "KEY") || strings.Contains(strings.ToUpper(k), "PASS") || strings.Contains(strings.ToUpper(k), "TOKEN") {
				v = "(" + strconv.Itoa(len(v)) + " Zeichen, verborgen)"
			}
			fmt.Fprintf(&env, "%s=%s\n", k, v)
		}
	}
	add("umgebung.txt", env.String())

	if err := zw.Close(); err != nil {
		return err
	}
	st, _ := f.Stat()
	ui.OK("Support-Paket erstellt: %s (%s)", *out, ui.SI(st.Size()))
	ui.Info("Es enthält keine Kennwörter oder Dateiinhalte – vor dem Versenden gern prüfen (es ist eine normale ZIP-Datei).")
	return nil
}

func cmdUpdate(args []string) error {
	c := find("update")
	fs := flags(c)
	check := fs.Bool("check", false, "online auf eine neuere Version prüfen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	ui.Printf("%s %s (%s/%s)\n", fpt.AppName, fpt.Version, runtime.GOOS, runtime.GOARCH)
	if !*check {
		return nil
	}
	url := config.Load().UpdateURL
	if url == "" {
		ui.Info("Keine Update-URL eingestellt. Mit „fpt config set update-url <URL>“ eine JSON-Quelle hinterlegen,")
		ui.Info("die {\"version\":\"x.y.z\",\"url\":\"…\",\"notes\":\"…\"} liefert (z. B. eine GitHub-Releases-Datei).")
		return nil
	}
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Get(url)
	if err != nil {
		return fmt.Errorf("Update-Prüfung fehlgeschlagen: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Update-Quelle antwortete mit %d", resp.StatusCode)
	}
	var rel struct{ Version, URL string }
	var raw map[string]interface{}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(b, &raw)
	rel.Version, _ = raw["version"].(string)
	if rel.Version == "" {
		rel.Version, _ = raw["tag_name"].(string) // GitHub-Releases
	}
	rel.URL, _ = raw["url"].(string)
	if rel.URL == "" {
		rel.URL, _ = raw["html_url"].(string)
	}
	rel.Version = strings.TrimPrefix(rel.Version, "v")
	if rel.Version == "" {
		return fmt.Errorf("Update-Quelle lieferte keine Version")
	}
	if newerVersion(rel.Version, fpt.Version) {
		ui.OK("Neue Version verfügbar: %s (installiert: %s)", rel.Version, fpt.Version)
		if rel.URL != "" {
			ui.Printf("  %s\n", rel.URL)
		}
	} else {
		ui.OK("fpt ist aktuell (%s).", fpt.Version)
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
