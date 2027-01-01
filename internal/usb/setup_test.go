package usb

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

func TestWindowsAnswerFile(t *testing.T) {
	full := WindowsSetup{SkipRequirements: true, LocalUser: "Max O'Neil", SkipPrivacy: true, NoBitLocker: true, Region: "de-at", ComputerName: "PC-Keller"}
	b, err := full.AnswerFile("amd64")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Settings []struct {
			Pass       string `xml:"pass,attr"`
			Components []struct {
				Name  string `xml:"name,attr"`
				Arch  string `xml:"processorArchitecture,attr"`
				Inner string `xml:",innerxml"`
			} `xml:"component"`
		} `xml:"settings"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	got := map[string]string{}
	for _, s := range doc.Settings {
		for _, c := range s.Components {
			got[s.Pass+"/"+c.Name] = c.Inner
			if c.Arch != "amd64" {
				t.Error("Prozessortyp fehlt")
			}
		}
	}
	for key, want := range map[string][]string{
		"windowsPE/Microsoft-Windows-Setup":               {"BypassTPMCheck", "BypassSecureBootCheck", "BypassRAMCheck", "<Key></Key>"},
		"specialize/Microsoft-Windows-Deployment":         {"BypassNRO", "PreventDeviceEncryption"},
		"specialize/Microsoft-Windows-Shell-Setup":        {"<ComputerName>PC-Keller</ComputerName>"},
		"oobeSystem/Microsoft-Windows-International-Core": {"0c07:00000407", "<UserLocale>de-AT</UserLocale>"},
		"oobeSystem/Microsoft-Windows-Shell-Setup":        {"<Name>Max O&#39;Neil</Name>", "<HideOnlineAccountScreens>true", "<ProtectYourPC>3", "/logonpasswordchg:yes", "W. Europe Standard Time"},
	} {
		for _, w := range want {
			if !strings.Contains(got[key], w) {
				t.Errorf("%s: %q fehlt in\n%s", key, w, got[key])
			}
		}
	}
	// Das Ziellaufwerk darf nie vorgegeben sein: Sonst löscht das Setup ohne Rückfrage.
	for _, bad := range []string{"DiskConfiguration", "WillWipeDisk", "InstallTo", "DiskID"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("Antwortdatei enthält %s", bad)
		}
	}
	one, err := WindowsSetup{SkipPrivacy: true}.AnswerFile("arm64")
	if err != nil || strings.Contains(string(one), "LabConfig") || strings.Contains(string(one), "LocalAccount") || strings.Contains(string(one), "specialize") {
		t.Errorf("nicht Gewähltes steht drin: %v\n%s", err, one)
	}
	for _, s := range []WindowsSetup{{LocalUser: "Administrator"}, {LocalUser: `a"b`}, {LocalUser: "a%PATH%"}, {LocalUser: strings.Repeat("x", 21)}, {LocalUser: "a."},
		{Region: "xx"}, {ComputerName: "12345"}, {ComputerName: "zu-langer-name-hier"}, {ComputerName: "ä"}, {ComputerName: "-a"}} {
		if s.Check() == nil {
			t.Errorf("%+v angenommen", s)
		}
	}
}

func testWinISO(t *testing.T) string {
	f, err := os.Open("../udf/testdata/win.iso.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	p := filepath.Join(t.TempDir(), "win.iso")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readStick(t *testing.T, d disk.Device, name string) string {
	tab, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fsx.ReadFATFile(d, int64(tab.Partitions[0].StartLBA)*512, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWindowsStickMitVoreinstellungen(t *testing.T) {
	ui.Quiet = true
	p := testWinISO(t)
	inf, err := InspectWindowsISO(p)
	if err != nil || inf.Arch != "amd64" || inf.Answers {
		t.Fatalf("%+v %v", inf, err)
	}
	for _, scheme := range []string{"mbr", "gpt"} {
		d := testutil.NewMemDisk(96 << 20)
		if _, err := MakeWindows(d, p, WindowsOptions{Scheme: scheme, Answers: []byte("<unattend/>")}); err != nil {
			t.Fatal(err)
		}
		tab, err := part.Read(d)
		if err != nil || tab.Kind != scheme {
			t.Fatalf("%s: %v %v", scheme, tab, err)
		}
		if got := readStick(t, d, "autounattend.xml"); got != "<unattend/>" {
			t.Errorf("%s: %q", scheme, got)
		}
	}
}

// TestRepairStick: Der Reparatur-Stick startet fpt und installiert nichts.
func TestRepairStick(t *testing.T) {
	ui.Quiet = true
	exe := filepath.Join(t.TempDir(), "fpt.exe")
	if err := os.WriteFile(exe, []byte("MZ programm"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (WindowsSetup{Repair: true, LocalUser: "x"}).Check(); err == nil {
		t.Error("Reparatur und Installation zugleich angenommen")
	}
	xml, err := WindowsSetup{Repair: true}.AnswerFile("amd64")
	if err != nil {
		t.Fatal(err)
	}
	for _, no := range []string{"ImageInstall", "DiskConfiguration", "ProductKey", "WillWipeDisk"} {
		if strings.Contains(string(xml), no) {
			t.Errorf("Antwortdatei enthält %s", no)
		}
	}
	m := regexp.MustCompile(`<Path>(.*)</Path>`).FindSubmatch(xml)
	if m == nil || len(m[1]) > 259 || !strings.Contains(string(m[1]), `%i:\fpt\reparatur.cmd`) { // mehr Zeichen erlaubt Setup nicht
		t.Fatalf("%s", xml)
	}
	d := testutil.NewMemDisk(96 << 20)
	if _, err := MakeWindows(d, testWinISO(t), WindowsOptions{Answers: xml, Repair: exe, RepairLang: "de"}); err != nil {
		t.Fatal(err)
	}
	tab, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := fsx.OpenFAT(d, int64(tab.Partitions[0].StartLBA)*512)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		if strings.HasPrefix(strings.ToLower(f.Path), "/fpt/") && !f.Dir {
			var b bytes.Buffer
			if err := fs.Recover(f, &b); err != nil {
				t.Fatal(err)
			}
			got[strings.ToLower(f.Path)] = b.String()
		}
	}
	if got["/fpt/fpt.exe"] != "MZ programm" || !strings.Contains(got["/fpt/reparatur.cmd"], "set FPT_LANG=de\r\n") || !strings.Contains(got["/fpt/reparatur.cmd"], "fpt.exe\" sysrepair --stick") {
		t.Errorf("%q", got)
	}
}

func TestPiSetup(t *testing.T) {
	ui.Quiet = true
	d := testutil.NewMemDisk(96 << 20)
	off, err := Reset(d, "bootfs")
	if err != nil {
		t.Fatal(err)
	}
	w, err := fsx.NewFATWriter(d, off)
	if err != nil {
		t.Fatal(err)
	}
	for n, c := range map[string]string{"user-data": "#cloud-config\n", "network-config": strings.Repeat("# alt\n", 3000), "cmdline.txt": "root=x rootwait\n", "config.txt": "bleibt"} {
		if err := w.WriteFile("/"+n, strings.NewReader(c), int64(len(c))); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	s := PiSetup{Hostname: "pi", User: "felix", Password: "sehr geheim", SSH: true, WiFi: `Netz "1"`, WiFiPass: "wlan kennwort", Region: "de-AT"}
	if err := ApplyPiSetup(d, s); err != nil {
		t.Fatal(err)
	}
	user, net := readStick(t, d, "user-data"), readStick(t, d, "network-config")
	for _, x := range []string{"hostname: \"pi\"", "- name: felix", "passwd: \"$6$", "ssh_pwauth: true", "[ systemctl, enable, --now, ssh ]", "layout: at"} {
		if !strings.Contains(user, x) {
			t.Errorf("user-data: %q fehlt\n%s", x, user)
		}
	}
	if !strings.Contains(net, `"Netz \"1\"":`) || !strings.Contains(net, "regulatory-domain: AT") {
		t.Errorf("network-config:\n%s", net)
	}
	if strings.Contains(user+net, "geheim") || strings.Contains(user+net, "wlan kennwort") {
		t.Error("Kennwort steht lesbar auf dem Stick")
	}
	if c := readStick(t, d, "cmdline.txt"); c != "root=x rootwait cfg80211.ieee80211_regdom=AT\n" {
		t.Errorf("cmdline.txt: %q", c)
	}
	if readStick(t, d, "config.txt") != "bleibt" {
		t.Error("andere Datei verändert")
	}
	if p, err := exec.LookPath("fsck.fat"); err == nil {
		img := filepath.Join(t.TempDir(), "fat.img")
		b := make([]byte, d.Size()-off)
		_, _ = d.ReadAt(b, off)
		_ = os.WriteFile(img, b, 0o600)
		if out, err := exec.Command(p, "-n", img).CombinedOutput(); err != nil {
			t.Errorf("fsck.fat: %v\n%s", err, out)
		}
	}
	for _, bad := range []PiSetup{{User: "felix"}, {User: "Felix", Password: "12345678"}, {User: "root", Password: "12345678"}, {SSH: true}, {WiFi: "x"},
		{WiFi: "x", WiFiPass: "kurz", Region: "de-AT"}, {SSHKey: "abc", User: "a", Password: "12345678"}, {Hostname: "a b"}, {Region: "zz"}} {
		if bad.Check() == nil {
			t.Errorf("%+v angenommen", bad)
		}
	}
	leer := testutil.NewMemDisk(96 << 20)
	if _, err := Reset(leer, "x"); err != nil {
		t.Fatal(err)
	}
	if ApplyPiSetup(leer, s) == nil {
		t.Error("Abbild ohne cloud-init angenommen")
	}
}

func TestResetArten(t *testing.T) {
	ui.Quiet = true
	for _, o := range []ResetOptions{{"DATEN", "fat32", "gpt"}, {"DATEN", "exfat", "mbr"}, {"DATEN", "exfat", "gpt"}, {"Daten Linux", "ext4", "gpt"}, {"d", "ext4", "mbr"}} {
		d := testutil.NewMemDisk(96 << 20)
		off, err := ResetAs(d, o)
		if err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		tab, err := part.Read(d)
		if err != nil || tab.Kind != o.Scheme || len(tab.Partitions) != 1 {
			t.Fatalf("%+v: %v", o, err)
		}
		if o.FS == "ext4" {
			_, err = fsx.OpenExt(d, off)
		} else {
			_, err = fsx.OpenFAT(d, off)
		}
		if err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
	for _, o := range []ResetOptions{{"x", "ntfs", "mbr"}, {"x", "fat32", "apm"}, {"viel zu langer name", "fat32", "mbr"}} {
		if o.Check(1<<30) == nil {
			t.Errorf("%+v angenommen", o)
		}
	}
	if (ResetOptions{"x", "exfat", "mbr"}).Check(3<<40) == nil {
		t.Error("MBR über 2 TB angenommen")
	}
}

func TestPersistenzMenue(t *testing.T) {
	casper := persistenceOf([]*fsx.FileEntry{{Path: "/casper/filesystem.squashfs"}})
	live := persistenceOf([]*fsx.FileEntry{{Path: "/live/filesystem.squashfs"}})
	for _, c := range []struct {
		p        *Persistence
		in, want string
		n        int
	}{
		{casper, "    linux  /casper/vmlinuz  --- quiet splash\n", "    linux /casper/vmlinuz persistent ---    \n", 1},
		{casper, "\tlinux\t/casper/vmlinuz file=/cdrom/preseed/x.seed maybe-ubiquity quiet splash ---\r\n", "\tlinux /casper/vmlinuz file=/cdrom/preseed/x.seed maybe-ubiquity persistent ---\r\n", 1},
		{casper, "linux /casper/vmlinuz\n", "linux /casper/vmlinuz\n", 0},
		{casper, "linux /casper/vmlinuz persistent\n", "linux /casper/vmlinuz persistent\n", 1},
		{casper, "linux16 /boot/memtest quiet splash\ninitrd /casper/initrd\n", "linux16 /boot/memtest quiet splash\ninitrd /casper/initrd\n", 0},
		{live, "  append boot=live components quiet splash", "  append boot=live components persistence ", 1},
	} {
		got, n := c.p.menu(c.in)
		if len(got) != len(c.in) || n != c.n || c.n == 0 && got != c.in {
			t.Errorf("%q → %q (%d)", c.in, got, n)
		}
		if strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(c.want), " ") {
			t.Errorf("%q\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	if persistenceOf([]*fsx.FileEntry{{Path: "/images/pxeboot/vmlinuz"}}) != nil {
		t.Error("Fedora erkannt")
	}
}

// Ein nachgebautes Debian-Live-ISO: Menü, Prüfsummen, Partition und alte Einträge der Tabelle.
func TestPersistenzStick(t *testing.T) {
	xo, err := exec.LookPath("xorriso")
	if err != nil {
		t.Skip("xorriso fehlt")
	}
	dir := t.TempDir()
	cfg := "menuentry \"Live\" {\n  linux /live/vmlinuz boot=live components quiet splash findiso=${iso_path}\n}\n"
	for n, c := range map[string]string{"live/filesystem.squashfs": "hsqs", "boot/grub/grub.cfg": cfg, "md5sum.txt": md5Hex([]byte("hsqs")) + "  ./live/filesystem.squashfs\n" + md5Hex([]byte(cfg)) + "  ./boot/grub/grub.cfg\n"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, "x", n)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, "x", n), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	iso := filepath.Join(dir, "x.iso")
	if out, err := exec.Command(xo, "-as", "mkisofs", "-quiet", "-R", "-J", "-o", iso, filepath.Join(dir, "x")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, _ := os.ReadFile(iso)
	copy(b[446:], []byte{0x80, 0, 1, 0, 0, 0xFE, 0xFF, 0xFF, 64, 0, 0, 0, 0, 4, 0, 0}) // Debian: aktiver Eintrag vom Typ 0
	b[510], b[511] = 0x55, 0xAA
	p := filepath.Join(dir, "stick.img")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(b)
	if err := f.Truncate(1300 << 20); err != nil {
		t.Skip(err)
	}
	f.Close()
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := AddPersistence(d, int64(len(b)), 5<<30); err == nil {
		t.Error("mehr Platz als vorhanden angenommen")
	}
	n, err := AddPersistence(d, int64(len(b)), 0)
	if err != nil || n < MinPersistence {
		t.Fatal(n, err)
	}
	s0 := make([]byte, 512)
	_, _ = d.ReadAt(s0, 0)
	if !bytes.Equal(s0[446:462], b[446:462]) || s0[462+4] != 0x83 {
		t.Errorf("Tabelle: % x", s0[446:510])
	}
	off := (int64(len(b)) + part.Align - 1) / part.Align * part.Align
	ext, err := fsx.OpenExt(d, off)
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := ext.List(false, nil); len(l) == 0 {
		t.Error("persistence.conf fehlt")
	}
	i, err := fsx.OpenISO9660(d, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	l, _ := i.List(false, nil)
	for _, e := range l {
		if !e.Dir {
			var o bytes.Buffer
			_ = i.Recover(e, &o)
			got[strings.TrimPrefix(e.Path, "/")] = o.String()
		}
	}
	if !strings.Contains(got["boot/grub/grub.cfg"], " persistence") || !strings.Contains(got["md5sum.txt"], md5Hex([]byte(got["boot/grub/grub.cfg"]))) {
		t.Errorf("%q", got)
	}
}
