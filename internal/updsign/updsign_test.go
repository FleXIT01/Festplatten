package updsign

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	old := testKey
	testKey = base64.StdEncoding.EncodeToString(pub)
	defer func() { testKey = old }()
	sums := []byte("0123  fpt-linux-amd64\n")
	sig := Sign(priv, sums)
	if !Required() {
		t.Fatal("mit Schlüssel muss signiert sein")
	}
	if err := Verify(sums, sig); err != nil {
		t.Fatal(err)
	}
	if Verify([]byte("0124  fpt-linux-amd64\n"), sig) == nil {
		t.Fatal("veränderte Prüfsummen angenommen")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	if Verify(sums, Sign(other, sums)) == nil {
		t.Fatal("fremder Schlüssel angenommen")
	}
	// Signatur ohne Domain-Vorsatz (z. B. für einen anderen Zweck) darf nicht passen
	raw := ed25519.Sign(priv, sums)
	if Verify(sums, []byte(base64.StdEncoding.EncodeToString(raw))) == nil {
		t.Fatal("Signatur ohne Domain angenommen")
	}
	if Verify(sums, []byte("kaputt")) == nil {
		t.Fatal("unlesbare Signatur angenommen")
	}
}

// Der Testschlüssel des Oberflächentests ist öffentlich (scripts/guitest/testkey.json) – er darf nie
// als echter Schlüssel eingetragen werden, sonst könnte jeder „signierte“ Veröffentlichungen bauen.
func TestKeysTxtHasNoTestKey(t *testing.T) {
	b, err := os.ReadFile("../../scripts/guitest/testkey.json")
	if err != nil {
		t.Skip(err)
	}
	var k struct{ Public string }
	if err := json.Unmarshal(b, &k); err != nil || k.Public == "" {
		t.Fatalf("testkey.json unlesbar: %v", err)
	}
	if strings.Contains(keysTxt, k.Public) {
		t.Fatal("der öffentliche Testschlüssel steht in keys.txt")
	}
}
