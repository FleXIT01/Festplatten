package cp850

import "testing"

func TestRoundTrip(t *testing.T) {
	if len(high) != 128 {
		t.Fatal(len(high))
	}
	for i := 0; i < 256; i++ {
		r := []rune(String([]byte{byte(i)}))[0]
		if b, ok := Byte(r); !ok || b != byte(i) {
			t.Errorf("0x%02X → %q → 0x%02X %v", i, r, b, ok)
		}
	}
	if s := String([]byte("B\x9aRO")); s != "BÜRO" {
		t.Errorf("%q", s)
	}
	if _, ok := Byte('€'); ok {
		t.Error("€ gibt es nicht")
	}
}
