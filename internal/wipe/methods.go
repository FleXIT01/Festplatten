// Package wipe implementiert das Überschreiben von Laufwerken nach
// internationalen Löschstandards inklusive Verifikation.
package wipe

import (
	"fmt"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
)

// PassKind ist die Art eines Durchgangs.
type PassKind int

const (
	PassPattern    PassKind = iota // festes Byte-Muster
	PassRandom                     // kryptografischer Zufall (AES-256-CTR)
	PassComplement                 // bitweises Komplement des vorherigen Durchgangs
)

// Pass beschreibt einen Überschreibdurchgang.
type Pass struct {
	Kind    PassKind
	Pattern []byte
}

func (p Pass) String() string {
	switch p.Kind {
	case PassRandom:
		return "Zufall"
	case PassComplement:
		return "Komplement"
	}
	parts := make([]string, len(p.Pattern))
	for i, b := range p.Pattern {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return "0x" + strings.Join(parts, "")
}

// Method ist ein Löschverfahren.
type Method struct {
	ID          string
	Name        string
	Description string
	Passes      []Pass
	// VerifyLast: Standard verlangt Verifikation des letzten Durchgangs.
	VerifyLast bool
}

func pat(b ...byte) Pass { return Pass{Kind: PassPattern, Pattern: b} }

var (
	rnd  = Pass{Kind: PassRandom}
	comp = Pass{Kind: PassComplement}
)

func repeat(p Pass, n int) []Pass {
	out := make([]Pass, n)
	for i := range out {
		out[i] = p
	}
	return out
}

func concat(ps ...[]Pass) []Pass {
	var out []Pass
	for _, p := range ps {
		out = append(out, p...)
	}
	return out
}

func gutmann() []Pass {
	mid := []Pass{
		pat(0x55), pat(0xAA), pat(0x92, 0x49, 0x24), pat(0x49, 0x24, 0x92), pat(0x24, 0x92, 0x49),
	}
	for b := 0; b <= 0xFF; b += 0x11 {
		mid = append(mid, pat(byte(b)))
	}
	mid = append(mid, pat(0x92, 0x49, 0x24), pat(0x49, 0x24, 0x92), pat(0x24, 0x92, 0x49),
		pat(0x6D, 0xB6, 0xDB), pat(0xB6, 0xDB, 0x6D), pat(0xDB, 0x6D, 0xB6))
	return concat(repeat(rnd, 4), mid, repeat(rnd, 4))
}

// Methods enthält alle unterstützten Verfahren.
var Methods = map[string]Method{
	"zero":   {ID: "zero", Name: ui.N("Nullen (1 Durchgang)"), Description: "Schnell; einmal 0x00 überschreiben", Passes: []Pass{pat(0x00)}, VerifyLast: true},
	"ones":   {ID: "ones", Name: ui.N("Einsen (1 Durchgang)"), Description: "Einmal 0xFF überschreiben", Passes: []Pass{pat(0xFF)}, VerifyLast: true},
	"random": {ID: "random", Name: ui.N("Zufall (1 Durchgang)"), Description: "Einmal kryptografischer Zufall (AES-CTR), vollständig verifizierbar", Passes: []Pass{rnd}, VerifyLast: true},
	"nist-clear": {ID: "nist-clear", Name: ui.N("NIST SP 800-88 Rev.1 Clear"), Description: "1× Überschreiben + Verifikation (für HDD; für SSD/NVMe zusätzlich 'sanitize' nutzen)",
		Passes: []Pass{pat(0x00)}, VerifyLast: true},
	"nist-random": {ID: "nist-random", Name: ui.N("NIST SP 800-88 Clear (Zufall)"), Description: "1× Zufall + vollständige Verifikation", Passes: []Pass{rnd}, VerifyLast: true},
	"dod-3": {ID: "dod-3", Name: ui.N("US DoD 5220.22-M (E)"), Description: "3 Durchgänge: 0x00, 0xFF, Zufall + Verifikation",
		Passes: []Pass{pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"dod-7": {ID: "dod-7", Name: ui.N("US DoD 5220.22-M (ECE)"), Description: "7 Durchgänge (E + Zufall + E)",
		Passes: []Pass{pat(0x00), pat(0xFF), rnd, rnd, pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"bsi-vsitr": {ID: "bsi-vsitr", Name: ui.N("BSI VSITR (Deutschland)"), Description: "7 Durchgänge: 3× (0x00/0xFF), danach 0xAA",
		Passes: []Pass{pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), pat(0xAA)}, VerifyLast: true},
	"bsi-gs": {ID: "bsi-gs", Name: ui.N("BSI IT-Grundschutz (CON.6, angelehnt)"), Description: "1× Zufall + vollständige Verifikation; bei SSDs Hardware-Sanitize ergänzen",
		Passes: []Pass{rnd}, VerifyLast: true},
	"gutmann": {ID: "gutmann", Name: ui.N("Peter Gutmann (35 Durchgänge)"), Description: "Historisch für MFM/RLL-Platten; sehr langsam", Passes: gutmann(), VerifyLast: false},
	"schneier": {ID: "schneier", Name: ui.N("Bruce Schneier (7 Durchgänge)"), Description: "0xFF, 0x00, 5× Zufall",
		Passes: concat([]Pass{pat(0xFF), pat(0x00)}, repeat(rnd, 5)), VerifyLast: false},
	"hmg-is5-base": {ID: "hmg-is5-base", Name: ui.N("HMG IS5 Baseline (UK)"), Description: "1× 0x00 + Verifikation", Passes: []Pass{pat(0x00)}, VerifyLast: true},
	"hmg-is5-enh": {ID: "hmg-is5-enh", Name: ui.N("HMG IS5 Enhanced (UK)"), Description: "0x00, 0xFF, Zufall + Verifikation",
		Passes: []Pass{pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"rcmp-tssit": {ID: "rcmp-tssit", Name: ui.N("RCMP TSSIT OPS-II (Kanada)"), Description: "6× abwechselnd 0x00/0xFF, dann Zufall + Verifikation",
		Passes: []Pass{pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"csec-itsg06": {ID: "csec-itsg06", Name: ui.N("CSEC ITSG-06 (Kanada)"), Description: "0x00, Komplement (0xFF), Zufall + Verifikation",
		Passes: []Pass{pat(0x00), comp, rnd}, VerifyLast: true},
	"afssi-5020": {ID: "afssi-5020", Name: ui.N("US Air Force AFSSI-5020"), Description: "0x00, 0xFF, Zufall + Verifikation",
		Passes: []Pass{pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"ar380-19": {ID: "ar380-19", Name: ui.N("US Army AR 380-19"), Description: "Zufall, Zeichen 0x55, Komplement + Verifikation",
		Passes: []Pass{rnd, pat(0x55), comp}, VerifyLast: true},
	"navso-5239": {ID: "navso-5239", Name: ui.N("US Navy NAVSO P-5239-26"), Description: "0x01, Komplement, Zufall + Verifikation",
		Passes: []Pass{pat(0x01), comp, rnd}, VerifyLast: true},
	"nato": {ID: "nato", Name: ui.N("NATO-Standard"), Description: "6× abwechselnd 0x00/0xFF, dann Zufall",
		Passes: []Pass{pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"gost":      {ID: "gost", Name: ui.N("GOST R 50739-95 (Russland)"), Description: "0x00, dann Zufall", Passes: []Pass{pat(0x00), rnd}, VerifyLast: true},
	"pfitzner":  {ID: "pfitzner", Name: ui.N("Roy Pfitzner (33 Durchgänge)"), Description: "33× Zufall", Passes: repeat(rnd, 33)},
	"ism-au":    {ID: "ism-au", Name: ui.N("Australian ISM"), Description: "1× Zufall + Verifikation", Passes: []Pass{rnd}, VerifyLast: true},
	"nzsit-402": {ID: "nzsit-402", Name: ui.N("NZSIT 402 (Neuseeland)"), Description: "1× Zufall + Verifikation", Passes: []Pass{rnd}, VerifyLast: true},
	"vsitr-random": {ID: "vsitr-random", Name: ui.N("VSITR + Zufall (fpt)"), Description: "VSITR mit abschließendem Zufallsdurchgang",
		Passes: []Pass{pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), pat(0x00), pat(0xFF), rnd}, VerifyLast: true},
	"fpt-secure": {ID: "fpt-secure", Name: ui.N("fpt Secure (empfohlen für HDD)"), Description: "Zufall, dann 0x00, beide vollständig verifiziert – sicher und sauber sichtbar leer",
		Passes: []Pass{rnd, pat(0x00)}, VerifyLast: true},
}

// MethodIDs gibt die Verfahren sortiert zurück.
func MethodIDs() []string {
	ids := make([]string, 0, len(Methods))
	for k := range Methods {
		ids = append(ids, k)
	}
	sort.Slice(ids, func(a, b int) bool {
		pa, pb := len(Methods[ids[a]].Passes), len(Methods[ids[b]].Passes)
		if pa != pb {
			return pa < pb
		}
		return ids[a] < ids[b]
	})
	return ids
}

// Get liefert ein Verfahren; "custom:00,FF,R" erlaubt eigene Folgen.
func Get(id string) (Method, error) {
	if m, ok := Methods[id]; ok {
		return m, nil
	}
	if strings.HasPrefix(id, "custom:") {
		var passes []Pass
		for _, tok := range strings.Split(strings.TrimPrefix(id, "custom:"), ",") {
			tok = strings.ToUpper(strings.TrimSpace(tok))
			switch tok {
			case "R", "RANDOM", "ZUFALL":
				passes = append(passes, rnd)
			case "C", "COMP", "KOMPLEMENT":
				passes = append(passes, comp)
			default:
				tok = strings.TrimPrefix(tok, "0X")
				if len(tok)%2 != 0 || tok == "" {
					return Method{}, fmt.Errorf("ungültiges Muster %q", tok)
				}
				var b []byte
				for i := 0; i < len(tok); i += 2 {
					var v byte
					if _, err := fmt.Sscanf(tok[i:i+2], "%02X", &v); err != nil {
						return Method{}, fmt.Errorf("ungültiges Muster %q", tok)
					}
					b = append(b, v)
				}
				passes = append(passes, pat(b...))
			}
		}
		if len(passes) == 0 {
			return Method{}, fmt.Errorf("leere eigene Methode")
		}
		return Method{ID: id, Name: ui.N("Eigene Methode"), Description: id, Passes: passes, VerifyLast: true}, nil
	}
	return Method{}, fmt.Errorf("unbekanntes Löschverfahren %q (fpt wipe --list-methods)", id)
}
