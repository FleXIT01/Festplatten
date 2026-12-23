package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/vault"
)

func init() {
	fastKDF = &fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000}
	vault.SetFastKDF(fastKDF)
}

// fpt encrypt: neuer Containerfile, danach als crypt: nutzbar.
func TestEncryptFile(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "safe.luks")
	t.Setenv("FPT_KEY", "Container-Kennwort")
	if o := mustOK(t, "encrypt", out, "--size", "20M"); !strings.Contains(o, "Container angelegt") {
		t.Fatalf("%s", o)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal("Container fehlt")
	}
	mustOK(t, "info", "crypt:"+out)
}

// Containerdateien in beiden Formaten: fertig formatiert, wieder zu öffnen; Vorhandenes wird nie ersetzt.
func TestEncryptFormats(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_KEY", "Container-Kennwort")
	for _, c := range []struct{ name, typ, fs, want string }{
		{"a.luks", "luks", "exfat", "exFAT"}, {"b.hc", "veracrypt", "exfat", "exFAT"}, {"c.luks", "luks", "fat32", "FAT32"}, {"d.luks", "luks", "keins", ""},
	} {
		p := filepath.Join(dir, c.name)
		mustOK(t, "encrypt", p, "--type", c.typ, "--fs", c.fs, "--size", "40M", "--label", "GEHEIM")
		d, err := disk.Open("crypt:"+p, disk.OpenOptions{})
		if err != nil {
			t.Fatal(c.name, err)
		}
		got := ""
		if i := fsx.Detect(d, 0); i != nil {
			got = i.Type
		}
		d.Close()
		if got != c.want {
			t.Errorf("%s: Dateisystem %q statt %q", c.name, got, c.want)
		}
		before, _ := os.ReadFile(p)
		if code, _ := runFpt(t, "encrypt", p, "--type", c.typ, "--size", "40M"); code == 0 {
			t.Errorf("%s: vorhandener Container ersetzt", c.name)
		}
		if after, _ := os.ReadFile(p); !bytes.Equal(before, after) {
			t.Errorf("%s: vorhandener Container verändert", c.name)
		}
	}
	for _, a := range [][]string{{"encrypt", dir, "--size", "40M"}, {"encrypt", filepath.Join(dir, "x"), "--type", "quatsch", "--size", "40M"},
		{"encrypt", filepath.Join(dir, "x"), "--fs", "ntfs", "--size", "40M"}, {"encrypt", filepath.Join(dir, "x")}} {
		if code, _ := runFpt(t, a...); code == 0 {
			t.Errorf("%v angenommen", a)
		}
	}
	for _, pw := range []string{"kurz", " Leerzeichen-vorne"} {
		t.Setenv("FPT_KEY", pw)
		if code, _ := runFpt(t, "encrypt", filepath.Join(dir, "y.luks"), "--size", "40M"); code == 0 {
			t.Errorf("Kennwort %q angenommen", pw)
		}
	}
}

// Dateien und Ordner als verschlüsselte ZIP hin und zurück.
func TestEncryptZip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "Belege")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("Inhalt"), 0o644)
	zip := filepath.Join(dir, "b.zip")
	t.Setenv("FPT_KEY", "Zip-Kennwort-1")
	mustOK(t, "encrypt", src, "--zip", zip)
	if code, _ := runFpt(t, "encrypt", src, "--zip", zip); code == 0 {
		t.Error("vorhandene ZIP-Datei ersetzt")
	}
	out := filepath.Join(dir, "o")
	mustOK(t, "decrypt", zip, out)
	if b, _ := os.ReadFile(filepath.Join(out, "Belege", "a.txt")); string(b) != "Inhalt" {
		t.Fatal("Inhalt fehlt")
	}
	t.Setenv("FPT_KEY", "Falsches-Wort")
	if code, _ := runFpt(t, "decrypt", zip, filepath.Join(dir, "o2")); code == 0 {
		t.Error("falsches Kennwort angenommen")
	}
	t.Setenv("FPT_KEY", "Schlüssel-mit-Umlaut")
	if code, _ := runFpt(t, "encrypt", src, "--zip", filepath.Join(dir, "c.zip")); code == 0 {
		t.Error("Umlaute im ZIP-Kennwort angenommen (7-Zip kann sie nicht)")
	}
}

func TestAPFSVolumeFrom(t *testing.T) {
	pl := []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Containers</key><array>
<dict><key>PhysicalStores</key><array><dict><key>DeviceIdentifier</key><string>disk0s2</string></dict></array><key>Volumes</key><array><dict><key>DeviceIdentifier</key><string>disk3s1</string></dict></array></dict>
<dict><key>PhysicalStores</key><array><dict><key>DeviceIdentifier</key><string>disk4s2</string></dict></array><key>Volumes</key><array><dict><key>DeviceIdentifier</key><string>disk5s1</string></dict></array></dict>
</array></dict></plist>`)
	for n, want := range map[string]string{"disk4": "disk5s1", "disk4s2": "disk5s1", "disk0s2": "disk3s1", "disk9": "", "disk4s1": ""} {
		if got, err := apfsVolumeFrom(pl, n); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", n, got, err)
		}
	}
}

// fpt keyshare split/combine über die CLI.
func TestKeyshareCommand(t *testing.T) {
	t.Setenv("FPT_KEY", "Testgeheimnis-XY")
	o := mustOK(t, "keyshare", "split", "-n", "3", "-k", "2")
	var shares []string
	for _, l := range strings.Split(o, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "fpt-share:") {
			shares = append(shares, l)
		}
	}
	if len(shares) != 3 {
		t.Fatalf("%d Teile", len(shares))
	}
}

// fpt vault create/open inkl. verborgenem Tresor.
func TestVaultCommand(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "s")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("Inhalt"), 0o644)
	vfile := filepath.Join(dir, "v.luks")
	t.Setenv("FPT_KEY", "offen-kennwort")
	if o := mustOK(t, "vault", "create", vfile, src); !strings.Contains(o, "erstellt") {
		t.Fatalf("%s", o)
	}
	outd := filepath.Join(dir, "o")
	if o := mustOK(t, "vault", "open", vfile, outd); !strings.Contains(o, "geöffnet") {
		t.Fatalf("%s", o)
	}
	if b, _ := os.ReadFile(filepath.Join(outd, "a.txt")); string(b) != "Inhalt" {
		t.Fatal("Inhalt fehlt")
	}
}
