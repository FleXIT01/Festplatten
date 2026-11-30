package app

import (
	"fmt"
	"os"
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
		short: "BitLocker (Vista–Win11), LUKS1/2, VeraCrypt/TrueCrypt und APFS-FileVault entschlüsseln – Analyse oder entschlüsseltes Image",
		usage: `unlock QUELLE [--part N | --offset BYTES] [--out ENTSCHLÜSSELT.img] [--info]
       Schlüssel: Eingabe (verdeckt), oder Umgebungsvariable FPT_KEY / FPT_KEYFILE (.BEK)
       BitLocker: Kennwort, 48-stelliger Wiederherstellungsschlüssel oder .BEK-Datei
       VeraCrypt/TrueCrypt: Passwort (AES-256-XTS; ein verstecktes Volume wird automatisch mitversucht)
       Direkt in anderen Befehlen nutzbar: fpt undelete "crypt:/dev/sdb#2" --out gerettet`, run: cmdUnlock})
}

func cmdUnlock(args []string) error {
	c := find("unlock")
	fs := flags(c)
	partN := fs.Int("part", 0, "Partitionsnummer")
	offS := fs.String("offset", "", "Offset des verschlüsselten Volumes")
	out := fs.String("out", "", "entschlüsseltes Image schreiben (.img/.img.gz/.vhd)")
	info := fs.Bool("info", false, "nur Verschlüsselungsinfos anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	d, err := disk.Open(pos[0], disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer d.Close()
	var off int64
	switch {
	case *offS != "":
		if off, err = ui.ParseSize(*offS); err != nil {
			return err
		}
	case *partN > 0:
		if off, err = fde.ResolveOffset(d, fmt.Sprintf("#%d", *partN)); err != nil {
			return err
		}
	default:
		// erste verschlüsselte Partition suchen
		if !fde.IsLUKS(d, 0) && !fde.IsBitLocker(d, 0) {
			if t, err := part.Read(d); err == nil {
				for _, p := range t.Partitions {
					o := int64(p.StartLBA) * int64(t.SectorSize)
					if fde.IsLUKS(d, o) || fde.IsBitLocker(d, o) {
						off = o
						ui.Info("Verschlüsselte Partition %d gefunden", p.Index)
						break
					}
				}
			}
		}
	}
	if !fde.IsLUKS(d, off) && !fde.IsBitLocker(d, off) {
		if ap, aoff := findFileVault(d, off); ap != nil {
			if *out != "" && !*info {
				ui.Warn("FileVault verschlüsselt je Datei-Extent – ein entschlüsseltes Gesamt-Image ist nicht möglich; Dateien werden mit 'undelete' entschlüsselt gerettet.")
			}
			return unlockAPFS(ap, aoff, pos[0], *info)
		}
	}
	if *info {
		switch {
		case fde.IsBitLocker(d, off):
			inf, err := fde.InspectBitLocker(d, off)
			if err != nil {
				return err
			}
			ui.Printf("  BitLocker v%d\n  Verfahren: %s\n  Beschreibung: %s\n  Schutzarten: %s\n", inf.Version, fde.MethodName(inf.Method), inf.Description, strings.Join(inf.Protectors, ", "))
		case fde.IsLUKS(d, off):
			ui.Println("  LUKS-Container (Details nach Entsperren)")
		default:
			return fmt.Errorf("keine Verschlüsselung bei Offset %d gefunden", off)
		}
		return nil
	}
	v, err := fde.Unlock(d, off)
	if err != nil {
		return err
	}
	ui.OK("%s – entschlüsselte Größe %s", v.Info, ui.SI(v.Size()))
	if *out == "" {
		t, err := part.Read(v)
		if err == nil {
			printTable(t)
		}
		ui.Info("Inhalt nutzen: fpt undelete \"crypt:%s#…\" bzw. --out DATEI.img für ein entschlüsseltes Image", pos[0])
		return nil
	}
	if strings.HasSuffix(strings.ToLower(*out), ".vhd") {
		return fmt.Errorf("für VHD bitte 'fpt image create crypt:… ziel.vhd' verwenden")
	}
	p := ui.NewProgress("Entschlüsseln", v.Size())
	res, err := imaging.CreateImage(v, *out, imaging.Options{Compress: strings.HasSuffix(*out, ".gz"), Progress: p, Stop: &Stop}, &imaging.Meta{Tool: "fpt unlock", Source: v.Path(), Size: v.Size(), SectorSize: 512})
	if err != nil {
		return err
	}
	ui.OK("Entschlüsseltes Image: %s (%s, SHA-256 %s)", *out, ui.SI(res.Bytes), res.SHA256)
	return nil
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

func unlockAPFS(a *fsx.APFS, off int64, src string, infoOnly bool) error {
	ui.Printf("  APFS-Volume %q mit FileVault (Software-Verschlüsselung) bei Offset %d\n", a.VolumeName(), off)
	if infoOnly {
		return nil
	}
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword("Kennwort eines Benutzers oder Wiederherstellungsschlüssel: ")
	}
	if err := a.Unlock(pw); err != nil {
		if a.Hint() != "" {
			ui.Info("Kennworthinweis: %s", a.Hint())
		}
		return err
	}
	ui.OK("Kennwort korrekt – Volume-Schlüssel entschlüsselt.")
	ui.Info("Dateien retten (auch gelöschte): FPT_KEY=… fpt undelete %s --all --out ZIELORDNER", src)
	return nil
}
