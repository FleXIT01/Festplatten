package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func cmdClone(args []string) error {
	c := find("clone")
	fs := flags(c)
	verify := fs.Bool("verify", true, "Ziel nach dem Klonen per SHA-256 prüfen")
	skip := fs.Bool("skip-errors", false, "Lesefehler mit Nullen füllen (für defekte Quellen besser: fpt rescue)")
	sizeS := fs.String("size", "", "nur die ersten N Bytes klonen (z. B. auf kleineres Ziel)")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk als Ziel erlauben")
	usedOnlyF := fs.Bool("used-only", false, "nur belegte Bereiche der Dateisysteme kopieren (NTFS, ext, FAT, exFAT) – viel schneller; freier Platz im Ziel bleibt unverändert")
	extend := fs.Bool("extend", false, "größeres Ziel: danach GPT-Sicherung ans Ende und die größte Partition (C:) samt Dateisystem auf den neuen Platz ausdehnen")
	resume := fs.Bool("resume", true, "nach einem Abbruch beim nächsten gleichen Aufruf dort weitermachen, wo es aufgehört hat")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	var size int64
	if *sizeS != "" {
		if size, err = ui.ParseSize(*sizeS); err != nil {
			return err
		}
	}
	adminHint()
	src, err := disk.Open(pos[0], disk.OpenOptions{Direct: true})
	if err != nil {
		return err
	}
	defer src.Close()
	dstPath := disk.ResolvePath(pos[1])
	if same, _ := sameTarget(pos[0], dstPath); same || dstPath == src.Path() {
		return fmt.Errorf("Quelle und Ziel sind identisch") // auch über Aliase wie /dev/disk/by-id/… oder Verknüpfungen
	}
	var dst disk.Device
	var inf *disk.Info
	devTarget := isDev(dstPath) || simEnabled(dstPath)
	if devTarget {
		// ohne Write-Through (Windows): Gesichert wird mit Sync an den Fortsetzungspunkten und am Ende
		dst, inf, err = openForWriteOpt(dstPath, *forceSys, disk.OpenOptions{Direct: true, NoWriteThrough: true})
	} else {
		dst, err = disk.Open(dstPath, disk.OpenOptions{Write: true, Create: true})
		inf = disk.InfoFor(dstPath)
	}
	if err != nil {
		return err
	}
	dstOpen := true
	defer func() {
		if dstOpen {
			dst.Close()
		}
	}()
	srcInf := disk.InfoFor(pos[0])
	ui.Printf("  Quelle: %s\n  Ziel:   %s\n", describe(srcInf), describe(inf))
	// etwas kleineres Ziel (z. B. 500 GB statt 512 GB): passt alles Belegte darauf, wird bis zum Ende des Ziels geklont
	fixGPT := false
	if devTarget && size == 0 && dst.Size() < src.Size() {
		fit, gpt, err := fitSmallerTarget(src, dst.Size())
		if err != nil {
			return err
		}
		size, fixGPT = fit, gpt
		ui.Info("Das Ziel ist kleiner als die Quelle (%s statt %s), aber alle Partitionen passen darauf – geklont werden die ersten %s.",
			ui.SI(dst.Size()), ui.SI(src.Size()), ui.SI(size))
	}
	if devTarget && !ui.ConfirmDestructive("Ziel "+dstPath+" wird vollständig überschrieben", "KLONEN") {
		return fmt.Errorf("abgebrochen")
	}
	total := src.Size()
	if size > 0 {
		total = size
	}
	var unused [][2]int64
	if *usedOnlyF {
		unused = usedOnly(src)
	} else if u, ok := src.(interface{ UnusedRanges() [][2]int64 }); ok {
		unused = u.UnusedRanges() // Sicherungsstand: nicht gesicherte (freie) Bereiche nicht schreiben
	}
	o := imaging.Options{Verify: *verify, SkipErrors: *skip, Size: size, Stop: &Stop, Unused: unused, TableLast: devTarget,
		Log: func(m string) { ui.Info("%s", m) }}
	if srcInf != nil && srcInf.Rotational || inf != nil && inf.Rotational {
		o.Rotational = true // Festplatten: weniger gleichzeitige Aufträge, sonst springt der Kopf hin und her
	}
	if *resume {
		o.StateFile, o.StateKey, o.SrcID, o.DstID = cloneStateFor(pos[0], dstPath, srcInf, inf, src.Size())
	}
	o.Progress = ui.NewProgress("Klonen", total)
	res, err := imaging.Clone(src, dst, o)
	_ = disk.RereadPartitions(dst)
	if err != nil {
		if o.StateFile != "" && fileExists(o.StateFile) && !errors.Is(err, imaging.ErrStopped) {
			ui.Info("Der bisher kopierte Teil ist gesichert: Denselben Klonauftrag einfach noch einmal starten – es geht an dieser Stelle weiter.")
		}
		if errors.Is(err, imaging.ErrStopped) && o.StateFile != "" && fileExists(o.StateFile) {
			ui.Info("Abgebrochen. Derselbe Klonauftrag macht später an dieser Stelle weiter.")
		}
		return err
	}
	if fixGPT {
		// Sicherungskopie der GPT an das (kleinere) Ende des Ziels
		_, notes, ferr := part.Fix(dst)
		if ferr != nil {
			return fmt.Errorf("Partitionstabelle des Ziels: %v", ferr)
		}
		for _, n := range notes {
			ui.Info("%s", n)
		}
		_ = dst.Sync()
		_ = disk.RereadPartitions(dst)
	}
	ui.OK("Geklont: %s in %s (%.0f MB/s)", ui.SI(res.Bytes), ui.Duration(res.Elapsed), float64(res.Bytes)/res.Elapsed.Seconds()/1e6)
	if res.Skipped > 0 {
		ui.Info("%s freier Platz übersprungen (nicht gelesen, nicht geschrieben)", ui.SI(res.Skipped))
	}
	ui.Printf("  SHA-256: %s\n", res.SHA256)
	if res.Verified {
		ui.OK("Verifikation erfolgreich")
	}
	if res.ReadErrors > 0 {
		ui.Warn("%d unlesbare Sektoren wurden mit Nullen gefüllt", res.ReadErrors)
	}
	if dst.Size() > src.Size() {
		if !*extend {
			ui.Info("Ziel ist größer: 'fpt part ausdehnen %s' nimmt den neuen Platz dazu (bzw. gleich beim Klonen --extend).", dstPath)
			return nil
		}
		dst.Close()
		dstOpen = false
		return extendAfterClone(dstPath, *forceSys)
	}
	if *extend {
		ui.Info("Ziel ist nicht größer als die Quelle – nichts auszudehnen.")
	}
	return nil
}

// fitSmallerTarget prüft, ob alle Partitionen der Quelle auf ein kleineres Ziel passen, und liefert die
// zu klonende Länge (= Größe des Ziels) sowie ob danach die GPT-Sicherungskopie ans Ende muss.
func fitSmallerTarget(src disk.Device, dstSize int64) (int64, bool, error) {
	t, err := part.Read(src)
	if err != nil || t.Kind == "none" || len(t.Partitions) == 0 {
		return 0, false, fmt.Errorf("Ziel (%s) ist kleiner als die Quelle (%s), und die Quelle hat keine lesbare Partitionstabelle – mit --size begrenzen oder größeres Ziel wählen",
			ui.SI(dstSize), ui.SI(src.Size()))
	}
	ss := int64(t.SectorSize)
	var end int64
	for _, p := range t.Partitions {
		if e := (int64(p.EndLBA) + 1) * ss; e > end {
			end = e
		}
	}
	need := end
	if t.Kind == "gpt" {
		need += 33 * ss // Sicherungskopie der GPT am Ende
	}
	if need > dstSize {
		return 0, false, fmt.Errorf("Die letzte Partition der Quelle endet bei %s, das Ziel hat nur %s. Zuerst die letzte Partition der Quelle um mindestens %s verkleinern („Partition verkleinern“ bzw. fpt part verkleinern) und dann klonen.",
			ui.SI(end), ui.SI(dstSize), ui.SI(need-dstSize))
	}
	return dstSize / ss * ss, t.Kind == "gpt", nil
}

// cloneStateFor: Statusdatei und Schlüssel für das Fortsetzen – je Quelle/Ziel (Seriennummer + Pfad + Größe).
func cloneStateFor(srcPath, dstPath string, si, di *disk.Info, srcSize int64) (file string, key []byte, sid, did string) {
	id := func(p string, i *disk.Info) string {
		if i != nil && i.Serial != "" {
			return i.Serial + "|" + p
		}
		return p
	}
	sid, did = id(srcPath, si)+"|"+strconv.FormatInt(srcSize, 10), id(dstPath, di)
	dir := cert.KeyDir()
	if os.MkdirAll(dir, 0o700) != nil {
		return "", nil, "", ""
	}
	h := sha256.Sum256([]byte(sid + "\x00" + did))
	file = filepath.Join(dir, ".fpt-klon-"+hex.EncodeToString(h[:8])+".state")
	if k, err := cert.LoadOrCreateKey(); err == nil {
		kh := sha256.Sum256(append([]byte("fpt-clone-state-v1\x00"), k.Seed()...))
		key = kh[:]
	}
	return file, key, sid, did
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// extendAfterClone: nach dem Klonen auf ein größeres Laufwerk die GPT-Sicherung ans Ende legen und die
// größte Partition samt Dateisystem auf den neuen Platz vergrößern (Partitionen dahinter ans Ende).
// Ohne Journal: die Quelle ist ja unverändert – bricht es ab, wird einfach neu geklont.
func extendAfterClone(dstPath string, forceSys bool) error {
	d, _, err := openForWrite(dstPath, forceSys, false)
	if err != nil {
		return err
	}
	t, err := part.Read(d)
	if err == nil && t.Kind == "gpt" {
		if _, notes, ferr := part.Fix(d); ferr != nil {
			err = ferr
		} else {
			for _, n := range notes {
				ui.Info("%s", n)
			}
		}
	}
	d.Close()
	if err != nil {
		return fmt.Errorf("Partitionstabelle des Ziels: %v", err)
	}
	ui.Header("Neuen Platz dazunehmen")
	return cmdPartUmbau(find("part"), "ausdehnen", []string{"ausdehnen", dstPath},
		umbauOpts{probe: "auto", noJournal: true, forceSys: forceSys})
}
