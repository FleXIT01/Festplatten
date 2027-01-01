// hardwareliste erzeugt docs/HARDWARE.md aus den eingereichten Hardware-Berichten (GitHub-Issues, angelegt
// über „Bericht einreichen“ in fpt). Erkannt werden sie am maschinenlesbaren JSON-Teil, nicht an einem
// Label: Labels in der Adresse übernimmt GitHub nur bei Mitarbeitenden des Projekts. Gelesen wird nur
// dieser JSON-Teil; jeder Wert wird für Markdown entschärft – Issue-Texte sind fremde Eingaben.
//
// Ergebnisse, die jemand mit Schreibrecht über das Formular im Workflow „Getestete Liste“ einträgt, stehen in
// eintraege.json. Berichte aus der Zeit vor „Bericht einreichen“ (von Hand geschrieben) stehen in frueher.json.
//
//	go run ./scripts/hardwareliste > docs/HARDWARE.md             (holt die Issues über die GitHub-API)
//	go run ./scripts/hardwareliste -issues issues.json > HARDWARE.md (aus einer gespeicherten Liste)
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

type issue struct {
	Number    int       `json:"number"`
	HTMLURL   string    `json:"html_url"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	Labels    []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest json.RawMessage `json:"pull_request"`
}

//go:embed frueher.json
var frueher []byte

type step struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type summary struct {
	Format      string `json:"format"`
	Version     string `json:"version"`
	System      string `json:"system"`
	Protocol    string `json:"protocol"`
	Model       string `json:"model"`
	Firmware    string `json:"firmware"`
	Size        int64  `json:"size"`
	Bridge      string `json:"bridge"`
	Destructive bool   `json:"destructive"`
	Steps       []step `json:"steps"`
}

var jsonBlock = regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")

// parse liest den maschinenlesbaren Teil eines Berichts.
func parse(body string) (*summary, bool) {
	m := jsonBlock.FindAllStringSubmatch(body, -1)
	for i := len(m) - 1; i >= 0; i-- {
		var s summary
		if json.Unmarshal([]byte(m[i][1]), &s) == nil && s.Format == "fpt-hwbericht-v1" && s.Model != "" && len(s.Steps) > 0 && len(s.Steps) < 200 {
			return &s, true
		}
	}
	return nil, false
}

// esc entschärft einen fremden Wert für eine Tabellenzelle (keine Links, kein HTML, keine Zeilenumbrüche).
func esc(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	r := strings.NewReplacer("\\", "\\\\", "|", "\\|", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]", "`", "'", "*", "\\*", "_", "\\_", "@", "@\u200b", "http", "http\u200b")
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:79]) + "…"
	}
	return r.Replace(strings.TrimSpace(s))
}

func si(n int64) string {
	f := float64(n)
	for _, u := range []string{"B", "kB", "MB", "GB", "TB", "PB"} {
		if f < 1000 || u == "PB" {
			if u == "B" {
				return fmt.Sprintf("%d B", n)
			}
			return fmt.Sprintf("%.0f %s", f, u)
		}
		f /= 1000
	}
	return ""
}

var mark = map[string]string{"OK": "✅", "WARNUNG": "⚠️", "FEHLER": "❌"}

// erase fasst die geprüften Hardware-Löschverfahren und die Gegenprobe zusammen.
func erase(s *summary) (methods, proof string) {
	var ms []string
	proof = "–"
	for _, st := range s.Steps {
		if strings.HasPrefix(st.Name, "Hardware-Löschung ") {
			m := mark[st.Status]
			if m == "" {
				m = "–"
			}
			ms = append(ms, m+" "+esc(strings.TrimPrefix(st.Name, "Hardware-Löschung ")))
			if strings.Contains(st.Detail, "Gegenprobe: 0 von") {
				proof = "✅ bestanden / passed"
			} else if strings.Contains(st.Detail, "Gegenprobe:") && st.Status == "FEHLER" {
				proof = "❌ Reste gefunden / data left"
			}
		}
	}
	if len(ms) == 0 {
		if s.Destructive {
			return "keines nutzbar / none usable", proof
		}
		return "nur lesend geprüft / read-only check", proof
	}
	return strings.Join(ms, "<br>"), proof
}

func fetch() ([]issue, error) {
	repo := os.Getenv("GITHUB_REPOSITORY")
	if repo == "" {
		repo = "FleXIT01/Festplatten"
	}
	var all []issue
	for page := 1; page <= 20; page++ {
		req, _ := http.NewRequest("GET", fmt.Sprintf("https://api.github.com/repos/%s/issues?state=all&per_page=100&page=%d", repo, page), nil)
		req.Header.Set("Accept", "application/vnd.github+json")
		if t := os.Getenv("GITHUB_TOKEN"); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("GitHub-API: %s", resp.Status)
		}
		var list []issue
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, err
		}
		all = append(all, list...)
		if len(list) < 100 {
			break
		}
	}
	return all, nil
}

func has(is issue, name string) bool {
	for _, l := range is.Labels {
		if strings.EqualFold(l.Name, name) {
			return true
		}
	}
	return false
}

type row struct {
	is issue
	s  *summary
}

// earlier liest die von Hand übernommenen Berichte (Issue-Nummer und Kurzfassung).
func earlier() ([]row, error) {
	var list []struct {
		Issue int `json:"issue"`
		summary
	}
	if err := json.Unmarshal(frueher, &list); err != nil {
		return nil, fmt.Errorf("frueher.json: %w", err)
	}
	var rows []row
	for i := range list {
		rows = append(rows, row{issue{Number: list[i].Issue}, &list[i].summary})
	}
	return rows, nil
}

// skip: Pull Requests und aussortierte Meldungen kommen nicht in die Liste.
func skip(is issue) bool {
	return len(is.PullRequest) > 0 && string(is.PullRequest) != "null" || has(is, "ungültig") || has(is, "invalid")
}

// erase: Ergebnis mit Verfahren, z. B. „✅ bestanden / passed<br>ATA Secure Erase“.
func (e entry) erase() string {
	s := entryResults[e.Art][e.Ergebnis]
	if e.Verfahren != "" {
		s += "<br>" + esc(e.Verfahren)
	}
	return s
}

// link verweist auf die Meldung, mit Vermerk, wenn sie von Hand gesichtet wurde.
func link(is issue) string {
	s := fmt.Sprintf("[#%d](https://github.com/FleXIT01/Festplatten/issues/%d)", is.Number, is.Number)
	if has(is, "bestätigt") || has(is, "confirmed") {
		s += " ✔ bestätigt / confirmed"
	}
	return s
}

// render schreibt die ganze Liste. hand: über das Formular eingetragene Ergebnisse.
func render(w io.Writer, issues []issue, hand []entry, rows ...row) {
	for _, is := range issues {
		if skip(is) {
			continue
		}
		if s, ok := parse(is.Body); ok {
			rows = append(rows, row{is, s})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := strings.ToLower(rows[i].s.Model), strings.ToLower(rows[j].s.Model)
		if a != b {
			return a < b
		}
		return rows[i].is.Number > rows[j].is.Number
	})
	fmt.Fprintln(w, "# Geprüfte Hardware / Tested hardware")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Laufwerke, auf denen jemand `fpt hwtest` ausgeführt und das Ergebnis eingereicht hat – in fpt mit")
	fmt.Fprintln(w, "„Bericht einreichen“ (Oberfläche: *Diagnose → Hardware-Prüfung*, danach *Auf GitHub einreichen*). Die Liste")
	fmt.Fprintln(w, "entsteht automatisch aus den Berichten; jede Zeile verweist auf den vollständigen Bericht.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "**Gegenprobe:** Vor der Hardware-Löschung schreibt fpt echte Test-Fotos; danach darf die Dateisuche")
	fmt.Fprintln(w, "an diesen Stellen nichts mehr finden. **Bestätigt** heißt: Der Bericht wurde von Hand gesichtet.")
	fmt.Fprintln(w, "Ohne diesen Vermerk sind es Angaben der Einreichenden. Mitmachen: [So testest du dein Laufwerk](TESTEN.md).")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "🇬🇧 Drives on which someone ran `fpt hwtest` and submitted the result. The list is generated from the reports; every")
	fmt.Fprintln(w, "row links to the full report. **Counter-check:** before a hardware erase fpt writes real test photos; afterwards the")
	fmt.Fprintln(w, "file search must not find them any more. **Confirmed** means the report was reviewed by hand. Without that mark the")
	fmt.Fprintln(w, "details are as submitted. Take part: [how to test your drive](TESTING.md).")
	fmt.Fprintln(w)
	defer renderSystems(w, issues, hand)
	var own []entry
	for _, e := range hand {
		if e.Art == "laufwerk" {
			own = append(own, e)
		}
	}
	if len(rows)+len(own) == 0 {
		fmt.Fprintln(w, "*Noch keine Berichte – der erste kann von dir kommen. / No reports yet – yours can be the first.*")
		return
	}
	fmt.Fprintf(w, "%d Berichte / reports.\n\n", len(rows)+len(own))
	fmt.Fprintln(w, "| Laufwerk<br>Drive | Größe<br>Size | Anschluss<br>Connection | Hardware-Löschung<br>Hardware erase | Gegenprobe<br>Counter-check | Fehler<br>Errors | fpt | System | Bericht<br>Report |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|")
	for _, r := range rows {
		s := r.s
		fails := 0
		for _, st := range s.Steps {
			if st.Status == "FEHLER" {
				fails++
			}
		}
		methods, proof := erase(s)
		conn := esc(s.Protocol)
		if s.Bridge != "" && !strings.EqualFold(s.Bridge, s.Protocol) {
			conn += " · " + esc(s.Bridge)
		}
		fmt.Fprintf(w, "| %s<br><sub>FW %s</sub> | %s | %s | %s | %s | %d | %s | %s | %s |\n",
			esc(s.Model), esc(s.Firmware), si(s.Size), conn, methods, proof, fails, esc(s.Version), esc(s.System), link(r.is))
	}
	for _, e := range own {
		fmt.Fprintf(w, "| %s | %s | %s | %s | – | – | %s | – | %s |\n", e.title(), esc(e.Groesse), join(e.Laufwerk, e.machine()),
			e.erase(), esc(e.Version), e.report())
	}
}

func main() {
	file := flag.String("issues", "", "Issues aus dieser JSON-Datei statt von der GitHub-API")
	add := flag.Bool("eintragen", false, "zuerst das Ergebnis aus dem Formular (Umgebungsvariablen wie in hardware.yml) in eintraege.json aufnehmen")
	flag.Parse()
	hand, err := manual(eintraege)
	if *add {
		hand, err = saveEntry()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hardwareliste:", err)
		os.Exit(1)
	}
	var issues []issue
	if *file != "" {
		var b []byte
		if b, err = os.ReadFile(*file); err == nil {
			err = json.Unmarshal(b, &issues)
		}
	} else {
		issues, err = fetch()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hardwareliste:", err)
		os.Exit(1)
	}
	old, err := earlier()
	if err != nil {
		fmt.Fprintln(os.Stderr, "hardwareliste:", err)
		os.Exit(1)
	}
	render(os.Stdout, issues, hand, old...)
}
