package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Befehle, die mit Image-Dateien, Ordnern oder dem Laufwerkssimulator ohne echte Hardware laufen.
func TestCommandsOnFilesAndSimulator(t *testing.T) {
	img := randomFile(t, "quelle.img", 4<<20)
	dir := t.TempDir()
	// eine JPEG-Datei in die Quelle einbetten (für carve)
	b, _ := os.ReadFile(img)
	pic := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range pic.Pix {
		pic.Pix[i] = byte(i * 7)
	}
	var jb bytes.Buffer
	_ = jpeg.Encode(&jb, pic, nil)
	copy(b[1<<20:], jb.Bytes())
	_ = os.WriteFile(img, b, 0o644)

	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"wipe", "--list-methods"}, []string{"nist-random", "dod-3"}},
		{[]string{"hex", img, "--offset", "1M", "--length", "32"}, []string{"FF D8 FF"}},
		{[]string{"rescue", img, filepath.Join(dir, "rettung.img"), "--map", filepath.Join(dir, "rettung.map")}, []string{"Vollständig gerettet"}},
		{[]string{"clone", img, filepath.Join(dir, "klon.img"), "--verify"}, []string{"Geklont"}},
		{[]string{"carve", img, filepath.Join(dir, "carve"), "--types", "jpg"}, []string{"Dateien"}},
		{[]string{"bench", dir, "--duration", "200ms", "--filesize", "64M"}, []string{"MB/s"}},
		{[]string{"surface", img, "--block", "1M"}, []string{""}},
		{[]string{"list", "--json"}, []string{"["}},
		// (wipe-free und fakecheck ORDNER füllen den ganzen freien Platz – nicht im Unit-Test)
		{[]string{"info", "sim:ata:cmdtest"}, []string{"Seriennummer"}},
		{[]string{"smart", "sim:ata:cmdtest"}, []string{"Zustand"}},
		{[]string{"vendor", "sim:nvme:cmdtest"}, []string{"Hersteller"}},
	}
	for _, c := range cases {
		code, out := runFpt(t, c.args...)
		if code != 0 {
			t.Errorf("fpt %s → Exit %d\n%s", strings.Join(c.args, " "), code, out)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("fpt %s: %q fehlt\n%s", strings.Join(c.args, " "), w, out)
			}
		}
	}
	r1, _ := os.ReadFile(filepath.Join(dir, "rettung.img"))
	if !bytes.Equal(r1, b) {
		t.Error("Rettungsabbild weicht von der Quelle ab")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "carve", "*", "jpg", "*.jpg")); len(m) != 1 {
		t.Errorf("carve: %d JPEG-Dateien statt 1", len(m))
	}
}

func TestFleetAccessCommand(t *testing.T) {
	dir := t.TempDir()
	out := mustOK(t, "fleet", "zugang", "--dir", dir, "Filiale", "Graz", "--host", "10.1.2.3")
	if !strings.Contains(out, "Filiale Graz") || !strings.Contains(out, "fpts://10.1.2.3:8443/") {
		t.Fatalf("Zugang anlegen:\n%s", out)
	}
	if out := mustOK(t, "fleet", "zugang", "--dir", dir, "--host", "10.1.2.3"); !strings.Contains(out, "Filiale Graz") || !strings.Contains(out, "zentrale") {
		t.Fatalf("Liste:\n%s", out)
	}
	mustOK(t, "fleet", "zugang", "--dir", dir, "Filiale Graz", "--entfernen")
	if code, _ := runFpt(t, "fleet", "zugang", "--dir", dir, "Filiale Graz", "--entfernen"); code == 0 {
		t.Fatal("doppelt widerrufen ohne Fehler")
	}
	if out := netbootHelp("10.0.0.5", "http://10.0.0.5:8080", 30, true, true, false); !strings.Contains(out, "bootx64.efi,10.0.0.5") || !strings.Contains(out, "30 s") {
		t.Fatalf("dnsmasq-Hilfe:\n%s", out)
	}
	if out := netbootHelp("10.0.0.5", "http://10.0.0.5:8080", 30, false, false, false); !strings.Contains(out, "ipxe.efi") || !strings.Contains(out, "enable-tftp") {
		t.Fatalf("dnsmasq-Hilfe ohne Secure Boot:\n%s", out)
	}
}
