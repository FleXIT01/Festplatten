package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vault"
)

func init() {
	register(&command{name: "encrypt", aliases: []string{"verschluesseln", "verschlüsseln"}, group: "Datenrettung",
		short: "Laufwerk, Partition oder neue Containerdatei mit LUKS2 (AES-256) oder VeraCrypt verschlüsseln",
		usage: `encrypt GERÄT|PARTITION            (in LUKS2 umwandeln – ALLE Daten gehen verloren!)
       encrypt NEUE-DATEI.luks --size 2G (neuen verschlüsselten Container anlegen)
       encrypt NEUE-DATEI.hc --veracrypt --size 2G (VeraCrypt-Container, vom echten VeraCrypt zu öffnen)
       Kennwort per Eingabe oder FPT_KEY. Öffnen überall mit „crypt:…“, unter Linux auch mit cryptsetup.
       Für einen verschlüsselten USB-Stick: Stick (bzw. seine Partition) als GERÄT angeben.`,
		run: cmdEncrypt})
	register(&command{name: "vault", aliases: []string{"tresor"}, group: "Datenrettung",
		short: "Verschlüsselter Datei-Tresor (Ordner hinein/heraus), optional mit verborgenem zweiten Tresor",
		usage: `vault create TRESOR.luks ORDNER [--hidden ORDNER2]   (Tresor anlegen; --hidden: zweiter, mit eigenem Kennwort)
       vault open TRESOR.luks ZIELORDNER                   (Tresor entpacken – Kennwort entscheidet, welcher Inhalt)
       Kennwörter per Eingabe oder FPT_KEY (verborgen: FPT_KEY2). Hinweis: zwei LUKS-Köpfe sind für Fachleute
       erkennbar – einfache Abstreitbarkeit, kein vollwertiges verstecktes Volume wie VeraCrypt.`,
		run: cmdVault})
}

func cmdEncrypt(args []string) error {
	c := find("encrypt")
	fs := flags(c)
	sizeS := fs.String("size", "", "Größe des neuen Containers (nur bei Datei), z. B. 2G")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk erlauben")
	veracrypt := fs.Bool("veracrypt", false, "VeraCrypt-Container anlegen (AES-256-XTS, SHA-512) statt LUKS2 – vom echten VeraCrypt zu öffnen")
	vcCipher := fs.String("cipher", "AES", "VeraCrypt-Verfahren (AES, Serpent, Twofish, Camellia oder eine Kaskade wie AES-Twofish)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	pw, err := newImagePassword()
	if err != nil {
		return err
	}
	target := pos[0]
	if isDev(disk.ResolvePath(target)) {
		d, inf, err := openForWrite(target, *forceSys, false)
		if err != nil {
			return err
		}
		defer d.Close()
		ui.Header("Laufwerk verschlüsseln")
		ui.Println("  " + describe(inf))
		if !ui.ConfirmDestructive("ALLE Daten auf "+inf.Path+" werden gelöscht und durch einen leeren LUKS2-Container ersetzt", "LÖSCHEN") {
			return fmt.Errorf("abgebrochen")
		}
		v, err := fde.FormatLUKS2Device(d, []byte(pw), fde.CreateOptions{Label: "fpt"})
		if err != nil {
			return err
		}
		ui.OK("%s", v.Info)
		_ = disk.RereadPartitions(d)
		ui.OK("Verschlüsselt. Öffnen: fpt … crypt:%s  ·  Linux: cryptsetup open %s name; dann formatieren.", inf.Path, inf.Path)
		return nil
	}
	// neue Containerdatei
	if *sizeS == "" {
		return fmt.Errorf("für eine neue Datei --size angeben (z. B. --size 2G)")
	}
	size, err := ui.ParseSize(*sizeS)
	if err != nil {
		return err
	}
	if *veracrypt {
		if !strings.HasSuffix(strings.ToLower(target), ".hc") && !strings.HasSuffix(strings.ToLower(target), ".vc") {
			target += ".hc"
		}
		if err := fde.CreateVeraCryptOpts(target, []byte(pw), size, *vcCipher); err != nil {
			return err
		}
		ui.OK("VeraCrypt-Container angelegt: %s (%s, %s).", target, ui.SI(size), *vcCipher)
		ui.Info("In VeraCrypt einhängen und einmalig formatieren; oder mit fpt öffnen: FPT_KEY=… fpt unlock %s", target)
		return nil
	}
	if !strings.HasSuffix(strings.ToLower(target), ".luks") {
		target += ".luks"
	}
	v, err := fde.CreateLUKS2(target, []byte(pw), fde.CreateOptions{Label: "fpt", MinSize: size})
	if err != nil {
		return err
	}
	v.Close()
	ui.OK("Verschlüsselter Container angelegt: %s (%s). Öffnen: fpt … crypt:%s", target, ui.SI(size), target)
	return nil
}

func cmdVault(args []string) error {
	c := find("vault")
	fs := flags(c)
	hidden := fs.String("hidden", "", "zweiter, verborgener Ordner (eigenes Kennwort FPT_KEY2 bzw. Eingabe)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 3, c); err != nil {
		return err
	}
	switch pos[0] {
	case "create", "anlegen":
		pw, err := newImagePassword()
		if err != nil {
			return err
		}
		var hidPw []byte
		if *hidden != "" {
			h := os.Getenv("FPT_KEY2")
			if h == "" {
				h = ui.ReadPassword("Kennwort für den verborgenen Tresor: ")
			}
			if len([]rune(h)) < 8 {
				return fmt.Errorf("verborgenes Kennwort zu kurz (mindestens 8 Zeichen)")
			}
			hidPw = []byte(h)
		}
		ui.Info("Lege Tresor an (Schlüsselableitung Argon2id) …")
		if err := vault.Create(pos[1], pos[2], []byte(pw), *hidden, hidPw); err != nil {
			return err
		}
		ui.OK("Tresor erstellt: %s", pos[1])
		if *hidden != "" {
			ui.Info("Verborgener Tresor eingebettet – nur mit dem zweiten Kennwort sichtbar.")
		}
		return nil
	case "open", "oeffnen", "öffnen":
		pw := os.Getenv("FPT_KEY")
		if pw == "" {
			pw = ui.ReadPassword("Kennwort: ")
		}
		n, wasHidden, err := vault.Open(pos[1], []byte(pw), pos[2])
		if err != nil {
			return err
		}
		which := "Tresor"
		if wasHidden {
			which = "verborgener Tresor"
		}
		ui.OK("%s geöffnet: %d Dateien nach %s", which, n, pos[2])
		return nil
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (create, open)", pos[0])
}
