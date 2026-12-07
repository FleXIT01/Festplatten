package app

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt datamap: Abbild aus Nullen, Text und Zufall – Anteile, Bereiche, HTML, CSV, JSON.
func TestDatamapCommand(t *testing.T) {
	dir := t.TempDir()
	img := make([]byte, 0, 3<<20)
	img = append(img, make([]byte, 1<<20)...)
	img = append(img, bytes.Repeat([]byte("Rechnung Nr. 4711 – Betrag dankend erhalten.\n"), (1<<20)/46+1)[:1<<20]...)
	rnd := make([]byte, 1<<20)
	rand.Read(rnd)
	img = append(img, rnd...)
	src := filepath.Join(dir, "karte.img")
	os.WriteFile(src, img, 0o644)
	html, csv := filepath.Join(dir, "k.html"), filepath.Join(dir, "k.csv")
	o := mustOK(t, "datamap", src, "--html", html, "--csv", csv)
	for _, s := range []string{"Nullen", "Text", "zufällig/verschlüsselt", "33.3 %"} {
		if !strings.Contains(o, s) {
			t.Errorf("Ausgabe ohne %q:\n%s", s, o)
		}
	}
	c, _ := os.ReadFile(csv)
	if want := "von;bis;bytes;art\n0;1048576;1048576;zero\n1048576;2097152;1048576;text\n2097152;3145728;1048576;random\n"; string(c) != want {
		t.Errorf("CSV:\n%s", c)
	}
	if h, _ := os.ReadFile(html); !bytes.Contains(h, []byte("data:image/png;base64,")) {
		t.Error("HTML ohne Karte")
	}
	var j struct {
		Bytes  map[string]int64 `json:"bytes"`
		Blocks int64            `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(mustOK(t, "datamap", src, "--json")), &j); err != nil || j.Blocks != 48 || j.Bytes["random"] != 1<<20 {
		t.Fatalf("JSON %+v %v", j, err)
	}
}
