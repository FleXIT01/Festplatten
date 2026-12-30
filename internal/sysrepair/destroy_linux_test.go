package sysrepair

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDestroyAndRepair zerstört Kopien eines echten Systems und repariert sie (FPT_SYSTEM=ORDNER, root, Netz).
func TestDestroyAndRepair(t *testing.T) {
	src := os.Getenv("FPT_SYSTEM")
	if src == "" || os.Getuid() != 0 {
		t.Skip("FPT_SYSTEM nicht gesetzt oder nicht root")
	}
	junk := func(t *testing.T, r string, pats ...string) {
		rnd := rand.New(rand.NewSource(7))
		n := 0
		for _, p := range pats {
			l, _ := filepath.Glob(r + p)
			for _, f := range l {
				st, err := os.Lstat(f)
				if err != nil || !st.Mode().IsRegular() {
					continue
				}
				b := make([]byte, st.Size())
				rnd.Read(b)
				if err := os.WriteFile(f, b, 0o600); err != nil {
					t.Fatal(err)
				}
				n++
			}
		}
		if n == 0 {
			t.Fatalf("nichts zerstört: %v", pats)
		}
	}
	kernel := func(t *testing.T, r string) { junk(t, r, "/boot/vmlinuz-*", "/boot/initrd.img-*") }
	boot := func(t *testing.T, r string) { os.RemoveAll(r + "/boot"); os.Mkdir(r+"/boot", 0o755) }
	modules := func(t *testing.T, r string) { os.RemoveAll(r + "/usr/lib/modules") }
	base := func(t *testing.T, r string) {
		junk(t, r, "/usr/lib/x86_64-linux-gnu/libc.so.6", "/usr/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2", "/usr/bin/dash", "/usr/bin/bash", "/usr/bin/dpkg*", "/usr/bin/apt*", "/etc/ld.so.cache")
		for _, l := range []string{"/bin", "/lib", "/lib64", "/sbin"} {
			os.Remove(r + l)
		}
	}
	db := func(t *testing.T, r string) {
		os.MkdirAll(r+"/var/backups", 0o755)
		b, err := os.ReadFile(r + "/var/lib/dpkg/status")
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(r+"/var/backups/dpkg.status.0", b, 0o644)
		junk(t, r, "/var/lib/dpkg/status", "/var/lib/dpkg/status-old", "/var/lib/dpkg/info/bash.md5sums", "/etc/apt/sources.list")
		os.RemoveAll(r + "/usr/share/keyrings")
	}
	for name, fs := range map[string][]func(*testing.T, string){"Kernel": {kernel}, "boot_leer": {boot}, "Module": {modules}, "Grundsystem": {base},
		"Paketliste": {db}, "alles": {boot, modules, base, db}} {
		fs := fs
		t.Run(name, func(t *testing.T) {
			r := filepath.Join(filepath.Dir(src), "zerstoert-"+name)
			if err := os.Mkdir(r, 0o755); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if b, _ := os.ReadFile("/proc/mounts"); strings.Contains(string(b), r+"/") {
					t.Fatal("noch eingehängt, Kopie bleibt liegen")
				}
				os.RemoveAll(r)
			}()
			if out, err := exec.Command("cp", "-a", src+"/.", r).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			mine := r + "/home/meine-datei"
			os.WriteFile(mine, []byte("wichtig"), 0o600)
			os.WriteFile(r+"/etc/hostname", []byte("mein-rechner\n"), 0o644)
			for _, f := range fs {
				f(t, r)
			}
			before := snapshot(t, r)
			res, err := RepairDebian(r, Options{Arch: "amd64", Now: time.Now(), Log: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Remains) > 0 {
				t.Fatalf("danach noch kaputt: %s", strings.Join(res.Remains, "\n"))
			}
			if out, err := exec.Command("chroot", r, "/bin/bash", "-c", "dpkg --audit && apt-get --version").CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "apt ") {
				t.Errorf("%v %s", err, out)
			}
			for f, want := range map[string]string{mine: "wichtig", r + "/etc/hostname": "mein-rechner\n"} {
				if b, _ := os.ReadFile(f); string(b) != want {
					t.Errorf("%s: %q", f, b)
				}
			}
			if name == "Kernel" { // hier läuft alles über die Sicherung, also muss der alte Stand genau zurückkommen
				if _, err := Undo(r, res.Backup, ""); err != nil {
					t.Fatal(err)
				}
				old := map[string]bool{}
				for _, l := range strings.Split(before, "\n") {
					old[l] = true
				}
				for _, l := range strings.Split(snapshot(t, r), "\n") {
					if !old[l] {
						t.Errorf("nach dem Zurücknehmen anders: %.150s", l)
					}
					delete(old, l)
				}
				for l := range old {
					t.Errorf("nach dem Zurücknehmen weg: %.150s", l)
				}
			}
		})
	}
}
