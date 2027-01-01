package carve

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"  // Registrierung
	_ "image/jpeg" // Registrierung
	_ "image/png"  // Registrierung
	"io"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/ui"
)

// Options steuern das Carving.
type Options struct {
	OutDir     string
	Formats    []Format
	Align      int64 // 0 = Sektor; 1 = jede Position
	Start      int64
	End        int64
	NoSkip     bool // eingebettete Dateien (z. B. Vorschaubilder) auch extrahieren
	MinSize    int64
	DryRun     bool
	Bifragment bool // zweiteilige (zerstückelte) JPEGs zusätzlich zusammenzusetzen versuchen
	// Fragments setzt zerstückelte Dateien zusammen: JPEG (beliebig viele Stücke), MP4/MOV
	// (über das Inhaltsverzeichnis), ZIP/Office (über das zentrale Verzeichnis und CRC-32).
	Fragments  bool
	FragWindow int64 // Suchfenster je Grenze (0 = 1 GiB für Videos/Archive, 32 MiB für Fotos)
	Progress   *ui.Progress
	Stop       *int32
	OnFound    func(Found)
	// Resume setzt einen abgebrochenen Lauf im selben Ausgabeordner fort. Ohne Resume wird ein
	// dort liegender abgebrochener Lauf nicht überschrieben (Fehler ErrUnfinished), außer mit Restart.
	Resume  bool
	Restart bool
}

// Found ist eine wiederhergestellte Datei.
type Found struct {
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	Ext    string `json:"ext"`
	Type   string `json:"type"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Health string `json:"health,omitempty"` // "heil", "beschädigt", "teilweise" oder "" (nicht geprüft)
	// Class sagt, woher die Bytes stammen (ClassOriginal, ClassReconstructed, ClassHypothesis);
	// Proof nennt den Nachweis bzw. was unsicher ist.
	Class string `json:"klasse"`
	Proof string `json:"nachweis,omitempty"`
}

// Klassen geretteter Dateien – getrennt nach Herkunft der Bytes, damit niemand eine
// berechnete Datei für das Original hält:
//   - original: unverändert an einem Stück vom Datenträger gelesen (Position belegt). Ob die
//     Datei vollständig ist, sagt Health.
//   - rekonstruiert: zusammengesetzt oder repariert, und eine unabhängige Prüfung belegt das
//     Ergebnis (Dekoder, Prüfsumme, Inhaltsverzeichnis der Datei).
//   - hypothese: zusammengesetzt oder ergänzt, aber nicht eindeutig belegbar – plausibel,
//     nicht bewiesen. Proof nennt die unsicheren Stellen.
const (
	ClassOriginal      = "original"
	ClassReconstructed = "rekonstruiert"
	ClassHypothesis    = "hypothese"
)

// ClassLabel liefert die lesbare Bezeichnung einer Klasse.
func ClassLabel(c string) string {
	switch c {
	case ClassReconstructed:
		return "Rekonstruiert (belegt)"
	case ClassHypothesis:
		return "Hypothese (unbelegt)"
	}
	return "Originaldaten"
}

// healthProof beschreibt den Nachweis bei unverändert gelesenen Dateien.
func healthProof(h string) string {
	switch h {
	case "heil":
		return "Inhalt vollständig geprüft"
	case "teilweise":
		return "Anfang lesbar, Rest fehlt oder ist fremd"
	case "beschädigt":
		return "Inhalt fehlerhaft"
	}
	return ""
}

// Stats je Typ.
type Stats struct {
	ReportError string // Bericht (CSV) nicht vollständig geschrieben
	Files       []Found
	PerType     map[string]int
	Bytes       int64
	Scanned     int64
	ZeroBytes   int64 // davon nur Nullbytes (4-KiB-Blöcke) – bei SSDs Zeichen für TRIM
	Elapsed     time.Duration
	Rejected    int
	Resumed     int64 // fortgesetzt: so viel war schon erledigt
	Unfinished  bool  // angehalten: Stand gesichert, fortsetzbar
}

func validateImage(src Reader, off int64, ext string) bool {
	switch ext {
	case "jpg", "png", "gif":
		_, _, err := image.DecodeConfig(io.NewSectionReader(src, off, 256<<10)) // liest nur, so weit der Kopf reicht
		return err == nil
	}
	return true
}

// forceIndexScan schaltet für Tests auf die alte Suche je Format (Vergleich).
var forceIndexScan bool

// noCache schaltet für Tests den Lesepuffer ab (Vergleich).
var noCache bool

// healthWorkers begrenzt die gleichzeitigen Zustandsprüfungen (Speicher: ein
// dekodiertes Foto belegt einige 10 MB).
func healthWorkers() int {
	n := runtime.NumCPU()
	lim := 4
	if strconv.IntSize == 32 {
		lim = 2
	}
	if n > lim {
		n = lim
	}
	return mem.Fit(n, 1, 32<<20)
}

// noAnchor schaltet für Tests die Anker-Optimierung ab (Vergleich).
var noAnchor bool

// anchorOffset liefert die erste Stelle der Signatur, deren Byte weder 00 noch FF
// ist (0, wenn es keine gibt).
func anchorOffset(m []byte) int {
	for i, c := range m {
		if c != 0x00 && c != 0xFF {
			return i
		}
	}
	return 0
}

type cand struct {
	off int64
	idx int // Formatnummer: bei gleicher Position entscheidet die Reihenfolge in Formats
	f   *Format
}

// magicGroup fasst alle Formate mit derselben Magic-Position zusammen; tab
// liefert zum ersten Magic-Byte die Nummern der passenden Formate.
type magicGroup struct {
	at  int
	tab [256][]int
}

func buildGroups(fs []Format) []magicGroup {
	var gs []magicGroup
	for fi := range fs {
		f := &fs[fi]
		if len(f.Magic) == 0 {
			continue
		}
		gi := -1
		for i := range gs {
			if gs[i].at == f.MagicAt {
				gi = i
			}
		}
		if gi < 0 {
			gs = append(gs, magicGroup{at: f.MagicAt})
			gi = len(gs) - 1
		}
		gs[gi].tab[f.Magic[0]] = append(gs[gi].tab[f.Magic[0]], fi)
	}
	return gs
}

// FormatList liefert eine lesbare Liste der Formate.
func FormatList() []string {
	var out []string
	for _, f := range Formats { // mehrere Signaturen desselben Formats stehen nebeneinander und zählen einmal
		l := fmt.Sprintf("%-6s %-10s %s", f.Ext, f.Group, f.Name)
		if n := len(out); n == 0 || out[n-1] != l {
			out = append(out, l)
		}
	}
	return out
}

var _ = strings.TrimSpace

var zeroBlock [4096]byte

// zeroBytes zählt die Bytes in vollständig genullten 4-KiB-Blöcken.
func zeroBytes(b []byte) int64 {
	var z int64
	for len(b) > 0 {
		n := len(zeroBlock)
		if n > len(b) {
			n = len(b)
		}
		if bytes.Equal(b[:n], zeroBlock[:n]) {
			z += int64(n)
		}
		b = b[n:]
	}
	return z
}
