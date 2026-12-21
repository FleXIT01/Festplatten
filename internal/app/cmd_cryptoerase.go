package app

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "crypto-erase", aliases: []string{"krypto-loeschen", "krypto-löschen"}, group: "Sicher löschen",
		short: "Verschlüsselte Laufwerke (LUKS, BitLocker, VeraCrypt) in Sekunden löschen: Schlüsselbereiche vernichten",
		usage: `crypto-erase GERÄT[#PARTITION|@OFFSET] [--veracrypt [--system]] [--cert-dir DIR] [--operator NAME] …
       Vernichtet bei LUKS Header und Schlüsselplätze, bei BitLocker die drei FVE-Metadatenblöcke, bei VeraCrypt
       (--veracrypt) Haupt- und Sicherungsköpfe mit allen Salzen, bei der VeraCrypt-Systemverschlüsselung
       (--veracrypt --system, ganzes Laufwerk) den Kopf in Sektor 62 – die Rettungsdisk enthält eine Kopie
       dieses Kopfes und muss ebenfalls vernichtet werden. Ohne sie ist
       der verschlüsselte Inhalt auch mit Kennwort oder Wiederherstellungsschlüssel nicht mehr lesbar.
       Auf Flash-Speicher können alte Kopien der Schlüsselbereiche in Reserveblöcken bleiben – sicher nur mit
       starkem Kennwort; für NIST „Purge“ zusätzlich fpt wipe (automatisch: Firmware-Löschung).`,
		run: cmdCryptoErase})
}

func cmdCryptoErase(args []string) error {
	c := find("crypto-erase")
	fs := flags(c)
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk erlauben (nur von Live-Medium sinnvoll)")
	veracrypt := fs.Bool("veracrypt", false, "VeraCrypt/TrueCrypt-Container (kein erkennbarer Kopf – Kopf- und Sicherungskopf-Bereiche vernichten)")
	system := fs.Bool("system", false, "mit --veracrypt: VeraCrypt-Systemverschlüsselung (Windows-Bootlaufwerk; ganzes Laufwerk angeben)")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	spec, sel := pos[0], ""
	if i := strings.LastIndexAny(spec, "#@"); i > 0 {
		spec, sel = spec[:i], spec[i:]
	}
	if *system && (!*veracrypt || sel != "") {
		return fmt.Errorf("--system gehört zu --veracrypt und gilt für das ganze Laufwerk (ohne #PARTITION/@OFFSET)")
	}
	adminHint()
	d, inf, err := openForWrite(spec, *forceSys, false)
	if err != nil {
		return err
	}
	defer d.Close()
	off, err := fde.ResolveOffset(d, sel)
	if err != nil {
		return err
	}
	var kind string
	var areas []fde.KeyArea
	pw := os.Getenv("FPT_KEY")
	// stillOpen: Lässt sich das Volume mit dem angegebenen Kennwort noch öffnen? (Kontrolle danach)
	stillOpen := func() bool { return false }
	if *system {
		kind = "VeraCrypt-Systemverschlüsselung"
		areas = []fde.KeyArea{fde.VeraCryptSystemKeyArea()}
		if pw != "" {
			if v, e := fde.OpenVeraCryptSystem(d, []byte(pw), fde.VeraCryptOptions{}); e == nil {
				ui.Info("bestätigt: %s", v.Info)
				h := v.Hash // Kontrolle danach gezielt mit genau diesem Verfahren
				stillOpen = func() bool {
					_, e := fde.OpenVeraCryptSystem(d, []byte(pw), fde.VeraCryptOptions{Hash: h})
					return e == nil
				}
			} else {
				ui.Warn("Mit dem angegebenen Kennwort nicht als VeraCrypt-Systemverschlüsselung zu öffnen: %v", e)
			}
		}
		ui.Warn("Die VeraCrypt-Rettungsdisk (bzw. ihr ISO-Abbild) enthält eine Kopie des Kopfes – sie muss ebenfalls vernichtet werden, sonst lässt sich der Schlüssel mit dem alten Kennwort wiederherstellen.")
	} else if *veracrypt {
		volLen := d.Size() - off
		if strings.HasPrefix(sel, "#") {
			if n, e := strconv.Atoi(strings.TrimPrefix(sel, "#")); e == nil {
				if t, e := part.Read(d); e == nil {
					for _, p := range t.Partitions {
						if p.Index == n {
							volLen = int64(p.Sectors()) * int64(t.SectorSize)
							break
						}
					}
				}
			}
		}
		kind = "VeraCrypt/TrueCrypt"
		areas = fde.VeraCryptKeyAreas(off, volLen)
		if pw != "" { // wenn Kennwort vorliegt: bestätigen, dass es wirklich VeraCrypt ist
			for _, hid := range []bool{false, true} {
				if v, e := fde.OpenVeraCrypt(d, off, []byte(pw), hid); e == nil {
					ui.Info("bestätigt: %s", v.Info)
					// Kontrolle danach gezielt mit genau dieser Variante (Versteckt + Verfahren):
					// erneut alle Verfahren zu probieren würde sonst auch Argon2 anstoßen und auf
					// 32-Bit-Systemen unnötig viel Speicher belegen.
					ho, ho2 := hid, fde.VeraCryptOptions{Hash: v.Hash}
					stillOpen = func() bool { _, e := fde.OpenVeraCryptOpts(d, off, []byte(pw), ho, ho2); return e == nil }
					break
				}
			}
		}
	} else {
		kind, areas, err = fde.KeyAreas(d, off)
		if err != nil {
			return fmt.Errorf("%v – Krypto-Löschung geht nur bei LUKS-, BitLocker- oder (mit --veracrypt) VeraCrypt-Verschlüsselung; sonst fpt wipe", err)
		}
	}
	cl, _ := classifyDrive(d, inf)
	ui.Header("Krypto-Löschung")
	ui.Println("  " + describe(inf))
	ui.Printf("  Verschlüsselung: %s (Offset %d)\n", kind, off)
	var total int64
	for _, a := range areas {
		ui.Printf("    %s – %s bei %d\n", a.What, ui.SI(a.Len), a.Off)
		total += a.Len
	}
	if cl.Flash {
		ui.Warn("%s: Ältere Kopien der Schlüsselbereiche können in Reserveblöcken des Flash-Speichers bleiben. Sicher nur mit starkem Kennwort – für NIST „Purge“ zusätzlich fpt wipe %s.", cl.Name, inf.Path)
	}
	if !ui.ConfirmDestructive(fmt.Sprintf("Schlüssel von %s werden vernichtet – alle Daten darauf sind danach unwiederbringlich verloren", kind), "LÖSCHEN") {
		return fmt.Errorf("abgebrochen")
	}
	buf := make([]byte, 1<<20)
	for _, a := range areas {
		for o := int64(0); o < a.Len; o += int64(len(buf)) {
			n := int64(len(buf))
			if a.Len-o < n {
				n = a.Len - o
			}
			if _, err := rand.Read(buf[:n]); err != nil {
				return err
			}
			if _, err := d.WriteAt(buf[:n], a.Off+o); err != nil {
				return fmt.Errorf("Schreibfehler bei %d: %v", a.Off+o, err)
			}
		}
	}
	if err := d.Sync(); err != nil {
		return err
	}
	if err := disk.FlushCache(d); err != nil {
		ui.Warn("Cache nicht geleert: %v", err)
	}
	trimmed := 0
	if !d.IsFile() {
		for _, a := range areas {
			if disk.Discard(d, a.Off, a.Len, false) == nil {
				trimmed++
			}
		}
	}
	// Kontrolle: Das Volume darf nicht mehr als verschlüsselt erkennbar sein
	_, _, verr := fde.KeyAreas(d, off)
	ok := verr != nil && !stillOpen() // VeraCrypt hat keinen erkennbaren Kopf: mit Kennwort echt nachprüfen
	p := cert.NewPayload("crypto-erase", "Festplatten-Toolkit", fpt.Version)
	p.Device = deviceSection(d, inf)
	p.Standard = fmt.Sprintf(ui.N("Kryptografisches Löschen (NIST SP 800-88 Rev. 2, „Cryptographic Erase“) – %s"), kind)
	p.Result = "ERFOLGREICH"
	if !ok {
		p.Result = "FEHLGESCHLAGEN"
	}
	p.Compliance = cryptoEraseCompliance(ok)
	p.Summary = []cert.KV{{K: ui.N("Laufwerksart"), V: cl.Name}, {K: ui.N("Verschlüsselung"), V: fmt.Sprintf(ui.N("%s ab Offset %d"), kind, off)}}
	for _, a := range areas {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Vernichtet"), V: fmt.Sprintf(ui.N("%s – %s bei %d (Zufall)"), a.What, ui.SI(a.Len), a.Off)})
	}
	if !d.IsFile() {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("TRIM der Schlüsselbereiche"), V: fmt.Sprintf(ui.N("%d von %d"), trimmed, len(areas))})
	}
	if ok {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Kontrolle"), V: ui.N("Verschlüsselung nicht mehr erkennbar, Schlüssel nicht wiederherstellbar")})
	} else {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Kontrolle"), V: ui.N("Verschlüsselung ist noch erkennbar – Schlüsselbereiche wurden nicht überschrieben")})
	}
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Hinweis"), V: ui.N("Die übrigen Daten bleiben verschlüsselt auf dem Laufwerk und sind ohne den vernichteten Schlüssel nur Zufall.")})
	if *system {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Hinweis"), V: ui.N("VeraCrypt-Rettungsdisk: enthält eine Kopie des Kopfes und ist gesondert zu vernichten.")})
	}
	if cl.Flash {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Hinweis"), V: ui.N("Flash-Speicher: Alte Kopien der Schlüsselbereiche in Reserveblöcken sind nicht ausgeschlossen – Schutz dann nur durch das Kennwort.")})
	}
	p.Details, _ = json.Marshal(map[string]interface{}{"kind": kind, "offset": off, "areas": areas, "bytes": total})
	writeCert(getCert(), p)
	if !ok {
		return fmt.Errorf("Kontrolle fehlgeschlagen: %s ist noch erkennbar", kind)
	}
	ui.OK("%s vernichtet (%s Schlüsselbereiche) – die Daten sind nicht mehr entschlüsselbar", kind, ui.SI(total))
	return nil
}
