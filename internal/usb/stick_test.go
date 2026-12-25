package usb

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// stick verhält sich wie ein echtes Gerät (IsFile falsch) und war vorher in Gebrauch.
type stick struct{ *testutil.MemDisk }

func (stick) IsFile() bool { return false }

func usedStick(size int64) stick {
	d := testutil.NewMemDisk(size)
	for i := range d.Data {
		d.Data[i] = 0xA5
	}
	copy(d.Data[size-512:], "EFI PART") // GPT-Sicherung der früheren Nutzung
	return stick{d}
}

func randomImage(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(7)).Read(b)
	return b
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestWriteStream(t *testing.T) {
	ui.Quiet = true
	const size = 16 << 20
	img := randomImage(9<<20 + 700) // mehrere Blöcke, endet mitten im Sektor
	d := usedStick(size)
	res, err := WriteStream(iotestSlow{bytes.NewReader(img)}, d, WriteOptions{Size: int64(len(img)), Verify: true, WantSHA256: strings.ToUpper(sum(img)), Progress: ui.NewProgress("Test", 1)})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Verified || res.Bytes != int64(len(img)) || res.SHA256 != sum(img) || !bytes.Equal(d.Data[:len(img)], img) {
		t.Fatalf("falsch geschrieben: %+v", res)
	}
	after := (len(img) + 511) / 512 * 512
	for name, r := range map[string][2]int{"Rest des letzten Sektors": {len(img), after}, "dahinter": {after, after + wipeLen}, "GPT-Sicherung": {size - wipeLen, size}} {
		if !bytes.Equal(d.Data[r[0]:r[1]], make([]byte, r[1]-r[0])) {
			t.Errorf("%s nicht genullt", name)
		}
	}
	if d.Data[after+wipeLen] != 0xA5 {
		t.Error("mehr als nötig überschrieben")
	}
}

// iotestSlow liefert die Daten in kleinen, ungeraden Stücken wie ein Netzwerk.
type iotestSlow struct{ r io.Reader }

func (s iotestSlow) Read(p []byte) (int, error) {
	if len(p) > 40001 {
		p = p[:40001]
	}
	return s.r.Read(p)
}

type brokenReader struct{ r io.Reader }

func (b brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		err = errors.New("Leitung unterbrochen")
	}
	return n, err
}

func TestWriteStreamErrors(t *testing.T) {
	ui.Quiet = true
	img := randomImage(6 << 20)
	stop := int32(1)
	for name, tc := range map[string]struct {
		r    io.Reader
		size int64
		o    WriteOptions
		prep func(stick)
		want string
	}{
		"bekannt zu groß":     {bytes.NewReader(img), 4 << 20, WriteOptions{Size: 6 << 20}, nil, "größer als der Stick"},
		"unbekannt zu groß":   {bytes.NewReader(img), 5 << 20, WriteOptions{}, nil, "größer als der Stick"},
		"abgeschnitten":       {bytes.NewReader(img[:5<<20]), 8 << 20, WriteOptions{Size: 6 << 20}, nil, "unvollständig"},
		"leer":                {bytes.NewReader(nil), 8 << 20, WriteOptions{}, nil, "leer"},
		"Quelle bricht ab":    {brokenReader{bytes.NewReader(img)}, 8 << 20, WriteOptions{}, nil, "Leitung unterbrochen"},
		"falsche Prüfsumme":   {bytes.NewReader(img), 8 << 20, WriteOptions{WantSHA256: sum(nil)}, nil, "Prüfsumme"},
		"angehalten":          {bytes.NewReader(img), 8 << 20, WriteOptions{Stop: &stop}, nil, "abgebrochen"},
		"Sektor nimmt nichts": {bytes.NewReader(img), 8 << 20, WriteOptions{Verify: true}, func(d stick) { d.DropWrite[9000] = true }, "VERIFIKATION FEHLGESCHLAGEN"},
		"gefälschter Stick":   {bytes.NewReader(img), 8 << 20, WriteOptions{Verify: true}, func(d stick) { d.RealSize = 4 << 20 }, "VERIFIKATION FEHLGESCHLAGEN"},
		"Sync schlägt fehl":   {bytes.NewReader(img), 8 << 20, WriteOptions{}, func(d stick) { d.SyncErr = errors.New("Gerät weg") }, "Gerät weg"},
	} {
		d := usedStick(tc.size)
		if tc.prep != nil {
			tc.prep(d)
		}
		if _, err := WriteStream(tc.r, d, tc.o); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v (erwartet: %s)", name, err, tc.want)
		}
	}
}

func TestWriteImage(t *testing.T) {
	ui.Quiet = true
	img := randomImage(3 << 20)
	dir := t.TempDir()
	raw, packed := filepath.Join(dir, "a.img"), filepath.Join(dir, "b.img.gz")
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(img)
	w.Close()
	os.WriteFile(raw, img, 0o644)
	os.WriteFile(packed, z.Bytes(), 0o644)
	for _, p := range []string{raw, packed} {
		d := usedStick(8 << 20)
		if res, err := WriteImage(p, d, true, nil); err != nil || !res.Verified || !bytes.Equal(d.Data[:len(img)], img) {
			t.Errorf("%s: %+v %v", filepath.Base(p), res, err)
		}
	}
	small := usedStick(2 << 20)
	if _, err := WriteImage(raw, small, true, nil); err == nil || small.Data[0] != 0xA5 {
		t.Errorf("zu kleiner Stick: %v, Anfang schon überschrieben: %v", err, small.Data[0] != 0xA5)
	}
}

func TestInspectISO(t *testing.T) {
	iso := make([]byte, 64<<10)
	copy(iso[0x8001:], "CD001")
	hybrid := append([]byte(nil), iso...)
	hybrid[510], hybrid[511] = 0x55, 0xAA
	uefi := append([]byte(nil), hybrid...)
	uefi[446+16+4] = 0xEF
	gpt := append([]byte(nil), hybrid...)
	copy(gpt[512:], "EFI PART")
	for name, tc := range map[string]struct {
		b           []byte
		hybrid, efi bool
		note        string
	}{
		"nur ISO":     {iso, false, false, "Reines ISO"},
		"hybrid":      {hybrid, true, false, "Hybrid-Image"},
		"hybrid UEFI": {uefi, true, true, "BIOS + UEFI"},
		"hybrid GPT":  {gpt, true, true, "BIOS + UEFI"},
		"roh, kurz":   {make([]byte, 100), false, false, "Rohes Image"},
	} {
		p := filepath.Join(t.TempDir(), "x")
		os.WriteFile(p, tc.b, 0o644)
		h, e, note, err := InspectISO(p)
		if err != nil || h != tc.hybrid || e != tc.efi || !strings.Contains(note, tc.note) {
			t.Errorf("%s: %v %v %q %v", name, h, e, note, err)
		}
	}
	if _, _, _, err := InspectISO(filepath.Join(t.TempDir(), "fehlt")); err == nil {
		t.Error("fehlende Datei nicht gemeldet")
	}
}

// stickFiles liest alle Dateien der ersten Partition.
func stickFiles(t *testing.T, d disk.Device) (*part.Table, map[string][]byte) {
	t.Helper()
	tab, err := part.Read(d)
	if err != nil || len(tab.Partitions) != 1 || !tab.Partitions[0].Bootable {
		t.Fatalf("Partitionstabelle: %+v %v", tab, err)
	}
	fs, err := fsx.OpenFAT(d, int64(tab.Partitions[0].StartLBA)*512)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range files {
		if f.Dir {
			out[strings.ToLower(f.Path)] = nil
			continue
		}
		var b bytes.Buffer
		if err := fs.Recover(f, &b); err != nil {
			t.Fatalf("%s: %v", f.Path, err)
		}
		out[strings.ToLower(f.Path)] = b.Bytes()
	}
	return tab, out
}

func TestMakeKitAndCopyKit(t *testing.T) {
	ui.Quiet = true
	d := usedStick(96 << 20)
	off, err := MakeKit(d, "FPT")
	if err != nil {
		t.Fatal(err)
	}
	if tab, files := stickFiles(t, d); int64(tab.Partitions[0].StartLBA)*512 != off || len(files) != 0 {
		t.Errorf("Offset %d, Dateien %v", off, files)
	}

	bin, target := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(bin, "fpt-linux-amd64"), []byte("programm"), 0o755)
	os.WriteFile(filepath.Join(bin, "ANLEITUNG.md"), []byte("hilfe"), 0o644)
	os.WriteFile(filepath.Join(bin, "privat.txt"), []byte("nein"), 0o644)
	got, err := CopyKit(target, bin)
	if err != nil || strings.Join(got, " ") != "ANLEITUNG.md fpt-linux-amd64" {
		t.Fatalf("%v %v", got, err)
	}
	b, _ := os.ReadFile(filepath.Join(target, "fpt", "fpt-linux-amd64"))
	if _, err := os.Stat(filepath.Join(target, "fpt", "privat.txt")); err == nil || string(b) != "programm" {
		t.Error("falsche Dateien kopiert")
	}
	for _, n := range []string{"iso", "zertifikate", "LIESMICH.txt"} {
		if !fileExists(filepath.Join(target, n)) {
			t.Errorf("%s fehlt", n)
		}
	}
	os.RemoveAll(filepath.Join(target, "iso"))
	os.WriteFile(filepath.Join(target, "iso"), nil, 0o644) // Ordner lässt sich nicht anlegen
	if _, err := CopyKit(target, bin); err == nil {
		t.Error("fehlender Ordner nicht gemeldet")
	}
}

func multibootAssets(t *testing.T) (dir string, core []byte) {
	t.Helper()
	dir = t.TempDir()
	core = randomImage(30000)
	for n, b := range map[string][]byte{
		"boot.img": bytes.Repeat([]byte{0xEB}, 512), "core.img": core, "BOOTX64.EFI": []byte("shim"), "grubx64.efi": []byte("grub"),
		"i386-pc/fat.mod": []byte("modul"), "GRUB-LIZENZ.txt": []byte("GPL"),
	} {
		p := filepath.Join(dir, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, b, 0o644)
	}
	return dir, core
}

func TestMakeMultiboot(t *testing.T) {
	ui.Quiet = true
	assets, core := multibootAssets(t)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "fpt-linux-amd64"), []byte("programm"), 0o755)
	iso := filepath.Join(t.TempDir(), "Mein System.iso")
	os.WriteFile(iso, randomImage(1<<20), 0o644)
	d := usedStick(96 << 20)
	if err := MakeMultiboot(d, MultibootOptions{Assets: assets, ISOs: []string{iso}, BinDir: bin}); err != nil {
		t.Fatal(err)
	}
	tab, files := stickFiles(t, d)
	for p, want := range map[string]string{
		"/efi/boot/bootx64.efi": "shim", "/efi/boot/grubx64.efi": "grub", "/boot/grub/grub.cfg": MultibootConfig, "/boot/grub/i386-pc/fat.mod": "modul",
		"/boot/grub/lizenz.txt": "GPL", "/fpt/fpt-linux-amd64": "programm", "/iso/mein system.iso": string(randomImage(1 << 20)), "/boot/fpt-multiboot.id": "fpt\n",
	} {
		if b, ok := files[p]; !ok || string(b) != want {
			t.Errorf("%s fehlt oder ist falsch (%d Bytes)", p, len(b))
		}
	}
	// Bootcode im MBR (ohne die Partitionstabelle anzutasten), core.img dahinter und vor der Partition
	if d.Data[0] != 0xEB || d.Data[510] != 0x55 || d.Data[511] != 0xAA || binary.LittleEndian.Uint64(d.Data[0x5C:]) != 1 {
		t.Error("MBR falsch")
	}
	if !bytes.Equal(d.Data[512+512:512+len(core)], core[512:]) || int64(tab.Partitions[0].StartLBA)*512 < int64(512+len(core)) {
		t.Error("core.img falsch oder von der Partition überlappt")
	}
}

func TestMakeMultibootErrors(t *testing.T) {
	ui.Quiet = true
	assets, _ := multibootAssets(t)
	empty := t.TempDir()
	d := usedStick(96 << 20)
	if err := MakeMultiboot(d, MultibootOptions{Assets: empty}); err == nil || d.Data[0] != 0xA5 {
		t.Errorf("fehlende Bausteine: %v", err)
	}
	d.SS = 4096
	if err := MakeMultiboot(d, MultibootOptions{Assets: assets, BinDir: empty}); err == nil || d.Data[0] != 0xA5 {
		t.Errorf("4096-Byte-Sektoren: %v", err)
	}
	// Passen die Programme nicht mehr auf den Stick, muss fpt das sagen
	bin := t.TempDir()
	big := filepath.Join(bin, "fpt-gross")
	os.WriteFile(big, nil, 0o755)
	os.Truncate(big, 200<<20)
	if err := MakeMultiboot(usedStick(96<<20), MultibootOptions{Assets: assets, BinDir: bin}); err == nil || !strings.Contains(err.Error(), "fpt-gross") {
		t.Errorf("voller Stick: %v", err)
	}
}
