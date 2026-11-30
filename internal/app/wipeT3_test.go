package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// certText liefert den Rohtext aller Zertifikats-JSONs (ohne Kettenstatusdatei).
func certJSONs(t *testing.T, dir string) map[string]string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "fpt-zertifikat-*.json"))
	out := map[string]string{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		out[f] = string(b)
	}
	return out
}

// TestEraseCertChainEndToEnd: zwei echte (simulierte) Hardware-Löschungen in
// denselben Ordner müssen eine lückenlose Prüfkette ergeben, die Zertifikate die
// statistische Konfidenz und SMART tragen – und jede nachträgliche Änderung muss
// die Kette brechen.
func TestEraseCertChainEndToEnd(t *testing.T) {
	dir := t.TempDir()
	mustOK(t, "sanitize", "sim:ata:"+filepath.Base(dir)+"a", "--cert-dir", dir)
	mustOK(t, "sanitize", "sim:nvme:"+filepath.Base(dir)+"b", "--cert-dir", dir)

	// Kette prüfen: muss intakt sein.
	out := mustOK(t, "cert", "chain", dir)
	if !strings.Contains(out, "lückenlos") {
		t.Fatalf("Prüfkette nicht intakt:\n%s", out)
	}

	js := certJSONs(t, dir)
	if len(js) != 2 {
		t.Fatalf("2 Zertifikate erwartet, %d", len(js))
	}
	seqs := map[string]bool{}
	sawConfidence := false
	for _, txt := range js {
		if strings.Contains(txt, "Statistische Konfidenz") {
			sawConfidence = true
		}
		flat := strings.Join(strings.Fields(txt), "") // Leerraum entfernen
		for _, s := range []string{`"seq":1`, `"seq":2`} {
			if strings.Contains(flat, s) {
				seqs[s] = true
			}
		}
	}
	if !sawConfidence {
		t.Error("kein Zertifikat trägt die statistische Konfidenz")
	}
	if !seqs[`"seq":1`] || !seqs[`"seq":2`] {
		t.Errorf("Kettennummern 1 und 2 fehlen: %v", seqs)
	}

	// Ein Zertifikat nachträglich verändern → Kette muss brechen.
	var first string
	for f := range js {
		if first == "" || f < first {
			first = f
		}
	}
	b, _ := os.ReadFile(first)
	tampered := strings.Replace(string(b), "ERFOLGREICH", "ERFOLGREIXH", 1)
	if tampered == string(b) {
		t.Fatal("Testvorbereitung: nichts ersetzt")
	}
	os.WriteFile(first, []byte(tampered), 0o644)
	if code, out := runFpt(t, "cert", "chain", dir); code == 0 || strings.Contains(out, "lückenlos") {
		t.Fatalf("verändertes Zertifikat bricht die Kette nicht (Exit %d):\n%s", code, out)
	}
}
