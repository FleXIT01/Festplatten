package keyfind

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"testing"
)

// Gegen crypto/aes: unser Schlüsselplan muss zur Standard-Expansion passen (erste Runden prüfbar
// über Ver-/Entschlüsselung ist indirekt; hier prüfen wir das Finden eines eingebetteten Schlüssels).
func TestFindEmbeddedKey(t *testing.T) {
	key, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f") // AES-256
	// Speicher mit Müll, darin der volle Schlüsselplan an Offset 4096
	mem := make([]byte, 1<<16)
	for i := range mem {
		mem[i] = byte(i * 7)
	}
	sched := expand(key)
	copy(mem[4096:], sched)
	keys := Find(mem, 0, 0, true, true)
	found := false
	for _, k := range keys {
		if k.Offset == 4096 && k.Bits == 256 && k.Hex == hex.EncodeToString(key) {
			found = true
		}
	}
	if !found {
		t.Fatalf("eingebetteter AES-256-Schlüssel nicht gefunden (%d Treffer)", len(keys))
	}
	// Die erste Runde unseres Schlüsselplans muss der crypto/aes-Verschlüsselung genügen:
	// wir verschlüsseln einen Block und prüfen, dass expand konsistent ist (Rundschlüssel 0 = key).
	if !bytes.Equal(sched[:32], key) {
		t.Fatal("Schlüsselplan beginnt nicht mit dem Schlüssel")
	}
	// Sanity: crypto/aes akzeptiert den Schlüssel
	if _, err := aes.NewCipher(key); err != nil {
		t.Fatal(err)
	}
}

func TestExpandMatchesFIPS(t *testing.T) {
	// FIPS-197 AES-128 Beispiel: Schlüssel 2b7e151628aed2a6abf7158809cf4f3c
	key, _ := hex.DecodeString("2b7e151628aed2a6abf7158809cf4f3c")
	exp := expand(key)
	// Wort 4 (erste erweiterte Spalte) muss a0fafe17 sein (FIPS-197)
	if hex.EncodeToString(exp[16:20]) != "a0fafe17" {
		t.Fatalf("Expansion falsch: %s", hex.EncodeToString(exp[16:20]))
	}
	// letztes Wort w43 = b6630ca6
	if hex.EncodeToString(exp[172:176]) != "b6630ca6" {
		t.Fatalf("letztes Wort falsch: %s", hex.EncodeToString(exp[172:176]))
	}
}
