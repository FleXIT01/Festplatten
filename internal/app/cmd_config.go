package app

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "config", aliases: []string{"einstellungen"}, group: "Werkzeuge",
		short: "Dauerhafte Einstellungen (Bearbeiter, Organisation, Firmenlogo, Zertifikatsordner, Zentrale)",
		usage: `config                         (aktuelle Einstellungen anzeigen)
       config set SCHLÜSSEL WERT       (operator, org, cert-dir, report, update-url, tsa, nachweis)
       config logo BILDDATEI           (Firmenlogo fürs Zertifikat setzen; ""=entfernen)
       Diese Werte sind die Vorgaben für alle Befehle; --operator usw. überschreiben sie einmalig.`,
		run: cmdConfig})
}

func cmdConfig(args []string) error {
	c := find("config")
	fs := flags(c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	cfg := config.Load()
	if len(pos) == 0 {
		ui.Header("Einstellungen")
		ui.Printf("  Datei: %s\n", config.Path())
		for _, kv := range cfg.Masked() {
			ui.Printf("  %-18s %s\n", kv[0]+":", kv[1])
		}
		return nil
	}
	switch pos[0] {
	case "set":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		if err := cfg.Set(pos[1], pos[2]); err != nil {
			return err
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		ui.OK("Gespeichert: %s = %s", pos[1], pos[2])
	case "logo":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		if err := cfg.SetLogo(pos[1]); err != nil {
			return err
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		if pos[1] == "" {
			ui.OK("Logo entfernt")
		} else {
			ui.OK("Logo gesetzt (erscheint auf Zertifikaten und Berichten)")
		}
	default:
		return fmt.Errorf("unbekannter Unterbefehl %q (set, logo)", pos[0])
	}
	return nil
}
