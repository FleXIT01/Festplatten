package app

import (
	"testing"
	"time"
)

// Standby: Die Uhr springt zwischen zwei Prüfungen. Die Zeiten sind vorgegeben, nichts wird wirklich schlafen
// geschickt.

// sleeper: ein übergebenes Fenster (Edge unter Windows), dessen Seite sich bei t0 zuletzt gemeldet hat.
func sleeper(t *testing.T, t0 time.Time) *guiWindow {
	n := 0
	w := testWindow(t, &n, make(chan struct{}))
	w.handedOff = true
	w.started = t0.Add(-time.Hour)
	w.s.beats = 5
	w.s.lastBeat.Store(t0.UnixMilli())
	return w
}

// checks prüft wie wait() jede Sekunde von from bis to und meldet, wann die Seite als geschlossen galt.
func checks(w *guiWindow, t0 time.Time, from, to time.Duration) (time.Duration, bool) {
	for at := from; at <= to; at += time.Second {
		if closed, _ := w.pageClosed(t0.Add(at)); closed {
			return at, true
		}
	}
	return 0, false
}

func TestNachStandbyNichtSofortBeenden(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := sleeper(t, t0)
	if at, closed := checks(w, t0, 0, 5*time.Second); closed {
		t.Fatalf("schon vor dem Standby beendet (%s)", at)
	}
	// eine Stunde Standby: nach dem Aufwachen noch einmal die vollen 3 Minuten
	if at, closed := checks(w, t0, time.Hour, time.Hour+2*time.Minute+55*time.Second); closed {
		t.Fatalf("%s nach dem Aufwachen beendet", at-time.Hour)
	}
	// meldet sich die Seite auch dann nicht, ist trotzdem Schluss
	if _, closed := checks(w, t0, time.Hour+2*time.Minute+56*time.Second, time.Hour+3*time.Minute+10*time.Second); !closed {
		t.Error("läuft nach dem Aufwachen ohne Seite ewig weiter")
	}
}

// Seite hatte sich noch nie gemeldet (Start, dann gleich Standby): wieder volle 2 Minuten.
func TestStandbyVorDemErstenLebenszeichen(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := sleeper(t, t0)
	w.handedOff, w.started, w.s.beats = false, t0, 0
	checks(w, t0, 0, 3*time.Second)
	if at, closed := checks(w, t0, time.Hour, time.Hour+110*time.Second); closed {
		t.Errorf("%s nach dem Aufwachen beendet", at-time.Hour)
	}
}

// Fenster zugemacht und gleich darauf Standby: Die Abmeldung gilt weiter.
func TestStandbyNachDemSchliessen(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := sleeper(t, t0)
	checks(w, t0, 0, 2*time.Second)
	w.s.byeAt.Store(t0.Add(3 * time.Second).UnixMilli())
	if _, closed := checks(w, t0, time.Hour, time.Hour+2*time.Second); !closed {
		t.Error("geschlossenes Fenster nach dem Standby vergessen")
	}
}

// Standby kurz nach der Übergabe des Fensters: closedEarly darf nicht gleich zuschlagen.
func TestStandbyNachDerUebergabe(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := sleeper(t, t0)
	w.handoffAt = t0.UnixMilli()
	w.s.lastReq.Store(t0.UnixMilli())
	checks(w, t0, 0, 2*time.Second)
	if at, closed := checks(w, t0, time.Hour, time.Hour+time.Minute); closed {
		t.Errorf("%s nach dem Aufwachen beendet", at-time.Hour)
	}
}

// Ein kurzer Hänger ist kein Standby: Die 3 Minuten laufen weiter.
func TestKurzerHaengerIstKeinStandby(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := sleeper(t, t0)
	checks(w, t0, 0, 170*time.Second)
	if _, closed := checks(w, t0, 178*time.Second, 185*time.Second); !closed {
		t.Error("8 Sekunden Lücke haben die Frist neu gestartet")
	}
}

// Meldet die Seite vor dem Einschlafen „ich schlafe“, wartet fpt 4 Stunden statt 3 Minuten; sonst bleibt alles gleich.
func TestSchlafendesFenster(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := sleeper(t, t0)
	w.s.sleepAt.Store(t0.Add(time.Second).UnixMilli())
	if at, closed := checks(w, t0, 0, 4*time.Hour); closed {
		t.Fatalf("schlafendes Fenster nach %s beendet", at)
	}
	if _, closed := checks(w, t0, 4*time.Hour+time.Second, 4*time.Hour+5*time.Second); !closed {
		t.Error("läuft mit schlafendem Fenster ewig weiter")
	}

	// ohne Meldung: 3 Minuten
	w = sleeper(t, t0)
	if at, closed := checks(w, t0, 0, 5*time.Minute); !closed || at > 3*time.Minute+time.Second {
		t.Errorf("ohne Meldung: %v nach %s", closed, at)
	}

	// aufgewacht (Lebenszeichen nach der Meldung): wieder 3 Minuten
	w = sleeper(t, t0)
	w.s.sleepAt.Store(t0.Add(time.Second).UnixMilli())
	checks(w, t0, 0, time.Hour)
	w.s.lastBeat.Store(t0.Add(time.Hour).UnixMilli())
	if at, closed := checks(w, t0, time.Hour+time.Second, time.Hour+5*time.Minute); !closed || at > time.Hour+3*time.Minute+time.Second {
		t.Errorf("nach dem Aufwachen: %v nach %s", closed, at)
	}

	// Abmeldung: auch bei schlafendem Fenster nach rund 8 Sekunden
	w = sleeper(t, t0)
	w.s.sleepAt.Store(t0.Add(time.Second).UnixMilli())
	w.s.byeAt.Store(t0.Add(2 * time.Second).UnixMilli())
	if at, closed := checks(w, t0, 0, time.Minute); !closed || at > 11*time.Second {
		t.Errorf("Abmeldung: %v nach %s", closed, at)
	}

	// Gleich nach der Übergabe eingeschlafen: nicht als „gleich wieder zugemacht“ werten
	w = sleeper(t, t0)
	w.handoffAt = t0.UnixMilli()
	w.s.sleepAt.Store(t0.Add(time.Second).UnixMilli())
	if at, closed := checks(w, t0, 0, time.Minute); closed {
		t.Errorf("nach der Übergabe schlafend: beendet nach %s", at)
	}

	// Standby bei schlafendem Fenster: danach wieder die lange Zeit
	w = sleeper(t, t0)
	w.s.sleepAt.Store(t0.Add(time.Second).UnixMilli())
	checks(w, t0, 0, time.Minute)
	if at, closed := checks(w, t0, 10*time.Hour, 13*time.Hour); closed {
		t.Errorf("Standby mit schlafendem Fenster: beendet nach %s", at-10*time.Hour)
	}
}
