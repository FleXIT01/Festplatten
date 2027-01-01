package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/disk"
)

// „Auf GitHub melden“ für jeden Auftrag: fpt schlägt einen Text vor, den der Nutzer sieht und ändern kann;
// abgeschickt wird erst auf GitHub. Issues sind öffentlich, deshalb kommt nur hinein, was sicher harmlos ist:
// Pfade, Namen, Seriennummern und Adressen werden ersetzt, Befehle mit Kennwörtern liefern keine Ausgabe.

// reportTail: Ausgabe besteht aus Geräte- und Fortschrittsmeldungen – die letzten Zeilen dürfen mit.
var reportTail = map[string]bool{"wipe": true, "clone": true, "image": true, "rescue": true, "smart": true, "hwtest": true,
	"usb": true, "part": true, "surface": true, "fakecheck": true, "bench": true, "check": true, "sanitize": true, "hpa": true, "firmware": true,
	"bootrepair": true, "bootsec": true, "update": true, "raid": true, "lvm": true, "spaces": true, "info": true, "list": true}

// reportSecret: Argumente oder Ausgabe können Kennwörter und Schlüssel enthalten – gar keine Ausgabe.
var reportSecret = map[string]bool{"decrypt": true, "encrypt": true, "crypto-erase": true, "crack": true, "findkey": true, "keyshare": true,
	"unlock": true, "vault": true, "password": true, "opal": true, "cert": true, "fleet": true, "mobile": true, "config": true, "netz": true}

// reportErrors: geheime Befehle, deren Fehlermeldung („✖ …“) nie ein Kennwort enthält – sie darf mit, sonst weiß
// niemand, was los war. Alles andere der Ausgabe bleibt weg.
var reportErrors = map[string]bool{"encrypt": true, "decrypt": true, "unlock": true, "vault": true, "password": true}

// reportFlagValues: Schalter, deren Wert keine persönlichen Angaben enthält.
var reportFlagValues = map[string]bool{"method": true, "verify": true, "passes": true, "fs": true, "type": true, "format": true,
	"scheme": true, "table": true, "level": true, "size": true, "block": true, "bs": true}

var (
	reWord   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	reDevice = regexp.MustCompile(`^(/dev/[A-Za-z0-9/_-]+|\\\\\.\\[A-Za-z0-9]+|sim:[a-z:]+)$`)
	rePath   = regexp.MustCompile(`(^|[\s"'„“«(=\[…])((?:[A-Za-z]:\\|\\\\|~?/)[^\s"'„“”»,;)\]]+)`)
	reQuoted = regexp.MustCompile(`["„“«']([^"„“”«»']*[/\\][^"„“”«»']*)["“”»']`) // Pfade mit Leerzeichen stehen meist in Anführungszeichen
	// Beschriftungen in allen Sprachen der Ausgabe: Serial number, N° de série, N.º de serie, Serienr., Nr seryjny …
	reSerial     = regexp.MustCompile(`(?i)(\bSN|\bS/N|\bSerienn?ummer|\bSerienr\.?|\bSerial(?: number| no\.?|e)?|s[ée]rie|\bseryjn\pL*)([:=\s\x{a0}\x{202f}]+)([^\s,;)]+)`)
	reCertFile   = regexp.MustCompile(`fpt-(zertifikat|nachweis)-\d`) // im Dateinamen steht die Seriennummer
	reSerialWord = regexp.MustCompile(`(?i)\b(Serienn?ummer|Serienr|Serial|seryjn)|s[ée]rie`)
	reSerialLike = regexp.MustCompile(`[^\s,;:()]*\d[^\s,;:()]*`)
	reHidden     = regexp.MustCompile(`(?i)\d{6}(?:-\d{6}){7}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|(?:[0-9a-f]{2}:){5}[0-9a-f]{2}|\b\d{1,3}(?:\.\d{1,3}){3}\b|[^\s@]+@[^\s@]+\.[a-z]{2,}|\b[0-9a-f]{32,}\b`)
)

// reportCommand liefert den Befehl ohne persönliche Angaben und die weggelassenen Werte.
func reportCommand(args []string) (string, []string) {
	var out, hidden []string
	flag := ""
	for i, a := range args {
		switch {
		case strings.HasPrefix(a, "-"):
			name, val := a, ""
			if k := strings.Index(a, "="); k > 0 {
				name, val = a[:k], a[k+1:]
			}
			flag = strings.TrimLeft(name, "-")
			if val != "" && !reportFlagValues[flag] {
				hidden = append(hidden, val)
				a = name + "=…"
			}
			if val != "" {
				flag = ""
			}
			out = append(out, a)
			continue
		case i == 0, i == 1 && reWord.MatchString(a) && len(a) <= 14, reDevice.MatchString(a), flag != "" && reportFlagValues[flag]:
			out = append(out, a)
		default:
			hidden = append(hidden, a)
			out = append(out, "…"+safeExt(a))
		}
		flag = ""
	}
	return strings.Join(out, " "), hidden
}

func safeExt(p string) string {
	e := filepath.Ext(p)
	if len(e) < 2 || len(e) > 6 || !reWord.MatchString(strings.ToLower(e[1:])) {
		return ""
	}
	return e
}

// reportScrub ersetzt in einer Ausgabezeile alles, was Person, Rechner oder einzelnes Gerät verrät, und kürzt sie.
func reportScrub(s string, secrets []string) string { return clip(reportClean(s, secrets), 200) }

// reportClean ist der Filter ohne das Kürzen.
func reportClean(s string, secrets []string) string {
	for _, x := range secrets {
		s = strings.ReplaceAll(s, x, "…"+safeExt(x))
	}
	s = reHidden.ReplaceAllString(s, "…")
	s = reQuoted.ReplaceAllStringFunc(s, func(m string) string {
		p := reQuoted.FindStringSubmatch(m)
		if reDevice.MatchString(p[1]) {
			return m
		}
		return "„…" + safeExt(p[1]) + "“"
	})
	s = rePath.ReplaceAllStringFunc(s, func(m string) string {
		p := rePath.FindStringSubmatch(m)
		if reDevice.MatchString(strings.TrimRight(p[2], ".:")) {
			return m
		}
		return p[1] + "…" + safeExt(p[2])
	})
	s = reSerial.ReplaceAllStringFunc(s, func(m string) string {
		p := reSerial.FindStringSubmatch(m)
		return p[1] + p[2] + shortSerial(p[3])
	})
	// „Seriennummer jetzt X statt Y“: nach dem Wort kann mehr als eine Nummer stehen.
	if at := reSerialWord.FindStringIndex(s); at != nil {
		s = s[:at[1]] + reSerialLike.ReplaceAllStringFunc(s[at[1]:], func(w string) string {
			if len(w) < 6 || strings.Contains(w, "…") { // kurz oder schon gekürzt
				return w
			}
			return shortSerial(w)
		})
	}
	s = strings.ReplaceAll(s, "……", "…")
	return strings.ReplaceAll(s, "```", "'''")
}

// reportSecrets: Werte, die nie in einem Bericht stehen dürfen, längste zuerst.
func reportSecrets(hidden []string) []string {
	add := append([]string{}, hidden...)
	if h, err := os.UserHomeDir(); err == nil {
		add = append(add, h)
	}
	if h, err := os.Hostname(); err == nil {
		add = append(add, h)
	}
	if u, err := user.Current(); err == nil && u.Username != "root" {
		add = append(add, u.Username, u.Name)
		if k := strings.LastIndex(u.Username, `\`); k >= 0 {
			add = append(add, u.Username[k+1:])
		}
	}
	if u := desktopUser(); u != nil {
		add = append(add, u.home, u.name)
	}
	if l, err := disk.List(); err == nil {
		for _, d := range l {
			add = append(add, strings.TrimSpace(d.Serial))
		}
	}
	var out []string
	for _, x := range add {
		if len([]rune(x)) >= 3 && x != "root" {
			out = append(out, x)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func reportSystem() string {
	name := map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux"}[runtime.GOOS]
	if runningLive() {
		name = "fpt-Live-System"
	}
	return name + " (" + runtime.GOARCH + ")"
}

// jobTexts: die festen Texte einer Meldung, auf GitHub deutsch oder englisch (siehe reportLang).
type jobTexts struct {
	what, drive, feedback, bug, ok, fail, cmd, result, hidden, output, wanted, got string
}

var jobTextsFor = map[string]jobTexts{
	"de": {what: "**Was ist passiert?** (bitte in ein, zwei Sätzen ergänzen)", drive: "Laufwerk und Anschluss", feedback: "Rückmeldung",
		bug: "Fehler", ok: "erfolgreich", fail: "Fehler %d", cmd: "Befehl", result: "Ergebnis",
		hidden: "(Ausgabe weggelassen: Sie kann bei diesem Befehl Kennwörter oder Schlüssel enthalten.)",
		output: "Ausgabe (Auszug, Pfade und Namen entfernt)",
		wanted: "**Was wolltest du tun?**", got: "**Was ist stattdessen passiert?**"},
	"en": {what: "**What happened?** (please add one or two sentences)", drive: "Drive and connection", feedback: "Feedback",
		bug: "Bug", ok: "successful", fail: "error %d", cmd: "Command", result: "Result",
		hidden: "(Output left out: for this command it may contain passwords or keys.)",
		output: "Output (excerpt, paths and names removed)",
		wanted: "**What did you want to do?**", got: "**What happened instead?**"},
}

// reportNotes ist der Anfang des Berichts: die beiden Antworten des Nutzers, durch denselben Filter wie die
// Ausgabe. Sind beide leer, steht dort die Bitte, es zu ergänzen.
func reportNotes(lang, want, got string, secrets []string) string {
	tx := jobTextsFor[reportLang(lang)]
	var b strings.Builder
	for _, n := range [][2]string{{tx.wanted, want}, {tx.got, got}} {
		var lines []string
		for _, l := range strings.Split(strings.TrimSpace(n[1]), "\n") {
			lines = append(lines, reportClean(strings.TrimRight(l, " \r"), secrets))
		}
		if text := strings.Join(lines, "\n"); text != "" {
			b.WriteString(n[0] + "\n" + clip(text, 1500) + "\n\n")
		}
	}
	if b.Len() == 0 {
		return tx.what + "\n\n\n"
	}
	return b.String()
}

// reportLines sind die Zeilen der Ausgabe, die in den Bericht dürfen, gefiltert.
func reportLines(name string, lines, secrets []string) []string {
	var keep []string
	for i, l := range lines {
		l = strings.TrimRight(l, " \r\n")
		t := strings.TrimSpace(l)
		if t == "" || reCertFile.MatchString(t) || strings.HasPrefix(t, "$") || strings.HasPrefix(t, hwLinkPrefix) {
			continue
		}
		mark := strings.HasPrefix(t, "✖") || strings.HasPrefix(t, "⚠") && !reportSecret[name]
		if mark || reportTail[name] && i >= len(lines)-recordLines {
			keep = append(keep, reportScrub(l, secrets))
		}
	}
	if len(keep) > recordLines {
		keep = keep[len(keep)-recordLines:]
	}
	return keep
}

// jobReport schlägt Titel und Text vor. args leer: allgemeine Meldung ohne Auftrag.
func jobReport(lang string, args, lines []string, code int, secrets func([]string) []string) (title, body string) {
	tx := jobTextsFor[reportLang(lang)]
	var b strings.Builder
	b.WriteString(reportNotes(lang, "", "", nil))
	fmt.Fprintf(&b, "**System:** %s · fpt %s\n", reportSystem(), fpt.Version)
	if len(args) == 0 {
		b.WriteString("**" + tx.drive + ":** \n")
		return "Problem: ", b.String()
	}
	cmd, hidden := reportCommand(args)
	title = tx.feedback + ": fpt " + args[0]
	res := tx.ok
	if code != 0 {
		title = tx.bug + ": fpt " + args[0]
		res = fmt.Sprintf(tx.fail, code)
	}
	if len(args) > 1 && reWord.MatchString(args[1]) && len(args[1]) <= 14 {
		title += " " + args[1]
	}
	fmt.Fprintf(&b, "**%s:** `fpt %s`\n**%s:** %s\n", tx.cmd, strings.ReplaceAll(cmd, "`", "'"), tx.result, res)
	if reportSecret[args[0]] && !(code != 0 && reportErrors[args[0]]) {
		b.WriteString("\n" + tx.hidden + "\n")
		return title, b.String()
	}
	keep := reportLines(args[0], lines, secrets(hidden))
	if len(keep) > 0 {
		b.WriteString("\n**" + tx.output + ":**\n```\n" + strings.Join(keep, "\n") + "\n```\n")
	}
	return title, b.String()
}

// report (GET ?id=…) liefert den Vorschlag für einen Auftrag, ohne id eine allgemeine Meldung.
// POST {"want": …, "got": …} liefert nur den Anfang mit den gefilterten Antworten.
func (s *guiServer) report(w http.ResponseWriter, r *http.Request) {
	var args, lines []string
	code := 0
	if r.URL.Query().Get("id") != "" {
		j := s.jobByID(r)
		if j == nil {
			http.Error(w, "unbekannter Auftrag", 404)
			return
		}
		j.mu.Lock()
		args, lines, code = append(args, j.Args...), append(lines, j.lines...), j.Code
		j.mu.Unlock()
	}
	lang := r.URL.Query().Get("lang")
	if f := r.URL.Query().Get("file"); f != "" && r.Method != http.MethodPost {
		s.savedReport(w, f, lang)
		return
	}
	if r.Method != http.MethodPost {
		title, body := jobReport(lang, args, lines, code, reportSecrets)
		if rec := recordOf(recordDir(), r.URL.Query().Get("id")); rec != nil { // genauer: mit Laufwerk, Dauer und Rechner
			if _, hidden := reportCommand(args); !rec.Hidden {
				rec.Lines = reportLines(rec.Name, lines, reportSecrets(hidden))
			}
			rec.fillMachine()
			title, body = rec.issue(lang)
		}
		writeJSON(w, map[string]string{"title": title, "body": body, "head": reportNotes(lang, "", "", nil)})
		return
	}
	var note struct{ Want, Got string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&note); err != nil {
		http.Error(w, "ungültige Anfrage", 400)
		return
	}
	var hidden []string
	if len(args) > 0 {
		_, hidden = reportCommand(args)
	}
	writeJSON(w, map[string]string{"head": reportNotes(lang, note.Want, note.Got, reportSecrets(hidden))})
}

// savedReport liefert den Vorschlag für einen gespeicherten Bericht.
func (s *guiServer) savedReport(w http.ResponseWriter, file, lang string) {
	if !knownReport(file) {
		http.Error(w, "unbekannter Bericht", 404)
		return
	}
	_, text, err := openReport(file)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	t := text(lang)
	writeJSON(w, map[string]string{"title": t.title, "body": t.body, "head": reportNotes(lang, "", "", nil)})
}

// reports: GET listet die gespeicherten Berichte, POST {"file": …} hakt einen als gemeldet ab.
func (s *guiServer) reports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]interface{}{"reports": listReports()})
		return
	}
	var in struct{ File string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || !knownReport(in.File) {
		http.Error(w, "unbekannter Bericht", 400)
		return
	}
	if err := markSent(in.File); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// knownReport: Die Oberfläche öffnet nur Berichte aus der Liste, keine beliebigen Dateien.
func knownReport(file string) bool {
	for _, e := range listReports() {
		if e.File == file {
			return true
		}
	}
	return false
}
