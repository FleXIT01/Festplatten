package repair

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// Beliebige (kaputte) Dateien als Aufnahme und als Referenz: nie abstürzen, nie hängen.
func FuzzRebuildMP4(f *testing.F) {
	mk := func(parts ...[]byte) []byte {
		var b []byte
		for _, p := range parts {
			b = append(b, p...)
		}
		return b
	}
	atom := func(typ string, payload []byte) []byte {
		h := make([]byte, 8)
		binary.BigEndian.PutUint32(h, uint32(8+len(payload)))
		copy(h[4:], typ)
		return append(h, payload...)
	}
	nal := []byte{0, 0, 0, 5, 0x65, 0x88, 0x84, 0x00, 0x10}
	f.Add(mk(atom("ftyp", []byte("isom\x00\x00\x02\x00")), []byte{0, 0, 0, 0}, []byte("mdat"), nal, nal), []byte("x"))
	f.Add(mk(atom("ftyp", []byte("isom")), atom("moov", atom("trak", atom("mdia", nil)))), mk(atom("moov", nil)))
	f.Fuzz(func(t *testing.T, broken, ref []byte) {
		if len(broken) > 1<<16 || len(ref) > 1<<16 {
			return
		}
		dir := t.TempDir()
		b, r := filepath.Join(dir, "b.mp4"), filepath.Join(dir, "r.mp4")
		os.WriteFile(b, broken, 0o644)
		os.WriteFile(r, ref, 0o644)
		RebuildMP4(b, r, filepath.Join(dir, "o.mp4"))
		RebuildMP4(b, b, filepath.Join(dir, "o2.mp4"))
		NeedsIndex(b)
	})
}

func FuzzSliceParsers(f *testing.F) {
	f.Add([]byte{0x67, 0x64, 0x00, 0x1f, 0xac, 0xd9, 0x40, 0x50, 0x05, 0xbb, 0x01, 0x10})
	f.Fuzz(func(t *testing.T, b []byte) {
		parseH264SPS(b)
		h := &hevcParams{}
		h.parseSPS(b)
		h.parsePPS(b)
		parseBoxes(b, 0)
	})
}
