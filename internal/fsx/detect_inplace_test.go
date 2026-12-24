package fsx

import (
	"bytes"
	"testing"
)

func TestDetectUnterbrocheneVerschluesselung(t *testing.T) {
	b := make([]byte, 1<<20)
	copy(b, InPlaceMagic+"0123456789abcdef0123456789abcdef\n")
	i := Detect(bytes.NewReader(b), 0)
	if i == nil || i.Type != "Verschlüsselung unterbrochen" || !i.Encrypted {
		t.Fatalf("%+v", i)
	}
}
