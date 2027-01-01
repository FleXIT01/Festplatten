package app

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// liveISO baut eine kleine, echte ISO9660-Datei wie fpt-live.iso (Datenträgername FPT_LIVE,
// boot/fpt-live.id). Gleicher seed → gleicher Inhalt; mutate verändert ein Stück in der Mitte.
func liveISO(t *testing.T, version string, mutate bool) []byte {
	t.Helper()
	testutil.Need(t, "xorriso")
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	os.MkdirAll(filepath.Join(root, "boot"), 0o755)
	id := "fpt-live\n"
	if version != "" {
		id += "version=" + version + "\n"
	}
	os.WriteFile(filepath.Join(root, "boot", "fpt-live.id"), []byte(id), 0o644)
	big := make([]byte, 6<<20)
	rand.New(rand.NewSource(42)).Read(big)
	if mutate {
		copy(big[3<<20:], bytes.Repeat([]byte("NEU!"), 1024))
	}
	os.WriteFile(filepath.Join(root, "boot", "initrd.gz"), big, 0o644)
	out := filepath.Join(dir, "x.iso")
	if b, err := exec.Command("xorriso", "-as", "mkisofs", "-quiet", "-V", "FPT_LIVE", "-o", out, root).CombinedOutput(); err != nil {
		t.Fatalf("xorriso: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLiveMediumVersion(t *testing.T) {
	for _, v := range []string{"2.7.2", ""} {
		ok, got := liveMediumVersion(bytes.NewReader(liveISO(t, v, false)))
		if !ok || got != v {
			t.Errorf("Version %q: erkannt=%v, gelesen %q", v, ok, got)
		}
	}
	if ok, _ := liveMediumVersion(bytes.NewReader(make([]byte, 64<<10))); ok {
		t.Error("leerer Datenträger als fpt-Live-Medium erkannt")
	}
}

// TestLiveMediumArch: Der Stick für ARM wird erkannt, aber nie mit dem für PCs verwechselt.
func TestLiveMediumArch(t *testing.T) {
	for name, want := range map[string]string{"FPT_LIVE": "amd64", "FPT_ARM64": "arm64", "UBUNTU": "", "XFPT_ARM64": ""} {
		b := make([]byte, 20*2048)
		copy(b[16*2048+1:], "CD001")
		copy(b[16*2048+40:], name+strings.Repeat(" ", 32-len(name)))
		if got := liveMediumArch(bytes.NewReader(b)); got != want {
			t.Errorf("%s: %q statt %q", name, got, want)
		}
	}
	if liveISOName("arm64") == liveISOName("amd64") {
		t.Error("gleicher Name für beide")
	}
}

var changedRe = regexp.MustCompile(`(\S+ \S+) von (\S+ \S+) geändert`)

// Stick mit alter Version: Nur die Unterschiede werden geschrieben, alles hinter dem ISO-Bereich
// bleibt erhalten, danach ist der Stick bitgleich mit der neuen ISO. Zweiter Lauf: nichts zu tun.
func TestUSBUpdateWritesOnlyChanges(t *testing.T) {
	oldISO, newISO := liveISO(t, "2.7.1", false), liveISO(t, "2.7.2", true)
	rel := &fakeRelease{files: map[string][]byte{"fpt-live.iso": newISO}}
	rel.serve(t)
	tail := bytes.Repeat([]byte{0xAB}, 4<<20)
	stick := filepath.Join(t.TempDir(), "stick.img")
	os.WriteFile(stick, append(append([]byte{}, oldISO...), tail...), 0o644)

	out := mustOK(t, "usb", "update", stick)
	for _, want := range []string{"2.7.1 → neue Version 2.7.2", "Verifikation erfolgreich", "aktualisiert: 2.7.1 → 2.7.2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("fehlt %q:\n%s", want, out)
		}
	}
	m := changedRe.FindStringSubmatch(out)
	if m == nil || m[1] == m[2] {
		t.Fatalf("es sollte nur ein Teil geändert werden:\n%s", out)
	}
	got, _ := os.ReadFile(stick)
	if !bytes.Equal(got[:len(newISO)], newISO) {
		t.Fatal("Stick entspricht nicht der neuen ISO")
	}
	end := len(oldISO) + len(tail)
	from := len(newISO)
	if len(oldISO) > from {
		from = len(oldISO)
	}
	if len(got) != end || !bytes.Equal(got[from:], tail[from-len(oldISO):]) {
		t.Fatal("Bereich hinter der ISO wurde verändert")
	}

	out = mustOK(t, "usb", "update", stick)
	if !strings.Contains(out, "bereits auf dem neuesten Stand (2.7.2)") || strings.Contains(out, "aktualisiert:") {
		t.Fatalf("zweiter Lauf:\n%s", out)
	}
	if n := atomic.LoadInt32(rel.hits["fpt-live.iso"]); n != 1 {
		t.Fatalf("ISO %d-mal geladen (erwartet 1)", n)
	}
}

// Sticks von vor 2.7.2 tragen keine Version ein – sie werden trotzdem erkannt und aktualisiert,
// auch mit einer vorhandenen ISO (--iso) und ohne Netz.
func TestUSBUpdateOldStickWithLocalISO(t *testing.T) {
	releaseBaseOverride = "http://127.0.0.1:1"
	t.Cleanup(func() { releaseBaseOverride = "" })
	dir := t.TempDir()
	iso := filepath.Join(dir, "fpt-live.iso")
	newISO := liveISO(t, "2.7.2", true)
	os.WriteFile(iso, newISO, 0o644)
	stick := filepath.Join(dir, "stick.img")
	os.WriteFile(stick, append(liveISO(t, "", false), make([]byte, 1<<20)...), 0o644)
	out := mustOK(t, "usb", "update", stick, "--iso", iso)
	if !strings.Contains(out, "älter (vor 2.7.2) → neue Version 2.7.2") {
		t.Fatalf("%s", out)
	}
	if got, _ := os.ReadFile(stick); !bytes.Equal(got[:len(newISO)], newISO) {
		t.Fatal("Stick nicht aktualisiert")
	}
}

// Kein fpt-Live-Stick: nichts schreiben, auf „usb live“ verweisen. Zu kleiner Stick: Abbruch.
func TestUSBUpdateRefuses(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "fpt-live.iso")
	newISO := liveISO(t, "2.7.2", false)
	os.WriteFile(iso, newISO, 0o644)

	other := filepath.Join(dir, "daten.img")
	data := bytes.Repeat([]byte("Urlaubsfotos "), 1<<18)
	os.WriteFile(other, data, 0o644)
	code, out := runFpt(t, "usb", "update", other, "--iso", iso)
	if code == 0 || !strings.Contains(out, "kein fpt-Live-Stick") || !strings.Contains(out, "usb live") {
		t.Fatalf("Exit %d:\n%s", code, out)
	}
	if b, _ := os.ReadFile(other); !bytes.Equal(b, data) {
		t.Fatal("fremder Stick wurde beschrieben")
	}

	small := filepath.Join(dir, "klein.img")
	oldISO := liveISO(t, "2.7.1", false)
	os.WriteFile(small, oldISO[:len(newISO)-(1<<20)], 0o644)
	if code, out := runFpt(t, "usb", "update", small, "--iso", iso); code == 0 || !strings.Contains(out, "zu klein") {
		t.Fatalf("zu kleiner Stick: Exit %d:\n%s", code, out)
	}
}

// Im Live-System ist der eigene Startstick sonst gesperrt – fürs Aktualisieren ist er erlaubt
// (das System läuft im Arbeitsspeicher), andere Schreibbefehle bleiben gesperrt.
func TestUSBUpdateFromLiveSystem(t *testing.T) {
	t.Setenv("FPT_LIVE", "1")
	dir := t.TempDir()
	iso := filepath.Join(dir, "fpt-live.iso")
	newISO := liveISO(t, "2.7.2", true)
	os.WriteFile(iso, newISO, 0o644)
	stick := filepath.Join(dir, "stick.img")
	os.WriteFile(stick, append(liveISO(t, "2.7.1", false), make([]byte, 1<<20)...), 0o644)

	if code, out := runFpt(t, "wipe", stick, "--method", "zero"); code == 0 || !strings.Contains(out, "fpt-Live-Medium") {
		t.Fatalf("Löschen des Startsticks nicht gesperrt: Exit %d\n%s", code, out)
	}
	out := mustOK(t, "usb", "update", stick, "--iso", iso)
	if !strings.Contains(out, "nächsten Start") {
		t.Fatalf("%s", out)
	}
	if got, _ := os.ReadFile(stick); !bytes.Equal(got[:len(newISO)], newISO) {
		t.Fatal("Stick nicht aktualisiert")
	}
}

// Zwei Aufträge in der Oberfläche dürfen nicht gleichzeitig auf denselben Stick schreiben – dafür
// muss jeder Stick-Assistent sein Ziel melden.
func TestGUIWritePathsUSB(t *testing.T) {
	c := find("usb")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"usb", "update", "/dev/sdx"}, "/dev/sdx"},
		{[]string{"usb", "update", "/dev/sdx", "--iso", "/tmp/a.iso"}, "/dev/sdx"},
		{[]string{"usb", "live", "/dev/sdx"}, "/dev/sdx"},
		{[]string{"usb", "linux", "ubuntu", "/dev/sdx", "--behalten"}, "/dev/sdx"},
		{[]string{"usb", "reset", "/dev/sdx"}, "/dev/sdx"},
	} {
		got := guiWritePaths(c, tc.args)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%v → %v, erwartet [%s]", tc.args, got, tc.want)
		}
	}
}
