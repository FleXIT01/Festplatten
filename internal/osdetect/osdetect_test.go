package osdetect

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
)

// fakeFS ist ein Dateisystem im Speicher (Pfad → Inhalt); Pfade mit „/“ am Ende sind Ordner.
type fakeFS struct {
	files map[string][]byte
	del   map[string]bool
}

func (f *fakeFS) Kind() string { return "fake" }

func (f *fakeFS) List(bool, func(int64, int64)) ([]*fsx.FileEntry, error) {
	var out []*fsx.FileEntry
	for p, b := range f.files {
		if strings.HasSuffix(p, "/") {
			out = append(out, &fsx.FileEntry{Path: "/" + strings.TrimSuffix(p, "/"), Dir: true})
			continue
		}
		out = append(out, &fsx.FileEntry{Path: "/" + p, Name: filepath.Base(p), Size: int64(len(b)), Deleted: f.del[p]})
	}
	return out, nil
}

func (f *fakeFS) Recover(e *fsx.FileEntry, w io.Writer) error {
	_, err := w.Write(f.files[strings.TrimPrefix(e.Path, "/")])
	return err
}

func hive(t testing.TB, name string) []byte {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "winreg", "testdata", name+".gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func inspect(t *testing.T, files map[string][]byte) []Result {
	t.Helper()
	r, err := Inspect(&fakeFS{files: files})
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowseFS(files)
	q, err := Inspect(b)
	if err != nil || !reflect.DeepEqual(names(q), names(r)) {
		t.Errorf("gezielt %q, mit der ganzen Liste %q (%v)", names(q), names(r), err)
	}
	if b.listed {
		t.Error("gezielte Erkennung hat die ganze Liste gelesen")
	}
	return r
}

func names(rs []Result) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%+v", r))
	}
	sort.Strings(out)
	return out
}

func detail(r Result, k string) string {
	for _, d := range r.Details {
		if d.K == k {
			return d.V
		}
	}
	return ""
}

func TestWindows(t *testing.T) {
	r := inspect(t, map[string][]byte{
		"Windows/System32/config/SOFTWARE": hive(t, "SOFTWARE"),
		"Windows/System32/config/SYSTEM":   hive(t, "SYSTEM"),
		"Windows/System32/ntoskrnl.exe":    []byte("MZ"),
	})
	if len(r) != 1 || r[0].Family != "windows" {
		t.Fatalf("%+v", r)
	}
	// Build 22631 → Windows 11, obwohl ProductName „Windows 10 Pro“ lautet
	if got := r[0].Title(); got != "Windows 11 Pro 23H2 (Build 22631.4610)" {
		t.Fatalf("Titel %q", got)
	}
	for k, want := range map[string]string{"Edition": "Professional", "Installiert am": "12.01.2024", "Computername": "BUERO-PC-07"} {
		if got := detail(r[0], k); got != want {
			t.Errorf("%s = %q, erwartet %q", k, got, want)
		}
	}
	if detail(r[0], "Ordner") != "" {
		t.Error("Windows liegt im Wurzelordner – kein „Ordner“ erwartet")
	}
}

func TestWindowsKaputteRegistry(t *testing.T) {
	r := inspect(t, map[string][]byte{
		"Windows/System32/config/SOFTWARE": []byte("kaputt"),
		"Windows/System32/ntoskrnl.exe":    []byte("MZ"),
	})
	if len(r) != 1 || r[0].Name != "Windows" || detail(r[0], "Hinweis") == "" {
		t.Fatalf("%+v", r)
	}
	// ohne Kernel und mit kaputter Registry: kein Windows behaupten
	if r := inspect(t, map[string][]byte{"Windows/System32/config/SOFTWARE": []byte("kaputt")}); len(r) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestLinuxVerweisUndSubvolume(t *testing.T) {
	osr := []byte("NAME=\"Ubuntu\"\nVERSION=\"24.04.1 LTS (Noble Numbat)\"\nID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n")
	r := inspect(t, map[string][]byte{
		"etc/os-release":                       []byte("../usr/lib/os-release"), // Symlink-Ziel
		"usr/lib/os-release":                   osr,
		"etc/hostname":                         []byte("buero-laptop\n"),
		"boot/vmlinuz-6.8.0-45-generic":        []byte("k"),
		"boot/vmlinuz-6.8.0-49-generic":        []byte("k"),
		"lib/modules/6.8.0-49-generic/x.ko":    []byte("m"),
		"@home/etc/os-release":                 []byte("NAME=Fremd\n"), // zu tief? nein: 1 Ordner – eigenes System
		"a/b/c/etc/os-release":                 []byte("NAME=ZuTief\n"),
		"usr/share/doc/x/etc/os-release-kopie": []byte("NAME=Nein\n"),
	})
	var names []string
	for _, x := range r {
		names = append(names, x.Title())
	}
	if len(r) != 2 || r[0].Title() != "Ubuntu 24.04.1 LTS" || r[1].Name != "Fremd" {
		t.Fatalf("%q", names)
	}
	if detail(r[0], "Rechnername") != "buero-laptop" || detail(r[0], "Kernel") != "6.8.0-45-generic, 6.8.0-49-generic" {
		t.Fatalf("%+v", r[0].Details)
	}
	if detail(r[1], "Ordner") != "/@home" {
		t.Fatalf("%+v", r[1].Details)
	}
}

func TestMacOS(t *testing.T) {
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>BuildID</key><string>ABC</string>
	<key>ProductBuildVersion</key><string>24C101</string>
	<key>ProductCopyright</key><string>1983-2024 Apple Inc.</string>
	<key>ProductName</key><string>macOS</string>
	<key>ProductUserVisibleVersion</key><string>15.2</string>
	<key>ProductVersion</key><string>15.2</string>
</dict></plist>`
	// Preboot-Volume: <UUID>/System/Library/CoreServices/…
	r := inspect(t, map[string][]byte{"0A1B2C3D-UUID/System/Library/CoreServices/SystemVersion.plist": []byte(plist)})
	if len(r) != 1 || r[0].Family != "macos" || r[0].Title() != "macOS Sequoia 15.2 (Build 24C101)" {
		t.Fatalf("%+v", r)
	}
	old := strings.NewReplacer("macOS", "Mac OS X", "15.2", "10.13.6", "24C101", "17G66").Replace(plist)
	r = inspect(t, map[string][]byte{"System/Library/CoreServices/SystemVersion.plist": []byte(old)})
	if len(r) != 1 || r[0].Title() != "Mac OS X High Sierra 10.13.6 (Build 17G66)" {
		t.Fatalf("%+v", r)
	}
}

func TestAndroidEFIWinRE(t *testing.T) {
	r := inspect(t, map[string][]byte{
		"system/build.prop": []byte("ro.build.version.release=14\nro.build.display.id=AP2A.240905.003\nro.product.model=Pixel 7\n"),
	})
	if len(r) != 1 || r[0].Title() != "Android 14" || detail(r[0], "Gerät") != "Pixel 7" {
		t.Fatalf("%+v", r)
	}
	r = inspect(t, map[string][]byte{
		"EFI/Microsoft/Boot/bootmgfw.efi": []byte("x"),
		"EFI/ubuntu/shimx64.efi":          []byte("x"),
		"EFI/BOOT/BOOTX64.EFI":            []byte("x"),
		"EFI/fremd/x.efi":                 []byte("x"),
	})
	if len(r) != 1 || r[0].Family != "boot" || detail(r[0], "Starteinträge") != "Standard-Bootloader, Ubuntu, Windows Boot Manager, fremd" {
		t.Fatalf("%+v", r)
	}
	r = inspect(t, map[string][]byte{"Recovery/WindowsRE/Winre.wim": []byte("MSWIM")})
	if len(r) != 1 || r[0].Family != "recovery" {
		t.Fatalf("%+v", r)
	}
	// eigene /boot-Partition
	r = inspect(t, map[string][]byte{"vmlinuz-6.1.0-28-amd64": []byte("k"), "grub/grub.cfg": []byte("x")})
	if len(r) != 1 || detail(r[0], "Kernel") != "6.1.0-28-amd64" {
		t.Fatalf("%+v", r)
	}
}

func TestNichtsUndGeloescht(t *testing.T) {
	if r := inspect(t, map[string][]byte{"Fotos/": nil, "Fotos/urlaub.jpg": []byte("x")}); len(r) != 0 {
		t.Fatalf("%+v", r)
	}
	// gelöschte Systemdateien zählen nicht (z. B. nach „formatiert und neu befüllt“)
	r, err := Inspect(&fakeFS{files: map[string][]byte{"etc/os-release": []byte("NAME=Alt\n")}, del: map[string]bool{"etc/os-release": true}})
	if err != nil || len(r) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

// FuzzInspect: beliebige Inhalte der gelesenen Systemdateien dürfen nie zum Absturz führen.
func FuzzInspect(f *testing.F) {
	f.Add([]byte("NAME=x\n"), []byte("<plist><key>ProductVersion</key><string>14.1</string></plist>"), []byte("regf"))
	f.Add(bytes.Repeat([]byte("="), 100), []byte("<key><string>"), hive(f, "SOFTWARE")[:4096])
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		_, _ = Inspect(&fakeFS{files: map[string][]byte{
			"etc/os-release":     a,
			"usr/lib/os-release": b,
			"System/Library/CoreServices/SystemVersion.plist": b,
			"system/build.prop":                a,
			"Windows/System32/config/SOFTWARE": c,
			"Windows/System32/config/SYSTEM":   c,
			"Windows/System32/ntoskrnl.exe":    a,
		}})
	})
}

// TestEchteRegistry läuft in der Windows-CI mit den Hives des laufenden Systems (reg save) und
// vergleicht mit den Werten, die Windows selbst meldet (FPT_HIVE_DIR, FPT_SOLL_*).
func TestEchteRegistry(t *testing.T) {
	dir := os.Getenv("FPT_HIVE_DIR")
	if dir == "" {
		t.Skip("nur in der Windows-CI (FPT_HIVE_DIR)")
	}
	sw, err := os.ReadFile(filepath.Join(dir, "SOFTWARE"))
	if err != nil {
		t.Fatal(err)
	}
	sy, err := os.ReadFile(filepath.Join(dir, "SYSTEM"))
	if err != nil {
		t.Fatal(err)
	}
	r := inspect(t, map[string][]byte{"Windows/System32/config/SOFTWARE": sw, "Windows/System32/config/SYSTEM": sy})
	if len(r) != 1 {
		t.Fatalf("%+v", r)
	}
	t.Logf("erkannt: %s %+v", r[0].Title(), r[0].Details)
	for _, want := range []string{os.Getenv("FPT_SOLL_NAME"), "(Build " + os.Getenv("FPT_SOLL_BUILD") + "." + os.Getenv("FPT_SOLL_UBR") + ")", os.Getenv("FPT_SOLL_VERSION")} {
		if !strings.Contains(r[0].Title(), want) {
			t.Errorf("Titel %q enthält nicht %q", r[0].Title(), want)
		}
	}
	for k, want := range map[string]string{"Edition": os.Getenv("FPT_SOLL_EDITION"), "Computername": os.Getenv("FPT_SOLL_COMPUTER"), "Architektur": "64-Bit (x64)"} {
		if got := detail(r[0], k); !strings.EqualFold(got, want) {
			t.Errorf("%s = %q, Windows meldet %q", k, got, want)
		}
	}
}

// browseFS ist ein fakeFS, das einzelne Ordner öffnen kann (Nummer = Platz in paths).
type browseFS struct {
	fakeFS
	paths  []string // "" ist die Wurzel
	dirs   map[string]bool
	listed bool
	broken string // dieser Ordner ist beschädigt
}

func newBrowseFS(files map[string][]byte) *browseFS {
	b := &browseFS{fakeFS: fakeFS{files: files}, paths: []string{""}, dirs: map[string]bool{"": true}, broken: "–"}
	for p := range files {
		full := strings.TrimSuffix(p, "/")
		b.paths = append(b.paths, full)
		b.dirs[full] = b.dirs[full] || strings.HasSuffix(p, "/")
		for d := filepath.Dir(full); d != "."; d = filepath.Dir(d) {
			if !b.dirs[d] {
				b.paths = append(b.paths, d)
				b.dirs[d] = true
			}
		}
	}
	return b
}

func (b *browseFS) List(live bool, p func(int64, int64)) ([]*fsx.FileEntry, error) {
	b.listed = true
	return b.fakeFS.List(live, p)
}

func (b *browseFS) Root() uint64 { return 0 }

func (b *browseFS) ReadDir(id uint64) ([]fsx.DirEntry, error) {
	dir := b.paths[id]
	if !b.dirs[dir] {
		return nil, fsx.ErrNoDir
	}
	if dir == b.broken {
		return nil, errors.New("beschädigt")
	}
	var out []fsx.DirEntry
	for i, p := range b.paths {
		if p == "" {
			continue
		}
		if d := filepath.Dir(p); d == dir || d == "." && dir == "" {
			out = append(out, fsx.DirEntry{Name: filepath.Base(p), ID: uint64(i), File: !b.dirs[p]})
		}
	}
	return out, nil
}

func (b *browseFS) File(id uint64, name, _ string) (*fsx.FileEntry, error) {
	p := b.paths[id]
	return &fsx.FileEntry{Path: "/" + p, Name: name, Size: int64(len(b.files[p])), Dir: b.dirs[p]}, nil
}

// Ist ein Ordner beschädigt und dadurch kein System zu finden, liest fpt doch die ganze Liste.
func TestGezieltBeschaedigt(t *testing.T) {
	b := newBrowseFS(map[string][]byte{"etc/os-release": []byte("ID=debian\nPRETTY_NAME=\"Debian 12\"\n"), "usr/bin/sh": nil})
	b.broken = "etc"
	r, err := Inspect(b)
	if err != nil || len(r) != 1 || !b.listed {
		t.Errorf("%+v, Liste gelesen: %v, %v", r, b.listed, err)
	}
}

// Systeme in Unterordnern: btrfs-Untervolumen, Sicherung, Windows.old, zwei Ebenen tief.
func TestGezieltUnterordner(t *testing.T) {
	rel := []byte("ID=arch\nPRETTY_NAME=\"Arch Linux\"\n")
	for _, dir := range []string{"", "@/", "sicherung/pc1/"} {
		if r := inspect(t, map[string][]byte{dir + "etc/os-release": rel, dir + "usr/lib/modules/6.1/vmlinuz": nil, "anderes/datei.txt": nil}); len(r) != 1 {
			t.Errorf("%q: %+v", dir, r)
		}
	}
}
