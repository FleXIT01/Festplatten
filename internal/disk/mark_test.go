package disk

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Ohne Änderung muss die Kennung gleich bleiben – sonst läse die Oberfläche alle 2 Sekunden neu ein.
func TestMarkBleibtGleich(t *testing.T) {
	a := Mark()
	if a == "" {
		t.Skip("keine Laufwerke sichtbar")
	}
	// Andere Tests hängen gleichzeitig Abbilder ein: Es genügt eine ruhige Viertelsekunde.
	ruhig := 0
	for i := 0; i < 60 && ruhig < 5; i++ {
		time.Sleep(50 * time.Millisecond)
		if b := Mark(); b == a {
			ruhig++
		} else {
			a, ruhig = b, 0
		}
	}
	if ruhig < 5 {
		t.Fatalf("Kennung ändert sich dauernd, zuletzt:\n%s", a)
	}
	start := time.Now()
	Mark()
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("Kennung dauert %v – zu langsam für eine Abfrage alle 2 Sekunden", d)
	}
}

// Echtes An- und Abstecken: unter Linux ein Loop-Gerät (als root), unter macOS ein eingehängtes Abbild.
func TestMarkErkenntAnUndAbstecken(t *testing.T) {
	img := t.TempDir() + "/platte.img"
	if err := os.WriteFile(img, make([]byte, 8<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	var attach, detach []string
	switch runtime.GOOS {
	case "linux":
		attach, detach = []string{"losetup", "-f", "--show", img}, []string{"losetup", "-d"}
	case "darwin":
		attach, detach = []string{"hdiutil", "attach", "-nomount", "-imagekey", "diskimage-class=CRawDiskImage", img}, []string{"hdiutil", "detach"}
	default:
		t.Skip("kein virtuelles Laufwerk ohne Verwaltungsrechte")
	}
	vorher := Mark()
	out, err := exec.Command(attach[0], attach[1:]...).Output()
	if err != nil {
		t.Skipf("%v: %v", attach, err)
	}
	dev := strings.Fields(string(out))[0]
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Errorf("%s nicht erkannt", what)
	}
	name := dev[strings.LastIndex(dev, "/")+1:]
	waitFor("Anstecken", func() bool { m := Mark(); return m != vorher && strings.Contains(m, name) })
	drin := false
	l, err := List()
	if err == nil {
		for _, d := range l {
			drin = drin || d.Path == dev && d.Virtual
		}
	}
	if !drin {
		t.Errorf("%s fehlt in der Laufwerksliste (%v): %+v", dev, err, l)
	}
	mit := Mark()
	if out, err := exec.Command(detach[0], append(detach[1:], dev)...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	waitFor("Abstecken", func() bool { return Mark() != mit })
}
