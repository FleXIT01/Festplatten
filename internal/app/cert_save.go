package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/ui"
)

// certSave kopiert alle Zertifikate aus srcDir auf ein Ziel: einen Ordner (alle Systeme, z. B. E:\ oder
// /Volumes/STICK) oder – unter Linux, also auch im Live-System – direkt ein USB-Laufwerk bzw. eine Partition,
// die dafür kurz eingehängt wird. Die Kopie landet in einem eigenen Unterordner je Zertifikatsordner
// (benannt nach dem ältesten Zertifikat), damit Prüfketten verschiedener Sitzungen nicht vermischt werden.
// Jede Datei wird nach dem Kopieren zurückgelesen und verglichen, danach wird die Prüfkette am Ziel geprüft.
func certSave(target, srcDir string, force bool) error {
	files, oldest, err := certFiles(srcDir)
	if err != nil {
		return err
	}
	base := target
	var done func() error
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		// Ordner: direkt verwenden.
	} else {
		var mounted string
		mounted, done, err = mountForCerts(target, force)
		if err != nil {
			return err
		}
		base = mounted
	}
	dest := filepath.Join(base, "fpt-zertifikate-"+oldest.Format("20060102-150405"))
	copyErr := copyCertFiles(files, dest)
	if done != nil {
		if err := done(); err != nil && copyErr == nil {
			copyErr = fmt.Errorf("Aushängen: %v – Stick NICHT abziehen, sondern erneut versuchen", err)
		}
	}
	if copyErr != nil {
		return copyErr
	}
	shown := dest
	if done != nil {
		shown = "USB-Stick: " + filepath.Base(dest) // der vorübergehende Einhängeort sagt dem Anwender nichts
	}
	ui.OK("%d Datei(en) gesichert und geprüft: %s", len(files), shown)
	if done != nil {
		ui.OK("Stick ist ausgehängt und kann abgezogen werden.")
	}
	return nil
}

// certFiles liefert alle normalen Dateien des Zertifikatsordners und den Zeitpunkt des ältesten Zertifikats.
func certFiles(dir string) ([]string, time.Time, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("Zertifikatsordner %s: %v", dir, err)
	}
	var files []string
	var oldest time.Time
	jsons := 0
	for _, e := range ents {
		if !e.Type().IsRegular() || strings.HasSuffix(e.Name(), ".lock") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		files = append(files, p)
		if strings.HasSuffix(e.Name(), ".json") {
			jsons++
			if fi, err := e.Info(); err == nil && (oldest.IsZero() || fi.ModTime().Before(oldest)) {
				oldest = fi.ModTime()
			}
		}
	}
	if jsons == 0 {
		return nil, time.Time{}, fmt.Errorf("keine Zertifikate in %s gefunden", dir)
	}
	sort.Strings(files)
	return files, oldest, nil
}

func copyCertFiles(files []string, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		out := filepath.Join(dest, filepath.Base(f))
		if err := writeSynced(out, b); err != nil {
			return fmt.Errorf("%s: %v", out, err)
		}
		// Zurücklesen und vergleichen – ein billiger oder fast voller Stick soll nicht unbemerkt scheitern.
		got, err := os.ReadFile(out)
		if err != nil || sha256.Sum256(got) != sha256.Sum256(b) {
			return fmt.Errorf("%s: Kopie weicht vom Original ab – anderen Stick verwenden", out)
		}
	}
	entries, intact, err := cert.VerifyChain(dest, "")
	switch {
	case err != nil:
		ui.Warn("Prüfkette am Ziel nicht prüfbar: %v", err)
	case intact:
		ui.OK("Prüfkette am Ziel lückenlos – %d Zertifikat(e)", len(entries))
	default:
		ui.Warn("Prüfkette am Ziel unterbrochen – im Ziel lagen schon fremde Zertifikate? „fpt cert chain %s“ zeigt die Stelle.", dest)
	}
	return nil
}

func writeSynced(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, bytes.NewReader(b)); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
