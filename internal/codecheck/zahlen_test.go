package codecheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// int(Uint32(…)) wird auf 32-Bit-Systemen negativ oder läuft beim Weiterrechnen über. Dafür gibt es num.Len.
func TestZahlenAusFremdenDaten(t *testing.T) {
	set := token.NewFileSet()
	gelesen := 0
	err := filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && len(d.Name()) > 2 {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(set, p, nil, 0)
		if err != nil {
			return err
		}
		gelesen++
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && len(c.Args) == 1 && aufruf(c) == "int" {
				if in, ok := c.Args[0].(*ast.CallExpr); ok {
					switch aufruf(in) {
					case "Uint32", "le32", "be32":
						t.Errorf("%s: num.Len statt int verwenden", set.Position(c.Pos()))
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if gelesen < 300 {
		t.Fatalf("nur %d Dateien gelesen", gelesen)
	}
}

// aufruf liefert den Namen der aufgerufenen Funktion ohne Paket.
func aufruf(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}
