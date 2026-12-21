package app

import (
	"os"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/fleet"
	"github.com/flexit01/festplatten/internal/ui"
)

// liveReport meldet den Fortschritt einer Löschung an die Zentrale (Live-Ansicht). Fehler
// beim Melden stören die Löschung nie – die Zentrale ist nur Zuschauer.
type liveReport struct {
	url  string
	base fleet.Progress
	prog *ui.Progress
	stop chan struct{}
	wg   sync.WaitGroup
}

var liveInterval = 5 * time.Second

func startLiveReport(url, device, model, serial, customer string, p *ui.Progress) *liveReport {
	host, _ := os.Hostname()
	lr := &liveReport{url: url, prog: p, stop: make(chan struct{}),
		base: fleet.Progress{Station: host, Device: device, Model: model, Serial: serial, Customer: customer}}
	lr.wg.Add(1)
	go func() {
		defer lr.wg.Done()
		t := time.NewTicker(liveInterval)
		defer t.Stop()
		lr.send("laeuft", "")
		for {
			select {
			case <-lr.stop:
				return
			case <-t.C:
				lr.send("laeuft", "")
			}
		}
	}()
	return lr
}

func (lr *liveReport) send(state, msg string) {
	pr := lr.base
	label, done, total, rate, eta, _ := lr.prog.Snapshot()
	pr.Stage, pr.Done, pr.Total, pr.Rate, pr.ETA, pr.State = label, done, total, rate, int64(eta/time.Second), state
	if pr.Total > 0 && pr.Done > pr.Total {
		pr.Done = pr.Total
	}
	if msg != "" {
		pr.Stage = msg
	}
	_ = fleet.SendProgress(lr.url, pr)
}

func (lr *liveReport) finish(ok bool, msg string) {
	close(lr.stop)
	lr.wg.Wait()
	if ok {
		lr.send("fertig", "")
	} else {
		lr.send("fehler", msg)
	}
}
