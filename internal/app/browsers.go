package app

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Browser für Links aus fpt (z. B. GitHub): Voreinstellung ist der Standardbrowser des Systems, unter „Info & Hilfe“
// lässt sich ein anderer wählen.

type browser struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	cmd  []string // Aufruf; urlMark steht für die Adresse
}

const urlMark = "\x00url"

func (b browser) command(url string) *exec.Cmd {
	args := make([]string, len(b.cmd))
	for i, a := range b.cmd {
		args[i] = strings.ReplaceAll(a, urlMark, url)
	}
	return asDesktopUser(args[0], args[1:]...)
}

// installedBrowsers ist austauschbar für Tests.
var installedBrowsers = systemBrowsers

// chosenBrowser liefert den in fpt eingestellten Browser; false: keiner eingestellt oder nicht mehr vorhanden.
func chosenBrowser() (browser, bool) {
	id := loadPrefs().Browser
	if id == "" {
		return browser{}, false
	}
	for _, b := range installedBrowsers() {
		if b.ID == id {
			return b, true
		}
	}
	return browser{}, false
}

func sortBrowsers(l []browser) []browser {
	sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i].Name) < strings.ToLower(l[j].Name) })
	return l
}

// browserH: GET nennt die vorhandenen Browser und den gewählten, POST {"id": …} wählt einen ("" = wie im System).
func (s *guiServer) browserH(w http.ResponseWriter, r *http.Request) {
	if s.allowed != nil {
		http.Error(w, "nur in der lokalen Oberfläche", 403)
		return
	}
	list := installedBrowsers()
	if r.Method == http.MethodPost {
		var in struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		ok := in.ID == ""
		for _, b := range list {
			ok = ok || b.ID == in.ID
		}
		if !ok {
			http.Error(w, "Browser nicht gefunden", 400)
			return
		}
		if err := updatePrefs(func(p *guiPrefs) { p.Browser = in.ID }); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	chosen, _ := chosenBrowser()
	writeJSON(w, map[string]interface{}{"browsers": list, "selected": chosen.ID})
}

// desktopBrowsers liest die Browser aus den Starteinträgen (.desktop) der Ordner; der erste gleichnamige gilt.
func desktopBrowsers(dirs []string, read func(string) ([]byte, error)) []browser {
	var out []browser
	seen := map[string]bool{}
	for _, d := range dirs {
		files, _ := filepath.Glob(filepath.Join(d, "applications", "*.desktop"))
		for _, f := range files {
			id := filepath.Base(f)
			if seen[id] {
				continue
			}
			b, err := read(f)
			if err != nil {
				continue
			}
			seen[id] = true
			if br, ok := parseDesktopEntry(string(b)); ok {
				br.ID = id
				out = append(out, br)
			}
		}
	}
	return sortBrowsers(out)
}

func parseDesktopEntry(s string) (browser, bool) {
	v := map[string]string{}
	in := false
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			in = l == "[Desktop Entry]"
			continue
		}
		if i := strings.IndexByte(l, '='); in && i > 0 && l[0] != '#' {
			v[strings.TrimSpace(l[:i])] = strings.TrimSpace(l[i+1:])
		}
	}
	web := false
	for _, m := range strings.Split(v["MimeType"], ";") {
		web = web || m == "x-scheme-handler/https"
	}
	b := browser{Name: v["Name"], cmd: execArgs(v["Exec"])}
	return b, web && b.Name != "" && len(b.cmd) > 0 && v["NoDisplay"] != "true" && v["Hidden"] != "true"
}

// execArgs zerlegt die Exec-Zeile eines Starteintrags: Anführungszeichen, \ davor, Platzhalter (%u: Adresse).
func execArgs(s string) []string {
	var out []string
	var cur strings.Builder
	quoted, any, url := false, false, false
	flush := func() {
		if any {
			out = append(out, cur.String())
		}
		cur.Reset()
		any = false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			quoted, any = !quoted, true
		case c == '\\' && quoted && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == ' ' && !quoted:
			flush()
		case c == '%' && i+1 < len(s):
			i++
			switch s[i] {
			case 'u', 'U', 'f', 'F':
				cur.WriteString(urlMark)
				any, url = true, true
			case '%':
				cur.WriteByte('%')
				any = true
			}
		default:
			cur.WriteByte(c)
			any = true
		}
	}
	flush()
	if len(out) > 0 && !url {
		out = append(out, urlMark)
	}
	return out
}
