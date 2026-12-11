package cert

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

// FuzzVerifyBytes: Zertifikate kommen per Netz (Zentrale) oder vom USB-Stick – beliebige Bytes
// dürfen die Prüfung nicht abstürzen lassen; „gültig“ heißt immer: Signatur stimmt.
func FuzzVerifyBytes(f *testing.F) {
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	p := NewPayload("disk-wipe", "fpt", "test")
	p.Device = &DeviceSection{Model: "M", Serial: "S"}
	env, _ := Sign(p, key)
	good, _ := json.Marshal(env)
	f.Add(good)
	f.Add([]byte(`{"payload":null,"public_key":"","signature":""}`))
	f.Add([]byte(`{"payload":"x","public_key":"` + strings.Repeat("00", 32) + `","signature":"zz"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		pl, e, err := VerifyBytes(b, "")
		if err != nil {
			return
		}
		if pl == nil || e == nil {
			t.Fatal("gültig ohne Inhalt")
		}
		// alles, was als gültig gilt, muss sich auch anzeigen lassen
		_ = RenderText(pl, e)
		_ = RenderHTML(pl, e)
		_ = RenderPDF(pl, e)
		_ = LabelText(pl)
		_ = RenderLabels([]*Payload{pl}, "62x29")
	})
}

// FuzzRenderFields: Texte im Zertifikat (Modell, Seriennummer, Kunde …) stammen vom Laufwerk bzw.
// vom Bearbeiter; Anzeige als HTML/PDF/Etikett darf nicht abstürzen und HTML nie einschleusen.
func FuzzRenderFields(f *testing.F) {
	f.Add("Samsung SSD 870", "S6PXNS0T123", "Kunde GmbH", int64(1e12))
	f.Add("<script>alert(1)</script>", `"><img src=x onerror=1>`, "(\\) %PDF )Tj", int64(-1))
	f.Add("\xff\xfe\x00", "", "ÄÖÜß€‮", int64(1<<62))
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	f.Fuzz(func(t *testing.T, model, serial, customer string, size int64) {
		p := NewPayload("disk-wipe", "fpt", "test")
		p.Device = &DeviceSection{Model: model, Serial: serial, Size: size}
		p.Customer, p.AssetTag, p.Operator, p.Host = customer, serial, customer, model
		p.Computer = &ComputerSection{Vendor: customer, Model: model, Serial: serial}
		env, err := Sign(p, key)
		if err != nil {
			return
		}
		h := RenderHTML(p, env)
		for _, v := range []string{model, serial, customer} {
			if len(v) > 3 && strings.ContainsAny(v, "<>\"") && strings.Contains(h, v) {
				t.Fatalf("Feld %q unmaskiert im HTML", v)
			}
		}
		_ = RenderText(p, env)
		if pdf := RenderPDF(p, env); len(pdf) < 8 || string(pdf[:5]) != "%PDF-" {
			t.Fatal("PDF ungültig")
		}
		_ = RenderLabels([]*Payload{p}, "a4")
	})
}
