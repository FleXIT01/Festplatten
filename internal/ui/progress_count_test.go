package ui

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func captured(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	f()
	w.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

// Anzahlen und Prozent dürfen nicht als Bytes erscheinen.
func TestProgressCount(t *testing.T) {
	out := captured(t, func() {
		p := NewCount("Suche", 1)
		p.SetOf("Suche", 256, 1000)
		p.SetOf("Suche", 512, 1000)
		p.Finish()
		q := NewCount("Verschlüsseln", 100)
		q.Set(45)
		q.Finish()
	})
	if !strings.Contains(out, "512 / 1000") || !strings.Contains(out, "45.0%") || strings.Contains(out, "B/s") || strings.Contains(out, " B ") {
		t.Errorf("%q", out)
	}
	JSONProgress = true
	defer func() { JSONProgress = false }()
	out = captured(t, func() { EmitProgress("Dateien", 3, 7) })
	var items []progressJSON
	if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(out), strings.TrimSpace(ProgressPrefix))), &items); err != nil || len(items) != 1 || !items[0].Count {
		t.Errorf("%v %q", err, out)
	}
}

// Ein neuer Abschnitt beginnt mit neuer Zeitmessung, weiterer Fortschritt im selben nicht.
func TestProgressSetOf(t *testing.T) {
	p := NewCount("a", 1)
	p.silent = true
	p.SetOf("a", 5, 10)
	start := p.start
	p.SetOf("a", 6, 10)
	if p.start != start || p.Done() != 6 {
		t.Error("gleicher Abschnitt neu begonnen")
	}
	p.SetOf("b", 1, 10)
	if p.Label != "b" || p.Done() != 1 {
		t.Error("neuer Abschnitt nicht erkannt")
	}
}
