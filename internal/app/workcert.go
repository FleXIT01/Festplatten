package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Arbeitsnachweis: Löschaufträge schreiben ihr Löschzertifikat selbst. Alle anderen Aufträge bekommen hier einen
// signierten Nachweis für den Nutzer oder seinen Kunden, mit Seriennummern, in einem eigenen Ordner mit eigener Prüfkette:
// In der Kette der Löschzertifikate und in ihrem Sammelbericht hat eine Kopie nichts verloren.

var (
	certWritten atomic.Bool // der laufende Auftrag hat schon ein Zertifikat geschrieben
	inMenu      bool        // fpt läuft als Textmenü
)

// workErase: Löschaufträge. Ohne Löschzertifikat (abgeschaltet oder gescheitert) entsteht auch kein Nachweis.
var workErase = map[string]bool{"wipe": true, "sanitize": true, "shred": true, "wipe-free": true, "clean": true, "crypto-erase": true}

// workCertOn: in Oberfläche, Menü und Live-System immer, in der Befehlszeile auf Wunsch. Sonst füllten Skripte den Ordner.
func workCertOn() bool {
	if v := os.Getenv("FPT_NACHWEIS"); v != "" {
		on, err := config.ParseBool(v)
		return err == nil && on
	}
	switch config.Load().WorkCert {
	case "ja":
		return true
	case "nein":
		return false
	}
	return os.Getenv("FPT_GUI") != "" || inMenu || runningLive()
}

// workCertDir ist der Ordner für Arbeitsnachweise neben dem Zertifikatsordner.
func workCertDir() string {
	_, certs, _ := defaultDirs()
	return filepath.Join(filepath.Dir(certs), "fpt-Nachweise")
}

// workCert schreibt den Nachweis über einen Auftrag. Einen Fehlschlag gleich am Anfang bescheinigt er nicht.
func workCert(name string, used []disk.Info, lines []string, err error, start time.Time) {
	if workErase[name] || certWritten.Load() || !workCertOn() || err != nil && time.Since(start) < time.Minute {
		return
	}
	cfg := config.Load()
	p := workPayload(name, used, lines, err, start)
	def := func(env, v string) string {
		if e := os.Getenv(env); e != "" {
			return e
		}
		return v
	}
	m := certMeta{dir: workCertDir(), operator: def("FPT_OPERATOR", cfg.Operator), org: def("FPT_ORG", cfg.Organization), logo: cfg.LogoDataURI}
	_ = writeCert(m, p) // meldet Fehler selbst; der Auftrag ist trotzdem gelungen
	if desktopUser() != nil {
		_ = chownTree(m.dir)
	}
}

func workPayload(name string, used []disk.Info, lines []string, err error, start time.Time) *cert.Payload {
	p := cert.NewPayload(cert.KindWork, "Festplatten-Toolkit", fpt.Version)
	p.Standard = recordNames[name][0]
	p.Result = "ERFOLGREICH"
	if err != nil {
		p.Result = "FEHLGESCHLAGEN"
	}
	for i, d := range used {
		if i == 0 {
			p.Device = &cert.DeviceSection{Path: d.Path, Model: d.Model, Serial: d.Serial, Firmware: d.Firmware, Size: d.Size,
				Transport: d.Transport, MediaType: d.MediaType()}
			continue
		}
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Weiteres Laufwerk"), V: strings.Join([]string{d.Model, ui.SI(d.Size), d.Serial}, " · ")})
	}
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Begonnen"), V: start.Format("02.01.2006 15:04:05")},
		cert.KV{K: ui.N("Dauer"), V: ui.Duration(time.Since(start))})
	if err != nil && (!reportSecret[name] || reportErrors[name]) {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Fehlermeldung"), V: err.Error()})
	}
	if reportSecret[name] { // die Meldungen können Kennwörter und Schlüssel enthalten
		return p
	}
	n := 0
	for _, l := range lines {
		if t := strings.TrimPrefix(l, "✔ "); t != l && n < 12 {
			p.Summary = append(p.Summary, cert.KV{K: ui.N("Meldung"), V: clip(strings.ReplaceAll(t, "\n", " "), 200)})
			n++
		}
	}
	return p
}
