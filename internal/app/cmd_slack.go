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

	"github.com/flexit01/festplatten/internal/atomicfile"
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
	targets, err := undeleteTargets(src, disk.NewAlignedReader(src), *partN, false)
	if err != nil {
		return err
	}
	s := &slackRun{minText: *minText, asJSON: *asJSON, sigs: map[string]int{}}
	if *out != "" {
		if s.out, err = newSlackOut(*out); err != nil {
			return err
		}
	}
	if !s.asJSON {
		ui.Header(ui.Tf("Datei-Slack %s", pos[0]))
	}
	err = s.scan(targets)
	if s.out != nil {
		if cerr := s.out.close(err == nil && !stopped()); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return err
	}
	if s.asJSON {
		printJSON(map[string]interface{}{"files": s.files, "areas": s.areas, "with_content": len(s.hits), "skipped": s.skipped,
			"slack_bytes": s.bytes, "content_bytes": s.used, "fragments": s.fragments, "hits": s.hits})
		return nil
	}
	s.report()
	return nil
}

// slackRun ist eine Auswertung mit allem, was sie gefunden hat.
type slackRun struct {
	minText int
	asJSON  bool
	out     *slackOut // nil ohne --out

	hits                             []slackHit
	files, areas, skipped, fragments int
	bytes, used                      int64
	sigs                             map[string]int
}

func (s *slackRun) scan(targets []udTarget) error {
	for _, tg := range targets {
		if stopped() {
			break
		}
		if err := s.scanTarget(tg); err != nil {
			return err
		}
	}
	return nil
}

// scanTarget wertet ein Dateisystem aus. Ist es nicht lesbar, gibt es eine Warnung und es geht mit dem nächsten weiter;
// ein Fehler kommt nur zurück, wenn sich die Ergebnisse nicht schreiben lassen.
func (s *slackRun) scanTarget(tg udTarget) error {
	l, err := fsx.OpenAny(tg.r, tg.off)
	var res *fsx.SlackResult
	if err == nil {
		res, err = fsx.Slack(context.Background(), l)
	}
	if err != nil {
		if !s.asJSON {
			ui.Warn("%s: %v", tgLabel(tg), err)
		}
		return nil
	}
	s.files += res.Files
	s.skipped += res.Skipped
	s.areas += len(res.Areas)
	var p *ui.Progress
	if !s.asJSON {
		ui.Info("%s: %s, Cluster %s – Dateien: %d, mit Slack: %d", tgLabel(tg), res.FS, ui.Bytes(res.Unit), res.Files, len(res.Areas))
		p = ui.NewCount("Slack lesen", int64(len(res.Areas)))
		defer p.Finish()
	}
	for i, a := range res.Areas {
		if stopped() {
			break
		}
		if p != nil {
			p.Set(int64(i + 1))
		}
		if err := s.area(tg, a); err != nil {
			return err
		}
	}
	return nil
}

// area untersucht das ungenutzte Ende einer Datei.
func (s *slackRun) area(tg udTarget, a fsx.SlackArea) error {
	b := make([]byte, a.Len)
	n, _ := tg.r.ReadAt(b, a.Off)
	b = b[:n]
	s.bytes += int64(len(b))
	nz := len(b) - bytes.Count(b, []byte{0})
	if nz == 0 {
		return nil
	}
	s.used += int64(len(b))
	h := slackHit{Path: a.Path, FileSize: a.FileSize, Offset: tg.key + (a.Off - tg.off), Len: int64(len(b)), NonZero: nz, Kind: slackKind(b)}
	texts := slackTexts(b, s.minText)
	h.Text = longestText(texts)
	if k, f := slackFragment(b, a.Off); f != nil {
		h.Sig = f.Name
		s.sigs[f.Name]++
		s.fragments++
		if s.out != nil {
			if err := s.out.fragment(h.Offset+k, f.Ext, b[k:]); err != nil {
				return err
			}
		}
	}
	s.hits = append(s.hits, h)
	if s.out == nil {
		return nil
	}
	return s.out.add(tgLabel(tg), h, texts, b)
}

// slackFragment sucht den ersten Dateianfang (Rest einer früheren Datei) am Anfang des Slacks oder an einer
// Sektorgrenze; off ist die Lage von b auf dem Laufwerk.
func slackFragment(b []byte, off int64) (int64, *carve.Format) {
	for k := int64(0); k < int64(len(b)); k++ {
		if (off+k)%512 != 0 && k != 0 {
			continue
		}
		if f := slackSig(b[k:]); f != nil {
			return k, f
		}
	}
	return 0, nil
}

// slackOut schreibt die Ergebnisse in einen Ordner.
type slackOut struct {
	dir           string
	csv, txt, bin *slackFile
	nl            *atomicfile.Nachlauf
	pos           int64 // Länge von slack.bin
}

// slackFile merkt sich im Puffer den ersten Schreibfehler; close meldet ihn.
type slackFile struct {
	*bufio.Writer
	f *bericht
}

func newSlackOut(dir string) (*slackOut, error) {
	if err := os.MkdirAll(filepath.Join(dir, "fragmente"), 0o755); err != nil {
		return nil, err
	}
	o := &slackOut{dir: dir, nl: atomicfile.NewNachlauf()}
	for _, x := range []struct {
		to   **slackFile
		name string
	}{{&o.csv, "slack-bericht.csv"}, {&o.txt, "slack-text.txt"}, {&o.bin, "slack.bin"}} {
		f, err := createReport(filepath.Join(dir, x.name))
		if err != nil {
			o.close(false)
			return nil, err
		}
		*x.to = &slackFile{bufio.NewWriter(f), f}
	}
	o.csv.WriteString("partition;datei;dateigroesse;offset;laenge;nicht_null;art;signatur;pos_in_slack_bin;text\n")
	return o, nil
}

// fragment speichert ein Bruchstück; at ist seine Lage auf dem Laufwerk.
func (o *slackOut) fragment(at int64, ext string, b []byte) error {
	p := filepath.Join(o.dir, "fragmente", fmt.Sprintf("slack-%d.%s", at, ext))
	if err := disk.GuardOutput(p); err != nil {
		return err
	}
	return o.nl.Write(p, b, 0o644)
}

func (o *slackOut) add(part string, h slackHit, texts []slackText, b []byte) error {
	for _, t := range texts {
		if _, err := fmt.Fprintf(o.txt, "%d\t%s\t%s\n", h.Offset+int64(t.at), h.Path, t.s); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(o.csv, "%s;%s;%d;%d;%d;%d;%s;%s;%d;%s\n", csvField(part), csvField(h.Path), h.FileSize, h.Offset, h.Len, h.NonZero,
		csvField(h.Kind), csvField(h.Sig), o.pos, csvField(h.Text)); err != nil {
		return err
	}
	o.pos += int64(len(b))
	_, err := o.bin.Write(b)
	return err
}

// close schreibt alles fertig und liefert den ersten Fehler, z. B. wenn das Laufwerk voll ist. complete: der Lauf ist
// durch; sonst bekommen die Berichte den Zusatz UNVOLLSTAENDIG.
func (o *slackOut) close(complete bool) error {
	var first error
	for _, f := range o.nl.Wait() {
		if first == nil {
			first = f.Err
		}
	}
	files := []*slackFile{o.csv, o.txt, o.bin}
	for _, f := range files { // erst alles schreiben: fertig ist nur, wenn keine der Dateien gescheitert ist
		if f == nil {
			continue
		}
		if err := f.Flush(); first == nil {
			first = atomicfile.Named(err, f.f.tmp, f.f.path)
		}
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		if err := f.f.finish(complete && first == nil); first == nil {
			first = err
		}
	}
	return first
}

func (s *slackRun) report() {
	ui.Printf("\n")
	ui.OK("Dateien geprüft: %d, mit Slack-Inhalt: %d (%s von %s Slack nicht leer)", s.files, len(s.hits), ui.Bytes(s.used), ui.Bytes(s.bytes))
	if s.skipped > 0 {
		ui.Info("Übersprungene Dateien: %d (komprimiert, sparse oder mit Lücken – letzter Cluster nicht eindeutig)", s.skipped)
	}
	kinds := map[string]int{}
	for _, h := range s.hits {
		kinds[h.Kind]++
	}
	for _, k := range sortedKeys(kinds) {
		ui.Printf("  %-34s %d\n", ui.T(k), kinds[k])
	}
	if len(s.sigs) > 0 {
		ui.Printf("\n%s\n", ui.T("Dateianfänge im Slack (Bruchstücke früherer Dateien):"))
		for _, k := range sortedKeys(s.sigs) {
			ui.Printf("  %-34s %d\n", k, s.sigs[k])
		}
	}
	s.reportTexts()
	if s.out != nil {
		ui.Info("Geschrieben: %s (slack-bericht.csv, slack-text.txt, slack.bin, fragmente/)", s.out.dir)
	} else if len(s.hits) > 0 {
		ui.Info("Mit --out ORDNER werden Text, Slack-Inhalte und Bruchstücke gespeichert.")
	}
}

// reportTexts zeigt bis zu zehn gefundene Texte.
func (s *slackRun) reportTexts() {
	shown := 0
	for _, h := range s.hits {
		if h.Text == "" {
			continue
		}
		if shown == 0 {
			ui.Printf("\n%s\n", ui.T("Text im Slack (Beispiele):"))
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

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
