package crypt

import (
	"os/exec"
	"strings"
	"testing"
)

// Prüfwerte aus der Beschreibung des Verfahrens und von „openssl passwd -6“.
func TestSHA512Crypt(t *testing.T) {
	want := "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	if got := sha512crypt([]byte("Hello world!"), []byte("saltstring")); got != want {
		t.Fatalf("got %s", got)
	}
	h, err := SHA512Crypt("geheim")
	if err != nil || !strings.HasPrefix(h, "$6$") || len(h) != 3+16+1+86 {
		t.Fatalf("%q %v", h, err)
	}
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl fehlt")
	}
	for _, pw := range []string{"a", "geheim", "Grüße an alle", strings.Repeat("x", 64), strings.Repeat("lang ", 30)} {
		out, err := exec.Command("openssl", "passwd", "-6", "-salt", "abcDEF./12345678", pw).Output()
		if err != nil {
			t.Skip("openssl kann -6 nicht")
		}
		if got := sha512crypt([]byte(pw), []byte("abcDEF./12345678")); got != strings.TrimSpace(string(out)) {
			t.Errorf("%q: %s statt %s", pw, got, out)
		}
	}
}
