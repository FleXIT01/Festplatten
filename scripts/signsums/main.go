// signsums signiert SHA256SUMS.txt einer Veröffentlichung (→ SHA256SUMS.txt.sig) mit dem Ed25519-
// Schlüssel aus FPT_UPDATE_KEY (PEM, auch Base64-kodiert wie im GitHub-Secret) und prüft die Signatur
// danach gegen die in fpt eingebauten Schlüssel (internal/updsign/keys.txt) – passt das Secret nicht
// dazu, bricht es ab, statt eine Veröffentlichung zu erzeugen, die keine fpt-Fassung annimmt.
//
//	FPT_UPDATE_KEY=… go run ./scripts/signsums rel/SHA256SUMS.txt
package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/updsign"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Aufruf: FPT_UPDATE_KEY=… go run ./scripts/signsums SHA256SUMS.txt")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Getenv("FPT_UPDATE_KEY")); err != nil {
		fmt.Fprintln(os.Stderr, "signsums:", err)
		os.Exit(1)
	}
}

func run(sumsPath, key string) error {
	priv, err := parseKey(key)
	if err != nil {
		return err
	}
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		return err
	}
	sig := updsign.Sign(priv, sums)
	if updsign.Required() {
		if err := updsign.Verify(sums, sig); err != nil {
			return fmt.Errorf("der Schlüssel in FPT_UPDATE_KEY passt zu keinem in internal/updsign/keys.txt eingetragenen öffentlichen Schlüssel – so signierte Veröffentlichungen würde fpt ablehnen")
		}
	}
	out := sumsPath + ".sig"
	if err := os.WriteFile(out, sig, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s geschrieben (öffentlicher Schlüssel %s)\n", out, base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
	return nil
}

// parseKey nimmt PEM (PKCS#8, wie openssl genpkey -algorithm ed25519) – direkt oder Base64-kodiert.
func parseKey(s string) (ed25519.PrivateKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("FPT_UPDATE_KEY ist leer")
	}
	if !strings.Contains(s, "-----BEGIN") {
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if err != nil {
			return nil, fmt.Errorf("FPT_UPDATE_KEY ist weder PEM noch Base64")
		}
		s = string(b)
	}
	blk, _ := pem.Decode([]byte(s))
	if blk == nil {
		return nil, fmt.Errorf("FPT_UPDATE_KEY: kein PEM-Block")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("FPT_UPDATE_KEY: %v", err)
	}
	p, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("FPT_UPDATE_KEY ist kein Ed25519-Schlüssel")
	}
	return p, nil
}
