package vdisk

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

func run(t *testing.T, dir string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func hashDev(t *testing.T, d disk.Device) ([32]byte, []byte) {
	buf := make([]byte, d.Size())
	// ungerade Blockgrößen, um Grenzfälle der Blockaufteilung zu prüfen
	for off := 0; off < len(buf); {
		n := 777777
		if off+n > len(buf) {
			n = len(buf) - off
		}
		if _, err := d.ReadAt(buf[off:off+n], int64(off)); err != nil && off+n < len(buf) {
			t.Fatalf("ReadAt %d: %v", off, err)
		}
		off += n
	}
	return sha256.Sum256(buf), buf
}

// TestAgainstQemuImg erzeugt alle Formate mit qemu-img (Referenz) und vergleicht.
func TestAgainstQemuImg(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img nicht installiert")
	}
	dir := t.TempDir()
	raw := make([]byte, 40<<20)
	rand.Read(raw[1<<20 : 9<<20])
	rand.Read(raw[30<<20 : 31<<20])
	copy(raw[510:], []byte{0x55, 0xAA})
	os.WriteFile(filepath.Join(dir, "raw.img"), raw, 0o644)
	want := sha256.Sum256(raw)
	cases := map[string][]string{
		"dyn.vhd":     {"-O", "vpc", "-o", "subformat=dynamic"},
		"fix.vhd":     {"-O", "vpc", "-o", "subformat=fixed"},
		"d.vhdx":      {"-O", "vhdx"},
		"f.vhdx":      {"-O", "vhdx", "-o", "subformat=fixed"},
		"sparse.vmdk": {"-O", "vmdk"},
		"stream.vmdk": {"-O", "vmdk", "-o", "subformat=streamOptimized"},
		"flat.vmdk":   {"-O", "vmdk", "-o", "subformat=monolithicFlat"},
		"split.vmdk":  {"-O", "vmdk", "-o", "subformat=twoGbMaxExtentSparse"},
		"q.qcow2":     {"-O", "qcow2"},
		"qc.qcow2":    {"-O", "qcow2", "-c"},
		"q010.qcow2":  {"-O", "qcow2", "-o", "compat=0.10"},
		"dyn.vdi":     {"-O", "vdi"},
		"st.vdi":      {"-O", "vdi", "-o", "static=on"},
	}
	for name, args := range cases {
		run(t, dir, "qemu-img", append(append([]string{"convert"}, args...), "raw.img", name)...)
		d, ok, err := Open(filepath.Join(dir, name))
		if err != nil || !ok {
			t.Errorf("%s: nicht geöffnet: %v", name, err)
			continue
		}
		if filepath.Ext(name) == ".vhd" {
			// VHD rundet auf CHS-Geometrie auf: Präfix vergleichen, Rest muss Null sein
			_, all := hashDev(t, d)
			if len(all) < len(raw) || !bytes.Equal(all[:len(raw)], raw) || !bytes.Equal(all[len(raw):], make([]byte, len(all)-len(raw))) {
				t.Errorf("%s: Inhalt weicht ab", name)
			}
			d.Close()
			continue
		}
		if d.Size() != int64(len(raw)) {
			t.Errorf("%s: Größe %d statt %d", name, d.Size(), len(raw))
		}
		if got, _ := hashDev(t, d); got != want {
			t.Errorf("%s: Inhalt weicht ab", name)
		}
		d.Close()
	}
	// Differenz-/Snapshot-Ketten: Basis + Overlay mit Änderungen
	run(t, dir, "qemu-img", "create", "-f", "qcow2", "-b", "q.qcow2", "-F", "qcow2", "ov.qcow2")
	run(t, dir, "qemu-img", "create", "-f", "vpc", "base.vhd", "40M")
	changed := make([]byte, len(raw))
	copy(changed, raw)
	copy(changed[5<<20:], bytes.Repeat([]byte("FPT!"), 1000))
	os.WriteFile(filepath.Join(dir, "changed.img"), changed, 0o644)
	run(t, dir, "qemu-img", "rebase", "-u", "-b", "", "ov.qcow2")
	run(t, dir, "qemu-img", "create", "-f", "qcow2", "-b", "q.qcow2", "-F", "qcow2", "ov2.qcow2")
	run(t, dir, "qemu-io", "-c", "write -P 0x46 5M 4000", "ov2.qcow2")
	d, ok, err := Open(filepath.Join(dir, "ov2.qcow2"))
	if err != nil || !ok {
		t.Fatalf("Overlay: %v", err)
	}
	_, got := hashDev(t, d)
	exp := make([]byte, len(raw))
	copy(exp, raw)
	for i := 0; i < 4000; i++ {
		exp[5<<20+i] = 0x46
	}
	if !bytes.Equal(got, exp) {
		t.Error("QCOW2-Overlay mit Basis-Image falsch gelesen")
	}
}

func TestAgainstEwfacquire(t *testing.T) {
	if _, err := exec.LookPath("ewfacquire"); err != nil {
		t.Skip("ewfacquire nicht installiert")
	}
	dir := t.TempDir()
	raw := make([]byte, 24<<20)
	rand.Read(raw[:12<<20])
	os.WriteFile(filepath.Join(dir, "raw.img"), raw, 0o644)
	for _, c := range []string{"deflate:best", "none"} {
		out := filepath.Join(dir, "e"+c[:4])
		run(t, dir, "ewfacquire", "-u", "-t", out, "-c", c, "-S", "10MiB", "-b", "64", "raw.img")
		d, ok, err := Open(out + ".E01")
		if err != nil || !ok {
			t.Fatalf("E01 (%s): %v", c, err)
		}
		if got, _ := hashDev(t, d); got != sha256.Sum256(raw) || d.Size() != int64(len(raw)) {
			t.Errorf("E01 (%s): Inhalt/Größe weicht ab (%d)", c, d.Size())
		}
	}
}

func TestVMDKSnapshot(t *testing.T) {
	if _, err := exec.LookPath("qemu-io"); err != nil {
		t.Skip("qemu-io fehlt")
	}
	dir := t.TempDir()
	raw := make([]byte, 16<<20)
	rand.Read(raw)
	os.WriteFile(filepath.Join(dir, "raw.img"), raw, 0o644)
	run(t, dir, "qemu-img", "convert", "-O", "vmdk", "raw.img", "base.vmdk")
	run(t, dir, "qemu-img", "create", "-f", "vmdk", "-b", "base.vmdk", "-F", "vmdk", "snap.vmdk")
	run(t, dir, "qemu-io", "-c", "write -P 0x41 1M 64k", "snap.vmdk")
	d, ok, err := Open(filepath.Join(dir, "snap.vmdk"))
	if err != nil || !ok {
		t.Fatal(err)
	}
	_, got := hashDev(t, d)
	for i := 0; i < 64<<10; i++ {
		raw[1<<20+i] = 0x41
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("VMDK-Snapshot falsch gelesen")
	}
}

func TestCreateVHDValidatedByQemu(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img fehlt")
	}
	dir := t.TempDir()
	raw := make([]byte, 30<<20)
	rand.Read(raw[3<<20 : 7<<20])
	os.WriteFile(filepath.Join(dir, "raw.img"), raw, 0o644)
	src, _ := disk.OpenRaw(filepath.Join(dir, "raw.img"), disk.OpenOptions{})
	for _, dyn := range []bool{true, false} {
		name := map[bool]string{true: "dyn.vhd", false: "fix.vhd"}[dyn]
		if _, err := CreateVHD(src, filepath.Join(dir, name), dyn, nil); err != nil {
			t.Fatal(err)
		}
		run(t, dir, "qemu-img", "compare", "-f", "raw", "-F", "vpc", "raw.img", name)
		d, ok, err := Open(filepath.Join(dir, name))
		if !ok || err != nil {
			t.Fatal(err)
		}
		_, got := hashDev(t, d)
		if !bytes.Equal(got[:len(raw)], raw) {
			t.Fatalf("%s: Rücklesen falsch", name)
		}
	}
}

// testdata/small.dmg.gz: UDIF mit Blöcken roh, null, zlib, bzip2, ADC, LZFSE, xz (ULMO)
// (Struktur und alle Blocktypen außer LZFSE gegen dmg2img geprüft).
func TestDMG(t *testing.T) {
	b := loadGz(t, "small.dmg")
	p := filepath.Join(t.TempDir(), "x.dmg")
	os.WriteFile(p, b, 0o644)
	d, ok, err := Open(p)
	if err != nil || !ok {
		t.Fatalf("DMG: %v", err)
	}
	defer d.Close()
	if d.Size() != 9*32768 {
		t.Fatalf("Größe %d", d.Size())
	}
	got, _ := hashDev(t, d)
	if hex.EncodeToString(got[:]) != "1ad858af12d22d12430aa755c1f733a6f6db4bfbee1d7d752c489c41df36f9f9" {
		t.Fatal("DMG-Inhalt weicht ab")
	}
	// beschädigter Trailer → Fehler statt Absturz
	bad := append([]byte(nil), b...)
	copy(bad[len(bad)-512+216:], []byte{0x7F, 0, 0, 0, 0, 0, 0, 0})
	os.WriteFile(p, bad, 0o644)
	if _, _, err := Open(p); err == nil {
		t.Fatal("beschädigtes DMG akzeptiert")
	}
}

func TestADC(t *testing.T) {
	// "abc" literal, dann 2-Byte-Kopie (Länge 3, Distanz 3) → "abcabc"
	out, err := adcDecode([]byte{0x82, 'a', 'b', 'c', 0x00, 0x02}, 100)
	if err != nil || string(out) != "abcabc" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := adcDecode([]byte{0x00, 0x50}, 100); err == nil {
		t.Fatal("ungültige Distanz akzeptiert")
	}
}

// Mehrteiliges DMG (NAME.dmg + NAME.002.dmgpart): aus dem Test-DMG durch Aufteilen der
// Datenspur erzeugt; muss dieselben Daten liefern. Vertauschte Segmente werden erkannt.
func TestDMGSegmented(t *testing.T) {
	b := loadGz(t, "small.dmg")
	koly := b[len(b)-512:]
	forkLen := int(binary.BigEndian.Uint64(koly[32:]))
	xmlOff, xmlLen := int(binary.BigEndian.Uint64(koly[216:])), int(binary.BigEndian.Uint64(koly[224:]))
	xml := b[xmlOff : xmlOff+xmlLen]
	cut := forkLen / 2
	mk := func(n, run int, data []byte, withXML bool) []byte {
		k := append([]byte(nil), koly...)
		binary.BigEndian.PutUint64(k[16:], uint64(run))
		binary.BigEndian.PutUint64(k[24:], 0)
		binary.BigEndian.PutUint64(k[32:], uint64(len(data)))
		binary.BigEndian.PutUint32(k[56:], uint32(n))
		binary.BigEndian.PutUint32(k[60:], 2)
		out := append([]byte(nil), data...)
		if withXML {
			binary.BigEndian.PutUint64(k[216:], uint64(len(out)))
			binary.BigEndian.PutUint64(k[224:], uint64(len(xml)))
			out = append(out, xml...)
		} else {
			binary.BigEndian.PutUint64(k[216:], 0)
			binary.BigEndian.PutUint64(k[224:], 0)
		}
		return append(out, k...)
	}
	dir := t.TempDir()
	p1, p2 := filepath.Join(dir, "mac.dmg"), filepath.Join(dir, "mac.002.dmgpart")
	os.WriteFile(p1, mk(1, 0, b[:cut], true), 0o644)
	os.WriteFile(p2, mk(2, cut, b[cut:forkLen], false), 0o644)
	d, ok, err := Open(p1)
	if err != nil || !ok {
		t.Fatalf("mehrteiliges DMG: %v", err)
	}
	got, _ := hashDev(t, d)
	d.Close()
	if hex.EncodeToString(got[:]) != "1ad858af12d22d12430aa755c1f733a6f6db4bfbee1d7d752c489c41df36f9f9" {
		t.Fatal("Inhalt des mehrteiligen DMG weicht ab")
	}
	// falsche Laufpositionen → Plausibilitätsprüfung schlägt an
	os.WriteFile(p2, mk(2, cut+512, b[cut:forkLen], false), 0o644)
	if d, _, err := Open(p1); err == nil {
		h, _ := hashDev(t, d)
		d.Close()
		if h == got {
			t.Fatal("verschobenes Segment unbemerkt, aber gleiche Daten?")
		}
		t.Fatal("verschobenes Segment nicht erkannt")
	}
	if err := os.Remove(p2); err != nil {
		t.Fatal(err) // Windows: Datei noch geöffnet → Segmente werden nicht geschlossen
	}
	if _, _, err := Open(p1); err == nil {
		t.Fatal("fehlendes Segment nicht erkannt")
	}
}
