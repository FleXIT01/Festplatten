package vdisk

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestCreateE01ReadErrors(t *testing.T) {
	d := testutil.NewMemDisk(4 << 20)
	d.BadRead = map[int64]bool{100: true, 101: true, 5000: true}
	out := filepath.Join(t.TempDir(), "defekt.E01")
	if _, err := CreateE01(d, out, E01Options{Level: 1}); err == nil {
		t.Fatal("Lesefehler ohne SkipErrors nicht gemeldet")
	}
	res, err := CreateE01(d, out, E01Options{Level: 1, SkipErrors: true, Meta: E01Meta{Case: "X"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ReadErrors) != 2 || res.ReadErrors[0] != (E01Range{100, 2}) || res.ReadErrors[1] != (E01Range{5000, 1}) {
		t.Fatalf("Fehlerbereiche %v", res.ReadErrors)
	}
	if p, err := exec.LookPath("ewfinfo"); err == nil {
		o, _ := exec.Command(p, out).CombinedOutput()
		t.Logf("ewfinfo:\n%s", o)
		if !strings.Contains(string(o), "100") || !strings.Contains(string(o), "5000") {
			t.Errorf("ewfinfo zeigt die Lesefehler nicht")
		}
	}
	if p, err := exec.LookPath("ewfverify"); err == nil {
		if o, err := exec.Command(p, "-q", out).CombinedOutput(); err != nil || !strings.Contains(string(o), "SUCCESS") {
			t.Fatalf("ewfverify: %v\n%s", err, o)
		}
	}
}
