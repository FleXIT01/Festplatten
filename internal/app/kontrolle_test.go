package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

func fatImg(t *testing.T, size, off int64) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fat.img")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	f.Close()
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := fsx.FormatFAT32(d, off, size-off, 512, "TEST", 0); err != nil {
		t.Fatal(err)
	}
	return p
}

// Ein offenes Laufwerk darf nicht bis zu einer Minute lang nach VeraCrypt abgesucht werden.
func TestUnlockOffenesLaufwerkSofort(t *testing.T) {
	t.Setenv("FPT_KEY", "Sehr-Geheim-1")
	p := fatImg(t, 64<<20, 0)
	t0 := time.Now()
	err := cmdUnlock([]string{p})
	if err == nil || !strings.Contains(err.Error(), "ist nicht verschlüsselt") {
		t.Fatalf("Meldung: %v", err)
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("dauerte %s", d)
	}
}

// Die Sicherung der alten Tabelle ist der einzige Weg zurück: zwei in derselben Sekunde dürfen sich nicht ersetzen.
func TestTabellensicherungNieUeberschreiben(t *testing.T) {
	p := fatImg(t, 64<<20, 0)
	t.Chdir(t.TempDir())
	d, err := disk.Open(p, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		n, err := saveTableBefore(d)
		if err != nil {
			t.Fatal(err)
		}
		if seen[n] {
			t.Fatalf("%s wurde überschrieben", n)
		}
		seen[n] = true
	}
}

// Ohne gelungene Sicherung wird keine Tabelle geschrieben.
func TestScanSchreibtNichtOhneSicherung(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root darf auch in schreibgeschützte Ordner schreiben")
	}
	p := fatImg(t, 64<<20, 1<<20)
	before, _ := os.ReadFile(p)
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if code := Run([]string{"--yes", "part", "scan", p, "--write", "gpt"}); code == 0 {
		t.Error("ohne Sicherung darf es nicht weitergehen")
	}
	if after, _ := os.ReadFile(p); !bytes.Equal(before, after) {
		t.Error("das Abbild wurde verändert")
	}
}

// Ein Dateisystem ohne Partitionen beginnt dort, wo die Tabelle stünde: Es darf nicht überschrieben werden.
func TestScanSchreibtNichtUeberDateisystem(t *testing.T) {
	p := fatImg(t, 64<<20, 0)
	before, _ := os.ReadFile(p)
	t.Chdir(t.TempDir())
	for _, kind := range []string{"gpt", "mbr"} {
		if code := Run([]string{"--yes", "part", "scan", p, "--write", kind}); code == 0 {
			t.Errorf("%s: geschrieben", kind)
		}
		if after, _ := os.ReadFile(p); !bytes.Equal(before, after) {
			t.Errorf("%s: das Abbild wurde verändert", kind)
		}
	}
}

// Ein Tippfehler im Pfad fällt vor der Bestätigung auf, und es entsteht keine neue Datei.
func TestWipeFehlendeDatei(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gibtsnicht.img")
	if code := Run([]string{"--yes", "wipe", p, "--method", "zero"}); code == 0 {
		t.Error("Löschen einer fehlenden Datei gilt als Erfolg")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("Datei entstanden: %v", err)
	}
}

// Eine unvollständige Rettung darf nie als Erfolg enden.
func TestRettungUnvollstaendigIstFehler(t *testing.T) {
	voll := &os.PathError{Op: "write", Path: "x", Err: disk.ErrFull}
	for _, c := range []struct {
		name string
		u    undeleteJob
		want bool
	}{
		{"alles gerettet", undeleteJob{recovered: 3}, false},
		{"nichts gefunden", undeleteJob{}, false},
		{"gelöschte Datei unlesbar", undeleteJob{recovered: 3, failed: 1}, false},
		{"keine einzige gelöschte Datei", undeleteJob{failed: 2}, true},
		{"vorhandene Datei fehlt", undeleteJob{recovered: 3, failed: 1, existing: true}, true},
		{"Ziel voll", undeleteJob{recovered: 3, failed: 1, full: voll}, true},
	} {
		if err := c.u.incomplete(); (err != nil) != c.want {
			t.Errorf("%s: %v", c.name, err)
		} else if c.u.full != nil && !disk.SaysFull(err) {
			t.Errorf("%s: der Hinweis auf das volle Laufwerk fehlt: %v", c.name, err)
		}
	}
}

// Lässt sich das Ergebnis nicht speichern, muss die Reparatur das melden statt die Datei still zu überspringen.
func TestRepairMeldetSchreibfehler(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "a.png")
	if err := os.WriteFile(src, []byte("\x89PNG\r\n\x1a\nabgeschnitten"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(out, "a.png", "belegt"), 0o755); err != nil { // Ziel lässt sich nicht ersetzen
		t.Fatal(err)
	}
	if err := cmdRepair([]string{src, "--out", out}); err == nil || !strings.Contains(err.Error(), "Nicht bearbeitbare Dateien: 1") {
		t.Fatalf("Schreibfehler nicht gemeldet: %v", err)
	}
}
