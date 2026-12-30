package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "unlock", aliases: []string{"entsperren"}, group: "Datenrettung",
		short: "Verschlüsseltes Laufwerk öffnen: BitLocker, LUKS, VeraCrypt/TrueCrypt und FileVault – Dateien herausholen, im Dateimanager öffnen oder als Image sichern",
		usage: `unlock QUELLE                  (Art erkennen, Kennwort prüfen, Inhalt nennen)
       unlock QUELLE --files ORDNER   (alle Dateien entschlüsselt in einen Ordner kopieren; das Laufwerk wird nur gelesen)
       unlock QUELLE --mount [--read-only]   (im System öffnen, danach wie ein normales Laufwerk zu benutzen)
       unlock QUELLE --lock           (wieder schließen)
       unlock QUELLE --remove [--journal ORDNER|/dev/sdX] [--skip-bad]   (Verschlüsselung entfernen, die Daten bleiben:
           LUKS und VeraCrypt überall, BitLocker unter Windows, FileVault unter macOS. Nach einer Unterbrechung
           denselben Befehl noch einmal aufrufen, fpt macht dort weiter)
       unlock QUELLE --out OFFEN.img  (ganzes Laufwerk entschlüsselt als Image)
       unlock QUELLE --info           (Verfahren und Schutzarten, ohne Kennwort)
       Die verschlüsselte Partition findet fpt selbst, sonst --part N oder --offset BYTES.
       Schlüssel: Eingabe (verdeckt), oder Umgebungsvariable FPT_KEY / FPT_KEYFILE (.BEK)
       BitLocker: Kennwort, 48-stelliger Wiederherstellungsschlüssel oder .BEK-Datei
       VeraCrypt/TrueCrypt: Kennwort, PIM über FPT_PIM; ein verstecktes Volume wird automatisch mitversucht
       Direkt in anderen Befehlen nutzbar: fpt undelete "crypt:/dev/sdb" --out gerettet`, run: cmdUnlock})
}

type unlockOpts struct {
	path, out, files string
	mount, ro, info  bool
}

func cmdUnlock(args []string) error {
	c := find("unlock")
	fs := flags(c)
	partN := fs.Int("part", 0, "Partitionsnummer")
	offS := fs.String("offset", "", "Offset des verschlüsselten Volumes")
	out := fs.String("out", "", "entschlüsseltes Image schreiben (.img/.img.gz)")
	files := fs.String("files", "", "alle Dateien entschlüsselt in diesen Ordner kopieren")
	mount := fs.Bool("mount", false, "im System öffnen (Linux: alle Arten, Windows: BitLocker, macOS: FileVault)")
	ro := fs.Bool("read-only", false, "mit --mount: nur lesend öffnen")
	lock := fs.Bool("lock", false, "ein mit --mount geöffnetes Laufwerk wieder schließen")
	remove := fs.Bool("remove", false, "Verschlüsselung entfernen, die Daten bleiben (LUKS und VeraCrypt überall, BitLocker unter Windows, FileVault unter macOS)")
	journal := fs.String("journal", "", "mit --remove (LUKS, VeraCrypt): Ordner oder Laufwerk für das Journal, im Live-System nötig")
	skipBad := fs.Bool("skip-bad", false, "mit --remove (LUKS, VeraCrypt): unlesbare Stellen durch Nullen ersetzen statt abzubrechen")
	info := fs.Bool("info", false, "nur Verschlüsselungsinfos anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	switch {
	case *lock:
		return lockSystem(pos[0])
	case *remove:
		return (&keepJob{undo: true, part: *partN, journal: *journal, skipBad: *skipBad}).remove(pos[0])
	case *mount && runtime.GOOS == "windows":
		return mountWindows(pos[0])
	}
	o := unlockOpts{path: pos[0], out: *out, files: *files, mount: *mount, ro: *ro, info: *info}
	if strings.HasSuffix(strings.ToLower(o.out), ".vhd") {
		return fmt.Errorf("für VHD bitte 'fpt image create crypt:… ziel.vhd' verwenden")
	}
	d, err := disk.Open(o.path, disk.OpenOptions{})
	if err != nil {
		return err
	}
	closed := false
	closeD := func() {
		if !closed {
			closed = true
			d.Close()
		}
	}
	defer closeD()
	fixed := *offS != "" || *partN > 0
	at, err := unlockAt(d, *offS, *partN)
	if err != nil {
		return err
	}
	found, _ := fde.Locate(d)
	if !fixed && len(found) > 0 {
		at = found[0]
		if at.Part > 0 {
			ui.Info("Verschlüsselte Partition %d gefunden", at.Part)
		}
	}
	if !fde.IsLUKS(d, at.Offset) && !fde.IsBitLocker(d, at.Offset) {
		if ap, aoff := findFileVault(d, at.Offset); ap != nil {
			return unlockFileVault(ap, aoff, o, closeD)
		}
	}
	if o.info {
		if len(found) > 1 && !fixed {
			return cryptInfos(d, found)
		}
		return cryptInfo(d, at)
	}
	var v *fde.Volume
	if fixed {
		v, err = fde.Unlock(d, at.Offset)
	} else {
		v, at, err = fde.UnlockAuto(d)
	}
	if err != nil {
		return fde.HintKey(err)
	}
	ui.OK("%s – entschlüsselte Größe %s", v.Info, ui.SI(v.Size()))
	fsName := describeInside(v)
	src := "crypt:" + o.path
	if at.Part > 0 {
		src += fmt.Sprintf("#%d", at.Part)
	} else if at.Offset > 0 {
		src += fmt.Sprintf("@%d", at.Offset)
	}
	switch {
	case o.files != "":
		closeD()
		return copyOut(src, o.files)
	case o.mount:
		closeD()
		return mountLinux(o.path, at, v, fsName, o.ro)
	case o.out == "":
		ui.Info("Dateien herausholen: fpt unlock %s --files ZIELORDNER – im Dateimanager öffnen: --mount – als Image: --out DATEI.img", o.path)
		return nil
	}
	return unlockImage(v, o.out)
}

// unlockAt: die mit --offset oder --part gewählte Stelle (sonst der Anfang).
func unlockAt(d disk.Device, off string, partN int) (at fde.Found, err error) {
	switch {
	case off != "":
		if at.Offset, err = ui.ParseSize(off); err != nil {
			return at, err
		}
	case partN > 0:
		at.Part = partN
		if at.Offset, err = fde.ResolveOffset(d, fmt.Sprintf("#%d", partN)); err != nil {
			return at, err
		}
	}
	return at, nil
}

func unlockFileVault(ap *fsx.APFS, aoff int64, o unlockOpts, closeD func()) error {
	switch {
	case o.files != "" && !o.info:
		if err := unlockAPFS(ap, aoff, false); err != nil {
			return err
		}
		closeD()
		return copyOut("crypt:"+o.path, o.files)
	case o.mount:
		closeD()
		return mountMac(o.path)
	case o.out != "" && !o.info:
		return fmt.Errorf("FileVault verschlüsselt jede Datei einzeln, ein entschlüsseltes Image gibt es deshalb nicht – die Dateien mit --files herausholen")
	}
	return unlockAPFS(ap, aoff, o.info)
}

func cryptInfos(d disk.Device, found []fde.Found) error {
	for _, f := range found {
		if err := cryptInfo(d, f); err != nil {
			return err
		}
	}
	return nil
}

func unlockImage(v *fde.Volume, out string) error {
	p := ui.NewProgress("Entschlüsseln", v.Size())
	res, err := imaging.CreateImage(v, out, imaging.Options{Compress: strings.HasSuffix(out, ".gz"), Progress: p, Stop: &Stop}, &imaging.Meta{Tool: "fpt unlock", Source: v.Path(), Size: v.Size(), SectorSize: 512})
	if err != nil {
		return err
	}
	ui.OK("Entschlüsseltes Image: %s (%s, SHA-256 %s)", out, ui.SI(res.Bytes), res.SHA256)
	return nil
}

// cryptInfo zeigt, was ohne Kennwort zu sehen ist.
func cryptInfo(d disk.Device, f fde.Found) error {
	if f.Part > 0 {
		ui.Printf("  Partition %d\n", f.Part)
	}
	switch {
	case fde.IsBitLocker(d, f.Offset):
		inf, err := fde.InspectBitLocker(d, f.Offset)
		if err != nil {
			return err
		}
		ui.Printf("  BitLocker v%d\n  Verfahren: %s\n  Beschreibung: %s\n  Schutzarten: %s\n", inf.Version, fde.MethodName(inf.Method), inf.Description, ui.TList(inf.Protectors))
	case fde.IsLUKS(d, f.Offset):
		inf, err := fde.InspectLUKS(d, f.Offset)
		if err != nil {
			return err
		}
		ui.Printf("  LUKS%d\n  Verfahren: %s, %d Bit, Sektoren zu %d Bytes\n  Name: %s\n  Belegte Schlüsselplätze: %d (%s)\n", inf.Version, inf.Cipher, inf.Bits, inf.Sector, inf.Label, len(inf.Keyslots), strings.Join(inf.Keyslots, ", "))
	default:
		return fmt.Errorf("keine Verschlüsselung zu erkennen. VeraCrypt sieht von außen wie Zufallsdaten aus – dafür gleich mit dem Kennwort öffnen")
	}
	return nil
}

// describeInside nennt das Dateisystem im geöffneten Bereich.
func describeInside(v *fde.Volume) string {
	if i := fsx.Detect(v, 0); i != nil {
		name := i.Type
		if i.Label != "" {
			name += " „" + i.Label + "“"
		}
		ui.Info("Inhalt: %s", name)
		return i.Type
	}
	if t, err := part.Read(v); err == nil && len(t.Partitions) > 0 {
		printTable(t)
		return ""
	}
	ui.Warn("Das Kennwort stimmt, im Inneren ist aber kein bekanntes Dateisystem (leer oder beschädigt).")
	return ""
}

// copyOut kopiert alle vorhandenen Dateien entschlüsselt in einen Ordner.
func copyOut(src, dir string) error {
	l, _ := os.ReadDir(dir)
	err := cmdUndelete([]string{src, "--existing", "--out", dir})
	if len(l) == 0 { // neuer Ordner: gehört dem angemeldeten Benutzer, auch wenn die Rettung unvollständig ist und fpt mit Administratorrechten läuft
		if uid, gid, ok := deskOwner(); ok {
			_ = filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
				if err == nil {
					_ = os.Lchown(p, uid, gid)
				}
				return nil
			})
		}
	}
	return err
}

// findFileVault sucht ein FileVault-verschlüsseltes APFS-Volume (direkt oder in Partitionen).
func findFileVault(d disk.Device, off int64) (*fsx.APFS, int64) {
	r := disk.NewAlignedReader(d)
	offs := []int64{off}
	if t, err := part.Read(d); err == nil && off == 0 {
		for _, p := range t.Partitions {
			offs = append(offs, int64(p.StartLBA)*int64(t.SectorSize))
		}
	}
	for _, o := range offs {
		if a, err := fsx.OpenAPFS(r, o); err == nil {
			for i := 0; i < a.Volumes(); i++ {
				if a.SelectVolume(i) == nil && a.Encrypted() {
					return a, o
				}
			}
		}
	}
	return nil, 0
}

func unlockAPFS(a *fsx.APFS, off int64, infoOnly bool) error {
	ui.Printf("  APFS-Volume %q mit FileVault (Software-Verschlüsselung) bei Offset %d\n", a.VolumeName(), off)
	if infoOnly {
		return nil
	}
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword("Kennwort eines Benutzers oder Wiederherstellungsschlüssel: ")
		os.Setenv("FPT_KEY", pw) // für den Zugriff auf die Dateien gleich danach
	}
	if err := a.Unlock(pw); err != nil {
		if a.Hint() != "" {
			ui.Info("Kennworthinweis: %s", a.Hint())
		}
		return err
	}
	ui.OK("Kennwort korrekt – Volume-Schlüssel entschlüsselt.")
	return nil
}
