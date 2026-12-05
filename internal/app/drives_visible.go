package app

import (
	"os"

	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
)

// showVirtualDrives: Sollen Loop-/Snap-Geräte und eingehängte Abbilder in Laufwerkslisten erscheinen?
// Standard nein; FPT_SHOW_VIRTUAL=ja bzw. „fpt config set show-virtual ja“ schaltet sie dauerhaft zu.
func showVirtualDrives() bool {
	if v := os.Getenv("FPT_SHOW_VIRTUAL"); v != "" {
		b, _ := config.ParseBool(v)
		return b
	}
	return config.Load().ShowVirtual
}

// listDrives liefert die Laufwerke für Übersichten und Auswahllisten: echte Laufwerke zuerst,
// virtuelle nur mit all oder per Einstellung. hidden zählt die ausgeblendeten.
func listDrives(all bool) (shown []disk.Info, hidden int, err error) {
	list, err := disk.List()
	if err != nil {
		return nil, 0, err
	}
	shown, hidden = disk.Visible(list, all || showVirtualDrives())
	return shown, hidden, nil
}
