package app

import (
	"encoding/json"
	"fmt"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/mobile"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "mobile", aliases: []string{"handy", "phone"}, group: "Sicher löschen",
		short: "Smartphones (Android/iPhone): erkennen, sichern, löschen mit Zertifikat",
		usage: `mobile list | mobile info [ID] | mobile backup [ID] --out ORDNER | mobile wipe [ID] [--cert-dir DIR]
       Android über adb (USB-Debugging), iPhone/iPad über libimobiledevice. Ohne Root/Jailbreak arbeitet fpt
       auf Dateiebene (Sichern) bzw. über den Werksreset (Löschen). Verschlüsselte Geräte (heute die Regel)
       werden beim Werksreset kryptografisch gelöscht (NIST „Purge“).`,
		run: cmdMobile})
}

func cmdMobile(args []string) error {
	c := find("mobile")
	fs := flags(c)
	out := fs.String("out", "", "Zielordner für die Sicherung")
	asJSON := fs.Bool("json", false, "Ausgabe als JSON")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	id := ""
	if len(pos) > 1 {
		id = pos[1]
	}
	switch pos[0] {
	case "list", "liste":
		return mobileList(*asJSON)
	case "info":
		return mobileInfo(id, *asJSON)
	case "backup", "sichern":
		if *out == "" {
			return fmt.Errorf("--out ORDNER angeben")
		}
		return mobileBackup(id, *out)
	case "wipe", "loeschen", "löschen":
		return mobileWipe(id, getCert)
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (list, info, backup, wipe)", pos[0])
}

// pickPhone sucht das Gerät mit dieser ID. Ohne ID muss genau eines angeschlossen sein.
func pickPhone(id string) (*mobile.Phone, error) {
	phones, _ := mobile.Detect()
	if id != "" {
		for i := range phones {
			if phones[i].ID == id {
				return &phones[i], nil
			}
		}
		return nil, fmt.Errorf("Gerät %q nicht gefunden", id)
	}
	if len(phones) == 0 {
		return nil, noPhonesErr()
	}
	if len(phones) > 1 {
		var ids []string
		for _, p := range phones {
			ids = append(ids, p.ID)
		}
		return nil, fmt.Errorf("mehrere Geräte – ID angeben: %s", strings.Join(ids, ", "))
	}
	return &phones[0], nil
}

func mobileList(asJSON bool) error {
	phones, _ := mobile.Detect()
	if asJSON {
		b, _ := json.Marshal(phones)
		ui.Printf("%s\n", b)
		return nil
	}
	if len(phones) == 0 {
		return noPhonesErr()
	}
	ui.Header("Angeschlossene Smartphones")
	var rows [][]string
	for _, p := range phones {
		rows = append(rows, []string{p.ID, p.Platform, p.Model, p.State})
	}
	ui.Table(nil, []string{"ID", "Plattform", "Modell", "Zustand"}, rows)
	return nil
}

func mobileInfo(id string, asJSON bool) error {
	p, err := pickPhone(id)
	if err != nil {
		return err
	}
	if err := mobile.Info(p); err != nil {
		return err
	}
	if asJSON {
		b, _ := json.Marshal(p)
		ui.Printf("%s\n", b)
		return nil
	}
	ui.Header(p.Vendor + " " + p.Model)
	ui.Printf("  Plattform:       %s\n  ID/Seriennummer: %s\n  Betriebssystem:  %s\n", p.Platform, firstNonEmptyS(p.Serial, p.ID), p.OSVersion)
	if p.IMEI != "" {
		ui.Printf("  IMEI:            %s\n", p.IMEI)
	}
	ui.Printf("  Verschlüsselt:   %s\n", firstNonEmptyS(p.Encrypted, ui.N("unbekannt")))
	if len(p.Accounts) > 0 {
		ui.Printf("  Konten:          %s\n", strings.Join(p.Accounts, ", "))
		ui.Warn("Vor dem Löschen abmelden (Google-/Apple-Konto), sonst Aktivierungs-/FRP-Sperre.")
	}
	return nil
}

func mobileBackup(id, out string) error {
	p, err := pickPhone(id)
	if err != nil {
		return err
	}
	_ = mobile.Info(p)
	ui.Header(ui.Tf("Sicherung %s", p.Model))
	ui.Info("Sichere Nutzerdaten nach %s … (am Telefon den Dateizugriff erlauben)", out)
	res, err := mobile.Backup(p, out)
	if err != nil {
		return err
	}
	for _, l := range res.Log {
		ui.Info("%s", l)
	}
	ui.OK("Sicherung fertig: Dateien: %d, %s in %s", res.Files, ui.SI(res.Bytes), res.Dir)
	return nil
}

func mobileWipe(id string, getCert func() certMeta) error {
	p, err := pickPhone(id)
	if err != nil {
		return err
	}
	_ = mobile.Info(p)
	ui.Header("Smartphone löschen")
	ui.Printf("  %s %s (%s, %s)\n", p.Vendor, p.Model, p.OSVersion, p.Platform)
	if len(p.Accounts) > 0 {
		ui.Warn("Angemeldete Konten: %s – vorher abmelden (Aktivierungssperre)!", strings.Join(p.Accounts, ", "))
	}
	if err := getCert().ready(); err != nil {
		return err
	}
	if !ui.ConfirmDestructive("LÖSCHEN", "ALLE Daten auf %s werden gelöscht", p.Model) {
		return fmt.Errorf("abgebrochen")
	}
	res, err := mobile.Wipe(p)
	if err != nil {
		return err
	}
	for _, l := range res.Log {
		ui.Info("%s", l)
	}
	certErr := writeMobileCert(getCert(), p, res)
	if res.Manual {
		ui.Warn("Am Gerät bestätigen/abschließen. Danach: fpt mobile info %s prüft den Zustand.", p.ID)
	} else {
		ui.OK("Werksreset ausgelöst – das Gerät startet neu und ist danach leer.")
	}
	return certLost(nil, certErr)
}

func noPhonesErr() error {
	var miss []string
	miss = append(miss, mobile.MissingTools("android")...)
	miss = append(miss, mobile.MissingTools("ios")...)
	if len(miss) > 0 {
		return fmt.Errorf("kein Smartphone gefunden. Fehlende Werkzeuge: %s. Android: USB-Debugging einschalten; iPhone: entsperren und „Vertrauen“ bestätigen", strings.Join(miss, "; "))
	}
	return fmt.Errorf("kein Smartphone gefunden – anschließen, entsperren, bei Android USB-Debugging einschalten, bei iPhone „Vertrauen“ bestätigen")
}

func writeMobileCert(m certMeta, p *mobile.Phone, res *mobile.WipeResult) error {
	pl := cert.NewPayload("mobile-wipe", "Festplatten-Toolkit", fpt.Version)
	pl.Device = &cert.DeviceSection{Path: p.ID, Model: p.Model, Serial: firstNonEmptyS(p.Serial, p.ID), MediaType: "Smartphone (" + p.Platform + ")", Transport: p.Platform}
	nist := "Clear"
	if res.Encrypted {
		nist = "Purge (kryptografisch – Datenschlüssel verworfen)"
	}
	pl.Standard = res.Method + ", NIST SP 800-88 " + nist
	pl.Compliance = &cert.Compliance{Level: levelOf(nist), Technique: "Werksreset", NIST: cert.NISTRef,
		Note: "Einstufung nach Herstellerangabe zum Werksreset; IEEE 2883 legt für Smartphones kein eigenes Verfahren fest"}
	if res.Encrypted {
		pl.Compliance.Technique = "Cryptographic Erase (Werksreset, Datenschlüssel verworfen)"
	}
	pl.Result = "ERFOLGREICH"
	status := "Werksreset ausgelöst"
	if res.Manual {
		pl.Result = "EINGELEITET"
		status = "am Gerät zu bestätigen/abzuschließen"
	}
	pl.Summary = []cert.KV{
		{K: ui.N("Gerät"), V: fmt.Sprintf(ui.N("%s %s (%s)"), p.Vendor, p.Model, p.OSVersion)},
		{K: ui.N("IMEI"), V: firstNonEmptyS(p.IMEI, "–")},
		{K: ui.N("Verschlüsselt"), V: firstNonEmptyS(p.Encrypted, ui.N("unbekannt"))},
		{K: ui.N("Verfahren"), V: res.Method},
		{K: ui.N("Status"), V: status},
		{K: ui.N("Hinweis"), V: ui.N("Ohne Root/Jailbreak kein Zugriff auf den rohen Flash-Speicher; Löschung erfolgt über den geräteeigenen Werksreset.")},
	}
	pl.Details, _ = json.Marshal(map[string]interface{}{"phone": p, "log": res.Log})
	return writeCert(m, pl)
}

func firstNonEmptyS(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
