package bcd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/winreg"
)

func example() Config {
	win := Partition{Disk: GUID{1, 2, 3}, Part: GUID{4, 5, 6}}
	return Config{UEFI: true, Boot: Partition{Disk: GUID{1, 2, 3}, Part: GUID{7}}, Systems: []System{
		{Name: "Windows 11", Locale: "de-DE", Root: `\Windows`, Where: win, ID: GUID{1}, ResumeID: GUID{2}},
		{Name: "Windows 10", Locale: "de-DE", Root: `\Windows`, Where: Partition{MBR: true, Signature: 0x11223344, Offset: 1 << 40}, ID: GUID{3}, ResumeID: GUID{4}},
	}}
}

func TestBuild(t *testing.T) {
	b, err := Build(example(), time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	h, err := winreg.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	id := (GUID{1}).String()
	if id != "{00000001-0000-0000-0000-000000000000}" {
		t.Error(id)
	}
	m := h.Key(`Objects\` + bootmgr + `\Elements`)
	if got := m.Subkey("23000003").String("Element"); got != id {
		t.Errorf("Standard: %q", got)
	}
	if got := m.Subkey("24000001").String("Element"); got != id+", "+(GUID{3}).String() {
		t.Errorf("Reihenfolge: %q", got)
	}
	l := h.Key(`Objects\` + id + `\Elements`)
	if got := l.Subkey("12000002").String("Element"); got != `\Windows\system32\winload.efi` {
		t.Error(got)
	}
	v, _ := l.Subkey("21000001").Value("Element")
	if len(v.Data) != 0x58 || v.Data[0x20] != 4 || v.Data[0x38] != 1 {
		t.Errorf("% x", v.Data)
	}
	if _, err := Build(Config{}, time.Now()); err == nil {
		t.Error("ohne System darf es nicht gehen")
	}
}

// TestHivex: Ein fremdes Programm muss die Datei lesen und unverändert verstehen.
func TestHivex(t *testing.T) {
	if _, err := exec.LookPath("hivexsh"); err != nil {
		t.Skip("hivexsh fehlt")
	}
	b, err := Build(example(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "BCD")
	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}
	c := exec.Command("hivexsh", f)
	c.Stdin = strings.NewReader("ls\ncd Objects\nls\ncd " + bootmgr + "\\Elements\\12000004\nlsval\n")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, want := range []string{"Description\nObjects", bootmgr, hypervisor, `"Element"="Windows Boot Manager"`} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("%q fehlt in\n%s", want, out)
		}
	}
	if out, err := exec.Command("hivexml", f).CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
}

// TestDump zeigt den Inhalt eines echten Speichers (FPT_BCD=DATEI).
func TestDump(t *testing.T) {
	f := os.Getenv("FPT_BCD")
	if f == "" {
		t.Skip("FPT_BCD nicht gesetzt")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	h, err := winreg.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Kopf % x", b[:0x70])
	for _, v := range h.Key("Description").Values() {
		t.Logf("Description %s %d % x", v.Name, v.Type, v.Data)
	}
	for _, o := range h.Key("Objects").Subkeys() {
		typ, _ := o.Subkey("Description").Uint("Type")
		t.Logf("%s %08x", o.Name(), typ)
		for _, e := range o.Subkey("Elements").Subkeys() {
			v, _ := e.Value("Element")
			if v.Type == winreg.RegBinary {
				t.Logf("    %s % x", e.Name(), v.Data)
			} else {
				t.Logf("    %s %d %s", e.Name(), v.Type, v.String())
			}
		}
	}
}

// TestWriteExample legt einen Speicher für andere Programme ab (FPT_BCD_NEU=DATEI).
func TestWriteExample(t *testing.T) {
	f := os.Getenv("FPT_BCD_NEU")
	if f == "" {
		t.Skip("FPT_BCD_NEU nicht gesetzt")
	}
	b, err := Build(example(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
