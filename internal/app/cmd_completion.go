package app

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ui"
)

// Tab-Vervollständigung für bash, zsh, fish und PowerShell sowie eine man-Seite. Die Skripte fragen
// fpt selbst („fpt __complete WÖRTER…“), damit neue Befehle und Optionen ohne neues Skript dazukommen.

func init() {
	register(&command{name: "completion", aliases: []string{"vervollstaendigung"}, group: "Werkzeuge",
		short: "Tab-Vervollständigung für bash, zsh, fish, PowerShell",
		usage: `fpt completion bash|zsh|fish|powershell
  Gibt das Vervollständigungs-Skript aus. Einrichten:
    bash:        fpt completion bash | sudo tee /etc/bash_completion.d/fpt
    zsh:         fpt completion zsh > "${fpath[1]}/_fpt"
    fish:        fpt completion fish > ~/.config/fish/completions/fpt.fish
    PowerShell:  fpt completion powershell >> $PROFILE
  (Die Pakete für Linux, Homebrew und Windows richten das selbst ein.)`,
		run: cmdCompletion})
	register(&command{name: "man", group: "Werkzeuge",
		short: "Handbuchseite (man) ausgeben",
		usage: `fpt man [--date JJJJ-MM-TT]
  Gibt die Handbuchseite im man-Format aus, z. B.: fpt man | gzip > /usr/share/man/man1/fpt.1.gz`,
		run: cmdMan})
}

func cmdCompletion(args []string) error {
	c := find("completion")
	fs := flags(c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("Shell angeben: bash, zsh, fish oder powershell")
	}
	switch strings.ToLower(pos[0]) {
	case "bash":
		fmt.Print(completionBash)
	case "zsh":
		fmt.Print(completionZsh)
	case "fish":
		fmt.Print(completionFish)
	case "powershell", "pwsh":
		fmt.Print(completionPowerShell)
	default:
		return fmt.Errorf("unbekannte Shell %q – bash, zsh, fish oder powershell", pos[0])
	}
	return nil
}

var flagRe = regexp.MustCompile(`--[a-z0-9][a-z0-9-]*`)

// usageFlags liest die Optionen eines Befehls aus seinem Hilfetext.
func usageFlags(c *command) []string {
	seen := map[string]bool{"--help": true}
	out := []string{"--help"}
	for _, f := range flagRe.FindAllString(c.usage, -1) {
		if !seen[f] && !strings.HasSuffix(f, "-") {
			seen[f] = true
			out = append(out, f)
		}
	}
	sort.Strings(out[1:])
	return out
}

// usageSubcommands liest Unterbefehle („fpt backup run …“) aus dem Hilfetext.
func usageSubcommands(c *command) []string {
	re := regexp.MustCompile(`(?m)(?:^|[\s(])(?:fpt )?` + regexp.QuoteMeta(c.name) + ` ([a-z][a-z-]+)\b`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(c.usage, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

var globalFlags = []string{"--yes", "--no-color", "--json", "--lang", "--expect", "--basis"}

// completeWords liefert die Vorschläge für das letzte (unfertige) Wort.
func completeWords(words []string) []string {
	cur := ""
	if len(words) > 0 {
		cur = words[len(words)-1]
		words = words[:len(words)-1]
	}
	var cmd *command
	var rest []string
	for i, w := range words {
		if strings.HasPrefix(w, "-") {
			continue
		}
		cmd = find(w)
		rest = words[i+1:]
		break
	}
	var cand []string
	switch {
	case cmd == nil && strings.HasPrefix(cur, "-"):
		cand = append(cand, globalFlags...)
		cand = append(cand, "--help", "--version")
	case cmd == nil:
		for _, c := range commands {
			if !strings.HasPrefix(c.name, "__") {
				cand = append(cand, c.name)
			}
		}
		cand = append(cand, "help", "gui", "menu")
	case strings.HasPrefix(cur, "-"):
		cand = append(usageFlags(cmd), globalFlags...)
	default:
		positional := 0
		for _, w := range rest {
			if !strings.HasPrefix(w, "-") {
				positional++
			}
		}
		if positional == 0 {
			cand = usageSubcommands(cmd)
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range cand {
		if strings.HasPrefix(c, cur) && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// runComplete ist der versteckte Einstieg der Skripte: fpt __complete WORT… (letztes Wort darf leer sein).
func runComplete(args []string) int {
	for _, s := range completeWords(args) {
		fmt.Println(s)
	}
	return 0
}

const completionBash = `# bash-Vervollständigung für fpt (Festplatten-Toolkit)
_fpt() {
    local cur words
    cur="${COMP_WORDS[COMP_CWORD]}"
    words=("${COMP_WORDS[@]:1:COMP_CWORD}")
    local IFS=$'\n'
    local res
    res=$(fpt __complete "${words[@]}" 2>/dev/null)
    if [ -n "$res" ]; then
        COMPREPLY=($(compgen -W "$res" -- "$cur"))
    else
        COMPREPLY=($(compgen -f -- "$cur"))
    fi
}
complete -o filenames -o bashdefault -F _fpt fpt
`

const completionZsh = `#compdef fpt
# zsh-Vervollständigung für fpt (Festplatten-Toolkit)
_fpt() {
    local -a res
    res=("${(@f)$(fpt __complete "${(@)words[2,$CURRENT]}" 2>/dev/null)}")
    if [[ -n "${res[1]}" ]]; then
        compadd -a res
    else
        _files
    fi
}
if [[ "${funcstack[1]}" == "_fpt" ]]; then
    _fpt "$@"
else
    compdef _fpt fpt
fi
`

const completionFish = `# fish-Vervollständigung für fpt (Festplatten-Toolkit)
function __fpt_complete
    set -l words (commandline -opc)
    set -e words[1]
    fpt __complete $words (commandline -ct) 2>/dev/null
end
complete -c fpt -f -a '(__fpt_complete)'
complete -c fpt -n 'test (count (__fpt_complete)) -eq 0' -F
`

const completionPowerShell = `# PowerShell-Vervollständigung für fpt (Festplatten-Toolkit)
Register-ArgumentCompleter -Native -CommandName @('fpt', 'fpt.exe', 'Festplatten-Toolkit', 'Festplatten-Toolkit.exe') -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $words = @($commandAst.CommandElements | Select-Object -Skip 1 | ForEach-Object { $_.ToString() })
    if ($wordToComplete -eq '') { $words += '' }
    $exe = $commandAst.CommandElements[0].ToString()
    & $exe __complete @words 2>$null | ForEach-Object {
        [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
    }
}
`

// cmdMan gibt die man-Seite aus (roff). Das Datum ist für bitgleiche Pakete einstellbar.
func cmdMan(args []string) error {
	c := find("man")
	fs := flags(c)
	date := fs.String("date", "", "Datum der Seite (JJJJ-MM-TT)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	d := *date
	if d == "" {
		if s := os.Getenv("SOURCE_DATE_EPOCH"); s != "" {
			var sec int64
			fmt.Sscan(s, &sec)
			d = time.Unix(sec, 0).UTC().Format("2006-01-02")
		} else {
			d = time.Now().UTC().Format("2006-01-02")
		}
	}
	fmt.Print(manPage(d))
	return nil
}

func roffEsc(s string) string {
	s = strings.ReplaceAll(s, `\`, `\e`)
	s = strings.ReplaceAll(s, "-", `\-`)
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, ".") || strings.HasPrefix(l, "'") {
			l = `\&` + l
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func manPage(date string) string {
	var b strings.Builder
	en := ui.English
	t := func(de, e string) string {
		if en {
			return e
		}
		return de
	}
	b.WriteString(`.\" -*- coding: utf-8 -*-` + "\n")
	fmt.Fprintf(&b, ".TH FPT 1 \"%s\" \"%s %s\" \"%s\"\n", date, fpt.AppName, fpt.Version, t("Benutzerbefehle", "User Commands"))
	b.WriteString(".SH " + t("NAME", "NAME") + "\n")
	b.WriteString(roffEsc("fpt - "+t("Sicher löschen, Daten retten, klonen, partitionieren, diagnostizieren",
		"securely wipe, recover data, clone, partition and diagnose drives")) + "\n")
	b.WriteString(".SH " + t("ÜBERSICHT", "SYNOPSIS") + "\n.B fpt\n[\\fIBEFEHL\\fR] [\\fIOPTIONEN\\fR]\n")
	b.WriteString(".SH " + t("BESCHREIBUNG", "DESCRIPTION") + "\n")
	b.WriteString(roffEsc(t("Ohne Befehl startet ein interaktives Menü; \"fpt gui\" öffnet die Oberfläche im Browser bzw. als App-Fenster. "+
		"Löschende Befehle verlangen eine Bestätigung und sperren das Systemlaufwerk.",
		"Without a command an interactive menu starts; \"fpt gui\" opens the interface in the browser or as an app window. "+
			"Destructive commands ask for confirmation and refuse the system drive.")) + "\n")
	b.WriteString(".SH " + t("GLOBALE OPTIONEN", "GLOBAL OPTIONS") + "\n")
	for _, g := range [][2]string{
		{"--yes", t("Rückfragen bestätigen", "confirm prompts")},
		{"--no-color", t("keine Farben", "no colours")},
		{"--json", t("Ausgabe als JSON (wo unterstützt)", "JSON output (where supported)")},
		{"--lang de|en", t("Sprache", "language")},
		{"--expect PFAD=SERIENNUMMER:GRÖSSE", t("nur dieses Laufwerk beschreiben", "only write to this drive")},
	} {
		fmt.Fprintf(&b, ".TP\n.B %s\n%s\n", roffEsc(g[0]), roffEsc(g[1]))
	}
	b.WriteString(".SH " + t("BEFEHLE", "COMMANDS") + "\n")
	groups := map[string][]*command{}
	for _, c := range commands {
		groups[c.group] = append(groups[c.group], c)
	}
	for _, g := range groupOrder {
		cs := groups[g]
		if len(cs) == 0 {
			continue
		}
		fmt.Fprintf(&b, ".SS %s\n", roffEsc(ui.T(g)))
		for _, c := range cs {
			fmt.Fprintf(&b, ".TP\n.B %s\n%s\n", roffEsc(c.name), roffEsc(ui.T(c.short)))
			if u := strings.TrimSpace(ui.T(c.usage)); u != "" {
				fmt.Fprintf(&b, ".RS\n.nf\n%s\n.fi\n.RE\n", roffEsc(u))
			}
		}
	}
	b.WriteString(".SH " + t("UMGEBUNG", "ENVIRONMENT") + "\n")
	for _, e := range [][2]string{
		{"FPT_KEY", t("Kennwort für verschlüsselte Laufwerke (Achtung: sichtbar in /proc und der Shell-Historie)",
			"password for encrypted drives (note: visible in /proc and the shell history)")},
		{"FPT_WIFI_KEY", t("WLAN-Kennwort für einen Raspberry-Pi-Stick (usb linux --wifi)", "Wi-Fi password for a Raspberry Pi stick (usb linux --wifi)")},
		{"FPT_LANG", t("Sprache (de, en, fr, it, es, nl, pl; ohne Angabe: Systemsprache)", "language (de, en, fr, it, es, nl, pl; unset: system language)")},
		{"FPT_KEY_DIR", t("Ordner des Signierschlüssels für Zertifikate", "folder of the certificate signing key")},
	} {
		fmt.Fprintf(&b, ".TP\n.B %s\n%s\n", e[0], roffEsc(e[1]))
	}
	b.WriteString(".SH " + t("SIEHE AUCH", "SEE ALSO") + "\nhttps://github.com/FleXIT01/Festplatten\n")
	return b.String()
}
