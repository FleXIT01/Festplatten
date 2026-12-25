package fde

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// bitlockerCCMVerify ist ein von fpt unabhängiger Prüfer: Er leitet aus Kennwort
// und Salz denselben Schlüssel ab wie BitLocker (doppeltes SHA-256 + 2^20
// Streck-Iterationen) und prüft mit AES-CCM (Pythons „cryptography“), ob der von
// fpt exportierte Hash wirklich zum Kennwort gehört. Gelingt die MAC-Prüfung, ist
// der Hash-Export (hashcat-Modus 22100) nachweislich korrekt.
const bitlockerCCMVerify = `
import sys, hashlib, struct
from cryptography.hazmat.primitives.ciphers.aead import AESCCM
pw = sys.argv[1].encode('utf-16-le')
salt = bytes.fromhex(sys.argv[2]); iters = int(sys.argv[3])
nonce = bytes.fromhex(sys.argv[4]); data = bytes.fromhex(sys.argv[5])
init = hashlib.sha256(hashlib.sha256(pw).digest()).digest()
last = b'\x00'*32
for i in range(iters):
    last = hashlib.sha256(last + init + salt + struct.pack('<Q', i)).digest()
mac, ct = data[:16], data[16:]
AESCCM(last, tag_length=16).decrypt(nonce, ct + mac, None)
print("OK")
`

// TestBitLockerHashReference exportiert aus einem echten BitLocker-Abbild den
// $bitlocker$-Hash und lässt ihn von einer unabhängigen Implementierung gegen das
// bekannte Kennwort prüfen.
func TestBitLockerHashReference(t *testing.T) {
	testutil.Need(t, "python3")
	if exec.Command("python3", "-c", "import cryptography").Run() != nil {
		t.Skip("python-Modul cryptography fehlt")
	}
	dir := fveData(t)
	d := loadGz(t, filepath.Join(dir, "bde/aes-xts_256.bin.gz"))

	h, err := PasswordHash(d, 0)
	if err != nil {
		t.Fatalf("PasswordHash: %v", err)
	}
	// Format prüfen: $bitlocker$0$<saltlen>$<salt>$<iter>$<noncelen>$<nonce>$<datalen>$<data>
	if !strings.HasPrefix(h, "$bitlocker$0$") {
		t.Fatalf("unerwartetes Hash-Format: %s", h)
	}
	p := strings.Split(h, "$")
	// ["", "bitlocker", "0", saltlen, salt, iter, noncelen, nonce, datalen, data]
	if len(p) != 10 {
		t.Fatalf("Hash hat %d Felder: %s", len(p), h)
	}
	salt, iter, nonce, data := p[4], p[5], p[7], p[9]

	out, err := exec.Command("python3", "-I", "-c", bitlockerCCMVerify,
		"password12!@", salt, iter, nonce, data).CombinedOutput()
	if err != nil {
		t.Fatalf("unabhängige Prüfung des Hashes scheiterte: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("Hash nicht bestätigt: %s", out)
	}

	// Gegenprobe: mit falschem Kennwort darf die MAC-Prüfung NICHT aufgehen.
	if out, err := exec.Command("python3", "-I", "-c", bitlockerCCMVerify,
		"falsch!", salt, iter, nonce, data).CombinedOutput(); err == nil {
		t.Fatalf("falsches Kennwort bestätigte den Hash: %s", out)
	}
}
