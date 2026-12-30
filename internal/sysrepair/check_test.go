//go:build !windows

package sysrepair

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const statusHead = "Package: libc6\nStatus: install ok installed\nArchitecture: amd64\nVersion: 2.39-1\nDepends: libgcc-s1 (>= 3) | x\nConffiles:\n /etc/a.conf d41d8cd98f00b204e9800998ecf8427e\nDescription: x\n\n"

func TestDpkgStatusFallback(t *testing.T) {
	r := t.TempDir()
	put(t, r+"/var/lib/dpkg/status", statusHead+"Package: ba", 0o644)
	if _, _, err := ReadDpkg(r); err == nil {
		t.Fatal("halbe Liste angenommen")
	}
	put(t, r+"/var/lib/dpkg/status-old", strings.Repeat("\x00", 500), 0o644)
	put(t, r+"/var/backups/dpkg.status.0", statusHead+"Package: weg\nStatus: deinstall ok config-files\nVersion: 1\n\n", 0o644)
	p, from, err := ReadDpkg(r)
	if err != nil || from != "/var/backups/dpkg.status.0" || len(p) != 1 || !p[0].Conffiles["etc/a.conf"] || strings.Join(p[0].Depends, " ") != "libgcc-s1 x" {
		t.Fatalf("%+v %s %v", p, from, err)
	}
}

func TestVerifyDpkg(t *testing.T) {
	r := t.TempDir()
	sum := func(s string) string { return fmt.Sprintf("%x", md5.Sum([]byte(s))) }
	put(t, r+"/var/lib/dpkg/status", statusHead, 0o644)
	put(t, r+"/etc/dpkg/dpkg.cfg.d/x", "path-exclude=/usr/share/man/*\npath-exclude=/usr/share/doc/*\npath-include=/usr/share/doc/*/copyright\n", 0o644)
	put(t, r+"/var/lib/dpkg/info/libc6:amd64.md5sums", sum("gut")+"  usr/lib/gut\n"+sum("gut")+"  usr/lib/anders\n"+sum("gut")+"  usr/lib/weg\n"+
		sum("x")+"  usr/share/man/a.1\n"+sum("x")+"  usr/share/doc/a/copyright\n"+sum("x")+"  etc/a.conf\n", 0o644)
	put(t, r+"/usr/lib/gut", "gut", 0o644)
	put(t, r+"/usr/lib/anders", "schlecht", 0o644)
	put(t, r+"/etc/a.conf", "vom Benutzer", 0o644)
	p, _, err := ReadDpkg(r)
	if err != nil {
		t.Fatal(err)
	}
	d := VerifyDpkg(r, p, nil)
	if len(d) != 1 || strings.Join(d[0].Files, " ") != "usr/lib/anders usr/lib/weg usr/share/doc/a/copyright" {
		t.Fatalf("%+v", d)
	}
	put(t, r+"/var/lib/dpkg/info/libc6:amd64.md5sums", "\x00\x00müll", 0o644)
	if d := VerifyDpkg(r, p, nil); len(d) != 1 || !d[0].Unknown {
		t.Fatalf("zerstörte Prüfsummen: %+v", d)
	}
}

func TestInitrd(t *testing.T) {
	if _, err := exec.LookPath("cpio"); err != nil {
		t.Skip("cpio fehlt")
	}
	d := t.TempDir()
	put(t, d+"/a/init", "#!/bin/sh\n", 0o755)
	put(t, d+"/a/lib/x.ko", strings.Repeat("modul", 5000), 0o644)
	put(t, d+"/m/kernel/x86/microcode/x.bin", "ucode", 0o644)
	pack := func(dir, z string) []byte {
		out, err := exec.Command("sh", "-c", "cd "+d+"/"+dir+" && find . | cpio -o -H newc --quiet"+z).Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	f := d + "/initrd"
	for _, z := range []string{"", " | gzip", " | xz --check=crc32", " | zstd -q"} {
		main := pack("a", z)
		good := append(pack("m", ""), main...)
		put(t, f, string(good), 0o600)
		if err := checkInitrd(f); err != nil {
			t.Errorf("%q: heiles Archiv abgelehnt: %v", z, err)
		}
		for name, b := range map[string][]byte{"abgeschnitten": good[:len(good)-len(main)/2], "nur Microcode": pack("m", ""), "leer": {},
			"Zufall": bytes.Repeat([]byte{0x5a, 0x13}, 5000), "mittendrin zerstört": append(append(append([]byte{}, good[:len(good)-len(main)/2]...), make([]byte, 60)...), good[len(good)-len(main)/2+60:]...)} {
			if name == "mittendrin zerstört" && z == "" {
				continue // ungepackt gibt es keine Prüfsumme
			}
			put(t, f, string(b), 0o600)
			if err := checkInitrd(f); err == nil {
				t.Errorf("%q %s: nicht bemerkt", z, name)
			}
		}
	}
}

func TestWild(t *testing.T) {
	for _, c := range []struct {
		p, s string
		want bool
	}{{"usr/share/man/*", "usr/share/man/de/a", true}, {"a*c", "abdc", true}, {"a*c", "abcd", false}, {"a?c", "abc", true}, {"a", "ab", false}, {"*", "", true}} {
		if wild(c.p, c.s) != c.want {
			t.Errorf("%s %s", c.p, c.s)
		}
	}
}

// TestRealSystem prüft ein echtes, heiles System (FPT_SYSTEM=ORDNER): Es darf nichts beanstandet werden.
func TestRealSystem(t *testing.T) {
	r := os.Getenv("FPT_SYSTEM")
	if r == "" {
		t.Skip("FPT_SYSTEM nicht gesetzt")
	}
	p, from, err := ReadDpkg(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(len(p), "Pakete aus", from)
	for _, d := range VerifyDpkg(r, p, nil) {
		t.Errorf("%s: unbekannt=%v %v", d.Pkg.Name, d.Unknown, d.Files)
	}
	for _, k := range Kernels(r) {
		t.Logf("%s %s %s", k.Version, k.Image, k.Initrd)
		if !k.OK() {
			t.Errorf("%s: %v", k.Version, k.Faults)
		}
	}
}
