package disk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// virtual steckt eine Image-Datei als virtuelles Laufwerk an und liefert dessen Pfad und das Abstecken.
func virtual(t *testing.T, img string, first bool) (dev string, eject func()) {
	t.Helper()
	run := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil && first { // keine Rechte oder kein Werkzeug
			t.Skipf("%s %v: %v %s", name, args, err, out)
		} else if err != nil {
			t.Fatalf("%s %v: %v %s", name, args, err, out)
		}
		first = false
		return string(out)
	}
	switch runtime.GOOS {
	case "linux":
		dev = strings.TrimSpace(run("losetup", "-f", "--show", img))
		return dev, func() { run("losetup", "-d", dev) }
	case "darwin":
		dev = strings.Fields(run("hdiutil", "attach", "-nomount", "-imagekey", "diskimage-class=CRawDiskImage", img))[0]
		return dev, func() { yank(t, dev) }
	}
	// nicht über diskpart: Dessen Dienst hält das Laufwerk nach dem Neuanstecken manchmal noch für abgesteckt
	image := func(cmd string) {
		run("powershell", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+cmd+" -ImagePath '"+img+"' | Out-Null")
	}
	before, _ := List()
	image("Mount-DiskImage -NoDriveLetter")
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		now, _ := List()
		for _, d := range now {
			if d.Virtual && findInfoIn(before, d.Path) == nil {
				return d.Path, func() { image("Dismount-DiskImage") }
			}
		}
	}
	t.Fatal("VHD nach dem Anstecken nicht in der Liste")
	return
}

// yank zieht ein virtuelles Laufwerk unter macOS ab, ohne es auszuwerfen: Auswerfen verweigert macOS, solange
// jemand das Laufwerk offen hat. Dafür endet der Prozess, der es bereitstellt.
func yank(t *testing.T, dev string) {
	t.Helper()
	info, err := exec.Command("hdiutil", "info").CombinedOutput()
	pid := ""
	for _, img := range strings.Split(string(info), "================") {
		mine, id := false, ""
		for _, l := range strings.Split(img, "\n") {
			f := strings.Fields(l)
			mine = mine || len(f) > 0 && f[0] == dev
			if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "process ID") {
				id = strings.TrimSpace(v)
			}
		}
		if mine {
			pid = id
		}
	}
	if pid == "" || pid == "0" {
		t.Fatalf("kein Prozess zu %s (%v):\n%s", dev, err, info)
	}
	if exec.Command("kill", "-9", pid).Run() != nil {
		if out, err := exec.Command("sudo", "-n", "kill", "-9", pid).CombinedOutput(); err != nil {
			t.Fatalf("kill %s: %v %s\n%s", pid, err, out, info)
		}
	}
}

// Zweimal dasselbe Abbild anstecken: Größe und Name können gleich sein, die Kennung des Ansteckens nie. Solange
// es steckt, bleibt sie gleich. Ein offener Griff merkt, dass das Laufwerk weg ist.
func TestAnsteckKennung(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // Windows: langer statt kurzer Name (RUNNER~1)
	if err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "platte.vhd")
	if runtime.GOOS == "windows" {
		s := filepath.Join(t.TempDir(), "neu.txt")
		_ = os.WriteFile(s, []byte(fmt.Sprintf("create vdisk file=\"%s\" maximum=16 type=fixed\r\n", img)), 0o600)
		if out, err := exec.Command("diskpart", "/s", s).CombinedOutput(); err != nil {
			t.Skipf("diskpart: %v %s", err, out)
		}
	} else if err := os.WriteFile(img, make([]byte, 16<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		dev, eject := virtual(t, img, i == 0)
		inf := FindInfo(dev)
		if inf == nil || inf.Instance == "" {
			eject()
			t.Fatalf("%s: keine Kennung (%+v)", dev, inf)
		}
		if seen[inf.Instance] {
			t.Errorf("neu angesteckt, aber dieselbe Kennung %s", inf.Instance)
		}
		seen[inf.Instance] = true
		t.Logf("Runde %d: %s, Kennung %s", i+1, dev, inf.Instance)
		d, err := Open(dev, OpenOptions{Raw: true})
		if err != nil {
			eject()
			t.Fatal(err)
		}
		if Lost(d) {
			t.Error("angestecktes Laufwerk gilt als abgesteckt")
		}
		if _, err := d.ReadAt(AlignedBuf(4096), 0); err != nil {
			t.Error(err)
		}
		time.Sleep(300 * time.Millisecond)
		if again := FindInfo(dev); again == nil || again.Instance != inf.Instance {
			t.Errorf("Kennung ändert sich ohne Umstecken: %+v statt %s", again, inf.Instance)
		}
		if runtime.GOOS == "linux" { // ein Loop-Gerät bleibt, solange es offen ist
			d.Close()
			eject()
			continue
		}
		eject()
		for end := time.Now().Add(5 * time.Second); !Lost(d) && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		}
		if !Lost(d) {
			_, err := d.ReadAt(AlignedBuf(4096), 0)
			t.Errorf("Abstecken nicht bemerkt (Lesen: %v, Liste: %v)", err, FindInfo(dev) != nil)
		} else {
			t.Logf("Runde %d: Abstecken am offenen Griff bemerkt", i+1)
		}
		d.Close()
		// das alte Laufwerk verschwindet erst, wenn der letzte Griff zu ist
		for end := time.Now().Add(15 * time.Second); FindInfo(dev) != nil; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s ist nach dem Abstecken noch in der Liste", dev)
			}
		}
	}
}
