package fsx

import (
	"encoding/binary"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/num"
)

// NTFS-Änderungsjournal ($Extend\$UsnJrnl, Datenstrom $J): Windows vermerkt darin jede Erstellung,
// Änderung, Umbenennung und Löschung mit Zeitstempel – auch von Dateien, die längst gelöscht sind.
// Der Strom ist vorne „sparse“ (ältere Einträge werden verworfen); gelesen werden nur belegte Bereiche.

// USNRecord ist ein Eintrag des Änderungsjournals.
type USNRecord struct {
	Time      time.Time
	USN       int64
	FileRef   uint64 // MFT-Nummer (untere 48 Bit)
	ParentRef uint64
	Name      string
	Reason    uint32
	Attr      uint32
	Path      string // aufgelöster Pfad (sofern der Elternordner noch bekannt ist)
}

var usnReasons = []struct {
	bit  uint32
	text string
}{
	{0x00000100, "erstellt"}, {0x00000200, "gelöscht"},
	{0x00001000, "umbenannt (alter Name)"}, {0x00002000, "umbenannt (neuer Name)"},
	{0x00000001, "Daten überschrieben"}, {0x00000002, "Daten erweitert"}, {0x00000004, "Daten gekürzt"},
	{0x00000010, "Datenstrom überschrieben"}, {0x00000020, "Datenstrom erweitert"}, {0x00000040, "Datenstrom gekürzt"},
	{0x00000400, "erweiterte Attribute"}, {0x00000800, "Berechtigungen geändert"}, {0x00004000, "Indizierung geändert"},
	{0x00008000, "Attribute/Zeitstempel geändert"}, {0x00010000, "harter Link geändert"},
	{0x00020000, "Komprimierung geändert"}, {0x00040000, "Verschlüsselung geändert"}, {0x00080000, "Objekt-ID geändert"},
	{0x00100000, "Analysepunkt geändert"}, {0x00200000, "Datenstrom hinzugefügt/entfernt"},
	{0x00400000, "Transaktion"}, {0x00800000, "Integrität geändert"}, {0x80000000, "geschlossen"},
}

// ReasonText übersetzt die Grund-Bits eines Eintrags.
func ReasonText(r uint32) string {
	var out []string
	for _, x := range usnReasons {
		if r&x.bit != 0 {
			out = append(out, x.text)
		}
	}
	return strings.Join(out, ", ")
}

// ParseUSN liest alle plausiblen Einträge (Version 2 und 3) aus einem Stück des $J-Stroms. Zwischen den
// Seiten liegen Nullen; beschädigte Stellen werden in 8-Byte-Schritten übersprungen.
func ParseUSN(b []byte) []USNRecord {
	var out []USNRecord
	lo, hi := time.Date(1995, 1, 1, 0, 0, 0, 0, time.UTC), time.Now().AddDate(5, 0, 0)
	for p := 0; p+60 <= len(b); {
		rl := num.Len(binary.LittleEndian.Uint32(b[p:]))
		if rl < 60 || rl > 0x10000 || rl%8 != 0 || p+rl > len(b) {
			p += 8
			continue
		}
		rec := b[p : p+rl]
		major, minor := binary.LittleEndian.Uint16(rec[4:]), binary.LittleEndian.Uint16(rec[6:])
		var r USNRecord
		var nameLen, nameOff int
		switch {
		case major == 2 && minor == 0:
			r.FileRef = binary.LittleEndian.Uint64(rec[8:]) & 0xFFFFFFFFFFFF
			r.ParentRef = binary.LittleEndian.Uint64(rec[16:]) & 0xFFFFFFFFFFFF
			r.USN = int64(binary.LittleEndian.Uint64(rec[24:]))
			r.Time = filetime(binary.LittleEndian.Uint64(rec[32:]))
			r.Reason = binary.LittleEndian.Uint32(rec[40:])
			r.Attr = binary.LittleEndian.Uint32(rec[52:])
			nameLen, nameOff = int(binary.LittleEndian.Uint16(rec[56:])), int(binary.LittleEndian.Uint16(rec[58:]))
		case major == 3 && minor == 0 && rl >= 76:
			r.FileRef = binary.LittleEndian.Uint64(rec[8:]) & 0xFFFFFFFFFFFF // 128 Bit, NTFS nutzt die unteren 64
			r.ParentRef = binary.LittleEndian.Uint64(rec[24:]) & 0xFFFFFFFFFFFF
			r.USN = int64(binary.LittleEndian.Uint64(rec[40:]))
			r.Time = filetime(binary.LittleEndian.Uint64(rec[48:]))
			r.Reason = binary.LittleEndian.Uint32(rec[56:])
			r.Attr = binary.LittleEndian.Uint32(rec[68:])
			nameLen, nameOff = int(binary.LittleEndian.Uint16(rec[72:])), int(binary.LittleEndian.Uint16(rec[74:]))
		default:
			p += 8
			continue
		}
		if nameLen == 0 || nameLen%2 != 0 || nameOff < 60 || nameOff+nameLen > rl || r.Time.Before(lo) || r.Time.After(hi) || r.USN < 0 {
			p += 8
			continue
		}
		r.Name = UTF16(rec[nameOff : nameOff+nameLen])
		out = append(out, r)
		p += rl
	}
	return out
}

// USNJournal liest das Änderungsjournal des Volumes. Pfade werden über die MFT aufgelöst (List muss
// vorher gelaufen sein). Höchstens maxBytes belegte Journaldaten werden gelesen (0 = 1 GiB).
func (n *NTFS) USNJournal(maxBytes int64) ([]USNRecord, error) {
	if maxBytes <= 0 {
		maxBytes = 1 << 30
	}
	// $UsnJrnl suchen: Name im $FILE_NAME, Elternordner $Extend (MFT 11)
	var id int64 = -1
	for idx := int64(16); idx < n.records && id < 0; idx++ {
		rec, err := n.record(idx)
		if err != nil || le64(rec, 32)&0xFFFFFFFFFFFF != 0 {
			continue
		}
		for _, a := range attrs(rec) {
			if a.typ == 0x30 && len(a.value) >= 66 {
				nl := int(a.value[64])
				if 66+2*nl <= len(a.value) && UTF16(a.value[66:66+2*nl]) == "$UsnJrnl" && le64(a.value, 0)&0xFFFFFFFFFFFF == 11 {
					id = idx
				}
			}
		}
	}
	if id < 0 {
		return nil, nil // kein Journal (z. B. nie unter Windows Vista+ benutzt oder abgeschaltet)
	}
	// $J-Teile aus dem Basisdatensatz und allen Erweiterungsdatensätzen (Attributliste) einsammeln
	type part struct {
		vcn  int64
		runs []Run
	}
	var parts []part
	for idx := int64(0); idx < n.records; idx++ {
		if idx != id {
			if idx < 16 {
				continue
			}
		}
		rec, err := n.record(idx)
		if err != nil {
			continue
		}
		base := int64(le64(rec, 32) & 0xFFFFFFFFFFFF)
		if idx != id && base != id {
			continue
		}
		for _, a := range attrs(rec) {
			if a.typ == 0x80 && a.name == "$J" && a.nonRes {
				parts = append(parts, part{a.startVCN, a.runs})
			}
		}
	}
	var runs []Run
	for v := int64(0); ; {
		found := false
		for _, p := range parts {
			if p.vcn == v {
				runs = append(runs, p.runs...)
				for _, r := range p.runs {
					v += r.Length
				}
				found = true
				break
			}
		}
		if !found {
			break
		}
	}
	runs = n.validRuns(runs)
	out := n.readUSNRuns(runs, maxBytes)
	if n.dirPath != nil {
		for i := range out {
			out[i].Path = n.dirPath(out[i].ParentRef) + "/" + out[i].Name
		}
	}
	return out, nil
}

// readUSNRuns liest die belegten Bereiche des Journals (höchstens maxBytes) und wertet sie aus;
// Sparse-Anteile trennen die Abschnitte.
func (n *NTFS) readUSNRuns(runs []Run, maxBytes int64) []USNRecord {
	var out []USNRecord
	var buf []byte
	var total int64
	flush := func() {
		out = append(out, ParseUSN(buf)...)
		buf = buf[:0]
	}
	for _, r := range runs {
		if r.LCN < 0 {
			flush()
			continue
		}
		// Länge und Lage kommen aus dem (womöglich manipulierten) Dateisystem: erst überlaufsicher
		// gegen das Restbudget prüfen, dann in Stücken lesen – nie eine riesige Fläche auf einmal anlegen.
		if r.Length <= 0 || n.cluster <= 0 || r.Length > (maxBytes-total)/n.cluster {
			break
		}
		size, at := r.Length*n.cluster, n.off+r.LCN*n.cluster
		var chunk []byte
		for done := int64(0); done < size; {
			c := size - done
			if c > 16<<20 {
				c = 16 << 20
			}
			if int64(cap(chunk)) < c {
				chunk = make([]byte, c)
			}
			readGaps(n.r, chunk[:c], at+done, nil) // Nullen überspringt ParseUSN
			total += c
			buf = append(buf, chunk[:c]...)
			done += c
		}
	}
	flush()
	return out
}
