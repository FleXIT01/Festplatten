package app

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// TestOSErkennung: Laufwerk mit EFI-Startpartition und einer Windows- und einer Linux-Partition
// (FAT32 mit den echten Systemdateien) – fpt os muss alle drei richtig benennen und nichts ändern.
func TestOSErkennung(t *testing.T) {
	img := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(img, make([]byte, 192<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "part", "create-table", img, "gpt")
	for _, l := range []string{"EFI", "WINDOWS", "LINUX"} {
		mustOK(t, "part", "add", img, "--size", "48M", "--format", "fat32", "--label", l)
	}
	f, err := os.OpenFile(img, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := openRead(img, false)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := part.Read(dev)
	dev.Close()
	if err != nil || len(tb.Partitions) != 3 {
		t.Fatalf("%v %+v", err, tb)
	}
	hive := func(n string) []byte {
		g, err := os.Open(filepath.Join("..", "winreg", "testdata", n+".gz"))
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		z, _ := gzip.NewReader(g)
		b, _ := io.ReadAll(z)
		return b
	}
	content := []map[string][]byte{
		{"EFI/Microsoft/Boot/bootmgfw.efi": []byte("MZ"), "EFI/BOOT/BOOTX64.EFI": []byte("MZ")},
		{"Windows/System32/config/SOFTWARE": hive("SOFTWARE"), "Windows/System32/config/SYSTEM": hive("SYSTEM")},
		{"etc/os-release": []byte("NAME=\"Debian GNU/Linux\"\nVERSION_ID=\"12\"\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\n"), "etc/hostname": []byte("werkstatt\n")},
	}
	for i, p := range tb.Partitions {
		w, err := fsx.NewFATWriter(f, int64(p.StartLBA)*int64(tb.SectorSize))
		if err != nil {
			t.Fatal(err)
		}
		for path, b := range content[i] {
			segs := strings.Split(filepath.ToSlash(filepath.Dir(path)), "/")
			for j := range segs {
				_ = w.Mkdir(strings.Join(segs[:j+1], "/"))
			}
			if err := w.WriteFile(path, bytes.NewReader(b), int64(len(b))); err != nil {
				t.Fatal(path, err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	before, _ := os.ReadFile(img)

	out := mustOK(t, "os", img)
	for _, want := range []string{"EFI-Startpartition", "Windows Boot Manager", "Windows 11 Pro 23H2 (Build 22631.4610)", "BUERO-PC-07",
		"Debian GNU/Linux 12 (bookworm)", "werkstatt", "Auf dem Laufwerk: Windows 11 Pro 23H2 (Build 22631.4610) · Debian GNU/Linux 12 (bookworm)"} {
		if !strings.Contains(out, want) {
			t.Errorf("fehlt %q:\n%s", want, out)
		}
	}
	var parts []osPart
	if err := json.Unmarshal([]byte(mustOK(t, "os", img, "--json")), &parts); err != nil || len(parts) != 3 {
		t.Fatalf("%v %+v", err, parts)
	}
	if len(parts[1].Systems) != 1 || parts[1].Systems[0].Family != "windows" || parts[2].Systems[0].Family != "linux" {
		t.Fatalf("%+v", parts)
	}
	if out := mustOK(t, "os", img, "--part", "3"); strings.Contains(out, "Windows") || !strings.Contains(out, "Debian") {
		t.Fatalf("--part 3:\n%s", out)
	}
	if code, out := runFpt(t, "os", img, "--part", "9"); code == 0 || !strings.Contains(out, "gibt es nicht") {
		t.Fatalf("--part 9: %d %s", code, out)
	}
	if after, _ := os.ReadFile(img); !bytes.Equal(before, after) {
		t.Fatal("fpt os hat das Laufwerk verändert")
	}
	// leeres Laufwerk
	empty := filepath.Join(t.TempDir(), "leer.img")
	os.WriteFile(empty, make([]byte, 8<<20), 0o644)
	if out := mustOK(t, "os", empty); !strings.Contains(out, "Kein Betriebssystem gefunden") {
		t.Fatalf("leer:\n%s", out)
	}
}

func TestCountSame(t *testing.T) {
	got := strings.Join(countSame([]string{"macOS 15", "Windows 11", "macOS 15"}), " · ")
	if got != "macOS 15 (2×) · Windows 11" {
		t.Fatal(got)
	}
}
