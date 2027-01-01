package sysrepair

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// account ist ein Ordner unter /home mit seinem Besitzer.
type account struct {
	name     string
	uid, gid int
}

const nobody = 65534

// rebuildPasswd baut eine zerstörte Kontenliste neu. master ist die Liste der festen Konten, die Debian mitbringt (darf
// fehlen), shadow nennt alle Namen, groups die Nummern der gleichnamigen Gruppen und homes die Benutzer.
func rebuildPasswd(master, shadow string, groups map[string]int, homes []account, shell string) string {
	var out []string
	known, used := map[string]bool{}, map[int]bool{nobody: true}
	add := func(name string, uid, gid int, home, shell string) {
		out = append(out, fmt.Sprintf("%s:x:%d:%d::%s:%s", name, uid, gid, home, shell))
		known[name], used[uid] = true, true
	}
	add("root", 0, 0, "/root", shell)
	for _, l := range strings.Split(master, "\n") {
		f := strings.Split(l, ":")
		if len(f) != 7 || known[f[0]] {
			continue
		}
		if uid, err := strconv.Atoi(f[2]); err == nil {
			f[1] = "x"
			out = append(out, strings.Join(f, ":"))
			known[f[0]], used[uid] = true, true
		}
	}
	for _, h := range homes {
		if !known[h.name] && !used[h.uid] {
			add(h.name, h.uid, h.gid, "/home/"+h.name, shell)
		}
	}
	// Übrig sind meist die Konten von Diensten. Ihre Nummer ist fast immer die ihrer Gruppe.
	var open []string
	for _, l := range strings.Split(shadow, "\n") {
		name, _, ok := strings.Cut(l, ":")
		if !ok || name == "" || known[name] {
			continue
		}
		known[name] = true
		if gid, ok := groups[name]; ok && !used[gid] {
			sh, home := "/usr/sbin/nologin", "/nonexistent"
			if gid >= 1000 && gid < 60000 {
				sh, home = shell, "/home/"+name
			}
			add(name, gid, gid, home, sh)
		} else {
			open = append(open, name)
		}
	}
	free := 999
	for _, name := range open {
		for used[free] && free > 100 {
			free--
		}
		if free <= 100 {
			break
		}
		gid, ok := groups[name]
		if !ok {
			gid = nobody
		}
		add(name, free, gid, "/nonexistent", "/usr/sbin/nologin")
	}
	return strings.Join(out, "\n") + "\n"
}

// homeAccounts liest die Besitzer der Ordner unter /home.
func homeAccounts(root string) []account {
	full, err := pkgrepo.Rooted(root, "/home")
	if err != nil {
		return nil
	}
	l, _ := os.ReadDir(full)
	var out []account
	for _, e := range l {
		i, err := e.Info()
		if err != nil || !i.IsDir() || strings.ContainsAny(e.Name(), ":\n") {
			continue
		}
		if st, ok := i.Sys().(*syscall.Stat_t); ok && st.Uid >= 1000 && st.Uid < 60000 {
			out = append(out, account{e.Name(), int(st.Uid), int(st.Gid)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].uid < out[j].uid })
	return out
}

// newPasswd legt die Kontenliste neu an, wenn sie zerstört ist und das System keine Sicherung davon hat.
func (d *repair) newPasswd() error {
	text := func(p string) string {
		if b, err := readFile(d.root, p); err == nil && isText(b) {
			return string(b)
		}
		return ""
	}
	shell := "/bin/sh"
	if exists(d.root, "/bin/bash") {
		shell = "/bin/bash"
	}
	d.log("%s war zerstört, ohne Sicherung. Ich baue die Liste der Benutzer aus den übrigen Dateien neu auf.", "/etc/passwd")
	s := rebuildPasswd(text("/usr/share/base-passwd/passwd.master"), text("/etc/shadow"), readOwners(d.root).group, homeAccounts(d.root), shell)
	return d.txn.WriteFile("/etc/passwd", strings.NewReader(s), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}
