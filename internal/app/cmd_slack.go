package app

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/datamap"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "slack", aliases: []string{"dateislack"}, group: "Datenrettung",
		short: "Datei-Slack auswerten: Reste alter Dateien hinter dem Ende vorhandener Dateien",
		usage: `slack QUELLE [--part N] [--out ORDNER] [--min-text 8] [--json]
       Ein Dateisystem vergibt Platz nur in ganzen Clustern; hinter dem Ende jeder Datei bleibt der Rest
       ihres letzten Clusters ungenutzt und enthält oft noch Daten, die vorher dort standen – Bruchstücke
       gelöschter, längst überschriebener Dateien, die weder undelete noch Carving finden. Durchsucht den
       Slack aller vorhandenen Dateien (NTFS, FAT, exFAT, ext2/3/4): Text (auch UTF-16), Dateianfänge
       (JPEG, PDF, ZIP …) und Art der Daten. --out schreibt slack-bericht.csv (je Datei), slack-text.txt
       (gefundener Text mit Fundstelle), slack.bin (alle Slack-Inhalte am Stück) und fragmente/
       (Bruchstücke ab einem erkannten Dateianfang – unvollständig, als Hypothese zu werten). Liest nur.`,
		run: cmdSlack})
}

type slackHit struct {
	Path     string `json:"path"`
	FileSize int64  `json:"file_size"`
	Offset   int64  `json:"offset"`
	Len      int64  `json:"len"`
	NonZero  int    `json:"nonzero"`
	Kind     string `json:"kind"`
	Text     string `json:"text,omitempty"`
	Sig      string `json:"signature,omitempty"`
}

func cmdSlack(args []string) error {
	c := find("slack")
	fs := flags(c)
	partN := fs.Int("part", 0, "nur diese Partition (0 = alle)")
	out := fs.String("out", "", "Ergebnisse in diesen Ordner schreiben")
	minText := fs.Int("min-text", 8, "kürzester gemeldeter Text (Zeichen)")
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *minText < 4 {
		*minText = 4
	}
	src, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer src.Close()
	r := disk.NewAlignedReader(src)
	targets, err := undeleteTargets(src, r, *partN, false)
	if err != nil {
		return err
	}
	var csvW, txtW, binW *bufio.Writer
	if *out != "" {
		if err := os.MkdirAll(filepath.Join(*out, "fragmente"), 0o755); err != nil {
			return err
		}
		open := func(name string) (*bufio.Writer, func(), error) {
			f, err := createOutput(filepath.Join(*out, name))
			if err != nil {
				return nil, nil, err
			}
			w := bufio.NewWriter(f)
			return w, func() { w.Flush(); f.Close() }, nil
		}
		var c1, c2, c3 func()
		if csvW, c1, err = open("slack-bericht.csv"); err != nil {
			return err
		}
		defer c1()
		if txtW, c2, err = open("slack-text.txt"); err != nil {
			return err
		}
		defer c2()
		if binW, c3, err = open("slack.bin"); err != nil {
			return err
		}
		defer c3()
		csvW.WriteString("partition;datei;dateigroesse;offset;laenge;nicht_null;art;signatur;pos_in_slack_bin;text\n")
	}
	if !*asJSON {
		ui.Header("Datei-Slack " + pos[0])
	}
	var all []slackHit
	var binPos int64
	var totalFiles, totalAreas, totalSkipped, fragments int
	var totalBytes, usedBytes int64
	sigCount := map[string]int{}
	for _, tg := range targets {
		if stopped() {
			break
		}
		l, err := fsx.OpenAny(tg.r, tg.off)
		if err != nil {
			if !*asJSON {
				ui.Warn("%s: %v", tgLabel(tg), err)
			}
			continue
		}
		res, err := fsx.Slack(context.Background(), l)
		if err != nil {
			if !*asJSON {
				ui.Warn("%s: %v", tgLabel(tg), err)
			}
			continue
		}
		totalFiles += res.Files
		totalSkipped += res.Skipped
		totalAreas += len(res.Areas)
		if !*asJSON {
			ui.Info("%s: %s, Cluster %s – %d Dateien, %d mit Slack", tgLabel(tg), res.FS, ui.Bytes(res.Unit), res.Files, len(res.Areas))
		}
		p := ui.NewProgress("Slack lesen", int64(len(res.Areas)))
		if *asJSON {
			p = nil
		}
		for i, a := range res.Areas {
			if stopped() {
				break
			}
			if p != nil {
				p.Set(int64(i + 1))
			}
			b := make([]byte, a.Len)
			n, _ := tg.r.ReadAt(b, a.Off)
			b = b[:n]
			totalBytes += int64(len(b))
			nz := len(b) - bytes.Count(b, []byte{0})
			if nz == 0 {
				continue
			}
			usedBytes += int64(len(b))
			h := slackHit{Path: a.Path, FileSize: a.FileSize, Offset: tg.key + (a.Off - tg.off), Len: int64(len(b)), NonZero: nz, Kind: slackKind(b)}
			texts := slackTexts(b, *minText)
			h.Text = longestText(texts)
			// Dateianfänge an Sektorgrenzen im Slack (Rest einer früheren Datei)
			for k := int64(0); k < int64(len(b)); k++ {
				abs := a.Off + k
				if abs%512 != 0 && k != 0 {
					continue
				}
				if f := slackSig(b[k:]); f != nil {
					h.Sig = f.Name
					sigCount[f.Name]++
					fragments++
					if *out != "" {
						name := fmt.Sprintf("slack-%d.%s", tg.key+(abs-tg.off), f.Ext)
						if err := writeOutput(filepath.Join(*out, "fragmente", name), b[k:], 0o644); err != nil {
							return err
						}
					}
					break
				}
			}
			all = append(all, h)
			if *out != "" {
				for _, t := range texts {
					fmt.Fprintf(txtW, "%d\t%s\t%s\n", h.Offset+int64(t.at), a.Path, t.s)
				}
				fmt.Fprintf(csvW, "%s;%s;%d;%d;%d;%d;%s;%s;%d;%s\n", csvField(tgLabel(tg)), csvField(a.Path), a.FileSize, h.Offset, h.Len, nz,
					csvField(h.Kind), csvField(h.Sig), binPos, csvField(h.Text))
				binW.Write(b)
				binPos += int64(len(b))
			}
		}
		if p != nil {
			p.Finish()
		}
	}
	if *asJSON {
		printJSON(map[string]interface{}{"files": totalFiles, "areas": totalAreas, "with_content": len(all), "skipped": totalSkipped,
			"slack_bytes": totalBytes, "content_bytes": usedBytes, "fragments": fragments, "hits": all})
		return nil
	}
	ui.Printf("\n")
	ui.OK("%d Dateien geprüft, %d mit Slack-Inhalt (%s von %s Slack nicht leer)", totalFiles, len(all), ui.Bytes(usedBytes), ui.Bytes(totalBytes))
	if totalSkipped > 0 {
		ui.Info("%d Dateien übersprungen (komprimiert, sparse oder mit Lücken – letzter Cluster nicht eindeutig)", totalSkipped)
	}
	kinds := map[string]int{}
	withText := 0
	for _, h := range all {
		kinds[h.Kind]++
		if h.Text != "" {
			withText++
		}
	}
	var ks []string
	for k := range kinds {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		ui.Printf("  %-34s %d\n", ui.T(k), kinds[k])
	}
	if len(sigCount) > 0 {
		ui.Printf("\n%s\n", ui.T("Dateianfänge im Slack (Bruchstücke früherer Dateien):"))
		for k, n := range sigCount {
			ui.Printf("  %-34s %d\n", k, n)
		}
	}
	if withText > 0 {
		ui.Printf("\n%s\n", ui.T("Text im Slack (Beispiele):"))
		shown := 0
		for _, h := range all {
			if h.Text == "" {
				continue
			}
			t := h.Text
			if len([]rune(t)) > 70 {
				t = string([]rune(t)[:70]) + "…"
			}
			ui.Printf("  %-30s %q\n", shortPath(h.Path, 30), t)
			if shown++; shown >= 10 {
				break
			}
		}
	}
	if len(all) > 0 && *out == "" {
		ui.Info("Mit --out ORDNER werden Text, Slack-Inhalte und Bruchstücke gespeichert.")
	}
	if *out != "" {
		ui.Info("Geschrieben: %s (slack-bericht.csv, slack-text.txt, slack.bin, fragmente/)", *out)
	}
	return nil
}

func tgLabel(tg udTarget) string {
	if tg.label != "" {
		return tg.label
	}
	return fmt.Sprintf("Offset %d", tg.off)
}

func shortPath(p string, n int) string {
	r := []rune(p)
	if len(r) <= n {
		return p
	}
	return "…" + string(r[len(r)-n+1:])
}

func csvField(s string) string {
	s = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(s)
	if strings.ContainsAny(s, ";\"") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// slackKind beschreibt die Art des Slack-Inhalts. Slack ist meist kürzer als die 16 KiB, ab denen
// der χ²-Test komprimierte von verschlüsselten Daten trennt – dann nur „komprimiert/verschlüsselt“.
func slackKind(b []byte) string {
	nz := 0
	for _, c := range b {
		if c != 0 {
			nz++
		}
	}
	if nz*20 < len(b) {
		return "fast leer"
	}
	cl, st := datamap.Classify(b)
	switch {
	case cl == datamap.Text:
		return "Text"
	case st.Entropy >= 7 && len(b) < 16<<10:
		return "komprimiert/verschlüsselt (z. B. Foto-Reste)"
	}
	return cl.Name()
}

// slackSig erkennt einen Dateianfang (Signatur ab 3 Bytes am Dateibeginn; geprüft wird nur an
// Sektorgrenzen, wo Dateien beginnen).
func slackSig(b []byte) *carve.Format {
	for i := range carve.Formats {
		f := &carve.Formats[i]
		if f.MagicAt != 0 || len(f.Magic) < 3 || f.Group == "Benutzer" {
			continue
		}
		if bytes.HasPrefix(b, f.Magic) {
			return f
		}
	}
	return nil
}

type slackText struct {
	at int
	s  string
}

// slackTexts sucht zusammenhängenden Text (gültiges UTF-8 und UTF-16LE) ab minLen Zeichen, in der
// Reihenfolge der Fundstellen. Mindestens 80 % Buchstaben, Ziffern oder Leerzeichen und zwei Wörter – so bleiben
// zufällig druckbare Bytefolgen in komprimierten Resten (Fotos) außen vor.
func slackTexts(b []byte, minLen int) []slackText {
	var out []slackText
	good := func(rs []rune) bool {
		if len(rs) < minLen {
			return false
		}
		// Wörter: Buchstabenfolgen ab 4 Zeichen in üblicher Schreibung (klein, GROSS oder mit großem
		// Anfangsbuchstaben). Zufällige Bytes ergeben fast nur wild gemischte Folgen.
		k, words, long := 0, 0, false
		var w []rune
		endWord := func() {
			if len(w) >= 4 {
				up, low := 0, 0
				for _, r := range w[1:] {
					if unicode.IsUpper(r) {
						up++
					} else {
						low++
					}
				}
				if up == 0 || low == 0 {
					words++
					if len(w) >= 8 && up == 0 { // langes Wort in Kleinschreibung bzw. mit großem Anfang
						long = true
					}
				}
			}
			w = w[:0]
		}
		for _, r := range rs {
			latin := r < 0x250 || r >= 0x370 && r < 0x530 // Latein, Griechisch, Kyrillisch
			if latin && unicode.IsLetter(r) {
				w = append(w, r)
			} else {
				endWord()
			}
			if latin && (unicode.IsLetter(r) || unicode.IsDigit(r)) || r == ' ' {
				k++
			}
		}
		endWord()
		return k*10 >= len(rs)*8 && (words >= 2 || long)
	}
	add := func(at int, rs []rune) {
		if t := strings.TrimSpace(string(rs)); good([]rune(t)) {
			out = append(out, slackText{at, t})
		}
	}
	// UTF-8 / ASCII
	start := -1
	var rs []rune
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if r != utf8.RuneError && (unicode.IsPrint(r) || r == '\t') {
			if start < 0 {
				start = i
			}
			rs = append(rs, r)
			i += n
			continue
		}
		if start >= 0 {
			add(start, rs)
		}
		start, rs = -1, rs[:0]
		i++
	}
	if start >= 0 {
		add(start, rs)
	}
	// UTF-16LE (Windows)
	for par := 0; par < 2; par++ {
		start, rs = -1, rs[:0]
		for i := par; i+1 < len(b); i += 2 {
			r := rune(b[i]) | rune(b[i+1])<<8
			// nur lateinische, griechische und kyrillische Schrift: Zufallsbytes ergäben sonst
			// massenhaft „gültige“ CJK-Zeichen
			if r >= 0x20 && unicode.IsPrint(r) && (r < 0x80 || (r < 0x250 || r >= 0x370 && r < 0x530) && unicode.IsLetter(r)) {
				if start < 0 {
					start = i
				}
				rs = append(rs, r)
				continue
			}
			if start >= 0 && len(rs) >= minLen {
				add(start, rs)
			}
			start, rs = -1, rs[:0]
		}
		if start >= 0 && len(rs) >= minLen {
			add(start, rs)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out
}

// longestText ist der längste Fund (für die Vorschau).
func longestText(t []slackText) string {
	best := ""
	for _, x := range t {
		if len(x.s) > len(best) {
			best = x.s
		}
	}
	return best
}
