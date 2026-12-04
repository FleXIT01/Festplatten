package app

import (
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/tsa/tsatest"
)

// Löschen mit --tsa legt den RFC-3161-Zeitstempel neben das Zertifikat; cert verify prüft ihn mit.
func TestWipeWithTimestamp(t *testing.T) {
	a := tsatest.New()
	defer a.Close()
	dir := t.TempDir()
	out := mustOK(t, "wipe", "sim:ata:ts1", "--method", "zero", "--cert-dir", dir, "--tsa", a.URL())
	if !strings.Contains(out, "Zeitstempel (RFC 3161)") {
		t.Fatalf("kein Zeitstempel gemeldet:\n%s", out)
	}
	_, certFile := lastCert(t, dir)
	if _, err := os.Stat(tsrPath(certFile)); err != nil {
		t.Fatalf("keine .tsr neben dem Zertifikat: %v", err)
	}
	// Prüfen ohne Stammstelle: passt, aber Kette nicht bestätigt; mit --tsa-ca: gültig.
	out = mustOK(t, "cert", "verify", certFile)
	if !strings.Contains(out, "Zeitstempel passt zum Zertifikat") || !strings.Contains(out, "--tsa-ca") {
		t.Fatalf("verify ohne Stammstelle:\n%s", out)
	}
	ca := filepath.Join(t.TempDir(), "root.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.Root.Raw}), 0o644)
	out = mustOK(t, "cert", "verify", certFile, "--tsa-ca", ca)
	if !strings.Contains(out, "Zeitstempel GÜLTIG") {
		t.Fatalf("verify mit Stammstelle:\n%s", out)
	}
	// Ein fremder Zeitstempel (für eine andere Datei) neben dem Zertifikat fällt auf.
	other := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(other, []byte("anderes"), 0o644)
	if _, _, err := timestampCert(other, a.URL()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(tsrPath(other))
	os.WriteFile(tsrPath(certFile), b, 0o644)
	if code, out := runFpt(t, "cert", "verify", certFile); code == 0 || !strings.Contains(out, "passt nicht zur Datei") {
		t.Fatalf("fremder Zeitstempel angenommen (Exit %d):\n%s", code, out)
	}
}

// Ohne erreichbaren Dienst bleibt das Zertifikat gültig – nur der Zeitstempel fehlt (Warnung).
// Nachträglich holt „cert timestamp“ ihn; ungültige Zertifikate bekommen keinen.
func TestTimestampLaterAndUnreachable(t *testing.T) {
	dir := t.TempDir()
	out := mustOK(t, "wipe", "sim:ata:ts2", "--method", "zero", "--cert-dir", dir, "--tsa", "http://127.0.0.1:1/")
	if !strings.Contains(out, "Zeitstempel nicht erhalten") {
		t.Fatalf("keine Warnung:\n%s", out)
	}
	_, certFile := lastCert(t, dir)
	if _, err := os.Stat(tsrPath(certFile)); err == nil {
		t.Fatal(".tsr trotz Fehler angelegt")
	}
	a := tsatest.New()
	defer a.Close()
	t.Setenv("FPT_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	mustOK(t, "config", "set", "tsa", a.URL())
	out = mustOK(t, "cert", "timestamp", certFile) // Dienst aus den Einstellungen
	if !strings.Contains(out, ".tsr") {
		t.Fatalf("cert timestamp:\n%s", out)
	}
	if out := mustOK(t, "cert", "verify", certFile); !strings.Contains(out, "Zeitstempel passt zum Zertifikat") {
		t.Fatalf("verify:\n%s", out)
	}
	bad := filepath.Join(t.TempDir(), "kaputt.json")
	b, _ := os.ReadFile(certFile)
	os.WriteFile(bad, []byte(strings.Replace(string(b), "ERFOLGREICH", "ERFOLGREICH ", 1)), 0o644)
	n := a.Requests
	if code, out := runFpt(t, "cert", "timestamp", bad); code == 0 || a.Requests != n {
		t.Fatalf("ungültiges Zertifikat gestempelt (Exit %d, Anfragen %d→%d):\n%s", code, n, a.Requests, out)
	}
}
