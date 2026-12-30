package sysrepair

import (
	"regexp"
	"sort"
	"strings"
)

// Ist die Paketdatenbank von rpm oder pacman ganz zerstört, nennen noch die Protokolle der Paketverwaltung, was installiert
// ist: Sie halten jede Installation, jedes Update und jedes Entfernen mit Name und Version fest.

// traceSet sammelt den Stand. Von einem Kernel können bei rpm mehrere Versionen nebeneinander installiert sein.
type traceSet map[string][]*Installed

func (t traceSet) add(p *Installed, side bool) {
	if side {
		for _, q := range t[p.Name] {
			if q.Version == p.Version {
				return
			}
		}
		t[p.Name] = append(t[p.Name], p)
		return
	}
	t[p.Name] = []*Installed{p}
}

func (t traceSet) drop(p *Installed) {
	var keep []*Installed
	for _, q := range t[p.Name] {
		if q.Version != p.Version {
			keep = append(keep, q)
		}
	}
	t[p.Name] = keep
}

func (t traceSet) list() []*Installed {
	var out []*Installed
	for _, l := range t {
		out = append(out, l...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Version < out[j].Version
	})
	return out
}

// complete: Ohne diese beiden läuft kein System. Fehlen sie, reicht das Protokoll nicht weit genug zurück.
func (t traceSet) complete() bool { return len(t["glibc"]) > 0 && len(t["filesystem"]) > 0 }

var alpmLine = regexp.MustCompile(`^\[[^\]]+\] \[ALPM\] (installed|reinstalled|upgraded|downgraded|removed) ([a-zA-Z0-9@._+-]+) \(([^ )]+)(?: -> ([^ )]+))?\)$`)

// tracePacman liest /var/log/pacman.log. nil: Das Protokoll fehlt oder ist unvollständig.
func tracePacman(root string) []*Installed {
	b, _ := readFile(root, "/var/log/pacman.log")
	t := traceSet{}
	for _, l := range strings.Split(string(b), "\n") {
		m := alpmLine.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m == nil {
			continue
		}
		v := m[3]
		if m[4] != "" {
			v = m[4]
		}
		if m[1] == "removed" {
			delete(t, m[2])
			continue
		}
		t.add(&Installed{Name: m[2], Version: v}, false)
	}
	if !t.complete() {
		return nil
	}
	return t.list()
}

var (
	nevraRE  = regexp.MustCompile(`^([a-zA-Z0-9._+-]+)-((?:\d+:)?[^-:\s]+-[^-:\s]+)\.([a-z0-9_]+)$`)
	dnfLine  = regexp.MustCompile(`^(\S+) \S+ (Installed|Install|Upgrade|Upgraded|Reinstall|Reinstalled|Downgrade|Downgraded|Erase|Erased|Removed|Cleanup|Obsoleted|Obsoleting): (\S+)$`)
	nevraKey = regexp.MustCompile(`(?m)^"([^"\s]+)"\s*=`)
)

// parseNEVRA zerlegt NAME-EPOCHE:VERSION-AUSGABE.ARCHITEKTUR.
func parseNEVRA(s string) *Installed {
	m := nevraRE.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	return &Installed{Name: m[1], Version: strings.TrimPrefix(m[2], "0:"), Arch: m[3]}
}

// sideBySide: Diese Pakete ersetzt ein Update nicht, die alte Version bleibt daneben.
func sideBySide(name string) bool { return strings.HasPrefix(name, "kernel") }

// logsOldestFirst: das Protokoll samt den beiseitegelegten, von denen .1 das jüngste ist.
func logsOldestFirst(root, file string) string {
	var b strings.Builder
	for _, n := range []string{".4", ".3", ".2", ".1", ""} {
		c, err := readFile(root, file+n)
		if err == nil && isText(c) {
			b.Write(c)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// traceRPM liest die Protokolle von dnf und zypper und die Liste, die dnf5 neben der Datenbank führt.
func traceRPM(root string) []*Installed {
	t := traceSet{}
	for _, l := range strings.Split(logsOldestFirst(root, "/var/log/dnf.rpm.log"), "\n") {
		m := dnfLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		p := parseNEVRA(m[3])
		if p == nil {
			continue
		}
		switch m[2] {
		case "Installed", "Install", "Upgrade", "Reinstall", "Reinstalled", "Downgrade":
			t.add(p, sideBySide(p.Name))
		case "Upgraded", "Downgraded", "Erase", "Erased", "Removed", "Cleanup", "Obsoleted":
			t.drop(p)
		}
	}
	// ZEIT|install|NAME|VERSION-AUSGABE|ARCHITEKTUR|… und ZEIT|remove |NAME|VERSION-AUSGABE|ARCHITEKTUR|…
	for _, l := range strings.Split(logsOldestFirst(root, "/var/log/zypp/history"), "\n") {
		f := strings.Split(l, "|")
		if len(f) < 5 || strings.HasPrefix(l, "#") {
			continue
		}
		p := parseNEVRA(f[2] + "-" + f[3] + "." + f[4])
		if p == nil {
			continue
		}
		switch strings.TrimSpace(f[1]) {
		case "install":
			t.add(p, sideBySide(p.Name))
		case "remove":
			t.drop(p)
		}
	}
	b, _ := readFile(root, "/usr/lib/sysimage/libdnf5/nevras.toml")
	for _, m := range nevraKey.FindAllStringSubmatch(string(b), -1) {
		if p := parseNEVRA(m[1]); p != nil && (len(t[p.Name]) == 0 || sideBySide(p.Name)) {
			t.add(p, sideBySide(p.Name))
		}
	}
	if !t.complete() {
		return nil
	}
	return t.list()
}
