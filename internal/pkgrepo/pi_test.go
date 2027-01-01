package pkgrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPiSources: Raspberry Pi OS nennt sich Debian. Ohne seine eigene Quelle bekäme es einen Kernel, mit dem es nicht startet.
func TestPiSources(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hosts := func() string {
		src, err := AptSources(root)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range src {
			out = append(out, hostOf(s.URI)+":"+s.Suite)
		}
		return strings.Join(out, " ")
	}
	put("/etc/os-release", "ID=debian\nVERSION_CODENAME=trixie\n")
	if h := hosts(); strings.Contains(h, "raspberrypi") {
		t.Error("gewöhnliches Debian: " + h)
	}
	put("/etc/rpi-issue", "Raspberry Pi reference")
	put("/usr/share/keyrings/raspberrypi-archive-keyring.pgp", "x")
	put("/etc/apt/sources.list.d/raspi.sources", "\x00\xff")
	if h := hosts(); h != "deb.debian.org:trixie deb.debian.org:trixie-updates security.debian.org:trixie-security archive.raspberrypi.com:trixie" {
		t.Error(h)
	}
	files, list := BrokenAptFiles(root, "arm64")
	if len(files) != 1 || !strings.Contains(list, "deb [signed-by=/usr/share/keyrings/raspberrypi-archive-keyring.pgp] http://archive.raspberrypi.com/debian trixie main\n") {
		t.Error(files, list)
	}
	put("/etc/os-release", "ID=ubuntu\nVERSION_CODENAME=noble\n")
	for arch, want := range map[string]string{"arm64": "deb http://ports.ubuntu.com/ubuntu-ports noble-security ", "amd64": "deb http://archive.ubuntu.com/ubuntu noble-security "} {
		if _, list := BrokenAptFiles(root, arch); !strings.Contains(list, want) {
			t.Error(arch, list)
		}
	}
	put("/etc/os-release", "ID=debian\nVERSION_CODENAME=trixie\n")
	// Dieselbe Suite bei Debian ersetzt die vom Raspberry Pi nicht, die eigene schon.
	put("/etc/apt/sources.list.d/raspi.sources", "Types: deb\nURIs: http://archive.raspberrypi.com/debian/\nSuites: trixie\nComponents: main\n")
	if h := hosts(); strings.Count(h, "raspberrypi") != 1 || !strings.Contains(h, "deb.debian.org:trixie ") {
		t.Error(h)
	}
	if k := builtinKeys("raspberrypi"); len(k) == 0 {
		t.Error("der Schlüssel fehlt")
	}
}

// Fehlt eine offizielle Quelle, bekommt apt genau diese dazu. Was schon eingetragen ist, kommt nicht doppelt hinein.
func TestMissingAptList(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("/etc/os-release", "ID=ubuntu\nVERSION_CODENAME=noble\n")
	put("/usr/share/keyrings/ubuntu-archive-keyring.gpg", "x")
	put("/etc/apt/sources.list.d/ubuntu.sources", "Types: deb\nURIs: http://ports.ubuntu.com/ubuntu-ports/\nSuites: noble noble-security\nComponents: main\n")
	list, suites := MissingAptList(root, "arm64")
	want := "deb [signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] http://ports.ubuntu.com/ubuntu-ports noble-updates main restricted universe\n"
	if list != want || len(suites) != 1 || suites[0] != "noble-updates" {
		t.Errorf("%q %v", list, suites)
	}
	put("/etc/apt/sources.list.d/kaputt.list", "\x00\xff")
	if files, l := BrokenAptFiles(root, "arm64"); len(files) != 1 || l != want {
		t.Errorf("%v %q", files, l)
	}
	put("/etc/apt/sources.list", "deb http://spiegel.example/ubuntu noble-updates main\n")
	if list, _ := MissingAptList(root, "arm64"); list != "" {
		t.Errorf("doppelt: %q", list)
	}
}
