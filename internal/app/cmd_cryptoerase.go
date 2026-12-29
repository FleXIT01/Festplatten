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

// cryptoErase ist eine Krypto-Löschung: was verschlüsselt ist, wo die Schlüssel liegen und wie es ausging.
type cryptoErase struct {
	d      disk.Device
	inf    *disk.Info
	off    int64 // Beginn des verschlüsselten Bereichs
	system bool  // VeraCrypt-Systemverschlüsselung
	class  driveKind
	kind   string
	areas  []fde.KeyArea
	// stillOpen: Lässt sich das Volume mit dem angegebenen Kennwort noch öffnen? (Kontrolle danach)
	stillOpen func() bool
	trimmed   int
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
	x := &cryptoErase{d: d, inf: inf, off: off, system: *system, stillOpen: func() bool { return false }}
	pw := []byte(os.Getenv("FPT_KEY"))
	switch {
	case *system:
		x.findSystem(pw)
	case *veracrypt:
		x.findVeraCrypt(sel, pw)
	default:
		if x.kind, x.areas, err = fde.KeyAreas(d, off); err != nil {
			return fmt.Errorf("%v – Krypto-Löschung geht nur bei LUKS-, BitLocker- oder (mit --veracrypt) VeraCrypt-Verschlüsselung; sonst fpt wipe", err)
		}
	}
	x.class, _ = classifyDrive(d, inf)
	total := x.show()
	if err := getCert().ready(); err != nil {
		return err
	}
	if !ui.ConfirmDestructive("LÖSCHEN", "Schlüssel von %s werden vernichtet – alle Daten darauf sind danach unwiederbringlich verloren", x.kind) {
		return fmt.Errorf("abgebrochen")
	}
	if err := x.destroy(); err != nil {
		return err
	}
	// Kontrolle: Das Volume darf nicht mehr als verschlüsselt erkennbar sein
	_, _, verr := fde.KeyAreas(d, off)
	ok := verr != nil && !x.stillOpen() // VeraCrypt hat keinen erkennbaren Kopf: mit Kennwort echt nachprüfen
	certErr := writeCert(getCert(), x.certificate(ok, total))
	if !ok {
		return fmt.Errorf("Kontrolle fehlgeschlagen: %s ist noch erkennbar", x.kind)
	}
	ui.OK("%s vernichtet (%s Schlüsselbereiche) – die Daten sind nicht mehr entschlüsselbar", x.kind, ui.SI(total))
	return certLost(nil, certErr)
}

// findSystem: VeraCrypt-Systemverschlüsselung, der Kopf liegt an fester Stelle.
func (x *cryptoErase) findSystem(pw []byte) {
	x.kind = "VeraCrypt-Systemverschlüsselung"
	x.areas = []fde.KeyArea{fde.VeraCryptSystemKeyArea()}
	if len(pw) > 0 {
		if v, err := fde.OpenVeraCryptSystem(x.d, pw, fde.VeraCryptOptions{}); err == nil {
			ui.Info("bestätigt: %s", v.Info)
			h := v.Hash // Kontrolle danach gezielt mit genau diesem Verfahren
			x.stillOpen = func() bool {
				_, err := fde.OpenVeraCryptSystem(x.d, pw, fde.VeraCryptOptions{Hash: h})
				return err == nil
			}
		} else {
			ui.Warn("Mit dem angegebenen Kennwort nicht als VeraCrypt-Systemverschlüsselung zu öffnen: %v", err)
		}
	}
	ui.Warn("Die VeraCrypt-Rettungsdisk (bzw. ihr ISO-Abbild) enthält eine Kopie des Kopfes – sie muss ebenfalls vernichtet werden, sonst lässt sich der Schlüssel mit dem alten Kennwort wiederherstellen.")
}

// findVeraCrypt: Container ohne erkennbaren Kopf, die Schlüsselbereiche folgen aus Lage und Größe.
func (x *cryptoErase) findVeraCrypt(sel string, pw []byte) {
	volLen := x.d.Size() - x.off
	if n, err := strconv.Atoi(strings.TrimPrefix(sel, "#")); strings.HasPrefix(sel, "#") && err == nil {
		if t, err := part.Read(x.d); err == nil {
			for _, p := range t.Partitions {
				if p.Index == n {
					volLen = int64(p.Sectors()) * int64(t.SectorSize)
					break
				}
			}
		}
	}
	x.kind = "VeraCrypt/TrueCrypt"
	x.areas = fde.VeraCryptKeyAreas(x.off, volLen)
	if len(pw) == 0 {
		return
	}
	for _, hidden := range []bool{false, true} { // Kennwort liegt vor: bestätigen, dass es wirklich VeraCrypt ist
		v, err := fde.OpenVeraCrypt(x.d, x.off, pw, hidden)
		if err != nil {
			continue
		}
		ui.Info("bestätigt: %s", v.Info)
		// Kontrolle danach gezielt mit genau dieser Variante (Versteckt + Verfahren):
		// erneut alle Verfahren zu probieren würde sonst auch Argon2 anstoßen und auf
		// 32-Bit-Systemen unnötig viel Speicher belegen.
		hidden, opt := hidden, fde.VeraCryptOptions{Hash: v.Hash}
		x.stillOpen = func() bool { _, err := fde.OpenVeraCryptOpts(x.d, x.off, pw, hidden, opt); return err == nil }
		return
	}
}

// show zeigt, was vernichtet wird, und liefert die Gesamtgröße der Schlüsselbereiche.
func (x *cryptoErase) show() (total int64) {
	ui.Header("Krypto-Löschung")
	ui.Println("  " + describe(x.inf))
	ui.Printf("  Verschlüsselung: %s (Offset %d)\n", x.kind, x.off)
	for _, a := range x.areas {
		ui.Printf("    %s – %s bei %d\n", a.What, ui.SI(a.Len), a.Off)
		total += a.Len
	}
	if x.class.Flash {
		ui.Warn("%s: Ältere Kopien der Schlüsselbereiche können in Reserveblöcken des Flash-Speichers bleiben. Sicher nur mit starkem Kennwort – für NIST „Purge“ zusätzlich fpt wipe %s.", x.class.Name, x.inf.Path)
	}
	return total
}

// destroy überschreibt die Schlüsselbereiche mit Zufall und gibt sie danach per TRIM frei.
func (x *cryptoErase) destroy() error {
	buf := make([]byte, 1<<20)
	for _, a := range x.areas {
		for o := int64(0); o < a.Len; o += int64(len(buf)) {
			n := int64(len(buf))
			if a.Len-o < n {
				n = a.Len - o
			}
			if _, err := rand.Read(buf[:n]); err != nil {
				return err
			}
			if _, err := x.d.WriteAt(buf[:n], a.Off+o); err != nil {
				return fmt.Errorf("Schreibfehler bei %d: %v", a.Off+o, err)
			}
		}
	}
	if err := x.d.Sync(); err != nil {
		return err
	}
	if err := disk.FlushCache(x.d); err != nil {
		ui.Warn("Cache nicht geleert: %v", err)
	}
	if !x.d.IsFile() {
		for _, a := range x.areas {
			if disk.Discard(x.d, a.Off, a.Len, false) == nil {
				x.trimmed++
			}
		}
	}
	return nil
}

func (x *cryptoErase) certificate(ok bool, total int64) *cert.Payload {
	p := cert.NewPayload("crypto-erase", "Festplatten-Toolkit", fpt.Version)
	p.Device = deviceSection(x.d, x.inf)
	p.Standard = fmt.Sprintf(ui.N("Kryptografisches Löschen (NIST SP 800-88 Rev. 2, „Cryptographic Erase“) – %s"), x.kind)
	p.Result = "ERFOLGREICH"
	if !ok {
		p.Result = "FEHLGESCHLAGEN"
	}
	p.Compliance = cryptoEraseCompliance(ok)
	p.Summary = []cert.KV{{K: ui.N("Laufwerksart"), V: x.class.Name}, {K: ui.N("Verschlüsselung"), V: fmt.Sprintf(ui.N("%s ab Offset %d"), x.kind, x.off)}}
	for _, a := range x.areas {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Vernichtet"), V: fmt.Sprintf(ui.N("%s – %s bei %d (Zufall)"), a.What, ui.SI(a.Len), a.Off)})
	}
	if !x.d.IsFile() {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("TRIM der Schlüsselbereiche"), V: fmt.Sprintf(ui.N("%d von %d"), x.trimmed, len(x.areas))})
	}
	if ok {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Kontrolle"), V: ui.N("Verschlüsselung nicht mehr erkennbar, Schlüssel nicht wiederherstellbar")})
	} else {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Kontrolle"), V: ui.N("Verschlüsselung ist noch erkennbar – Schlüsselbereiche wurden nicht überschrieben")})
	}
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Hinweis"), V: ui.N("Die übrigen Daten bleiben verschlüsselt auf dem Laufwerk und sind ohne den vernichteten Schlüssel nur Zufall.")})
	if x.system {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Hinweis"), V: ui.N("VeraCrypt-Rettungsdisk: enthält eine Kopie des Kopfes und ist gesondert zu vernichten.")})
	}
	if x.class.Flash {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Hinweis"), V: ui.N("Flash-Speicher: Alte Kopien der Schlüsselbereiche in Reserveblöcken sind nicht ausgeschlossen – Schutz dann nur durch das Kennwort.")})
	}
	p.Details, _ = json.Marshal(map[string]interface{}{"kind": x.kind, "offset": x.off, "areas": x.areas, "bytes": total})
	return p
}
