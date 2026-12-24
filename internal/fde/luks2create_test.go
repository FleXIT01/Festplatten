package fde

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

var fastKDF = CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000}

// Selbst angelegter LUKS2-Container: Schreiben (auch nicht sektorbündig), Vergrößern, Wiederöffnen.
func TestCreateLUKS2(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sicherung.luks")
	o := fastKDF
	o.MinSize = 1 << 20
	v, err := CreateLUKS2(p, []byte("Geheim-ÄÖÜ"), o)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 3<<20)
	rand.Read(want)
	if err := disk.Grow(v, int64(len(want))); err != nil {
		t.Fatal(err)
	}
	// Stücke mit ungeraden Grenzen, ungeordnet
	for _, r := range [][2]int{{1000, 70000}, {0, 1000}, {70000, 1 << 20}, {1 << 20, 3<<20 - 7}, {3<<20 - 7, 3 << 20}} {
		if n, err := v.WriteAt(want[r[0]:r[1]], int64(r[0])); err != nil || n != r[1]-r[0] {
			t.Fatalf("WriteAt %v: %d %v", r, n, err)
		}
	}
	if _, err := v.WriteAt([]byte{1}, int64(len(want))); err == nil {
		t.Error("Schreiben hinter das Ende erlaubt")
	}
	v.Sync()
	key := volumeKeyHex(v)
	v.Close()

	d, _ := disk.Open(p, disk.OpenOptions{})
	defer d.Close()
	if _, err := OpenLUKS(d, 0, []byte("falsch")); err != ErrWrongKey {
		t.Fatalf("falsches Kennwort: %v", err)
	}
	r, err := OpenLUKS(d, 0, []byte("Geheim-ÄÖÜ"))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(want))
	if err := disk.ReadFull(r, got, 0); err != nil || r.Size() != int64(len(want)) || !bytes.Equal(got, want) {
		t.Fatalf("Inhalt weicht ab (Größe %d, %v)", r.Size(), err)
	}
	if _, err := r.WriteAt([]byte{0}, 0); err == nil {
		t.Error("geöffneter fremder Container darf nicht beschreibbar sein")
	}

	// Gegenprobe mit cryptsetup und openssl (unabhängige Implementierungen)
	if _, err := exec.LookPath("cryptsetup"); err != nil {
		t.Skip("cryptsetup nicht installiert")
	}
	out, err := exec.Command("cryptsetup", "luksDump", p).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "argon2id") || !strings.Contains(string(out), "aes-xts-plain64") {
		t.Fatalf("luksDump: %v\n%s", err, out)
	}
	kf := filepath.Join(t.TempDir(), "kw")
	os.WriteFile(kf, []byte("Geheim-ÄÖÜ"), 0o600)
	if out, err := exec.Command("cryptsetup", "open", "--test-passphrase", "--key-file", kf, p).CombinedOutput(); err != nil {
		t.Fatalf("cryptsetup erkennt das Kennwort nicht: %v %s", err, out)
	}
	out, err = exec.Command("cryptsetup", "luksDump", "--dump-volume-key", "--batch-mode", "--key-file", kf, p).CombinedOutput()
	if err != nil {
		out, err = exec.Command("cryptsetup", "luksDump", "--dump-master-key", "--batch-mode", "--key-file", kf, p).CombinedOutput()
	}
	if err != nil {
		t.Fatalf("Volume-Schlüssel: %v %s", err, out)
	}
	flat := strings.Join(strings.Fields(strings.ReplaceAll(string(out), ":", " ")), "")
	if !strings.Contains(flat, key) {
		t.Fatalf("cryptsetup liefert einen anderen Volume-Schlüssel:\n%s", out)
	}
	// Nutzdaten unabhängig entschlüsseln (Python „cryptography“, sonst überspringen)
	if exec.Command("python3", "-c", "import cryptography").Run() != nil {
		return
	}
	script := `import sys
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes
key = bytes.fromhex(sys.argv[2]); f = open(sys.argv[1], "rb"); out = sys.stdout.buffer
for sec in (0, 2047, 6143):
    f.seek(16777216 + sec * 512)
    d = Cipher(algorithms.AES(key), modes.XTS(sec.to_bytes(16, "little"))).decryptor()
    out.write(d.update(f.read(512)) + d.finalize())
`
	pt, err := exec.Command("python3", "-I", "-c", script, p, key).Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	for i, sec := range []int{0, 2047, 6143} {
		if !bytes.Equal(pt[i*512:(i+1)*512], want[sec*512:(sec+1)*512]) {
			t.Fatalf("unabhängige Entschlüsselung von Sektor %d weicht ab", sec)
		}
	}
}

// Kopf lesen ohne Kennwort: Verfahren und Schlüsselplätze wie angelegt; Fremdes und Abgeschnittenes wird abgelehnt.
func TestInspectLUKS(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.luks")
	o := fastKDF
	o.MinSize = 1 << 20
	v, err := CreateLUKS2(p, []byte("Geheim-12"), o)
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	d, err := disk.Open(p, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	inf, err := InspectLUKS(d, 0)
	if err != nil || inf.Version != 2 || inf.Cipher != "aes-xts-plain64" || inf.Bits != 512 || len(inf.Keyslots) != 1 || inf.UUID == "" {
		t.Errorf("%+v, %v", inf, err)
	}
	if _, err := InspectLUKS(d, 4096); err == nil {
		t.Error("kein Kopf, trotzdem erkannt")
	}
	d.Close()
	raw, _ := os.ReadFile(p)
	short := filepath.Join(t.TempDir(), "kurz.luks")
	os.WriteFile(short, raw[:4096], 0o600)
	k, err := disk.Open(short, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if _, err := InspectLUKS(k, 0); err == nil {
		t.Error("abgeschnittener Kopf angenommen")
	}
}

// Der Hinweis zum falschen Kennwort nennt die wahrscheinliche Ursache, nie das Kennwort selbst.
func TestHintKey(t *testing.T) {
	for pw, want := range map[string]string{"": "", "hallo123": "", "hallo123 ": "Leerzeichen", "HALLO123": "Feststelltaste", "Grüße": "Tastatur", "12345678": ""} {
		t.Setenv("FPT_KEY", pw)
		err := HintKey(ErrWrongKey)
		if !errors.Is(err, ErrWrongKey) || (want == "") != (err == ErrWrongKey) || !strings.Contains(err.Error(), want) || pw != "" && strings.Contains(err.Error(), strings.TrimSpace(pw)) {
			t.Errorf("%q: %v", pw, err)
		}
	}
}
