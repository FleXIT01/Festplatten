package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Aufrufe, deren Text bei --lang en übersetzt wird (Index des Textarguments).
var translatedCalls = map[string]int{
	"ui.Info": 0, "ui.OK": 0, "ui.Warn": 0, "ui.Err": 0, "ui.Header": 0, "ui.Printf": 0, "ui.Println": 0,
	"ui.Ask": 0, "ui.Confirm": 0, "ui.ConfirmDestructive": 1, "ui.ConfirmRisky": 1, "ui.ReadLine": 0, "ui.NewProgress": 0,
	"errors.New": 0, "fmt.Errorf": 0, "ui.T": 0, "ui.Tf": 0, "ui.N": 0, "t.step": 0,
	"fs.String": 2, "fs.Bool": 2, "fs.Int": 2, "fs.Int64": 2, "fs.Duration": 2, "fs.Float64": 2, "fs.Uint": 2, "fs.Var": 2,
}

var hasWords = regexp.MustCompile(`[A-Za-zÄÖÜäöüß]{3,}`)

// marked: mit ui.N ausdrücklich zur Übersetzung vorgemerkte Texte – sie brauchen immer eine Fassung.
var marked map[string]bool

// glued: Aufrufe, deren Text aus Teilen zusammengesetzt ist („Ziel "+x+" wird …“).
var glued []string

// gluedText liefert den ersten deutschen Teil eines mit + zusammengesetzten Textes.
func gluedText(e ast.Expr) string {
	b, ok := e.(*ast.BinaryExpr)
	if !ok || b.Op != token.ADD {
		return ""
	}
	for _, x := range []ast.Expr{b.X, b.Y} {
		if bl, ok := x.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			if s, _ := strconv.Unquote(bl.Value); hasWords.MatchString(s) {
				return s
			}
		} else if s := gluedText(x); s != "" {
			return s
		}
	}
	return ""
}

// Zusammengesetzte Texte bleiben in den anderen Sprachen deutsch – bei Warnungen vor dem Löschen gefährlich.
func TestKeineZusammengesetztenTexte(t *testing.T) {
	sourceTexts(t)
	if len(glued) > 0 {
		sort.Strings(glued)
		t.Errorf("%d zusammengesetzte Texte – als Vorlage schreiben, z. B. ui.Tf(\"Laufwerk %%s\", x):\n%s", len(glued), strings.Join(glued, "\n"))
	}
}

// sourceTexts sammelt alle deutschen Texte aus dem Quellcode, die übersetzt werden sollen.
func sourceTexts(t *testing.T) map[string]string {
	texts := map[string]string{}
	marked, glued = map[string]bool{}, nil
	root := ".."
	_ = filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || filepath.Base(p) == "en.go" {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		add := func(e ast.Expr) {
			bl, ok := e.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return
			}
			s, _ := strconv.Unquote(bl.Value)
			if (strings.ContainsAny(s, "äöüÄÖÜß") || strings.Contains(strings.TrimSpace(s), " ") || germanWord.MatchString(s)) && hasWords.MatchString(s) {
				texts[s] = p
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.KeyValueExpr:
				if id, ok := x.Key.(*ast.Ident); ok && (id.Name == "short" || id.Name == "usage" || id.Name == "group") {
					add(x.Value)
				}
			case *ast.CompositeLit:
				if strings.HasSuffix(p, "menu.go") { // Menüpunkte
					for _, el := range x.Elts {
						add(el)
					}
				}
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && (id.Name == "pickDevice" || id.Name == "yesNo" || id.Name == "logf") && len(x.Args) > 0 {
					add(x.Args[0])
					return true
				}
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if sel.Sel.Name == "log" && filepath.Base(filepath.Dir(p)) == "sysrepair" && len(x.Args) > 0 { // Protokoll der Reparatur
					add(x.Args[0])
					return true
				}
				recv, _ := sel.X.(*ast.Ident)
				if recv == nil {
					return true
				}
				name := recv.Name + "." + sel.Sel.Name
				if strings.HasSuffix(p, filepath.Join("ui", "ui.go")) || strings.HasSuffix(p, filepath.Join("ui", "progress.go")) {
					name = strings.Replace(name, recv.Name+".", "ui.", 1) // Aufrufe innerhalb von ui
				}
				if i, ok := translatedCalls[name]; ok && i < len(x.Args) {
					add(x.Args[i])
					if g := gluedText(x.Args[i]); g != "" && strings.HasPrefix(name, "ui.") {
						glued = append(glued, filepath.ToSlash(p)+": "+name+"("+strconv.Quote(g)+" + …)")
					}
					if bl, ok := x.Args[i].(*ast.BasicLit); ok && name == "ui.N" {
						s, _ := strconv.Unquote(bl.Value)
						marked[s] = true
					}
				}
			}
			return true
		})
		return nil
	})
	return texts
}

// printCalls: Aufrufe, die etwas anzeigen – Fortschritt, Protokoll, Optionen. Dazu alles aus dem Paket ui.
var printCalls = map[string]bool{"Reset": true, "SetOf": true, "SetExtra": true, "logf": true, "next": true, "step": true, "phase": true,
	"StringVar": true, "BoolVar": true, "IntVar": true, "Int64Var": true, "DurationVar": true, "Float64Var": true, "UintVar": true}

// nestedTexts sammelt deutsche Texte, die irgendwo in den Argumenten einer Ausgabe stehen: in ui.Green("…"), in
// einer Tabellenzeile, in fmt.Sprintf. Dort übersah sie die Prüfung oben, und sie blieben in jeder Sprache deutsch.
func nestedTexts(t *testing.T) map[string]string {
	texts := map[string]string{}
	_ = filepath.Walk("..", func(p string, fi os.FileInfo, err error) error {
		base := filepath.Base(p)
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || base == "en.go" || strings.HasPrefix(base, "lang_") || base == "simdrive.go" {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var parts []ast.Expr
			switch x := n.(type) {
			case *ast.CompositeLit:
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "phase" {
					parts = x.Elts
				}
			case *ast.CallExpr:
				switch fn := x.Fun.(type) {
				case *ast.Ident:
					if printCalls[fn.Name] {
						parts = x.Args
					}
				case *ast.SelectorExpr:
					if recv, _ := fn.X.(*ast.Ident); (recv != nil && recv.Name == "ui" && fn.Sel.Name != "Raw" && !strings.HasPrefix(fn.Sel.Name, "Confirm")) || printCalls[fn.Sel.Name] {
						parts = x.Args
					}
				}
			}
			for _, a := range parts {
				ast.Inspect(a, func(m ast.Node) bool {
					switch x := m.(type) {
					case *ast.IndexExpr, *ast.FuncLit: // Schlüssel einer Tabelle, eigener Ablauf
						return false
					case *ast.BasicLit:
						if s, _ := strconv.Unquote(x.Value); x.Kind == token.STRING && hasWords.MatchString(s) {
							texts[s] = p
						}
					}
					return true
				})
			}
			return true
		})
		return nil
	})
	return texts
}

// notText: sieht deutsch aus, ist aber keiner – Bestätigungswörter und Vorschläge für Dateinamen.
var notText = regexp.MustCompile(`^([A-ZÄÖÜ]+|[a-z-]+\.(img|json|gz|img\.gz)|fpt-etikett-….html|journal|stand|zentrale)$`)

// Jeder Text, den fpt ausgibt, hat eine englische Fassung. Schlägt der Test fehl, zeigt er die
// fehlenden Einträge zum Einfügen in en.go (englischen Text ergänzen).
func TestAllTextsTranslated(t *testing.T) {
	texts := sourceTexts(t)
	for s, file := range nestedTexts(t) {
		if _, ok := texts[s]; !ok && !notText.MatchString(s) {
			texts[s] = file
		}
	}
	var missing []string
	for s, file := range texts {
		if _, ok := en[s]; ok {
			continue
		}
		if _, ok := en[strings.TrimSpace(s)]; ok {
			continue
		}
		if !strings.ContainsAny(s, "äöüÄÖÜß") && !germanWord.MatchString(s) && !marked[s] {
			continue // technischer bzw. sprachneutraler Text (z. B. „%s: %v“, Aufrufzeile ohne Wörter)
		}
		missing = append(missing, "\t"+strconv.Quote(s)+": \"\", // "+filepath.ToSlash(file))
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d Texte ohne englische Fassung – in internal/ui/en.go ergänzen:\n%s", len(missing), strings.Join(missing, "\n"))
	}
	// veraltete Einträge (Text kommt im Code nicht mehr vor) nur melden
	stale := 0
	for k := range en {
		if _, ok := texts[k]; !ok {
			stale++
		}
	}
	t.Logf("%d Texte im Code, %d Übersetzungen, %d davon für Teiltexte/Tabellen/Fortschritt", len(texts), len(en), stale)
}

// typische deutsche Wörter ohne Umlaut – erkennt deutsche Texte, die nur ASCII enthalten
var germanWord = regexp.MustCompile(`(?i)\b(der|die|das|und|oder|nicht|kein|keine|mit|ohne|nur|bei|fehlt|ist|wird|werden|auf|von|zum|zur|ein|eine|als|unbekannt\w*|ungültig\w*|Laufwerk\w*|Datei\w*|Ordner|Fehler\w*|Abbild\w*|Zertifikat\w*|Schlüssel\w*|beschädigt|unplausib\w*|unterstützt|Partition\w*|Gerät\w*|Quelle|Ziel|Rechner\w*|Hersteller|Modell|Seriennummer|Ausgabedatei|Standard|Ergebnis|Inventar\w*|Etikett\w*|drucken|Zentrale|Verfahren|anzeigen|Zugang|Vorschau|belegt\w*|Bereich\w*|Abbild|Sicherung\w*|Station|Kennwort\w*|Sende|Abgeschlossen|Suche|Schreibschutz\w*|Umbau|fortsetzen|gefunden|geschrieben|geplant|lesen|schreiben|kopieren|Warnung|Benutzer\w*|Kunden?|Teile?|Stand|Platte|abgebrochen|fehlen|braucht|Formatieren|Gegenprobe|Inhalt|Schritt|entfernen|Zeitplan|Webhook|Angabe|Neue[rn]?|Mapdatei|Journal|zu|leere?[rs]?|mehrere|abgeschnitten|rekonstruiert)\b`)
