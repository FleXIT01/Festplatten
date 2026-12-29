package app

import (
	"fmt"
	"os"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/ui"
)

// ready prüft vor dem Löschen, ob sich das Zertifikat danach überhaupt speichern lässt. Sonst wäre das Laufwerk
// gelöscht und der Nachweis dafür nicht mehr zu bekommen.
func (m certMeta) ready() error {
	if m.dir == "" {
		return nil
	}
	err := os.MkdirAll(m.dir, 0o755)
	if err == nil {
		var f *os.File
		if f, err = os.CreateTemp(m.dir, ".fpt-probe-"); err == nil {
			_, err = f.Write(make([]byte, 64<<10)) // so groß wie ein Zertifikat: auch ein voller Ordner fällt auf
			if e := f.Close(); err == nil {
				err = e
			}
			_ = os.Remove(f.Name())
		}
	}
	if err == nil {
		_, err = cert.LoadOrCreateKey()
	}
	if err != nil {
		return fmt.Errorf("Nichts gelöscht: Das Zertifikat ließe sich nicht speichern (%v). Anderen Ordner wählen (--cert-dir) oder ohne Zertifikat starten (--no-cert)", err)
	}
	return nil
}

// certLost ergänzt das Ergebnis eines Auftrags: Hat er geklappt und nur das Zertifikat nicht, ist das trotzdem ein
// Fehler – aber einer, der sagt, dass nichts wiederholt werden muss.
func certLost(result, certErr error) error {
	if result != nil || certErr == nil {
		return result
	}
	return fmt.Errorf("%s", certLostText(certErr))
}

func certLostText(err error) string {
	return ui.Tf("Der Auftrag selbst ist erledigt, aber das Zertifikat ließ sich nicht speichern: %v", err)
}
