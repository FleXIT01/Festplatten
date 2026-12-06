package app

import (
	"testing"
	"time"
)

// Edge unter Windows übergibt das Fenster einem eigenen Prozess (Neustart ohne Administratorrechte);
// dann entscheiden die Lebenszeichen der Seite, ob sie geschlossen wurde.
func TestPageGone(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	ms := func(d time.Duration) int64 { return start.Add(d).UnixMilli() }
	at := func(d time.Duration) time.Time { return start.Add(d) }
	cases := []struct {
		name     string
		now      time.Time
		lastBeat int64
		byeAt    int64
		beats    int32
		want     bool
	}{
		{"gerade geöffnet, noch kein Lebenszeichen", at(30 * time.Second), ms(0), 0, 0, false},
		{"Seite meldet sich nie", at(121 * time.Second), ms(0), 0, 0, true},
		{"offen, regelmäßige Lebenszeichen", at(10 * time.Minute), ms(10*time.Minute - 20*time.Second), 0, 30, false},
		{"geschlossen, bye vor 3 s – noch warten", at(63 * time.Second), ms(40 * time.Second), ms(60 * time.Second), 3, false},
		{"geschlossen, bye vor 9 s", at(69 * time.Second), ms(40 * time.Second), ms(60 * time.Second), 3, true},
		{"neu geladen: bye, danach Lebenszeichen", at(90 * time.Second), ms(61 * time.Second), ms(60 * time.Second), 4, false},
		{"bye in derselben Millisekunde wie Lebenszeichen zählt als geschlossen", at(70 * time.Second), ms(60 * time.Second), ms(60 * time.Second), 4, true},
		{"Browser abgestürzt (kein bye): nach 3 min", at(4 * time.Minute), ms(50 * time.Second), 0, 3, true},
		{"Browser abgestürzt: vor 2 min noch nicht", at(170 * time.Second), ms(50 * time.Second), 0, 3, false},
	}
	for _, c := range cases {
		if got := pageGone(c.now, start, c.lastBeat, c.byeAt, c.beats); got != c.want {
			t.Errorf("%s: pageGone = %v, erwartet %v", c.name, got, c.want)
		}
	}
}
