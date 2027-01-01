package disk

import "testing"

func TestVPDSerial(t *testing.T) {
	for _, c := range []struct{ page, want string }{
		{"\x00\x80\x00\x14        WD-WCC4N0123", "WD-WCC4N0123"},
		{"\x00\x80\x00\x04AB12rest", "AB12"},
		{"\x00\x80\xff\xffAB12", "AB12"}, // Länge größer als die Seite
		{"\x00\x80\x00\x04\x00\x00\x00\x00", ""},
		{"\x00\x80\x00\x03A\xffB", ""},
		{"\x00\x83\x00\x04AB12", ""}, // andere Seite
		{"\x00\x80", ""},
		{"", ""},
	} {
		if got := vpdSerial([]byte(c.page)); got != c.want {
			t.Errorf("%q: %q statt %q", c.page, got, c.want)
		}
	}
}
