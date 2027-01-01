package sysrepair

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/distro"
)

func TestFixClock(t *testing.T) {
	right := clockFloor.Add(1000 * time.Hour)
	for _, c := range []struct {
		name string
		now  time.Time
		date string
		want time.Time
	}{
		{"1970", time.Unix(40, 0), right.Format(http.TimeFormat), right},
		{"glaubhaft", clockFloor.Add(time.Hour), right.Format(http.TimeFormat), time.Time{}},
		{"Server geht selbst falsch", time.Unix(40, 0), time.Unix(0, 0).UTC().Format(http.TimeFormat), time.Time{}},
		{"Server nennt Unsinn", time.Unix(40, 0), "gestern", time.Time{}},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Date", c.date) }))
		old := clockServers
		clockServers = []string{s.URL}
		var got time.Time
		err := fixClock(&Options{Client: distro.NewClient()}, c.now, func(n time.Time) error { got = n; return nil })
		clockServers = old
		s.Close()
		if err != nil || !got.Equal(c.want) {
			t.Errorf("%s: %v %v, erwartet %v", c.name, got, err, c.want)
		}
	}
}
