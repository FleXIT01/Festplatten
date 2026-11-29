package carve

import (
	"strings"
	"testing"
)

type memC []byte

func (m memC) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, nil
	}
	return copy(p, m[off:]), nil
}

func TestParseCustom(t *testing.T) {
	spec := `# Kommentar
myfmt : Mein Format : 4D594659 : 0 : 50 : 454E44
bad-no-end : Ohne Ende : CAFE`
	fms, err := ParseCustom(strings.NewReader(spec))
	if err != nil || len(fms) != 2 {
		t.Fatalf("ParseCustom: %v %d", err, len(fms))
	}
	if fms[0].Ext != "myfmt" || fms[0].Name != "Mein Format" || fms[0].Group != "Eigene" {
		t.Fatalf("Format 0 falsch: %+v", fms[0])
	}
	// Daten: MYFY....END → Länge bis einschließlich END
	data := append([]byte("MYFY"), []byte("Hallo Welt")...)
	data = append(data, []byte("END")...)
	data = append(data, []byte("Mülldanach")...)
	l, ext := SafeLength(&fms[0], memC(data), 0, int64(len(data)))
	if ext != "myfmt" || l != int64(len("MYFY")+len("Hallo Welt")+len("END")) {
		t.Fatalf("Länge mit Endsignatur falsch: %d %q", l, ext)
	}
}

func TestParseCustomInvalid(t *testing.T) {
	if _, err := ParseCustom(strings.NewReader("nurzwei : felder")); err == nil {
		t.Fatal("zu wenige Felder nicht erkannt")
	}
	if _, err := ParseCustom(strings.NewReader("x : y : NICHTHEX!!")); err == nil {
		t.Fatal("ungültiges Hex nicht erkannt")
	}
}
