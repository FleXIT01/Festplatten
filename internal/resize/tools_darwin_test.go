package resize

import (
	"errors"
	"testing"
)

func TestUntilFound(t *testing.T) {
	gone := errors.New("weg")
	for _, c := range []struct {
		name      string
		out       string // Ausgabe, solange der Befehl scheitert
		failures  int
		wantCalls int
		wantErr   bool
	}{
		{"sofort da", "", 0, 1, false},
		{"taucht wieder auf", "Could not find disk: disk7s4", 3, 4, false},
		{"bleibt weg", "Could not find disk: disk7s4", 99, 5, true},
		{"anderer Fehler", "Volume is corrupt", 99, 1, true},
	} {
		calls := 0
		_, err := untilFound(5, 0, func() (string, error) {
			calls++
			if calls <= c.failures {
				return c.out, gone
			}
			return "ok", nil
		})
		if calls != c.wantCalls || (err != nil) != c.wantErr {
			t.Errorf("%s: %d Aufrufe, Fehler %v", c.name, calls, err)
		}
	}
}
