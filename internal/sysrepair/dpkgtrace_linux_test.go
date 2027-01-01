package sysrepair

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

func TestTraceDpkg(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		f := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if l := traceDpkg(root, "amd64"); l != nil {
		t.Fatalf("Spuren aus dem Nichts: %v", l)
	}
	for _, n := range []string{"libc6:amd64", "libc6:i386", "bash", "alt", "weg", "rest", "fremd"} {
		write("/var/lib/dpkg/info/"+n+".list", "/.\n/usr\n")
		if n != "rest" {
			write("/var/lib/dpkg/info/"+n+".md5sums", "")
		}
	}
	write("/var/lib/dpkg/info/rest.postrm", "")
	write("/var/lib/dpkg/info/bash.conffiles", "/etc/bash.bashrc\nremove-on-upgrade /etc/alt\n")
	write("/var/log/dpkg.log.1", "2026-12-01 10:00:00 status installed bash:amd64 5.1-1\n2026-12-01 10:00:00 status installed weg:all 1\n")
	write("/var/log/dpkg.log", "2026-12-02 10:00:00 status installed bash:amd64 5.2-1\n2026-12-02 10:00:00 status not-installed weg:all <none>\n"+
		"2026-12-02 10:00:00 status installed libc6:amd64 2.39-1\n2026-12-02 10:00:00 status installed libc6:i386 2.39-1\n2026-12-02 10:00:00 status installed alt:all 1.0\n")
	l := traceDpkg(root, "amd64")
	got := map[string]string{}
	for _, p := range l {
		got[p.Name+":"+p.Arch] = p.Version
	}
	// „weg“ ist entfernt, von „rest“ sind nur Einstellungen übrig, bei „fremd“ kennt niemand die Version.
	if want := map[string]string{"libc6:amd64": "2.39-1", "libc6:i386": "2.39-1", "bash:amd64": "5.2-1", "alt:all": "1.0", "fremd:amd64": ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	sources := map[string]*pkgrepo.Package{
		"libc6": {Name: "libc6", Version: "2.39-1", Arch: "amd64", Control: "Package: libc6\nVersion: 2.39-1\nMulti-Arch: same\nDepends: libgcc-s1\nFilename: pool/x\nDescription: C\n lang\n"},
		"bash":  {Name: "bash", Version: "5.2-1", Arch: "amd64", Control: "Package: bash\nEssential: yes\nMulti-Arch: foreign\n"},
		"alt":   {Name: "alt", Version: "2.0", Arch: "all", Control: "Package: alt\nDepends: neu\nSection: x\n"},
		"fremd": {Name: "fremd", Version: "7", Arch: "all", Control: "Package: fremd\n"},
	}
	text, redo := dpkgStatus(l, "amd64", func(n, _ string) *pkgrepo.Package { return sources[n] })
	if want := []string{"alt", "fremd"}; !reflect.DeepEqual(redo, want) {
		t.Errorf("neu einrichten: %v", redo)
	}
	back, ok := parseStatus([]byte(text))
	if !ok || len(back) != 5 {
		t.Fatalf("Liste unlesbar:\n%s", text)
	}
	for _, s := range []string{"Package: libc6\nStatus: install ok installed\nVersion: 2.39-1\nArchitecture: amd64\nDepends: libgcc-s1\nDescription: C\n lang\nMulti-Arch: same\n\n",
		"Architecture: i386\nMaintainer: ", "Essential: yes\n", "Multi-Arch: foreign\n", "Conffiles:\n /etc/alt 0000", "Package: alt\nStatus: install ok installed\nVersion: 1.0\nArchitecture: all\nSection: x\n\n",
		"Package: fremd\nStatus: install ok installed\nVersion: 7\nArchitecture: all\n"} {
		if !strings.Contains(text, s) {
			t.Errorf("fehlt: %q\n%s", s, text)
		}
	}
	if strings.Contains(text, "Filename") {
		t.Error("Felder der Paketquelle übernommen")
	}
}
