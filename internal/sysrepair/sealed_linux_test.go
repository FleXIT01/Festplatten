package sysrepair

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSealed(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
		ok    bool
	}{
		"Silverblue":                 {map[string]string{"ostree/deploy/fedora/deploy/abc.0/usr/lib/os-release": "ID=fedora\nPRETTY_NAME=\"Fedora Silverblue\"\n"}, "Fedora Silverblue", true},
		"ostree, Name zerstört":      {map[string]string{"ostree/deploy/fedora/deploy/abc.0/usr/bin/x": ""}, "", true},
		"SteamOS":                    {map[string]string{"etc/os-release": "ID=steamos\nID_LIKE=arch\nPRETTY_NAME=SteamOS\n"}, "SteamOS", true},
		"NixOS ohne os-release":      {map[string]string{"etc/NIXOS": ""}, "", true},
		"MicroOS":                    {map[string]string{"usr/lib/os-release": "ID=\"opensuse-microos\"\nID_LIKE=\"suse opensuse\"\n"}, "", true},
		"Leap":                       {map[string]string{"usr/lib/os-release": "ID=\"opensuse-leap\"\nPRETTY_NAME=Leap\n"}, "Leap", false},
		"Ubuntu mit Flatpak und Nix": {map[string]string{"etc/os-release": "ID=ubuntu\nPRETTY_NAME=U\n", "var/lib/flatpak/repo/config": "", "nix/store/x": ""}, "U", false},
	} {
		root := t.TempDir()
		for p, s := range c.files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if n, ok := sealed(root); n != c.want || ok != c.ok {
			t.Errorf("%s: %q %v", name, n, ok)
		}
		if _, err := Repair(root, Options{}); c.ok && !errors.Is(err, ErrSealed) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(root + "/var/lib/fpt-reparatur"); c.ok && err == nil {
			t.Errorf("%s: trotzdem etwas geschrieben", name)
		}
	}
}
