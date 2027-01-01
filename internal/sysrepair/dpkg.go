package sysrepair

import (
	"bufio"
	"compress/gzip"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Installed ist ein installiertes Paket.
type Installed struct {
	Name, Version, Arch string
	Depends             []string
	Conffiles           map[string]bool // ohne führenden Schrägstrich
}

// Damage nennt, was an einem Paket nicht mehr stimmt.
type Damage struct {
	Pkg     *Installed
	Files   []string // fehlen, sind verändert oder nicht lesbar
	Unknown bool     // die Prüfsummen fehlen, das Paket lässt sich nicht beurteilen
}

var errNoStatus = errors.New("die Liste der installierten Pakete ist zerstört, auch die Sicherungen davon")

func readFile(root, p string) ([]byte, error) {
	f, err := pkgrepo.Rooted(root, p)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(f)
}

// ReadDpkg liest die installierten Pakete. Ist die Liste beschädigt, helfen die Sicherungen, die Debian selbst anlegt;
// from nennt die benutzte Datei.
func ReadDpkg(root string) (pkgs []*Installed, from string, err error) {
	files := []string{"/var/lib/dpkg/status", "/var/lib/dpkg/status-old", "/var/backups/dpkg.status.0"}
	for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
		files = append(files, "/var/backups/dpkg.status."+n+".gz")
	}
	for _, f := range files {
		b, err := readFile(root, f)
		if err != nil {
			continue
		}
		if strings.HasSuffix(f, ".gz") {
			if b, err = gunzip(b); err != nil {
				continue
			}
		}
		if p, ok := parseStatus(b); ok {
			return p, f, nil
		}
	}
	return nil, "", errNoStatus
}

func gunzip(b []byte) ([]byte, error) {
	z, err := gzip.NewReader(strings.NewReader(string(b)))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(z, 256<<20))
}

// parseStatus: ok nur, wenn die Datei heil aussieht. Eine halbe Liste wäre gefährlich, dann gilt die Sicherung.
func parseStatus(b []byte) (out []*Installed, ok bool) {
	s := string(b)
	if strings.IndexByte(s, 0) >= 0 || !strings.HasSuffix(s, "\n") {
		return nil, false
	}
	libc := false
	for _, st := range strings.Split(s, "\n\n") {
		if strings.TrimSpace(st) == "" {
			continue
		}
		p, state, conf := &Installed{Conffiles: map[string]bool{}}, "", false
		for _, l := range strings.Split(st, "\n") {
			if strings.HasPrefix(l, " ") {
				if f := strings.Fields(l); conf && len(f) >= 2 {
					p.Conffiles[strings.TrimPrefix(f[0], "/")] = true
				}
				continue
			}
			k, v, _ := strings.Cut(l, ":")
			v = strings.TrimSpace(v)
			conf = k == "Conffiles"
			switch k {
			case "Package":
				p.Name = v
			case "Version":
				p.Version = v
			case "Architecture":
				p.Arch = v
			case "Status":
				state = v
			case "Depends", "Pre-Depends":
				p.Depends = append(p.Depends, dependNames(v)...)
			}
		}
		if p.Name == "" || state == "" {
			return nil, false
		}
		if !strings.HasSuffix(state, " not-installed") && !strings.HasSuffix(state, " config-files") {
			out = append(out, p)
			libc = libc || p.Name == "libc6"
		}
	}
	return out, libc
}

func dependNames(v string) []string {
	var out []string
	for _, d := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '|' }) {
		d, _, _ = strings.Cut(strings.TrimSpace(d), " ")
		d, _, _ = strings.Cut(d, ":")
		out = append(out, d)
	}
	return out
}

// md5sums liest die Prüfsummen eines Pakets.
func md5sums(root string, p *Installed) (map[string]string, bool) {
	for _, n := range []string{p.Name + ":" + p.Arch, p.Name} {
		b, err := readFile(root, "/var/lib/dpkg/info/"+n+".md5sums")
		if err != nil {
			continue
		}
		out := map[string]string{}
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			if l == "" {
				continue
			}
			if len(l) < 35 || l[32] != ' ' {
				return nil, false
			}
			if _, err := hex.DecodeString(l[:32]); err != nil {
				return nil, false
			}
			out[strings.TrimPrefix(strings.TrimLeft(l[32:], " *"), "/")] = l[:32]
		}
		return out, true
	}
	// Manche Pakete haben keine Dateien und deshalb keine Prüfsummen; dann nennt die Dateiliste nur Ordner.
	for _, n := range []string{p.Name + ":" + p.Arch, p.Name} {
		b, err := readFile(root, "/var/lib/dpkg/info/"+n+".list")
		if err != nil {
			continue
		}
		for _, l := range strings.Fields(string(b)) {
			f, err := pkgrepo.Rooted(root, l)
			if err != nil {
				return nil, false
			}
			if st, err := os.Stat(f); err != nil || !st.IsDir() {
				return nil, p.Conffiles[strings.TrimPrefix(l, "/")]
			}
		}
		return nil, true
	}
	return nil, false
}

// listed nennt alle Pfade eines Pakets, ohne führenden Schrägstrich.
func listed(root string, p *Installed) []string {
	for _, n := range []string{p.Name + ":" + p.Arch, p.Name} {
		b, err := readFile(root, "/var/lib/dpkg/info/"+n+".list")
		if err != nil {
			continue
		}
		var out []string
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimPrefix(l, "/"); l != "" && l != "." {
				out = append(out, l)
			}
		}
		return out
	}
	return nil
}

func fileMD5(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("keine gewöhnliche Datei")
	}
	h := md5.New()
	if _, err := io.Copy(h, bufio.NewReaderSize(f, 1<<18)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyDpkg vergleicht alle Dateien der Pakete mit ihren Prüfsummen. Einstellungen zählen nicht, die darf der Benutzer
// ändern. progress (darf nil sein) bekommt die Zahl der fertigen Pakete.
func VerifyDpkg(root string, pkgs []*Installed, progress func(done int)) []Damage {
	excluded, moved := dpkgExcludes(root), readDiversions(root)
	out := make([]*Damage, len(pkgs))
	var wg sync.WaitGroup
	var mu sync.Mutex
	next, done := 0, 0
	workers := runtime.NumCPU()
	if workers > 4 {
		workers = 4 // mehr bremst Festplatten mit Scheiben aus
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(pkgs) {
					return
				}
				out[i] = verifyPkg(root, pkgs[i], excluded, moved)
				mu.Lock()
				done++
				if progress != nil {
					progress(done)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var list []Damage
	for _, d := range out {
		if d != nil {
			list = append(list, *d)
		}
	}
	return list
}

func verifyPkg(root string, p *Installed, excluded func(string) bool, moved diversions) *Damage {
	sums, ok := md5sums(root, p)
	if !ok {
		return &Damage{Pkg: p, Unknown: true}
	}
	d := &Damage{Pkg: p}
	for f, want := range sums {
		if p.Conffiles[f] {
			continue
		}
		full, err := pkgrepo.Rooted(root, moved.path(p.Name, f))
		if err == nil {
			var got string
			if got, err = fileMD5(full); err == nil && (got == want || patched[f] && textFile(full)) {
				continue
			}
		}
		if errors.Is(err, os.ErrNotExist) && (excluded(f) || moved[f].to != "") {
			continue
		}
		d.Files = append(d.Files, f)
	}
	for _, f := range listed(root, p) { // Verknüpfungen und Ordner haben keine Prüfsumme, da zählt, ob es sie gibt
		if _, ok := sums[f]; ok || p.Conffiles[f] || excluded(f) {
			continue
		}
		dir, err := pkgrepo.Rooted(root, filepath.Dir("/"+f))
		if err == nil {
			_, err = os.Lstat(filepath.Join(dir, filepath.Base(f)))
		}
		if err != nil && moved[f].to == "" {
			d.Files = append(d.Files, f)
		}
	}
	if len(d.Files) == 0 {
		return nil
	}
	sort.Strings(d.Files)
	return d
}

// diversion ist eine Umleitung durch dpkg-divert: Die Datei aller anderen Pakete liegt unter einem neuen Namen, an ihrer
// Stelle steht die von owner. Ohne owner gehört sie dem Benutzer.
type diversion struct{ to, owner string }

type diversions map[string]diversion

func readDiversions(root string) diversions {
	b, err := readFile(root, "/var/lib/dpkg/diversions")
	if err != nil || !isText(b) {
		return nil
	}
	out := diversions{}
	l := strings.Split(string(b), "\n")
	for i := 0; i+2 < len(l); i += 3 {
		out[strings.TrimPrefix(l[i], "/")] = diversion{strings.TrimPrefix(l[i+1], "/"), l[i+2]}
	}
	return out
}

// path sagt, wo die Datei f des Pakets pkg wirklich liegt.
func (v diversions) path(pkg, f string) string {
	if d, ok := v[f]; ok && d.owner != pkg {
		return d.to
	}
	return f
}

func textFile(p string) bool {
	b, err := os.ReadFile(p)
	return err == nil && len(b) > 0 && isText(b)
}

// patched: Diese Dateien ändert das Paket beim Einrichten selbst, ihre Prüfsumme stimmt deshalb nie.
var patched = map[string]bool{
	"usr/lib/modprobe.d/g_ether.conf": true, // Raspberry Pi OS trägt dort die Seriennummer ein
}

// dpkgExcludes: Schlanke Systeme lassen Anleitungen und Übersetzungen absichtlich weg (path-exclude).
func dpkgExcludes(root string) func(string) bool {
	type rule struct {
		pat string
		inc bool
	}
	var rules []rule
	dir, _ := pkgrepo.Rooted(root, "/etc/dpkg/dpkg.cfg.d")
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
			if ok && (k == "path-exclude" || k == "path-include") {
				rules = append(rules, rule{strings.TrimPrefix(strings.TrimSpace(v), "/"), k == "path-include"})
			}
		}
	}
	return func(p string) bool {
		out := false
		for _, r := range rules {
			if wild(r.pat, p) {
				out = !r.inc
			}
		}
		return out
	}
}

// wild: „*“ passt wie bei dpkg auch über Schrägstriche hinweg, „?“ auf ein Zeichen.
func wild(pat, s string) bool {
	star, mark := -1, 0
	i, j := 0, 0
	for j < len(s) {
		switch {
		case i < len(pat) && pat[i] == '*':
			star, mark = i, j
			i++
		case i < len(pat) && (pat[i] == '?' || pat[i] == s[j]):
			i, j = i+1, j+1
		case star >= 0:
			mark++
			i, j = star+1, mark
		default:
			return false
		}
	}
	return strings.Trim(pat[i:], "*") == ""
}
