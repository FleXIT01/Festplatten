package fall

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newCase(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "akte")
	if err := Create(dir, Case{ID: "AZ 4711/26", Title: "Datenrettung Laptop", Examiner: "A. Muster"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Beweismittel B-01 übernommen", "E01 erstellt", "Bericht"} {
		if err := Append(dir, "notiz", s, map[string]string{"x": s}); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func mustProblems(t *testing.T, dir, want string) {
	t.Helper()
	r, err := Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK() || !strings.Contains(strings.Join(r.Problems, "|"), want) {
		t.Fatalf("erwartet Befund %q, bekam %v", want, r.Problems)
	}
}

func lines(t *testing.T, dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, logFile))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func writeLines(dir string, l []string) {
	os.WriteFile(filepath.Join(dir, logFile), []byte(strings.Join(l, "\n")+"\n"), 0o644)
}

func TestIntact(t *testing.T) {
	dir := newCase(t)
	r, err := Verify(dir)
	if err != nil || !r.OK() || len(r.Entries) != 4 {
		t.Fatalf("%v %v %d", err, r.Problems, len(r.Entries))
	}
	if Create(dir, Case{ID: "X"}) == nil {
		t.Fatal("zweite Akte im selben Ordner erlaubt")
	}
}

func TestTamperText(t *testing.T) {
	dir := newCase(t)
	l := lines(t, dir)
	l[2] = strings.Replace(l[2], "E01 erstellt", "E01 erstelt", 1)
	writeLines(dir, l)
	mustProblems(t, dir, "Inhalt nachträglich verändert")
}

func TestTamperDelete(t *testing.T) {
	dir := newCase(t)
	l := lines(t, dir)
	writeLines(dir, append(l[:1], l[2:]...))
	mustProblems(t, dir, "Verkettung unterbrochen")
}

func TestTamperSwap(t *testing.T) {
	dir := newCase(t)
	l := lines(t, dir)
	l[1], l[2] = l[2], l[1]
	writeLines(dir, l)
	mustProblems(t, dir, "Nummer")
}

func TestTamperCaseFile(t *testing.T) {
	dir := newCase(t)
	b, _ := os.ReadFile(filepath.Join(dir, caseFile))
	os.WriteFile(filepath.Join(dir, caseFile), []byte(strings.Replace(string(b), "A. Muster", "B. Muster", 1)), 0o644)
	mustProblems(t, dir, "fall.json")
}

func TestSeal(t *testing.T) {
	dir := newCase(t)
	_, key, _ := ed25519.GenerateKey(nil)
	if _, err := Close(dir, key); err != nil {
		t.Fatal(err)
	}
	r, _ := Verify(dir)
	if !r.OK() || !r.Sealed || !r.SealOK {
		t.Fatalf("abgeschlossene Akte nicht unversehrt: %v", r.Problems)
	}
	if Append(dir, "notiz", "nachträglich", nil) == nil {
		t.Fatal("Eintrag nach Abschluss möglich")
	}
	// Eintrag nach Abschluss von Hand anhängen (korrekt verkettet) → muss auffallen
	os.Chmod(filepath.Join(dir, sealFile), 0o644)
	b, _ := os.ReadFile(filepath.Join(dir, sealFile))
	os.Remove(filepath.Join(dir, sealFile))
	Append(dir, "notiz", "untergeschoben", nil)
	os.WriteFile(filepath.Join(dir, sealFile), b, 0o444)
	mustProblems(t, dir, "nach dem Abschluss")
	if html := RenderHTML(r); !strings.Contains(html, "AZ 4711/26") || !strings.Contains(html, "UNVERSEHRT") {
		t.Fatal("Bericht unvollständig")
	}
}
