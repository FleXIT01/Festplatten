package winreg

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"testing"
)

// Die Testdateien sind mit hivexsh (libhivex) erzeugt, also mit einem fremden Werkzeug – nicht mit
// Code aus diesem Paket. SOFTWARE hat 1501 Unterschlüssel unter „Microsoft“ (mehrstufige Listen).
func load(t testing.TB, name string) []byte {
	f, err := os.Open("testdata/" + name + ".gz")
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

func TestSoftware(t *testing.T) {
	h, err := Open(load(t, "SOFTWARE"))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(h.Key("Microsoft").Subkeys()); n != 1501 {
		t.Errorf("Unterschlüssel: %d, erwartet 1501", n)
	}
	k := h.Key(`microsoft\windows nt\CURRENTVERSION`)
	if k == nil {
		t.Fatal("CurrentVersion nicht gefunden")
	}
	for name, want := range map[string]string{"ProductName": "Windows 10 Pro", "DisplayVersion": "23H2", "CurrentBuild": "22631", "EditionID": "Professional", "UBR": "4610"} {
		if got := k.String(name); got != want {
			t.Errorf("%s = %q, erwartet %q", name, got, want)
		}
	}
	if v, ok := k.Uint("InstallDate"); !ok || v != 0x65a0b8c0 {
		t.Errorf("InstallDate = %x %v", v, ok)
	}
	if h.Key(`Microsoft\Gibtsnicht`) != nil || k.String("Fehlt") != "" {
		t.Error("nicht vorhandene Einträge gefunden")
	}
}

func TestSystem(t *testing.T) {
	h, err := Open(load(t, "SYSTEM"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := h.Key("Select").Uint("Current"); v != 1 {
		t.Errorf("Select\\Current = %d", v)
	}
	if got := h.Key(`ControlSet001\Control\ComputerName\ComputerName`).String("ComputerName"); got != "BUERO-PC-07" {
		t.Errorf("ComputerName = %q", got)
	}
}

func TestKaputt(t *testing.T) {
	if _, err := Open([]byte("regf")); err == nil {
		t.Error("zu kurze Datei angenommen")
	}
	b := load(t, "SOFTWARE")
	for _, off := range []int{0x24, 0x1000 + 0x20, 0x1000 + 0x40, len(b) / 2} {
		c := bytes.Clone(b)
		for i := off; i < off+64 && i < len(c); i++ {
			c[i] = 0xff
		}
		if h, err := Open(c); err == nil {
			_ = h.Key(`Microsoft\Windows NT\CurrentVersion`).String("ProductName")
		}
	}
}

func FuzzHive(f *testing.F) {
	f.Add(load(f, "SYSTEM"))
	f.Fuzz(func(t *testing.T, b []byte) {
		h, err := Open(b)
		if err != nil {
			return
		}
		for _, k := range h.Root().Subkeys() {
			_ = k.Name()
			for _, v := range k.Values() {
				_ = v.String()
			}
			for _, s := range k.Subkeys() {
				_ = s.Name()
			}
		}
		_ = h.Key(`ControlSet001\Control\ComputerName\ComputerName`).String("ComputerName")
	})
}

func TestNilSchluessel(t *testing.T) {
	var k *Key
	if k.String("x") != "" || k.Subkey("y") != nil || k.Name() != "" {
		t.Error("nil-Schlüssel")
	}
	if _, ok := k.Uint("z"); ok {
		t.Error("nil-Schlüssel Uint")
	}
}
