package app

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/part"
)

// Ziel etwas kleiner als die Quelle (z. B. 500 GB statt 512 GB): Alle Partitionen passen darauf –
// geklont wird bis zum Ende des Ziels, die GPT-Sicherungskopie kommt ans neue Ende.
func TestKlonAufKleinerenDatentraeger(t *testing.T) {
	mk := func(name, size string) (string, []byte) {
		img := filepath.Join(t.TempDir(), name)
		b := make([]byte, 80<<20) // Quelle 80 MB, das simulierte Ziel hat 64 MB
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(img, b, 0o644); err != nil {
			t.Fatal(err)
		}
		mustOK(t, "part", "create-table", img, "gpt")
		mustOK(t, "part", "add", img, "--size", size, "--format", "fat32", "--label", "DATEN")
		b, _ = os.ReadFile(img)
		return img, b
	}
	img, src := mk("passt.img", "40M")
	out := mustOK(t, "clone", img, "sim:ata:klein1", "--verify")
	for _, w := range []string{"kleiner als die Quelle", "Geklont", "Verifikation erfolgreich"} {
		if !strings.Contains(out, w) {
			t.Fatalf("%q fehlt:\n%s", w, out)
		}
	}
	d, _ := openSim("sim:ata:klein1")
	tb, err := part.Read(d)
	if err != nil || tb.Kind != "gpt" || !tb.PrimaryOK || !tb.BackupOK || len(tb.Partitions) != 1 {
		t.Fatalf("Partitionstabelle auf dem Ziel: %v %+v", err, tb)
	}
	p := tb.Partitions[0]
	a, e := int64(p.StartLBA)*512, (int64(p.EndLBA)+1)*512
	got := make([]byte, e-a)
	if _, err := d.ReadAt(got, a); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src[a:e]) {
		t.Fatal("Partition nicht 1:1 geklont")
	}
	if tb.LastUsable*512 > uint64(d.Size()) {
		t.Fatalf("GPT reicht über das Ende des Ziels: %d", tb.LastUsable)
	}

	// passt nicht: verständlicher Hinweis, das Ziel bleibt unverändert
	img2, _ := mk("zugross.img", "70M")
	before := simContent(t, "sim:ata:klein2")
	code, out := runFpt(t, "clone", img2, "sim:ata:klein2")
	if code == 0 || !strings.Contains(out, "letzte Partition der Quelle endet bei") || !strings.Contains(out, "verkleinern") {
		t.Fatalf("erwartet Hinweis aufs Verkleinern (Exit %d):\n%s", code, out)
	}
	if !bytes.Equal(before, simContent(t, "sim:ata:klein2")) {
		t.Fatal("Ziel verändert, obwohl nicht geklont wurde")
	}
}
