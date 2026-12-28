package disk

import "testing"

// Nur das erste abgesteckte Laufwerk zählt, der Haken läuft einmal, und danach ist der Vermerk wieder leer.
func TestWatchLost(t *testing.T) {
	n := 0
	done := WatchLost(func() { n++ })
	NoteLost("a")
	NoteLost("b")
	if p := done(); p != "a" || n != 1 {
		t.Fatalf("%q, %d", p, n)
	}
	NoteLost("c") // niemand beobachtet: kein Haken
	if p := WatchLost(nil)(); p != "" || n != 1 {
		t.Fatalf("%q, %d", p, n)
	}
}

// Ein Mitglied, das der Aufrufer ausgleichen kann, hält nichts an.
func TestTolerate(t *testing.T) {
	d := &dev{watch: true}
	Tolerate(d)
	if d.watch {
		t.Fatal("wird noch beobachtet")
	}
}
