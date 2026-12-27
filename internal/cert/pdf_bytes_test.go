package cert

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// Das PDF ist Byte für Byte festgehalten (kurz, mit allen Feldern, mehrseitig,
// Fehlschlag, Seitenumbruch vor der Signatur und vor den Unterschriften):
// ein Umbau an RenderPDF darf daran nichts ändern.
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
		{"kurz", kurz, env, "4167:6797dff7d6e281eefaaf1cbd669aa20c4682cfaf542de336c1b3d54d76411c7f"},
		{"voll", &voll, env, "5223:20d3ef89625385dc9efce39099434238bcbb11c2d3263e53c68567fad6abdf9b"},
		{"mehrseitig", &lang, env, "7813:d87665da365f8f570d07f97a5c4d103332f10fc133c760c062315a48cb094001"},
		{"fehlgeschlagen", &schlecht, env, "5254:2294912f3efa339692208e00f4f886ab2226fa05d68cac8c1ca15668655a8de1"},
		{"Umbruch vor der Signatur", &umbruch, env, "4915:415dc141607aebf877645d187203c7ae5ca521bd2eb671c0a93079d35340843c"},
		{"Umbruch vor den Unterschriften", kurz, &lange, "4958:e06f57f2a13bee97852d1979763d6e267a25d4e450db95ce0ce3896ca3c086cb"},
	} {
		b := RenderPDF(c.p, c.env)
		if got := fmt.Sprintf("%d:%x", len(b), sha256.Sum256(b)); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
}
