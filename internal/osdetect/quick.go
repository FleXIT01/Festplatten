package osdetect

import (
	"errors"
	"strings"

	"github.com/flexit01/festplatten/internal/fsx"
)

// quickIndex öffnet nur die Ordner, in denen ein System seine Kennung hat. Auf einer vollen Platte sind das ein paar Dutzend
// statt hunderttausender Ordner.

// maxProbe begrenzt, wie viele Ordner der zweiten Ebene durchprobiert werden (nur wenn darüber kein System liegt).
const maxProbe = 2000

// osFiles: diese Dateien braucht evaluate, jeweils ab dem Wurzelordner eines Systems.
var osFiles = []string{
	"windows/system32/config/software", "windows/system32/config/system", "windows/system32/ntoskrnl.exe",
	"etc/os-release", "usr/lib/os-release", "etc/hostname",
	"system/library/coreservices/systemversion.plist", "system/build.prop",
}

// osTops: einer dieser Ordner liegt in jedem Systemordner.
var osTops = map[string]bool{"windows": true, "etc": true, "usr": true, "system": true}

type quick struct {
	b       fsx.Browser
	ix      *index
	dirs    map[uint64]map[string]fsx.DirEntry // schon gelesene Ordner, Namen klein
	damaged bool
}

func quickIndex(rec fsx.Recoverer, b fsx.Browser) (*index, bool) {
	q := &quick{b: b, ix: &index{fs: rec, files: map[string]*fsx.FileEntry{}, dirs: map[string]bool{}}, dirs: map[uint64]map[string]fsx.DirEntry{}}
	root := b.Root()
	top := q.list(root)
	q.system(root, "")
	q.boot(root)
	for name, e := range top {
		if !e.File {
			q.system(e.ID, name+"/")
		}
	}
	if len(evaluateSystems(q.ix)) == 0 {
		q.second(top)
	}
	return q.ix, q.damaged
}

// evaluateSystems liefert nur die Systeme, ohne Start- und Wiederherstellungspartitionen.
func evaluateSystems(ix *index) []Result {
	var out []Result
	for _, r := range evaluate(ix) {
		if hasSystem([]Result{r}) {
			out = append(out, r)
		}
	}
	return out
}

// second probiert die Ordner der zweiten Ebene, z. B. „/sicherung/pc1/etc“.
func (q *quick) second(top map[string]fsx.DirEntry) {
	left := maxProbe
	for name, e := range top {
		if e.File {
			continue
		}
		for sub, s := range q.list(e.ID) {
			if s.File {
				continue
			}
			if left--; left < 0 {
				return
			}
			q.system(s.ID, name+"/"+sub+"/")
		}
	}
}

// list liest einen Ordner (einmal). Was kein Ordner ist, ist leer.
func (q *quick) list(id uint64) map[string]fsx.DirEntry {
	if m, ok := q.dirs[id]; ok {
		return m
	}
	es, err := q.b.ReadDir(id)
	if err != nil && !errors.Is(err, fsx.ErrNoDir) {
		q.damaged = true
	}
	m := make(map[string]fsx.DirEntry, len(es))
	for _, e := range es {
		m[strings.ToLower(e.Name)] = e
	}
	q.dirs[id] = m
	return m
}

// walk folgt path ab dem Ordner dir.
func (q *quick) walk(dir uint64, path string) (fsx.DirEntry, bool) {
	e := fsx.DirEntry{ID: dir}
	for _, p := range strings.Split(path, "/") {
		var ok bool
		if e, ok = q.list(e.ID)[p]; !ok {
			return e, false
		}
	}
	return e, true
}

func (q *quick) add(e fsx.DirEntry, path string) {
	fe, err := q.b.File(e.ID, e.Name, "/"+path)
	if err == nil && !fe.Dir && !fe.Deleted {
		q.ix.files[path] = fe
	}
}

// system merkt sich die Kenndateien eines Systems, das in dir liegen könnte.
func (q *quick) system(dir uint64, prefix string) {
	found := false
	for name := range q.list(dir) {
		found = found || osTops[name]
	}
	if !found {
		return
	}
	for _, p := range osFiles {
		if e, ok := q.walk(dir, p); ok {
			q.add(e, prefix+p)
		}
	}
	if q.ix.files[prefix+"etc/os-release"] == nil && q.ix.files[prefix+"usr/lib/os-release"] == nil {
		return
	}
	if boot, ok := q.walk(dir, "boot"); ok {
		q.kernelFiles(boot.ID, prefix+"boot/")
	}
	for _, p := range []string{"lib/modules", "usr/lib/modules"} {
		mods, ok := q.walk(dir, p)
		if !ok {
			continue
		}
		for v, e := range q.list(mods.ID) {
			for f := range q.list(e.ID) { // ein leerer Modulordner zählt nicht als Kernel
				q.ix.files[prefix+p+"/"+v+"/"+f] = &fsx.FileEntry{Name: f}
				break
			}
		}
	}
}

func (q *quick) kernelFiles(dir uint64, prefix string) {
	for name, e := range q.list(dir) {
		if strings.HasPrefix(name, "vmlinuz-") {
			q.ix.files[prefix+name] = &fsx.FileEntry{Name: e.Name}
		}
	}
}

// boot merkt sich, was nur im Wurzelordner einer Partition zählt: EFI-Startprogramme, Kernel einer /boot-Partition, WinRE
// und Androids build.prop.
func (q *quick) boot(root uint64) {
	q.kernelFiles(root, "")
	for _, p := range []string{"recovery/windowsre/winre.wim", "build.prop"} {
		if e, ok := q.walk(root, p); ok {
			q.add(e, p)
		}
	}
	if e, ok := q.walk(root, "efi"); ok {
		q.efi(e.ID, "efi/", 0)
	}
}

func (q *quick) efi(dir uint64, prefix string, depth int) {
	for name, e := range q.list(dir) {
		if strings.HasSuffix(name, ".efi") {
			q.ix.files[prefix+name] = &fsx.FileEntry{Name: e.Name}
		} else if !e.File && depth < 4 {
			q.efi(e.ID, prefix+name+"/", depth+1)
		}
	}
}
