package fde

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"hash"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

var quickKDF = KeyKDF{Time: 4, Memory: 32, CPUs: 1}

func csTool(t *testing.T, stdin string, args ...string) error {
	t.Helper()
	c := exec.Command("cryptsetup", args...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	if err != nil {
		return errors.New(strings.TrimSpace(string(out)) + ": " + err.Error())
	}
	return nil
}

func csOpens(t *testing.T, path, pw string) bool {
	return csTool(t, pw, "open", "--test-passphrase", "--key-file", "-", path) == nil
}

func openRW(t *testing.T, path string) disk.Device {
	t.Helper()
	d, err := disk.Open(path, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Mit cryptsetup angelegt, mit fpt geändert, mit cryptsetup geprüft – und umgekehrt.
func TestLUKSKennwoerter(t *testing.T) {
	if !testutil.Has(t, "cryptsetup") {
		return
	}
	rounds := luks1Rounds
	luks1Rounds = func(func() hash.Hash, int) int { return 1000 }
	defer func() { luks1Rounds = rounds }()
	if n := rounds(sha256.New, 32); n < 200000 || n > 20000000 {
		t.Errorf("Rundenzahl %d", n)
	}
	for _, c := range []struct {
		name string
		args []string
	}{
		{"LUKS1", []string{"--type", "luks1", "--pbkdf-force-iterations", "1000"}},
		{"LUKS1 cbc-essiv sha1", []string{"--type", "luks1", "--pbkdf-force-iterations", "1000", "--cipher", "aes-cbc-essiv:sha256", "--key-size", "256", "--hash", "sha1"}},
		{"LUKS2", []string{"--type", "luks2", "--pbkdf", "argon2id", "--pbkdf-force-iterations", "4", "--pbkdf-memory", "32", "--pbkdf-parallel", "1"}},
		{"LUKS2 großer Kopf", []string{"--type", "luks2", "--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000", "--luks2-metadata-size", "64k", "--sector-size", "4096", "--cipher", "aes-xts-plain64"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "c.img")
			if err := os.WriteFile(p, make([]byte, 20<<20), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := csTool(t, "altes Kennwort", append([]string{"luksFormat", "-q", "--key-file", "-"}, append(c.args, p)...)...); err != nil {
				t.Fatal(err)
			}
			d := openRW(t, p)
			defer d.Close()
			old, neu, third := []byte("altes Kennwort"), []byte("neues Kennwort äöü"), []byte("drittes")
			v, err := OpenLUKS(d, 0, old)
			if err != nil {
				t.Fatal(err)
			}
			if err := RemoveLUKSKey(d, 0, old); !errors.Is(err, ErrLastKey) {
				t.Fatalf("letztes Kennwort: %v", err)
			}
			if err := ChangeLUKSKey(d, 0, []byte("falsch"), neu, quickKDF); !errors.Is(err, ErrWrongKey) {
				t.Fatalf("falsches Kennwort: %v", err)
			}
			if err := ChangeLUKSKey(d, 0, old, neu, quickKDF); err != nil {
				t.Fatal(err)
			}
			if _, err := AddLUKSKey(d, 0, neu, third, quickKDF); err != nil {
				t.Fatal(err)
			}
			if _, err := AddLUKSKey(d, 0, neu, third, quickKDF); err == nil {
				t.Error("dasselbe Kennwort zweimal angenommen")
			}
			if csOpens(t, p, string(old)) || !csOpens(t, p, string(neu)) || !csOpens(t, p, string(third)) {
				t.Error("cryptsetup: alt darf nicht, neu und drittes müssen öffnen")
			}
			if err := RemoveLUKSKey(d, 0, neu); err != nil {
				t.Fatal(err)
			}
			if csOpens(t, p, string(neu)) || !csOpens(t, p, string(third)) {
				t.Error("cryptsetup nach dem Entfernen")
			}
			if w, err := OpenLUKS(d, 0, third); err != nil || !bytes.Equal(w.key, v.key) {
				t.Errorf("Hauptschlüssel verändert: %v", err)
			}
			// cryptsetup kann mit dem geänderten Kopf weiterarbeiten
			kf := filepath.Join(t.TempDir(), "k")
			if err := os.WriteFile(kf, []byte("von cryptsetup"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := csTool(t, string(third), "luksAddKey", "-q", "--key-file", "-", "--pbkdf-force-iterations", "1000", "--pbkdf", "pbkdf2", p, kf); err != nil {
				t.Errorf("cryptsetup luksAddKey: %v", err)
			}
			if _, err := OpenLUKS(d, 0, []byte("von cryptsetup")); err != nil {
				t.Errorf("Kennwort von cryptsetup: %v", err)
			}
			if out, err := exec.Command("cryptsetup", "luksDump", p).CombinedOutput(); err != nil {
				t.Errorf("luksDump: %v %s", err, out)
			}
		})
	}
}

// cutDev bricht nach n Schreibzugriffen ab, den letzten schreibt es nur halb: wie ein Stromausfall.
type cutDev struct {
	disk.Device
	left int
}

var errCut = errors.New("Strom weg")

func (c *cutDev) WriteAt(p []byte, off int64) (int, error) {
	c.left--
	if c.left > 0 {
		return c.Device.WriteAt(p, off)
	}
	if c.left == 0 {
		_, _ = c.Device.WriteAt(p[:len(p)/1024*512], off)
	}
	return 0, errCut
}

// Bei jedem denkbaren Abbruch öffnet das alte oder das neue Kennwort, mit demselben Hauptschlüssel.
func TestKennwortStromausfall(t *testing.T) {
	old, neu := []byte("altes Kennwort"), []byte("neues Kennwort")
	dir := t.TempDir()
	luks, vc := filepath.Join(dir, "l"), filepath.Join(dir, "v")
	v, err := CreateLUKS2(luks, old, CreateOptions{Time: 4, Memory: 32, CPUs: 1, PBKDF2: 1000, MinSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	if err := CreateVeraCrypt(vc, old, 1<<20); err != nil {
		t.Fatal(err)
	}
	aes := VeraCryptOptions{Hash: "sha512", Cipher: "AES"}
	for _, c := range []struct {
		name, path string
		change     func(disk.Device) error
		open       func(disk.Device, []byte) (*Volume, error)
	}{
		{"LUKS2", luks, func(d disk.Device) error { return ChangeLUKSKey(d, 0, old, neu, quickKDF) },
			func(d disk.Device, pw []byte) (*Volume, error) { return OpenLUKS(d, 0, pw) }},
		{"VeraCrypt", vc, func(d disk.Device) error { _, err := ChangeVeraCryptKey(d, 0, old, neu, aes); return err },
			func(d disk.Device, pw []byte) (*Volume, error) { return OpenVeraCryptOpts(d, 0, pw, false, aes) }},
	} {
		orig, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatal(err)
		}
		d := openRW(t, c.path)
		ref, err := c.open(d, old)
		if err != nil {
			t.Fatal(err)
		}
		for n := 1; ; n++ {
			if n > 20 {
				t.Fatalf("%s: endet nicht", c.name)
			}
			if _, err := d.WriteAt(orig, 0); err != nil {
				t.Fatal(err)
			}
			cerr := c.change(&cutDev{d, n})
			w, err := c.open(d, neu)
			if err != nil {
				w, err = c.open(d, old)
			}
			if err != nil || !bytes.Equal(w.key, ref.key) {
				t.Errorf("%s: nach Abbruch beim %d. Schreiben öffnet kein Kennwort: %v", c.name, n, err)
			}
			if cerr == nil {
				if _, err := c.open(d, old); err == nil {
					t.Errorf("%s: das alte Kennwort gilt noch", c.name)
				}
				t.Logf("%s: %d Schreibschritte geprüft", c.name, n-1)
				break
			}
		}
		d.Close()
	}
}

// VeraCrypt: beide Köpfe tragen das neue Kennwort, die Daten bleiben gleich.
func TestVeraCryptKennwort(t *testing.T) {
	p := filepath.Join(t.TempDir(), "v")
	old, neu := []byte("altes Kennwort"), []byte("neues Kennwort")
	v, err := CreateVeraCryptFile(p, old, 1<<20, "Serpent")
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, v.Size())
	rand.New(rand.NewSource(1)).Read(data)
	if _, err := v.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	v.Close()
	d := openRW(t, p)
	defer d.Close()
	o := VeraCryptOptions{Hash: "sha512", Cipher: "Serpent"}
	if _, err := ChangeVeraCryptKey(d, 0, old, neu, o); err != nil {
		t.Fatal(err)
	}
	for i, c := range vcCands(d, 0, false) {
		if _, err := vcFindHeader(d, []vcCand{c}, neu, o); err != nil {
			t.Errorf("Kopf %d mit neuem Kennwort: %v", i, err)
		}
		if _, err := vcFindHeader(d, []vcCand{c}, old, o); err == nil {
			t.Errorf("Kopf %d öffnet noch mit dem alten Kennwort", i)
		}
	}
	w, err := OpenVeraCryptOpts(d, 0, neu, false, o)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(data))
	if _, err := w.ReadAt(got, 0); err != nil || !bytes.Equal(got, data) {
		t.Errorf("Daten verändert: %v", err)
	}
}

// Liegt das Volume in einer Partition und ist das ganze Laufwerk geöffnet, bleiben fremde Daten am Laufwerksende heil.
func TestVeraCryptKennwortFremdesEnde(t *testing.T) {
	dir := t.TempDir()
	old, neu := []byte("altes Kennwort"), []byte("neues Kennwort")
	if err := CreateVeraCrypt(filepath.Join(dir, "v"), old, 1<<20); err != nil {
		t.Fatal(err)
	}
	vol, err := os.ReadFile(filepath.Join(dir, "v"))
	if err != nil {
		t.Fatal(err)
	}
	other := make([]byte, 1<<20)
	rand.New(rand.NewSource(2)).Read(other)
	p := filepath.Join(dir, "platte")
	if err := os.WriteFile(p, append(append(make([]byte, 1<<20), vol...), other...), 0o600); err != nil {
		t.Fatal(err)
	}
	d := openRW(t, p)
	defer d.Close()
	o := VeraCryptOptions{Hash: "sha512", Cipher: "AES"}
	if _, err := ChangeVeraCryptKey(d, 1<<20, old, neu, o); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenVeraCryptOpts(d, 1<<20, neu, false, o); err != nil {
		t.Error(err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got[2<<20:], other) {
		t.Error("fremde Daten am Laufwerksende überschrieben")
	}
}

// Eine fremde oder beschädigte Kopfsicherung darf weder abstürzen noch über die Grenzen hinausgehen.
func FuzzKopfsicherung(f *testing.F) {
	h := &HeaderBackup{Kind: "VeraCrypt", Size: 1 << 20, Areas: [][2]int64{{0, 16}, {4096, 8}}, data: make([]byte, 24)}
	b, err := h.Raw()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b[:len(b)-32])
	f.Fuzz(func(t *testing.T, body []byte) {
		sum := sha256.Sum256(body) // sonst scheitert alles schon an der Prüfsumme
		h, err := parseHeader(append(append([]byte(nil), body...), sum[:]...))
		if err != nil {
			return
		}
		n := int64(0)
		for _, a := range h.Areas {
			n += a[1]
		}
		if n != int64(len(h.data)) {
			t.Fatalf("Bereiche %d, Daten %d", n, len(h.data))
		}
	})
}

// Beschädigte LUKS2-Metadaten: ändern oder ablehnen, nie abstürzen.
func FuzzLUKS2Kopf(f *testing.F) {
	f.Add([]byte(`{"keyslots":{"0":{"type":"luks2","area":{"offset":"32768","size":"4096"}}},"segments":{"0":{"type":"crypt","offset":"65536"}},"digests":{"0":{"keyslots":["0"]}},"config":{"keyslots_size":"32768"}}`))
	f.Fuzz(func(t *testing.T, js []byte) {
		d := testutil.NewMemDisk(128 << 10)
		b, err := luksHeader(js, false, "x", "")
		if err != nil {
			return
		}
		_, _ = d.WriteAt(b, 0)
		h, err := readLUKS2(d, 0)
		if err != nil || h.editable() != nil {
			return
		}
		if pos, err := h.freeArea(4096); err == nil {
			if lo, hi := h.keyArea(); pos < lo || pos+4096 > hi {
				t.Fatalf("Platz %d außerhalb von %d–%d", pos, lo, hi)
			}
		}
		_ = luks2Remove(d, 0, 0)
	})
}
