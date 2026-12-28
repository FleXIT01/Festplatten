package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/ui"
)

// Einstellungen der Oberfläche (Sprache, Hell/Dunkel, Browser). Wie die aktive Fallakte in fpt gespeichert,
// nicht nur im Browser: die Oberfläche läuft bei jedem Start auf einem neuen Port, und der
// Browser-Speicher gilt je Port – sonst wäre z. B. Englisch nach jedem Neustart wieder Deutsch.
// Die Werte kommen gleich mit der Seite (window.FPT_PREFS), damit die Sprache schon beim ersten
// Zeichnen stimmt.

type guiPrefs struct {
	Lang  string `json:"lang,omitempty"`  // "de", "en", "fr", "it", "es", "nl" oder "pl"
	Theme string `json:"theme,omitempty"` // "light", "dark" oder leer (wie das System)
	// Browser: Kennung des Browsers für Links aus fpt, leer: Standardbrowser des Systems
	Browser string `json:"browser,omitempty"`
}

var prefsMu sync.Mutex

var errNoPrefs = errors.New("kein Einstellungsordner verfügbar")

func prefsPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "fpt", "oberflaeche.json")
}

// storedPrefs liest, was gespeichert ist.
func storedPrefs() guiPrefs {
	var p guiPrefs
	if f := prefsPath(); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	return p
}

// updatePrefs ändert die gespeicherten Einstellungen der Oberfläche.
func updatePrefs(change func(*guiPrefs)) error {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	cur := storedPrefs()
	change(&cur)
	f := prefsPath()
	if f == "" {
		return errNoPrefs
	}
	b, _ := json.Marshal(cur.clean())
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(f, b, 0o600)
}

func loadPrefs() guiPrefs {
	p := storedPrefs()
	p = p.clean()
	if p.Lang == "" && ui.English { // fpt mit --lang / FPT_LANG gestartet (z. B. Live-System fpt.lang=fr) oder Systemsprache
		p.Lang = ui.Lang
	}
	return p
}

func (p guiPrefs) clean() guiPrefs {
	p.Lang = ui.NormLang(p.Lang)
	if p.Theme != "light" && p.Theme != "dark" {
		p.Theme = ""
	}
	return p
}

// prefsH: GET liefert die Einstellungen, POST übernimmt die angegebenen Felder (leere bleiben).
func (s *guiServer) prefsH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, loadPrefs())
		return
	}
	var in guiPrefs
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	in = in.clean()
	err := updatePrefs(func(p *guiPrefs) {
		if in.Lang != "" {
			p.Lang = in.Lang
		}
		if in.Theme != "" {
			p.Theme = in.Theme
		}
	})
	if err != nil && err != errNoPrefs { // ohne Ordner gilt es nur für diese Sitzung
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, loadPrefs())
}

// prefsScript: Einstellungen für die Seite (json.Marshal maskiert <, > und &).
func prefsScript(nonce string) []byte {
	p := loadPrefs()
	b, _ := json.Marshal(p)
	out := `<script nonce="` + nonce + `">window.FPT_PREFS=` + string(b) + ";</script>"
	// weitere Sprachen: Wörterbuch Englisch → Sprache vor i18n.js laden (setzt window.FPT_XL)
	if p.Lang != "" && p.Lang != "de" && p.Lang != "en" {
		if _, err := webFiles.ReadFile("web/i18n-" + p.Lang + ".js"); err == nil {
			out += `<script src="/static/i18n-` + p.Lang + `.js"></script>`
		}
	}
	return []byte(out)
}
