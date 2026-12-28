package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/smart"
)

// Selbsttest mit Zusehen: Das Ergebnis des Laufwerks entscheidet, ob der Befehl gelingt.
func TestSelfTestWait(t *testing.T) {
	for _, kind := range []string{"ata", "nvme"} {
		for res, want := range map[byte]string{0: "", 1: "ohne Ergebnis", 7: "NICHT bestanden"} {
			s := ata.NewSimDrive(kind, 1<<20).Start()
			s.SelfTestResult = res
			if err := smartTest(s, "", true); err != nil {
				t.Errorf("%s: nie getestet: %v", kind, err)
			}
			for _, wait := range []func() error{
				func() error { return smartTest(s, "short", true) },
				func() error { return smartTest(s, "", true) }, // danach: Ergebnis vom letzten Mal
			} {
				err := wait()
				if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
					t.Errorf("%s Ergebnis %d: %v", kind, res, err)
				}
			}
			s.Close()
		}
	}
}

// Meldet das Laufwerk den Test nie als laufend, darf ein altes „bestanden“ nicht als Ergebnis gelten.
func TestSelfTestNotStarted(t *testing.T) {
	for _, kind := range []string{"ata", "nvme"} {
		s := ata.NewSimDrive(kind, 1<<20).Start()
		if err := smartTest(s, "short", true); err != nil {
			t.Fatal(err)
		}
		if err := watchSelfTest(s, kind == "nvme", true); err == nil || !strings.Contains(err.Error(), "unklar") {
			t.Errorf("%s: %v", kind, err)
		}
		s.Close()
	}
}

func TestJudgeSpeed(t *testing.T) {
	usb2, usb2alt, usb3 := disk.Link{Kind: "usb", MBs: 43, Best: "USB 3"}, disk.Link{Kind: "usb", MBs: 43, OldUSB2: true}, disk.Link{Kind: "usb", MBs: 460}
	pcie := disk.Link{Kind: "pcie", Name: "PCIe 3 x4", MBs: 3520, Best: "PCIe 4 x4"}
	for _, c := range []struct {
		kind string
		link disk.Link
		mbs  float64
		want string
		slow bool
	}{
		{"hdd", disk.Link{}, 150, "normal", false}, {"hdd", disk.Link{}, 30, "Langsamer als üblich", true},
		{"nvme", pcie, 3400, "Steckplatz bremst", true}, {"nvme", pcie, 1500, "normal", false}, // im Ruhezustand gemessene Leitung zählt nicht
		{"nvme", disk.Link{}, 7159, "normal", false}, {"nvme", disk.Link{}, 400, "Langsamer", true},
		{"ssd", disk.Link{Kind: "sata", Name: "SATA 3 Gbit/s", MBs: 280}, 265, "Anschluss bremst", true},
		{"ssd", disk.Link{Kind: "sata", MBs: 560}, 540, "normal", false},
		{"flash", usb2, 40, "USB-Anschluss bremst", true}, {"flash", usb2alt, 38, "nur USB 2", false}, {"flash", usb2, 20, "normal", false},
		{"flash", usb3, 3, "Sehr langsam", true}, {"usb-ssd", usb2, 41, "USB-Anschluss bremst", true}, {"usb-ssd", usb3, 440, "normal", false},
		{"raid-volume", disk.Link{}, 20, "", false}, {"unknown", disk.Link{}, 20, "", false},
	} {
		text, slow := judgeSpeed(driveKind{ID: c.kind, Name: "X"}, c.link, c.mbs)
		if slow != c.slow || !strings.Contains(text, c.want) || (c.want == "") != (text == "") {
			t.Errorf("%s %.0f MB/s an %+v: %q %v", c.kind, c.mbs, c.link, text, slow)
		}
	}
}

func TestCheckVerdict(t *testing.T) {
	ok, bad, slow := &diag.SampleResult{Points: 300}, &diag.SampleResult{Points: 9, Bad: []int64{0}}, &diag.SampleResult{Points: 300, Slow: []int64{1, 2, 3}}
	good := &smart.Report{Health: "GUT"}
	for name, c := range map[string]struct {
		sm     *smart.Report
		kind   string
		sample *diag.SampleResult
		bench  error
		want   string
	}{
		"gut": {good, "hdd", ok, nil, checkGood}, "ohne SMART": {nil, "usb-ssd", ok, nil, checkUnknown}, "Stick": {nil, "flash", ok, nil, checkGood},
		"Vorsicht": {&smart.Report{Health: "VORSICHT", Pending: 1}, "hdd", ok, nil, checkBackup}, "viele Defekte": {&smart.Report{Health: "VORSICHT", Pending: 120}, "hdd", ok, nil, checkReplace},
		"schlecht": {&smart.Report{Health: "SCHLECHT"}, "ssd", nil, nil, checkReplace}, "schlecht und langsam": {&smart.Report{Health: "SCHLECHT"}, "ssd", slow, nil, checkReplace},
		"unlesbar": {good, "hdd", bad, nil, checkReplace}, "Stick unlesbar": {nil, "flash", bad, nil, checkReplace}, "langsam": {good, "hdd", slow, nil, checkBackup},
		"Kabel": {&smart.Report{Health: "GUT", CRCErrors: 5}, "ssd", ok, nil, checkGood}, "Messung scheitert": {good, "ssd", ok, errors.New("x"), checkReplace},
	} {
		r := &checkResult{cl: driveKind{ID: c.kind}, Sample: c.sample, benchErr: c.bench}
		r.judge(c.sm)
		if r.Verdict != c.want || (checkError(r) != nil) != (c.want == checkReplace) {
			t.Errorf("%s: %s statt %s", name, r.Verdict, c.want)
		}
		if (c.want == checkBackup || c.want == checkReplace) && c.sm != nil && c.sm.Health == "GUT" && len(r.Reasons) == 0 {
			t.Errorf("%s: kein Grund genannt", name)
		}
	}
}

// Der Check liest nur und lehnt Partitionen und Images ab.
func TestCheckCommand(t *testing.T) {
	t.Setenv("FPT_SIM", "1")
	d, _ := openSim("sim:ata:checktest")
	before := make([]byte, d.Size())
	if err := disk.ReadFull(d, before, 0); err != nil {
		t.Fatal(err)
	}
	if err := cmdCheck([]string{"sim:ata:checktest"}); err != nil {
		t.Fatal(err)
	}
	after := make([]byte, len(before))
	if err := disk.ReadFull(d, after, 0); err != nil || string(after) != string(before) {
		t.Fatalf("Laufwerk verändert (%v)", err)
	}
	if err := cmdCheck([]string{"sim:nvme:worn:checktest"}); err == nil || !strings.Contains(err.Error(), "TAUSCHEN") {
		t.Errorf("verschlissen: %v", err)
	}
	if err := cmdCheck([]string{bigTemp(t, 80<<20)}); err == nil {
		t.Error("Image-Datei angenommen")
	}
	defer func(f func(string) bool) { disk.IsPartition = f }(disk.IsPartition)
	disk.IsPartition = func(string) bool { return true }
	if err := cmdCheck([]string{"sim:ata:checktest"}); err == nil {
		t.Error("Partition angenommen")
	}
}

func bigTemp(t *testing.T, size int64) string {
	p := filepath.Join(t.TempDir(), "a.img")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	return p
}
