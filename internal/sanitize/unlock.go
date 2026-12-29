package sanitize

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// tempPassword setzt fpt für die Dauer eines Security Erase, das verlangt der Befehl. Fällt dabei der Strom aus,
// bleibt das Laufwerk damit gesperrt.
const tempPassword = "fpt"

const lockedText = "Laufwerk ist mit einem Kennwort gesperrt – das Kennwort mit --password angeben"

// Unlock öffnet ein mit Kennwort gesperrtes Laufwerk, damit es gelöscht werden kann. Ohne Angabe versucht es genau
// einmal das Kennwort, das fpt selbst setzt (Laufwerke erlauben nur wenige Versuche), und entfernt es dann ganz.
// Passt es nicht, bleibt alles, wie es war. Sonst ist nichts zu tun.
func Unlock(d disk.Device, c *Caps, password string) (*Caps, error) {
	if c.Identify == nil {
		return c, nil
	}
	sec := c.Identify.Security
	if !sec.Locked || sec.Frozen || sec.CountExpired {
		return c, nil
	}
	if password != "" {
		if err := ata.SecurityUnlock(d, password, false); err != nil {
			return c, fmt.Errorf("das Laufwerk ist gesperrt und nimmt dieses Kennwort nicht an: %v", err)
		}
		ui.Info("Laufwerk entsperrt")
		return Detect(d)
	}
	if ata.SecurityUnlock(d, tempPassword, false) != nil {
		return c, nil
	}
	if err := ata.SecurityDisablePassword(d, tempPassword, false); err != nil {
		return c, fmt.Errorf("das Laufwerk ist entsperrt, aber das Kennwort „%s“ ließ sich nicht entfernen: %v", tempPassword, err)
	}
	ui.Info("Das Laufwerk war noch von einer unterbrochenen Löschung gesperrt – die Sperre ist aufgehoben")
	return Detect(d)
}
