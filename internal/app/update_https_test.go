package app

import (
	"fmt"
	"github.com/flexit01/festplatten/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Updates und Downloads nur über https (http nur für den eigenen Rechner), auch bei Weiterleitungen.
func TestUpdateOnlyHTTPS(t *testing.T) {
	for _, u := range []string{"http://example.com/latest", "ftp://x/y", "http://10.0.0.5/u", "file:///etc/passwd"} {
		if secureURL(u) == nil {
			t.Errorf("%s als sicher akzeptiert", u)
		}
	}
	for _, u := range []string{"https://api.github.com/x", "http://127.0.0.1:8080/x", "http://localhost/x"} {
		if err := secureURL(u); err != nil {
			t.Errorf("%s abgelehnt: %v", u, err)
		}
	}
	if _, err := checkUpdate("http://example.com/latest"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("Update-Abfrage über http: %v", err)
	}
	// Asset-Adressen über http werden ignoriert → keine Installation ohne https.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/umleitung" {
			http.Redirect(w, r, "http://example.com/fpt", http.StatusFound)
			return
		}
		w.Write([]byte(`{"tag_name":"v99.0.0","assets":[{"name":"SHA256SUMS.txt","browser_download_url":"http://example.com/SHA256SUMS.txt"}]}`))
	}))
	defer srv.Close()
	info, err := checkUpdate(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := info.assets["SHA256SUMS.txt"]; ok || info.Install {
		t.Errorf("http-Asset übernommen: %+v", info.assets)
	}
	// Weiterleitung von einer erlaubten Quelle auf http wird nicht verfolgt.
	if _, err := httpGet(srv.URL + "/umleitung"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("Weiterleitung auf http verfolgt: %v", err)
	}
	var c config.Config
	if err := c.Set("update-url", "http://example.com/u"); err == nil {
		t.Error("Update-URL mit http gespeichert")
	}
}

// Zu viele Abfragen vom selben Anschluss: verständliche Meldung statt „antwortete mit 403“.
func TestUpdateRateLimit(t *testing.T) {
	for _, code := range []int{403, 429} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		_, err := checkUpdate(srv.URL + "/api.github.com/latest")
		if err == nil || !strings.Contains(err.Error(), "in einer Stunde") {
			t.Errorf("%d von GitHub: %v", code, err)
		}
		_, err = checkUpdate(srv.URL + "/eigene-quelle")
		if err == nil || !strings.Contains(err.Error(), fmt.Sprint(code)) {
			t.Errorf("%d von eigener Quelle: %v", code, err)
		}
		srv.Close()
	}
}
