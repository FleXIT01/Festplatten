package bcd

import (
	"bytes"
	"fmt"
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

func elements(t *testing.T, b []byte) map[string]string {
	h, err := winreg.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, o := range h.Key("Objects").Subkeys() {
		typ, _ := o.Subkey("Description").Uint("Type")
		out[o.Name()] = fmt.Sprintf("%08x", typ)
		for _, e := range o.Subkey("Elements").Subkeys() {
			v, _ := e.Value("Element")
			out[o.Name()+" "+e.Name()] = fmt.Sprintf("%d % x", v.Type, v.Data)
		}
	}
	return out
}

// TestLikeWindows baut den Speicher von bcdboot nach und vergleicht jedes Element (FPT_BCD=DATEI).
func TestLikeWindows(t *testing.T) {
	f := os.Getenv("FPT_BCD")
	if f == "" {
		t.Skip("FPT_BCD nicht gesetzt")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Read(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Entries) != 1 || s.Boot == nil || s.Entries[0].Where == nil || !s.Entries[0].Windows {
		t.Fatalf("%+v", s)
	}
	e := s.Entries[0]
	h, _ := winreg.Open(b)
	id, _ := ParseGUID(e.ID)
	resume, ok := ParseGUID(h.Key(`Objects\` + e.ID + `\Elements\23000003`).String("Element"))
	if !ok {
		t.Fatal("Kennungen nicht lesbar")
	}
	mine, err := Build(Config{UEFI: strings.HasSuffix(e.Path, ".efi"), Boot: *s.Boot, Timeout: s.Timeout,
		Systems: []System{{Name: e.Name, Locale: e.Locale, Root: e.Root, Where: *e.Where, ID: id, ResumeID: resume}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want, got := elements(t, b), elements(t, mine)
	for k, v := range want {
		switch {
		case strings.HasSuffix(k, " 16000074"): // nur auf Wechseldatenträgern und Servern
		case strings.HasSuffix(k, " 16000020"), strings.HasSuffix(k, " 25000020"): // Server und Arbeitsplatz unterscheiden sich
		case got[k] != v:
			t.Errorf("%s: Windows %s, fpt %s", k, v, got[k])
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			t.Logf("nur bei fpt: %s %s", k, v)
		}
	}
}

func TestRead(t *testing.T) {
	b, err := Build(example(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Read(b)
	if err != nil {
		t.Fatal(err)
	}
	c := example()
	if len(s.Entries) != 2 || *s.Boot != c.Boot || *s.Entries[0].Where != c.Systems[0].Where || *s.Entries[1].Where != c.Systems[1].Where || s.Timeout != 30 ||
		s.Default != c.Systems[0].ID.String() || s.Entries[1].Name != "Windows 10" {
		t.Errorf("%+v", s)
	}
	if g, ok := ParseGUID(strings.ToUpper(bootmgr)); !ok || g.String() != bootmgr {
		t.Error(g)
	}
	if _, ok := ParseGUID("{9dea862c-5cdd-4e70-acc1-f32b344d479x}"); ok {
		t.Error("ungültige Kennung angenommen")
	}
}

func FuzzRead(f *testing.F) {
	b, err := Build(example(), time.Now())
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) { Read(b) })
}
