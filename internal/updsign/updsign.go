// Package updsign prüft die Signatur von Veröffentlichungen: SHA256SUMS.txt ist mit einem Ed25519-
// Schlüssel signiert (SHA256SUMS.txt.sig), dessen öffentlicher Teil in fpt eingebaut ist. So kann auch
// ein gekaperter GitHub-Zugang kein Programm unterschieben – die Prüfsummen allein kämen ja von derselben
// Stelle wie die Dateien.
package updsign

import (
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"
)

//go:embed keys.txt
var keysTxt string

// testKey setzt nur ein Testbau (go build -ldflags "-X …/updsign.testKey=BASE64"); Veröffentlichungen
// enthalten ihn nicht. Zur Laufzeit lässt sich kein Schlüssel hinzufügen.
var testKey string

// Domain trennt diese Signaturen von allen anderen Verwendungen desselben Schlüssels.
const Domain = "fpt-sha256sums-v1\n"

// SigName ist der Dateiname der Signatur in einer Veröffentlichung.
const SigName = "SHA256SUMS.txt.sig"

// Keys liefert die eingebauten öffentlichen Schlüssel.
func Keys() []ed25519.PublicKey {
	var ks []ed25519.PublicKey
	for _, l := range append(strings.Split(keysTxt, "\n"), testKey) {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(l)
		if err != nil || len(b) != ed25519.PublicKeySize {
			continue
		}
		ks = append(ks, ed25519.PublicKey(b))
	}
	return ks
}

// Required: Ist ein Schlüssel eingebaut, muss jede Veröffentlichung signiert sein.
func Required() bool { return len(Keys()) > 0 }

// Verify prüft sig (Inhalt von SHA256SUMS.txt.sig: Base64) gegen sums (Inhalt von SHA256SUMS.txt).
func Verify(sums, sig []byte) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return fmt.Errorf("Signatur der Veröffentlichung (SHA256SUMS.txt.sig) ist unlesbar")
	}
	msg := append([]byte(Domain), sums...)
	for _, k := range Keys() {
		if ed25519.Verify(k, msg, raw) {
			return nil
		}
	}
	return fmt.Errorf("Signatur der Veröffentlichung ist ungültig – die Dateien stammen nicht vom Herausgeber von fpt oder wurden verändert")
}

// Sign erzeugt den Inhalt von SHA256SUMS.txt.sig (für Tests und das Signierwerkzeug).
func Sign(priv ed25519.PrivateKey, sums []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte(Domain), sums...))) + "\n")
}

// UseTestKey baut für die Dauer eines Tests einen zusätzlichen öffentlichen Schlüssel ein (nur für
// Tests anderer Pakete; liefert die Rücknahme).
func UseTestKey(pub ed25519.PublicKey) (restore func()) {
	old := testKey
	testKey = base64.StdEncoding.EncodeToString(pub)
	return func() { testKey = old }
}
