package repair

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

type guck struct {
	r    io.Reader
	look func()
}

func (g guck) Read(p []byte) (int, error) {
	g.look()
	if len(p) > 1000 {
		p = p[:1000]
	}
	return g.r.Read(p)
}

// Ein repariertes Video bekommt seinen Namen erst, wenn es ganz geschrieben ist.
func TestVideoKeineHalbeDatei(t *testing.T) {
	seen := &testutil.Halbe{Dir: t.TempDir()}
	p := filepath.Join(seen.Dir, "ganz.mp4")
	if err := writeParts(p, strings.NewReader("Kopf"), guck{strings.NewReader(strings.Repeat("Bild", 1<<14)), seen.Look}); err != nil {
		t.Fatal(err)
	}
	seen.Check(t)
}
