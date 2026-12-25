package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/usb"
)

func hexSum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// distroServer bedient die Quellen der Distributionen lokal (Pfad = Host + Pfad).
func distroServer(t *testing.T, files map[string][]byte) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}))
	t.Cleanup(srv.Close)
	old := distroClient
	distroClient = func() *distro.Client {
		c := distro.NewClient()
		c.Rewrite = func(u string) string { return srv.URL + "/" + strings.TrimPrefix(u, "https://") }
		return c
	}
	t.Cleanup(func() { distroClient = old })
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FPT_LIVE", "")
}

// alter Stick: voller Daten, am Ende eine GPT-Sicherung einer früheren Nutzung.
func oldStick(t *testing.T, size int) string {
	b := bytes.Repeat([]byte{0xAB}, size)
	copy(b[size-512:], "EFI PART")
	p := filepath.Join(t.TempDir(), "stick.img")
	os.WriteFile(p, b, 0o644)
	return p
}

func diskImage(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/4096)
	}
	b[510], b[511] = 0x55, 0xAA
	return b
}

// bootImage: Abbild mit MBR und FAT32-Partition, darin die genannten Dateien (Startdateien) –
// so prüft der Test auch die Startfähigkeits-Kontrolle nach dem Schreiben.
func bootImage(t *testing.T, size int, files ...string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "boot.img")
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, n := range files {
		tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(n))})
		tw.Write([]byte(n))
	}
	tw.Close()
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := usb.WriteArchive(&b, d, "BOOT", nil); err != nil {
		t.Fatal(err)
	}
	d.Close()
	img, _ := os.ReadFile(p)
	img = img[:len(img)-1<<20] // Reset nullt das Ende – Abbild kürzer als der Stick
	for i := 0; i < 440; i++ {
		img[i] = byte(i*7 + 1) // Startcode
	}
	return img
}

func checkStick(t *testing.T, stick string, img []byte) {
	t.Helper()
	got, _ := os.ReadFile(stick)
	if !bytes.Equal(got[:len(img)], img) {
		t.Fatal("Stick-Inhalt weicht vom Abbild ab")
	}
	if !allZero(got[len(img) : len(img)+1<<20]) {
		t.Fatal("hinter dem Abbild nicht genullt")
	}
	if !allZero(got[len(got)-1<<20:]) || bytes.Contains(got[len(got)-1<<20:], []byte("EFI PART")) {
		t.Fatal("alte GPT-Sicherung am Stick-Ende nicht entfernt")
	}
	if mid := got[len(img)+2<<20]; mid != 0xAB {
		t.Fatal("Bereich zwischendrin unnötig beschrieben")
	}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// Raspberry Pi OS: Imager-Liste lesen, .img.xz laden, Download- und Entpack-Prüfsumme prüfen,
// beim Schreiben entpacken, alte GPT entfernen, verifizieren, Zwischendatei löschen.
func TestUSBLinuxRaspiosXZ(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz nicht installiert")
	}
	img := bootImage(t, 72<<20, "config.txt", "start4.elf", "kernel8.img")
	cmd := exec.Command("xz", "-c", "-0", "-T1")
	cmd.Stdin = bytes.NewReader(img)
	comp, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	list := func(extract string) []byte {
		b, _ := json.Marshal(map[string]interface{}{"os_list": []interface{}{
			map[string]interface{}{"name": "Raspberry Pi OS (other)", "subitems": []interface{}{
				map[string]interface{}{"name": "Raspberry Pi OS Lite (64-bit)", "url": "https://downloads.raspberrypi.com/lite/pi.img.xz",
					"image_download_sha256": hexSum(comp), "extract_sha256": extract, "extract_size": len(img), "release_date": "2026-10-01"}}}}})
		return b
	}
	files := map[string][]byte{"downloads.raspberrypi.com/lite/pi.img.xz": comp, "downloads.raspberrypi.com/os_list_imagingutility_v4.json": list(hexSum(img))}
	distroServer(t, files)
	stick := oldStick(t, 96<<20)
	out := mustOK(t, "usb", "linux", "raspios-lite", stick)
	for _, w := range []string{"Raspberry-Pi-Startdateien vorhanden", "Startfähigkeit geprüft", "Raspberry Pi OS Lite (64 Bit) 2026-10-01", "geladen und geprüft", "xz-komprimiert", "Verifikation erfolgreich", "Zwischendatei gelöscht", "Entpacktes Abbild stimmt mit der veröffentlichten Prüfsumme überein"} {
		if !strings.Contains(out, w) {
			t.Fatalf("%q fehlt:\n%s", w, out)
		}
	}
	checkStick(t, stick, img)
	if m, _ := filepath.Glob(filepath.Join(linuxCacheDir(), "*")); len(m) != 0 {
		t.Fatalf("Zwischendatei nicht gelöscht: %v", m)
	}
	// Entpacktes Abbild passt nicht zur veröffentlichten Prüfsumme → Fehler.
	files["downloads.raspberrypi.com/os_list_imagingutility_v4.json"] = list(strings.Repeat("0", 64))
	if code, out := runFpt(t, "usb", "linux", "raspios-lite", oldStick(t, 96<<20)); code == 0 || !strings.Contains(out, "entpackten") {
		t.Fatalf("falsche Entpack-Prüfsumme nicht erkannt (Exit %d):\n%s", code, out)
	}
	// Stick zu klein (Größe aus der Liste) → Fehler vor dem Download.
	files["downloads.raspberrypi.com/os_list_imagingutility_v4.json"] = list(hexSum(img))
	if code, out := runFpt(t, "usb", "linux", "raspios-lite", oldStick(t, 32<<20)); code == 0 || !strings.Contains(out, "nur") {
		t.Fatalf("zu kleiner Stick (Exit %d):\n%s", code, out)
	}
}

// Ubuntu (ISO, neueste LTS + Punktversion) direkt ohne Zwischendatei; manipulierter Download
// wird erkannt und als unbrauchbar gemeldet; mit --behalten bleibt die Datei liegen.
func TestUSBLinuxUbuntuDirectAndTamper(t *testing.T) {
	iso := bootImage(t, 72<<20, "EFI/BOOT/BOOTX64.EFI", "EFI/BOOT/grubx64.efi")
	copy(iso[0x8001:], "CD001")
	sums := func(h string) []byte {
		return []byte("1111111111111111111111111111111111111111111111111111111111111111 *ubuntu-26.04-desktop-amd64.iso\n" + h + " *ubuntu-26.04.1-desktop-amd64.iso\n")
	}
	files := map[string][]byte{
		"releases.ubuntu.com/":                                       []byte(`<a href="24.04/">24.04/</a><a href="26.04/">26.04/</a><a href="26.10/">26.10/</a>`),
		"releases.ubuntu.com/26.04/SHA256SUMS":                       sums(hexSum(iso)),
		"releases.ubuntu.com/26.04/ubuntu-26.04.1-desktop-amd64.iso": iso,
	}
	distroServer(t, files)
	stick := oldStick(t, 96<<20)
	out := mustOK(t, "usb", "linux", "ubuntu", stick, "--direkt")
	for _, w := range []string{"ISO-Hybrid", "UEFI-Start: EFI/BOOT/BOOTX64.EFI vorhanden", "BIOS/CSM-Start", "Startfähigkeit geprüft"} {
		if !strings.Contains(out, w) {
			t.Fatalf("%q fehlt:\n%s", w, out)
		}
	}
	if !strings.Contains(out, "Download stimmt mit der offiziellen Prüfsumme überein") {
		t.Fatalf("Bestätigung der Download-Prüfsumme fehlt:\n%s", out)
	}
	if !strings.Contains(out, "Ubuntu Desktop (LTS) 26.04.1") || !strings.Contains(out, "Verifikation erfolgreich") || strings.Contains(out, "geladen und geprüft") {
		t.Fatalf("direkt:\n%s", out)
	}
	checkStick(t, stick, iso)
	// Manipuliert: Prüfsumme passt nicht → Fehler, auch im Direktmodus.
	files["releases.ubuntu.com/26.04/SHA256SUMS"] = sums(strings.Repeat("e", 64))
	if code, out := runFpt(t, "usb", "linux", "ubuntu", oldStick(t, 96<<20), "--direkt"); code == 0 || !strings.Contains(out, "NICHT brauchbar") {
		t.Fatalf("Manipulation im Direktmodus (Exit %d):\n%s", code, out)
	}
	if code, out := runFpt(t, "usb", "linux", "ubuntu", oldStick(t, 96<<20)); code == 0 || !strings.Contains(out, "Prüfsumme") {
		t.Fatalf("Manipulation mit Zwischendatei (Exit %d):\n%s", code, out)
	}
	files["releases.ubuntu.com/26.04/SHA256SUMS"] = sums(hexSum(iso))
	out = mustOK(t, "usb", "linux", "ubuntu", oldStick(t, 96<<20), "--behalten")
	if !strings.Contains(out, "Abbild behalten") {
		t.Fatalf("--behalten:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(linuxCacheDir(), "ubuntu-26.04.1-desktop-amd64.iso")); err != nil {
		t.Fatal("behaltene Datei fehlt")
	}
	// laden: nur herunterladen (vorhandene Datei wird erkannt)
	if out := mustOK(t, "usb", "linux", "laden", "ubuntu"); !strings.Contains(out, "schon vorhanden") {
		t.Fatalf("laden:\n%s", out)
	}
}

// Alpine für den Raspberry Pi kommt als tar.gz: FAT32-Stick mit den Dateien.
func TestUSBLinuxArchiveToFAT32(t *testing.T) {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	tw := tar.NewWriter(zw)
	content := map[string]string{"./config.txt": "kernel=boot/vmlinuz-rpi\n", "./start4.elf": "fw", "./boot/vmlinuz-rpi": strings.Repeat("K", 300000), "./apks/aarch64/APKINDEX.tar.gz": "idx"}
	tw.WriteHeader(&tar.Header{Name: "./boot/", Typeflag: tar.TypeDir, Mode: 0o755})
	for n, c := range content {
		tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(c))})
		tw.Write([]byte(c))
	}
	tw.WriteHeader(&tar.Header{Name: "./boot/link", Typeflag: tar.TypeSymlink, Linkname: "vmlinuz-rpi"})
	tw.Close()
	zw.Close()
	arc := b.Bytes()
	yaml := fmt.Sprintf("---\n-\n  flavor: alpine-rpi\n  version: 3.23.1\n  file: alpine-rpi-3.23.1-aarch64.tar.gz\n  sha256: %s\n", hexSum(arc))
	distroServer(t, map[string][]byte{
		"dl-cdn.alpinelinux.org/alpine/latest-stable/releases/aarch64/latest-releases.yaml":             []byte(yaml),
		"dl-cdn.alpinelinux.org/alpine/latest-stable/releases/aarch64/alpine-rpi-3.23.1-aarch64.tar.gz": arc,
	})
	stick := oldStick(t, 80<<20)
	out := mustOK(t, "usb", "linux", "alpine-rpi", stick)
	if !strings.Contains(out, "mit 4 Dateien") || !strings.Contains(out, "1 Einträge") || !strings.Contains(out, "Startfähigkeit geprüft") {
		t.Fatalf("alpine-rpi:\n%s", out)
	}
	got, _ := os.ReadFile(stick)
	if got[446+4] != 0x0C || got[510] != 0x55 {
		t.Fatalf("keine MBR-Partition Typ FAT32 (0x0C): %x", got[446+4])
	}
	if !allZero(got[len(got)-1<<20:]) {
		t.Fatal("Stick-Ende nicht bereinigt")
	}
	f, err := os.Open(stick)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	off := int64(uint32(got[446+8])|uint32(got[446+9])<<8|uint32(got[446+10])<<16|uint32(got[446+11])<<24) * 512
	fat, err := fsx.OpenFAT(f, off)
	if err != nil {
		t.Fatal(err)
	}
	list, err := fat.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int64{}
	for _, e := range list {
		found[strings.TrimPrefix(e.Path, "/")] = e.Size
	}
	if found["config.txt"] != int64(len(content["./config.txt"])) || found["boot/vmlinuz-rpi"] != 300000 || found["apks/aarch64/APKINDEX.tar.gz"] != 3 {
		t.Fatalf("Dateien auf dem Stick: %v", found)
	}
}

// Eigene Datei (.img.zst) und eigene URL (nur mit --sha256); Stick danach wieder normal machen.
func TestUSBLinuxLocalFileURLAndReset(t *testing.T) {
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("zstd nicht installiert")
	}
	img := diskImage(4 << 20)
	dir := t.TempDir()
	raw := filepath.Join(dir, "eigen.img")
	os.WriteFile(raw, img, 0o644)
	if out, err := exec.Command("zstd", "-q", "-f", raw, "-o", raw+".zst").CombinedOutput(); err != nil {
		t.Fatalf("zstd: %v %s", err, out)
	}
	stick := oldStick(t, 96<<20)
	out := mustOK(t, "usb", "linux", raw+".zst", stick)
	if !strings.Contains(out, "zst-komprimiert") || !strings.Contains(out, "Verifikation erfolgreich") {
		t.Fatalf("eigene Datei:\n%s", out)
	}
	checkStick(t, stick, img)

	comp, _ := os.ReadFile(raw + ".zst")
	distroServer(t, map[string][]byte{"example.org/x.img.zst": comp})
	if code, out := runFpt(t, "usb", "linux", "https://example.org/x.img.zst", oldStick(t, 96<<20)); code == 0 || !strings.Contains(out, "--sha256") {
		t.Fatalf("URL ohne Prüfsumme angenommen (Exit %d):\n%s", code, out)
	}
	stick2 := oldStick(t, 96<<20)
	mustOK(t, "usb", "linux", "https://example.org/x.img.zst", stick2, "--sha256", hexSum(comp))
	checkStick(t, stick2, img)

	// reset: wieder normaler Datenstick (FAT32 über den ganzen Stick, alte Kennungen weg)
	big := oldStick(t, 96<<20)
	copy(readAll(t, big)[0x8001:], "CD001")
	out = mustOK(t, "usb", "reset", big)
	if !strings.Contains(out, "normaler Datenstick") {
		t.Fatalf("reset:\n%s", out)
	}
	got := readAll(t, big)
	if got[446+4] != 0x0C || bytes.Contains(got[:8<<20], []byte("CD001")) || !allZero(got[len(got)-1<<20:]) {
		t.Fatal("reset: Partitionstabelle/Bereinigung falsch")
	}
	off := int64(uint32(got[446+8])|uint32(got[446+9])<<8|uint32(got[446+10])<<16|uint32(got[446+11])<<24) * 512
	if inf := fsx.ParseBoot(got[off : off+512]); inf == nil || inf.Type != "FAT32" {
		t.Fatal("reset: kein FAT32")
	}
}

// Liste: alle Architekturen, Filter per --arch.
func TestUSBLinuxList(t *testing.T) {
	out := mustOK(t, "usb", "linux", "liste")
	for _, w := range []string{"ubuntu", "raspios-lite", "raspios-lite:armhf", "ubuntu:arm64", "fedora:arm64", "alpine-rpi", "ARM 32 Bit"} {
		if !strings.Contains(out, w) {
			t.Fatalf("%q fehlt in der Liste:\n%s", w, out)
		}
	}
	out = mustOK(t, "usb", "linux", "liste", "--arch", "aarch64")
	if strings.Contains(out, "Linux Mint") || !strings.Contains(out, "Raspberry Pi OS") {
		t.Fatalf("--arch arm64:\n%s", out)
	}
}

func readAll(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Ein halber Download darf nie als fertiger Stick gelten.
func TestUSBLinuxTruncated(t *testing.T) {
	raw := filepath.Join(t.TempDir(), "x.img")
	os.WriteFile(raw, diskImage(6<<20), 0o600)
	for ext, tool := range map[string]string{"gz": "gzip", "bz2": "bzip2", "xz": "xz", "zst": "zstd"} {
		out, err := exec.Command(tool, "-c", raw).Output()
		if err != nil {
			t.Logf("%s: %v", tool, err)
			continue
		}
		half := raw + "." + ext
		os.WriteFile(half, out[:len(out)/2], 0o600)
		if code, msg := runFpt(t, "usb", "linux", half, oldStick(t, 16<<20)); code == 0 {
			t.Errorf("%s: halbe Datei als Erfolg gemeldet:\n%s", ext, msg)
		} else {
			t.Logf("%s: %s", ext, lastLine(msg))
		}
	}
}

func TestUSBLinuxStop(t *testing.T) {
	raw := filepath.Join(t.TempDir(), "x.img")
	os.WriteFile(raw, diskImage(6<<20), 0o600)
	d, err := disk.Open(oldStick(t, 96<<20), disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	atomic.StoreInt32(&Stop, 1)
	defer atomic.StoreInt32(&Stop, 0)
	f, err := os.Open(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	j := &linuxJob{local: raw}
	if err := j.writeImage(f, d, false); err == nil || !strings.Contains(err.Error(), "abgebrochen") {
		t.Errorf("Abbild: %v", err)
	}
	if err := j.writeFiles(f, d); err == nil || !strings.Contains(err.Error(), "abgebrochen") {
		t.Errorf("Dateien: %v", err)
	}
}
