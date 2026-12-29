package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/cert"
)

// blockedDir: ein „Ordner“, in dem sich nichts speichern lässt – der Pfad führt durch eine Datei. Geht auch als root.
func blockedDir(t *testing.T) string {
	f := filepath.Join(t.TempDir(), "datei")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(f, "zertifikate")
}

// Lässt sich das Zertifikat nicht speichern, darf gar nicht erst gelöscht werden.
func TestNoEraseWithoutCertFolder(t *testing.T) {
	for _, c := range [][]string{
		{"wipe", "", "--method", "zero"},
		{"clean", "", "--keep-table"},
		{"shred", ""},
	} {
		t.Run(c[0], func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "ziel.img")
			want := strings.Repeat("wichtig ", 1<<17)
			if err := os.WriteFile(p, []byte(want), 0o600); err != nil {
				t.Fatal(err)
			}
			args := append([]string{}, c...)
			args[1] = p
			code, out := runFpt(t, append(args, "--yes", "--cert-dir", blockedDir(t))...)
			if code == 0 || !strings.Contains(out, "Nichts gelöscht") {
				t.Errorf("Code %d, Ausgabe:\n%s", code, out)
			}
			if got, err := os.ReadFile(p); err != nil || string(got) != want {
				t.Errorf("Ziel verändert (%v)", err)
			}
		})
	}
}

// Geht das Zertifikat erst nach dem Löschen verloren, ist das ein Fehler – mit dem Hinweis, dass gelöscht ist.
func TestWipeReportsLostCert(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ziel.img")
	if err := os.WriteFile(p, make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	j, paths, err := parseWipe([]string{p, "--method", "zero", "--cert-dir", blockedDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	targets, err := j.preview(paths)
	if err != nil {
		t.Fatal(err)
	}
	r := j.wipeAll(targets)
	if r[0].ok || !strings.Contains(r[0].msg, "erledigt") {
		t.Errorf("ohne Zertifikat: ok=%v %q", r[0].ok, r[0].msg)
	}
	if err := writeCert(certMeta{dir: blockedDir(t)}, cert.NewPayload("test", "t", "0")); err == nil {
		t.Error("writeCert meldet keinen Fehler")
	}
}
