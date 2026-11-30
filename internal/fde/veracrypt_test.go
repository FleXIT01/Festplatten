package fde

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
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
img[DATA:DATA+512] = xts_enc(mk[:64], 0, outer_plain)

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
    img[hstart:hstart+512] = xts_enc(mk2[:64], 0, hidden_plain)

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
