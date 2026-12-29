package app

import (
	"fmt"
	"path/filepath"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fall"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "destroy", aliases: []string{"vernichtung", "vernichten", "destruction"}, group: "Sicher löschen",
		short: "Physische Vernichtung dokumentieren: signiertes Zertifikat nach DIN 66399 (Schreddern, Degaussen …)",
		usage: `destroy [GERÄT] --method shred|degauss|crush|drill|incinerate [--din H-4] [--particle "≤ 320 mm²"]
               [--model M --serial S --capacity 2T --media hdd|ssd|usb|sd|tape|optical]
               [--machine GERÄT] [--provider DIENSTLEISTER] [--witness ZEUGE] [--photo BILD …] [--wipe-cert DATEI.json]
               [--cert-dir DIR] [--operator NAME] [--customer K] [--asset NR] [--notes TEXT]
       Mit GERÄT werden Modell, Seriennummer und Größe vom angeschlossenen Laufwerk gelesen.
       --din: Sicherheitsstufe nach DIN 66399 (H = Festplatten, E = SSD/USB/Karten, T = Bänder/Disketten,
       O = optische Medien), z. B. H-4, E-5. Fotos werden mit SHA-256 im Zertifikat festgehalten.
       --wipe-cert: vorheriges fpt-Löschzertifikat prüfen und verknüpfen.`, run: cmdDestroy})
}

// dinLevels: Mindestanforderung je Stufe nach DIN 66399-2 (Richtwerte, maßgeblich ist die Norm).
var dinLevels = map[string]string{
	"H-1": ui.N("funktionsunfähig"), "H-2": ui.N("beschädigt"), "H-3": ui.N("verformt"), "H-4": ui.N("mehrfach verformt, Partikel ≤ 2000 mm²"),
	"H-5": ui.N("Partikel ≤ 320 mm²"), "H-6": ui.N("Partikel ≤ 10 mm²"), "H-7": ui.N("Partikel ≤ 5 mm²"),
	"E-1": ui.N("mechanisch/elektronisch funktionsunfähig"), "E-2": ui.N("zerteilt"), "E-3": ui.N("Partikel ≤ 160 mm²"), "E-4": ui.N("Partikel ≤ 30 mm²"),
	"E-5": ui.N("Partikel ≤ 10 mm²"), "E-6": ui.N("Partikel ≤ 1 mm²"), "E-7": ui.N("Partikel ≤ 0,5 mm²"),
	"T-1": ui.N("funktionsunfähig"), "T-2": ui.N("Partikel ≤ 2000 mm²"), "T-3": ui.N("Partikel ≤ 320 mm²"), "T-4": ui.N("Partikel ≤ 160 mm²"),
	"T-5": ui.N("Partikel ≤ 30 mm²"), "T-6": ui.N("Partikel ≤ 10 mm²"), "T-7": ui.N("Partikel ≤ 2,5 mm²"),
	"O-1": ui.N("Partikel ≤ 2000 mm²"), "O-2": ui.N("Partikel ≤ 800 mm²"), "O-3": ui.N("Partikel ≤ 160 mm²"), "O-4": ui.N("Partikel ≤ 30 mm²"),
	"O-5": ui.N("Partikel ≤ 10 mm²"), "O-6": ui.N("Partikel ≤ 5 mm²"), "O-7": ui.N("Partikel ≤ 0,2 mm²"),
}

var destroyMethods = map[string]string{
	"shred":      "Zerkleinern (Schreddern)",
	"degauss":    "Entmagnetisieren (Degausser) – nur für magnetische Medien",
	"crush":      "Verformen/Zerdrücken (Lochung, Quetschung)",
	"drill":      "Durchbohren",
	"incinerate": ui.N("Verbrennen/Einschmelzen"),
}

// mediaClass ordnet die Medienart der DIN-66399-Materialklasse zu.
func mediaClass(m string) string {
	switch strings.ToLower(m) {
	case "hdd", "festplatte":
		return "H"
	case "ssd", "nvme", "usb", "sd", "flash", "chip", "nvme-ssd":
		return "E"
	case "tape", "band", "floppy", "diskette":
		return "T"
	case "optical", "cd", "dvd", "bluray", "optisch":
		return "O"
	}
	return ""
}

func cmdDestroy(args []string) error {
	c := find("destroy")
	fs := flags(c)
	method := fs.String("method", "", "shred, degauss, crush, drill, incinerate")
	din := fs.String("din", "", "Sicherheitsstufe nach DIN 66399, z. B. H-4 oder E-5")
	particle := fs.String("particle", "", "erreichte Partikelgröße (Angabe des Vernichters)")
	model := fs.String("model", "", "Modell (falls kein Gerät angegeben)")
	serial := fs.String("serial", "", "Seriennummer")
	capS := fs.String("capacity", "", "Kapazität, z. B. 2T")
	media := fs.String("media", "", "Medienart: hdd, ssd, usb, sd, tape, optical")
	machine := fs.String("machine", "", "Vernichtungsgerät (Hersteller/Modell)")
	provider := fs.String("provider", "", "Dienstleister (falls extern)")
	witness := fs.String("witness", "", "Zeuge / Vier-Augen-Prinzip")
	wipeCert := fs.String("wipe-cert", "", "vorheriges fpt-Löschzertifikat (.json) verknüpfen")
	var photos multiFlag
	fs.Var(&photos, "photo", "Foto der Vernichtung (mehrfach möglich)")
	meta := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	m := strings.ToLower(*method)
	if destroyMethods[m] == "" {
		return fmt.Errorf("--method angeben: shred, degauss, crush, drill oder incinerate")
	}
	dev := &cert.DeviceSection{Model: *model, Serial: *serial}
	if *capS != "" {
		n, err := ui.ParseSize(*capS)
		if err != nil {
			return err
		}
		dev.Size = n
	}
	if len(pos) > 0 { // Angaben vom angeschlossenen Laufwerk übernehmen
		d, err := openRead(pos[0], false)
		if err != nil {
			return err
		}
		inf := disk.InfoFor(pos[0])
		dev = deviceSection(d, inf)
		d.Close()
		if *media == "" {
			*media = inf.MediaType()
		}
	}
	dev.MediaType = *media
	if dev.Model == "" && dev.Serial == "" {
		return fmt.Errorf("Datenträger angeben: GERÄT oder --model/--serial")
	}
	class := mediaClass(*media)
	if m == "degauss" && class != "" && class != "H" && class != "T" {
		return fmt.Errorf("Entmagnetisieren wirkt nicht bei %s (Flash-Speicher) – zerkleinern (--method shred)", *media)
	}
	lvl := strings.ToUpper(strings.ReplaceAll(*din, " ", ""))
	if lvl != "" {
		if dinLevels[lvl] == "" {
			return fmt.Errorf("unbekannte DIN-66399-Stufe %q (z. B. H-4, E-5, T-3, O-4)", *din)
		}
		if class != "" && lvl[:1] != class {
			return fmt.Errorf("Stufe %s passt nicht zur Medienart %s (Klasse %s-…)", lvl, *media, class)
		}
	}
	p := cert.NewPayload("destruction", fpt.AppName, fpt.Version)
	p.Device = dev
	p.Standard = destroyMethods[m]
	if lvl != "" {
		p.Standard = fmt.Sprintf(ui.N("DIN 66399 Sicherheitsstufe %s (%s) – %s"), lvl, dinLevels[lvl], destroyMethods[m])
	}
	p.Result = "ERFOLGREICH"
	for _, kv := range [][2]string{{ui.N("Erreichte Partikelgröße"), *particle}, {ui.N("Vernichtungsgerät"), *machine}, {ui.N("Dienstleister"), *provider}, {ui.N("Zeuge"), *witness}} {
		if kv[1] != "" {
			p.Summary = append(p.Summary, cert.KV{K: kv[0], V: kv[1]})
		}
	}
	for _, ph := range photos {
		h, n, err := fall.FileHash(ph)
		if err != nil {
			return fmt.Errorf("Foto %s: %v", ph, err)
		}
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Foto ") + filepath.Base(ph), V: fmt.Sprintf(ui.N("SHA-256 %s (%s)"), h, ui.SI(n))})
	}
	purged := false
	if *wipeCert != "" {
		wp, _, err := cert.Verify(*wipeCert, "")
		if err != nil {
			return fmt.Errorf("Löschzertifikat ungültig: %v", err)
		}
		if dev.Serial != "" && wp.Device != nil && wp.Device.Serial != "" && wp.Device.Serial != dev.Serial {
			return fmt.Errorf("Löschzertifikat gehört zu Seriennummer %s, nicht %s", wp.Device.Serial, dev.Serial)
		}
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Vorherige Löschung"), V: fmt.Sprintf(ui.N("Zertifikat %s vom %s – %s, %s (Signatur gültig)"),
			wp.CertificateID, wp.Created.Format("02.01.2006"), wp.Standard, wp.Result)})
		purged = wp.Result == "ERFOLGREICH" && wp.Compliance != nil && wp.Compliance.Level == "Purge"
	}
	p.Compliance = destroyCompliance(purged)
	md := meta()
	if md.dir == "" {
		md.dir = "zertifikate"
	}
	return documentDestruction(md, p, dev)
}

// documentDestruction speichert den Nachweis; ohne ihn ist der Befehl gescheitert.
func documentDestruction(m certMeta, p *cert.Payload, dev *cert.DeviceSection) error {
	if err := writeCert(m, p); err != nil {
		return fmt.Errorf("Vernichtung nicht dokumentiert: %v", err)
	}
	ui.OK("Vernichtung dokumentiert: %s, %s", dev.Model+" "+dev.Serial, p.Standard)
	return nil
}

// multiFlag nimmt eine Option mehrfach an.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }
