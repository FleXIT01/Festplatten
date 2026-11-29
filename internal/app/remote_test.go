package app

import (
	"bufio"
	"crypto/tls"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Fernbedienung: HTTPS mit eigenem Zertifikat, Zugangsschlüssel, fremde Host-Angaben abgewiesen,
// QR-Code in der Ausgabe, „Beenden“ aus der Oberfläche beendet fpt.
func TestGUIRemote(t *testing.T) {
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "gui", "--remote", "--listen", "127.0.0.1:0", "--no-color")
	cmd.Env = append(os.Environ(), "FPT_TEST_MAIN=1", "FPT_NO_ELEVATE=1", "HOME="+t.TempDir())
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	re := regexp.MustCompile(`https://127\.0\.0\.1:(\d+)/\?t=([0-9a-f]+)`)
	sc := bufio.NewScanner(out)
	var url, token, all string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && sc.Scan() {
		l := sc.Text()
		all += l + "\n"
		if m := re.FindStringSubmatch(l); m != nil {
			url, token = m[0], m[2]
			break
		}
	}
	if url == "" {
		t.Fatalf("keine Adresse:\n%s", all)
	}
	if !strings.Contains(all, "▀") && !strings.Contains(all, "▄") {
		t.Errorf("kein QR-Code in der Ausgabe:\n%s", all)
	}
	go io.Copy(io.Discard, out)
	cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	base := url[:strings.Index(url, "/?t=")]
	get := func(path, host string) int {
		req, _ := http.NewRequest("GET", base+path, nil)
		if host != "" {
			req.Host = host
		}
		r, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := get("/?t="+token, ""); c != 200 {
		t.Fatalf("Oberfläche: %d", c)
	}
	if c := get("/api/info", ""); c != 401 {
		t.Fatalf("ohne Zugangsschlüssel: %d", c)
	}
	if c := get("/api/info?t="+token, "boese.example:443"); c != 403 {
		t.Fatalf("fremder Host angenommen: %d", c)
	}
	if c := get("/api/info?t="+token, ""); c != 200 {
		t.Fatalf("mit Zugangsschlüssel: %d", c)
	}
	// unverschlüsselt geht nicht
	if r, err := http.Get(strings.Replace(base, "https://", "http://", 1) + "/api/info?t=" + token); err == nil && r.StatusCode == 200 {
		t.Fatal("ohne TLS erreichbar")
	}
	req, _ := http.NewRequest("POST", base+"/api/quit?t="+token, nil)
	if r, err := cl.Do(req); err == nil {
		r.Body.Close()
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("fpt hat sich nach „Beenden“ nicht beendet")
	}
}
