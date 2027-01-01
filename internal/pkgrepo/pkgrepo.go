// Package pkgrepo holt Pakete aus den Quellen einer Linux-Distribution, ohne deren Paketverwaltung zu brauchen. Jede
// Liste muss gültig signiert sein, jedes Paket die Prüfsumme aus der Liste haben. Sonst gibt es keine Datei.
package pkgrepo

import (
	"embed"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pgp"
)

// ErrNotFound: Das Paket gibt es in den Quellen nicht.
var ErrNotFound = errors.New("Paket nicht gefunden")

//go:embed keys
var builtin embed.FS

// Package ist ein Paket in einer geprüften Liste.
type Package struct {
	Name, Version, Arch string
	URL, SHA256, SHA512 string // eine der beiden Prüfsummen genügt
	Size                int64
	Depends             []string // je Eintrag die erste Möglichkeit, ohne Versionsangabe
	Provides            []string
	Control             string                                    // der ganze Eintrag der Paketliste, nur auf Wunsch (Apt.Full)
	Priority            int                                       // wer gewinnt, wenn mehrere Pakete dasselbe mitbringen (Alpine)
	InstallIf           []string                                  // kommt von selbst mit, sobald all das da ist (Alpine)
	Alternatives        []string                                  // Verknüpfungen „sh:/usr/bin/dash“ (Void)
	check               func(file string) error                   // Signatur des Pakets selbst; nil: die Liste ist signiert
	sig                 func(c *distro.Client, file string) error // wie check, die Signatur liegt als eigene Datei daneben (Void)
}

// Fetch lädt das Paket in den Ordner dir und prüft es. Ein abgebrochener Download wird fortgesetzt.
func (p *Package) Fetch(c *distro.Client, dir string) (string, error) {
	file := path.Base(p.URL)
	dest := filepath.Join(dir, file)
	rel := distro.Release{URL: p.URL, File: file, SHA256: p.SHA256, SHA512: p.SHA512, Size: p.Size}
	summed := len(p.SHA256) == 64 || len(p.SHA512) == 128
	if p.check == nil && !summed {
		return "", errors.New("die Paketliste nennt keine Prüfsumme")
	}
	load := c.Download // setzt eine Teildatei fort
	if !summed {       // aus dem Archiv: Die Signatur reicht
		load = c.FetchUnchecked
	}
	if err := c.Retry(func() error { return load(rel, dest) }); err != nil {
		return "", err
	}
	if p.check != nil {
		if err := p.check(dest); err != nil {
			_ = os.Remove(dest)
			return "", err
		}
	}
	if p.sig != nil {
		if err := p.sig(c, dest); err != nil {
			_ = os.Remove(dest)
			return "", err
		}
	}
	return dest, nil
}

// OSRelease liest /etc/os-release (oder die Vorlage unter /usr/lib) des Systems unter root.
func OSRelease(root string) map[string]string {
	out := map[string]string{}
	for _, f := range []string{"/usr/lib/os-release", "/etc/os-release"} {
		b, err := readRooted(root, f)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
			if ok && !strings.HasPrefix(k, "#") {
				out[k] = strings.Trim(v, `"'`)
			}
		}
	}
	return out
}

// Rooted löst einen Pfad so auf, wie ihn das System unter root sähe: Verknüpfungen mit absolutem Ziel bleiben unter root
// und führen nie in das laufende System. Was es (noch) nicht gibt, wird unverändert angehängt.
func Rooted(root, p string) (string, error) {
	todo := strings.Split(p, "/")
	cur := "/"
	for links := 0; len(todo) > 0; {
		s := todo[0]
		todo = todo[1:]
		if s == "" || s == "." {
			continue
		}
		next := filepath.Join(cur, s) // „..“ an der Wurzel bleibt an der Wurzel
		l, err := os.Readlink(filepath.Join(root, next))
		if s == ".." || err != nil {
			cur = next
			continue
		}
		if links++; links > 40 {
			return "", errors.New("zu viele Verknüpfungen: " + p)
		}
		if filepath.IsAbs(l) {
			cur = "/"
		}
		todo = append(strings.Split(l, "/"), todo...)
	}
	return filepath.Join(root, cur), nil
}

func readRooted(root, p string) ([]byte, error) {
	r, err := Rooted(root, p)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(r)
}

// globRooted liefert Pfade aus Sicht des Systems.
func globRooted(root, dir string, suffixes ...string) []string {
	r, err := Rooted(root, dir)
	if err != nil {
		return nil
	}
	list, err := os.ReadDir(r)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range list {
		for _, s := range suffixes {
			if strings.HasSuffix(e.Name(), s) {
				out = append(out, dir+"/"+e.Name())
			}
		}
	}
	return out
}

func builtinKeys(name string) pgp.Keyring {
	b, err := builtin.ReadFile("keys/" + name + ".gpg")
	if err != nil {
		return nil
	}
	ring, _ := pgp.ReadKeyring(b)
	return ring
}
