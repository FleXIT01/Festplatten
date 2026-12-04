package app

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt cert export: Inventarnummer, Seriennummer, Ergebnis und Stufe als CSV (Excel) und JSON; ein manipuliertes
// Zertifikat erscheint nur als „ungültig“, ohne seinen (unbelegten) Inhalt.
func TestCertExport(t *testing.T) {
	dir := t.TempDir()
	mustOK(t, "wipe", "sim:ata:export1", "--method", "zero", "--cert-dir", dir, "--asset", "INV-2026-0042", "--customer", "Gemeinde Linz")
	mustOK(t, "wipe", "sim:nvme:export2", "--method", "zero", "--cert-dir", dir)
	certs, _ := filepath.Glob(filepath.Join(dir, "*zertifikat*.json"))
	if len(certs) != 2 {
		t.Fatalf("%d Zertifikate", len(certs))
	}
	b, _ := os.ReadFile(certs[0])
	os.WriteFile(filepath.Join(dir, "falsch-zertifikat.json"), bytes.Replace(b, []byte("ERFOLGREICH"), []byte("FEHLGESCHLAGEN"), 1), 0o644)

	csvOut := filepath.Join(t.TempDir(), "liste.csv")
	out := mustOK(t, "cert", "export", dir, "--out", csvOut)
	if !strings.Contains(out, "2 Zertifikate exportiert") || !strings.Contains(out, "1 Datei(en) mit ungültiger Signatur") {
		t.Fatalf("Ausgabe:\n%s", out)
	}
	raw, _ := os.ReadFile(csvOut)
	if !bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		t.Fatal("CSV ohne BOM (Excel erkennt UTF-8 sonst nicht)")
	}
	r := csv.NewReader(bytes.NewReader(raw[3:]))
	r.Comma = ';'
	rows, err := r.ReadAll()
	if err != nil || len(rows) != 4 {
		t.Fatalf("%d Zeilen (%v)", len(rows), err)
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	var asset, invalid int
	for _, row := range rows[1:] {
		switch {
		case strings.HasPrefix(row[col["Signatur"]], "ungültig"):
			invalid++
			if row[col["Seriennummer"]] != "" || row[col["Ergebnis"]] != "" {
				t.Fatal("Inhalt eines ungültigen Zertifikats exportiert")
			}
		case row[col["Inventarnr."]] == "INV-2026-0042":
			asset++
			if row[col["Kunde"]] != "Gemeinde Linz" || row[col["Ergebnis"]] != "ERFOLGREICH" || row[col["Seriennummer"]] == "" || row[col["Stufe (NIST 800-88)"]] != "Clear" {
				t.Fatalf("Zeile: %q", row)
			}
		}
	}
	if asset != 1 || invalid != 1 {
		t.Fatalf("Inventarnr. %d, ungültig %d", asset, invalid)
	}

	jsOut := filepath.Join(t.TempDir(), "liste.json")
	mustOK(t, "cert", "export", certs[0], certs[1], "--out", jsOut)
	var recs []certRecord
	jb, _ := os.ReadFile(jsOut)
	if err := json.Unmarshal(jb, &recs); err != nil || len(recs) != 2 {
		t.Fatalf("JSON: %v (%d)\n%s", err, len(recs), jb)
	}
	for _, x := range recs {
		if x.Signature != "gültig" || x.CertificateID == "" || x.SizeBytes == 0 || x.Fingerprint == "" {
			t.Fatalf("Eintrag: %+v", x)
		}
	}
	if out := mustOK(t, "cert", "export", certs[0], "--out", "-"); !strings.Contains(out, "Datei;Signatur;Zertifikat") {
		t.Fatalf("Standardausgabe:\n%s", out)
	}
}
