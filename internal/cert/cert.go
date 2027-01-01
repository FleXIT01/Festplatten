// Package cert erzeugt manipulationssichere (Ed25519-signierte) Lösch- und
// Prüfzertifikate als JSON, HTML (druckbar/PDF) und Text.
package cert

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/ui"
)

// DeviceSection beschreibt das gelöschte Medium.
type DeviceSection struct {
	Path           string `json:"path"`
	Model          string `json:"model"`
	Serial         string `json:"serial"`
	Firmware       string `json:"firmware,omitempty"`
	Size           int64  `json:"size_bytes"`
	SectorSize     int    `json:"sector_size"`
	Transport      string `json:"transport"`
	MediaType      string `json:"media_type"`
	HPA            string `json:"hpa,omitempty"`
	DCO            string `json:"dco,omitempty"`
	SmartHealth    string `json:"smart_health,omitempty"`
	PowerOnHours   int64  `json:"power_on_hours,omitempty"`
	NativeCapacity int64  `json:"native_capacity_bytes,omitempty"`
	// SMART-Momentaufnahmen vor und nach der Löschung (gerichtsfeste Prüfkette:
	// derselbe Datenträger, keine neuen Defekte während des Vorgangs).
	SmartBefore *SmartSnapshot `json:"smart_before,omitempty"`
	SmartAfter  *SmartSnapshot `json:"smart_after,omitempty"`
}

// SmartSnapshot ist eine SMART-Momentaufnahme für den Vorher/Nachher-Vergleich.
type SmartSnapshot struct {
	Health       string `json:"health,omitempty"`
	HealthPct    int    `json:"health_percent,omitempty"`
	PowerOnHours int64  `json:"power_on_hours,omitempty"`
	Reallocated  int64  `json:"reallocated_sectors"`
	Pending      int64  `json:"pending_sectors"`
	TemperatureC int    `json:"temperature_c,omitempty"`
}

// ComputerSection beschreibt den Rechner, in dem das Laufwerk eingebaut war (für Wiederverkauf/ITAD).
type ComputerSection struct {
	Vendor       string  `json:"vendor,omitempty"`
	Model        string  `json:"model,omitempty"`
	Serial       string  `json:"serial,omitempty"`
	SKU          string  `json:"sku,omitempty"`
	UUID         string  `json:"uuid,omitempty"`
	BoardVendor  string  `json:"board_vendor,omitempty"`
	BoardModel   string  `json:"board_model,omitempty"`
	BIOS         string  `json:"bios,omitempty"`
	CPU          string  `json:"cpu,omitempty"`
	CPUCores     int     `json:"cpu_cores,omitempty"`
	RAMBytes     int64   `json:"ram_bytes,omitempty"`
	BatteryPct   float64 `json:"battery_health_pct,omitempty"` // volle Kapazität in % der Nennkapazität
	BatteryCycle int     `json:"battery_cycles,omitempty"`
	ChassisType  string  `json:"chassis,omitempty"`
}

// Payload ist der signierte Inhalt.
type Payload struct {
	CertificateID string           `json:"certificate_id"`
	Kind          string           `json:"kind"` // disk-wipe, sanitize, file-shred, freespace-wipe
	Tool          string           `json:"tool"`
	ToolVersion   string           `json:"tool_version"`
	Created       time.Time        `json:"created"`
	Operator      string           `json:"operator,omitempty"`
	Organization  string           `json:"organization,omitempty"`
	Customer      string           `json:"customer,omitempty"`
	AssetTag      string           `json:"asset_tag,omitempty"`
	Notes         string           `json:"notes,omitempty"`
	Logo          string           `json:"-"` // eingebettetes Firmenlogo (data-URI), nicht signiert/gespeichert
	Host          string           `json:"host"`
	OS            string           `json:"os"`
	Device        *DeviceSection   `json:"device,omitempty"`
	Computer      *ComputerSection `json:"computer,omitempty"`
	Standard      string           `json:"standard"`
	Compliance    *Compliance      `json:"compliance,omitempty"` // Einstufung nach NIST SP 800-88 Rev. 2 / IEEE 2883
	Result        string           `json:"result"`               // ERFOLGREICH / FEHLGESCHLAGEN
	Details       json.RawMessage  `json:"details,omitempty"`
	Summary       []KV             `json:"summary,omitempty"`
	Chain         *ChainLink       `json:"chain,omitempty"` // Position in der Prüfkette (mehrere Läufe)
}

// Bezugsdokumente der Einstufung. NIST SP 800-88 Rev. 2 (September 2025) beschreibt das Löschprogramm und die
// Stufen; die Verfahren je Datenträger verweist sie (außer der kryptografischen Löschung) auf IEEE 2883.
const (
	NISTRef = "NIST SP 800-88 Rev. 2 (09/2025)"
	IEEERef = "IEEE 2883-2022"
)

// Compliance ordnet eine Löschung den Normen zu – nur so weit, wie das Verfahren es trägt.
type Compliance struct {
	Level     string `json:"level"`               // Clear, Purge, Destroy; leer: keine Stufe erreicht
	Technique string `json:"technique,omitempty"` // Verfahren in der Sprache von IEEE 2883 (Overwrite, Block Erase, Cryptographic Erase …)
	NIST      string `json:"nist"`                // Bezug (NISTRef)
	IEEE      string `json:"ieee,omitempty"`      // Bezug (IEEERef), leer, wenn IEEE 2883 das Verfahren nicht abdeckt
	Note      string `json:"note,omitempty"`      // Einschränkung der Einstufung
}

// KV ist ein Schlüssel-Wert-Paar für die Darstellung.
type KV struct {
	K string `json:"k"`
	V string `json:"v"`
}

// Envelope ist die Zertifikatsdatei.
type Envelope struct {
	Payload     json.RawMessage `json:"payload"`
	PublicKey   string          `json:"public_key"`
	Fingerprint string          `json:"key_fingerprint"`
	Signature   string          `json:"signature"`
	Algorithm   string          `json:"algorithm"`
}

// NewPayload füllt Standardfelder.
func NewPayload(kind, tool, version string) *Payload {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	h := hex.EncodeToString(id)
	host, _ := os.Hostname()
	return &Payload{
		CertificateID: fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:]),
		Kind:          kind, Tool: tool, ToolVersion: version, Created: time.Now(),
		Host: host, OS: runtime.GOOS + "/" + runtime.GOARCH,
	}
}

// KeyDir liefert das Verzeichnis für den Signaturschlüssel.
func KeyDir() string {
	if d := os.Getenv("FPT_KEY_DIR"); d != "" {
		return d
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "fpt")
	}
	return ".fpt"
}

// LoadOrCreateKey lädt den Signaturschlüssel oder erzeugt ihn.
func LoadOrCreateKey() (ed25519.PrivateKey, error) {
	dir := KeyDir()
	p := filepath.Join(dir, "signing.key")
	if b, err := os.ReadFile(p); err == nil {
		raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(raw) == ed25519.SeedSize {
			return ed25519.NewKeyFromSeed(raw), nil
		}
		return nil, fmt.Errorf("Schlüsseldatei %s beschädigt", p)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := atomicfile.Write(p, []byte(hex.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		return nil, err
	}
	pub := priv.Public().(ed25519.PublicKey)
	_ = atomicfile.Write(filepath.Join(dir, "signing.pub"), []byte(hex.EncodeToString(pub)+"\n"), 0o644)
	return priv, nil
}

// Fingerprint eines öffentlichen Schlüssels (SHA-256, gekürzt, gruppiert).
func Fingerprint(pub []byte) string {
	h := sha256.Sum256(pub)
	s := strings.ToUpper(hex.EncodeToString(h[:16]))
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:i+4])
	}
	return strings.Join(parts, ":")
}

// Sign signiert den Payload.
func Sign(p *Payload, key ed25519.PrivateKey) (*Envelope, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var c bytes.Buffer
	if err := json.Compact(&c, raw); err != nil {
		return nil, err
	}
	pub := key.Public().(ed25519.PublicKey)
	sig := ed25519.Sign(key, c.Bytes())
	return &Envelope{Payload: c.Bytes(), PublicKey: hex.EncodeToString(pub), Fingerprint: Fingerprint(pub),
		Signature: hex.EncodeToString(sig), Algorithm: "Ed25519 über kompaktes JSON des payload"}, nil
}

// Verify prüft die Signatur einer Zertifikatsdatei.
func Verify(path string, trustedPub string) (*Payload, *Envelope, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return VerifyBytes(b, trustedPub)
}

// VerifyBytes prüft ein Zertifikat im Speicher (z. B. per Netz empfangen).
func VerifyBytes(b []byte, trustedPub string) (*Payload, *Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, nil, fmt.Errorf("keine gültige Zertifikatsdatei: %v", err)
	}
	pub, err := hex.DecodeString(env.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, &env, errors.New("öffentlicher Schlüssel ungültig")
	}
	sig, err := hex.DecodeString(env.Signature)
	if err != nil {
		return nil, &env, errors.New("Signatur ungültig kodiert")
	}
	var c bytes.Buffer
	if err := json.Compact(&c, env.Payload); err != nil {
		return nil, &env, err
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), c.Bytes(), sig) {
		return nil, &env, errors.New("SIGNATUR UNGÜLTIG – Zertifikat wurde verändert")
	}
	if trustedPub != "" && !strings.EqualFold(strings.TrimSpace(trustedPub), env.PublicKey) {
		return nil, &env, errors.New("Signatur gültig, aber von einem anderen (nicht vertrauenswürdigen) Schlüssel")
	}
	var p Payload
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		return nil, &env, err
	}
	return &p, &env, nil
}

// Write speichert JSON, HTML und TXT; liefert die Pfade.
func Write(dir string, p *Payload) ([]string, error) {
	files, _, err := writeSigned(dir, p)
	return files, err
}

// writeSigned signiert und schreibt die Zertifikatsdateien und liefert zusätzlich
// die Hülle (für die Prüfkette, die den signierten Payload hasht).
func writeSigned(dir string, p *Payload) ([]string, *Envelope, error) {
	key, err := LoadOrCreateKey()
	if err != nil {
		return nil, nil, fmt.Errorf("Signaturschlüssel: %v", err)
	}
	env, err := Sign(p, key)
	if err != nil {
		return nil, nil, err
	}
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	serial := "unbekannt"
	if p.Device != nil && p.Device.Serial != "" {
		serial = sanitizeName(p.Device.Serial)
	}
	name := "fpt-zertifikat"
	if p.Kind == KindWork {
		name = "fpt-nachweis"
	}
	base := filepath.Join(dir, fmt.Sprintf(name+"-%s-%s-%s", p.Created.Format("20060102-150405"), serial, p.CertificateID[:8]))
	jb, _ := json.MarshalIndent(env, "", "  ")
	files := []string{base + ".json", base + ".html", base + ".txt"}
	if err := atomicfile.Write(files[0], jb, 0o644); err != nil {
		return nil, nil, err
	}
	if err := atomicfile.Write(files[1], []byte(RenderHTML(p, env)), 0o644); err != nil {
		return nil, nil, err
	}
	if err := atomicfile.Write(files[2], []byte(RenderText(p, env)), 0o644); err != nil {
		return nil, nil, err
	}
	if err := atomicfile.Write(base+".pdf", RenderPDF(p, env), 0o644); err == nil {
		files = append(files, base+".pdf")
	}
	return files, env, nil
}

func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

func humanSize(n int64) string {
	f := float64(n)
	u := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1000 && i < len(u)-1 {
		f /= 1000
		i++
	}
	return fmt.Sprintf("%.2f %s (%d Bytes)", f, u[i], n)
}

func rows(p *Payload) [][2]string {
	r := [][2]string{
		{ui.T("Zertifikats-ID"), p.CertificateID},
	}
	if p.Chain != nil && p.Chain.Seq > 0 {
		v := ui.Tf("Nr. %d", p.Chain.Seq)
		if p.Chain.Prev != "" {
			v += ui.Tf(" (Vorgänger-Hash %s…)", p.Chain.Prev[:12])
		} else {
			v += ui.T(" (erstes Glied)")
		}
		r = append(r, [2]string{ui.T("Prüfkette"), v})
	}
	r = append(r,
		[2]string{ui.T("Art"), kindName(p.Kind)},
		[2]string{ui.T("Erstellt"), p.Created.Format("02.01.2006 15:04:05 MST")},
		[2]string{ui.T("Werkzeug"), p.Tool + " " + p.ToolVersion},
		[2]string{ui.T("Rechner / OS"), p.Host + " / " + p.OS},
	)
	for _, kv := range [][2]string{{ui.T("Bearbeiter"), p.Operator}, {ui.T("Organisation"), p.Organization}, {ui.T("Kunde"), p.Customer}, {ui.T("Inventarnr."), p.AssetTag}} {
		if kv[1] != "" {
			r = append(r, kv)
		}
	}
	if d := p.Device; d != nil {
		if d.Path != "" {
			r = append(r, [2]string{ui.T("Gerät"), d.Path})
		}
		r = append(r, [2]string{ui.T("Modell"), d.Model}, [2]string{ui.T("Seriennummer"), d.Serial})
		if d.Size > 0 {
			r = append(r, [2]string{ui.T("Kapazität"), humanSize(d.Size)})
		}
		mt := d.MediaType
		if d.Transport != "" {
			mt += " / " + d.Transport
		}
		r = append(r, [2]string{ui.T("Medientyp / Bus"), mt})
		if d.SectorSize > 0 {
			r = append(r, [2]string{ui.T("Sektorgröße"), fmt.Sprintf("%d Bytes", d.SectorSize)})
		}
		if d.Firmware != "" {
			r = append(r, [2]string{ui.T("Firmware"), d.Firmware})
		}
		if d.NativeCapacity > 0 && d.NativeCapacity != d.Size {
			r = append(r, [2]string{ui.T("Native Kapazität (ATA)"), humanSize(d.NativeCapacity)})
		}
		if d.HPA != "" {
			r = append(r, [2]string{ui.T("HPA (versteckter Bereich)"), ui.TE(d.HPA)})
		}
		if d.DCO != "" {
			r = append(r, [2]string{"DCO", ui.TE(d.DCO)})
		}
		if d.SmartBefore != nil && d.SmartAfter != nil {
			r = append(r, [2]string{ui.T("SMART-Zustand (vorher → nachher)"), ui.TE(d.SmartBefore.Health) + " → " + ui.TE(d.SmartAfter.Health)})
			r = append(r, [2]string{ui.T("Defekte Sektoren (zugewiesen/schwebend, vorher → nachher)"),
				fmt.Sprintf("%d/%d → %d/%d", d.SmartBefore.Reallocated, d.SmartBefore.Pending, d.SmartAfter.Reallocated, d.SmartAfter.Pending)})
		} else if d.SmartHealth != "" {
			r = append(r, [2]string{ui.T("SMART-Zustand"), ui.TE(d.SmartHealth)})
		}
	}
	r = append(r, computerRows(p.Computer)...)
	std := ui.T("Verfahren / Standard")
	if p.Kind == KindWork {
		std = ui.T("Auftrag")
	}
	r = append(r, [2]string{std, tv(p.Standard)})
	if c := p.Compliance; c != nil {
		lvl := c.Level
		if lvl == "" {
			lvl = ui.T("keine Stufe erreicht")
		}
		r = append(r, [2]string{ui.Tf("Einstufung (%s)", c.NIST), lvl})
		if c.IEEE != "" {
			t := c.Level
			if c.Technique != "" {
				t += " – " + ui.TE(c.Technique)
			}
			r = append(r, [2]string{ui.Tf("Verfahren nach %s", c.IEEE), t})
		}
		if c.Note != "" {
			r = append(r, [2]string{ui.T("Einschränkung der Einstufung"), ui.TE(c.Note)})
		}
	}
	for _, kv := range p.Summary {
		r = append(r, [2]string{ui.TE(kv.K), tv(kv.V)})
	}
	if p.Notes != "" {
		r = append(r, [2]string{ui.T("Bemerkungen"), p.Notes})
	}
	return r
}

// computerRows beschreibt den Rechner, in dem das Laufwerk steckte.
func computerRows(c *ComputerSection) (r [][2]string) {
	if c == nil {
		return nil
	}
	if vm := strings.TrimSpace(c.Vendor + " " + c.Model); vm != "" {
		r = append(r, [2]string{ui.T("Rechner (Hersteller / Modell)"), vm})
	}
	for _, kv := range [][2]string{{ui.T("Rechner-Seriennummer"), c.Serial}, {ui.T("Rechner-Typ"), c.ChassisType}, {ui.T("Prozessor"), c.CPU}, {ui.T("BIOS/Firmware"), c.BIOS}} {
		if kv[1] != "" {
			r = append(r, kv)
		}
	}
	if c.RAMBytes > 0 {
		r = append(r, [2]string{ui.T("Arbeitsspeicher"), fmt.Sprintf("%.0f GB", float64(c.RAMBytes)/(1<<30))})
	}
	if c.BatteryPct > 0 {
		b := ui.Tf("%.0f %% der Nennkapazität", c.BatteryPct)
		if c.BatteryCycle > 0 {
			b += ui.Tf(", %d Ladezyklen", c.BatteryCycle)
		}
		r = append(r, [2]string{ui.T("Akku"), b})
	}
	return r
}

// KindWork ist ein Arbeitsnachweis: Klonen, Retten, Prüfen, Reparieren … Er bescheinigt nie eine Löschung.
const KindWork = "work"

func kindName(k string) string {
	switch k {
	case KindWork:
		return ui.T("Nachweis über eine Arbeit an einem Laufwerk (keine Löschung)")
	case "disk-wipe":
		return ui.T("Laufwerkslöschung (Überschreiben)")
	case "sanitize":
		return ui.T("Hardware-Sanitize (Firmware-Löschbefehl)")
	case "crypto-erase":
		return ui.T("Krypto-Löschung (Schlüssel vernichtet)")
	case "file-shred":
		return ui.T("Sicheres Löschen von Dateien")
	case "freespace-wipe":
		return ui.T("Überschreiben des freien Speichers")
	case "destruction":
		return ui.T("Physische Vernichtung des Datenträgers")
	case "mobile-wipe":
		return ui.T("Smartphone-Löschung (Werksreset)")
	case "write-block":
		return ui.T("Schreibschutz-Protokoll (forensisch: Laufwerk unverändert)")
	}
	return k
}

// tv übersetzt einen gespeicherten Wert für die Anzeige; mit „ · “ verbundene Teile einzeln.
func tv(v string) string {
	parts := strings.Split(v, " · ")
	for i, p := range parts {
		parts[i] = ui.TE(p)
	}
	return strings.Join(parts, " · ")
}

// certTitle: Löschzertifikat bzw. Vernichtungszertifikat in der eingestellten Sprache.
func certTitle(p *Payload) string {
	switch p.Kind {
	case "destruction":
		return ui.T("Vernichtungszertifikat")
	case KindWork:
		return ui.T("Arbeitsnachweis")
	}
	return ui.T("Löschzertifikat")
}

// htmlLang: Sprachangabe des HTML-Dokuments.
func htmlLang() string {
	if ui.Lang == "" || ui.Lang == "de" {
		return "de-AT"
	}
	return ui.Lang
}

// RenderText erzeugt eine Textfassung (Beschriftungen in der eingestellten Sprache; die signierten
// Daten in der JSON-Datei bleiben unverändert).
func RenderText(p *Payload, env *Envelope) string {
	var b strings.Builder
	b.WriteString("==============================================================\n")
	b.WriteString("               " + strings.ToUpper(certTitle(p)) + " – " + p.Tool + "\n")
	b.WriteString("==============================================================\n\n")
	b.WriteString(strings.ToUpper(ui.T("Ergebnis")) + ": " + ui.TE(p.Result) + "\n\n")
	for _, r := range rows(p) {
		b.WriteString(fmt.Sprintf("%-28s %s\n", r[0]+":", r[1]))
	}
	b.WriteString("\n--------------------------------------------------------------\n")
	b.WriteString(ui.T("Digitale Signatur") + " (Ed25519)\n")
	b.WriteString(ui.T("Schlüssel-Fingerabdruck") + ": " + env.Fingerprint + "\n")
	b.WriteString(ui.T("Signatur") + ": " + env.Signature + "\n")
	b.WriteString(ui.T("Prüfen mit: fpt cert verify <datei>.json") + "\n\n\n")
	b.WriteString(fmt.Sprintf("%-26s______________________   %s: __________\n", ui.T("Unterschrift Bearbeiter")+":", ui.T("Datum")))
	b.WriteString(fmt.Sprintf("%-26s______________________   %s: __________\n", ui.T("Zeuge / Zweitprüfung")+":", ui.T("Datum")))
	return b.String()
}

// RenderHTML erzeugt ein druckbares HTML-Zertifikat.
// logoHTML bettet das Firmenlogo ein, falls gesetzt (nur data:-URIs, kein externer Abruf).
func logoHTML(p *Payload) string {
	if strings.HasPrefix(p.Logo, "data:image/") {
		return `<img src="` + p.Logo + `" alt="" style="max-height:64px;max-width:240px;margin-bottom:.5em;display:block">`
	}
	return ""
}

func RenderHTML(p *Payload, env *Envelope) string {
	ok := p.Result == "ERFOLGREICH"
	badge := "#1a7f37"
	if !ok {
		badge = "#cf222e"
	}
	var tr strings.Builder
	for _, r := range rows(p) {
		tr.WriteString("<tr><th>" + html.EscapeString(r[0]) + "</th><td>" + html.EscapeString(r[1]) + "</td></tr>\n")
	}
	var details string
	if len(p.Details) > 0 {
		var pretty bytes.Buffer
		if json.Indent(&pretty, p.Details, "", "  ") == nil {
			details = "<details><summary>" + html.EscapeString(ui.T("Technisches Protokoll")) + "</summary><pre>" + html.EscapeString(pretty.String()) + "</pre></details>"
		}
	}
	return `<!DOCTYPE html>
<html lang="` + htmlLang() + `"><head><meta charset="utf-8"><title>` + html.EscapeString(certTitle(p)) + ` ` + html.EscapeString(p.CertificateID) + `</title>
<style>
body{font-family:Segoe UI,Helvetica,Arial,sans-serif;max-width:860px;margin:2em auto;color:#1f2328;padding:0 1em}
h1{margin:0;font-size:1.7em}.sub{color:#57606a}
.head{display:flex;justify-content:space-between;align-items:center;border-bottom:3px solid #0969da;padding-bottom:.8em}
.badge{background:` + badge + `;color:#fff;padding:.5em 1.1em;border-radius:6px;font-weight:700;font-size:1.2em}
table{width:100%;border-collapse:collapse;margin:1.2em 0}th,td{text-align:left;padding:.45em .6em;border-bottom:1px solid #d0d7de;vertical-align:top}
th{width:34%;color:#57606a;font-weight:600}
.sig{font-family:Consolas,monospace;font-size:.78em;word-break:break-all;background:#f6f8fa;padding:.8em;border-radius:6px}
.signline{display:flex;gap:3em;margin-top:3em}.signline div{flex:1;border-top:1px solid #1f2328;padding-top:.3em;color:#57606a}
pre{font-size:.75em;background:#f6f8fa;padding:1em;overflow:auto}
.bcs{display:flex;gap:2em;flex-wrap:wrap;margin-top:1em}.bc{margin:0}.bc svg{display:block;max-width:100%}.bc figcaption{font-size:.8em;color:#57606a}
@media print{details{display:none}body{margin:0}}
</style></head><body>
<div class="head"><div>` + logoHTML(p) + `<h1>` + html.EscapeString(certTitle(p)) + `</h1><div class="sub">` + html.EscapeString(kindName(p.Kind)) + `</div></div>
<div class="badge">` + html.EscapeString(ui.TE(p.Result)) + `</div></div>
` + barcodesHTML(p) + `
<table>` + tr.String() + `</table>
<h3>` + html.EscapeString(ui.T("Digitale Signatur")) + `</h3>
<div class="sig">` + html.EscapeString(ui.T("Algorithmus")) + `: Ed25519<br>` + html.EscapeString(ui.T("Schlüssel-Fingerabdruck")) + `: ` + html.EscapeString(env.Fingerprint) + `<br>` + html.EscapeString(ui.T("Öffentlicher Schlüssel")) + `: ` + html.EscapeString(env.PublicKey) + `<br>` + html.EscapeString(ui.T("Signatur")) + `: ` + html.EscapeString(env.Signature) + `</div>
<p class="sub">` + html.EscapeString(ui.T("Die Echtheit lässt sich mit „fpt cert verify“ und der zugehörigen JSON-Datei prüfen. Jede nachträgliche Änderung macht die Signatur ungültig.")) + `</p>
` + details + `
<div class="signline"><div>` + html.EscapeString(ui.T("Ort, Datum")) + `</div><div>` + html.EscapeString(ui.T("Unterschrift Bearbeiter")) + `</div><div>` + html.EscapeString(ui.T("Unterschrift Prüfer")) + `</div></div>
</body></html>`
}
