package sysrepair

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestBootFull: /boot ist voll, das Startarchiv des neuesten Kernels halb geschrieben (FPT_ZWEI_KERNEL=ORDNER mit einem
// Debian oder Ubuntu und zwei Kerneln, root, Netz).
func TestBootFull(t *testing.T) {
	src := os.Getenv("FPT_ZWEI_KERNEL")
	if src == "" || os.Getuid() != 0 {
		t.Skip("FPT_ZWEI_KERNEL nicht gesetzt oder nicht root")
	}
	r := filepath.Join(filepath.Dir(src), "zerstoert-voll")
	sh := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
	}
	if err := os.Mkdir(r, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if b, _ := os.ReadFile("/proc/mounts"); strings.Contains(string(b), r+"/") {
			t.Fatal("noch eingehängt, Kopie bleibt liegen")
		}
		os.RemoveAll(r)
	}()
	sh("cp", "-a", src+"/.", r)
	img := filepath.Join(t.TempDir(), "boot.img")
	sh("truncate", "-s", "110M", img)
	sh("mkfs.ext4", "-q", "-m", "0", img)
	mnt := t.TempDir()
	sh("mount", "-o", "loop", img, mnt)
	sh("sh", "-c", "mv "+r+"/boot/* "+mnt+"/")
	sh("umount", mnt)
	sh("mount", "-o", "loop", img, r+"/boot")
	defer sh("umount", r+"/boot")
	ks := Kernels(r)
	if len(ks) != 2 || !ks[0].OK() || !ks[1].OK() {
		t.Fatalf("erwartet zwei heile Kernel: %+v", ks)
	}
	b, err := os.ReadFile(r + ks[0].Initrd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r+ks[0].Initrd, b[:len(b)/3], 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(r + "/boot/initrd.img-" + ks[0].Version + ".new")
	if err != nil {
		t.Fatal(err)
	}
	for err == nil {
		_, err = f.Write(bytes.Repeat([]byte{1}, 4096))
	}
	f.Close()
	if f, err = os.Create(r + "/boot/fremd"); err != nil { // fremde Datei, die niemand anrühren darf
		t.Fatal(err)
	}
	f.Close()
	before := snapshot(t, r)
	m := &Mounted{Root: r, Where: map[string]*Volume{"/boot": {loop: true, Ident: Ident{Type: "ext4"}}, "/": {loop: true, Ident: Ident{Type: "ext4"}}}}
	if x := m.fullDisks(); len(x) == 0 || !strings.Contains(strings.Join(x, " "), "/boot") {
		t.Errorf("volles /boot nicht erkannt: %v", x)
	}
	res, err := RepairDebian(r, Options{Arch: "amd64", Now: time.Now(), Log: t.Logf, Mounted: m})
	if err != nil {
		t.Fatal(err)
	}
	if now := Kernels(r); len(now) != 1 || !now[0].OK() || now[0].Version != ks[0].Version {
		t.Errorf("%d Kernel, zuerst %+v", len(now), now[0])
	}
	if len(res.Remains) > 0 {
		t.Errorf("danach noch kaputt: %s", strings.Join(res.Remains, "\n"))
	}
	if _, err := os.Stat(r + "/boot/fremd"); err != nil {
		t.Error(err)
	}
	var s syscall.Statfs_t
	if err := syscall.Statfs(r+"/boot", &s); err != nil {
		t.Fatal(err)
	}
	t.Logf("frei: %d MB", int64(s.Bavail)*int64(s.Bsize)>>20)
	if _, err := Undo(r, res.Backup, ""); err != nil {
		t.Fatal(err)
	}
	old := map[string]bool{}
	for _, l := range strings.Split(before, "\n") {
		old[l] = true
	}
	for _, l := range strings.Split(snapshot(t, r), "\n") {
		if strings.HasPrefix(l, "var/log/dpkg.log ") { // das Protokoll darf behalten, was passiert ist
			continue
		}
		if !old[l] {
			t.Errorf("nach dem Zurücknehmen anders: %.150s", l)
		}
		delete(old, l)
	}
	for l := range old {
		if strings.HasPrefix(l, "var/log/dpkg.log ") {
			continue
		}
		t.Errorf("nach dem Zurücknehmen weg: %.150s", l)
	}
}
