package carve

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"

	"github.com/flexit01/festplatten/internal/atomicfile"
)

// Zweiteilige (bifragmentierte) JPEG-Wiederherstellung.
//
// Auf vollen oder stark benutzten Dateisystemen wird eine Datei nicht immer am Stück
// gespeichert, sondern in zwei (oder mehr) Bruchstücken mit einer Lücke dazwischen. Das
// gewöhnliche Carving, das vom Dateianfang bis zum nächsten Endezeichen liest, liefert dann
// Müll. Für JPEG lässt sich der häufige Fall „genau zwei blockausgerichtete Bruchstücke“
// wiederherstellen: Das erste Bruchstück beginnt am Dateianfang, das zweite irgendwo
// dahinter; die Lücke enthält fremde Daten.
//
// Das Verfahren ist eine beschränkte Suche mit dem Go-Standard-JPEG-Dekoder als Prüfer
// („Orakel“): Nur wenn der Dekoder Kopf + Bruchstück 1 + Bruchstück 2 fehlerfrei und mit den
// im Kopf angekündigten Maßen dekodiert, gilt die Zusammensetzung als richtig. Falsch
// zusammengesetzte Ströme scheitern am Huffman-Dekoder oder an den Maßen – Fehltreffer sind
// damit praktisch ausgeschlossen. Weil jeder Versuch einmal dekodiert, ist die Suche teuer
// und daher eng begrenzt (Standardfenster) und nur für Fundstellen gedacht, bei denen das
// zusammenhängende Carving versagt hat.

// biOptions begrenzt die Suche. Alle Angaben in Byte; Nullwerte setzen die Standardwerte.
type biOptions struct {
	Block    int64 // Ausrichtung der Bruchstückgrenzen (Standard 4096)
	MaxFrag1 int64 // größte Länge des ersten Bruchstücks ab Scanbeginn (Standard 512 KiB)
	MaxGap   int64 // größte Lücke zwischen den Bruchstücken (Standard 4 MiB)
	MaxTail  int64 // größte Länge des zweiten Bruchstücks (Standard 4 MiB)
}

func (o biOptions) withDefaults() biOptions {
	if o.Block <= 0 {
		o.Block = 4096
	}
	if o.MaxFrag1 <= 0 {
		o.MaxFrag1 = 512 << 10
	}
	if o.MaxGap <= 0 {
		o.MaxGap = 4 << 20
	}
	if o.MaxTail <= 0 {
		o.MaxTail = 4 << 20
	}
	return o
}

// jpegScanStart läuft die Kopfsegmente ab off ab und liefert die Position des ersten
// Entropie-Bytes nach dem SOS-Segment sowie Breite und Höhe aus dem SOF. ok=false, wenn der
// Kopf kein dekodierbares (baseline/progressive) JPEG ist.
func jpegScanStart(r Reader, off, max int64) (scan int64, w, h int, ok bool) {
	if b := rd(r, off, 2); len(b) < 2 || b[0] != 0xFF || b[1] != 0xD8 {
		return 0, 0, 0, false
	}
	pos := off + 2
	for i := 0; i < 1000; i++ {
		head := rd(r, pos, 4)
		if len(head) < 4 || head[0] != 0xFF {
			return 0, 0, 0, false
		}
		m := head[1]
		if m == 0x01 || (m >= 0xD0 && m <= 0xD7) { // Füllmarken ohne Länge
			pos += 2
			continue
		}
		l := int64(binary.BigEndian.Uint16(head[2:]))
		if l < 2 {
			return 0, 0, 0, false
		}
		switch {
		case m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC: // SOF
			sof := rd(r, pos+4, 5)
			if len(sof) == 5 {
				h = int(binary.BigEndian.Uint16(sof[1:]))
				w = int(binary.BigEndian.Uint16(sof[3:]))
			}
		case m == 0xDA: // SOS – danach beginnen die Entropiedaten
			if w == 0 || h == 0 {
				return 0, 0, 0, false
			}
			return pos + 2 + l, w, h, true
		}
		pos += 2 + l
		if pos-off > max {
			return 0, 0, 0, false
		}
	}
	return 0, 0, 0, false
}

// decodeJPEG prüft, ob buf ein vollständiges JPEG mit den Maßen w×h ist (Orakel).
func decodeJPEG(buf []byte, w, h int) bool {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(buf))
	if err != nil || cfg.Width != w || cfg.Height != h {
		return false
	}
	img, err := jpeg.Decode(bytes.NewReader(buf))
	if err != nil {
		return false
	}
	b := img.Bounds()
	return b.Dx() == w && b.Dy() == h
}

// trimToEOI schneidet buf unmittelbar nach dem ersten EOI (FFD9) ab search ab.
func trimToEOI(buf []byte, search int) int {
	for i := search; i+1 < len(buf); i++ {
		if buf[i] == 0xFF && buf[i+1] == 0xD9 {
			return i + 2
		}
	}
	return len(buf)
}

// recoverBifragmentJPEG versucht, ab off ein in zwei blockausgerichtete Bruchstücke
// zerfallenes JPEG zusammenzusetzen. Liefert die zusammengesetzten Bytes (genau bis EOI) und
// true bei Erfolg. stop (falls gesetzt) bricht die Suche ab.
func recoverBifragmentJPEG(src Reader, off, max int64, o biOptions, stop func() bool) ([]byte, bool) {
	o = o.withDefaults()
	scan, w, h, ok := jpegScanStart(src, off, max)
	if !ok {
		return nil, false
	}
	// Erstes Bruchstück endet an einer Blockgrenze hinter dem Scanbeginn.
	firstG1 := ((scan-off)/o.Block + 1) * o.Block // relativ zu off, aufgerundet
	for d1 := firstG1; d1 <= firstG1+o.MaxFrag1 && off+d1 < off+max; d1 += o.Block {
		if stop != nil && stop() {
			return nil, false
		}
		g1 := off + d1
		prefix := rd(src, off, int(g1-off))
		if int64(len(prefix)) < g1-off {
			break
		}
		for d2 := g1 + o.Block; d2 <= g1+o.MaxGap && d2 < off+max; d2 += o.Block {
			tail := rd(src, d2, int(o.MaxTail))
			if len(tail) == 0 {
				break
			}
			// Das zweite Bruchstück muss ein EOI enthalten, sonst ist die Datei dort nicht zu Ende.
			if bytes.IndexByte(tail, 0xFF) < 0 {
				continue
			}
			buf := make([]byte, 0, len(prefix)+len(tail))
			buf = append(buf, prefix...)
			buf = append(buf, tail...)
			if !decodeJPEG(buf, w, h) {
				continue
			}
			return buf[:trimToEOI(buf, len(prefix))], true
		}
	}
	return nil, false
}

// tryBifragment versucht an einer JPEG-Fundstelle, die zusammenhängend nicht lesbar war, die
// zweiteilige Wiederherstellung und schreibt das Ergebnis. Liefert den Fund und true bei Erfolg.
func tryBifragment(src Reader, off, max int64, o Options, st *Stats, stop func() bool) (Found, bool) {
	buf, ok := recoverBifragmentJPEG(src, off, max, biOptions{}, stop)
	if !ok {
		return Found{}, false
	}
	sum := sha256.Sum256(buf)
	fd := Found{Offset: off, Size: int64(len(buf)), Ext: "jpg", Type: "JPEG (zweiteilig zusammengesetzt)",
		SHA256: hex.EncodeToString(sum[:]), Health: "zusammengesetzt", Class: ClassReconstructed,
		Proof: "2 Bruchstücke; JPEG-Dekoder fehlerfrei, Maße wie im Kopf"}
	if !o.DryRun {
		dir := filepath.Join(o.OutDir, "bild", "jpg")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			fd.Path = filepath.Join(dir, fmt.Sprintf("f%012d-zweiteilig.jpg", off/512))
			if err := atomicfile.Write(fd.Path, buf, 0o644); err != nil {
				return Found{}, false
			}
		}
	}
	st.Files = append(st.Files, fd)
	st.PerType["jpg"]++
	st.Bytes += fd.Size
	return fd, true
}
