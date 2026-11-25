// Rauchtest für die grafische Oberfläche (läuft in der CI auf Windows, macOS
// und Linux): startet „fpt gui“ mit einem echten Browser im App-Modus
// (Edge/Chrome, unsichtbar per --headless=new), prüft, dass das Fenster die
// Oberfläche lädt, testet die Schnittstellen (Laufwerke, Dateiauswahl, Aufträge
// mit Fortschritt, Undelete-Suche als JSON) und schließt dann das Fenster –
// fpt muss sich daraufhin selbst beenden.
//
// Aufruf: go run ./scripts/guismoke PFAD/ZU/fpt
//
// GUISMOKE_MODE=noargs: fpt ohne Argumente und ohne Terminal starten (wie per
// Doppelklick bzw. als macOS-App) – die Oberfläche muss von selbst kommen.
// GUISMOKE_MODE=root: fpt als root starten, wie nach der Rechteanforderung
// (macOS-Administratordialog/pkexec) – das Fenster muss als Benutzer laufen.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// debugPort: freier Port für das Browser-Debugprotokoll (keine Kollision mit Altprozessen)
var debugPort = func() string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "9339"
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}()

func fail(f string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, "FEHLER: "+f+"\n", a...)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		fail("Aufruf: guismoke FPT-PROGRAMM")
	}
	exe, _ := filepath.Abs(os.Args[1])
	tmp, _ := os.MkdirTemp("", "guismoke-")
	defer os.RemoveAll(tmp)

	// Testdaten: FAT16-Abbild mit gelöschten Dateien
	img := filepath.Join(tmp, "fat16.img")
	gz, err := os.ReadFile("internal/fsx/testdata/fat16.img.gz")
	if err != nil {
		fail("Testdaten: %v", err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(gz))
	raw, _ := io.ReadAll(zr)
	os.WriteFile(img, raw, 0o644)

	// wie Puppeteer: keine Schlüsselbund-Abfrage (macOS), keine Hintergrund-Updates
	bargs := "--headless=new --remote-debugging-port=" + debugPort +
		" --use-mock-keychain --password-store=basic --disable-background-networking --disable-component-update"
	if runtime.GOOS == "linux" {
		bargs += " --no-sandbox" // CI-Container/AppArmor erlauben die Chrome-Sandbox oft nicht
	}
	env := []string{"FPT_BROWSER_ARGS=" + bargs, "FPT_NO_ELEVATE=1", "FPT_GUI_DEBUG=1", "HOME=" + tmp, "USERPROFILE=" + tmp}
	var cmd *exec.Cmd
	switch mode := os.Getenv("GUISMOKE_MODE"); mode {
	case "":
		cmd = exec.Command(exe, "gui", "--no-color")
		cmd.Env = append(os.Environ(), env...)
	case "noargs":
		fmt.Println("Modus: Start ohne Argumente (Doppelklick)")
		cmd = exec.Command(exe) // Standardeingabe: /dev/null bzw. NUL – kein Terminal
		cmd.Env = append(os.Environ(), env...)
	case "root":
		fmt.Println("Modus: als root wie nach der Rechteanforderung, Fenster als", os.Getenv("USER"))
		a := []string{"env", "-u", "SUDO_USER", "-u", "SUDO_UID", "-u", "SUDO_GID",
			"FPT_DESKTOP_USER=" + os.Getenv("USER"), fmt.Sprint("FPT_DESKTOP_UID=", os.Getuid()),
			fmt.Sprint("FPT_DESKTOP_GID=", os.Getgid()), "FPT_DESKTOP_HOME=" + tmp, "TMPDIR=/tmp", "PATH=" + os.Getenv("PATH")}
		if runtime.GOOS == "linux" {
			a = append(a, fmt.Sprint("PKEXEC_UID=", os.Getuid()))
		}
		a = append(append(a, env...), exe, "gui", "--no-color")
		cmd = exec.Command("sudo", append([]string{"-n"}, a...)...)
	default:
		fail("unbekannter GUISMOKE_MODE %q", mode)
	}
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		fail("Start: %v", err)
	}
	exited := make(chan error, 1)
	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		re := regexp.MustCompile(`http://127\.0\.0\.1:\d+/\?t=[0-9a-f]+`)
		for sc.Scan() {
			line := sc.Text()
			fmt.Println("fpt:", line)
			if m := re.FindString(line); m != "" {
				urlCh <- m
			}
		}
	}()
	go func() { exited <- cmd.Wait() }()
	var url string
	select {
	case url = <-urlCh:
	case err := <-exited:
		fail("fpt beendet vor dem Start: %v", err)
	case <-time.After(30 * time.Second):
		fail("keine Adresse von fpt gui")
	}
	base := url[:strings.Index(url, "/?t=")]
	token := url[strings.Index(url, "?t=")+3:]
	fmt.Println("Oberfläche:", base)

	// 1) Das App-Fenster hat die Oberfläche geladen: die Seite meldet sich per
	// Lebenszeichen beim Server (nur wenn HTML und JavaScript wirklich laufen)
	loaded := false
	var lastJSON string
	var lastErr error
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) && !loaded {
		var inf map[string]interface{}
		if getJSON(base+"/api/info", token, &inf) == nil {
			if b, ok := inf["beats"].(float64); ok && b > 0 {
				loaded = true
			}
		}
		if r, err := http.Get("http://127.0.0.1:" + debugPort + "/json"); err == nil {
			b, _ := io.ReadAll(r.Body)
			r.Body.Close()
			lastJSON = string(b)
		} else {
			lastErr = err
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !loaded {
		fail("App-Fenster hat die Oberfläche nicht geladen (keine Lebenszeichen).\nDebug-Protokoll /json: %s\nletzter Fehler: %v", lastJSON, lastErr)
	}
	fmt.Println("✔ App-Fenster geöffnet, Oberfläche geladen und JavaScript aktiv")

	// 2) Schnittstellen
	var info map[string]interface{}
	must(getJSON(base+"/api/info", token, &info), "info")
	fmt.Printf("✔ info: Version %v, System %v, Admin %v\n", info["version"], info["os"], info["admin"])
	var disks []map[string]interface{}
	must(getJSON(base+"/api/disks", token, &disks), "disks")
	fmt.Printf("✔ %d Laufwerke gelistet\n", len(disks))
	var br map[string]interface{}
	must(getJSON(base+"/api/browse?dir="+tmp, token, &br), "browse")
	if !strings.Contains(fmt.Sprint(br["entries"]), "fat16.img") {
		fail("Dateiauswahl zeigt Testdatei nicht")
	}
	fmt.Println("✔ Dateiauswahl")
	if r, err := http.Get(base + "/api/info"); err != nil || r.StatusCode != 401 {
		fail("Zugriff ohne Zugangsschlüssel nicht abgewiesen")
	}
	fmt.Println("✔ Zugriff ohne Zugangsschlüssel abgewiesen")

	// 3) Auftrag: Undelete-Suche als JSON
	id := run(base, token, map[string]interface{}{"args": []string{"undelete", img, "--json", "--all"}, "json": true, "kind": "undelete-scan"})
	job := waitJob(base, token, id)
	res, _ := json.Marshal(job["result"])
	var entries []map[string]interface{}
	json.Unmarshal(res, &entries)
	if job["code"].(float64) != 0 || len(entries) == 0 {
		fail("Undelete-Suche: Code %v, %d Einträge, Ausgabe %v", job["code"], len(entries), job["lines"])
	}
	fmt.Printf("✔ Undelete-Suche: %d Einträge\n", len(entries))

	// 4) Auftrag mit Fortschritt und Rettung ausgewählter Dateien
	sel := filepath.Join(tmp, "sel.txt")
	os.WriteFile(sel, []byte(entries[0]["key"].(string)), 0o644)
	dst := filepath.Join(tmp, "gerettet")
	id = run(base, token, map[string]interface{}{"args": []string{"undelete", img, "--all", "--select", sel, "--out", dst}})
	job = waitJob(base, token, id)
	if job["code"].(float64) != 0 {
		fail("Wiederherstellen: %v", job["lines"])
	}
	n := 0
	filepath.Walk(dst, func(p string, i os.FileInfo, e error) error {
		if e == nil && !i.IsDir() {
			n++
		}
		return nil
	})
	if n != 1 {
		fail("Wiederherstellen: %d statt 1 Datei", n)
	}
	fmt.Println("✔ Ausgewählte Datei wiederhergestellt")

	// 5) Fenster schließen (Browser beenden wie beim Klick auf „X“) → fpt beendet sich
	if err := closeBrowser(); err != nil {
		// Debug-Port nicht erreichbar (manche Edge-Fassungen): Browser-Hauptprozess
		// beenden – für fpt dasselbe wie das Schließen des Fensters
		fmt.Println("Hinweis: Browser.close nicht möglich (", err, ") – beende den Browserprozess")
		if err := killBrowser(); err != nil {
			fail("Browser schließen: %v", err)
		}
	}
	select {
	case err := <-exited:
		if err != nil {
			fail("fpt endete mit Fehler: %v", err)
		}
		fmt.Println("✔ Fenster geschlossen – fpt hat sich beendet")
	case <-time.After(45 * time.Second):
		cmd.Process.Kill()
		fail("fpt läuft nach dem Schließen des Fensters weiter")
	}
	fmt.Println("GUI-Rauchtest bestanden")
}

// closeBrowser sendet „Browser.close“ über das Chrome-DevTools-Protokoll (WebSocket).
func closeBrowser() error {
	var ver struct {
		WS string `json:"webSocketDebuggerUrl"`
	}
	if err := getJSON("http://127.0.0.1:"+debugPort+"/json/version", "", &ver); err != nil {
		return err
	}
	u := strings.TrimPrefix(ver.WS, "ws://")
	i := strings.Index(u, "/")
	if i < 0 {
		return fmt.Errorf("unerwartete Debug-Adresse %q", ver.WS)
	}
	conn, err := net.DialTimeout("tcp", u[:i], 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	key := base64.StdEncoding.EncodeToString([]byte("fpt-guismoke-key"))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", u[i:], u[:i], key)
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "101") {
		return fmt.Errorf("WebSocket-Handshake: %q %v", line, err)
	}
	for {
		l, err := br.ReadString('\n')
		if err != nil || l == "\r\n" {
			break
		}
	}
	msg := []byte(`{"id":1,"method":"Browser.close"}`)
	frame := []byte{0x81, 0x80 | byte(len(msg)), 1, 2, 3, 4} // Text, maskiert
	for k, c := range msg {
		frame = append(frame, c^[]byte{1, 2, 3, 4}[k%4])
	}
	_, err = conn.Write(frame)
	return err
}

// killBrowser beendet den Hauptprozess des App-Fensters (erkennbar am fpt-Profil,
// ohne „--type=“ der Hilfsprozesse).
func killBrowser() error {
	if runtime.GOOS == "windows" {
		ps := `$p = Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like '*fenster-profil*' -and $_.CommandLine -notlike '*--type=*' }; ` +
			`if (-not $p) { exit 3 }; $p | ForEach-Object { Write-Output $_.ProcessId; Stop-Process -Id $_.ProcessId -Force }`
		out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps).CombinedOutput()
		if err != nil {
			return fmt.Errorf("powershell: %v %s", err, out)
		}
		fmt.Printf("beendet: %s", out)
		return nil
	}
	out, err := exec.Command("ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return err
	}
	n := 0
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !strings.Contains(l, "fenster-profil") || strings.Contains(l, "--type=") || strings.Contains(l, "guismoke") {
			continue
		}
		var pid int
		fmt.Sscan(f[0], &pid)
		if p, err := os.FindProcess(pid); err == nil && p.Signal(os.Interrupt) == nil {
			fmt.Println("beendet:", pid)
			n++
		}
	}
	if n == 0 {
		return fmt.Errorf("kein Browserprozess gefunden")
	}
	return nil
}

func must(err error, what string) {
	if err != nil {
		fail("%s: %v", what, err)
	}
}

func getJSON(u, token string, v interface{}) error {
	req, _ := http.NewRequest("GET", u, nil)
	if token != "" {
		req.Header.Set("X-FPT-Token", token)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		b, _ := io.ReadAll(r.Body)
		return fmt.Errorf("HTTP %d: %s", r.StatusCode, b)
	}
	return json.NewDecoder(r.Body).Decode(v)
}

func run(base, token string, body map[string]interface{}) string {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", base+"/api/run", bytes.NewReader(b))
	req.Header.Set("X-FPT-Token", token)
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		fail("run: %v", err)
	}
	defer r.Body.Close()
	var res map[string]string
	if err := json.NewDecoder(r.Body).Decode(&res); err != nil || res["id"] == "" {
		fail("run: keine Auftragsnummer (%v)", err)
	}
	return res["id"]
}

func waitJob(base, token, id string) map[string]interface{} {
	for i := 0; i < 240; i++ {
		var j map[string]interface{}
		must(getJSON(base+"/api/job?id="+id, token, &j), "job")
		if j["done"] == true {
			return j
		}
		time.Sleep(500 * time.Millisecond)
	}
	fail("Auftrag %s wurde nicht fertig", id)
	return nil
}
