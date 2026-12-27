package app

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "opal", aliases: []string{"sed"}, group: "Sicher löschen",
		short: "Selbstverschlüsselnde Laufwerke (TCG Opal/Pyrite/Enterprise): Status, Entsperren, PSID-Werksreset",
		usage: `opal GERÄT                         (Status: Profil, gesperrt?, Shadow-MBR)
       opal GERÄT --unlock [--user Admin1] [--range all|0,1] [--hash auto|sedutil|raw]
                                          (mit Kennwort entsperren und Shadow-MBR ausblenden –
                                           Kennwort: verdeckte Eingabe oder FPT_OPAL_PASSWORD)
       opal GERÄT --lock …                (wieder sperren)
       opal GERÄT --psid-revert PSID      (Werksreset mit der aufgedruckten 32-stelligen PSID:
                                           löscht ALLE Daten kryptografisch und entfernt Passwörter –
                                           rettet gesperrte Laufwerke mit vergessenem Passwort)`, run: cmdOpal})
}

func cmdOpal(args []string) error {
	c := find("opal")
	fs := flags(c)
	psid := fs.String("psid-revert", "", "PSID vom Etikett")
	unlock := fs.Bool("unlock", false, "mit Kennwort entsperren")
	lock := fs.Bool("lock", false, "mit Kennwort sperren")
	user := fs.String("user", "Admin1", "Opal-Benutzer (Admin1…4, User1…32)")
	rng := fs.String("range", "all", "Sperrbereiche: all oder Liste, z. B. 0,1 (0 = global)")
	hash := fs.String("hash", "auto", "Kennwortkodierung: auto (sedutil, dann raw), sedutil, raw")
	keepMBR := fs.Bool("keep-mbr", false, "Shadow-MBR nicht ausblenden")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	adminHint()
	if *unlock || *lock {
		return opalUnlock(pos[0], *lock, *user, *rng, *hash, *keepMBR)
	}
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
		ui.Printf("  Profil:          %s (über %s)\n  ComID:           0x%04X\n  Sperrfunktion:   %s\n  Sperre aktiv:    %s\n  Gesperrt:        %s\n  Verschlüsselung: %s\n  Shadow-MBR:      %s\n",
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
	if err := sanitize.CheckWholeDrive(d); err != nil {
		return err
	}
	ui.Printf("  Ziel: %s\n", describe(inf))
	if !ui.ConfirmDestructive("LÖSCHEN", "PSID-Werksreset: Laufwerksschlüssel wird vernichtet, alle Daten sind unwiederbringlich weg") {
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

func opalUnlock(dev string, lock bool, user, rng, hash string, keepMBR bool) error {
	d, err := disk.Open(dev, disk.OpenOptions{Write: true})
	if err != nil {
		return err
	}
	defer d.Close()
	o := ata.OpalUnlockOptions{User: user, Hash: hash, Lock: lock, KeepMBR: keepMBR}
	if rng != "all" && rng != "" {
		o.Ranges = []int{}
		for _, f := range strings.Split(rng, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil || n < 0 || n > 255 {
				return fmt.Errorf("ungültiger Sperrbereich %q", f)
			}
			o.Ranges = append(o.Ranges, n)
		}
	}
	o.Password = os.Getenv("FPT_OPAL_PASSWORD")
	if o.Password == "" {
		o.Password = ui.ReadPassword(ui.Tf("Opal-Kennwort für %s: ", user))
	}
	if o.Password == "" {
		return fmt.Errorf("kein Kennwort angegeben")
	}
	ui.Warn("Jeder Fehlversuch zählt gegen die Sperrgrenze des Laufwerks (danach Stromzyklus nötig).")
	res, err := ata.OpalUnlock(d, o)
	if err != nil {
		if res != nil && res.Attempts > 1 {
			ui.Info("Versuchte Kennwortkodierungen: %d (sedutil-Hash und Klartext).", res.Attempts)
		}
		return err
	}
	verb := "Entsperrt"
	if lock {
		verb = "Gesperrt"
	}
	names := make([]string, len(res.Ranges))
	for i, r := range res.Ranges {
		names[i] = map[bool]string{true: "global", false: "Bereich " + strconv.Itoa(r)}[r == 0]
	}
	ui.OK("%s: %s (Kennwortkodierung: %s)", verb, strings.Join(names, ", "), res.Hash)
	if res.MBRDone {
		if lock {
			ui.Info("Shadow-MBR wieder aktiv.")
		} else {
			ui.Info("Shadow-MBR ausgeblendet – die echten Daten sind jetzt sichtbar.")
		}
	}
	if !lock {
		_ = disk.RereadPartitions(d)
		ui.Info("Die Sperre gilt bis zum nächsten Stromverlust. Jetzt z. B.: fpt image create %s sicherung.img.gz", dev)
	}
	return nil
}
