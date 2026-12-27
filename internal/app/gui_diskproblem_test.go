package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDiskProblem(t *testing.T) {
	for _, g := range openErrors {
		for _, e := range g.errs {
			// so wie von os.Open und so wie internal/disk ihn unter Windows und macOS weitergibt
			for _, err := range []error{&os.PathError{Op: "open", Path: "x", Err: e}, fmt.Errorf("x öffnen: %v (mit sudo ausführen?)", e)} {
				if got := diskProblem(err); got != g.problem {
					t.Errorf("%v: %q, erwartet %q", err, got, g.problem)
				}
			}
		}
	}
	if got := diskProblem(errors.New("irgendwas")); got != "" {
		t.Errorf("unbekannt: %q", got)
	}
}

func TestDiskDetailNenntDenGrund(t *testing.T) {
	p := filepath.Join(t.TempDir(), "abgezogen")
	w := httptest.NewRecorder()
	(&guiServer{}).diskDetail(w, httptest.NewRequest(http.MethodGet, "/api/disk?path="+url.QueryEscape(p), nil))
	if w.Code != 400 || w.Header().Get("X-FPT-Grund") != "weg" || w.Body.Len() == 0 {
		t.Fatalf("Code %d, Grund %q, %s", w.Code, w.Header().Get("X-FPT-Grund"), w.Body)
	}
}
