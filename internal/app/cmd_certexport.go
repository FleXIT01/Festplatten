package app

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"github.com/flexit01/festplatten/internal/csvsafe"
	"io"
	"os"
	"strings"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// certRecord ist eine Zeile des Zertifikat-Exports – flach, für Tabellenkalkulation, Inventar- und
// Ticketsysteme (Import per CSV) oder Skripte (JSON).
type certRecord struct {
	File          string `json:"file"`
	Signature     string `json:"signature"` // gültig / ungültig: Grund
	CertificateID string `json:"certificate_id,omitempty"`
	Created       string `json:"created,omitempty"`
	Kind          string `json:"kind,omitempty"`
	Result        string `json:"result,omitempty"`
	AssetTag      string `json:"asset_tag,omitempty"`
	Customer      string `json:"customer,omitempty"`
	Operator      string `json:"operator,omitempty"`
	Organization  string `json:"organization,omitempty"`
	Model         string `json:"model,omitempty"`
	Serial        string `json:"serial,omitempty"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	Media         string `json:"media,omitempty"`
	Method        string `json:"method,omitempty"`
	Level         string `json:"nist_level,omitempty"`
	Technique     string `json:"ieee2883_technique,omitempty"`
	PCVendor      string `json:"computer_vendor,omitempty"`
	PCModel       string `json:"computer_model,omitempty"`
	PCSerial      string `json:"computer_serial,omitempty"`
	ChainSeq      int    `json:"chain_seq,omitempty"`
	Fingerprint   string `json:"key_fingerprint,omitempty"`
}

var certCSVHeader = []string{"Datei", "Signatur", "Zertifikat", "Erstellt", "Art", "Ergebnis", "Inventarnr.", "Kunde", "Bearbeiter",
	"Organisation", "Modell", "Seriennummer", "Größe (Byte)", "Medium", "Verfahren", "Stufe (NIST 800-88)", "Technik (IEEE 2883)",
	"Rechner-Hersteller", "Rechner-Modell", "Rechner-Seriennr.", "Prüfkette Nr.", "Schlüssel-Fingerabdruck"}

func (r certRecord) csvRow() []string {
	size, seq := "", ""
	if r.SizeBytes > 0 {
		size = fmt.Sprint(r.SizeBytes)
	}
	if r.ChainSeq > 0 {
		seq = fmt.Sprint(r.ChainSeq)
	}
	return []string{r.File, r.Signature, r.CertificateID, r.Created, r.Kind, r.Result, r.AssetTag, r.Customer, r.Operator,
		r.Organization, r.Model, r.Serial, size, r.Media, r.Method, r.Level, r.Technique, r.PCVendor, r.PCModel, r.PCSerial, seq, r.Fingerprint}
}

func certToRecord(file string, p *cert.Payload, env *cert.Envelope) certRecord {
	r := certRecord{File: file, Signature: "gültig", CertificateID: p.CertificateID, Created: p.Created.Format("2006-01-02 15:04:05"),
		Kind: p.Kind, Result: p.Result, AssetTag: p.AssetTag, Customer: p.Customer, Operator: p.Operator, Organization: p.Organization,
		Method: p.Standard}
	if env != nil {
		r.Fingerprint = env.Fingerprint
	}
	if d := p.Device; d != nil {
		r.Model, r.Serial, r.SizeBytes = d.Model, d.Serial, d.Size
		r.Media = strings.Trim(d.MediaType+" "+d.Transport, " ")
	}
	if c := p.Compliance; c != nil {
		r.Level, r.Technique = c.Level, c.Technique
		if r.Level == "" {
			r.Level = "keine Stufe"
		}
	}
	if c := p.Computer; c != nil {
		r.PCVendor, r.PCModel, r.PCSerial = c.Vendor, c.Model, c.Serial
	}
	if p.Chain != nil {
		r.ChainSeq = p.Chain.Seq
	}
	return r
}

// certExport schreibt alle Zertifikate als CSV (Excel, Semikolon, UTF-8 mit BOM) oder JSON (Endung .json).
// Zertifikate mit ungültiger Signatur erscheinen nur mit Dateiname und Grund – ihr Inhalt ist nicht belegt.
func certExport(args []string, pub, out string) error {
	files, err := collectCerts(args)
	if err != nil {
		return err
	}
	var recs []certRecord
	invalid := 0
	for _, f := range files {
		p, env, err := cert.Verify(f, pub)
		if err != nil {
			invalid++
			recs = append(recs, certRecord{File: f, Signature: "ungültig: " + err.Error()})
			continue
		}
		recs = append(recs, certToRecord(f, p, env))
	}
	if out == "" {
		out = "fpt-zertifikate.csv"
	}
	var w io.Writer = os.Stdout
	if out != "-" {
		if err := disk.GuardOutput(out); err != nil {
			return err
		}
		f, err := createOutput(out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	if strings.HasSuffix(strings.ToLower(out), ".json") {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(recs); err != nil {
			return err
		}
	} else {
		if out != "-" {
			io.WriteString(w, "\xef\xbb\xbf") // BOM, damit Excel UTF-8 erkennt
		}
		cw := csv.NewWriter(w)
		cw.Comma = ';'
		cw.Write(certCSVHeader)
		for _, r := range recs {
			cw.Write(csvsafe.Row(r.csvRow()))
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return err
		}
	}
	if out != "-" {
		ui.OK("%d Zertifikate exportiert: %s", len(recs)-invalid, out)
	}
	if invalid > 0 {
		ui.Warn("%d Datei(en) mit ungültiger Signatur – nur mit Dateiname und Grund aufgeführt", invalid)
	}
	return nil
}
