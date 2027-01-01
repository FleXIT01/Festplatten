package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// „Gesichert“ darf fpt nur sagen, wenn nichts mehr aussteht, auch nicht aus einem früheren Auftrag.
func TestStickQueue(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Live-System ist Linux")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("FPT_LIVE", "1")
	old := stickTold
	defer func() { stickTold, stickQueue = old, nil }()
	a, b := filepath.Join(tmp, "a.json"), filepath.Join(tmp, "b.json")
	for _, f := range []string{a, b} {
		if err := os.WriteFile(f, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if stickSaved() {
		t.Error("ohne jede Sicherung „gesichert“")
	}
	if err := os.WriteFile(filepath.Join(tmp, ".fpt-stick-ok"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !stickSaved() {
		t.Error("nach einer Sicherung nicht „gesichert“")
	}
	keepOnStick(stickReports, a)
	if stickSaved() {
		t.Error("vorgemerkt, aber „gesichert“")
	}
	flushToStick(false) // kein Stick da
	if stickSaved() || len(stickQueue) != 0 {
		t.Error("Fehlschlag gilt als gesichert")
	}
	q := readQueue(stickOpen(), [][2]string{{stickReports, a}, {stickCerts, b}})
	if len(q) != 2 || q[0][1] != a || q[1][1] != b {
		t.Errorf("Warteschlange %v", q)
	}
	dest := filepath.Join(tmp, "ziel", "ordner")
	if err := copyChecked(a, dest); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "a.json")); string(got) != a {
		t.Errorf("Kopie %q", got)
	}
}
