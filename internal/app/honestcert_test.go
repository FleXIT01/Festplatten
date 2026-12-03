package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func certText(t *testing.T, dir string) string {
	t.Helper()
	txts, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	if len(txts) == 0 {
		t.Fatal("kein Zertifikat geschrieben")
	}
	b, _ := os.ReadFile(txts[len(txts)-1])
	return string(b)
}

// clean: Wird das verlangte Dateisystem nicht angelegt, darf weder der Exitcode 0 noch „ERFOLGREICH“
// herauskommen – Löschung und Neuanlage stehen getrennt im Zertifikat.
func TestCleanCertHonestWhenFormatFails(t *testing.T) {
	img := filepath.Join(t.TempDir(), "platte.img")
	os.WriteFile(img, make([]byte, 16<<20), 0o644)
	cdir := t.TempDir()
	code, out := runFpt(t, "clean", img, "--fs", "ntfs", "--cert-dir", cdir) // NTFS geht in Image-Dateien nicht
	if code == 0 {
		t.Fatalf("Exitcode 0, obwohl das Dateisystem fehlt:\n%s", out)
	}
	c := certText(t, cdir)
	if strings.Contains(c, "ERGEBNIS: ERFOLGREICH") {
		t.Fatalf("Zertifikat sagt ERFOLGREICH, obwohl die Neuanlage fehlschlug:\n%s", c)
	}
	if !strings.Contains(c, "Löschung") || !strings.Contains(c, "Neuanlage") {
		t.Fatalf("Löschung und Neuanlage nicht getrennt ausgewiesen:\n%s", c)
	}
}

// sanitize: Die Zertifikatsklasse folgt dem tatsächlich ausgeführten Verfahren – TRIM ist kein „Purge“.
func TestSanitizeCertClassFollowsMethod(t *testing.T) {
	cdir := t.TempDir()
	code, out := runFpt(t, "sanitize", "sim:nvme:tr1", "--method", "trim", "--cert-dir", cdir)
	c := certText(t, cdir)
	if strings.Contains(c, "Purge") {
		t.Fatalf("TRIM als Purge zertifiziert (Exit %d):\n%s\n%s", code, c, out)
	}
	if strings.Contains(c, "ERGEBNIS: ERFOLGREICH") {
		t.Fatalf("TRIM als erfolgreiche Löschung zertifiziert:\n%s", c)
	}
}
