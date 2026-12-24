// Package codecheck prüft den Quellcode von fpt selbst: Neue Funktionen sollen kurz bleiben, alte nicht wachsen.
package codecheck

import (
	"bufio"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// maxZeilen ist die Obergrenze für neue Funktionen. Ältere, längere stehen mit ihrer Länge in laenge.txt.
const maxZeilen = 100

const listenDatei = "laenge.txt"

var update = flag.Bool("update", false, "laenge.txt neu schreiben (nur kleinere Werte und verschwundene Einträge)")

// funktionen liefert die Länge jeder Funktion über maxZeilen, Schlüssel "pfad/datei.go Name" bzw. "… Typ.Name".
func funktionen(t *testing.T, wurzel string) map[string]int {
	t.Helper()
	lang := map[string]int{}
	set := token.NewFileSet()
	for _, ordner := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(wurzel, ordner), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(set, p, nil, 0)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(wurzel, p)
			if err != nil {
				return err
			}
			for _, dk := range f.Decls {
				fn, ok := dk.(*ast.FuncDecl)
				if !ok {
					continue
				}
				if n := set.Position(fn.End()).Line - set.Position(fn.Pos()).Line + 1; n > maxZeilen {
					lang[filepath.ToSlash(rel)+" "+name(fn)] = n
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return lang
}

func name(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	typ := fn.Recv.List[0].Type
	if s, ok := typ.(*ast.StarExpr); ok {
		typ = s.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return "?." + fn.Name.Name
}

func liste(t *testing.T) map[string]int {
	t.Helper()
	f, err := os.Open(listenDatei)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		z := strings.TrimSpace(sc.Text())
		if z == "" || strings.HasPrefix(z, "#") {
			continue
		}
		var n int
		var datei, fn string
		if _, err := fmt.Sscan(z, &n, &datei, &fn); err != nil {
			t.Fatalf("%s: Zeile %q: %v", listenDatei, z, err)
		}
		m[datei+" "+fn] = n
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestFunktionslaenge lässt keine neue Funktion über maxZeilen zu und keine der alten länger werden.
func TestFunktionslaenge(t *testing.T) {
	ist, soll := funktionen(t, filepath.Join("..", "..")), liste(t)
	if len(ist) == 0 && len(soll) > 0 {
		t.Fatal("keine Funktionen gefunden – stimmt der Pfad?")
	}
	if *update {
		schreibe(t, ist, soll)
		soll = liste(t)
	}
	for k, n := range ist {
		alt, ok := soll[k]
		switch {
		case !ok:
			t.Errorf("%s hat %d Zeilen, erlaubt sind %d – bitte aufteilen", k, n, maxZeilen)
		case n > alt:
			t.Errorf("%s ist von %d auf %d Zeilen gewachsen – bitte aufteilen", k, alt, n)
		}
	}
	for k := range soll {
		if _, ok := ist[k]; !ok {
			t.Errorf("%s ist nicht mehr zu lang – aus der Liste nehmen: go test ./internal/codecheck -update", k)
		}
	}
}

// schreibe übernimmt nur Verbesserungen: Neue oder gewachsene Funktionen meldet der Test weiterhin.
func schreibe(t *testing.T, ist, soll map[string]int) {
	t.Helper()
	var k []string
	for s, alt := range soll {
		if n, ok := ist[s]; ok {
			if n < alt {
				soll[s] = n
			}
			k = append(k, s)
		}
	}
	sort.Slice(k, func(i, j int) bool {
		if soll[k[i]] != soll[k[j]] {
			return soll[k[i]] > soll[k[j]]
		}
		return k[i] < k[j]
	})
	var b strings.Builder
	fmt.Fprintf(&b, "# Funktionen über %d Zeilen aus der Zeit vor 2.14. Die Liste darf nur kürzer werden.\n", maxZeilen)
	b.WriteString("# Nach dem Aufteilen: go test ./internal/codecheck -update\n")
	for _, s := range k {
		fmt.Fprintf(&b, "%d %s\n", soll[s], s)
	}
	if err := os.WriteFile(listenDatei, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
