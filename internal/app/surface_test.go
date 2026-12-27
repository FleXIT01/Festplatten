package app

import (
	"testing"

	"github.com/flexit01/festplatten/internal/diag"
)

// Ein defektes Laufwerk endet nicht als Erfolg.
func TestSurfaceError(t *testing.T) {
	for _, c := range []struct {
		r    diag.SurfaceResult
		fail bool
	}{
		{diag.SurfaceResult{Verdict: "GUT: keine Fehler"}, false},
		{diag.SurfaceResult{Verdict: "VORSICHT: langsame Stellen"}, false},
		{diag.SurfaceResult{Verdict: "DEFEKT: 3 unlesbare Sektoren"}, true},
		{diag.SurfaceResult{Verdict: "GUT: keine Fehler", Stopped: true}, true},
	} {
		if err := surfaceError(&c.r); (err != nil) != c.fail {
			t.Errorf("%+v: %v", c.r, err)
		}
	}
}
