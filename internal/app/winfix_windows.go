package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wim"
	"github.com/flexit01/festplatten/internal/winfix"
)

// Reparatur eines Windows, das gerade nicht läuft, mit Microsofts eigenen Werkzeugen: vom Reparatur-Stick aus (fpt usb
// windows --repair) oder wenn das kaputte Laufwerk an einem anderen Windows-PC steckt.

// repairDir liegt auf dem Laufwerk des reparierten Windows.
const repairDir = "fpt-reparatur"

func repairWindowsHere(args []string) error {
	fs := flags(find("sysrepair"))
	apply := fs.Bool("apply", false, "Reparieren, nicht nur untersuchen")
	undo := fs.Bool("undo", false, "Die letzte Reparatur zurücknehmen")
	force := fs.Bool("force", false, "Auch reparieren, wenn das Laufwerk Zeichen eines Defekts zeigt")
	stick := fs.Bool("stick", false, "Ablauf am Reparatur-Stick: untersuchen, fragen, reparieren, neu starten")
	source := fs.String("source", "", "Windows: Abbild-Datei (install.wim, install.esd oder install.swm), sonst sucht fpt sie auf allen Laufwerken")
	submit, noOpen := sysSubmitFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *submit {
		return sysSubmit(pos, *noOpen)
	}
	if *undo {
		return errors.New("was Windows selbst repariert hat, lässt sich nicht zurücknehmen. Die alte Registry liegt im Ordner fpt-reparatur auf dem Laufwerk")
	}
	if !isAdmin() {
		return errors.New("die Systemreparatur braucht Administratorrechte (als Administrator starten)")
	}
	if !*stick {
		return withSysReport(sysAction(*apply, false), "", func() error { return fixWindows(pos, *source, *apply, *force, false) })
	}
	// Das Windows am Stick lebt nur im Arbeitsspeicher: Der Bericht gehört auf den Stick, neben das Programm.
	if err := withSysReport("apply", exeDir(), func() error { return fixWindows(pos, *source, false, *force, true) }); err != nil {
		ui.Err("%v", err)
	}
	ui.ReadLine(ui.T("\nFertig. Stick abstecken, dann startet der Rechner mit [Eingabe] neu: "))
	return exec.Command("wpeutil", "reboot").Run()
}

func exeDir() string {
	p, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(p)
}

// fixWindows untersucht das gefundene Windows und repariert es, wenn apply gesetzt ist oder der Besitzer zustimmt (ask).
func fixWindows(pos []string, source string, apply, force, ask bool) error {
	s, err := pickWindows(pos)
	if err != nil {
		return err
	}
	vol, err := volumeOf(s.Dir)
	if err != nil {
		return err
	}
	dev := fmt.Sprintf(`\\.\PhysicalDrive%d`, vol.Disk)
	boot, uefi, err := bootPartition(dev)
	if err != nil {
		return err
	}
	ui.Header(ui.Tf("Systemreparatur: %s", s.Name))
	ui.Info("Gefunden auf %s", s.Dir)
	sick := driveSick(dev)
	faults := s.Faults(uefi)
	if s.Pending {
		faults = append(faults, ui.T("ein Windows-Update hängt auf halbem Weg"))
	}
	for _, f := range faults {
		ui.Warn("%s", f)
	}
	found := sysRepairReport{Kind: "windows", Name: s.Name, State: "faults", Faults: faults, Sick: sick}
	if len(faults) == 0 {
		found.State = "fine"
	}
	reportSysRepair(found)
	if len(faults) == 0 {
		ui.OK("Kernel, Registry und Startprogramm von Windows sehen heil aus.")
		ui.Info("Andere Systemdateien prüft erst die Reparatur, denn das können nur die Werkzeuge von Windows selbst.")
	}
	r := &winfix.Repair{System: s, UEFI: uefi, Work: filepath.Join(s.Dir, repairDir, "zwischen"), Run: runWindowsTool,
		Boot: func() (string, func(), error) { return bootLetter(vol.Disk, boot) }, Log: sysLog}
	if err := findSource(r, source); err != nil {
		return err
	}
	ui.Info("Ersatz kommt aus %s", r.Source)
	if r.Older() {
		ui.Warn("Das Windows auf dem Stick ist älter als das kaputte. Dateien aus neueren Updates fehlen dort. Besser ist die neueste ISO von Microsoft.")
	}
	if !apply && !ask {
		ui.Info("Geändert wurde nichts. Reparieren: fpt sysrepair %s --apply", strings.TrimSuffix(s.Dir, `\`))
		return nil
	}
	if sick && !force {
		return errors.New("das Laufwerk zeigt Zeichen eines Defekts – zuerst die Daten sichern (fpt rescue), danach mit --force reparieren")
	}
	if disk.WriteGuard != nil {
		if err := disk.WriteGuard(dev); err != nil {
			return err
		}
	}
	if err := enoughSpace(r); err != nil {
		return err
	}
	ui.Warn("Diese Reparatur lässt sich nicht zurücknehmen. Eigene Dateien und Programme bleiben.")
	if !ui.ConfirmRisky("JA", "%s auf %s reparieren", s.Name, s.Dir) {
		return errSysAborted
	}
	saved, err := saveRegistry(s.Dir, time.Now())
	if err != nil {
		return err
	}
	ui.Info("Die alte Registry liegt in %s", saved)
	if err := r.Do(); err != nil {
		return err
	}
	reportSysRepair(sysRepairReport{Kind: "windows", Name: s.Name, State: "repaired"})
	ui.OK("Repariert. Alles ist noch einmal geprüft und stimmt jetzt.")
	return nil
}

// pickWindows sucht das kaputte Windows. Das laufende und das des Sticks (X:) scheiden aus.
func pickWindows(pos []string) (*winfix.System, error) {
	own := strings.ToUpper(os.Getenv("SystemDrive"))
	var dirs []string
	for _, v := range disk.DiskVolumes() {
		if v.Letter == "" || strings.EqualFold(v.Letter, own) || len(pos) > 0 && !strings.EqualFold(strings.TrimRight(pos[0], `\`), v.Letter) {
			continue
		}
		if err := openBitLocker(v); err != nil {
			return nil, err
		}
		dirs = append(dirs, v.Letter+`\`)
	}
	l := winfix.Find(dirs)
	switch len(l) {
	case 0:
		return nil, errors.New("kein Windows gefunden, das sich reparieren lässt. Ein laufendes Windows kann sich so nicht selbst reparieren")
	case 1:
		return l[0], nil
	}
	for i, s := range l {
		ui.Printf("  %d) %s  %s\n", i+1, s.Dir, s.Name)
	}
	if n := ui.Ask(ui.T("Welches Windows startet nicht? (Nummer)"), ""); n != "" {
		for i := range l {
			if n == fmt.Sprint(i+1) {
				return l[i], nil
			}
		}
	}
	return nil, errors.New("es gibt mehrere Windows. Bitte eines angeben, z. B. fpt sysrepair D:")
}

// openBitLocker sperrt ein verschlüsseltes Laufwerk mit dem Wiederherstellungsschlüssel auf.
func openBitLocker(v disk.DiskVolume) error {
	f, err := os.Open(v.Path)
	if err != nil {
		return nil // z. B. ein leeres Kartenfach
	}
	b := make([]byte, 512)
	_, err = io.ReadFull(f, b)
	_ = f.Close()
	if err != nil || string(b[3:11]) != "-FVE-FS-" {
		return nil
	}
	if _, err := os.ReadDir(v.Letter + `\`); err == nil {
		return nil // schon aufgesperrt
	}
	key := strings.TrimSpace(ui.ReadPassword(ui.Tf("%s ist mit BitLocker verschlüsselt. Wiederherstellungsschlüssel (48 Ziffern, leer = überspringen): ", v.Letter)))
	if key == "" {
		return nil
	}
	if out, err := exec.Command("manage-bde", "-unlock", v.Letter, "-RecoveryPassword", key).CombinedOutput(); err != nil {
		return fmt.Errorf("BitLocker: %s ließ sich nicht aufsperren\n%s", v.Letter, strings.ToValidUTF8(strings.TrimSpace(string(out)), "?"))
	}
	return nil
}

func volumeOf(dir string) (disk.DiskVolume, error) {
	for _, v := range disk.DiskVolumes() {
		if v.Letter != "" && strings.EqualFold(v.Letter, filepath.VolumeName(dir)) {
			return v, nil
		}
	}
	return disk.DiskVolume{}, fmt.Errorf("%s: Laufwerk nicht gefunden", dir)
}

// bootPartition sagt, wo auf dem Laufwerk die Startpartition beginnt (-1: es gibt keine) und ob es über UEFI startet.
func bootPartition(dev string) (at int64, uefi bool, err error) {
	d, err := openRead(dev, false)
	if err != nil {
		return 0, false, err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return 0, false, err
	}
	uefi = t.Kind == "gpt"
	for _, p := range t.Partitions {
		if uefi && strings.EqualFold(p.TypeID, "C12A7328-F81F-11D2-BA4B-00A0C93EC93B") || !uefi && p.Bootable {
			return int64(p.StartLBA) * int64(d.SectorSize()), uefi, nil
		}
	}
	return -1, uefi, nil
}

// bootLetter gibt der Startpartition einen Laufwerksbuchstaben, falls sie keinen hat.
func bootLetter(nr int, at int64) (string, func(), error) {
	used := map[string]bool{}
	var boot *disk.DiskVolume
	for _, v := range disk.DiskVolumes() {
		v := v
		used[strings.ToUpper(v.Letter)] = true
		if at >= 0 && v.Disk == nr && v.Offset == at {
			boot = &v
		}
	}
	if boot == nil {
		return "", nil, errors.New("die Startpartition fehlt oder ist zerstört. Das repariert der fpt-Live-Stick: fpt sysrepair")
	}
	if boot.Letter != "" {
		return boot.Letter, func() {}, nil
	}
	for c := 'S'; c >= 'D'; c-- {
		l := string(c) + ":"
		if _, err := os.Stat(l + `\`); used[l] || err == nil {
			continue
		}
		if out, err := exec.Command("mountvol", l, boot.Path+`\`).CombinedOutput(); err != nil {
			return "", nil, fmt.Errorf("mountvol: %w\n%s", err, strings.ToValidUTF8(string(out), "?"))
		}
		return l, func() {
			if err := exec.Command("mountvol", l, "/D").Run(); err != nil {
				ui.Warn("Der Laufwerksbuchstabe %s ließ sich nicht wieder entfernen: %v", l, err)
			}
		}, nil
	}
	return "", nil, errors.New("kein Laufwerksbuchstabe frei")
}

// findSource sucht die Abbild-Datei mit einem Windows, das zum kaputten passt.
func findSource(r *winfix.Repair, given string) error {
	files := []string{given}
	if given == "" {
		files = nil
		for _, v := range disk.DiskVolumes() {
			for _, n := range []string{"install.wim", "install.esd", "install.swm"} {
				if p := v.Letter + `\sources\` + n; v.Letter != "" && fileExists(p) {
					files = append(files, p)
				}
			}
		}
		if len(files) == 0 {
			return errors.New("keine Windows-Installationsdateien gefunden. Es braucht einen Stick oder eine eingelegte ISO mit demselben Windows")
		}
	}
	var last error
	for _, p := range files {
		f, err := os.Open(p)
		if err != nil {
			last = err
			continue
		}
		var l []wim.Image
		st, err := f.Stat()
		if err == nil {
			l, err = wim.Images(f, st.Size())
		}
		_ = f.Close()
		if err != nil {
			last = fmt.Errorf("%s: %w", p, err)
			continue
		}
		r.Source, r.Images = p, l
		if last = r.Usable(); last == nil {
			return nil
		}
	}
	return last
}

// enoughSpace: dism legt Zwischendateien an, und ein geteiltes Abbild muss am Stück Platz haben.
func enoughSpace(r *winfix.Repair) error {
	need := int64(2 << 30)
	if strings.EqualFold(filepath.Ext(r.Source), ".swm") {
		parts, _ := filepath.Glob(strings.TrimSuffix(r.Source, filepath.Ext(r.Source)) + "*.swm")
		for _, p := range parts {
			st, err := os.Stat(p)
			if err != nil {
				return err
			}
			need += st.Size()
		}
	}
	if free, ok := disk.FreeSpace(r.Dir); ok && free < need {
		return fmt.Errorf("auf %s ist zu wenig Platz: %s frei, %s nötig", r.Dir, ui.SI(free), ui.SI(need))
	}
	return nil
}

// saveRegistry kopiert die Registry, bevor Windows etwas daran ändert.
func saveRegistry(dir string, now time.Time) (string, error) {
	to := filepath.Join(dir, repairDir, "registry-"+now.Format("2006-01-02-150405"))
	if err := os.MkdirAll(to, 0o700); err != nil {
		return "", err
	}
	for _, n := range []string{"SYSTEM", "SOFTWARE", "COMPONENTS", "DRIVERS", "DEFAULT", "SAM", "SECURITY"} {
		src := filepath.Join(dir, "Windows", "System32", "config", n)
		if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := copyHive(src, filepath.Join(to, n)); err != nil {
			return "", err
		}
	}
	return to, nil
}

func copyHive(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if serr := out.Sync(); err == nil {
		err = serr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// toolOutput zeigt, was ein Werkzeug meldet, und merkt sich das Ende. sfc schreibt UTF-16, deshalb fallen Nullbytes weg.
type toolOutput struct{ tail []byte }

func (o *toolOutput) Write(p []byte) (int, error) {
	b := make([]byte, 0, len(p))
	for _, c := range p {
		if c != 0 {
			b = append(b, c)
		}
	}
	_, _ = os.Stdout.Write(b)
	if o.tail = append(o.tail, b...); len(o.tail) > 16<<10 {
		o.tail = append([]byte(nil), o.tail[len(o.tail)-8<<10:]...)
	}
	return len(p), nil
}

func runWindowsTool(limit time.Duration, name string, args ...string) (string, int, error) {
	o := &toolOutput{}
	c := exec.Command(name, args...)
	c.Stdout, c.Stderr = o, o
	if err := c.Start(); err != nil {
		return "", 0, err
	}
	late := time.AfterFunc(limit, func() { _ = c.Process.Kill() })
	err := c.Wait()
	intime := late.Stop()
	out := strings.ToValidUTF8(string(o.tail), "?")
	if !intime {
		return out, 0, errors.New("dauert zu lange, abgebrochen")
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out, ee.ExitCode(), nil
	}
	return out, 0, err
}
