package fde

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
)

// Das Journal auf dem anderen Laufwerk: lesen, stromausfallsicher schreiben, löschen.

// InPlaceState ist der Stand im Journal.
type InPlaceState struct {
	Version  int        `json:"version"` // 1 verschlüsseln, 2 entschlüsseln
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Cipher   string     `json:"cipher"`
	FS       string     `json:"fs"`
	Name     string     `json:"name"`
	Size     int64      `json:"size"`
	Sector   int        `json:"sector"`
	VolSize  int64      `json:"volume"`
	Chunk    int64      `json:"chunk"`
	Chunks   int64      `json:"chunks"`
	Done     int64      `json:"done"`
	Overlap  bool       `json:"overlap"`        // Ein Stück überschreibt seine eigene Quelle
	Phase    int        `json:"phase"`          // 1 verschlüsseln, 2 prüfen, 3 Schlüsselbereiche schreiben, 4 fertig
	Prep     [][2]int64 `json:"prep,omitempty"` // geänderte Bereiche des Dateisystems (Inhalt verschlüsselt in NAME.kopf)
	BadBytes []int64    `json:"unlesbar,omitempty"`
	Check    string     `json:"check,omitempty"` // Prüfsumme über alles andere
}

func encodeExtents(tag int64, ext []extent) []byte {
	n := len(ipFileMagic) + 16
	for _, e := range ext {
		n += 16 + len(e.data)
	}
	b := make([]byte, 0, n+32)
	b = append(b, ipFileMagic...)
	b = append(b, le64(uint64(tag))...)
	b = append(b, le64(uint64(len(ext)))...)
	for _, e := range ext {
		b = append(b, le64(uint64(e.off))...)
		b = append(b, le64(uint64(len(e.data)))...)
		b = append(b, e.data...)
	}
	h := sha256.Sum256(b)
	return append(b, h[:]...)
}

func decodeExtents(b []byte) (int64, []extent, error) {
	bad := errors.New("Journaldatei unvollständig")
	if len(b) < len(ipFileMagic)+16+32 || string(b[:len(ipFileMagic)]) != ipFileMagic {
		return 0, nil, bad
	}
	body := b[:len(b)-32]
	if h := sha256.Sum256(body); !bytes.Equal(h[:], b[len(b)-32:]) {
		return 0, nil, bad
	}
	body = body[len(ipFileMagic):]
	tag, n := int64(binary.LittleEndian.Uint64(body)), binary.LittleEndian.Uint64(body[8:])
	body = body[16:]
	var ext []extent
	for ; n > 0; n-- {
		if len(body) < 16 {
			return 0, nil, bad
		}
		off, l := int64(binary.LittleEndian.Uint64(body)), binary.LittleEndian.Uint64(body[8:])
		body = body[16:]
		if l > uint64(len(body)) {
			return 0, nil, bad
		}
		ext = append(ext, extent{off, body[:l:l]})
		body = body[l:]
	}
	return tag, ext, nil
}

func syncParent(path string) {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// writeFileSync ersetzt path atomar.
func writeFileSync(path string, b []byte) error {
	if err := atomicfile.Write(path, b, 0o600); err != nil {
		return fmt.Errorf("Journal schreiben: %w", err)
	}
	return nil
}

// Vom Stand und vom Schlüsselbereich liegt je eine zweite Kopie daneben (NAME.json2, NAME.kopf2): Wird eine Datei
// unlesbar, wären sonst alle Daten verloren. Beide Kopien sind geschrieben, bevor das nächste Stück drankommt; die zweite
// ist also höchstens so alt wie nach einem Absturz.
func writeTwice(path string, b []byte) error {
	if err := writeFileSync(path, b); err != nil {
		return err
	}
	return writeFileSync(path+"2", b)
}

// readHead liest den gesicherten Schlüsselbereich, notfalls die zweite Kopie.
func readHead(base string) (int64, []extent, error) {
	_, f, _, _ := ipFiles(base)
	var first error
	for _, p := range []string{f, f + "2"} {
		b, err := os.ReadFile(p)
		if err == nil {
			var n int64
			var ext []extent
			if n, ext, err = decodeExtents(b); err == nil && n >= 1 && n <= int64(len(ext)) {
				return n, ext, nil
			}
			err = fmt.Errorf("Journal %s ist beschädigt", p)
		}
		if first == nil {
			first = err
		}
	}
	return 0, nil, fmt.Errorf("Journal lesen: %w", first)
}

func (st *InPlaceState) check() string {
	c := *st
	c.Check = ""
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func ipFiles(base string) (state, head, chunk, sums string) {
	return base + ".json", base + ".kopf", base + ".stueck", base + ".summen"
}

var removeFile = os.Remove // für Tests

// RemoveInPlaceJournal räumt die Dateien eines Journals weg, auch halb geschriebene von einem Absturz. Der Stand kommt
// zuletzt dran: Bricht das Aufräumen ab, findet der nächste Anlauf das Journal noch und macht damit weiter.
func RemoveInPlaceJournal(base string) {
	state, _, _, _ := ipFiles(base)
	list, _ := os.ReadDir(filepath.Dir(base))
	for _, e := range list {
		f := filepath.Join(filepath.Dir(base), e.Name())
		if strings.HasPrefix(e.Name(), filepath.Base(base)+".") && f != filepath.Clean(state) {
			_ = removeFile(f)
		}
	}
	syncParent(state)
	_ = removeFile(state)
}

// ReadInPlaceState liest den Stand eines Journals (Pfad ohne Endung).
func ReadInPlaceState(base string) (*InPlaceState, error) {
	f, _, _, _ := ipFiles(base)
	st, err := readState(f)
	if err == nil {
		return st, nil
	}
	if two, e := readState(f + "2"); e == nil {
		return two, nil
	}
	return nil, err
}

func readState(f string) (*InPlaceState, error) {
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	st := &InPlaceState{}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("Journal %s ist beschädigt: %w", f, err)
	}
	if st.Version != 1 && st.Version != 2 || st.ID == "" || st.Chunk <= 0 || st.Chunk > 1<<30 || st.Chunks <= 0 || st.VolSize <= 0 || st.VolSize > st.Size || st.Done < 0 || st.Phase < 1 || st.Phase > 4 || st.Done > st.Chunks ||
		(st.VolSize+st.Chunk-1)/st.Chunk != st.Chunks {
		return nil, fmt.Errorf("Journal %s enthält keinen gültigen Stand", f)
	}
	if st.Check != "" && st.Check != st.check() {
		return nil, fmt.Errorf("Journal %s ist beschädigt", f)
	}
	return st, nil
}

// InPlaceMarker erkennt an der Kennung ein Laufwerk, auf dem eine Verschlüsselung unterbrochen ist. „“ heißt auch „nicht
// lesbar“: Bevor jemand daraus schließt, dass nichts verändert ist, muss er ReadInPlaceMarker fragen.
func InPlaceMarker(d disk.Device, off int64) string {
	id, _ := ReadInPlaceMarker(d, off)
	return id
}

// ReadInPlaceMarker unterscheidet „keine Kennung“ von „das Laufwerk antwortet nicht“.
func ReadInPlaceMarker(d disk.Device, off int64) (string, error) {
	b, err := disk.ReadSectors(d, off, 512)
	if err != nil {
		return "", fmt.Errorf("Anfang des Laufwerks nicht lesbar: %w", err)
	}
	if len(b) < 512 || !bytes.HasPrefix(b, []byte(ipMagic)) {
		return "", nil
	}
	id := string(b[len(ipMagic) : len(ipMagic)+32])
	if _, err := hex.DecodeString(id); err != nil {
		return "", nil
	}
	return id, nil
}

// InPlaceUntouched meldet, dass StartInPlace mit diesem Journal am Laufwerk sicher noch nichts verändert hat. Nur dann
// darf das Journal weg, denn es enthält den einzigen Schlüssel. Im Zweifel: nein.
func InPlaceUntouched(d disk.Device, base string) bool {
	if st, err := ReadInPlaceState(base); err == nil && (st.Phase > 1 || st.Done > 0) {
		return false
	}
	id, err := ReadInPlaceMarker(d, 0)
	return err == nil && id == ""
}
