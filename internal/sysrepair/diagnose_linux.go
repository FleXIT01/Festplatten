package sysrepair

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// Report ist das Ergebnis der Untersuchung. Faults leer: Das System sollte starten.
type Report struct {
	Family string   // debian, rpm, pacman; leer: unbekannt
	Faults []string // was kaputt ist
	Notes  []string // was sich nicht prüfen ließ
	// LostESP: Die EFI-Partition muss vor der Reparatur mit RestoreESP wieder lesbar werden.
	LostESP bool
	Pi      string // ein Raspberry Pi: dort ist es die Startpartition mit diesem Namen
}

// Family erkennt, wie ein System seine Programme verwaltet.
func Family(root string) string {
	has := func(p string) bool {
		full, err := pkgrepo.Rooted(root, p)
		if err == nil {
			_, err = os.Stat(full)
		}
		return err == nil
	}
	rel := pkgrepo.OSRelease(root)
	id := " " + rel["ID"] + " " + rel["ID_LIKE"] + " "
	fams := []struct {
		name  string
		ids   []string
		files []string // die Paketdatenbank
	}{
		{"debian", []string{"debian", "ubuntu"}, []string{"/var/lib/dpkg/status", "/var/lib/dpkg/info"}},
		{"rpm", []string{"fedora", "rhel", "centos", "suse", "opensuse", "azurelinux", "mariner"}, []string{"/var/lib/rpm/rpmdb.sqlite", "/var/lib/rpm/Packages",
			"/var/lib/rpm/Packages.db", "/usr/lib/sysimage/rpm/rpmdb.sqlite", "/usr/lib/sysimage/rpm/Packages.db"}},
		{"pacman", []string{"arch", "archarm", "manjaro"}, []string{"/var/lib/pacman/local"}},
		{"apk", []string{"alpine", "postmarketos"}, []string{"/lib/apk/db", "/usr/lib/apk/db", "/etc/apk/world"}},
		{"xbps", []string{"void"}, []string{xbpsDB, xbpsDir}},
	}
	for _, f := range fams {
		for _, i := range f.ids {
			if strings.Contains(id, " "+i+" ") {
				return f.name
			}
		}
	}
	// Kein bekannter Name oder gar keiner mehr lesbar: Dann entscheidet die Paketdatenbank.
	for _, f := range fams {
		for _, d := range f.files {
			if has(d) {
				return f.name
			}
		}
	}
	return ""
}

// Diagnose untersucht ein eingehängtes System, ohne etwas zu ändern.
func Diagnose(m *Mounted, arch string) (*Report, error) {
	r := &Report{Family: Family(m.Root), Notes: append([]string(nil), m.Notes...)}
	d := newRepair(m.Root, &Options{Mounted: m, Arch: arch})
	if d == nil {
		return r, ErrUnknownSystem
	}
	if err := checkMachine(m.Root, arch); err != nil {
		return r, err
	}
	if err := checkPiAge(m.Root); err != nil {
		return r, err
	}
	pkgs, from, err := d.fam.list()
	if err != nil {
		return nil, err
	}
	d.pkgs = pkgs
	if from != "" {
		r.Faults = append(r.Faults, ui.T("die Liste der installierten Pakete ist zerstört, eine Sicherung ist da"))
	}
	r.Faults = append(r.Faults, d.remains()...)
	r.Faults = append(r.Faults, m.fullDisks()...)
	r.LostESP, r.Pi = m.lostESP(), piLabel(m.Root)
	if r.LostESP && r.Pi != "" {
		r.Faults = append(r.Faults, ui.T("die Startpartition des Raspberry Pi ist nicht mehr lesbar"))
	} else if r.LostESP {
		r.Faults = append(r.Faults, ui.T("die EFI-Partition ist nicht mehr lesbar"))
	}
	return r, nil
}

// fullDisks: Ist /boot oder die Wurzel voll, scheitert schon das nächste Update, und fpt hat keinen Platz zum Reparieren.
func (m *Mounted) fullDisks() []string {
	var out []string
	for dir := range m.Where {
		var s syscall.Statfs_t
		full, err := pkgrepo.Rooted(m.Root, dir)
		if err != nil || syscall.Statfs(full, &s) != nil {
			continue
		}
		free, need := int64(s.Bavail)*int64(s.Bsize), int64(rootLow)
		switch {
		case strings.HasPrefix(m.Where[dir].Type, "FAT"):
			need = 5 << 20
		case dir == "/boot":
			need = bootLow
		case dir != "/" && dir != "/usr" && dir != "/var":
			continue
		}
		if free < need {
			out = append(out, ui.Tf("auf %s ist zu wenig Platz: %d MB frei, nötig sind %d MB", dir, free>>20, need>>20))
		}
	}
	sort.Strings(out)
	return out
}

// Busy nennt die Dateisysteme, die gerade eingehängt sind: Daran darf niemand reparieren.
func Busy(vs Volumes) []string {
	b, _ := os.ReadFile("/proc/self/mountinfo")
	inUse := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 5 {
			inUse[f[2]] = fstabEscapes.Replace(f[4])
		}
	}
	var out []string
	for _, v := range vs {
		st, err := os.Stat(v.Dev)
		if err != nil {
			continue
		}
		if s, ok := st.Sys().(*syscall.Stat_t); ok {
			rdev := uint64(s.Rdev)
			major, minor := (rdev>>8)&0xfff|(rdev>>32)&^0xfff, rdev&0xff|(rdev>>12)&^0xff
			if at, ok := inUse[fmt.Sprintf("%d:%d", major, minor)]; ok {
				out = append(out, v.Dev+" ("+at+")")
			}
		}
	}
	return out
}

// CheckFS prüft ein ausgehängtes Dateisystem und bessert kleine Fehler aus. Bleiben Fehler, die nur ein riskanter Eingriff
// behebt, kommt ErrFS zurück: Dann gehören zuerst die Daten in Sicherheit.
func CheckFS(v *Volume, fix bool) (changed bool, err error) {
	var name string
	var args []string
	ok := 1
	switch n, _, _ := kernelFS(v.Type); n {
	case "ext4":
		name, args = "e2fsck", []string{"-f", "-p", v.Dev}
		if !fix {
			args[1] = "-n"
		}
	case "vfat":
		name, args = "fsck.fat", []string{"-a", v.Dev}
		if !fix {
			args[0] = "-n"
		}
	case "xfs": // spielt sein Journal beim Einhängen selbst zurück
		name, args, ok = "xfs_repair", []string{"-n", v.Dev}, 0
	default:
		return false, nil
	}
	if _, err := exec.LookPath(name); err != nil {
		return false, nil
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	var x *exec.ExitError
	if err == nil {
		return false, nil
	}
	if errors.As(err, &x) && x.ExitCode() <= ok && fix {
		return true, nil
	}
	return false, fmt.Errorf("%w: %s (%s)\n%s", ErrFS, v.Dev, filepath.Base(name), tail(string(out)))
}

// ErrFS: Das Dateisystem hat Fehler, die fpt nicht gefahrlos beheben kann.
var ErrFS = errors.New("das Dateisystem ist beschädigt")

// Backups listet die vorhandenen Sicherungen früherer Reparaturen, die neueste zuerst.
func Backups(root string) []string {
	full, err := pkgrepo.Rooted(root, BackupDir)
	if err != nil {
		return nil
	}
	l, _ := filepath.Glob(filepath.Join(full, "*", "aenderungen"))
	var out []string
	for i := len(l) - 1; i >= 0; i-- {
		if d := filepath.Dir(l[i]); !strings.HasSuffix(d, "_zurueckgenommen") {
			out = append(out, d)
		}
	}
	return out
}
