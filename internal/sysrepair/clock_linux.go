package sysrepair

import (
	"fmt"
	"syscall"
	"time"
)

// Ein Raspberry Pi hat meist keine eigene Uhr und beginnt nach jedem Einschalten im Jahr 1970. Dann gelten die Paketquellen
// als „noch nicht gültig“, und sichere Verbindungen scheitern.

// clockFloor: Früher kann es nicht sein, da gab es dieses Programm noch nicht.
var clockFloor = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// clockServers werden unverschlüsselt gefragt, denn mit falscher Uhr klappt nichts anderes. Gefährlich ist das nicht: Die
// Pakete schützt ihre Unterschrift.
var clockServers = []string{"http://deb.debian.org/", "http://ports.ubuntu.com/", "http://archive.raspberrypi.com/"}

func setClock(t time.Time) error {
	v := syscall.NsecToTimeval(t.UnixNano())
	return syscall.Settimeofday(&v)
}

// fixClock stellt eine offensichtlich falsche Uhr. Eine glaubhafte rührt es nicht an. Ohne Internet bleibt sie, wie sie ist,
// manche Reparaturen gehen trotzdem.
func fixClock(o *Options, now time.Time, set func(time.Time) error) error {
	if !now.Before(clockFloor) {
		return nil
	}
	for _, s := range clockServers {
		t, err := o.Client.ServerTime(s)
		if err != nil || t.Before(clockFloor) {
			continue
		}
		if err := set(t); err != nil {
			return fmt.Errorf("Uhr stellen: %w", err)
		}
		o.log("Die Uhr dieses Rechners ging falsch. Ich habe sie nach dem Internet gestellt.")
		return nil
	}
	return nil
}
