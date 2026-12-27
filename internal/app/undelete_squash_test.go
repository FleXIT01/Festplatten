package app

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Kann fpt einen xz-Zusatzfilter nicht, zählen die betroffenen Dateien als Fehler und der Befehl schlägt fehl.
func TestUndeleteSquashFSFilter(t *testing.T) {
	testutil.Need(t, "mksquashfs")
	dir := t.TempDir()
	src, img, out := filepath.Join(dir, "src"), filepath.Join(dir, "a.sqfs"), filepath.Join(dir, "ziel")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	arm := make([]byte, 5*131072) // lauter BL-Befehle: hier lohnt sich der ARM-Filter sicher
	for at := 0; at+4 <= len(arm); at += 4 {
		binary.LittleEndian.PutUint32(arm[at:], uint32((4000*(1+at/4%3)-(at+8))/4)&0xFFFFFF|0xEB000000)
	}
	for name, b := range map[string][]byte{"arm.bin": arm, "text.txt": []byte("hallo")} {
		if err := os.WriteFile(filepath.Join(src, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sh(t, "mksquashfs", src, img, "-quiet", "-noappend", "-no-progress", "-comp", "xz", "-Xbcj", "arm")
	code, ausgabe := runFpt(t, "undelete", img, "--existing", "--out", out)
	if code == 0 || !strings.Contains(ausgabe, "Fehler: 1") || !strings.Contains(ausgabe, "Zusatzfilter ARM") {
		t.Fatalf("Code %d:\n%s", code, ausgabe)
	}
	if b, err := os.ReadFile(filepath.Join(out, "text.txt")); err != nil || string(b) != "hallo" {
		t.Fatalf("die lesbare Datei fehlt: %v", err)
	}
}

// Fehlen wegen eines Filters ganze Ordner, ist das auch ohne gescheiterte Datei ein Fehler – aber nur beim Retten.
func TestUndeleteFilterOrdner(t *testing.T) {
	u := &undeleteJob{out: "ziel", existing: true, filterFehlt: errors.New("xz: Zusatzfilter ARM wird nicht unterstützt")}
	if err := u.incomplete(); err == nil || !strings.Contains(err.Error(), "ARM") {
		t.Errorf("Rettung: %v", err)
	}
	u.out = "" // nur ansehen: die Warnung reicht, die Liste soll ankommen
	if err := u.incomplete(); err != nil {
		t.Errorf("Ansehen: %v", err)
	}
}
