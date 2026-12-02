package fsx

import (
	"io"
	"testing"
)

type fakeRec []byte

func (f fakeRec) Recover(_ *FileEntry, w io.Writer) error { _, err := w.Write(f); return err }
func (f fakeRec) Kind() string                            { return "test" }

func TestCheckContent(t *testing.T) {
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, make([]byte, 60)...)
	other := append([]byte("Lorem ipsum dolor sit amet "), make([]byte, 40)...)
	mp4 := append([]byte{0, 0, 0, 0x20, 'f', 't', 'y', 'p'}, make([]byte, 60)...)
	cases := []struct {
		name    string
		deleted bool
		data    []byte
		note    string
		down    bool
	}{
		{"IMG_1.JPG", true, jpeg, "", false},
		{"IMG_2.JPG", true, other, "", true},   // überschrieben
		{"IMG_3.JPG", false, other, "", false}, // vorhandene Dateien werden nicht beurteilt
		{"brief.txt", true, other, "", false},  // unbekannter Typ
		{"geheim.pdf", true, other, "EFS-verschlüsselt", false},
		{"film.mp4", true, mp4, "", false}, // Signatur ab Offset 4
		{"film.MOV", true, other, "", true},
	}
	for _, c := range cases {
		f := &FileEntry{Name: c.name, Deleted: c.deleted, Size: int64(len(c.data)), Chance: "gut", Note: c.note, fs: fakeRec(c.data)}
		if got := CheckContent(f); got != c.down {
			t.Errorf("%s: abgestuft=%v, erwartet %v", c.name, got, c.down)
		}
		if c.down && f.Chance != "überschrieben" {
			t.Errorf("%s: Chance %q", c.name, f.Chance)
		}
	}
}
