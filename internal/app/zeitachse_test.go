package app

import (
	"os"
	"path/filepath"
	"testing"
)

// „Zeitachse erstellen“ gibt einen Ordner vor, den es noch nicht gibt: Er wird angelegt.
func TestZeitachseNeuerOrdner(t *testing.T) {
	d := t.TempDir()
	img := filepath.Join(d, "f.img")
	if err := os.WriteFile(img, fatAbbild(t), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ flag, name string }{{"--bodyfile", "bodyfile.txt"}, {"--timeline", "z.csv"}, {"--timeline-html", "z.html"}} {
		ziel := filepath.Join(d, f.name+"-neu", "zeitachse", f.name)
		if err := safeRun(find("undelete"), []string{img, "--all", f.flag, ziel}); err != nil {
			t.Errorf("%s: %v", f.flag, err)
		} else if st, err := os.Stat(ziel); err != nil || st.Size() == 0 {
			t.Errorf("%s: %v", f.flag, err)
		}
	}
}
