package app

import (
	"strings"
	"testing"
)

// Fehlermeldung beim Verschlüsseln kommt in den Bericht (sonst weiß niemand, was los war) – ohne Namen, Pfade
// und ohne die übrige Ausgabe. Erfolgreiche Läufe und Befehle, die Kennwörter ausgeben, bleiben ganz ohne Ausgabe.
func TestReportEncryptError(t *testing.T) {
	lines := []string{"$ fpt encrypt /dev/sdb", "» Datei /home/anna/Geheime Akte.txt", "⚠ Hinweis zu Anna",
		"✖ „/home/anna/Geheime Akte.txt“: permission denied", "✖ Kennwort zu kurz – mindestens 8 Zeichen"}
	none := func([]string) []string { return nil }
	_, body := jobReport("de", []string{"encrypt", "/dev/sdb"}, lines, 1, none)
	if !strings.Contains(body, "Kennwort zu kurz") {
		t.Errorf("Fehlermeldung fehlt:\n%s", body)
	}
	for _, x := range []string{"anna", "Anna", "Akte", "Hinweis"} {
		if strings.Contains(body, x) {
			t.Errorf("%q im Bericht:\n%s", x, body)
		}
	}
	if _, body = jobReport("de", []string{"encrypt", "/dev/sdb"}, lines, 0, none); !strings.Contains(body, "Ausgabe weggelassen") {
		t.Errorf("Ausgabe bei Erfolg:\n%s", body)
	}
	if _, body = jobReport("de", []string{"crack", "/dev/sdb"}, lines, 1, none); strings.Contains(body, "Kennwort zu kurz") {
		t.Errorf("crack mit Ausgabe:\n%s", body)
	}
}

func TestJobEnvHiddenVaultPassword(t *testing.T) {
	if v, err := jobEnvVars(map[string]string{"FPT_KEY2": "x"}); err != nil || len(v) != 1 {
		t.Fatal(v, err)
	}
}
