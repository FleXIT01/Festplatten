package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// Pfade aus einem manipulierten Dateisystem dürfen den Ausgabeordner nie verlassen.
func TestSafeJoinStaysInside(t *testing.T) {
	base := filepath.Join(t.TempDir(), "ausgabe")
	hostile := []string{
		"/../../etc/passwd", "../../../x", "a/../../../b", `..\..\windows\system32\x.dll`,
		`C:\Windows\x`, "/abs/../../..", "....//....//x", ".. /x", "...", "a/./../.././../c",
		"\x00/../x", "//server/share/x", `\\?\C:\x`, "",
	}
	for _, p := range hostile {
		dst, err := safeJoin(base, p)
		if err != nil {
			continue // abgelehnt ist ebenfalls sicher
		}
		r, _ := filepath.Rel(base, dst)
		if r == ".." || strings.HasPrefix(r, "..") || filepath.IsAbs(r) || !strings.HasPrefix(dst, base+string(filepath.Separator)) {
			t.Errorf("%q → %q liegt außerhalb von %q", p, dst, base)
		}
	}
	// normale Pfade bleiben lesbar erhalten
	got, err := safeJoin(base, "/Users/Anna/Bilder/Urlaub 2024/IMG_0001.JPG")
	if err != nil || got != filepath.Join(base, "Users", "Anna", "Bilder", "Urlaub 2024", "IMG_0001.JPG") {
		t.Fatalf("normaler Pfad verändert: %q %v", got, err)
	}
	if got, _ := safeJoin(base, "dir/CON.txt"); filepath.Base(got) != "_CON.txt" {
		t.Errorf("Windows-Gerätename nicht entschärft: %q", got)
	}
}

// Nachweis des Befunds: so wurde der Zielpfad bis 2.7.1 gebildet – „..“ verließ den Ausgabeordner.
func TestOldRecoverJoinEscaped(t *testing.T) {
	base := filepath.Join(t.TempDir(), "ausgabe")
	old := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(cleanPath("/../../evil"), "/")))
	if strings.HasPrefix(old, base+string(filepath.Separator)) {
		t.Fatalf("alter Weg wäre sicher gewesen: %q", old)
	}
}
