package app

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// collectCerts sammelt Zertifikatsdateien aus Dateien und Ordnern (…zertifikat….json).
func collectCerts(args []string) ([]string, error) {
	var files []string
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil {
			return nil, err
		}
		if st.IsDir() {
			ents, _ := os.ReadDir(a)
			for _, e := range ents {
				if strings.HasSuffix(e.Name(), ".json") && strings.Contains(e.Name(), "zertifikat") {
					files = append(files, filepath.Join(a, e.Name()))
				}
			}
		} else {
			files = append(files, a)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("keine Zertifikate (…zertifikat….json) gefunden")
	}
	return files, nil
}

// certReport baut aus mehreren Zertifikaten (Dateien oder Ordner) einen Sammel-Löschbericht als PDF.
func certReport(args []string, pub, out string) error {
	files, err := collectCerts(args)
	if err != nil {
		return err
	}
	var ps []*cert.Payload
	var invalid int
	for _, f := range files {
		p, _, err := cert.Verify(f, pub)
		if err != nil {
			invalid++
			continue
		}
		ps = append(ps, p)
	}
	if len(ps) == 0 {
		return fmt.Errorf("kein gültiges Zertifikat (prüfen mit fpt cert verify)")
	}
	cfg := config.Load()
	var logo []byte
	if strings.HasPrefix(cfg.LogoDataURI, "data:") {
		if i := strings.Index(cfg.LogoDataURI, ","); i > 0 {
			logo, _ = base64.StdEncoding.DecodeString(cfg.LogoDataURI[i+1:])
		}
	}
	if out == "" {
		out = "fpt-loeschbericht.pdf"
	}
	title := "Löschbericht"
	pdf := cert.RenderReportPDF(ps, title, cfg.Organization, logo)
	if err := disk.GuardOutput(out); err != nil {
		return err
	}
	if err := os.WriteFile(out, pdf, 0o644); err != nil {
		return err
	}
	ui.OK("Sammel-Löschbericht: %s (%d Zertifikate)", out, len(ps))
	if invalid > 0 {
		ui.Warn("%d Datei(en) ohne gültige Signatur ausgelassen", invalid)
	}
	return nil
}
