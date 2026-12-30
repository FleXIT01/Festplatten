package sysrepair

import (
	"os"
	"testing"
	"time"
)

// TestRepairMounted repariert das unter FPT_REPARIEREN eingehängte Testsystem; danach wird es in einer VM gestartet.
func TestRepairMounted(t *testing.T) {
	root := os.Getenv("FPT_REPARIEREN")
	if root == "" || root == "/" {
		t.Skip("FPT_REPARIEREN nicht gesetzt")
	}
	res, err := RepairDebian(root, Options{Arch: "amd64", Now: time.Now(), Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Remains {
		t.Errorf("danach noch kaputt: %s", r)
	}
}

// TestRepairDisk repariert das Laufwerk FPT_LAUFWERK so, wie es der Live-Stick macht: suchen, einhängen, reparieren.
func TestRepairDisk(t *testing.T) {
	dev := os.Getenv("FPT_LAUFWERK")
	if dev == "" {
		t.Skip("FPT_LAUFWERK nicht gesetzt")
	}
	vs, err := Scan([]string{dev}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer vs.Close()
	cs, err := FindSystems(vs, t.TempDir())
	if err != nil || len(cs) != 1 {
		t.Fatalf("%v %v", cs, err)
	}
	m, err := Mount(cs[0], vs, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range m.Notes {
		t.Logf("Hinweis: %s", n)
	}
	res, err := RepairDebian(m.Root, Options{Arch: "amd64", Now: time.Now(), Log: t.Logf, Mounted: m})
	if err != nil {
		t.Error(err)
	} else {
		for _, r := range res.Remains {
			t.Errorf("danach noch kaputt: %s", r)
		}
		if os.Getenv("FPT_ZURUECK") != "" {
			if n, err := Undo(m.Root, res.Backup, dev); err != nil {
				t.Error(err)
			} else {
				t.Logf("%d Änderungen zurückgenommen", n)
			}
		}
	}
	if err := m.Close(); err != nil {
		t.Error(err)
	}
}
