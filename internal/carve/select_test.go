package carve

import "testing"

// Die Auswahl „Audio“ muss auch M4A, WAV und WMA finden, die Auswahl „Video“ aber keine Musik.
func TestSelectionByContent(t *testing.T) {
	riff := func(kind string) []byte { return append([]byte("RIFF\x04\x01\x00\x00"+kind), make([]byte, 256)...) }
	ftyp := func(brand string) []byte {
		b := append([]byte("\x00\x00\x00\x10ftyp"+brand+"\x00\x00\x00\x00"), "\x00\x00\x00\x40moov"...)
		b = append(b, make([]byte, 56)...)
		return append(append(b, "\x00\x00\x00\x40mdat"...), make([]byte, 56)...)
	}
	files := map[string][]byte{"wav": riff("WAVE"), "avi": riff("AVI "), "webp": riff("WEBP"), "m4a": ftyp("M4A "), "mp4": ftyp("isom"), "heic": ftyp("heic")}
	for group, want := range map[string][]string{"audio": {"wav", "m4a"}, "video": {"avi", "mp4"}, "bilder": {"webp", "heic"}, "wav": {"wav", "avi", "webp"}} {
		got := map[string]bool{}
		for name, b := range files {
			for _, f := range FormatByExt([]string{group}) {
				f := f
				if at := f.MagicAt; string(b[at:at+len(f.Magic)]) != string(f.Magic) {
					continue
				}
				if l, _ := SafeLength(&f, memX(b), 0, f.Max); l > 0 {
					got[name] = true
				}
			}
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("%s: %s nicht gefunden", group, w)
			}
			delete(got, w)
		}
		for g := range got {
			t.Errorf("%s: %s gehört nicht dazu", group, g)
		}
	}
}
