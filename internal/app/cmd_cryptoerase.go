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
		usage: `crypto-erase GERÄT[#PARTITION|@OFFSET] [--veracrypt] [--cert-dir DIR] [--operator NAME] …
       Vernichtet bei LUKS Header und Schlüsselplätze, bei BitLocker die drei FVE-Metadatenblöcke, bei VeraCrypt
       (--veracrypt) Haupt- und Sicherungsköpfe mit allen Salzen. Ohne sie ist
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
	if *veracrypt {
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
		if pw := os.Getenv("FPT_KEY"); pw != "" { // wenn Kennwort vorliegt: bestätigen, dass es wirklich VeraCrypt ist
			for _, hid := range []bool{false, true} {
				if v, e := fde.OpenVeraCrypt(d, off, []byte(pw), hid); e == nil {
					ui.Info("bestätigt: %s", v.Info)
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
	ok := verr != nil
	p := cert.NewPayload("crypto-erase", "Festplatten-Toolkit", fpt.Version)
	p.Device = deviceSection(d, inf)
	p.Standard = "Kryptografisches Löschen (NIST SP 800-88 Rev. 2, „Cryptographic Erase“) – " + kind
	p.Result = "ERFOLGREICH"
	if !ok {
		p.Result = "FEHLGESCHLAGEN"
	}
	p.Compliance = cryptoEraseCompliance(ok)
	p.Summary = []cert.KV{{K: "Laufwerksart", V: cl.Name}, {K: "Verschlüsselung", V: fmt.Sprintf("%s ab Offset %d", kind, off)}}
	for _, a := range areas {
		p.Summary = append(p.Summary, cert.KV{K: "Vernichtet", V: fmt.Sprintf("%s – %s bei %d (Zufall)", a.What, ui.SI(a.Len), a.Off)})
	}
	if !d.IsFile() {
		p.Summary = append(p.Summary, cert.KV{K: "TRIM der Schlüsselbereiche", V: fmt.Sprintf("%d von %d", trimmed, len(areas))})
	}
	if ok {
		p.Summary = append(p.Summary, cert.KV{K: "Kontrolle", V: "Verschlüsselung nicht mehr erkennbar, Schlüssel nicht wiederherstellbar"})
	} else {
		p.Summary = append(p.Summary, cert.KV{K: "Kontrolle", V: "Verschlüsselung ist noch erkennbar – Schlüsselbereiche wurden nicht überschrieben"})
	}
	p.Summary = append(p.Summary, cert.KV{K: "Hinweis", V: "Die übrigen Daten bleiben verschlüsselt auf dem Laufwerk und sind ohne den vernichteten Schlüssel nur Zufall."})
	if cl.Flash {
		p.Summary = append(p.Summary, cert.KV{K: "Hinweis", V: "Flash-Speicher: Alte Kopien der Schlüsselbereiche in Reserveblöcken sind nicht ausgeschlossen – Schutz dann nur durch das Kennwort."})
	}
	p.Details, _ = json.Marshal(map[string]interface{}{"kind": kind, "offset": off, "areas": areas, "bytes": total})
	writeCert(getCert(), p)
	if !ok {
		return fmt.Errorf("Kontrolle fehlgeschlagen: %s ist noch erkennbar", kind)
	}
	ui.OK("%s vernichtet (%s Schlüsselbereiche) – die Daten sind nicht mehr entschlüsselbar", kind, ui.SI(total))
	return nil
}
