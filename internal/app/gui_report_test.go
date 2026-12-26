package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ui"
)

// Issues sind öffentlich: nichts Persönliches darf im Vorschlag stehen.
func TestJobReportOhnePersoenliches(t *testing.T) {
	sec := func(h []string) []string {
		return append(append([]string{}, h...), "/home/maxi", "maxi-pc", "S6PTNM0T123456X")
	}
	args := []string{"clone", "/dev/sdb", "/home/maxi/Scheidung Anwalt.img", "--operator", "Maxi Muster", "--note=geheimnis", "--verify", "full", "--yes"}
	lines := []string{"$ fpt clone", "Quelle /dev/sdb – Samsung SSD 870, SN: S6PTNM0T123456X, Ziel /home/maxi/Scheidung Anwalt.img",
		"✖ Lesefehler bei 4096 auf maxi-pc (192.168.1.44, aa:bb:cc:dd:ee:ff) max@example.com", `Datei C:\Users\Maxi\geheim.docx, /home/maxi/x/liste.pdf`,
		"Seriennummer WD-WCC4E1234567", "Ordner „/mnt/Familie Huber/Fotos“ angelegt", "100 MB/s, 12 / 40", "Schlüssel 111111-222222-333333-444444-555555-666666-777777-888888"}
	title, body := jobReport("de", args, lines, 1, sec)
	if title != "Fehler: fpt clone" {
		t.Errorf("Titel %q", title)
	}
	for _, bad := range []string{"maxi", "Maxi", "Scheidung", "geheim", "S6PTNM0T123456X", "WCC4E1234567", "192.168", "aa:bb", "example.com", "liste", "Huber", "111111-"} {
		if strings.Contains(body, bad) {
			t.Errorf("Bericht enthält %q:\n%s", bad, body)
		}
	}
	for _, want := range []string{"/dev/sdb", "--verify full", "….img", "Lesefehler bei 4096", "100 MB/s, 12 / 40", "Samsung SSD 870", "Fehler 1"} {
		if !strings.Contains(body, want) {
			t.Errorf("Bericht ohne %q:\n%s", want, body)
		}
	}
	// Befehle mit Kennwörtern: gar keine Ausgabe
	_, body = jobReport("de", []string{"findkey", "/dev/sda"}, []string{"✔ Kennwort gefunden: hunter2"}, 0, sec)
	if strings.Contains(body, "hunter2") {
		t.Error("Ausgabe eines Schlüsselbefehls im Bericht")
	}
	// Datenrettung: Dateinamen nicht übernehmen, Fehler schon
	_, body = jobReport("de", []string{"undelete", "/dev/sda1"}, []string{"Urlaub 2024.jpg", "✖ MFT nicht lesbar"}, 1, sec)
	if strings.Contains(body, "Urlaub") || !strings.Contains(body, "MFT nicht lesbar") {
		t.Errorf("Datenrettung:\n%s", body)
	}
	if title, body = jobReport("de", nil, nil, 0, sec); title == "" || !strings.Contains(body, "**System:**") {
		t.Error("allgemeine Meldung")
	}
}

func fakeOpener(t *testing.T, scripts map[string]string) string {
	t.Helper()
	if runtime.GOOS != "linux" || os.Geteuid() == 0 && os.Getenv("SUDO_UID") != "" {
		t.Skip("ersetzt Browser, nur unter Linux")
	}
	dir := t.TempDir()
	for n, s := range scripts {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"+strings.ReplaceAll(s, "DIR", dir)+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir) // nur diese „Browser“ sind installiert
	return dir
}

// Schlägt xdg-open fehl oder fehlt es, nimmt fpt den nächsten vorhandenen Browser.
func TestStartBrowserErsatz(t *testing.T) {
	dir := fakeOpener(t, map[string]string{"xdg-open": "exit 3", "firefox": `echo "$1" > DIR/firefox.url`})
	if err := startBrowser("http://127.0.0.1/x"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "firefox.url")); strings.TrimSpace(string(b)) != "http://127.0.0.1/x" {
		t.Fatalf("firefox bekam %q", b)
	}
	fakeOpener(t, nil)
	if startBrowser("http://127.0.0.1/x") == nil {
		t.Fatal("ohne Browser kein Fehler")
	}
}

// Kommandozeile: auch eine sehr lange Adresse kommt vollständig an.
func TestOpenExternalLang(t *testing.T) {
	dir := fakeOpener(t, map[string]string{"xdg-open": `echo "$1" > DIR/url.neu; while [ ! -e DIR/fertig ]; do :; done`})
	long := "https://github.com/FleXIT01/Festplatten/issues/new?body=" + strings.Repeat("b", 6000)
	res := make(chan string, 1)
	go func() {
		defer os.WriteFile(filepath.Join(dir, "fertig"), nil, 0o600)
		c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for {
			b, _ := os.ReadFile(filepath.Join(dir, "url.neu"))
			if !strings.HasSuffix(string(b), "\n") {
				continue
			}
			r, err := c.Get(strings.TrimSpace(string(b)))
			if err != nil {
				res <- err.Error()
				return
			}
			r.Body.Close()
			res <- r.Header.Get("Location")
			return
		}
	}()
	if err := openExternal(long); err != nil {
		t.Fatal(err)
	}
	if got := <-res; got != long {
		t.Fatalf("angekommen: %.120s", got)
	}
}

// Die Sprache der Meldung richtet sich nach der Oberfläche: deutsch, sonst englisch.
func TestJobReportSprache(t *testing.T) {
	none := func([]string) []string { return nil }
	for lang, want := range map[string]string{"": "Fehler: fpt clone", "de": "Fehler: fpt clone", "en": "Bug: fpt clone", "es": "Bug: fpt clone"} {
		title, body := jobReport(lang, []string{"clone", "/dev/sda", "/dev/sdb"}, nil, 1, none)
		if title != want || strings.Contains(body, "What happened?") != strings.HasPrefix(want, "Bug") {
			t.Errorf("%q: %s\n%s", lang, title, body)
		}
	}
	if _, body := jobReport("en", []string{"unlock", "/dev/sda"}, nil, 0, none); strings.ContainsAny(body, "äöüß") {
		t.Errorf("deutscher Text:\n%s", body)
	}
}

// Seriennummern verschwinden auch dann, wenn die Ausgabe in einer anderen Sprache beschriftet ist.
func TestJobReportSeriennummerInJederSprache(t *testing.T) {
	const a, b = "WD-WCC4E1234567", "ZA1B2C3D4567"
	sec := func(h []string) []string { return h }
	for _, l := range ui.Langs {
		lang := l[0]
		lines := []string{ui.TFor(lang, "Seriennummer") + ": " + a, "SN " + a,
			ui.TEFor(lang, "Seriennummer jetzt "+a+" statt "+b), ui.TEFor(lang, "Laufwerk meldet jetzt Seriennummer "+a+", bestätigt war eines ohne"),
			ui.TEFor(lang, "Seriennummer "+a+" nicht mehr lesbar")}
		for _, l := range strings.Split(fmt.Sprintf(ui.TFor(lang, "  Modell:       %s\n  Seriennummer: %s\n  Firmware:     %s\n  Protokoll:    %s\n"), "WDC WD10EZEX", a, "01.01A01", "ATA"), "\n") {
			lines = append(lines, l)
		}
		_, body := jobReport(lang, []string{"firmware", "/dev/sdb"}, lines, 1, sec)
		if strings.Contains(body, "WCC4E1234567") || strings.Contains(body, b) {
			t.Errorf("%s: Seriennummer im Bericht:\n%s", lang, body)
		}
		if !strings.Contains(body, "WDC WD10EZEX") {
			t.Errorf("%s: Modell fehlt:\n%s", lang, body)
		}
	}
}
