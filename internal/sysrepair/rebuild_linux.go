package sysrepair

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/pkgfile"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Die Paketdatenbank ist weg, die Liste stammt aus den Protokollen (traces.go). Prüfsummen gibt es dann keine. fpt holt
// deshalb jedes Paket im Original, ersetzt, was auf dem Laufwerk davon abweicht, und trägt alles in eine neue Datenbank ein.

var errNoTraces = errors.New("die Paketdatenbank ist zerstört, und die Protokolle der Paketverwaltung reichen nicht, um sie neu aufzubauen")

func isKernelPackage(n string) bool {
	return strings.HasPrefix(n, "kernel") || strings.HasPrefix(n, "linux")
}

// resolve sucht zu jedem Paket das Original. Alte Kernel, die es nicht mehr gibt, fallen weg, solange ein anderer bleibt.
func (d *repair) resolve() (have []*Installed, from []*pkgrepo.Package, err error) {
	seen := map[string]bool{}
	take := func(p *Installed, q *pkgrepo.Package) {
		if key := q.Name + "=" + q.Version; !seen[key] {
			seen[key], seen[q.Name] = true, true
			have, from = append(have, &Installed{Name: q.Name, Version: q.Version, Arch: q.Arch}), append(from, q)
		}
	}
	var later []*Installed
	for _, p := range d.pkgs {
		if d.isDropped(p) {
			continue
		}
		q, err := d.fam.find(p.Name, p.Version)
		switch {
		case errors.Is(err, pkgrepo.ErrNotFound):
			d.log("%s gibt es in den Paketquellen nicht mehr, das Paket bleibt, wie es ist.", p.Name)
		case err != nil:
			return nil, nil, err
		case q.Version != p.Version && isKernelPackage(p.Name):
			later = append(later, p)
		default:
			take(p, q)
		}
	}
	for _, p := range later {
		if seen[p.Name] {
			continue
		}
		q, err := d.fam.find(p.Name, "")
		if err != nil {
			return nil, nil, err
		}
		take(p, q)
	}
	for _, n := range missingDeps(from, func(n string) *pkgrepo.Package {
		if a, ok := d.fam.(guide); ok {
			return a.provider(n)
		}
		q, err := d.fam.find(n, "")
		if err != nil {
			return nil
		}
		return q
	}) {
		d.log("%s steht nicht im Protokoll, wird aber gebraucht.", n.Name)
		take(&Installed{Name: n.Name}, n)
	}
	if a, ok := d.fam.(guide); ok {
		for _, n := range a.companions(from) {
			take(&Installed{Name: n.Name}, n)
		}
	}
	return have, from, nil
}

// missingDeps: Was ein Paket braucht, war auch installiert, selbst wenn das Protokoll es nicht nennt. Kennt die Quelle zu
// einer Angabe kein Paket mit genau diesem Namen, bleibt sie außen vor, denn dann ist nicht klar, welches es war.
func missingDeps(pkgs []*pkgrepo.Package, find func(string) *pkgrepo.Package) []*pkgrepo.Package {
	there := map[string]bool{}
	mark := func(p *pkgrepo.Package) {
		there[p.Name] = true
		for _, n := range p.Provides {
			there[n] = true
		}
	}
	for _, p := range pkgs {
		mark(p)
	}
	var out []*pkgrepo.Package
	for todo := pkgs; len(todo) > 0; {
		p := todo[0]
		todo = todo[1:]
		for _, n := range p.Depends {
			if there[n] {
				continue
			}
			if q := find(n); q != nil {
				mark(q)
				out, todo = append(out, q), append(todo[:len(todo):len(todo)], q)
			}
		}
	}
	return out
}

// rebuild ersetzt alles, was vom Original abweicht. Die Pakete bleiben liegen, bis register sie eingetragen hat.
func (d *repair) rebuild() (int, error) {
	d.log("Die Paketdatenbank ist zerstört. Aus den Protokollen kenne ich noch %d Pakete.", len(d.pkgs))
	if err := d.fam.open(); err != nil {
		return 0, err
	}
	have, from, err := d.resolve()
	if err != nil {
		return 0, err
	}
	size := int64(0)
	for _, p := range from {
		size += p.Size
	}
	if free, err := freeSpace(d.root, "/"); err == nil && free < size*3/2+rootRoom {
		return 0, fmt.Errorf("auf dem Systemlaufwerk ist zu wenig Platz: %d MB frei, nötig sind %d MB", free>>20, (size*3/2+rootRoom)>>20)
	}
	d.log("Ich hole %d Pakete im Original (%d MB) und vergleiche jede Datei.", len(from), size>>20)
	order := make([]int, len(from))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return damageOrder(from[order[i]].Name) < damageOrder(from[order[j]].Name) })
	total := 0
	for _, i := range order {
		n, err := d.renew(from[i])
		total += n
		if err != nil {
			return total, fmt.Errorf("%s: %w", from[i].Name, err)
		}
	}
	d.pkgs = have
	d.fam.adopt(have)
	return total, nil
}

func (d *repair) renew(p *pkgrepo.Package) (int, error) {
	file, err := p.Fetch(d.Client, d.cache)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	want, info, err := differs(d.root, f)
	if err != nil {
		return 0, err
	}
	if info.Name != p.Name || info.Version != p.Version {
		return 0, fmt.Errorf("im Paket steckt %s %s statt %s", info.Name, info.Version, p.Version)
	}
	d.keep = append(d.keep, file)
	if len(want) == 0 {
		return 0, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	_, n, err := Install(d.txn, f, func(s string) bool { return want[s] })
	if n > 0 {
		d.log("%s: %d Dateien ersetzt.", p.Name, n)
	}
	return n, err
}

// differs nennt, was im System fehlt oder anders ist als im Paket.
func differs(root string, r io.Reader) (map[string]bool, *pkgfile.Info, error) {
	want := map[string]bool{}
	info, err := pkgfile.Walk(r, func(e pkgfile.Entry, c io.Reader) error {
		full, err := lastLink(root, e.Path)
		if err != nil {
			want[e.Path] = true
			return nil
		}
		st, err := os.Lstat(full)
		if err != nil {
			want[e.Path] = true
			return nil
		}
		same := false
		switch e.Type {
		case pkgfile.Dir:
			same = st.IsDir() || st.Mode()&os.ModeSymlink != 0
		case pkgfile.Symlink:
			l, err := os.Readlink(full)
			same = err == nil && l == e.Link
		case pkgfile.Hardlink:
			same = st.Mode().IsRegular() && !want[e.Link]
		case pkgfile.File:
			same = st.Mode().IsRegular() && (isDepmod(e.Path) || sameBytes(full, c))
		}
		if !same {
			want[e.Path] = true
		}
		return nil
	})
	return want, info, err
}

func sameBytes(full string, c io.Reader) bool {
	f, err := os.Open(full)
	if err != nil {
		return false
	}
	defer f.Close()
	a, b := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, err := io.ReadFull(c, a)
		m, _ := io.ReadFull(f, b[:n])
		if m != n || !bytes.Equal(a[:n], b[:n]) {
			return false
		}
		if err != nil {
			k, _ := f.Read(b[:1])
			return k == 0 && (err == io.EOF || err == io.ErrUnexpectedEOF)
		}
	}
}

// keptFiles: die geladenen Pakete, wie das reparierte System sie sieht.
func (d *repair) keptFiles() ([]string, error) {
	var out []string
	for _, f := range d.keep {
		rel, err := filepath.Rel(d.root, f)
		if err != nil {
			return nil, err
		}
		out = append(out, "/"+rel)
	}
	return out, nil
}

// clearDir leert einen Ordner, den guardTree schon gesichert hat.
func (d *repair) clearDir(dir string) error {
	for _, f := range glob(d.root, dir, "*") {
		full, err := pkgrepo.Rooted(d.root, dir)
		if err == nil {
			err = os.RemoveAll(filepath.Join(full, filepath.Base(f)))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *redhat) adopt(l []*Installed) {
	d.db = nil
	for _, p := range l {
		d.db = append(d.db, &pkgfile.InstalledRPM{Info: pkgfile.Info{Name: p.Name, Version: p.Version, Arch: p.Arch}})
	}
}

// register legt die Datenbank neu an. Die Signaturen hat fpt schon geprüft, rpm kennt die Schlüssel ohne Datenbank nicht mehr.
func (d *redhat) register(in *Inside) error {
	files, err := d.keptFiles()
	if err != nil {
		return err
	}
	for _, dir := range []string{"/usr/lib/sysimage/rpm", "/var/lib/rpm"} {
		if err := d.txn.guardTree(dir); err != nil {
			return err
		}
		if err := d.clearDir(dir); err != nil {
			return err
		}
	}
	d.fresh = true
	if out, err := in.Run(5*time.Minute, "rpm", "--initdb"); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	args := append([]string{"-i", "--justdb", "--force", "--nodeps", "--noscripts", "--notriggers", "--nosignature"}, files...)
	if out, err := in.Run(time.Hour, "rpm", args...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *arch) adopt(l []*Installed) {
	d.db = nil
	for _, p := range l {
		d.db = append(d.db, &PacmanPkg{Installed: *p, NoSums: true})
	}
}

func (d *arch) register(in *Inside) error {
	files, err := d.keptFiles()
	if err != nil {
		return err
	}
	const local = "/var/lib/pacman/local"
	if err := d.txn.guardTree(local); err != nil {
		return err
	}
	if err := d.clearDir(local); err != nil {
		return err
	}
	if err := d.staleLock(); err != nil {
		return err
	}
	d.fresh = true
	args := append([]string{"-U", "--dbonly", "--noscriptlet", "-dd", "--noconfirm", "--overwrite", "*"}, files...)
	if out, err := in.Run(time.Hour, "pacman", args...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return d.reload()
}

// reload liest die neue Datenbank ein. Erst sie nennt die Dateien der Pakete, und daran erkennt fpt bei Manjaro, zu
// welchem Paket ein Kernel gehört.
func (d *arch) reload() error {
	db, err := ReadPacman(d.root)
	if err != nil {
		return err
	}
	if len(db) == 0 {
		return errors.New("die neue Paketdatenbank ist leer")
	}
	d.db = db
	return nil
}

// Bei Debian hilft die Sicherung der Liste, die das System selbst anlegt.
func (d *debian) adopt([]*Installed)     {}
func (d *debian) register(*Inside) error { return nil }
