package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Was in „Was wolltest du tun?“ und „Was ist stattdessen passiert?“ steht, läuft durch denselben Filter wie die Ausgabe.
func TestReportNotes(t *testing.T) {
	sec := []string{"maxi-pc", "maxi"}
	lang := strings.Repeat("sehr ", 60) + "ENDE"
	head := reportNotes("de", "Fotos von /home/maxi/Scheidung/liste.pdf retten", "maxi-pc meldet SN: WD-WCC4E1234567\nMail an max@example.com\n"+lang, sec)
	for _, bad := range []string{"maxi", "Scheidung", "liste", "WCC4E1234567", "example.com"} {
		if strings.Contains(head, bad) {
			t.Errorf("enthält %q:\n%s", bad, head)
		}
	}
	for _, want := range []string{"**Was wolltest du tun?**\nFotos von ….pdf retten\n\n", "**Was ist stattdessen passiert?**\n", "ENDE"} {
		if !strings.Contains(head, want) {
			t.Errorf("ohne %q:\n%s", want, head)
		}
	}
	if h := reportNotes("en", "", "nothing happened", nil); h != "**What happened instead?**\nnothing happened\n\n" {
		t.Errorf("nur ein Feld: %q", h)
	}
	// beide leer: der bisherige Hinweis, genau so beginnt auch der Vorschlag
	leer := reportNotes("de", "  ", "\n", nil)
	_, body := jobReport("de", nil, nil, 0, func([]string) []string { return nil })
	if !strings.Contains(leer, "Was ist passiert?") || !strings.HasPrefix(body, leer) {
		t.Errorf("leer: %q\n%s", leer, body)
	}
}

// Die Oberfläche holt den gefilterten Kopf per POST.
func TestReportNotesPost(t *testing.T) {
	s := &guiServer{}
	w := httptest.NewRecorder()
	s.report(w, httptest.NewRequest(http.MethodPost, "/api/report?lang=de", strings.NewReader(`{"want":"sichern","got":"Datei /home/maxi/geheim.docx fehlt"}`)))
	var r map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err, w.Body.String())
	}
	if !strings.Contains(r["head"], "sichern") || strings.Contains(r["head"], "geheim") {
		t.Errorf("Kopf: %q", r["head"])
	}
	w = httptest.NewRecorder()
	s.report(w, httptest.NewRequest(http.MethodPost, "/api/report", strings.NewReader("kein JSON")))
	if w.Code != 400 {
		t.Errorf("Unsinn angenommen: %d", w.Code)
	}
}
