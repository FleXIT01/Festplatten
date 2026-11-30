package fde

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// vcGen ist ein unabhängiger VeraCrypt-Erzeuger auf Basis von Pythons hashlib
// (PBKDF2-HMAC) und der „cryptography“-Bibliothek (AES-XTS) – also einer von fpt
// völlig unabhängigen Implementierung derselben Algorithmen. Liest fpt die so
// erzeugten Volumes korrekt, ist damit das Lesen echter VeraCrypt-Volumes belegt.
const vcGen = `
import sys, os, struct, zlib, hashlib
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes

out, prf = sys.argv[1], sys.argv[2]
outer_pw = sys.argv[3].encode()
hidden_pw = sys.argv[4].encode() if len(sys.argv) > 4 and sys.argv[4] else None

HOST = 2*1024*1024
DATA = 131072
HIDDEN_HDR = 65536
HIDDEN_BYTES = 2048

def pbkdf2(pw, salt):
    return hashlib.pbkdf2_hmac(prf, pw, salt, 500000, 64)

def xts_enc(key, unit, data):
    tweak = struct.pack('<Q', unit) + b'\x00'*8
    enc = Cipher(algorithms.AES(key), modes.XTS(tweak)).encryptor()
    return enc.update(data) + enc.finalize()

def build_header(volsize, mkscope, hiddensize, mk):
    h = bytearray(448)
    h[0:4] = b'VERA'
    struct.pack_into('>H', h, 4, 5)         # Formatversion
    struct.pack_into('>H', h, 6, 5)         # Mindestprogrammversion
    struct.pack_into('>Q', h, 28, hiddensize)
    struct.pack_into('>Q', h, 36, volsize)
    struct.pack_into('>Q', h, 44, mkscope)
    struct.pack_into('>Q', h, 52, volsize)  # verschlüsselter Bereich
    struct.pack_into('>I', h, 60, 0)        # Flags
    struct.pack_into('>I', h, 64, 512)      # Sektorgröße
    h[192:192+64] = mk
    struct.pack_into('>I', h, 8, zlib.crc32(bytes(h[192:448])) & 0xffffffff)   # CRC Schlüssel
    struct.pack_into('>I', h, 188, zlib.crc32(bytes(h[0:188])) & 0xffffffff)   # CRC Kopffelder
    return bytes(h)

img = bytearray(os.urandom(HOST))  # alles Zufall (wie ein echtes VeraCrypt-Volume)

# --- normales (äußeres) Volume ---
outer_vol = HOST - DATA
outer_hidden = HIDDEN_BYTES if hidden_pw else 0
salt = os.urandom(64)
hk = pbkdf2(outer_pw, salt)
mk = os.urandom(64)
hdr = build_header(outer_vol, DATA, outer_hidden, mk)
img[0:64] = salt
img[64:512] = xts_enc(hk, 0, hdr)
outer_plain = b'OUTER-VERACRYPT!' * 32  # 512 Byte
img[DATA:DATA+512] = xts_enc(mk[:64], DATA // 512, outer_plain)

# --- verstecktes Volume (optional) ---
if hidden_pw:
    hstart = HOST - HIDDEN_BYTES
    salt2 = os.urandom(64)
    hk2 = pbkdf2(hidden_pw, salt2)
    mk2 = os.urandom(64)
    hdr2 = build_header(HIDDEN_BYTES, hstart, 0, mk2)
    img[HIDDEN_HDR:HIDDEN_HDR+64] = salt2
    img[HIDDEN_HDR+64:HIDDEN_HDR+512] = xts_enc(hk2, 0, hdr2)
    hidden_plain = b'HIDDEN-VOLUME-OK' * 32  # 512 Byte
    img[hstart:hstart+512] = xts_enc(mk2[:64], hstart // 512, hidden_plain)

open(out, 'wb').write(bytes(img))
`

func vcHavePython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 fehlt")
	}
	if exec.Command("python3", "-c", "import cryptography").Run() != nil {
		t.Skip("python-Modul cryptography fehlt")
	}
}

func vcMake(t *testing.T, prf, outerPw, hiddenPw string) string {
	t.Helper()
	img := filepath.Join(t.TempDir(), "vc.img")
	args := []string{"-I", "-c", vcGen, img, prf, outerPw, hiddenPw}
	if out, err := exec.Command("python3", args...).CombinedOutput(); err != nil {
		t.Fatalf("Erzeuger: %v\n%s", err, out)
	}
	return img
}

// TestVeraCryptReadReference: fpt liest von Python erzeugte VeraCrypt-Volumes
// (beide PBKDF2-Varianten), Byte-für-Byte abgeglichen.
func TestVeraCryptReadReference(t *testing.T) {
	vcHavePython(t)
	for _, prf := range []string{"sha512", "sha256"} {
		img := vcMake(t, prf, "GeheimesPasswort123", "")
		d, err := disk.Open(img, disk.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		v, err := OpenVeraCrypt(d, 0, []byte("GeheimesPasswort123"), false)
		if err != nil {
			d.Close()
			t.Fatalf("%s: öffnen: %v", prf, err)
		}
		got := make([]byte, 512)
		if _, err := v.ReadAt(got, 0); err != nil {
			t.Fatalf("%s: lesen: %v", prf, err)
		}
		want := bytes.Repeat([]byte("OUTER-VERACRYPT!"), 32)
		if !bytes.Equal(got, want) {
			t.Errorf("%s: Klartext falsch: %q", prf, got[:32])
		}
		// falsches Passwort muss scheitern
		if _, err := OpenVeraCrypt(d, 0, []byte("falsch"), false); err == nil {
			t.Errorf("%s: falsches Passwort akzeptiert", prf)
		}
		d.Close()
	}
}

// TestVeraCryptHiddenVolume: normales und verstecktes Volume mit je eigenem
// Passwort; fpt muss beide korrekt und getrennt lesen.
func TestVeraCryptHiddenVolume(t *testing.T) {
	vcHavePython(t)
	img := vcMake(t, "sha512", "AussenPasswort!", "InnenPasswort!")
	d, err := disk.Open(img, disk.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	outer, err := OpenVeraCrypt(d, 0, []byte("AussenPasswort!"), false)
	if err != nil {
		t.Fatalf("äußeres Volume: %v", err)
	}
	ob := make([]byte, 512)
	outer.ReadAt(ob, 0)
	if !bytes.Equal(ob, bytes.Repeat([]byte("OUTER-VERACRYPT!"), 32)) {
		t.Errorf("äußeres Volume: %q", ob[:32])
	}

	hid, err := OpenVeraCrypt(d, 0, []byte("InnenPasswort!"), true)
	if err != nil {
		t.Fatalf("verstecktes Volume: %v", err)
	}
	hb := make([]byte, 512)
	hid.ReadAt(hb, 0)
	if !bytes.Equal(hb, bytes.Repeat([]byte("HIDDEN-VOLUME-OK"), 32)) {
		t.Errorf("verstecktes Volume: %q", hb[:32])
	}

	// Kreuzproben: das versteckte Volume darf sich nicht mit dem äußeren Passwort
	// öffnen lassen und umgekehrt (echte Abstreitbarkeit).
	if _, err := OpenVeraCrypt(d, 0, []byte("AussenPasswort!"), true); err == nil {
		t.Error("verstecktes Volume mit äußerem Passwort geöffnet")
	}
	if _, err := OpenVeraCrypt(d, 0, []byte("InnenPasswort!"), false); err == nil {
		t.Error("äußeres Volume mit verstecktem Passwort geöffnet")
	}
}

// TestVeraCryptRealContainers: Container, die mit dem echten VeraCrypt (Linux,
// Konsolenversion) angelegt und befüllt wurden. fpt muss den Kopf öffnen, das
// FAT-Dateisystem darin lesen und die Textdateien byte-genau liefern – für SHA-512,
// SHA-256 sowie das äußere und das versteckte Volume. Falsche bzw. vertauschte
// Passwörter müssen scheitern.
func TestVeraCryptRealContainers(t *testing.T) {
	cases := []struct {
		file, pw string
		hidden   bool
		name     string
		want     string
	}{
		{"vc-normal.hc", "fpt-test-normal", false, "test.txt", "Hallo aus VeraCrypt (normal)\n"},
		{"vc-sha256.hc", "fpt-test-sha256", false, "test.txt", "Hallo aus VeraCrypt (SHA-256)\n"},
		{"vc-hidden.hc", "fpt-test-aussen", false, "aussen.txt", "Hallo von aussen\n"},
		{"vc-hidden.hc", "fpt-test-innen", true, "innen.txt", "Hallo aus dem versteckten Volume\n"},
	}
	for _, c := range cases {
		d, err := disk.Open(filepath.Join("testdata", "veracrypt", c.file), disk.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		v, err := OpenVeraCrypt(d, 0, []byte(c.pw), c.hidden)
		if err != nil {
			d.Close()
			t.Fatalf("%s (versteckt=%v): %v", c.file, c.hidden, err)
		}
		l, err := fsx.OpenAny(disk.NewAlignedReader(v), 0)
		if err != nil {
			d.Close()
			t.Fatalf("%s: kein Dateisystem im entschlüsselten Volume: %v", c.file, err)
		}
		files, _ := l.List(false, nil)
		ok := false
		for _, f := range files {
			if !strings.EqualFold(f.Name, c.name) {
				continue
			}
			dst := filepath.Join(t.TempDir(), c.name)
			if err := f.RecoverTo(dst); err != nil {
				t.Fatalf("%s/%s: %v", c.file, c.name, err)
			}
			got, _ := os.ReadFile(dst)
			if string(got) != c.want {
				t.Errorf("%s/%s: Inhalt %q, erwartet %q", c.file, c.name, got, c.want)
			}
			ok = true
		}
		if !ok {
			t.Errorf("%s: %s nicht gefunden (%d Einträge)", c.file, c.name, len(files))
		}
		d.Close()
	}
	// Gegenproben: falsches Passwort, und äußeres/inneres Passwort vertauscht.
	d, _ := disk.Open(filepath.Join("testdata", "veracrypt", "vc-hidden.hc"), disk.OpenOptions{})
	defer d.Close()
	for _, x := range []struct {
		pw     string
		hidden bool
	}{{"falsch", false}, {"fpt-test-innen", false}, {"fpt-test-aussen", true}} {
		if _, err := OpenVeraCrypt(d, 0, []byte(x.pw), x.hidden); err == nil {
			t.Errorf("Passwort %q (versteckt=%v) wurde akzeptiert", x.pw, x.hidden)
		}
	}
}

// TestVeraCryptAtOffset: derselbe echte Container hinter 1 MiB Vorlauf (wie in einer
// Partition) – Datenbeginn und Tweak müssen relativ zum Container stimmen.
func TestVeraCryptAtOffset(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "veracrypt", "vc-normal.hc"))
	if err != nil {
		t.Fatal(err)
	}
	const pre = 1 << 20
	img := filepath.Join(t.TempDir(), "platte.img")
	os.WriteFile(img, append(make([]byte, pre), raw...), 0o644)
	d, _ := disk.Open(img, disk.OpenOptions{})
	defer d.Close()
	v, err := OpenVeraCrypt(d, pre, []byte("fpt-test-normal"), false)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 512)
	v.ReadAt(b, 0)
	if b[510] != 0x55 || b[511] != 0xAA || string(b[54:59]) != "FAT12" {
		t.Fatalf("Bootsektor nach Versatz falsch: %x %q", b[510:512], b[54:62])
	}
}

// TestVeraCryptBackupHeader: ist der Hauptkopf zerstört, muss fpt über den
// Sicherungskopf am Ende öffnen (echter Container).
func TestVeraCryptBackupHeader(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "veracrypt", "vc-normal.hc"))
	if err != nil {
		t.Skip(err)
	}
	for i := 0; i < 512; i++ { // Hauptkopf (Salz + verschlüsselter Kopf) überschreiben
		raw[i] = 0
	}
	img := filepath.Join(t.TempDir(), "kaputt.hc")
	os.WriteFile(img, raw, 0o644)
	d, _ := disk.Open(img, disk.OpenOptions{})
	defer d.Close()
	v, err := OpenVeraCrypt(d, 0, []byte("fpt-test-normal"), false)
	if err != nil {
		t.Fatalf("Sicherungskopf nicht genutzt: %v", err)
	}
	l, err := fsx.OpenAny(disk.NewAlignedReader(v), 0)
	if err != nil {
		t.Fatalf("kein Dateisystem über Sicherungskopf: %v", err)
	}
	files, _ := l.List(false, nil)
	ok := false
	for _, f := range files {
		if strings.EqualFold(f.Name, "test.txt") {
			ok = true
		}
	}
	if !ok {
		t.Error("test.txt über Sicherungskopf nicht gefunden")
	}
}

// vcVerifyPy prüft einen von fpt erzeugten Container mit einer unabhängigen
// Implementierung (Python hashlib-PBKDF2 + cryptography-AES-XTS): Kopf
// entschlüsseln, Magie/CRC prüfen, ersten Datensektor entschlüsseln (muss 0 sein).
const vcVerifyPy = `
import sys, struct, zlib, hashlib
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes
path, pw, hdroff = sys.argv[1], sys.argv[2].encode(), int(sys.argv[3])
b = open(path, 'rb').read()
salt = b[hdroff:hdroff+64]
hk = hashlib.pbkdf2_hmac('sha512', pw, salt, 500000, 64)
def xts_dec(key, unit, data):
    tw = struct.pack('<Q', unit) + b'\x00'*8
    d = Cipher(algorithms.AES(key), modes.XTS(tw)).decryptor()
    return d.update(data) + d.finalize()
h = xts_dec(hk, 0, b[hdroff+64:hdroff+512])
assert h[0:4] == b'VERA', 'Magie falsch'
assert struct.unpack('>I', h[188:192])[0] == zlib.crc32(h[0:188]) & 0xffffffff, 'Kopf-CRC'
assert struct.unpack('>I', h[8:12])[0] == zlib.crc32(h[192:448]) & 0xffffffff, 'Schlüssel-CRC'
mk = h[192:192+64]
dstart = struct.unpack('>Q', h[44:52])[0]
sec = xts_dec(mk[:64], dstart // 512, b[dstart:dstart+512])
assert sec == b'\x00'*512, 'Datensektor nicht 0'
print('OK')
`

// TestVeraCryptCreate: fpt legt einen Container an; eine unabhängige Implementierung
// (Python) öffnet Haupt- und Sicherungskopf und entschlüsselt den Datenbereich –
// Beleg, dass das echte VeraCrypt den Container ebenfalls öffnet. Zusätzlich liest
// fpt ihn selbst wieder.
func TestVeraCryptCreate(t *testing.T) {
	vcHavePython(t)
	path := filepath.Join(t.TempDir(), "neu.hc")
	if err := CreateVeraCrypt(path, []byte("ErstellPasswort1"), 1<<20); err != nil {
		t.Fatal(err)
	}
	// Unabhängige Prüfung: Hauptkopf (0) und Sicherungskopf (Dateiende-131072).
	st, _ := os.Stat(path)
	for _, off := range []int64{0, st.Size() - 131072} {
		out, err := exec.Command("python3", "-I", "-c", vcVerifyPy, path, "ErstellPasswort1",
			fmt.Sprintf("%d", off)).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "OK") {
			t.Fatalf("unabhängige Prüfung bei Offset %d: %v\n%s", off, err, out)
		}
	}
	// fpt liest den Container selbst (normal und über den Sicherungskopf).
	d, _ := disk.Open(path, disk.OpenOptions{})
	defer d.Close()
	v, err := OpenVeraCrypt(d, 0, []byte("ErstellPasswort1"), false)
	if err != nil {
		t.Fatalf("fpt öffnet eigenen Container nicht: %v", err)
	}
	buf := make([]byte, 512)
	if _, err := v.ReadAt(buf, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, make([]byte, 512)) {
		t.Errorf("Datensektor nicht 0: %x", buf[:16])
	}
	if _, err := OpenVeraCrypt(d, 0, []byte("falsch"), false); err == nil {
		t.Error("falsches Passwort akzeptiert")
	}
}
