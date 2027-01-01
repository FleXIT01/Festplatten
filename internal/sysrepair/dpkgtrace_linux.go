package sysrepair

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Ist die Paketliste von Debian samt allen Sicherungen zerstört, steht in /var/lib/dpkg/info noch zu jedem Paket, welche
// Dateien es hat. Die Namen sind damit sicher. Die Versionen nennen das Protokoll von dpkg und die Änderungslisten, den Rest
// (Abhängigkeiten, Beschreibung) die Paketquellen.

const dpkgInfo = "/var/lib/dpkg/info"

var (
	dpkgInstalled = regexp.MustCompile(`^\S+ \S+ status (installed|config-files|not-installed|unpacked|half-configured|half-installed|triggers-pending|triggers-awaited) ([a-z0-9][a-z0-9+.-]*)(?::([a-z0-9]+))? (\S+)$`)
	changelogTop  = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]* \(([^)\s]+)\)`)
)

// tracedDeb ist ein Paket, von dem nur noch Spuren da sind.
type tracedDeb struct {
	Installed
	Same bool // kann für mehrere Prozessorarten nebeneinander installiert sein
	Sure bool // die Version ist sicher, sonst ist sie nur eine Vermutung (oder leer)
}

// traceDpkg liest die Spuren. nil: Auch die Dateilisten fehlen.
func traceDpkg(root, arch string) []*tracedDeb {
	type seen struct{ state, version, arch string }
	log := map[string]seen{}
	for _, l := range strings.Split(dpkgLogs(root), "\n") {
		if m := dpkgInstalled.FindStringSubmatch(strings.TrimRight(l, "\r")); m != nil {
			s := seen{m[1], m[4], m[3]}
			log[m[2]+":"+m[3]] = s
			log[m[2]] = s
		}
	}
	var out []*tracedDeb
	libc := false
	for _, f := range glob(root, dpkgInfo, "*.list") {
		full := strings.TrimSuffix(path.Base(f), ".list")
		name, a, same := strings.Cut(full, ":")
		p := &tracedDeb{Installed: Installed{Name: name, Arch: a, Conffiles: map[string]bool{}}, Same: same}
		s, ok := log[full]
		if !ok && !same {
			s, ok = log[name]
		}
		if ok && (s.state == "config-files" || s.state == "not-installed") || !ok && removedDeb(root, full) {
			continue
		}
		if p.Arch == "" {
			p.Arch = s.arch
		}
		if p.Arch == "" {
			p.Arch = arch
		}
		if ok && s.version != "<none>" {
			p.Version, p.Sure = s.version, true
		} else {
			p.Version = changelogVersion(root, name)
		}
		if b, err := readFile(root, dpkgInfo+"/"+full+".conffiles"); err == nil && isText(b) {
			for _, l := range strings.Split(string(b), "\n") {
				if f := strings.Fields(l); len(f) > 0 {
					p.Conffiles[strings.TrimPrefix(f[len(f)-1], "/")] = true
				}
			}
		}
		libc = libc || name == "libc6"
		out = append(out, p)
	}
	if !libc {
		return nil
	}
	return out
}

func dpkgLogs(root string) string {
	var b strings.Builder
	old := glob(root, "/var/log", "dpkg.log.*.gz") // .2.gz bis .12.gz, die größte Zahl ist das älteste
	sort.Slice(old, func(i, j int) bool {
		if len(old[i]) != len(old[j]) {
			return len(old[i]) > len(old[j])
		}
		return old[i] > old[j]
	})
	for _, f := range append(old, "/var/log/dpkg.log.1", "/var/log/dpkg.log") {
		c, err := readFile(root, f)
		if err == nil && strings.HasSuffix(f, ".gz") {
			c, err = gunzip(c)
		}
		if err == nil && isText(c) {
			b.Write(c)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// removedDeb: Von einem entfernten Paket bleiben nur Einstellungen, und dpkg behält dazu die Dateiliste, aber keine Prüfsummen.
func removedDeb(root, full string) bool {
	if exists(root, dpkgInfo+"/"+full+".md5sums") || !exists(root, dpkgInfo+"/"+full+".postrm") && !exists(root, dpkgInfo+"/"+full+".conffiles") {
		return false
	}
	b, err := readFile(root, dpkgInfo+"/"+full+".list")
	if err != nil {
		return true
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" || l == "/." || l == "/etc" || strings.HasPrefix(l, "/etc/") {
			continue
		}
		if exists(root, l) {
			return false
		}
	}
	return true
}

// changelogVersion ist die Version aus der Änderungsliste. Sie gehört zum Quellpaket und stimmt meistens, nicht immer.
func changelogVersion(root, name string) string {
	for _, n := range []string{"changelog.Debian.gz", "changelog.gz"} {
		b, err := readFile(root, "/usr/share/doc/"+name+"/"+n)
		if err == nil {
			b, err = gunzip(b)
		}
		if err != nil {
			continue
		}
		if m := changelogTop.FindSubmatch(b); m != nil {
			return string(m[1])
		}
	}
	return ""
}

// indexOnly: Diese Felder stehen nur in den Paketquellen.
var indexOnly = map[string]bool{"Package": true, "Version": true, "Architecture": true, "Status": true, "Filename": true, "Size": true, "MD5sum": true, "SHA1": true,
	"SHA256": true, "SHA512": true, "Description-md5": true, "Phased-Update-Percentage": true, "Conffiles": true, "Task": true, "Multi-Arch": true}

// relations: Was eine andere Version braucht oder nicht verträgt, gilt für die installierte nicht. Stünde es trotzdem da, hielte
// apt das System für kaputt und täte nichts mehr. Beim Neuinstallieren holt es dann selbst, was die neue Version braucht.
var relations = map[string]bool{"Depends": true, "Pre-Depends": true, "Recommends": true, "Suggests": true, "Enhances": true, "Breaks": true, "Conflicts": true, "Replaces": true}

// dpkgStatus baut die Paketliste neu. find sucht ein Paket in den Quellen, genau diese Version oder die neueste. redo sind
// die Pakete, deren Version nicht feststeht oder die es so nicht mehr gibt: Ihre Angaben stammen von der neuesten Version, und
// die muss die Paketverwaltung deshalb neu installieren.
func dpkgStatus(l []*tracedDeb, arch string, find func(name, version string) *pkgrepo.Package) (status string, redo []string) {
	var b strings.Builder
	for _, p := range l {
		var q *pkgrepo.Package
		foreign := false
		if p.Arch == arch || p.Arch == "all" {
			q = find(p.Name, p.Version)
		}
		if q != nil {
			p.Arch, p.Depends = q.Arch, q.Depends
			if p.Version != q.Version {
				redo, foreign = append(redo, p.Name), true
			}
			if !p.Sure {
				p.Version = q.Version
			}
		}
		if p.Version == "" {
			p.Version = "0~unbekannt"
		}
		b.WriteString("Package: " + p.Name + "\nStatus: install ok installed\nVersion: " + p.Version + "\nArchitecture: " + p.Arch + "\n")
		same := p.Same
		if q != nil {
			keep := false
			for _, line := range strings.Split(strings.TrimRight(q.Control, "\n"), "\n") {
				if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
					k, v, ok := strings.Cut(line, ":")
					keep = ok && !indexOnly[k] && !(foreign && relations[k])
					if k == "Multi-Arch" && !same {
						b.WriteString("Multi-Arch: " + strings.TrimSpace(v) + "\n")
					}
				}
				if keep && strings.TrimSpace(line) != "" {
					b.WriteString(line + "\n")
				}
			}
		} else {
			b.WriteString("Maintainer: unbekannt <root@localhost>\nDescription: von fpt aus der Dateiliste wieder eingetragen\n")
		}
		if same {
			b.WriteString("Multi-Arch: same\n")
		}
		writeConffiles(&b, p.Conffiles)
		b.WriteString("\n")
	}
	return b.String(), redo
}

// writeConffiles: Welche Prüfsumme eine Einstellung im Original hatte, weiß niemand mehr. Mit Nullen gilt sie als vom
// Benutzer geändert. dpkg überschreibt sie dann nie ungefragt.
func writeConffiles(b *strings.Builder, files map[string]bool) {
	if len(files) == 0 {
		return
	}
	var l []string
	for f := range files {
		l = append(l, f)
	}
	sort.Strings(l)
	b.WriteString("Conffiles:\n")
	for _, f := range l {
		b.WriteString(" /" + f + " " + strings.Repeat("0", 32) + "\n")
	}
}
