package resize

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPauseEveryChunk hält nach jedem Stück an (Kopieren und Prüfen) und setzt fort, abwechselnd mit und ohne
// Prüfsummen. Am Ende liegen die Daten bitgleich an der neuen Stelle.
func TestPauseEveryChunk(t *testing.T) {
	for _, c := range []struct {
		name   string
		verify func(n int) bool
	}{
		{"mit Prüfsummen", func(int) bool { return true }},
		{"zuerst ohne", func(n int) bool { return n > 1 }},
		{"abwechselnd", func(n int) bool { return n%2 == 0 }},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			img := mkImage(t, 16*mib, "label: gpt\nstart=2MiB, size=5MiB\n")
			data := fillRandom(t, img, 2*mib, 5*mib)
			pl := plan(t, img, Want{Index: 1, Start: 1 * mib / 512})
			j := filepath.Join(t.TempDir(), "j.json")
			opt := func(n int) Options {
				return Options{Journal: j, Verify: c.verify(n), Tools: &fakeTools{}, Stop: func() bool { return true }}
			}
			d := openRW(t, img)
			defer d.Close()
			err := Run(d, pl, opt(0))
			n := 1
			for ; errors.Is(err, ErrPaused) && n < 100; n++ {
				o := opt(n)
				if n > 12 { // beim Prüfen beginnt jedes Fortsetzen von vorn, deshalb einmal durchlaufen lassen
					o.Stop = nil
				}
				err = Resume(d, o)
			}
			if err != nil || n < 4 {
				t.Fatalf("nach %d Anläufen: %v", n, err)
			}
			if !bytes.Equal(readAt(t, img, 1*mib, 5*mib), data) {
				t.Fatal("Daten weichen ab")
			}
		})
	}
}

// Ohne Journal gäbe es kein Zurück: Der Umbau läuft trotz Anhalten zu Ende.
func TestPauseNeedsJournal(t *testing.T) {
	img := mkImage(t, 16*mib, "label: gpt\nstart=2MiB, size=5MiB\n")
	data := fillRandom(t, img, 2*mib, 5*mib)
	pl := plan(t, img, Want{Index: 1, Start: 1 * mib / 512})
	d := openRW(t, img)
	defer d.Close()
	if err := Run(d, pl, Options{Verify: true, Tools: &fakeTools{}, Stop: func() bool { return true }}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readAt(t, img, 1*mib, 5*mib), data) {
		t.Fatal("Daten weichen ab")
	}
}

// Ein unlesbares Journal wird nicht überschrieben: Es ist vielleicht der einzige Weg zurück.
func TestRunKeepsBrokenJournal(t *testing.T) {
	img := mkImage(t, 16*mib, "label: gpt\nstart=2MiB, size=5MiB\n")
	pl := plan(t, img, Want{Index: 1, Start: 1 * mib / 512})
	before, _ := os.ReadFile(img)
	j := filepath.Join(t.TempDir(), "j.json")
	os.WriteFile(j, []byte(`{"plan":`), 0o600)
	d := openRW(t, img)
	defer d.Close()
	if err := Run(d, pl, Options{Journal: j, Verify: true, Tools: &fakeTools{}}); err == nil || !strings.Contains(err.Error(), "beschädigt") {
		t.Fatalf("erwartet: Journal beschädigt, bekam %v", err)
	}
	if b, _ := os.ReadFile(j); string(b) != `{"plan":` {
		t.Fatal("Journal überschrieben")
	}
	if after, _ := os.ReadFile(img); !bytes.Equal(before, after) {
		t.Fatal("Laufwerk verändert")
	}
}
