package cert

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// Das PDF ist Byte für Byte festgehalten (kurz, mit allen Feldern, mehrseitig,
// Fehlschlag, Seitenumbruch vor der Signatur und vor den Unterschriften):
// ein Umbau an RenderPDF darf daran nichts ändern. Verglichen wird entpackt: Wie
// zlib packt, hängt von der Go-Version ab.
func TestRenderPDFBytegenau(t *testing.T) {
	alt := ui.Lang
	ui.SetLang("de")
	defer ui.SetLang(alt)
	env := &Envelope{Fingerprint: "AB:CD:EF:01:23:45:67:89", PublicKey: "cHVibGljLWtleS1wdWJsaWMta2V5LXB1YmxpYy1rZXk=",
		Signature: "c2lnbmF0dXItc2lnbmF0dXItc2lnbmF0dXItc2lnbmF0dXItc2lnbmF0dXItc2lnbmF0dXItc2lnbmF0dXI="}
	kurz := &Payload{CertificateID: "FPT-TEST-0001", Kind: "disk-wipe", Tool: "fpt", ToolVersion: "1.0",
		Created: time.Date(2024, 3, 5, 10, 20, 30, 0, time.UTC), Host: "rechner", OS: "linux/amd64", Result: "ERFOLGREICH"}
	voll := *kurz
	voll.Operator, voll.Organization, voll.Customer, voll.AssetTag = "Muster", "Firma", "Kunde", "INV-4711"
	voll.Chain = &ChainLink{Seq: 2, Prev: "0123456789abcdef0123456789abcdef"}
	voll.Device = &DeviceSection{Path: "/dev/sdz", Model: "Testplatte", Serial: "SN-123456", Size: 1 << 40, SectorSize: 512, Transport: "sata", MediaType: "SSD", Firmware: "F1"}
	lang := voll
	for i := 0; i < 60; i++ {
		lang.Summary = append(lang.Summary, KV{K: fmt.Sprintf("Angabe %d mit einer recht langen Beschriftung", i), V: "Wert"})
	}
	lang.Notes = "Bemerkung"
	schlecht := voll
	schlecht.Result = "FEHLGESCHLAGEN"
	umbruch := *kurz
	for i := 0; i < 23; i++ {
		umbruch.Summary = append(umbruch.Summary, KV{K: "k", V: "v"})
	}
	lange := *env
	lange.Signature = strings.Repeat("c2lnbmF0dXIg", 300)
	for _, c := range []struct {
		name string
		p    *Payload
		env  *Envelope
		want string
	}{
		{"kurz", kurz, env, "20718:3aaeeffceb61522a9f5cea8d2f581eac175c3c5d3714a1a8147020744037f00b"},
		{"voll", &voll, env, "29026:2c29d81c5270ed7fdaa213c7e6bd5fe6c3cd183bb233304dd382783597cb5493"},
		{"mehrseitig", &lang, env, "46093:cb2e78d7fca90343d2a7879dce585e45f11ab2b934c6954c70bc022b281d32f7"},
		{"fehlgeschlagen", &schlecht, env, "29493:9424eeafdb5aaaa615a18c1453e58cc14e802d3baf024846f0ac5db60c26c276"},
		{"Umbruch vor der Signatur", &umbruch, env, "25149:4dd08400b88983e4b37779ea996e73a92c27b6d3b276fa7ed0f025b7dd48989d"},
		{"Umbruch vor den Unterschriften", kurz, &lange, "26258:c69f8810ba54103588c72b051e3021ee6b14b63e095ed4102277ae98958a3fd7"},
	} {
		b := unpackPDF(t, RenderPDF(c.p, c.env))
		if got := fmt.Sprintf("%d:%x", len(b), sha256.Sum256(b)); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
}

var (
	pdfLength = regexp.MustCompile(`/Length \d+`)
	pdfXref   = regexp.MustCompile(`(?s)xref\n.*`) // Adressen der Objekte: folgen aus den Längen
)

// unpackPDF ersetzt jeden gepackten Datenstrom durch seinen Inhalt und lässt die Längenangaben weg.
func unpackPDF(t *testing.T, b []byte) []byte {
	var out []byte
	for n := 0; ; n++ {
		i := bytes.Index(b, []byte("\nstream\n"))
		if i < 0 {
			if n == 0 {
				t.Fatal("kein Datenstrom im PDF")
			}
			return append(out, pdfXref.ReplaceAll(b, nil)...)
		}
		i += len("\nstream\n")
		out = append(out, pdfLength.ReplaceAll(b[:i], nil)...)
		r := bytes.NewReader(b[i:])
		z, err := zlib.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, data...)
		b = b[len(b)-r.Len():]
	}
}
