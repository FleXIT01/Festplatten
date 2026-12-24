package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hpaSim legt ein Laufwerk mit verstecktem Bereich an, in dem noch Daten stehen.
func hpaSim(t *testing.T, dev string) *simHandle {
	t.Helper()
	t.Setenv("FPT_SIM", "1")
	releaseSimsAfter(t)
	d, _ := openSim(dev)
	h := d.(simHandle)
	h.SetRaw(bytes.Repeat([]byte("GEHEIM! "), len(h.Raw())/8))
	return &h
}

// allCerts liefert alle Zertifikate eines Ordners aneinandergehängt; leer, wenn es keine gibt.
func allCerts(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var all []byte
	for _, f := range files {
		b, _ := os.ReadFile(f)
		all = append(all, b...)
	}
	return string(all)
}

// Ein entfernter versteckter Bereich ist für das Betriebssystem erst nach dem Neuanstecken sichtbar. Bis dahin
// darf fpt nicht behaupten, ihn gelöscht zu haben; danach muss er wirklich leer sein.
func TestHPAErstNachNeuanstecken(t *testing.T) {
	for _, c := range []struct{ dev, cmd string }{{"sim:ata:hpa:nohw:w", "wipe"}, {"sim:ata:hpa:c", "clean"}} {
		t.Run(c.cmd, func(t *testing.T) {
			h := hpaSim(t, c.dev)
			args := []string{c.cmd, c.dev, "--cert-dir", ""}
			if c.cmd == "wipe" {
				args = append(args, "--method", "zero", "--remove-hpa")
			} else {
				args = append(args, "--keep-table")
			}
			dir := t.TempDir()
			args[3] = dir
			code, out := runFpt(t, args...)
			if code == 0 || !strings.Contains(out, "neu anstecken") {
				t.Errorf("Exit %d, erwartet Abbruch mit Hinweis aufs Neuanstecken:\n%s", code, out)
			}
			if c := allCerts(t, dir); strings.Contains(c, "ERFOLGREICH") {
				t.Error("Zertifikat „ERFOLGREICH“, obwohl der versteckte Bereich nicht gelöscht ist")
			}
			if !bytes.Contains(h.Raw()[:4096], []byte("GEHEIM!")) {
				t.Error("vor dem Neuanstecken schon geschrieben")
			}
			h.Replug()
			mustOK(t, args...)
			if i := bytes.Index(h.Raw(), []byte("GEHEIM!")); i >= 0 {
				t.Errorf("nach dem zweiten Lauf stehen bei %d noch alte Daten", i)
			}
		})
	}
}

// Lässt sich der versteckte Bereich nicht entfernen, überschreibt clean den sichtbaren Teil, nennt das Ergebnis
// aber nicht erfolgreich.
func TestCleanHPAGesperrt(t *testing.T) {
	h := hpaSim(t, "sim:ata:hpalock:c")
	dir := t.TempDir()
	code, out := runFpt(t, "clean", "sim:ata:hpalock:c", "--keep-table", "--cert-dir", dir)
	raw := h.Raw()
	if bytes.Contains(raw[:len(raw)-64*512], []byte("GEHEIM!")) || !bytes.Contains(raw, []byte("GEHEIM!")) {
		t.Fatal("Versuchsaufbau: sichtbarer Teil nicht leer oder versteckter Teil verändert")
	}
	if code == 0 || strings.Contains(out, "vollständig überschrieben und sauber") {
		t.Errorf("Exit %d, versteckter Bereich verschwiegen:\n%s", code, out)
	}
	if c := allCerts(t, dir); !strings.Contains(c, `"result": "TEILWEISE"`) {
		t.Error("Zertifikat ohne „TEILWEISE“")
	}
}
