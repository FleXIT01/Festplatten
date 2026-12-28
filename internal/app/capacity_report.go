package app

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// capacityPrefix: So heißen die Berichte des Fälschungstests. Kein „zertifikat“ im Namen – sie tauchen weder in der
// Zertifikatsliste noch im Sammelbericht auf.
const capacityPrefix = "fpt-kapazitaetsbericht-"

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// isCapacityReport: ein Bericht des Fälschungstests.
func isCapacityReport(p string) bool {
	name := strings.ToLower(filepath.Base(p))
	return strings.HasPrefix(name, capacityPrefix) && strings.HasSuffix(name, ".pdf")
}

// capacityData fasst Testergebnis und Laufwerk zusammen. inf ist nil beim vollen Test über einen Ordner.
func capacityData(r *diag.FakeResult, inf *disk.Info, kind string) *cert.Capacity {
	c := &cert.Capacity{Created: time.Now(), ToolVersion: fpt.Version, Claimed: r.Claimed, Real: r.Real,
		Fake: r.Fake, Silent: r.Silent, Full: inf == nil, BadBytes: r.BadBytes, Lost: r.Lost}
	if inf != nil {
		c.Model, c.Serial, c.Kind = strings.TrimSpace(inf.Model), strings.TrimSpace(inf.Serial), kind
	}
	return c
}

// saveCapacityReport legt den Bericht in dir ab, ohne je eine Datei zu überschreiben. Scheitert das, bleibt das
// Testergebnis stehen; der Benutzer erfährt es.
func saveCapacityReport(dir string, c *cert.Capacity) {
	if dir == "" {
		return
	}
	path, err := writeCapacityReport(dir, c)
	if err != nil {
		ui.Warn("Der Bericht für den Händler ließ sich nicht speichern: %v. Das Testergebnis oben gilt trotzdem.", err)
		return
	}
	ui.Info("Bericht für den Händler gespeichert: %s", path)
}

func writeCapacityReport(dir string, c *cert.Capacity) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := capacityPrefix + c.Created.Format("20060102-150405")
	if serial := strings.Trim(unsafeName.ReplaceAllString(c.Serial, "-"), "-"); serial != "" {
		if len(serial) > 40 {
			serial = serial[:40]
		}
		name += "-" + serial
	}
	b := cert.RenderCapacityPDF(c)
	for n := 1; ; n++ {
		path := filepath.Join(dir, name+".pdf")
		if n > 1 {
			path = filepath.Join(dir, name+"-"+strconv.Itoa(n)+".pdf")
		}
		err := atomicfile.WriteNew(path, b, 0o644)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, os.ErrExist) || n == 100 {
			return "", err
		}
	}
}
