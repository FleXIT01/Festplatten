package app

// Zentrale 2.0 auf der Kommandozeile: Benutzer, Aufträge, Webhooks, Protokoll.

import (
	"fmt"
	"net"
	"os"
	"os/user"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/fleet"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// cliWho ist der Eintrag „wer“ im Protokoll für Änderungen über die Kommandozeile.
func cliWho() string {
	n := "Kommandozeile"
	if u, err := user.Current(); err == nil && u.Username != "" {
		n += " (" + u.Username + ")"
	}
	return n
}

func fleetUsers(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner der Zentrale")
	role := fs.String("rolle", "", "Rolle: verwaltung, techniker oder lesen")
	var cust multiFlag
	fs.Var(&cust, "kunde", "nur diese Kunden sehen (mehrfach möglich)")
	allCust := fs.Bool("alle-kunden", false, "wieder alle Kunden sehen")
	setPw := fs.Bool("kennwort", false, "Kennwort setzen (aus FPT_KENNWORT oder Eingabe)")
	totp := fs.Bool("zwei-faktor", false, "zweiten Faktor (Code-App) einrichten bzw. neu einrichten")
	noTotp := fs.Bool("ohne-zwei-faktor", false, "zweiten Faktor entfernen")
	api := fs.Bool("api-schluessel", false, "neuen API-Schlüssel erzeugen (der alte gilt dann nicht mehr)")
	lock := fs.Bool("sperren", false, "Benutzer sperren")
	unlock := fs.Bool("entsperren", false, "Benutzer entsperren")
	remove := fs.Bool("entfernen", false, "Benutzer löschen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	srv, err := fleet.Open(*dir)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		listFleetUsers(srv, *dir)
		return nil
	}
	name := strings.Join(pos, " ")
	if *remove {
		if err := srv.RemoveUser(name, cliWho()); err != nil {
			return err
		}
		ui.OK("Benutzer %q entfernt", name)
		return nil
	}
	ch := fleet.UserChange{Role: *role, NewTOTP: *totp, NoTOTP: *noTotp, NewAPIKey: *api}
	if len(cust) > 0 || *allCust {
		ch.SetCustomer, ch.Customers = true, []string(cust)
		if *allCust {
			ch.Customers = nil
		}
	}
	if *lock || *unlock {
		v := *lock
		ch.Disable = &v
	}
	_, exists := srv.User(name)
	if *setPw || (!exists && !*api) {
		pw := os.Getenv("FPT_KENNWORT")
		if pw == "" {
			pw = ui.ReadPassword(ui.T("Kennwort für ") + name + ": ")
			if pw2 := ui.ReadPassword(ui.T("Kennwort wiederholen: ")); pw2 != pw {
				return fmt.Errorf("Kennwörter stimmen nicht überein")
			}
		}
		ch.Password = pw
	}
	res, err := srv.SetUser(name, ch, cliWho())
	if err != nil {
		return err
	}
	showUserResult(res)
	return nil
}

// listFleetUsers zeigt die Benutzer der Zentrale als Tabelle.
func listFleetUsers(srv *fleet.Server, dir string) {
	us := srv.Users()
	ui.Header("Benutzer der Zentrale")
	if len(us) == 0 {
		ui.Info("noch keine Benutzer – anlegen: fpt fleet benutzer NAME --rolle verwaltung --dir %s", dir)
		return
	}
	var rows [][]string
	for _, u := range us {
		k := ui.T("alle")
		if len(u.Customers) > 0 {
			k = strings.Join(u.Customers, ", ")
		}
		var extra []string
		if u.TOTP != "" {
			extra = append(extra, ui.T("Code-App"))
		}
		if u.APIHash != "" {
			extra = append(extra, ui.T("API-Schlüssel"))
		}
		if u.Disabled {
			extra = append(extra, ui.T("gesperrt"))
		}
		rows = append(rows, []string{ui.Raw(u.Name), u.Role, ui.Raw(k), strings.Join(extra, ", ")})
	}
	ui.Table(os.Stdout, []string{"Name", "Rolle", "Kunden", "Anmeldung"}, rows)
}

// showUserResult meldet Anlage oder Änderung und zeigt neue Geheimnisse (nur jetzt sichtbar).
func showUserResult(res *fleet.UserResult) {
	if res.Created {
		ui.OK("Benutzer %q angelegt (Rolle %s)", res.User.Name, res.User.Role)
	} else {
		ui.OK("Benutzer %q geändert", res.User.Name)
	}
	if res.TOTPURI != "" {
		ui.Info("Code-App einrichten (z. B. Google Authenticator, Aegis, 2FAS): QR-Code scannen oder Schlüssel eintippen")
		if q, err := qr.Encode(res.TOTPURI); err == nil {
			ui.Printf("%s\n", q.Terminal())
		}
		ui.Printf("  %s\n", res.User.TOTP)
		ui.Warn("Der QR-Code wird nur jetzt angezeigt.")
	}
	if res.APIKey != "" {
		ui.Info("API-Schlüssel (nur jetzt sichtbar, als „Authorization: Bearer …“ senden):")
		ui.Printf("  %s\n", res.APIKey)
	}
}

func fleetJobs(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner der Zentrale")
	cust := fs.String("kunde", "", "Kunde des neuen Auftrags")
	title := fs.String("bezeichnung", "", "Bezeichnung (z. B. „40 Laptops Filiale Nord“)")
	exp := fs.Int("erwartet", 0, "erwartete Anzahl Laufwerke (für den Fortschritt)")
	note := fs.String("notiz", "", "Notiz")
	host := fs.String("host", "", "IP-Adresse der Zentrale für die Melde-Adresse (Standard: automatisch)")
	port := fs.Int("port", 8443, "Port der Zentrale")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	srv, err := fleet.Open(*dir)
	if err != nil {
		return err
	}
	if *cust == "" {
		js := srv.Jobs()
		ui.Header("Aufträge")
		if len(js) == 0 {
			ui.Info("noch keine Aufträge – anlegen: fpt fleet auftrag --kunde NAME --dir %s", *dir)
			return nil
		}
		var rows [][]string
		for _, j := range js {
			n := fmt.Sprint(j.Done)
			if j.Expected > 0 {
				n += fmt.Sprintf(" / %d", j.Expected)
			}
			rows = append(rows, []string{j.ID, ui.Raw(j.Customer), ui.Raw(j.Title), n, fmt.Sprint(j.OK), j.Created.Local().Format("02.01.2006")})
		}
		ui.Table(os.Stdout, []string{"Nr.", "Kunde", "Bezeichnung", "gemeldet", "erfolgreich", "angelegt"}, rows)
		return nil
	}
	j, err := srv.AddJob(*cust, *title, *note, *exp, cliWho())
	if err != nil {
		return err
	}
	ip := *host
	if ip == "" {
		ip = localIP()
	}
	ui.OK("Auftrag %s angelegt: %s – %s", j.ID, j.Customer, j.Title)
	ui.Info("Melde-Adresse des Auftrags:  fpt wipe GERÄT --report '%s'", srv.JobReportURL(net.JoinHostPort(ip, fmt.Sprint(*port)), j.ID))
	ui.Info("Netzwerkstart für diesen Auftrag: fpt fleet server … --auftrag %s", j.ID)
	return nil
}

func fleetHooks(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner der Zentrale")
	var cust multiFlag
	fs.Var(&cust, "kunde", "nur Zertifikate dieser Kunden melden (mehrfach möglich)")
	remove := fs.String("entfernen", "", "Webhook (Nummer) entfernen")
	test := fs.String("testen", "", "Test-Meldung an den Webhook (Nummer) senden")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	srv, err := fleet.Open(*dir)
	if err != nil {
		return err
	}
	switch {
	case *remove != "":
		if err := srv.RemoveWebhook(*remove, cliWho()); err != nil {
			return err
		}
		ui.OK("Webhook %s entfernt", *remove)
		return nil
	case *test != "":
		for _, h := range srv.Webhooks() {
			if h.ID == *test {
				ui.Info("sende Test an %s …", h.URL)
				if err := srv.Deliver(h, fleet.HookEvent{Event: "test", Time: time.Now().UTC()}); err != nil {
					return fmt.Errorf("Test fehlgeschlagen: %v", err)
				}
				ui.OK("Test zugestellt")
				return nil
			}
		}
		return fmt.Errorf("Webhook %q gibt es nicht", *test)
	case len(pos) == 0:
		hs := srv.Webhooks()
		ui.Header("Webhooks")
		if len(hs) == 0 {
			ui.Info("keine Webhooks – einrichten: fpt fleet webhook https://… --dir %s", *dir)
			return nil
		}
		var rows [][]string
		for _, h := range hs {
			k := ui.T("alle")
			if len(h.Customers) > 0 {
				k = strings.Join(h.Customers, ", ")
			}
			rows = append(rows, []string{h.ID, ui.Raw(h.URL), ui.Raw(k)})
		}
		ui.Table(os.Stdout, []string{"Nr.", "Adresse", "Kunden"}, rows)
		return nil
	}
	h, err := srv.AddWebhook(pos[0], cust, cliWho())
	if err != nil {
		return err
	}
	ui.OK("Webhook %s eingerichtet: %s", h.ID, h.URL)
	if strings.HasPrefix(h.URL, "http://") {
		ui.Warn("unverschlüsselt (http://) – nur im eigenen, abgetrennten Netz verwenden")
	}
	ui.Info("Geheimnis zum Prüfen der Signatur (X-FPT-Signatur = sha256=HMAC-SHA256 des Inhalts):")
	ui.Printf("  %s\n", h.Secret)
	ui.Info("Ausprobieren: fpt fleet webhook --testen %s --dir %s", h.ID, *dir)
	return nil
}

func fleetAudit(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner der Zentrale")
	check := fs.Bool("pruefen", false, "Hash-Kette prüfen")
	last := fs.Int("letzte", 30, "so viele Einträge anzeigen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	res, err := fleet.VerifyAudit(*dir)
	if err != nil {
		return err
	}
	ui.Header("Protokoll der Zentrale")
	es := res.Entries
	if *last > 0 && len(es) > *last {
		es = es[len(es)-*last:]
	}
	var rows [][]string
	for _, e := range es {
		rows = append(rows, []string{fmt.Sprint(e.N), e.Time.Local().Format("02.01.2006 15:04:05"), ui.Raw(e.Who), e.Action, ui.Raw(strings.TrimSpace(e.Object + " " + e.Details)), e.IP})
	}
	ui.Table(os.Stdout, []string{"Nr.", "Zeit", "Wer", "Aktion", "Was", "Adresse"}, rows)
	if !*check {
		return nil
	}
	if len(res.Problems) > 0 {
		for _, p := range res.Problems {
			ui.Err("%s", p)
		}
		return fmt.Errorf("Protokoll wurde verändert (Auffälligkeiten: %d)", len(res.Problems))
	}
	ui.OK("Hash-Kette intakt, Einträge: %d", len(res.Entries))
	ui.Info("Kontrollwert (notieren – damit fällt auch das Abschneiden der letzten Einträge auf): %s", res.Last)
	return nil
}
