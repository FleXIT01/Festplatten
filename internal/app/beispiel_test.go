package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// sparseFake gibt size an und hat nur real Byte: Dahinter geht nichts, weder lesen noch schreiben. Belegt nur, was
// wirklich geschrieben wurde.
type sparseFake struct {
	*testutil.MemDisk
	size, real int64
	mu         sync.Mutex
	blocks     map[int64][]byte // je 512 Byte
}

func (f *sparseFake) Size() int64  { return f.size }
func (f *sparseFake) IsFile() bool { return false }

func (f *sparseFake) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > f.real {
		return 0, os.ErrDeadlineExceeded
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 0; i < len(p); i += 512 {
		n := copy(p[i:], f.blocks[off+int64(i)])
		for ; n < 512 && i+n < len(p); n++ {
			p[i+n] = 0
		}
	}
	return len(p), nil
}

func (f *sparseFake) WriteAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > f.real {
		return 0, os.ErrDeadlineExceeded
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 0; i < len(p); i += 512 {
		f.blocks[off+int64(i)] = append([]byte(nil), p[i:i+512]...)
	}
	return len(p), nil
}

// Ausgaben für die Bilder der Anleitung (scripts/demo/bilder.js): Laufwerks-Check und Fälschungstest an einem
// nachgebauten Stick, der 2 TB angibt und 32 GB speichert. Schreibt nur, wenn FPT_BEISPIEL eine Datei nennt.
func TestBeispielAusgaben(t *testing.T) {
	ziel := os.Getenv("FPT_BEISPIEL")
	if ziel == "" {
		t.Skip("nur für die Bilder der Anleitung")
	}
	t.Setenv("FPT_SIM", "1")
	defer func(p func(disk.Device) (*diag.FakeResult, error), yes bool, lang string) {
		probeRaw, ui.AssumeYes = p, yes
		ui.SetLang(lang)
	}(probeRaw, ui.AssumeYes, ui.Lang)
	ui.AssumeYes = true
	stick := func() *sparseFake {
		return &sparseFake{MemDisk: testutil.NewMemDisk(1 << 20), size: 2000e9, real: 32 << 30, blocks: map[int64][]byte{}}
	}
	probeRaw = func(disk.Device) (*diag.FakeResult, error) { return diag.ProbeRaw(stick()) }
	farben := regexp.MustCompile("\x1b\\[[0-9;]*[a-zA-Z]")
	zeilen := func(befehl, out string, err error) (z []string) {
		z = []string{"$ fpt " + befehl}
		for _, l := range strings.Split(farben.ReplaceAllString(strings.TrimRight(out, "\n"), ""), "\n") {
			if !strings.ContainsAny(l, "░█") { // der Balken steht in der Oberfläche darüber
				z = append(z, l)
			}
		}
		if err != nil {
			z = append(z, "✖ "+ui.TE(err.Error()))
		}
		return z
	}
	alle := map[string]map[string][]string{}
	for _, lang := range []string{"de", "en"} {
		ui.SetLang(lang)
		model := map[string]string{"de": "Beispiel-Stick (nachgebaut)", "en": "Example stick (simulated)"}[lang]
		inf := &disk.Info{Path: "/dev/sdk", Model: model, Transport: "usb", Removable: true, Size: 2000e9}
		var err error
		out := captureOutput(t, func() {
			var r *checkResult
			if r, err = runCheck(stick(), inf); err == nil {
				printCheck(r, inf)
				err = checkError(r)
			}
		})
		check := zeilen("check /dev/sdk", out, err)
		dir := t.TempDir()
		out = captureOutput(t, func() { err = cmdFake([]string{"--cert-dir", dir, "sim:ata:stick"}) })
		// cmdFake öffnet den simulierten Stick; im Bild soll überall derselbe erfundene stehen
		namen := strings.NewReplacer(dir+string(filepath.Separator), "/home/beispiel/fpt-Zertifikate/", "sim:ata:stick", "/dev/sdk",
			"67.11 MB", "2.00 TB", "FPT Simulated Stick", model, "SIM0000001", "BEISPIEL0001")
		fake := zeilen("fakecheck /dev/sdk", namen.Replace(out), err)
		alle[lang] = map[string][]string{"check": check, "fake": fake}
	}
	b, err := json.MarshalIndent(alle, "", " ")
	if err == nil {
		err = os.WriteFile(ziel, b, 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
}
