package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vault"
	"github.com/flexit01/festplatten/internal/vdisk"
	"github.com/flexit01/festplatten/internal/zipaes"
)

func init() {
	register(&command{name: "encrypt", aliases: []string{"verschluesseln", "verschlüsseln"}, group: "Datenrettung",
		short: "Laufwerk, Stick, Partition, Containerdatei oder Dateien und Ordner verschlüsseln (LUKS2, VeraCrypt, BitLocker, APFS, ZIP)",
		usage: `encrypt GERÄT|PARTITION [--type luks|veracrypt|bitlocker|apfs] [--cipher VERFAHREN] [--fs exfat|fat32|ntfs|ext4|keins] [--label NAME] [--full]
           (verschlüsseln und gleich formatieren – ALLE Daten gehen verloren!)
       encrypt GERÄT|PARTITION --keep [--type luks|veracrypt|bitlocker] [--part NR] [--journal ORDNER|/dev/sdX]
           (die Dateien bleiben erhalten; ein Abbruch oder Stromausfall lässt sich mit --resume fortsetzen)
       encrypt GERÄT --resume [--journal ORDNER|/dev/sdX]   (unterbrochene Verschlüsselung fortsetzen)
       encrypt E: --type bitlocker         (unter Windows Pro/Enterprise/Education: die Daten bleiben erhalten)
       encrypt E: --type bitlocker-neu     (unter Windows Home: neu anlegen, ALLE Daten gehen verloren – außer mit --keep)
       encrypt NEUE-DATEI.luks --size 2G   (neue Containerdatei, LUKS2)
       encrypt NEUE-DATEI.hc --type veracrypt --size 2G   (neue Containerdatei, VeraCrypt)
       encrypt NEUE-DATEI.vhd --type bitlocker-neu --size 2G   (neue Containerdatei, BitLocker)
       encrypt DATEI|ORDNER … --zip ZIEL.zip   (AES-256-ZIP, zu öffnen mit 7-Zip, WinRAR, Keka …)
       veracrypt öffnet Windows, macOS und Linux (Programm VeraCrypt nötig), luks jedes Linux ohne Zusatzprogramm,
       bitlocker Windows, apfs nur macOS. Kennwort per Eingabe oder FPT_KEY. In fpt überall als „crypt:…“ zu öffnen.
       Entschlüsseln: fpt unlock, fpt decrypt (auch ZIP).`,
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
	typ := fs.String("type", "", "Verfahren: luks (Standard), veracrypt, bitlocker, bitlocker-neu (auch unter Windows neu anlegen, geht mit Windows Home), apfs (macOS)")
	veracrypt := fs.Bool("veracrypt", false, "Kurzform für --type veracrypt")
	cipherName := fs.String("cipher", "", "Verschlüsselung: aes (Standard), serpent, twofish, camellia; nur VeraCrypt: Kaskaden wie AES-Twofish; nur BitLocker: xts-aes256 (Standard), xts-aes128, aes256, aes128")
	fsName := fs.String("fs", "exfat", "Dateisystem im verschlüsselten Bereich: exfat, fat32, keins; unter Linux auch ntfs und ext4 (nicht bei BitLocker)")
	label := fs.String("label", "", "Name des Laufwerks")
	full := fs.Bool("full", false, "alles überschreiben (auch alte Daten verschwinden; dauert so lange wie das Laufwerk groß ist)")
	zipOut := fs.String("zip", "", "Dateien/Ordner in diese verschlüsselte ZIP-Datei packen")
	keyDir := fs.String("key-dir", "", "BitLocker: Ordner für den Wiederherstellungsschlüssel (Standard: aktueller Ordner)")
	keep := fs.Bool("keep", false, "Dateien behalten: das vorhandene Dateisystem an Ort und Stelle verschlüsseln")
	resume := fs.Bool("resume", false, "eine unterbrochene Verschlüsselung mit --keep fortsetzen")
	partNr := fs.Int("part", 0, "mit --keep: Nummer der Partition, wenn das Laufwerk mehrere hat")
	journal := fs.String("journal", "", "mit --keep: Ordner auf einem anderen Laufwerk (oder /dev/sdX eines zweiten USB-Sticks) für das Journal")
	skipBad := fs.Bool("skip-bad", false, "mit --keep: unlesbare Sektoren durch Nullen ersetzen statt abzubrechen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *keep || *resume {
		k := &keepJob{kind: strings.ToLower(*typ), cipher: *cipherName, part: *partNr, journal: *journal, keyDir: *keyDir, skipBad: *skipBad, full: *full}
		if k.kind == "" {
			k.kind = "luks"
			if *veracrypt {
				k.kind = "veracrypt"
			}
		}
		return k.run(pos[0], *resume)
	}
	if *zipOut != "" {
		return encryptZip(pos, *zipOut)
	}
	kind := strings.ToLower(*typ)
	if kind == "" {
		kind = "luks"
		if *veracrypt {
			kind = "veracrypt"
		}
	}
	if kind == "bitlocker" && runtime.GOOS != "windows" {
		kind = "bitlocker-neu"
	}
	e := &encryptJob{kind: kind, cipher: *cipherName, fs: strings.ToLower(*fsName), label: *label, full: *full, forceSys: *forceSys, keyDir: *keyDir}
	switch e.fs {
	case "exfat", "fat32":
	case "ntfs", "ext4":
		if err := mapperReady(e.fs); err != nil {
			return err
		}
	case "keins", "none", "":
		e.fs = ""
	default:
		return fmt.Errorf("Dateisystem %q nicht möglich (exfat, fat32, ntfs, ext4, keins)", *fsName)
	}
	target := pos[0]
	dev := isDev(disk.ResolvePath(target)) || simEnabled(target)
	switch kind {
	case "luks", "luks2", "veracrypt":
	case "bitlocker-neu":
		if e.fs != "exfat" && e.fs != "fat32" {
			return fmt.Errorf("BitLocker legt fpt nur mit exFAT oder FAT32 an (--fs)")
		}
	case "bitlocker":
		return encryptBitLocker(target, *keyDir, *full)
	case "apfs", "filevault":
		return encryptAPFS(target, *label, *forceSys)
	default:
		return fmt.Errorf("Verfahren %q unbekannt (luks, veracrypt, bitlocker, apfs)", kind)
	}
	if !dev {
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			return fmt.Errorf("%s ist ein Ordner – Ordner verschlüsseln: --zip ZIEL.zip (oder fpt vault create)", target)
		}
		if *sizeS == "" {
			return fmt.Errorf("für eine neue Datei --size angeben (z. B. --size 2G)")
		}
	}
	if e.pw, err = askNewPassword("Neues Kennwort (mindestens 8 Zeichen): "); err != nil {
		return err
	}
	if dev {
		return e.device(target)
	}
	size, err := ui.ParseSize(*sizeS)
	if err != nil {
		return err
	}
	return e.file(target, size)
}

type encryptJob struct {
	kind, cipher, fs, label, pw, keyDir string
	full, forceSys                      bool
}

func (e *encryptJob) vera() bool      { return e.kind == "veracrypt" }
func (e *encryptJob) bitlocker() bool { return e.kind == "bitlocker-neu" }

func (e *encryptJob) device(target string) error {
	d, inf, err := openForWrite(target, e.forceSys, false)
	if err != nil {
		return err
	}
	defer d.Close()
	ui.Header("Laufwerk verschlüsseln")
	ui.Println("  " + describe(inf))
	if !ui.ConfirmDestructive("LÖSCHEN", "ALLE Daten auf %s werden gelöscht, danach ist es verschlüsselt", inf.Path) {
		return fmt.Errorf("abgebrochen")
	}
	ui.Info("Schlüssel wird abgeleitet …")
	var v *fde.Volume
	switch {
	case e.vera():
		v, err = fde.FormatVeraCryptDevice(d, []byte(e.pw), e.cipher)
	case e.bitlocker():
		v, err = e.newBitLocker(d, inf.Path, !isPartition(inf))
	default:
		o := luksOptions("fpt")
		o.Cipher = e.cipher
		v, err = fde.FormatLUKS2Device(d, []byte(e.pw), o)
	}
	if err != nil {
		return err
	}
	if err := e.fillAndFormat(v, d); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	if e.system() {
		d.Close() // das Laufwerk ist sonst belegt
		if err := stillSame(inf); err != nil {
			return err
		}
		if err := e.systemFormat(target); err != nil {
			return err
		}
	}
	ui.OK("%s ist verschlüsselt: %s", inf.Path, v.Info)
	if !e.full {
		ui.Warn("Was vorher auf dem Laufwerk war, ist noch nicht überschrieben und mit Rettungsprogrammen lesbar. Waren vertrauliche Daten darauf: mit --full bzw. „Alles überschreiben“ verschlüsseln.")
	}
	e.howTo(inf.Path, true)
	return nil
}

func (e *encryptJob) file(target string, size int64) error {
	low := strings.ToLower(target)
	if e.vera() {
		if !strings.HasSuffix(low, ".hc") && !strings.HasSuffix(low, ".vc") {
			target += ".hc"
		}
	} else if e.bitlocker() {
		if !strings.HasSuffix(low, ".vhd") {
			target += ".vhd"
		}
	} else if !strings.HasSuffix(low, ".luks") {
		target += ".luks"
	}
	if _, err := os.Lstat(target); err == nil { // nie einen vorhandenen Container (samt Inhalt) ersetzen
		return fmt.Errorf("%s gibt es schon – anderen Namen wählen", target)
	}
	ui.Info("Schlüssel wird abgeleitet …")
	info := ""
	// unter seinem Namen liegt der Container erst, wenn er eingerichtet und geprüft ist
	err := atomicfile.Create(target, func(tmp string) (err error) {
		info, err = e.build(tmp, target, size)
		return err
	})
	if err != nil {
		return err
	}
	ui.OK("Verschlüsselter Container angelegt: %s (%s, %s)", target, ui.SI(size), info)
	e.howTo(target, false)
	return nil
}

// build legt den Container unter path an, richtet ihn ein und liefert seine Beschreibung; target ist der Name, den er
// danach bekommt.
func (e *encryptJob) build(path, target string, size int64) (string, error) {
	var v *fde.Volume
	var err error
	switch {
	case e.vera():
		v, err = fde.CreateVeraCryptFile(path, []byte(e.pw), size, e.cipher)
		e.full = true // wie beim echten VeraCrypt: von außen ist nicht zu sehen, wie viel belegt ist
	case e.bitlocker():
		var d disk.Device
		if d, err = vdisk.CreateFixedVHD(path, size); err == nil {
			if v, err = e.newBitLocker(d, target, true); err != nil {
				d.Close()
			}
		}
	default:
		o := luksOptions("fpt")
		o.MinSize, o.Cipher = size, e.cipher
		v, err = fde.CreateLUKS2(path, []byte(e.pw), o)
	}
	if err != nil {
		return "", err
	}
	err = e.fillAndFormat(v, nil)
	if e := v.Close(); err == nil {
		err = e
	}
	if err == nil && e.system() {
		err = e.systemFormat(path)
	}
	return v.Info, err
}

// fillAndFormat überschreibt (auf Wunsch) alles, legt das Dateisystem an und macht die Gegenprobe: mit dem
// Kennwort neu öffnen und das Dateisystem erkennen. d: das Laufwerk, nil = Datei (aus v).
func (e *encryptJob) fillAndFormat(v *fde.Volume, d disk.Device) error {
	beimEinrichten()
	bps := v.SectorSize()
	if d != nil && d.SectorSize() > bps {
		bps = d.SectorSize()
	}
	if e.full {
		p := ui.NewProgress("Verschlüsselt überschreiben", v.Size())
		err := v.Fill(p.Add, stopRequested)
		p.Finish()
		if err != nil {
			return err
		}
	}
	var err error
	want := ""
	reserve, size := v.FSArea()
	switch e.fs {
	case "exfat":
		want, err = "exFAT", fsx.FormatExFATReserve(v, 0, size, bps, e.label, 0, reserve)
	case "fat32":
		want, err = "FAT32", fsx.FormatFAT32Reserve(v, 0, size, bps, e.label, 0, reserve)
	}
	if err != nil {
		return fmt.Errorf("Dateisystem anlegen: %w", err)
	}
	if err := v.Sync(); err != nil {
		return fmt.Errorf("nicht sicher geschrieben (Sync: %w)", err)
	}
	r, err := v.Reopen([]byte(e.pw))
	if err != nil {
		return fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	if want != "" {
		if i := fsx.Detect(r, 0); i == nil || i.Type != want {
			return fmt.Errorf("Gegenprobe: Dateisystem %s nicht gefunden", want)
		}
		ui.OK("%s angelegt, mit dem Kennwort geöffnet und geprüft", want)
	} else {
		ui.OK("Mit dem Kennwort geöffnet und geprüft")
	}
	return nil
}

func (e *encryptJob) howTo(target string, dev bool) {
	if e.vera() {
		if dev {
			ui.Info("Öffnen: Programm VeraCrypt → Laufwerk auswählen („Datenträger“) → Einbinden → Kennwort. Gibt es für Windows, macOS und Linux.")
			ui.Warn("Windows bietet beim Anstecken an, das Laufwerk zu formatieren – immer „Abbrechen“ wählen, sonst sind die Daten weg.")
		} else {
			ui.Info("Öffnen: Programm VeraCrypt → Datei auswählen → Einbinden → Kennwort. Gibt es für Windows, macOS und Linux.")
		}
	} else if e.bitlocker() {
		if dev {
			ui.Info("Öffnen: unter Windows (auch Home) anstecken und das Kennwort eingeben, unter Linux im Dateimanager anklicken. macOS kann BitLocker nicht öffnen, dort hilft fpt.")
		} else {
			ui.Info("Öffnen unter Windows (auch Home): Doppelklick auf die Datei, dann das Kennwort eingeben.")
		}
	} else if dev {
		ui.Info("Öffnen: unter Linux anstecken und im Dateimanager anklicken – es fragt nach dem Kennwort. Windows und macOS können LUKS nicht öffnen; dafür --type veracrypt.")
		ui.Info("Im Terminal: sudo cryptsetup open %s geheim, danach liegt es unter /dev/mapper/geheim", target)
	} else {
		ui.Info("Öffnen unter Linux: sudo cryptsetup open %s geheim, danach liegt es unter /dev/mapper/geheim", target)
	}
	ui.Info("In fpt überall als crypt:%s verwendbar", target)
	ui.Warn("Ohne das Kennwort kommt niemand mehr an die Daten – auch fpt nicht. Kennwort sicher aufbewahren.")
}

// beimEinrichten: in Tests gesetzt, um während des Anlegens hineinzusehen.
var beimEinrichten = func() {}

// fastKDF: in Tests gesetzt, um die Schlüsselableitung zu beschleunigen.
var fastKDF *fde.CreateOptions

func luksOptions(label string) fde.CreateOptions {
	o := fde.CreateOptions{}
	if fastKDF != nil {
		o = *fastKDF
	}
	o.Label = label
	return o
}

// encryptZip packt Dateien und Ordner in eine AES-256-ZIP.
func encryptZip(srcs []string, out string) error {
	if !strings.HasSuffix(strings.ToLower(out), ".zip") {
		out += ".zip"
	}
	if _, err := os.Lstat(out); err == nil {
		return fmt.Errorf("%s gibt es schon – anderen Namen wählen", out)
	}
	var total int64
	for _, s := range srcs {
		if isDev(s) {
			return fmt.Errorf("%s ist ein Laufwerk – ohne --zip verschlüsseln", s)
		}
		if err := filepath.Walk(s, func(_ string, fi os.FileInfo, err error) error {
			if err == nil && fi.Mode().IsRegular() {
				total += fi.Size()
			}
			return err
		}); err != nil {
			return err
		}
	}
	pw, err := askNewPassword("Neues Kennwort (mindestens 8 Zeichen): ")
	if err != nil {
		return err
	}
	for _, r := range pw {
		if r < 32 || r > 126 {
			return fmt.Errorf("für ZIP nur Buchstaben ohne Umlaute, Ziffern und einfache Zeichen verwenden – andere Programme nehmen das Kennwort sonst nicht an")
		}
	}
	p := ui.NewProgress("ZIP verschlüsseln", total)
	n, err := zipaes.Create(out, srcs, []byte(pw), zipaes.Options{Progress: p.Add, Stop: stopRequested,
		Skip: func(name string, _ error) { ui.Warn("übersprungen (Verknüpfung oder Sonderdatei): %s", name) }})
	p.Finish()
	if err != nil {
		return err
	}
	// Gegenprobe: alles noch einmal lesen, entschlüsseln und die Prüfsummen vergleichen
	p = ui.NewProgress("ZIP prüfen", total)
	disk.DropFileCache(out)
	m, err := zipaes.Verify(out, []byte(pw), zipaes.Options{Progress: p.Add, Stop: stopRequested})
	p.Finish()
	if err != nil {
		return fmt.Errorf("Gegenprobe: %w", err)
	}
	if m != n {
		return fmt.Errorf("Gegenprobe: gefundene Dateien: %d von %d", m, n)
	}
	ui.OK("Verschlüsselt und geprüft: Dateien: %d, in %s", n, out)
	ui.Info("Öffnen: mit 7-Zip, WinRAR oder Keka (macOS), oder mit fpt decrypt. Der Windows-Explorer kann AES-ZIP nicht öffnen.")
	ui.Warn("Dateinamen und Größen sind in einer ZIP-Datei ohne Kennwort sichtbar. Sollen auch die Namen geheim bleiben: Datei-Tresor oder Container verwenden.")
	ui.Warn("Die Originale liegen unverschlüsselt weiter da. Nicht mehr gebraucht: mit „fpt shred“ sicher löschen.")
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
		pw, err := askNewPassword("Neues Kennwort (mindestens 8 Zeichen): ")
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
		if err := vault.Create(pos[1], pos[2], []byte(pw), *hidden, hidPw, stopped); err != nil {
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
		n, wasHidden, err := vault.Open(pos[1], []byte(pw), pos[2], stopped)
		if err != nil {
			return err
		}
		which := "Tresor"
		if wasHidden {
			which = "verborgener Tresor"
		}
		ui.OK("%s geöffnet: Dateien: %d, nach %s", which, n, pos[2])
		return nil
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (create, open)", pos[0])
}
