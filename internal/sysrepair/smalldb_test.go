package sysrepair

import (
	"crypto/sha1" // #nosec G505 -- so steht es bei Alpine
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lay(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		f := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(f)
		if to := strings.TrimPrefix(s, "-> "); to != s {
			if err := os.Symlink(to, f); err != nil {
				t.Skip("keine Verknüpfungen möglich:", err)
			}
		} else if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func q1(s string) string {
	h := sha1.Sum([]byte(s)) // #nosec G401
	return "Q1" + base64.StdEncoding.EncodeToString(h[:])
}

func damages(l []Damage) string {
	var out []string
	for _, d := range l {
		out = append(out, d.Pkg.Name+":"+strings.Join(d.Files, ","))
	}
	return strings.Join(out, " ")
}

func TestAPKDatabase(t *testing.T) {
	root := t.TempDir()
	db := "C:Q1x\nP:busybox\nV:1.37.0-r12\nA:x86_64\nF:bin\nR:busybox\na:0:0:755\nZ:" + q1("Programm") + "\nF:etc\nR:inittab\nZ:" + q1("tty1") +
		"\nF:etc/init.d\nR:dienst\nZ:" + q1("start") + "\n\nP:linux-lts\nV:6.12.1-r0\nF:lib/modules/6.12.1-0-lts\nR:modules.dep\nZ:" + q1("alt") + "\nF:usr/lib\nR:libx.so\nZ:" + q1("libx.so.1") + "\n\n"
	good := map[string]string{"lib/apk/db/installed": db, "bin/busybox": "Programm", "etc/inittab": "geändert vom Besitzer", "etc/init.d/dienst": "start",
		"lib/modules/6.12.1-0-lts/modules.dep": "neu gebaut", "usr/lib/libx.so": "-> libx.so.1"}
	lay(t, root, good)
	pkgs, err := ReadAPK(root)
	if err != nil || len(pkgs) != 2 || pkgs[0].Name != "busybox" || pkgs[0].Version != "1.37.0-r12" {
		t.Fatal(pkgs, err)
	}
	if d := damages(VerifyAPK(root, pkgs)); d != "" {
		t.Error("heil, gemeldet wird:", d)
	}
	if m := apkKernels(root, []string{"6.12.1-0-lts"}); m["6.12.1-0-lts"] != "lts" {
		t.Error(m)
	}
	lay(t, root, map[string]string{"bin/busybox": "programm", "etc/inittab": "\x00\xff\x01", "usr/lib/libx.so": "-> libx.so.2"})
	if err := os.Remove(root + "/etc/init.d/dienst"); err != nil {
		t.Fatal(err)
	}
	if d := damages(VerifyAPK(root, pkgs)); d != "busybox:bin/busybox,etc/inittab,etc/init.d/dienst linux-lts:usr/lib/libx.so" {
		t.Error(d)
	}
	for _, s := range []string{"", db[:len(db)/2], "\x00\x01", "P:busybox\n\n"} {
		lay(t, root, map[string]string{"lib/apk/db/installed": s})
		if _, err := ReadAPK(root); err == nil {
			t.Errorf("zerstörte Datenbank gelesen: %.20q", s)
		}
	}
	if s := strings.Join(apkNames("alpine-base linux-lts>6 !busybox .virt=1 foo@testing"), " "); s != "alpine-base linux-lts foo" {
		t.Error(s)
	}
}

func TestXBPSDatabase(t *testing.T) {
	root := t.TempDir()
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	entry := func(k, f, v string) string {
		return "<dict><key>file</key><string>" + f + "</string><key>" + k + "</key><string>" + v + "</string></dict>"
	}
	list := "<plist><dict><key>files</key><array>" + entry("sha256", "/usr/bin/dash", sum("Programm")) + entry("sha256", "/etc/runit/1", sum("eins")) +
		"<dict><key>file</key><string>/usr/lib/stand</string><key>mutable</key><true/><key>sha256</key><string>x</string></dict></array>" +
		"<key>conf_files</key><array>" + entry("sha256", "/etc/rc.conf", sum("conf")) + "</array>" +
		"<key>links</key><array>" + entry("target", "/bin", "/usr/bin") + entry("target", "/usr/lib/a", "/usr/lib/ende") + "</array></dict></plist>"
	db := `<plist version="1.0"><dict><key>_XBPS_ALTERNATIVES_</key><dict><key>sh</key><array><string>dash</string><string>bash</string></array></dict>
<key>dash</key><dict><key>pkgver</key><string>dash-0.5_1</string><key>metafile-sha256</key><string>` + sum(list) + `</string>
<key>alternatives</key><dict><key>sh</key><array><string>sh:/usr/bin/dash</string><string>/usr/share/man/sh.1:/usr/share/man/dash.1</string></array></dict></dict>
<key>base-system</key><dict><key>pkgver</key><string>base-system-0.114_2</string></dict></dict></plist>
`
	lay(t, root, map[string]string{"var/db/xbps/pkgdb-0.38.plist": db, "var/db/xbps/.dash-files.plist": list, "usr/bin/dash": "Programm", "etc/runit/1": "geändert",
		"usr/lib/stand": "egal", "etc/rc.conf": "vom Besitzer", "bin": "-> usr/bin", "usr/lib/a": "-> b", "usr/lib/b": "-> ende", "usr/lib/ende": "x"})
	pkgs, err := ReadXBPS(root)
	if err != nil || len(pkgs) != 2 || pkgs[1].Name != "dash" || len(pkgs[1].Links) != 2 || pkgs[1].Links[0] != (pathLink{"/usr/bin/sh", "/usr/bin/dash"}) {
		t.Fatal(pkgs, err)
	}
	if d := damages(VerifyXBPS(root, pkgs)); d != "" {
		t.Error("heil, gemeldet wird:", d)
	}
	lay(t, root, map[string]string{"usr/bin/dash": "programm", "etc/runit/1": "\x00\xff", "etc/rc.conf": "\x00\xff"})
	for _, f := range []string{"/bin", "/usr/lib/b"} {
		if err := os.Remove(root + f); err != nil {
			t.Fatal(err)
		}
	}
	if d := damages(VerifyXBPS(root, pkgs)); d != "dash:usr/bin/dash,etc/runit/1,etc/rc.conf,bin,usr/lib/a" {
		t.Error(d)
	}
	lay(t, root, map[string]string{"var/db/xbps/.dash-files.plist": list + " "})
	if d := VerifyXBPS(root, pkgs); len(d) != 1 || !d[0].Unknown {
		t.Error("veränderte Dateiliste nicht bemerkt")
	}
	for _, s := range []string{"", db[:len(db)/2], "\x00", strings.Replace(db, "dash-0.5_1", "bash-0.5_1", 1)} {
		lay(t, root, map[string]string{"var/db/xbps/pkgdb-0.38.plist": s})
		if _, err := ReadXBPS(root); err == nil {
			t.Errorf("zerstörte Datenbank gelesen: %.20q", s)
		}
	}
	if l := traceXBPS(root); len(l) != 1 || l[0].Name != "dash" {
		t.Error(l)
	}
}
