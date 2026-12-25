package app

import "testing"

// Ein zu langer Datenträgername ließ mkfs.exfat abbrechen (Issue #18). capLabel kürzt je Dateisystem.
func TestCapLabel(t *testing.T) {
	for _, c := range []struct {
		fs, in, want string
	}{
		{"exfat", "Mein langer USB Stick Name", "Mein langer"},
		{"exfat", "Büro", "Büro"},
		{"fat32", "ABCDEFGHIJKL", "ABCDEFGHIJK"},
		{"ntfs", "Ein ziemlich langer NTFS-Name der elf Zeichen deutlich überschreitet aber dreißig nicht", "Ein ziemlich langer NTFS-Name de"},
		{"ext4", "0123456789abcdefGHIJ", "0123456789abcdef"},
		{"btrfs", "kurz", "kurz"},
		{"unbekannt", "egal wie lang auch immer", "egal wie lang auch immer"},
	} {
		if got := capLabel(c.fs, c.in); got != c.want {
			t.Errorf("capLabel(%q, %q) = %q, want %q", c.fs, c.in, got, c.want)
		}
	}
	// Mehrbyte-Zeichen zählen als ein Zeichen, nicht als Bytes.
	if got := capLabel("exfat", "ÄÖÜäöüßÄÖÜäöü"); len([]rune(got)) != 11 {
		t.Errorf("Umlaute: %q hat %d Zeichen", got, len([]rune(got)))
	}
}
