package fde

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Von Windows verschlüsselte Laufwerke aus dem cryptsetup-Projekt (tests/bitlk-images.tar.xz), mit Prüfsumme des
// ganzen entschlüsselten Laufwerks. FPT_BITLK_DATA zeigt auf den entpackten Ordner bitlk-images.
func TestBitLockerImagesFromCryptsetup(t *testing.T) {
	dir := os.Getenv("FPT_BITLK_DATA")
	if dir == "" {
		t.Skip("FPT_BITLK_DATA nicht gesetzt")
	}
	conf, err := os.ReadFile(filepath.Join(dir, "images.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sec := range strings.Split(string(conf), "\n[")[1:] {
		sec := sec // die Teiltests laufen gleichzeitig
		name := filepath.Base(sec[:strings.Index(sec, "]")])
		val := func(k string) string {
			if m := regexp.MustCompile(`(?m)^` + k + `=["']?([^"'\n]*)`).FindStringSubmatch(sec); m != nil {
				return m[1]
			}
			return ""
		}
		for _, key := range []string{"PW", "RP", "RP2", "SK"} {
			if val(key) == "" {
				continue
			}
			name, key := name, key
			t.Run(name+"/"+key, func(t *testing.T) {
				t.Parallel()
				d, err := disk.OpenRaw(filepath.Join(dir, name+".img"), disk.OpenOptions{})
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				if !IsBitLocker(d, 0) {
					t.Fatal("nicht erkannt")
				}
				cr := ParseCredential(val(key))
				if key == "SK" {
					cr = Credentials{BEKFile: filepath.Join(dir, filepath.Base(val(key)))}
				}
				v, err := OpenBitLocker(d, 0, cr)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(name, "-eow") {
					if !strings.Contains(v.Info, "noch nicht fertig") {
						t.Errorf("%s: kein Hinweis auf unfertige Verschlüsselung", v.Info)
					}
					return
				}
				if val("SHA256SUM") == "" { // cryptsetup öffnet diesen Zustand nicht
					if b, err := disk.ReadSectors(v, 0, 512); err != nil || string(b[3:11]) != "NTFS    " {
						t.Errorf("%s: kein NTFS im Startsektor (%v)", v.Info, err)
					}
					return
				}
				h := sha256.New()
				if _, err := io.CopyBuffer(h, io.NewSectionReader(v, 0, v.Size()), make([]byte, 1<<20)); err != nil {
					t.Fatal(err)
				}
				if got := hex.EncodeToString(h.Sum(nil)); got != val("SHA256SUM") {
					t.Errorf("%s: Inhalt falsch (Größe %d von %d)", v.Info, v.Size(), d.Size())
				}
			})
		}
	}
}
