package vdisk

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Eine Snapshot-Kette, deren Basis in einem anderen Ordner liegt, lässt sich mit --basis
// (SetBases) öffnen – auch zweistufig. Ohne Angabe bleibt es bei der klaren Fehlermeldung.
func TestExplicitBaseOutsideImageDir(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img fehlt")
	}
	defer SetBases(nil)
	root := t.TempDir()
	dA, dB, dC := filepath.Join(root, "basis"), filepath.Join(root, "mitte"), filepath.Join(root, "snap")
	for _, d := range []string{dA, dB, dC} {
		os.Mkdir(d, 0o755)
	}
	raw := filepath.Join(root, "inhalt.raw")
	data := bytes.Repeat([]byte("FPT-BASIS-"), 1<<17/10+1)[:1<<17]
	os.WriteFile(raw, data, 0o644)
	base := filepath.Join(dA, "basis.qcow2")
	mid := filepath.Join(dB, "mitte.qcow2")
	snap := filepath.Join(dC, "snap.qcow2")
	run := func(args ...string) {
		if out, err := exec.Command("qemu-img", args...).CombinedOutput(); err != nil {
			t.Fatalf("qemu-img %v: %v\n%s", args, err, out)
		}
	}
	run("convert", "-f", "raw", "-O", "qcow2", raw, base)
	run("create", "-f", "qcow2", "-F", "qcow2", "-b", base, mid)
	run("create", "-f", "qcow2", "-F", "qcow2", "-b", mid, snap)

	// ohne Angabe: Basis liegt woanders → Fehler mit Hinweis auf --basis
	if d, _, err := Open(snap); err == nil {
		d.Close()
		t.Fatal("Basis außerhalb des Ordners ohne --basis geöffnet")
	} else if !strings.Contains(err.Error(), "--basis") {
		t.Fatalf("Fehlermeldung ohne Hinweis auf --basis: %v", err)
	}

	// beide Stufen ausdrücklich angegeben (Zuordnung über den Dateinamen im Header)
	if err := SetBases([]string{base, mid}); err != nil {
		t.Fatal(err)
	}
	d, ok, err := Open(snap)
	if err != nil || !ok {
		t.Fatalf("mit --basis: %v", err)
	}
	got := make([]byte, len(data))
	if _, err := d.ReadAt(got, 0); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("Inhalt der Basis kommt nicht durch die Kette")
	}

	// einstufig mit nur einer Angabe, auch wenn der Name im Header nicht passt (umbenannt)
	renamed := filepath.Join(dA, "umbenannt.qcow2")
	os.Rename(base, renamed)
	if err := SetBases([]string{renamed}); err != nil {
		t.Fatal(err)
	}
	if d, _, err := Open(mid); err != nil {
		t.Fatalf("einzige Basis (umbenannt): %v", err)
	} else {
		d.Close()
	}

	// Gerätedateien sind als Basis nicht erlaubt; die Basis ist nie das Image selbst
	if _, err := os.Stat("/dev/null"); err == nil {
		if err := SetBases([]string{"/dev/null"}); err == nil {
			t.Fatal("Gerätedatei als Basis angenommen")
		}
	}
	SetBases([]string{mid})
	if b := explicitBase(mid, []string{"x"}); b != "" {
		t.Fatalf("Image als eigene Basis gewählt: %s", b)
	}
}
