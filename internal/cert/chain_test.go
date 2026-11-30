package cert

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write3 legt drei verkettete Zertifikate in dir an und gibt ihre JSON-Pfade zurück.
func write3(t *testing.T, dir string) []string {
	t.Helper()
	t.Setenv("FPT_KEY_DIR", filepath.Join(dir, "key"))
	var jsons []string
	for i := 0; i < 3; i++ {
		p := NewPayload("disk-wipe", "fpt-test", "0.0")
		p.Device = &DeviceSection{Serial: "SN" + string(rune('A'+i)), Size: 1000}
		p.Result = "ERFOLGREICH"
		files, err := WriteChained(dir, p)
		if err != nil {
			t.Fatalf("WriteChained %d: %v", i, err)
		}
		if p.Chain == nil || p.Chain.Seq != i+1 {
			t.Fatalf("Seq %d erwartet, bekam %+v", i+1, p.Chain)
		}
		jsons = append(jsons, files[0])
	}
	return jsons
}

func TestChainIntact(t *testing.T) {
	dir := t.TempDir()
	write3(t, dir)
	entries, intact, err := VerifyChain(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if !intact {
		t.Fatalf("Kette sollte unverändert sein: %+v", entries)
	}
	if len(entries) != 3 {
		t.Fatalf("3 Glieder erwartet, %d", len(entries))
	}
	for i, e := range entries {
		if e.Seq != i+1 || !e.SigOK || e.Problem != "" {
			t.Errorf("Glied %d fehlerhaft: %+v", i, e)
		}
	}
}

func TestChainTamperBreaks(t *testing.T) {
	dir := t.TempDir()
	jsons := write3(t, dir)
	// Inhalt des zweiten Zertifikats verändern (Serial), Signatur stimmt dann nicht mehr.
	b, _ := os.ReadFile(jsons[1])
	tampered := strings.Replace(string(b), "SNB", "SNX", 1)
	if tampered == string(b) {
		t.Fatal("Testvorbereitung: Ersetzung griff nicht")
	}
	os.WriteFile(jsons[1], []byte(tampered), 0o644)

	_, intact, err := VerifyChain(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if intact {
		t.Fatal("verändertes Zertifikat müsste die Kette brechen")
	}
}

func TestChainMissingLinkBreaks(t *testing.T) {
	dir := t.TempDir()
	jsons := write3(t, dir)
	// Mittleres Glied entfernen → Lücke in der laufenden Nummer.
	if err := os.Remove(jsons[1]); err != nil {
		t.Fatal(err)
	}
	entries, intact, err := VerifyChain(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if intact {
		t.Fatal("fehlendes Glied müsste als Lücke erkannt werden")
	}
	// Das dritte (Seq 3) muss als Lücke/Bruch markiert sein.
	found := false
	for _, e := range entries {
		if e.Seq == 3 && e.Problem != "" {
			found = true
		}
	}
	if !found {
		t.Errorf("Lücke bei Nr. 3 nicht gemeldet: %+v", entries)
	}
}

// TestChainDigestStable: der Kettenhash hängt nur am signierten Payload, nicht
// an der Einrückung der Datei.
func TestChainDigestStable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_KEY_DIR", filepath.Join(dir, "key"))
	p := NewPayload("disk-wipe", "fpt-test", "0.0")
	p.Result = "ERFOLGREICH"
	key, _ := LoadOrCreateKey()
	env, _ := Sign(p, key)
	d1 := Digest(env)
	// neu einrücken und erneut hashen
	var pretty []byte
	pretty, _ = json.MarshalIndent(env, "", "    ")
	var env2 Envelope
	json.Unmarshal(pretty, &env2)
	if Digest(&env2) != d1 {
		t.Fatal("Digest darf nicht von der JSON-Einrückung abhängen")
	}
}
