package crypt

import (
	"bytes"
	"testing"
)

func TestShamirRoundtrip(t *testing.T) {
	secret := []byte("Mein-Kennwort-ÄÖÜ-123!")
	shares, err := SplitSecret(secret, 3, 5)
	if err != nil || len(shares) != 5 {
		t.Fatalf("Split: %v", err)
	}
	// genau k=3 beliebige Teile genügen
	for _, combo := range [][]int{{0, 1, 2}, {1, 3, 4}, {0, 2, 4}, {2, 3, 4, 0}} {
		var sel [][]byte
		for _, i := range combo {
			sel = append(sel, shares[i])
		}
		got, err := CombineSecret(sel)
		if err != nil || !bytes.Equal(got, secret) {
			t.Fatalf("Combine %v: %v %q", combo, err, got)
		}
	}
	// 2 Teile (< k) ergeben NICHT das Geheimnis
	if got, _ := CombineSecret(shares[:2]); bytes.Equal(got, secret) {
		t.Fatal("2 Teile hätten nicht genügen dürfen")
	}
}

func TestShamirParams(t *testing.T) {
	if _, err := SplitSecret([]byte("x"), 1, 3); err == nil {
		t.Fatal("k=1 erlaubt")
	}
	if _, err := SplitSecret([]byte("x"), 4, 3); err == nil {
		t.Fatal("k>n erlaubt")
	}
}
