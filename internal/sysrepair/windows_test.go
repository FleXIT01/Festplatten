package sysrepair

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/bcd"
	"github.com/flexit01/festplatten/internal/winreg"
)

// program baut ein kleinstes Windows-Programm mit einer „Signatur“, in der die Prüfsumme steht.
func program(fill byte) []byte {
	b := make([]byte, 0x400)
	le := binary.LittleEndian
	copy(b, "MZ")
	le.PutUint32(b[0x3C:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	le.PutUint16(b[0x84:], 0x8664)
	le.PutUint16(b[0x98:], 0x20b)
	for i := 0x200; i < 0x400; i++ {
		b[i] = fill
	}
	dir := 0x98 + 0x90
	h := sha256.New()
	h.Write(b[:0x98+0x40])
	h.Write(b[0x98+0x44 : dir])
	h.Write(b[dir+8:])
	le.PutUint32(b[dir:], uint32(len(b)))
	le.PutUint32(b[dir+4:], 64)
	return append(append(b, make([]byte, 32)...), h.Sum(nil)...)
}

func hive(t *testing.T, path string, f func(root *winreg.Node)) []byte {
	t.Helper()
	root := &winreg.Node{Name: "ROOT"}
	f(root)
	b, err := winreg.Build(root, path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fakeWindows(t *testing.T) string {
	dir := os.Getenv("FPT_FAKE_WINDOWS") // für ein Testlaufwerk
	if dir == "" {
		dir = t.TempDir()
	}
	files := map[string][]byte{
		"Boot/EFI/bootmgfw.efi": program(1), "Boot/EFI/bootmgr.efi": program(2), "Boot/EFI/memtest.efi": program(3),
		"Boot/EFI/de-DE/bootmgfw.efi.mui": []byte("deutsch"), "Boot/EFI/boot.pnd.stl": []byte("wartet"),
		"Boot/EFI_EX/bootmgfw_EX.efi": program(4), "Boot/Fonts/wgl4_boot.ttf": []byte("alt"), "Boot/Fonts_EX/wgl4_boot_EX.ttf": []byte("neu"),
		"Boot/PCAT/bootmgr": []byte("bootmgr"), "Boot/PCAT/bootnxt": []byte("1"), "Boot/PCAT/memtest.exe": program(5),
		"System32/winload.efi": program(6), "System32/winload.exe": program(6), "System32/ntoskrnl.exe": program(7), "System32/hal.dll": program(8), "System32/ntdll.dll": program(9),
		"System32/config/SOFTWARE": hive(t, "SOFTWARE", func(r *winreg.Node) {
			r.Child("Microsoft").Child("Windows NT").Child("CurrentVersion").Values = []winreg.Value{
				{Name: "ProductName", Type: winreg.RegSZ, Data: winreg.UTF16("Windows 10 Pro")}, {Name: "CurrentBuild", Type: winreg.RegSZ, Data: winreg.UTF16("26100")}}
		}),
		"System32/config/SYSTEM": hive(t, "SYSTEM", func(r *winreg.Node) {
			r.Child("Select").Values = []winreg.Value{{Name: "Current", Type: winreg.RegDWORD, Data: []byte{2, 0, 0, 0}}}
			r.Child("ControlSet002").Child("Control").Child("MUI").Child("UILanguages").Child("de-DE")
		}),
	}
	for f, b := range files {
		p := filepath.Join(dir, "WINDOWS", f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestWindowsBootName: Ein Windows für ARM sucht UEFI unter einem anderen Namen als eines für Intel und AMD.
func TestWindowsBootName(t *testing.T) {
	for pe, want := range map[uint16]string{0x8664: "bootx64.efi", 0xAA64: "bootaa64.efi", 0x014C: "bootia32.efi"} {
		dir := fakeWindows(t)
		for _, f := range []string{"EFI/bootmgfw.efi", "EFI_EX/bootmgfw_EX.efi"} {
			b := program(1)
			binary.LittleEndian.PutUint16(b[0x84:], pe)
			if err := os.WriteFile(filepath.Join(dir, "WINDOWS", "Boot", f), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		w := &WinBoot{Dir: t.TempDir(), UEFI: true, Systems: []WinRoot{{Dir: dir}}}
		l, err := w.bootFiles()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for f := range l {
			if strings.HasPrefix(f, "/efi/boot/") {
				got = append(got, strings.TrimPrefix(f, "/efi/boot/"))
			}
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%#x: %v statt %s", pe, got, want)
		}
	}
}

func TestWindowsRepair(t *testing.T) {
	win, esp := bcd.Partition{Disk: bcd.GUID{1}, Part: bcd.GUID{2}}, bcd.Partition{Disk: bcd.GUID{1}, Part: bcd.GUID{3}}
	sys := ReadWinRoot(fakeWindows(t), win)
	if sys.Name != "Windows 11" || sys.Lang != "de-DE" || sys.CA23 {
		t.Fatalf("%+v", sys)
	}
	if f := sys.KernelFaults(true); len(f) > 0 {
		t.Error(f)
	}
	for _, uefi := range []bool{true, false} {
		w := &WinBoot{Dir: t.TempDir(), UEFI: uefi, Where: esp, Systems: []WinRoot{sys}}
		other := filepath.Join(w.Dir, "EFI", "ubuntu", "grubx64.efi")
		os.MkdirAll(filepath.Dir(other), 0o755)
		os.WriteFile(other, []byte("fremd"), 0o600)
		fix := func(want int) *Txn {
			t.Helper()
			f, err := w.Faults()
			if err != nil || len(f) != want {
				t.Fatalf("UEFI %v: %v %v", uefi, f, err)
			}
			x, err := Begin(w.Dir, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Repair(x, time.Now(), t.Logf); err != nil {
				t.Fatal(err)
			}
			if err := x.Close(); err != nil {
				t.Fatal(err)
			}
			if f, err := w.Faults(); err != nil || len(f) > 0 {
				t.Fatalf("danach: %v %v", f, err)
			}
			return x
		}
		fix(2) // alles fehlt
		fix(0) // zweimal darf nichts mehr ändern
		if b, _ := os.ReadFile(other); string(b) != "fremd" {
			t.Error("fremdes Startprogramm verändert")
		}
		p := w.existing(w.storePath())
		old, _ := os.ReadFile(w.Dir + p)

		// geklont: Das Menü zeigt auf das alte Laufwerk
		w.Systems[0].Where.Disk[5] = 9
		w.Where.Disk[5] = 9
		os.WriteFile(w.Dir+p+".LOG1", []byte("alt"), 0o600)
		x := fix(1)
		if _, err := os.Stat(w.Dir + p + ".LOG1"); err == nil {
			t.Error("altes Protokoll liegt noch da")
		}
		if _, err := Undo(w.Dir, x.Dir, ""); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(w.Dir + p); !bytes.Equal(b, old) {
			t.Error("Zurücknehmen stellt das alte Menü nicht wieder her")
		}
		fix(1)

		// ein Bit gekippt
		f := w.Dir + "/efi/microsoft/boot/bootmgfw.efi"
		if uefi {
			f, _ = fold(w.Dir, "/efi/microsoft/boot/bootmgfw.efi")
		} else {
			f = w.Dir + "/bootmgr"
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b[len(b)/2] ^= 1
		os.WriteFile(f, b, 0o600)
		fix(1)
		w.Systems[0].Where, w.Where = win, esp
	}
}

// TestRealWindows prüft an echten Startdateien: FPT_WIN=C:\ und FPT_ESP=S:\ (von bcdboot frisch angelegt, entbehrlich).
func TestRealWindows(t *testing.T) {
	win, esp := os.Getenv("FPT_WIN"), os.Getenv("FPT_ESP")
	if win == "" || esp == "" {
		t.Skip("FPT_WIN und FPT_ESP nicht gesetzt")
	}
	w := &WinBoot{Dir: esp, UEFI: os.Getenv("FPT_BIOS") == ""}
	b, err := readFold(esp, w.storePath(), 1<<24)
	if err != nil {
		if f := os.Getenv("FPT_BCD"); f != "" { // Windows hält das Original offen
			b, err = os.ReadFile(f)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := bcd.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	w.Where = *s.Boot
	sys := ReadWinRoot(win, *s.Entries[0].Where)
	w.Systems = []WinRoot{sys}
	t.Logf("%+v", sys)
	files, err := w.bootFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range files {
		for _, f := range l {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if isProgram(f) && PEState(b) != nil {
				t.Errorf("%s: %v", f, PEState(b))
			}
		}
	}
	if bad, err := w.fileFaults(files); err != nil || len(bad) > 0 {
		t.Errorf("frisch von Windows angelegt, trotzdem bemängelt: %v %v", bad, err)
	}
	if os.Getenv("FPT_KAPUTT") != "" {
		for _, f := range []string{w.storePath(), "/EFI/Microsoft/Boot/bootmgfw.efi", "/EFI/Boot/bootx64.efi", "/bootmgr"} {
			if full, err := fold(esp, f); err == nil {
				if err := os.Remove(full); err != nil {
					t.Fatal(err)
				}
			}
		}
		if f, err := w.Faults(); err != nil || len(f) != 2 {
			t.Fatalf("%v %v", f, err)
		}
		x, err := Begin(esp, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Repair(x, time.Now(), t.Logf); err != nil {
			t.Fatal(err)
		}
		if err := x.Close(); err != nil {
			t.Fatal(err)
		}
		if f, err := w.Faults(); err != nil || len(f) > 0 {
			t.Fatalf("nach der Reparatur: %v %v", f, err)
		}
	}
	for _, f := range sys.KernelFaults(w.UEFI) {
		if !strings.Contains(f, "Registry") || runtime.GOOS != "windows" { // das laufende Windows hält sie offen
			t.Error(f)
		}
	}
}
