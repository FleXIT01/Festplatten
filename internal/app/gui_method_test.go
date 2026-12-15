package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Zustandsändernde Aufrufe nehmen nur POST an – ein bloßer Link (GET, etwa aus Verlauf oder
// Vorschau) bricht keinen Auftrag ab und entfernt keinen.
func TestGUIZustandNurPOST(t *testing.T) {
	s := &guiServer{jobs: map[string]*job{}}
	for name, h := range map[string]http.HandlerFunc{"stop": s.stop, "forget": s.forget, "quit": s.quitH, "power": s.powerH, "restart": s.restartH, "run": s.run} {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", "/api/"+name+"?id=x", nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET /api/%s → %d, erwartet 405", name, w.Code)
		}
	}
}
