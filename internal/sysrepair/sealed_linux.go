package sysrepair

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// ErrSealed: Solche Systeme tauschen ihren Kern nur als Ganzes aus. Einzelne Pakete hineinzuschreiben würde sie zerstören.
var ErrSealed = errors.New("dieses System hat einen schreibgeschützten Kern, den kann fpt nicht reparieren – im Startmenü den vorherigen Stand auswählen oder die Daten mit fpt retten und neu installieren")

// sealedIDs stehen als ID in os-release.
var sealedIDs = map[string]bool{"steamos": true, "nixos": true, "opensuse-microos": true, "opensuse-aeon": true, "opensuse-kalpa": true,
	"opensuse-leap-micro": true, "sle-micro": true, "sl-micro": true, "ubuntu-core": true, "vanilla": true, "flatcar": true}

// sealed erkennt Systeme mit schreibgeschütztem Kern unter dir; name ist leer, wenn er sich nicht mehr lesen lässt.
func sealed(dir string) (name string, ok bool) {
	rel := pkgrepo.OSRelease(dir)
	is := func(p string) bool { _, err := os.Lstat(filepath.Join(dir, p)); return err == nil }
	// Fedora Silverblue, Kinoite, Bazzite, Endless OS: Das eigentliche System liegt tief in einem Ordner je Stand.
	if st, err := os.Lstat(filepath.Join(dir, "ostree/deploy")); err == nil && st.IsDir() {
		l, _ := filepath.Glob(filepath.Join(dir, "ostree/deploy/*/deploy/*"))
		for _, d := range l {
			if n := pkgrepo.OSRelease(d)["PRETTY_NAME"]; n != "" {
				return n, true
			}
		}
		return rel["PRETTY_NAME"], true
	}
	return rel["PRETTY_NAME"], sealedIDs[rel["ID"]] || is("etc/NIXOS") || is("usr/bin/steamos-readonly")
}
