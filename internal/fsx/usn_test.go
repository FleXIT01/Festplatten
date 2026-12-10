package fsx

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
	"unicode/utf16"
)

// usnV2 baut einen Eintrag im Format USN_RECORD_V2 (wie ihn Windows schreibt).
func usnV2(fileRef, parentRef uint64, usn int64, t time.Time, reason uint32, name string) []byte {
	u := utf16.Encode([]rune(name))
	rl := (60 + 2*len(u) + 7) / 8 * 8
	b := make([]byte, rl)
	binary.LittleEndian.PutUint32(b[0:], uint32(rl))
	binary.LittleEndian.PutUint16(b[4:], 2)
	binary.LittleEndian.PutUint64(b[8:], fileRef|uint64(3)<<48) // Sequenznummer im oberen Teil
	binary.LittleEndian.PutUint64(b[16:], parentRef|uint64(1)<<48)
	binary.LittleEndian.PutUint64(b[24:], uint64(usn))
	binary.LittleEndian.PutUint64(b[32:], uint64(t.UnixNano()/100+116444736000000000))
	binary.LittleEndian.PutUint32(b[40:], reason)
	binary.LittleEndian.PutUint32(b[52:], 0x20)
	binary.LittleEndian.PutUint16(b[56:], uint16(2*len(u)))
	binary.LittleEndian.PutUint16(b[58:], 60)
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[60+2*i:], c)
	}
	return b
}

func TestParseUSN(t *testing.T) {
	t0 := time.Date(2024, 3, 5, 14, 30, 0, 0, time.UTC)
	var j []byte
	j = append(j, make([]byte, 64)...) // Nullen zwischen Seiten
	j = append(j, usnV2(100, 5, 1000, t0, 0x100, "Bericht.docx")...)
	j = append(j, usnV2(100, 5, 1100, t0.Add(time.Minute), 0x2|0x80000000, "Bericht.docx")...)
	j = append(j, []byte{0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4}...) // Müll
	j = append(j, usnV2(100, 5, 1200, t0.Add(2*time.Minute), 0x1000, "Bericht.docx")...)
	j = append(j, usnV2(100, 40, 1300, t0.Add(2*time.Minute), 0x2000, "geheim.docx")...)
	j = append(j, usnV2(100, 40, 1400, t0.Add(3*time.Minute), 0x200|0x80000000, "geheim.docx")...)
	j = append(j, make([]byte, 100)...)
	recs := ParseUSN(j)
	if len(recs) != 5 {
		t.Fatalf("%d Einträge erkannt, erwartet 5: %+v", len(recs), recs)
	}
	if r := recs[0]; r.Name != "Bericht.docx" || r.FileRef != 100 || r.ParentRef != 5 || !r.Time.Equal(t0) || ReasonText(r.Reason) != "erstellt" {
		t.Fatalf("erster Eintrag falsch: %+v (%s)", r, ReasonText(r.Reason))
	}
	if got := ReasonText(recs[4].Reason); got != "gelöscht, geschlossen" {
		t.Fatalf("Grund: %q", got)
	}
	if recs[3].Name != "geheim.docx" || ReasonText(recs[3].Reason) != "umbenannt (neuer Name)" {
		t.Fatalf("Umbenennung: %+v", recs[3])
	}
}

func FuzzParseUSN(f *testing.F) {
	f.Add(usnV2(1, 5, 1, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), 0x100, "a.txt"))
	f.Fuzz(func(t *testing.T, b []byte) { ParseUSN(b) })
}

// Ein manipuliertes Dateisystem kann riesige Bereiche für das Journal angeben. Früher wurde der
// Speicher dafür vor der Größenprüfung angelegt (Absturz bzw. Speicher voll), jetzt wird erst gegen
// das Budget geprüft und in Stücken gelesen.
func TestUSNRunsHugeLengthNoAlloc(t *testing.T) {
	img := make([]byte, 1<<20)
	copy(img[4096:], usnV2(100, 5, 1000, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), 0x100, "a.txt"))
	n := &NTFS{r: bytes.NewReader(img), cluster: 4096, totalClust: 1 << 50}
	for _, r := range []Run{
		{LCN: 1, Length: 1 << 40},          // 4 PiB – früher: make() vor der Prüfung
		{LCN: 1, Length: (1 << 62) / 4096}, // Produkt nahe am Überlauf
	} {
		if got := n.readUSNRuns([]Run{r}, 1<<30); len(got) != 0 {
			t.Fatalf("Bereich über dem Budget wurde gelesen: %d Einträge", len(got))
		}
	}
	// normaler Bereich wird weiterhin gelesen
	if got := n.readUSNRuns([]Run{{LCN: 1, Length: 1}}, 1<<30); len(got) != 1 || got[0].Name != "a.txt" {
		t.Fatalf("normaler Bereich: %+v", got)
	}
}
