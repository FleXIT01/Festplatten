package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/loopdev"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/resize"
	"github.com/flexit01/festplatten/internal/ui"
)

// keepJob verschlüsselt ein Laufwerk, ohne dass die Dateien darauf verloren gehen.
type keepJob struct {
	kind, cipher, journal, keyDir string
	part                          int
	skipBad, full                 bool
	undo                          bool        // Verschlüsselung entfernen
	dev                           disk.Device // das offene Laufwerk; wechselt, wenn es neu angesteckt wird
}

const keepPrefix = "fpt-verschluesseln-"

// keepTarget ist das Dateisystem, um das es geht.
type keepTarget struct {
	d    disk.Device // nur dieser Bereich
	off  int64
	fs   string
	path string // für die Anzeige
	open string // damit lässt es sich danach öffnen
	info *disk.Info
}

func (k *keepJob) run(target string, resume bool) error {
	switch k.kind {
	case "luks", "luks2":
		k.kind = "luks"
	case "veracrypt":
	case "bitlocker", "bitlocker-neu":
		if k.kind == "bitlocker" && runtime.GOOS == "windows" && !resume {
			return encryptBitLocker(target, k.keyDir, k.full) // Windows behält die Dateien selbst
		}
		k.kind = "bitlocker"
	case "apfs", "filevault":
		return fmt.Errorf("APFS: Dateien behalten kann macOS selbst – im Finder das Laufwerk mit der rechten Maustaste anklicken → „verschlüsseln“")
	default:
		return fmt.Errorf("Verfahren %q unbekannt (luks, veracrypt, bitlocker)", k.kind)
	}
	path := disk.ResolvePath(target)
	if !isDev(path) && !simEnabled(target) {
		fi, err := os.Stat(target)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return fmt.Errorf("%s ist ein Ordner – Ordner verschlüsseln: --zip ZIEL.zip (oder fpt vault create)", target)
		}
	}
	d, inf, err := openForWrite(target, false, false)
	if err != nil {
		return err
	}
	k.dev = d
	defer func() { k.dev.Close() }()
	ui.Header("Verschlüsseln, Dateien behalten")
	if inf != nil {
		ui.Println("  " + describe(inf))
	}
	dir, done, err := k.journalDir(target)
	if err != nil {
		return err
	}
	if done != nil {
		defer done()
	}
	if err := journalElsewhere(dir, inf); err != nil {
		return err
	}
	t, err := k.locate(d, inf, target, resume)
	if err != nil || fde.InPlaceMarker(t.d, 0) == "" {
		if w := k.converted(d, inf, target, dir); w != nil {
			t, err, resume = w, nil, true
		} else if w := k.encrypted(d, inf, target); resume && w != nil {
			ui.OK("%s ist fertig verschlüsselt, es gibt nichts fortzusetzen", w.path)
			return nil
		}
	}
	if err != nil {
		return err
	}
	if resume || fde.InPlaceMarker(t.d, 0) != "" {
		return k.resume(t, dir, target)
	}
	return k.start(t, dir, target)
}

// locate findet das Dateisystem: das Laufwerk selbst oder die passende Partition darauf.
func (k *keepJob) locate(d disk.Device, inf *disk.Info, target string, resume bool) (*keepTarget, error) {
	whole := &keepTarget{d: d, path: target, open: target, info: inf}
	if fde.InPlaceMarker(d, 0) != "" {
		return whole, nil
	}
	if i := fsx.Detect(d, 0); i != nil && !isTable(i.Type) {
		whole.fs = i.Type
		if t, err := part.Read(d); err != nil || len(t.Partitions) == 0 || k.part == 0 && keepFS(i.Type) {
			return whole, nil
		}
	}
	t, err := part.Read(d)
	if err != nil || len(t.Partitions) == 0 {
		if resume {
			return whole, nil
		}
		return nil, fmt.Errorf("auf %s ist kein Dateisystem zu erkennen – ohne „Dateien behalten“ verschlüsseln (löscht alles)", target)
	}
	ss := int64(t.SectorSize)
	var hit []*keepTarget
	var names []string
	for _, p := range t.Partitions {
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 || k.part != 0 && p.Index != k.part {
			continue
		}
		w := partTarget(d, inf, target, p, ss)
		marked := fde.InPlaceMarker(w.d, 0) != ""
		if marked && (resume || k.part != 0) {
			return w, nil
		}
		if p.FS != nil {
			w.fs = p.FS.Type
		}
		if k.part == 0 && (p.TypeName == part.GPTTypeName(mustType("efi")) || !marked && !keepFS(w.fs)) {
			continue
		}
		hit = append(hit, w)
		names = append(names, fmt.Sprintf("%d (%s, %s)", p.Index, w.fs, ui.SI(w.d.Size())))
	}
	switch {
	case len(hit) == 1:
		return hit[0], nil
	case len(hit) > 1:
		return nil, fmt.Errorf("auf %s gibt es mehrere Partitionen: %s – eine davon auswählen (--part NR)", target, strings.Join(names, ", "))
	case k.part != 0:
		return nil, fmt.Errorf("Partition %d gibt es nicht", k.part)
	case resume:
		return whole, nil
	}
	return nil, fmt.Errorf("auf %s ist keine Partition, bei der fpt die Dateien behalten kann (FAT32, exFAT, NTFS, ext2/3/4)", target)
}

func mustType(s string) part.GUID { g, _ := part.GPTType(s); return g }

func isTable(fs string) bool {
	l := strings.ToLower(fs)
	return strings.Contains(l, "gpt") || strings.Contains(l, "mbr")
}

func keepFS(fs string) bool {
	switch strings.ToLower(fs) {
	case "fat32", "exfat", "ntfs", "ext2", "ext3", "ext4":
		return true
	}
	return false
}

// possible: geht es mit diesem Dateisystem? Sonst sagen, was statt dessen geht.
func (k *keepJob) possible(t *keepTarget) error {
	native := strings.EqualFold(t.fs, "fat32") || strings.EqualFold(t.fs, "exfat")
	switch {
	case !keepFS(t.fs):
		n := t.fs
		if n == "" {
			n = ui.T("unbekannt")
		}
		return fmt.Errorf("Dateien behalten geht mit FAT32, exFAT, NTFS und ext2/3/4, hier ist aber: %s. Dateien woanders hin kopieren, ohne „Dateien behalten“ verschlüsseln und zurückkopieren", n)
	case native:
		return nil
	case k.kind == "bitlocker" && strings.EqualFold(t.fs, "ntfs"):
		return fmt.Errorf("BitLocker auf NTFS richtet nur Windows selbst ein (Pro, Enterprise, Education). Hier geht mit NTFS: VeraCrypt oder LUKS2")
	case k.kind == "bitlocker":
		return fmt.Errorf("BitLocker geht nicht mit %s, das kann Windows nicht lesen – LUKS2 oder VeraCrypt nehmen", t.fs)
	case runtime.GOOS != "linux":
		return fmt.Errorf("%s kann fpt nur unter Linux verkleinern (auch im fpt-Live-System), das ist für den Schlüsselbereich nötig. Unter Windows Pro geht statt dessen BitLocker", t.fs)
	}
	if miss := resize.Available(t.fs); len(miss) > 0 {
		return fmt.Errorf("es fehlen Programme: %s – im fpt-Live-System sind sie dabei; unter Linux nachinstallieren (e2fsprogs, ntfs-3g)", strings.Join(miss, ", "))
	}
	return nil
}

func (k *keepJob) start(t *keepTarget, dir, target string) error {
	if err := k.possible(t); err != nil {
		return err
	}
	vol, err := fde.InPlaceVolSize(k.kind, t.d.Size(), t.d.SectorSize())
	if err != nil {
		return err
	}
	native := resize.NativeFS(t.fs)
	tools := resize.SystemTools{Log: func(s string) { ui.Info("%s", s) }}
	reg := resize.Region{Path: t.d.Path(), Off: t.off, Size: t.d.Size()}
	ui.Info("%s auf %s: Dateisystem prüfen …", t.fs, t.path)
	if err := resize.CheckFS(windowParent(t), tools, t.fs, reg); errors.Is(err, loopdev.ErrUnavailable) {
		return fmt.Errorf("%s verschlüsseln und die Dateien behalten braucht Root-Rechte (mit sudo starten): %v", t.fs, err)
	} else if err != nil {
		return fmt.Errorf("das Dateisystem ist nicht in Ordnung – zuerst reparieren (Windows: chkdsk /f, Linux: fsck), es wurde nichts verändert:\n%v", err)
	}
	if k.kind != "bitlocker" {
		var min int64
		if native {
			min, err = resize.FATMinSize(t.d, 0)
		} else {
			min, err = tools.MinSize(t.fs, reg)
		}
		if err != nil {
			return err
		}
		if min > vol {
			return fmt.Errorf("zu wenig freier Platz: Das Dateisystem muss um %s kleiner werden. Ein paar Dateien löschen oder auslagern und noch einmal versuchen", ui.SI(t.d.Size()-vol))
		}
	}
	pw, err := askNewPassword("Neues Kennwort (mindestens 8 Zeichen): ")
	if err != nil {
		return err
	}
	ui.Warn("Eine Sicherung wichtiger Dateien ist trotzdem ratsam. Laufwerk angesteckt und den Rechner eingeschaltet lassen.")
	ui.Info("Nach einer Unterbrechung am selben Rechner fortsetzen: fpt encrypt %s --resume", k.resumeArgs(target))
	if !ui.Confirm(ui.Tf("%s mit %s verschlüsseln? Die Dateien bleiben erhalten.", t.path, fde.InPlaceKindName(k.kind))) {
		return fmt.Errorf("abgebrochen")
	}
	spec := fde.InPlaceSpec{Kind: k.kind, Cipher: k.cipher, Password: pw, LUKS: luksOptions("fpt"), FS: t.fs, Name: keepName(t), ID: fde.NewInPlaceID(),
		Hidden: uint32(t.off / int64(t.d.SectorSize()))}
	keyFile := ""
	if k.kind == "bitlocker" {
		spec.Recovery = fde.NewRecoveryPassword()
		if keyFile, err = saveRecovery(k.keyDir, filepath.Base(t.path), spec.Recovery); err != nil {
			return fmt.Errorf("Wiederherstellungsschlüssel nicht gespeichert, nichts verschlüsselt: %w", err)
		}
	}
	// FAT32 und exFAT ändert fpt selbst, abgesichert über das Journal. Für die anderen rufen wir die Werkzeuge des Systems auf.
	shrunk := false
	switch {
	case k.kind == "bitlocker":
		spec.Prepare = func(d disk.Device, s *fde.InPlaceSpec) error {
			holes, err := resize.FATHoles(d, 0, fde.BDEHoles())
			if err == nil {
				s.Layout = fde.BDELayoutAt(holes)
			}
			return err
		}
	case native:
		spec.Prepare = func(d disk.Device, _ *fde.InPlaceSpec) error {
			if err := resize.FATResize(d, 0, vol, func(s string) { ui.Info("%s", s) }); err != nil {
				return err
			}
			return resize.FATCheck(d, 0)
		}
	default:
		ui.Info("Dateisystem um %s verkleinern …", ui.SI(t.d.Size()-vol))
		if err := tools.Shrink(t.fs, reg, vol); err != nil {
			return fmt.Errorf("verkleinern: %w", err)
		}
		shrunk = true
	}
	ui.Info("Schlüssel wird abgeleitet …")
	if old, _, err := findKeepJournal(t, dir); err == nil && fde.InPlaceUntouched(t.d, old) {
		fde.RemoveInPlaceJournal(old) // Rest eines Anlaufs, der das Laufwerk noch nicht verändert hatte
	}
	base := filepath.Join(dir, keepPrefix+spec.ID[:12])
	opt, end := k.options()
	err = fde.StartInPlace(t.d, spec, base, opt)
	t, err = k.again(t, base, err, func(d disk.Device) error { return fde.ResumeInPlace(d, base, pw, opt) }, end)
	if err != nil {
		if fde.InPlaceUntouched(t.d, base) { // sicher noch nicht begonnen
			fde.RemoveInPlaceJournal(base)
			if keyFile != "" {
				os.Remove(keyFile) // gehört zu nichts
			}
			if shrunk {
				if e := tools.Grow(t.fs, reg); e != nil {
					ui.Warn("Das Dateisystem ist etwas kleiner geblieben: %v", e)
				}
			}
			return fmt.Errorf("%w\nEs wurde nichts verschlüsselt, die Dateien sind unverändert da", err)
		}
		return k.interrupted(err, target)
	}
	if keyFile != "" {
		ui.OK("Wiederherstellungsschlüssel gespeichert: %s", keyFile)
		ui.Warn("Diese Datei an einem anderen Ort aufbewahren. Ohne Kennwort und ohne diesen Schlüssel sind die Daten verloren.")
	}
	return k.finished(t, pw, t.fs)
}

func (k *keepJob) resume(t *keepTarget, dir, target string) error {
	base, st, err := findKeepJournal(t, dir)
	if err != nil {
		return err
	}
	k.kind = st.Kind
	if st.Decrypting() {
		k.undo = true
		return k.resumeUndo(t, base, st, target)
	}
	if k.undo {
		return fmt.Errorf("auf %s ist das Verschlüsseln noch nicht fertig. Zuerst fortsetzen: fpt encrypt %s --resume – danach lässt sich die Verschlüsselung entfernen", t.path, k.resumeArgs(target))
	}
	ui.Info("Unterbrochene Verschlüsselung (%s, %d %% fertig) wird fortgesetzt", fde.InPlaceKindName(st.Kind), 100*st.Done/st.Chunks)
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword("Kennwort: ")
	}
	opt, end := k.options()
	err = fde.ResumeInPlace(t.d, base, pw, opt)
	t, err = k.again(t, base, err, func(d disk.Device) error { return fde.ResumeInPlace(d, base, pw, opt) }, end)
	switch {
	case errors.Is(err, fde.ErrInPlaceUntouched):
		fde.RemoveInPlaceJournal(base)
		return fmt.Errorf("%w – einfach neu starten (mit --keep)", err)
	case errors.Is(err, fde.ErrInPlacePassword):
		return fmt.Errorf("%w\nDie Verschlüsselung ist noch unterbrochen, die Dateien sind bis zum Ende nicht lesbar. NICHT formatieren! Mit dem richtigen Kennwort fortsetzen: fpt encrypt %s --resume", err, k.resumeArgs(target))
	case err != nil:
		return k.interrupted(err, target)
	}
	return k.finished(t, pw, st.FS)
}

func (k *keepJob) finished(t *keepTarget, pw, fsName string) error {
	if err := t.d.Sync(); err != nil {
		return err
	}
	if !t.d.IsFile() && t.info != nil && !isPartition(t.info) {
		_ = disk.RereadPartitions(windowParent(t))
	}
	ui.OK("%s ist mit %s verschlüsselt, die Dateien sind erhalten geblieben (alles zurückgelesen und verglichen)", t.path, fde.InPlaceKindName(k.kind))
	kind := k.kind
	if kind == "bitlocker" {
		kind = "bitlocker-neu"
	}
	(&encryptJob{kind: kind}).howTo(t.open, true)
	if k.kind != "bitlocker" {
		ui.Info("Empfehlung: jetzt eine Notfall-Datei anlegen. Sie rettet alles, falls der Anfang des Laufwerks beschädigt wird: fpt password backup %s DATEI", t.open)
	}
	return nil
}

func (k *keepJob) interrupted(err error, target string) error {
	hint := ""
	if errors.Is(err, fde.ErrInPlaceGone) || errors.Is(err, syscall.EIO) && !strings.Contains(err.Error(), "Lesen bei Byte") {
		hint = "\n" + ui.T("Vorher das Laufwerk abstecken und neu anstecken, am besten an einem anderen Anschluss und ohne USB-Hub.")
	} else if !k.skipBad && strings.Contains(err.Error(), "Lesen bei Byte") {
		hint = "\n" + ui.T("Das Laufwerk hat unlesbare Stellen. Mit --skip-bad werden sie durch Nullen ersetzt (die betroffenen Dateien sind dort schon jetzt beschädigt).")
	}
	if k.undo {
		return fmt.Errorf("Entschlüsselung unterbrochen: %w\nDie Dateien sind nicht verloren, aber bis zum Ende nicht lesbar. NICHT formatieren! Fortsetzen: fpt unlock %s --remove%s", err, k.resumeArgs(target), hint)
	}
	return fmt.Errorf("Verschlüsselung unterbrochen: %w\nDie Dateien sind nicht verloren, aber bis zum Ende nicht lesbar. NICHT formatieren! Fortsetzen: fpt encrypt %s --resume%s", err, k.resumeArgs(target), hint)
}

func (k *keepJob) resumeArgs(target string) string {
	if k.part != 0 {
		target += fmt.Sprintf(" --part %d", k.part)
	}
	if k.journal != "" {
		target += " --journal " + k.journal
	}
	return target
}

func (k *keepJob) options() (fde.InPlaceOptions, func()) {
	var pr *ui.Progress
	cur := ""
	end := func() {
		if pr != nil {
			pr.Finish()
			pr = nil
		}
	}
	names := map[string]string{"entschlüsseln": ui.N("Entschlüsseln"), "verschlüsseln": ui.N("Verschlüsseln"), "prüfen": ui.N("Zurücklesen und vergleichen")}
	return fde.InPlaceOptions{Stop: stopRequested, SkipBad: k.skipBad, Progress: func(stage string, done, total int64) {
		if stage != cur {
			end()
			pr, cur = ui.NewProgress(names[stage], total), stage
			pr.Resume(done)
			return
		}
		pr.Set(done)
	}}, end
}

// journalDir: --journal, sonst der Einstellungsordner. Im Live-System liegt der im Arbeitsspeicher.
func (k *keepJob) journalDir(target string) (string, func(), error) {
	if k.journal == "" {
		if runningLive() {
			return "", nil, fmt.Errorf("im Live-System muss das Journal auf einen zweiten USB-Stick: --journal /dev/sdX (der Stick wird eingehängt) – sonst sind die Dateien bei Stromausfall verloren")
		}
		c, err := os.UserConfigDir()
		if err != nil {
			return "", nil, err
		}
		dir := filepath.Join(c, "fpt")
		return dir, nil, os.MkdirAll(dir, 0o700)
	}
	st, err := os.Stat(k.journal)
	switch {
	case err != nil:
		return "", nil, fmt.Errorf("Journal: %w", err)
	case st.IsDir():
		return k.journal, nil, nil
	case st.Mode()&os.ModeDevice != 0:
		if samePath(disk.ResolvePath(target), k.journal) {
			return "", nil, errJournalSame
		}
		mnt, done, err := mountForCerts(k.journal, false)
		if err != nil {
			return "", nil, err
		}
		return mnt, func() {
			if done != nil {
				_ = done()
			}
		}, nil
	}
	return "", nil, fmt.Errorf("--journal: %s ist weder ein Ordner noch ein Laufwerk", k.journal)
}

var errJournalSame = errors.New("das Journal darf nicht auf dem Laufwerk liegen, das verschlüsselt wird – einen Ordner auf einem anderen Laufwerk angeben")

// journalElsewhere: Der Journal-Ordner darf nicht auf dem Ziel liegen.
func journalElsewhere(dir string, inf *disk.Info) error {
	if inf == nil {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for _, p := range inf.Partitions {
		for _, m := range p.Mountpoints {
			if m != "/" && pathUnder(abs, m) {
				return errJournalSame
			}
		}
	}
	for _, m := range inf.Mounts {
		if m != "/" && pathUnder(abs, m) {
			return errJournalSame
		}
	}
	return nil
}

func pathUnder(p, dir string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

func keepName(t *keepTarget) string {
	if t.info == nil {
		return t.path
	}
	return strings.TrimSpace(t.info.Model + " " + t.info.Serial)
}

// findKeepJournal sucht das Journal zum Laufwerk: über die Kennung darauf; ganz am Anfang und ganz am Ende steht sie noch
// nicht bzw. nicht mehr dort, dann über Name und Größe.
func findKeepJournal(t *keepTarget, dir string) (string, *fde.InPlaceState, error) {
	id, err := fde.ReadInPlaceMarker(t.d, 0)
	if err != nil {
		return "", nil, fmt.Errorf("%w\nLaufwerk abstecken, neu anstecken (am besten an einem anderen Anschluss) und noch einmal versuchen", err)
	}
	files, _ := os.ReadDir(dir) // kein Glob: Der Ordnername darf Klammern enthalten
	for _, f := range files {
		name := strings.TrimSuffix(f.Name(), "2") // auch wenn nur die zweite Kopie noch da ist
		if !strings.HasPrefix(name, keepPrefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		base := filepath.Join(dir, strings.TrimSuffix(name, ".json"))
		st, err := fde.ReadInPlaceState(base)
		if err != nil {
			continue
		}
		if id != "" && st.ID == id || id == "" && st.Size == t.d.Size() && st.Name == keepName(t) && (st.Phase >= 3 || st.Done == 0) {
			return base, st, nil
		}
	}
	if id != "" {
		return "", nil, fmt.Errorf("auf %s ist eine Verschlüsselung unterbrochen, das Journal dazu liegt aber nicht in %s. Am selben Rechner und mit demselben Benutzer fortsetzen, mit dem sie begonnen wurde (sonst --journal ORDNER). NICHT formatieren – ohne das Journal fehlt der Schlüssel", t.path, dir)
	}
	return "", nil, fmt.Errorf("auf %s ist keine Verschlüsselung unterbrochen – vielleicht ist sie schon fertig: mit dem Kennwort öffnen (fpt unlock)", t.path)
}

// windowParent liefert das ganze Laufwerk zu einem Partitionsfenster.
func windowParent(t *keepTarget) disk.Device { return disk.Unwindow(t.d) }
