package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExecArgs(t *testing.T) {
	for in, want := range map[string][]string{
		"firefox %u": {"firefox", urlMark},
		"env BAMF_DESKTOP_FILE_HINT=/var/lib/snapd/desktop/applications/firefox_firefox.desktop /snap/bin/firefox %u": {"env", "BAMF_DESKTOP_FILE_HINT=/var/lib/snapd/desktop/applications/firefox_firefox.desktop", "/snap/bin/firefox", urlMark},
		`"/opt/Mein Browser/b" --url=%U %i %c`:                      {"/opt/Mein Browser/b", "--url=" + urlMark},
		`flatpak run --command=x org.x --file-forwarding @@u %u @@`: {"flatpak", "run", "--command=x", "org.x", "--file-forwarding", "@@u", urlMark, "@@"},
		`b "a \"b\" \$c" 100%%`:                                     {"b", `a "b" $c`, "100%", urlMark},
		"":                                                          nil,
	} {
		if got := execArgs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestDesktopBrowsers(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put := func(dir, name, body string) {
		_ = os.MkdirAll(filepath.Join(dir, "applications"), 0o755)
		if err := os.WriteFile(filepath.Join(dir, "applications", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	web := "\nMimeType=text/html;x-scheme-handler/https;\n"
	put(a, "firefox.desktop", "[Desktop Entry]\nName=Firefox\nName[de]=Feuerfuchs\nExec=eins %u"+web+"[Desktop Action neu]\nName=Neues Fenster\nExec=zwei\n")
	put(b, "firefox.desktop", "[Desktop Entry]\nName=Firefox alt\nExec=drei %u"+web)
	put(b, "chrome.desktop", "[Desktop Entry]\nName=Chrome\nExec=chrome %U"+web)
	put(b, "versteckt.desktop", "[Desktop Entry]\nName=X\nNoDisplay=true\nExec=x %U"+web)
	put(b, "editor.desktop", "[Desktop Entry]\nName=Editor\nExec=editor %F\nMimeType=text/html;\n")
	got := desktopBrowsers([]string{a, b, "/gibt/es/nicht"}, os.ReadFile)
	want := []browser{{"chrome.desktop", "Chrome", []string{"chrome", urlMark}}, {"firefox.desktop", "Firefox", []string{"eins", urlMark}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

// Der gewählte Browser öffnet Links; fehlt er oder scheitert er, der Standardbrowser. Dateien öffnet er nie.
func TestBrowserWahl(t *testing.T) {
	dir := fakeOpener(t, map[string]string{"xdg-open": `echo "standard $1" >> DIR/log`, "meiner": `echo "meiner $1" >> DIR/log`, "kaputt": "exit 3"})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	defer func(f func() []browser) { installedBrowsers = f }(installedBrowsers)
	list := []browser{{"m", "Meiner", []string{"meiner", urlMark}}, {"k", "Kaputt", []string{"kaputt", urlMark}}}
	installedBrowsers = func() []browser { return list }
	s := &guiServer{}
	post := func(id string) (int, string) {
		w := httptest.NewRecorder()
		s.browserH(w, httptest.NewRequest("POST", "/api/browser", strings.NewReader(`{"id":"`+id+`"}`)))
		return w.Code, w.Body.String()
	}
	open := func(what string) string {
		_ = os.Remove(filepath.Join(dir, "log"))
		if err := startBrowser(what); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "log"))
		return strings.TrimSpace(string(b))
	}
	const u = "http://127.0.0.1/x"
	if got := open(u); got != "standard "+u {
		t.Error(got)
	}
	if c, b := post("m"); c != 200 || !strings.Contains(b, `"selected":"m"`) {
		t.Fatal(c, b)
	}
	if got := open(u); got != "meiner "+u {
		t.Error(got)
	}
	if got := open("/tmp/a.pdf"); got != "standard /tmp/a.pdf" {
		t.Error(got)
	}
	w := httptest.NewRecorder()
	s.prefsH(w, httptest.NewRequest("POST", "/api/prefs", strings.NewReader(`{"theme":"dark"}`)))
	if loadPrefs().Browser != "m" || loadPrefs().Theme != "dark" {
		t.Errorf("Auswahl verloren: %+v", loadPrefs())
	}
	if c, _ := post("/bin/sh"); c != 400 || loadPrefs().Browser != "m" {
		t.Error("fremdes Programm angenommen")
	}
	post("k")
	if got := open(u); got != "standard "+u {
		t.Error("gescheitert:", got)
	}
	post("m")
	list = nil // deinstalliert
	if got := open(u); got != "standard "+u {
		t.Error("deinstalliert:", got)
	}
	if c, _ := post(""); c != 200 || loadPrefs().Browser != "" {
		t.Error("nicht zurückgestellt")
	}
	s.allowed = map[string]bool{}
	if c, _ := post(""); c != 403 {
		t.Error("über die Fernbedienung erlaubt")
	}
}
