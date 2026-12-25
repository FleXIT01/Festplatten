package backup

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Nach einem Absturz geht die nächste Sicherung am selben Rechner sofort. Lebt der Prozess noch, oder ist das nicht
// feststellbar (anderer Rechner am gemeinsamen NAS, anderer Container), bleibt der Ordner gesperrt.
func TestLockOfCrashedProcess(t *testing.T) {
	boot := bootID()
	if boot == "" {
		t.Fatal("dieser Rechner lässt sich nicht erkennen")
	}
	c := exec.Command(os.Args[0], "-test.run=^$")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	dead := c.Process.Pid
	host, _ := os.Hostname()
	for _, k := range []struct {
		name string
		info lockInfo
		free bool
	}{
		{"abgestürzt", lockInfo{Host: host, Boot: boot, PID: dead}, true},
		{"läuft noch", lockInfo{Host: host, Boot: boot, PID: os.Getppid()}, false},
		{"anderer Rechner", lockInfo{Host: host + "x", Boot: boot, PID: dead}, false},
		{"gleicher Name, anderer Rechner", lockInfo{Host: host, Boot: boot + "x", PID: dead}, false},
		{"ältere Fassung", lockInfo{Host: host, PID: dead}, false},
	} {
		dir := t.TempDir()
		r, err := Init(dir, "", 64<<10)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(k.info)
		p := filepath.Join(dir, "sperre")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		un, err := r.Lock("test")
		if (err == nil) != k.free {
			t.Errorf("%s: frei=%t, erwartet %t (%v)", k.name, err == nil, k.free, err)
		}
		if err == nil {
			un()
		}
		if l, _ := filepath.Glob(p + "*"); (len(l) == 0) != k.free {
			t.Errorf("%s: danach liegt dort %v", k.name, l)
		}
	}
}

// Hat ein anderer Lauf die verwaiste Sperre schon ersetzt, bleibt dessen Sperre liegen.
func TestRemoveStaleKeepsNewLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sperre")
	if err := os.WriteFile(p, []byte("neu"), 0o644); err != nil {
		t.Fatal(err)
	}
	removeStale(p, []byte("alt"))
	if b, _ := os.ReadFile(p); string(b) != "neu" {
		t.Fatalf("fremde Sperre entfernt: %q", b)
	}
	removeStale(p, []byte("neu"))
	if l, _ := filepath.Glob(p + "*"); len(l) != 0 {
		t.Fatalf("übrig: %v", l)
	}
}
