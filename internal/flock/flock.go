// Package flock sperrt eine Datei prozessübergreifend – für Protokolle, die als Kette fortgeschrieben
// werden (Fallakte, Zertifikats-Prüfkette): Lesen des letzten Glieds, Anhängen und Speichern müssen
// als Einheit laufen, auch wenn mehrere fpt-Prozesse gleichzeitig arbeiten.
package flock

import (
	"fmt"
	"time"
)

// Timeout: so lange wird auf die Sperre gewartet (die Einträge selbst dauern Millisekunden).
var Timeout = 60 * time.Second

// Lock sperrt path (Sperrdatei, wird bei Bedarf angelegt) und liefert die Freigabe.
func Lock(path string) (unlock func(), err error) {
	deadline := time.Now().Add(Timeout)
	for {
		u, ok, err := tryLock(path)
		if err != nil {
			return nil, err
		}
		if ok {
			return u, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s ist gesperrt – ein anderer fpt-Vorgang schreibt gerade (nach %v aufgegeben)", path, Timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
