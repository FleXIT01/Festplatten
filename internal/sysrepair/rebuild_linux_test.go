package sysrepair

import (
	"bytes"
	"compress/gzip"
	"os"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

func TestMissingDeps(t *testing.T) {
	repo := map[string]*pkgrepo.Package{
		"iana-etc": {Name: "iana-etc", Depends: []string{"tief"}},
		"tief":     {Name: "tief", Depends: []string{"filesystem"}},
		"sh":       {Name: "sh"},
	}
	in := []*pkgrepo.Package{{Name: "filesystem", Depends: []string{"iana-etc"}}, {Name: "bash", Provides: []string{"sh"}},
		{Name: "make", Depends: []string{"sh", "libxy.so"}}}
	var got []string
	for _, p := range missingDeps(in, func(n string) *pkgrepo.Package { return repo[n] }) {
		got = append(got, p.Name)
	}
	if s := strings.Join(got, " "); s != "iana-etc tief" {
		t.Error(s)
	}
}

func TestSameBytes(t *testing.T) {
	f := t.TempDir() + "/f"
	big := strings.Repeat("x", 64<<10)
	for _, c := range []struct {
		disk, pkg string
		same      bool
	}{{"", "", true}, {"abc", "abc", true}, {"abc", "abd", false}, {"abc", "ab", false}, {"ab", "abc", false}, {big, big, true}, {big + "y", big, false}, {big, big + "y", false}} {
		if err := os.WriteFile(f, []byte(c.disk), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := sameBytes(f, strings.NewReader(c.pkg)); got != c.same {
			t.Errorf("%d gegen %d Bytes: %v", len(c.disk), len(c.pkg), got)
		}
	}
}

// Nach dem Neuanlegen der Datenbank muss fpt den Kernel von Manjaro wieder seinem Paket zuordnen.
func TestArchReload(t *testing.T) {
	root := t.TempDir()
	d := &arch{repair: &repair{root: root}}
	d.adopt([]*Installed{{Name: "linux612", Version: "6.12.122-1"}})
	k := &Installed{Name: "linux612", Version: "6.12.122-1"}
	if d.reload() == nil {
		t.Error("leere Datenbank angenommen")
	}
	dir := root + "/var/lib/pacman/local/linux612-6.12.122-1"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write([]byte("#mtree\n/set type=file uid=0 gid=0 mode=644\n./usr/lib/modules/6.12.122-1-MANJARO/pkgbase time=1.0 size=9 sha256digest=ab\n"))
	w.Close()
	for n, b := range map[string][]byte{"desc": []byte("%NAME%\nlinux612\n\n%VERSION%\n6.12.122-1\n\n%ARCH%\nx86_64\n"), "files": nil, "mtree": z.Bytes()} {
		if err := os.WriteFile(dir+"/"+n, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if d.ownsKernel(k, "6.12.122-1-MANJARO") {
		t.Error("schon vor dem Einlesen zugeordnet, der Test prüft nichts")
	}
	if err := d.reload(); err != nil {
		t.Fatal(err)
	}
	if !d.ownsKernel(k, "6.12.122-1-MANJARO") || d.kernelNames()[0] != "linux612" {
		t.Error("Kernel nicht zugeordnet:", d.kernelNames())
	}
}
