package imaging

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// StartedIn meldet, ob der Anfang von d genau das ist, was ein abgebrochener Lauf laut stateFile schon geschrieben
// hat. Damit wird eine Datei erkannt, in die direkt geklont wurde (bis fpt 2.15.0), ohne sie mit einer anderen
// gleichen Namens zu verwechseln.
func StartedIn(d disk.Device, stateFile string, key []byte, sid, did string, p *ui.Progress, stop *int32) (bool, error) {
	st := loadCloneState(stateFile, key)
	if st == nil || st.SrcID != sid || st.DstID != did || st.Offset <= 0 || st.Offset > d.Size() || st.BlockSize <= 0 {
		return false, nil
	}
	want := sha256.New()
	if u, ok := want.(encoding.BinaryUnmarshaler); !ok || u.UnmarshalBinary(st.Hash) != nil {
		return false, nil
	}
	got, err := HashDevice(d, st.Offset, st.BlockSize, p, stop)
	if err != nil {
		return false, err
	}
	return got == hex.EncodeToString(want.Sum(nil)), nil
}
