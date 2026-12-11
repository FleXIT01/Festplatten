package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestNoPlain64BitAtomics verhindert den 32-Bit-Absturz „unaligned 64-bit atomic operation“:
// Die Funktionen atomic.AddInt64 usw. (mit Zeiger auf ein Feld) stürzen auf 386/ARMv7 ab, sobald ein neues Feld davor die
// 8-Byte-Ausrichtung verschiebt. atomic.Int64/Uint64 sind immer richtig ausgerichtet.
func TestNoPlain64BitAtomics(t *testing.T) {
	re := regexp.MustCompile(`atomic\.(Add|Load|Store|Swap|CompareAndSwap)(Int64|Uint64)\(`)
	root := filepath.Join("..", "..")
	var bad []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "tmp", "dist", "Programm", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if re.MatchString(line) {
				bad = append(bad, p+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Fatalf("64-Bit-Atomics als Funktion (auf 32-Bit absturzgefährdet) – bitte atomic.Int64/Uint64 verwenden:\n%s", strings.Join(bad, "\n"))
	}
}
