package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "opal", aliases: []string{"sed"}, group: "Sicher löschen",
		short: "Selbstverschlüsselnde Laufwerke (TCG Opal/Pyrite/Enterprise): Status, PSID-Werksreset",
		usage: `opal GERÄT                         (Status: Profil, gesperrt?, Shadow-MBR)
       opal GERÄT --psid-revert PSID      (Werksreset mit der aufgedruckten 32-stelligen PSID:
                                           löscht ALLE Daten kryptografisch und entfernt Passwörter –
                                           rettet gesperrte Laufwerke mit vergessenem Passwort)`, run: cmdOpal})
}

func cmdOpal(args []string) error {
	c := find("opal")
	fs := flags(c)
	psid := fs.String("psid-revert", "", "PSID vom Etikett")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	adminHint()
	if *psid == "" {
		d, err := disk.Open(pos[0], disk.OpenOptions{})
		if err != nil {
			return err
		}
		defer d.Close()
		inf, err := ata.OpalDiscovery(d)
		if err != nil {
			return err
		}
		ui.Header("TCG-Sicherheitsprofil")
		fmt.Printf("  Profil:          %s (über %s)\n  ComID:           0x%04X\n  Sperrfunktion:   %s\n  Sperre aktiv:    %s\n  Gesperrt:        %s\n  Verschlüsselung: %s\n  Shadow-MBR:      %s\n",
			strings.Join(inf.SSC, ", "), strings.ToUpper(inf.Transport), inf.BaseComID, jaNein(inf.LockingSupport), jaNein(inf.LockingEnabled),
			map[bool]string{true: ui.Red("JA"), false: "nein"}[inf.Locked], jaNein(inf.MediaEncrypt), jaNein(inf.MBREnabled))
		if inf.Locked {
			ui.Warn("Laufwerk ist gesperrt. Ohne Passwort hilft nur der PSID-Werksreset (Datenverlust): fpt opal %s --psid-revert PSID", pos[0])
		}
		return nil
	}
	d, inf, err := openForWrite(pos[0], false, false)
	if err != nil {
		return err
	}
	defer d.Close()
	fmt.Println("  Ziel: " + describe(inf))
	if !ui.ConfirmDestructive("PSID-Werksreset: Laufwerksschlüssel wird vernichtet, alle Daten sind unwiederbringlich weg", "LÖSCHEN") {
		return fmt.Errorf("abgebrochen")
	}
	if err := ata.PSIDRevert(d, *psid); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	ui.OK("PSID-Revert erfolgreich – Laufwerk ist im Werkszustand (kryptografisch gelöscht, entsperrt).")
	_ = getCert
	return nil
}
