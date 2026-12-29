package fde

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"

	"github.com/flexit01/festplatten/internal/disk"
)

// Kopfsicherung: Geht der Kopf eines verschlüsselten Laufwerks kaputt, hilft auch das richtige Kennwort nicht mehr.
// Eine Sicherung davon ist klein und rettet dann alles. Bei LUKS ist es dieselbe Datei, die „cryptsetup
// luksHeaderBackup“ schreibt; für VeraCrypt und BitLocker ein eigenes Format mit Prüfsumme.

const (
	headerMagic = "FPTKOPF1"
	headerMost  = 128 << 20 // größer ist keine Kopfsicherung
)

// HeaderBackup ist eine Kopfsicherung im Speicher. Der Datenteil enthält die Bereiche aus Areas hintereinander.
type HeaderBackup struct {
	Kind  string     `json:"kind"`
	Size  int64      `json:"size"` // Größe des verschlüsselten Bereichs (Partition, Datei), 0 = unbekannt
	Areas [][2]int64 `json:"areas"`
	data  []byte
}

// ReadHeader sichert den Kopf des Volumes, das d ganz ausfüllt. veracrypt: Es ist VeraCrypt (hat keine Kennung).
func ReadHeader(d disk.Device, veracrypt bool) (*HeaderBackup, error) {
	h := &HeaderBackup{Kind: "VeraCrypt", Size: d.Size()}
	areas := VeraCryptKeyAreas(0, d.Size())
	if !veracrypt {
		var err error
		if h.Kind, areas, err = KeyAreas(d, 0); err != nil {
			return nil, err
		}
		if IsBitLocker(d, 0) {
			if m, err := readBDEMeta(d, 0); err != nil {
				return nil, err
			} else if m.curState != m.nextState {
				return nil, fmt.Errorf("BitLocker ver- oder entschlüsselt gerade noch – die Sicherung erst machen, wenn es fertig ist")
			}
			h.Kind = "BitLocker"
		} else if h.Kind == "LUKS2" {
			if _, err := readLUKS2(d, 0); err != nil {
				return nil, err
			}
		}
	}
	for _, a := range areas {
		n := a.Len
		if ss := int64(d.SectorSize()); n%ss != 0 {
			n = (n + ss - 1) / ss * ss
		}
		h.Areas = append(h.Areas, [2]int64{a.Off, n})
	}
	return h, h.read(d)
}

func (h *HeaderBackup) read(d disk.Device) error {
	h.data = nil
	for _, a := range h.Areas {
		b, err := disk.ReadSectors(d, a[0], int(a[1]))
		if err != nil {
			return fmt.Errorf("Kopf nicht lesbar (bei %d): %v", a[0], err)
		}
		h.data = append(h.data, b[:a[1]]...)
	}
	return nil
}

// Current liest dieselben Bereiche, wie sie jetzt auf d stehen (Sicherung vor dem Zurückspielen).
func (h *HeaderBackup) Current(d disk.Device) (*HeaderBackup, error) {
	c := &HeaderBackup{Kind: h.Kind, Size: h.Size, Areas: h.Areas}
	return c, c.read(d)
}

func (h *HeaderBackup) luks() bool { return h.Kind == "LUKS1" || h.Kind == "LUKS2" }

// Bytes liefert den Dateiinhalt, bei LUKS in der Form von cryptsetup.
func (h *HeaderBackup) Bytes() ([]byte, error) {
	if h.luks() && bytes.HasPrefix(h.data, []byte("LUKS\xba\xbe")) {
		return h.data, nil
	}
	return h.Raw()
}

// Raw liefert das eigene Format, auch wenn die Bereiche beschädigt sind.
func (h *HeaderBackup) Raw() ([]byte, error) {
	js, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	b := append([]byte(headerMagic), make([]byte, 4)...)
	binary.BigEndian.PutUint32(b[8:], uint32(len(js)))
	b = append(append(b, js...), h.data...)
	sum := sha256.Sum256(b)
	return append(b, sum[:]...), nil
}

// LoadHeader liest und prüft eine Kopfsicherung.
func LoadHeader(path string) (*HeaderBackup, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > headerMost {
		return nil, fmt.Errorf("%s ist keine Kopfsicherung (zu groß)", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(b, []byte("LUKS\xba\xbe")) {
		return loadLUKSHeader(path, b)
	}
	return parseHeader(b)
}

func parseHeader(b []byte) (*HeaderBackup, error) {
	bad := fmt.Errorf("das ist keine Kopfsicherung, oder sie ist beschädigt")
	if len(b) < 12+sha256.Size || string(b[:8]) != headerMagic {
		return nil, bad
	}
	body := b[:len(b)-sha256.Size]
	if sum := sha256.Sum256(body); !bytes.Equal(sum[:], b[len(body):]) {
		return nil, bad
	}
	n := int64(binary.BigEndian.Uint32(b[8:]))
	if n > int64(len(body)-12) {
		return nil, bad
	}
	h := &HeaderBackup{}
	if json.Unmarshal(body[12:12+n], h) != nil {
		return nil, bad
	}
	h.data = body[12+n:]
	left := int64(len(h.data))
	for _, a := range h.Areas {
		if a[0] < 0 || a[1] <= 0 || a[1] > left || h.Size < 0 || h.Size > 0 && a[0] > h.Size-a[1] {
			return nil, bad
		}
		left -= a[1]
	}
	if left != 0 || len(h.Areas) == 0 {
		return nil, bad
	}
	return h, nil
}

func loadLUKSHeader(path string, b []byte) (*HeaderBackup, error) {
	d, err := disk.Open(path, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	inf, err := InspectLUKS(d, 0)
	if err != nil {
		return nil, err
	}
	if inf.Version == 2 {
		if _, err := readLUKS2(d, 0); err != nil {
			return nil, err
		}
	} else if len(b) < 4096 {
		return nil, fmt.Errorf("das ist keine Kopfsicherung, oder sie ist beschädigt")
	}
	if start := luksDataStart(b, inf.Version, d); start > 0 && int64(len(b)) > start {
		return nil, fmt.Errorf("das ist ein ganzer LUKS-Container und keine Kopfsicherung")
	}
	return &HeaderBackup{Kind: fmt.Sprintf("LUKS%d", inf.Version), Areas: [][2]int64{{0, int64(len(b))}}, data: b}, nil
}

// luksDataStart: wo die Daten beginnen, 0 = eigener Kopf (detached) oder unbekannt.
func luksDataStart(b []byte, version int, d disk.Device) int64 {
	if version == 1 {
		return int64(binary.BigEndian.Uint32(b[104:])) * 512
	}
	h, err := readLUKS2(d, 0)
	if err != nil {
		return 0
	}
	start := int64(0)
	for _, s := range h.obj("segments") {
		if m, _ := s.(map[string]interface{}); m != nil {
			if o := jsonInt(m["offset"]); start == 0 || o < start {
				start = o
			}
		}
	}
	return start
}

// Fits prüft, ob die Sicherung zu d gehört. Ein fremder Kopf würde die Daten unlesbar machen.
func (h *HeaderBackup) Fits(d disk.Device) error {
	if h.Size > 0 && h.Size != d.Size() {
		return fmt.Errorf("die Kopfsicherung stammt von einem Bereich mit %d Bytes, dieser hat %d", h.Size, d.Size())
	}
	for _, a := range h.Areas {
		if a[0] > d.Size()-a[1] {
			return fmt.Errorf("das Ziel ist kleiner als die Kopfsicherung")
		}
	}
	if h.luks() && bytes.HasPrefix(h.data, []byte("LUKS\xba\xbe")) {
		if inf, err := InspectLUKS(d, 0); err == nil && inf.UUID != cstr(h.data[168:208]) {
			return fmt.Errorf("die Kopfsicherung gehört zu einem anderen LUKS-Laufwerk (Kennung %s, hier ist %s)", cstr(h.data[168:208]), inf.UUID)
		}
	}
	return nil
}

// Restore spielt den Kopf zurück und vergleicht ihn danach mit der Sicherung.
func (h *HeaderBackup) Restore(d disk.Device) error {
	at := h.data
	for _, a := range h.Areas {
		if err := writeSync(d, at[:a[1]], a[0]); err != nil {
			return err
		}
		at = at[a[1]:]
	}
	c, err := h.Current(d)
	if err != nil {
		return err
	}
	if !bytes.Equal(c.data, h.data) {
		return fmt.Errorf("Gegenprobe: Der zurückgespielte Kopf stimmt nicht mit der Sicherung überein")
	}
	return nil
}
