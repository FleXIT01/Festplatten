package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/sanitize"
)

// chooseSanitize löst "auto" auf und prüft, ob das Verfahren jetzt laufen kann.
func chooseSanitize(caps *sanitize.Caps, method string, inf *disk.Info) (string, error) {
	if method == "auto" {
		if caps.Frozen(method) {
			for _, o := range caps.Options {
				if o.Available && o.Blocked != "" {
					return "", errors.New(o.Blocked)
				}
			}
		}
		if method = caps.Recommend; method == "" {
			return "", fmt.Errorf("Dieses Laufwerk hat kein nutzbares Löschverfahren in der Firmware. Zum Löschen das Laufwerk überschreiben: „Sicher löschen“ oder fpt wipe %s", inf.Path)
		}
	}
	_, err := sanitize.Usable(caps, method)
	return method, err
}

// thaw hebt die Sperre des BIOS mit einem Standby auf und öffnet das Laufwerk neu. Nach dem Aufwachen können Laufwerke
// anders heißen: Es muss dasselbe sein wie vorher, sonst wird nichts gelöscht.
func thaw(inf *disk.Info, forceSys bool, password string) (disk.Device, *sanitize.Caps, error) {
	if err := unfreezeDrive(inf.Path); err != nil {
		return noDevice{}, nil, err
	}
	d, now, err := openForWrite(inf.Path, forceSys, false)
	for i := 0; err != nil && i < 10; i++ { // manche Laufwerke brauchen nach dem Aufwachen ein paar Sekunden
		time.Sleep(thawRetry)
		d, now, err = openForWrite(inf.Path, forceSys, false)
	}
	if err != nil {
		return noDevice{}, nil, err
	}
	if now.Serial != inf.Serial || now.Size != inf.Size || now.Model != inf.Model {
		return d, nil, fmt.Errorf("nach dem Standby ist unter %s ein anderes Laufwerk angeschlossen – es wurde nichts gelöscht", inf.Path)
	}
	caps, err := detectUnlocked(d, password)
	return d, caps, err
}

// detectUnlocked ermittelt die Löschverfahren und hebt vorher eine Kennwortsperre auf, soweit das geht.
func detectUnlocked(d disk.Device, password string) (*sanitize.Caps, error) {
	caps, err := sanitize.Detect(d)
	if err != nil {
		return nil, err
	}
	return sanitize.Unlock(d, caps, password)
}

var thawRetry = time.Second

// noDevice: nichts mehr zu schließen.
type noDevice struct{ disk.Device }

func (noDevice) Close() error { return nil }

func unfreezeDrive(path string) error {
	if simEnabled(path) { // nie den echten Rechner in den Standby schicken
		simMu.Lock()
		defer simMu.Unlock()
		if s := simDrives[path]; s != nil && !s.FrozenForever {
			s.Frozen = false
		}
		return nil
	}
	return sanitize.Unfreeze(5)
}
