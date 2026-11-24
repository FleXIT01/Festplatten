package usb

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

func TestMakeWindowsFromUDF(t *testing.T) {
	ui.Quiet = true
	f, err := os.Open("../udf/testdata/win.iso.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(f)
	iso, _ := io.ReadAll(zr)
	f.Close()
	p := filepath.Join(t.TempDir(), "win.iso")
	os.WriteFile(p, iso, 0o644)
	inf, err := InspectWindowsISO(p)
	if err != nil || !inf.BIOS || !inf.UEFI || inf.Image != "sources/install.wim" || inf.NeedsSplit {
		t.Fatalf("%+v %v", inf, err)
	}
	d := testutil.NewMemDisk(96 << 20)
	res, err := MakeWindows(d, p, WindowsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.BIOS || res.Parts != 0 {
		t.Fatalf("%+v", res)
	}
	tab, err := part.Read(d)
	if err != nil || len(tab.Partitions) != 1 || !tab.Partitions[0].Bootable {
		t.Fatalf("Partitionstabelle: %v", err)
	}
	fs, err := fsx.OpenFAT(d, int64(tab.Partitions[0].StartLBA)*512)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := fs.List(false, nil)
	got := map[string]*fsx.FileEntry{}
	for _, f := range files {
		got[strings.ToLower(f.Path)] = f
	}
	for _, want := range []string{"/bootmgr", "/efi/boot/bootx64.efi", "/sources/install.wim", "/ordner mit leerzeichen/unterordner/grün.txt"} {
		f := got[want]
		if f == nil {
			t.Fatalf("%s fehlt auf dem Stick", want)
		}
		var b bytes.Buffer
		fs.Recover(f, &b)
		if want == "/bootmgr" && b.String() != "bootmgr-dummy\n" {
			t.Fatalf("Inhalt %q", b.String())
		}
	}
	if _, err := InspectWindowsISO("windows_test.go"); err == nil {
		t.Fatal("Nicht-ISO akzeptiert")
	}
}
