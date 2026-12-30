package sysrepair

import (
	"os"
	"path/filepath"
	"testing"
)

// Ohne Internet darf fpt nur dann auf einen älteren Kernel umstellen, wenn der heil ist und sonst nichts kaputt.
func TestOlderKernelOffline(t *testing.T) {
	root := t.TempDir()
	put := func(p string, b []byte) {
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("/boot/vmlinuz-2.0-generic", []byte("Müll"))
	put("/boot/initrd.img-2.0-generic", []byte("Müll"))
	put("/lib/modules/2.0-generic/modules.dep", nil)
	d := &repair{Options: &Options{}, root: root}
	d.fam = &debian{repair: d}
	image := Damage{Pkg: &Installed{Name: "linux-image-2.0-generic"}}
	if d.useOlderKernel([]Damage{image}) {
		t.Error("es gibt keinen heilen Kernel")
	}
	if len(Kernels(root)) != 1 || Kernels(root)[0].OK() {
		t.Fatalf("%+v", Kernels(root))
	}
	var err error
	if d.txn, err = Begin(root, d.Now); err != nil {
		t.Fatal(err)
	}
	if err := d.hideBrokenKernels(); err != nil {
		t.Fatal(err)
	}
	if err := d.txn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root + "/boot/vmlinuz-2.0-generic"); err == nil || !d.newKernel {
		t.Error("der kaputte Kernel steht noch im Startmenü")
	}
	if _, err := Undo(root, d.txn.Dir, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(root + "/boot/vmlinuz-2.0-generic"); string(b) != "Müll" {
		t.Error("nicht zurückgekommen")
	}
}
