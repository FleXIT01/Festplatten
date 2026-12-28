package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/flexit01/festplatten/internal/atomicfile"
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
	j := &cloneJob{src: src, dstPath: disk.ResolvePath(pos[1]), forceSys: *forceSys}
	if same, _ := sameTarget(pos[0], j.dstPath); same || j.dstPath == src.Path() {
		return fmt.Errorf("Quelle und Ziel sind identisch") // auch über Aliase wie /dev/disk/by-id/… oder Verknüpfungen
	}
	if err := j.openTarget(pos[0], *resume); err != nil {
		return err
	}
	defer j.closeTarget()
	srcInf := disk.InfoFor(pos[0])
	ui.Printf("  Quelle: %s\n  Ziel:   %s\n", describe(srcInf), describe(j.inf))
	if size, err = j.fit(size); err != nil {
		return err
	}
	if j.device && !ui.ConfirmDestructive("KLONEN", "Ziel %s wird vollständig überschrieben", j.dstPath) {
		return fmt.Errorf("abgebrochen")
	}
	o := imaging.Options{Verify: *verify, SkipErrors: *skip, Size: size, Stop: &Stop, TableLast: j.device,
		Log: func(m string) { ui.Info("%s", m) }}
	if *usedOnlyF {
		o.Unused = usedOnly(src)
	} else if u, ok := src.(interface{ UnusedRanges() [][2]int64 }); ok {
		o.Unused = u.UnusedRanges() // Sicherungsstand: nicht gesicherte (freie) Bereiche nicht schreiben
	}
	if srcInf != nil && srcInf.Rotational || j.inf != nil && j.inf.Rotational {
		o.Rotational = true // Festplatten: weniger gleichzeitige Aufträge, sonst springt der Kopf hin und her
	}
	if *resume {
		o.StateFile, o.StateKey, o.SrcID, o.DstID = cloneStateFor(pos[0], j.dstPath, srcInf, j.inf, src.Size())
	}
	if err := j.copy(o); err != nil {
		j.dropPartial(o.StateFile)
		return err
	}
	return j.useNewSpace(*extend)
}

// cloneJob ist ein Klonauftrag; die Methoden sind seine Schritte in der Reihenfolge des Ablaufs.
type cloneJob struct {
	src      disk.Device
	dst      disk.Device // nil nach closeTarget
	dstPath  string
	inf      *disk.Info // Ziel
	device   bool       // Ziel ist ein Laufwerk, keine Datei
	tmp      string     // Datei als Ziel: so heißt sie, bis sie fertig ist
	forceSys bool
	fixGPT   bool // Sicherungskopie der GPT muss danach ans Ende des kleineren Ziels
}

func (j *cloneJob) openTarget(srcPath string, resume bool) (err error) {
	if j.device = isDev(j.dstPath) || simEnabled(j.dstPath); j.device {
		// ohne Write-Through (Windows): Gesichert wird mit Sync an den Fortsetzungspunkten und am Ende
		j.dst, j.inf, err = openForWriteOpt(j.dstPath, j.forceSys, disk.OpenOptions{Direct: true, NoWriteThrough: true})
		return err
	}
	return j.openFile(srcPath, resume)
}

// openFile: In eine Datei wird unter einem Zwischennamen geklont; den endgültigen bekommt sie erst, wenn sie fertig
// ist. Zum Fortsetzen bleibt die Zwischendatei liegen.
func (j *cloneJob) openFile(srcPath string, resume bool) (err error) {
	if st, serr := os.Stat(j.dstPath); serr == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s ist keine normale Datei", j.dstPath)
	}
	j.inf = disk.InfoFor(j.dstPath)
	j.tmp = j.dstPath + ".fpt-neu"
	state, _, _, _ := cloneStateFor(srcPath, j.dstPath, disk.InfoFor(srcPath), j.inf, j.src.Size())
	switch {
	case resume && state != "" && fileExists(state) && fileExists(j.tmp): // dort weitermachen
	default: // neu beginnen; ein Stand ohne seine Zwischendatei würde Lücken lassen
		if state != "" {
			_ = os.Remove(state)
		}
		_ = os.Remove(j.tmp)
	}
	j.dst, err = disk.Open(j.tmp, disk.OpenOptions{Write: true, Create: true})
	return atomicfile.Named(err, j.tmp, j.dstPath)
}

// dropPartial: Ohne Stand zum Fortsetzen ist die Zwischendatei nutzlos und belegt nur Platz.
func (j *cloneJob) dropPartial(state string) {
	if j.tmp == "" {
		return
	}
	j.closeTarget()
	if state == "" || !fileExists(state) {
		_ = os.Remove(j.tmp)
		return
	}
	ui.Info("Unfertig liegt der Klon unter %s", j.tmp)
}

// nameTarget gibt der fertigen Datei ihren Namen.
func (j *cloneJob) nameTarget() error {
	if j.tmp == "" {
		return nil
	}
	j.closeTarget()
	return atomicfile.Finish(j.tmp, j.dstPath)
}

func (j *cloneJob) closeTarget() {
	if j.dst != nil {
		j.dst.Close()
		j.dst = nil
	}
}

// fit liefert die zu klonende Länge (0: alles). Auf ein etwas kleineres Ziel (z. B. 500 GB statt 512 GB) wird bis
// zu dessen Ende geklont, wenn alle Partitionen darauf passen.
func (j *cloneJob) fit(size int64) (int64, error) {
	if !j.device || size != 0 || j.dst.Size() >= j.src.Size() {
		return size, nil
	}
	size, gpt, err := fitSmallerTarget(j.src, j.dst.Size())
	if err != nil {
		return 0, err
	}
	j.fixGPT = gpt
	ui.Info("Das Ziel ist kleiner als die Quelle (%s statt %s), aber alle Partitionen passen darauf – geklont werden die ersten %s.",
		ui.SI(j.dst.Size()), ui.SI(j.src.Size()), ui.SI(size))
	return size, nil
}

func (j *cloneJob) copy(o imaging.Options) error {
	total := j.src.Size()
	if o.Size > 0 {
		total = o.Size
	}
	o.Progress = ui.NewProgress("Klonen", total)
	res, err := imaging.Clone(j.src, j.dst, o)
	_ = disk.RereadPartitions(j.dst)
	if err != nil {
		if o.StateFile != "" && fileExists(o.StateFile) {
			if errors.Is(err, imaging.ErrStopped) {
				ui.Info("Abgebrochen. Derselbe Klonauftrag macht später an dieser Stelle weiter.")
			} else {
				ui.Info("Der bisher kopierte Teil ist gesichert: Denselben Klonauftrag einfach noch einmal starten – es geht an dieser Stelle weiter.")
			}
		}
		return err
	}
	if j.fixGPT {
		if err := moveBackupGPT(j.dst); err != nil {
			return fmt.Errorf("Partitionstabelle des Ziels: %v", err)
		}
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
		ui.Warn("Unlesbare Sektoren mit Nullen gefüllt: %d", res.ReadErrors)
	}
	return nil
}

// moveBackupGPT schreibt die Sicherungskopie der GPT an das (kleinere) Ende des Ziels.
func moveBackupGPT(d disk.Device) error {
	_, notes, err := part.Fix(d)
	if err != nil {
		return err
	}
	for _, n := range notes {
		ui.Info("%s", n)
	}
	if err := d.Sync(); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	return nil
}

// useNewSpace dehnt nach dem Klonen auf ein größeres Ziel die größte Partition aus, wenn das gewünscht ist.
func (j *cloneJob) useNewSpace(extend bool) error {
	larger := j.dst.Size() > j.src.Size()
	if err := j.nameTarget(); err != nil {
		return err
	}
	switch {
	case larger && extend:
		j.closeTarget()
		return extendAfterClone(j.dstPath, j.forceSys)
	case larger:
		ui.Info("Ziel ist größer: 'fpt part ausdehnen %s' nimmt den neuen Platz dazu (bzw. gleich beim Klonen --extend).", j.dstPath)
	case extend:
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
