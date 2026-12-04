package app

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Vorschau für den Löschdialog: nur „wipe“, Rechtestufe gilt wie beim Auftrag, Schnell-Löschen braucht keine.
func TestGUIWipePlanEndpoint(t *testing.T) {
	s := &guiServer{jobs: map[string]*job{}, rights: "retten"}
	for _, c := range []struct {
		body string
		code int
		want string
	}{
		{`{"args":["clone","a","b"]}`, 400, "ungültige Anfrage"},
		{`{"args":["wipe"]}`, 400, "ungültige Anfrage"},
		{`{"args":["wipe","/dev/sdz","--quick"]}`, 200, `"lines":[]`},
		{`{"args":["wipe","/dev/sdz"],"env":{"FPT_LANG":"en"}}`, 403, "not allowed"},
	} {
		w := httptest.NewRecorder()
		s.wipePlanLines(w, httptest.NewRequest("POST", "/api/wipe-plan", strings.NewReader(c.body)))
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %q, erwartet %d mit %q", c.body, w.Code, w.Body.String(), c.code, c.want)
		}
	}
	out := "  sim:ata:x  67 MB\n    Laufwerksart: Festplatte (HDD)\n    Vorgehen:     überschreiben\n    Geschätzte Dauer: unter 1 min\n» Geschätzte Gesamtdauer: bis 2 min\n» Nur Vorschau (--plan)\n"
	if got := strings.Join(planLines(out), "|"); got != "Laufwerksart: Festplatte (HDD)|Vorgehen:     überschreiben|Geschätzte Dauer: unter 1 min|Geschätzte Gesamtdauer: bis 2 min" {
		t.Fatalf("Zeilen: %q", got)
	}
}
