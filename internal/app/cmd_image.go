package app

import (
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/ordered"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vdisk"
)

// imageOpts sind die Optionen von 'fpt image'.
type imageOpts struct {
	verify, skip         bool
	level                int
	forceSys, fixed      bool
	usedOnly, writeBlock bool
	encrypt              bool
	segSize              string        // E01: Größe je Segmentdatei
	e01                  vdisk.E01Meta // E01: Fallangaben
}

func cmdImage(args []string) error {
	c := find("image")
	fs := flags(c)
	o := &imageOpts{}
	fs.BoolVar(&o.verify, "verify", true, "nach dem Schreiben prüfen")
	fs.BoolVar(&o.skip, "skip-errors", false, "Lesefehler mit Nullen füllen")
	fs.IntVar(&o.level, "level", 6, "gzip-Kompression 1 (schnell) – 9 (klein)")
	fs.BoolVar(&o.forceSys, "force-system", false, "Systemlaufwerk als Ziel erlauben")
	fs.BoolVar(&o.fixed, "fixed", false, "VHD mit fester Größe statt dynamisch")
	fs.BoolVar(&o.usedOnly, "used-only", false, "nur belegte Bereiche sichern (NTFS, ext, FAT, exFAT); freier Platz wird als Nullen gespeichert")
	fs.BoolVar(&o.writeBlock, "write-block", false, "Quelle vorher per Software schreibschützen (forensisch)")
	fs.BoolVar(&o.encrypt, "encrypt", false, "Image verschlüsseln (LUKS2, AES-256-XTS, Argon2id; Kennwort per Eingabe oder FPT_KEY)")
	fs.StringVar(&o.e01.Case, "case", "", "E01: Aktenzeichen / Fallnummer")
	fs.StringVar(&o.e01.Evidence, "evidence", "", "E01: Beweismittelnummer")
	fs.StringVar(&o.e01.Examiner, "examiner", os.Getenv("FPT_OPERATOR"), "E01: Bearbeiter")
	fs.StringVar(&o.e01.Description, "description", "", "E01: Beschreibung")
	fs.StringVar(&o.e01.Notes, "notes", "", "E01: Notizen")
	fs.StringVar(&o.segSize, "segment-size", "1.4G", "E01: Größe je Segmentdatei (.E01, .E02 …)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	switch pos[0] {
	case "create", "erstellen":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		return o.create(pos[1], pos[2])
	case "restore", "zurueck", "zurück":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		return o.restore(pos[1], pos[2])
	case "verify", "pruefen", "prüfen":
		return verifyImage(pos[1])
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (create, restore, verify)", pos[0])
}

// create sichert srcPath; das Format richtet sich nach der Endung von dst.
func (o *imageOpts) create(srcPath, dst string) error {
	if err := checkImageTarget(srcPath, dst); err != nil {
		return err
	}
	if o.writeBlock {
		if err := writeBlock(srcPath, true); err != nil {
			return err
		}
	}
	// Direktmodus (ohne Seitencache) nur für Laufwerke – bei Dateien beliebiger Größe
	// würde er am nicht sektorausgerichteten Ende scheitern
	srcSt, _ := os.Stat(srcPath)
	src, err := disk.Open(srcPath, disk.OpenOptions{Direct: srcSt == nil || !srcSt.Mode().IsRegular()})
	if err != nil {
		return err
	}
	defer src.Close()
	inf := disk.InfoFor(srcPath)
	lower := strings.ToLower(dst)
	switch {
	case strings.HasSuffix(lower, ".e01"):
		return o.createE01(src, srcPath, dst, inf)
	case strings.HasSuffix(lower, ".vhd"):
		return o.createVHD(src, dst)
	case o.encrypt || strings.HasSuffix(lower, ".luks"):
		if strings.HasSuffix(lower, ".gz") {
			return fmt.Errorf("verschlüsselte Images werden nicht komprimiert – Endung .luks verwenden")
		}
		return createEncryptedImage(src, srcPath, dst, inf, o.unused(src), o.verify, o.skip)
	}
	return o.createRaw(src, srcPath, dst, inf)
}

// unused liefert mit --used-only die freien Bereiche, die nicht gelesen werden müssen.
func (o *imageOpts) unused(src disk.Device) [][2]int64 {
	if !o.usedOnly {
		return nil
	}
	return usedOnly(src)
}

// createRaw schreibt ein rohes Image, mit der Endung .gz komprimiert.
func (o *imageOpts) createRaw(src disk.Device, srcPath, dst string, inf *disk.Info) error {
	compress := strings.HasSuffix(strings.ToLower(dst), ".gz")
	meta := &imaging.Meta{Tool: "fpt", Created: time.Now(), Source: src.Path(), Model: inf.Model, Serial: inf.Serial, SectorSize: src.SectorSize()}
	p := ui.NewProgress("Image", src.Size())
	res, err := imaging.CreateImage(src, dst, imaging.Options{Compress: compress, Level: o.level, Verify: o.verify, SkipErrors: o.skip, Progress: p, Stop: &Stop, Unused: o.unused(src)}, meta)
	if err != nil {
		return err
	}
	st, _ := os.Stat(dst)
	var isz int64
	if st != nil {
		isz = st.Size()
	}
	ui.OK("Image erstellt: %s (%s → %s) in %s", dst, ui.SI(res.Bytes), ui.SI(isz), ui.Duration(res.Elapsed))
	ui.Printf("  SHA-256: %s\n  Metadaten: %s.json\n", res.SHA256, dst)
	caseLog("ergebnis", "Image erstellt: "+dst, map[string]string{"quelle": srcPath, "modell": inf.Model, "seriennr": inf.Serial,
		"sha256_inhalt": res.SHA256, "lesefehler": fmt.Sprint(res.ReadErrors)})
	return nil
}

// createE01 schreibt ein forensisches Abbild samt Fallangaben und Prüfsummen.
func (o *imageOpts) createE01(src disk.Device, srcPath, dst string, inf *disk.Info) error {
	ss, err := ui.ParseSize(o.segSize)
	if err != nil {
		return err
	}
	meta := o.e01
	meta.Model, meta.Serial = inf.Model, inf.Serial
	meta.Physical, meta.Removable = !src.IsFile(), inf.Removable
	meta.Tool = fpt.AppName + " " + fpt.Version
	p := ui.NewProgress("E01-Abbild", src.Size())
	res, err := vdisk.CreateE01(src, dst, vdisk.E01Options{SegmentSize: ss, Level: o.level, SkipErrors: o.skip, Progress: p, Stop: &Stop, Meta: meta})
	p.Finish()
	if err != nil {
		return err
	}
	ui.OK("E01-Abbild erstellt: Segmente: %d, %s in %s", len(res.Segments), ui.SI(res.Bytes), ui.Duration(res.Elapsed))
	caseLog("ergebnis", "E01-Abbild erstellt: "+dst, map[string]string{"quelle": srcPath, "modell": inf.Model, "seriennr": inf.Serial,
		"md5": res.MD5, "sha1": res.SHA1, "sha256": res.SHA256, "segmente": strings.Join(res.Segments, ", "),
		"lesefehler": fmt.Sprint(len(res.ReadErrors))})
	ui.Printf("  MD5:     %s\n  SHA-1:   %s\n  SHA-256: %s\n", res.MD5, res.SHA1, res.SHA256)
	if len(res.ReadErrors) > 0 {
		ui.Warn("Unlesbare Bereiche: %d (im Abbild vermerkt, mit Nullen gefüllt)", len(res.ReadErrors))
	}
	if o.verify {
		return verifyE01(dst)
	}
	return nil
}

func (o *imageOpts) createVHD(src disk.Device, dst string) error {
	p := ui.NewProgress("VHD-Image", src.Size())
	h, err := vdisk.CreateVHD(src, dst, !o.fixed, p, &Stop)
	p.Finish()
	if err != nil {
		return err
	}
	ui.OK("VHD erstellt: %s (in Windows per Datenträgerverwaltung einbindbar, Hyper-V/VirtualBox-kompatibel)", dst)
	ui.Printf("  SHA-256 des Inhalts: %s\n", h)
	return nil
}

// restore schreibt ein Image auf ein Laufwerk (nach Bestätigung) oder in eine Datei.
func (o *imageOpts) restore(img, target string) error {
	dstPath := disk.ResolvePath(target)
	if same, _ := sameTarget(img, dstPath); same {
		return fmt.Errorf("Image und Ziel sind dieselbe Datei – das würde das Image zerstören")
	}
	content, err := openImageContent(img) // vor der Rückfrage: ein unlesbares Image darf das Ziel nicht anrühren
	if err != nil {
		return err
	}
	if content != nil {
		defer content.Close()
	}
	dst, err := o.openRestoreTarget(dstPath)
	if err != nil {
		return err
	}
	defer dst.Close()
	p := ui.NewProgress("Wiederherstellung", 0)
	opt := imaging.Options{Verify: o.verify, Progress: p, Stop: &Stop}
	var res *imaging.Result
	if content != nil {
		p.Reset("Wiederherstellung", content.Size())
		res, err = imaging.Clone(content, dst, opt)
	} else {
		res, err = imaging.Restore(img, dst, opt)
	}
	_ = disk.RereadPartitions(dst)
	if err != nil {
		return err
	}
	ui.OK("Wiederhergestellt: %s in %s, SHA-256 %s", ui.SI(res.Bytes), ui.Duration(res.Elapsed), res.SHA256)
	return nil
}

func (o *imageOpts) openRestoreTarget(path string) (disk.Device, error) {
	if !isDev(path) {
		return disk.Open(path, disk.OpenOptions{Write: true, Create: true})
	}
	d, inf, err := openForWrite(path, o.forceSys, true)
	if err != nil {
		return nil, err
	}
	if !ui.ConfirmDestructive("JA", "%s wird mit dem Image überschrieben", describe(inf)) {
		d.Close()
		return nil, fmt.Errorf("abgebrochen")
	}
	return d, nil
}

// verifyImage vergleicht den Inhalt eines Images mit der beim Erstellen notierten Prüfsumme.
func verifyImage(img string) error {
	if strings.HasSuffix(strings.ToLower(img), ".e01") {
		return verifyE01(img)
	}
	m := imaging.ReadMeta(img)
	h, n, err := hashImageContent(img, m)
	if err != nil {
		return err
	}
	ui.Printf("  Inhalt: %s, SHA-256 %s\n", ui.SI(n), h)
	if m == nil {
		ui.Info("keine Metadaten (.json) – keine Referenzprüfsumme")
		return nil
	}
	if strings.EqualFold(m.SHA256, h) && m.Size == n {
		ui.OK("Image unversehrt (entspricht Quelle %s, %s)", m.Source, m.Created.Format("02.01.2006"))
		return nil
	}
	return fmt.Errorf("Image BESCHÄDIGT: erwartet %s", m.SHA256)
}

// hashImageContent berechnet die Prüfsumme des Inhalts, bei Containern (LUKS, VHD …) nach dem Öffnen.
func hashImageContent(img string, m *imaging.Meta) (string, int64, error) {
	p := ui.NewProgress("Prüfe Image", 0)
	if m != nil {
		p.Reset("Prüfe Image", m.Size)
	}
	content, err := openImageContent(img)
	if err != nil {
		return "", 0, err
	}
	if content == nil {
		return imaging.HashImage(img, p, &Stop)
	}
	defer content.Close()
	n := content.Size()
	if m != nil && m.Size > 0 && m.Size <= n {
		n = m.Size // Container ist auf ganze Sektoren aufgerundet
	}
	p.Reset("Prüfe Image", n)
	h, err := imaging.HashDevice(content, n, 4<<20, p, &Stop)
	p.Finish()
	return h, n, err
}

// verifyE01 liest das ganze Abbild und vergleicht mit den darin gespeicherten Hashwerten.
func verifyE01(path string) error {
	wantMD5, wantSHA1, errs, err := vdisk.E01StoredHashes(path)
	if err != nil {
		return err
	}
	d, _, err := vdisk.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	hm, hs := md5.New(), sha1.New()
	p := ui.NewProgress("Prüfe E01", d.Size())
	err = imaging.HashInto(d, d.Size(), 4<<20, ordered.Workers(), p, nil, &Stop, hm, hs)
	p.Finish()
	if err != nil {
		return fmt.Errorf("Abbild nicht lesbar: %v", err)
	}
	gotMD5, gotSHA1 := hex.EncodeToString(hm.Sum(nil)), hex.EncodeToString(hs.Sum(nil))
	ui.Printf("  MD5   gespeichert %s, berechnet %s\n", wantMD5, gotMD5)
	if wantSHA1 != "" {
		ui.Printf("  SHA-1 gespeichert %s, berechnet %s\n", wantSHA1, gotSHA1)
	}
	if len(errs) > 0 {
		ui.Warn("bei der Sicherung vermerkte unlesbare Bereiche: %d", len(errs))
	}
	if gotMD5 != wantMD5 || (wantSHA1 != "" && gotSHA1 != wantSHA1) {
		return fmt.Errorf("E01-Abbild BESCHÄDIGT oder verändert – Hashwerte stimmen nicht")
	}
	ui.OK("E01-Abbild unversehrt – Hashwerte stimmen überein")
	return nil
}

// newImagePassword liefert das Kennwort für ein neues verschlüsseltes Image (FPT_KEY oder zweimalige Eingabe).
func newImagePassword() (string, error) { return askNewPassword("Kennwort für das Image: ") }

// askNewPassword fragt ein neues Kennwort ab (FPT_KEY oder zweimalige Eingabe) und lehnt ab, was später Ärger macht.
func askNewPassword(prompt string) (string, error) { return askNewPasswordEnv("FPT_KEY", prompt) }

func askNewPasswordEnv(env, prompt string) (string, error) {
	pw := os.Getenv(env)
	if pw == "" {
		pw = ui.ReadPassword(prompt)
		if pw != "" && ui.ReadPassword("Kennwort wiederholen: ") != pw {
			return "", fmt.Errorf("die Kennwörter stimmen nicht überein")
		}
	}
	if len([]rune(pw)) < 8 {
		return "", fmt.Errorf("Kennwort zu kurz – mindestens 8 Zeichen")
	}
	if strings.TrimSpace(pw) != pw {
		return "", fmt.Errorf("das Kennwort beginnt oder endet mit einem Leerzeichen – das geht beim Eintippen später leicht verloren")
	}
	return pw, nil
}

// createEncryptedImage sichert src in einen LUKS2-Container (lesbar mit cryptsetup und als crypt:DATEI).
func createEncryptedImage(src disk.Device, srcName, path string, inf *disk.Info, unused [][2]int64, verify, skip bool) error {
	pw, err := newImagePassword()
	if err != nil {
		return err
	}
	ui.Info("Schlüssel wird abgeleitet (Argon2id, 256 MiB) …")
	var res *imaging.Result
	err = atomicfile.Create(path, func(tmp string) error {
		v, err := fde.CreateLUKS2(tmp, []byte(pw), fde.CreateOptions{Label: "fpt-image", MinSize: src.Size()})
		if err != nil {
			return err
		}
		p := ui.NewProgress("Verschlüsseltes Image", src.Size())
		res, err = imaging.Clone(src, v, imaging.Options{Verify: verify, SkipErrors: skip, Progress: p, Stop: &Stop, Unused: unused, ZeroFill: true})
		if cerr := v.Close(); err == nil {
			err = cerr
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := imaging.WriteMeta(path, &imaging.Meta{Tool: "fpt", Created: time.Now(), Source: src.Path(), Model: inf.Model, Serial: inf.Serial, Size: res.Bytes,
		SectorSize: src.SectorSize(), SHA256: res.SHA256, ReadErrors: res.ReadErrors, Encrypted: true}); err != nil {
		return err
	}
	ui.OK("Verschlüsseltes Image erstellt: %s (%s, LUKS2 AES-256-XTS) in %s", path, ui.SI(res.Bytes), ui.Duration(res.Elapsed))
	ui.Printf("  SHA-256 des Inhalts: %s\n  Metadaten: %s.json\n", res.SHA256, path)
	ui.Info("Öffnen: fpt … crypt:%s  ·  Linux: cryptsetup open %s sicherung", path, path)
	ui.Warn("Ohne Kennwort ist das Image nicht wiederherstellbar – Kennwort sicher aufbewahren.")
	caseLog("ergebnis", "Verschlüsseltes Image erstellt: "+path, map[string]string{"quelle": srcName, "modell": inf.Model, "seriennr": inf.Serial,
		"sha256_inhalt": res.SHA256, "lesefehler": fmt.Sprint(res.ReadErrors), "verschluesselung": "LUKS2 aes-xts-plain64"})
	return nil
}

// openImageContent öffnet den Inhalt eines Images, das in einem Container steckt: LUKS (fragt nach dem Kennwort),
// VHD, VHDX, VMDK, VDI, QCOW2, E01, DMG. Bei rohen und mit gzip gepackten Images liefert es nil, nil –
// die werden Byte für Byte gelesen.
func openImageContent(path string) (disk.Device, error) {
	if m := imaging.ReadMeta(path); m != nil && !m.Encrypted {
		return nil, nil // von fpt roh gesichert – auch wenn das Laufwerk selbst mit LUKS beginnt
	}
	d, virtual, err := vdisk.Open(path)
	if err != nil || virtual {
		return d, err
	}
	raw, err := disk.Open(path, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	luks := fde.IsLUKS(raw, 0)
	raw.Close()
	if !luks {
		return nil, nil
	}
	return disk.Open("crypt:"+path, disk.OpenOptions{})
}
