package app

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func fat16Image(t *testing.T) (string, []byte) {
	t.Helper()
	gz, err := os.ReadFile("../fsx/testdata/fat16.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(gz))
	raw, _ := io.ReadAll(zr)
	p := filepath.Join(t.TempDir(), "fat16.img")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return p, raw
}

// Partitionieren an einer Image-Datei: Tabelle, Partition mit FAT32, Sicherung, Löschen, Wiederherstellen.
func TestPartitionCommandsOnImage(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "platte.img")
	if err := os.WriteFile(img, make([]byte, 96<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "part", "create-table", img, "gpt")
	if out := mustOK(t, "part", "add", img, "--size", "40M", "--format", "fat32", "--label", "TEST"); !strings.Contains(out, "Partition 1 angelegt") {
		t.Fatalf("add:\n%s", out)
	}
	if out := mustOK(t, "part", "show", img); !strings.Contains(out, "FAT32") || !strings.Contains(out, "frei") {
		t.Fatalf("show:\n%s", out)
	}
	mustOK(t, "part", "backup", img, filepath.Join(dir, "t.json"))
	mustOK(t, "part", "delete", img, "1")
	if out := mustOK(t, "part", "show", img); strings.Contains(out, "FAT32") {
		t.Fatalf("Partition nicht gelöscht:\n%s", out)
	}
	if out := mustOK(t, "part", "scan", img); !strings.Contains(out, "FAT") {
		t.Fatalf("scan findet die gelöschte Partition nicht:\n%s", out)
	}
	mustOK(t, "part", "restore", img, filepath.Join(dir, "t.json"))
	if out := mustOK(t, "part", "show", img); !strings.Contains(out, "FAT32") {
		t.Fatalf("restore:\n%s", out)
	}
	if out := mustOK(t, "part", "types"); !strings.Contains(out, "linux") {
		t.Fatalf("types:\n%s", out)
	}
}

// RAID 0 aus zwei Mitgliedern: Parameter erkennen und Dateien aus dem Verbund lesen.
func TestRaidCommandsOnImages(t *testing.T) {
	img, raw := fat16Image(t)
	_ = img
	const chunk = 64 << 10
	a, b := new(bytes.Buffer), new(bytes.Buffer)
	for off := 0; off+chunk <= len(raw); off += chunk {
		if (off/chunk)%2 == 0 {
			a.Write(raw[off : off+chunk])
		} else {
			b.Write(raw[off : off+chunk])
		}
	}
	dir := t.TempDir()
	pa, pb := filepath.Join(dir, "a.img"), filepath.Join(dir, "b.img")
	os.WriteFile(pa, a.Bytes(), 0o644)
	os.WriteFile(pb, b.Bytes(), 0o644)
	if out := mustOK(t, "raid", "detect", pa, pb); !strings.Contains(out, "RAID 0") || !strings.Contains(out, "64") {
		t.Fatalf("detect:\n%s", out)
	}
	spec := "raid:0,64K:" + pa + "," + pb
	mustOK(t, "raid", "show", spec)
	direct := mustOK(t, "undelete", img, "--all")
	viaRaid := mustOK(t, "undelete", spec, "--all")
	if !strings.Contains(viaRaid, "Dateien gefunden") || strings.Count(direct, "\n") != strings.Count(viaRaid, "\n") {
		t.Fatalf("Dateiliste über RAID weicht ab:\n%s\n---\n%s", direct, viaRaid)
	}
}

// LUKS2-Container (von cryptsetup angelegt): Erkennung, richtiges und falsches Kennwort.
func TestUnlockLUKSWithCryptsetup(t *testing.T) {
	testutil.Need(t, "cryptsetup")
	const cs = "cryptsetup"
	dir := t.TempDir()
	img := filepath.Join(dir, "luks.img")
	os.WriteFile(img, make([]byte, 24<<20), 0o644)
	cmd := exec.Command(cs, "luksFormat", "-q", "--type", "luks2", "--pbkdf", "argon2id", "--pbkdf-memory", "16384", "--pbkdf-force-iterations", "4", "--key-file", "-", img)
	cmd.Stdin = strings.NewReader("geheim")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("luksFormat nicht möglich: %v %s", err, out)
	}
	if out := mustOK(t, "unlock", img, "--info"); !strings.Contains(out, "LUKS") {
		t.Fatalf("--info:\n%s", out)
	}
	t.Setenv("FPT_KEY", "geheim")
	out := mustOK(t, "unlock", img, "--out", filepath.Join(dir, "klar.img"))
	if st, err := os.Stat(filepath.Join(dir, "klar.img")); err != nil || st.Size() != 8<<20 {
		t.Fatalf("entschlüsseltes Image fehlt:\n%s", out)
	}
	t.Setenv("FPT_KEY", "falsch")
	if code, out := runFpt(t, "unlock", img, "--out", filepath.Join(dir, "x.img")); code == 0 || !strings.Contains(out, "falsch") {
		t.Fatalf("falsches Kennwort angenommen (Exit %d):\n%s", code, out)
	}
}

// USB: Image auf einen „Stick“ (Image-Datei) schreiben und verifizieren, Werkzeugstick in einen Ordner.
func TestUSBWriteAndKit(t *testing.T) {
	img, raw := fat16Image(t)
	dir := t.TempDir()
	stick := filepath.Join(dir, "stick.img")
	os.WriteFile(stick, make([]byte, len(raw)+(4<<20)), 0o644)
	if out := mustOK(t, "usb", "write", img, stick); !strings.Contains(out, "SHA-256") {
		t.Fatalf("usb write:\n%s", out)
	}
	got, _ := os.ReadFile(stick)
	if !bytes.Equal(got[:len(raw)], raw) {
		t.Fatal("Stick-Inhalt weicht ab")
	}
	small := filepath.Join(dir, "klein.img")
	os.WriteFile(small, make([]byte, 1<<20), 0o644)
	if code, _ := runFpt(t, "usb", "write", img, small); code == 0 {
		t.Fatal("zu kleiner Stick nicht erkannt")
	}
	kit := filepath.Join(dir, "kit")
	os.MkdirAll(kit, 0o755)
	if code, out := runFpt(t, "usb", "kit", kit); code != 0 && !strings.Contains(out, "Programmordner") && !strings.Contains(out, "fpt") {
		t.Fatalf("usb kit:\n%s", out)
	}
}

// Löschen mit Rechnerdaten und Etikett; Etikettenbogen aus mehreren Zertifikaten; QR lesbar.
func TestWipeWithComputerAndLabels(t *testing.T) {
	dir := t.TempDir()
	out := mustOK(t, "wipe", "sim:ata:etikett1", "--method", "zero", "--cert-dir", dir, "--computer", "--label", "--asset", "INV-7")
	if !strings.Contains(out, "Etikett:") {
		t.Fatalf("kein Etikett:\n%s", out)
	}
	mustOK(t, "wipe", "sim:nvme:etikett2", "--method", "zero", "--cert-dir", dir)
	certs, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(certs) != 2 {
		t.Fatalf("%d Zertifikate", len(certs))
	}
	b, _ := os.ReadFile(certs[0])
	b2, _ := os.ReadFile(certs[1])
	if !strings.Contains(string(b)+string(b2), `"computer"`) {
		t.Fatal("Rechnerdaten fehlen im Zertifikat")
	}
	sheet := filepath.Join(dir, "bogen.html")
	if out := mustOK(t, "cert", "label", certs[0], certs[1], "--out", sheet, "--format", "62x29"); !strings.Contains(out, "Etiketten mit QR-Code: 2") {
		t.Fatalf("cert label:\n%s", out)
	}
	h, _ := os.ReadFile(sheet)
	// zwei QR-Codes, dazu der Strichcode der Inventarnummer INV-7
	if strings.Count(string(h), "<svg") != 3 || !strings.Contains(string(h), "GELÖSCHT") || !strings.Contains(string(h), "62mm 29mm") {
		t.Fatal("Etikettenbogen unvollständig")
	}
	// manipuliertes Zertifikat wird nicht etikettiert
	bad := filepath.Join(dir, "falsch.json")
	os.WriteFile(bad, bytes.Replace(b, []byte("zero"), []byte("ZERO"), 1), 0o644)
	if code, _ := runFpt(t, "cert", "label", bad); code == 0 {
		t.Fatal("manipuliertes Zertifikat etikettiert")
	}
	if out := mustOK(t, "inventory", "--json"); !strings.Contains(out, "{") {
		t.Fatalf("inventory:\n%s", out)
	}
}

// --limit stellt höchstens N Bytes je Datei wieder her (für die Vorschau der Oberfläche).
func TestUndeleteLimit(t *testing.T) {
	img, _ := fat16Image(t)
	full, lim := t.TempDir(), t.TempDir()
	mustOK(t, "undelete", img, "--all", "--out", full)
	mustOK(t, "undelete", img, "--all", "--out", lim, "--limit", "100")
	n := 0
	filepath.Walk(full, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(full, p)
		a, _ := os.ReadFile(p)
		b, err := os.ReadFile(filepath.Join(lim, rel))
		if err != nil {
			t.Errorf("%s fehlt in der begrenzten Wiederherstellung", rel)
			return nil
		}
		want := a
		if len(want) > 100 {
			want = a[:100]
		}
		if !bytes.Equal(b, want) {
			t.Errorf("%s: %d Bytes statt %d", rel, len(b), len(want))
		}
		n++
		return nil
	})
	if n == 0 {
		t.Fatal("keine Dateien wiederhergestellt")
	}
}

// LVM2 (mit echtem lvm2 erzeugte PVs): anzeigen, Dateien aus dem Volume lesen, Hinweis beim PV.
func TestLVMCommands(t *testing.T) {
	unpack := func(name string) string {
		gz, err := os.ReadFile("../lvm/testdata/" + name + ".gz")
		if err != nil {
			t.Fatal(err)
		}
		zr, _ := gzip.NewReader(bytes.NewReader(gz))
		b, _ := io.ReadAll(zr)
		p := filepath.Join(t.TempDir(), name)
		os.WriteFile(p, b, 0o644)
		return p
	}
	pv1, pv2 := unpack("pv1.img"), unpack("pv2.img")
	if out := mustOK(t, "lvm", "show", pv1, pv2); !strings.Contains(out, "fptlvmtest") || !strings.Contains(out, "eins") || !strings.Contains(out, "striped") {
		t.Fatalf("lvm show:\n%s", out)
	}
	if out := mustOK(t, "lvm", "show", pv1); !strings.Contains(out, "fehlende PVs") {
		t.Fatalf("fehlendes PV nicht gemeldet:\n%s", out)
	}
	if out := mustOK(t, "undelete", "lvm:"+pv1+"+"+pv2+"#eins", "--all"); !strings.Contains(out, "brief.txt") {
		t.Fatalf("undelete im LV:\n%s", out)
	}
	dst := t.TempDir()
	mustOK(t, "undelete", "lvm:"+pv1+"+"+pv2+"#zwei", "--all", "--out", dst)
	if b, _ := os.ReadFile(filepath.Join(dst, "NOTIZ.TXT")); !strings.Contains(string(b), "Gestreiftes Volume") {
		if b2, _ := os.ReadFile(filepath.Join(dst, "notiz.txt")); !strings.Contains(string(b2), "Gestreiftes Volume") {
			t.Fatal("Datei aus gestreiftem Volume nicht gerettet")
		}
	}
	// Synology-SHR-Prinzip: LVM auf einem RAID-1 (hier ein Spiegel aus zwei Kopien von PV 1)
	pv1b := filepath.Join(t.TempDir(), "pv1-spiegel.img")
	b1, _ := os.ReadFile(pv1)
	os.WriteFile(pv1b, b1, 0o644)
	if out := mustOK(t, "undelete", "lvm:raid:1,64K:"+pv1+","+pv1b+"+"+pv2+"#eins", "--all"); !strings.Contains(out, "brief.txt") {
		t.Fatalf("LVM auf RAID:\n%s", out)
	}
	if code, out := runFpt(t, "undelete", pv1); code == 0 || !strings.Contains(out, "lvm show") {
		t.Fatalf("Hinweis beim PV fehlt (Exit %d):\n%s", code, out)
	}
}
