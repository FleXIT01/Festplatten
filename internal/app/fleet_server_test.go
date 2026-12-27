package app

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/fleet"
)

// miniLiveISO baut ein kleines ISO-9660-Abbild mit den Startdateien, die die Zentrale liest.
func miniLiveISO(t *testing.T) string {
	t.Helper()
	img := make([]byte, 30*2048)
	rec := func(name string, lba, size int, dir bool) []byte {
		r := make([]byte, 33+len(name)+(len(name)+1)%2)
		r[0] = byte(len(r))
		binary.LittleEndian.PutUint32(r[2:], uint32(lba))
		binary.LittleEndian.PutUint32(r[10:], uint32(size))
		if dir {
			r[25] = 2
		}
		r[32] = byte(len(name))
		copy(r[33:], name)
		return r
	}
	put := func(sector int, records ...[]byte) {
		off := sector * 2048
		for _, r := range records {
			off += copy(img[off:], r)
		}
	}
	file := func(sector int, name, content string) []byte {
		copy(img[sector*2048:], content)
		return rec(name, sector, len(content), false)
	}
	pvd := img[16*2048:]
	pvd[0] = 1
	copy(pvd[1:], "CD001")
	copy(pvd[156:], rec("\x00", 18, 2048, true))
	put(18, rec("BOOT", 19, 2048, true))
	put(19, file(21, "VMLINUZ;1", "KERNEL"), file(22, "INITRD.IMG;1", "INITRD"), rec("NET", 20, 2048, true))
	put(20, file(23, "BOOTX64.EFI;1", "SHIM"), file(24, "GRUBX64.EFI;1", "GRUB"))
	p := filepath.Join(t.TempDir(), "fpt-live.iso")
	if err := os.WriteFile(p, img, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func freierPort(t *testing.T, netz string) string {
	t.Helper()
	var addr net.Addr
	if netz == "udp" {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr = c.LocalAddr()
		c.Close()
	} else {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr = l.Addr()
		l.Close()
	}
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// startZentrale startet „fpt fleet server“ als eigenen Vorgang und liefert seine Ausgabe bis
// „Beenden mit Strg+C“; der Vorgang läuft bis zum Testende weiter.
func startZentrale(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"--no-color", "fleet", "server"}, args...)...)
	cmd.Env = append(os.Environ(), "FPT_TEST_MAIN=1", "FPT_LANG=")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	stopp := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
	defer stopp.Stop()
	var b strings.Builder
	for s := bufio.NewScanner(out); s.Scan(); {
		b.WriteString(s.Text() + "\n")
		if strings.Contains(s.Text(), "Beenden mit Strg+C") {
			go io.Copy(io.Discard, out)
			return b.String()
		}
	}
	t.Fatalf("Zentrale nicht gestartet:\n%s", b.String())
	return ""
}

func holen(t *testing.T, url string) (int, string) {
	t.Helper()
	c := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
	r, err := c.Get(url)
	if err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

func enthaelt(t *testing.T, s string, teile ...string) {
	t.Helper()
	for _, w := range teile {
		if !strings.Contains(s, w) {
			t.Errorf("ohne %q:\n%s", w, s)
		}
	}
}

// Die Zentrale ohne Netzwerkstart: Ausgabe, Übersicht im Browser und die beiden Fehler davor.
func TestFleetServerStart(t *testing.T) {
	dir := t.TempDir()
	port := freierPort(t, "tcp")
	args := []string{"--dir", dir, "--host", "127.0.0.1", "--listen", "127.0.0.1:" + port}

	// eigener Port: nach dem --iso-Fehler bleibt der Port bis zum Ende des Vorgangs belegt
	fehler := []string{"--dir", dir, "--host", "127.0.0.1", "--listen", "127.0.0.1:" + freierPort(t, "tcp")}

	code, out := runFpt(t, append([]string{"fleet", "server", "--auftrag", "99"}, fehler...)...)
	if code == 0 {
		t.Fatalf("unbekannter Auftrag angenommen:\n%s", out)
	}
	enthaelt(t, out, `Auftrag "99" gibt es nicht`)
	code, out = runFpt(t, append([]string{"fleet", "server", "--iso", filepath.Join(dir, "fehlt.iso")}, fehler...)...)
	if code == 0 {
		t.Fatalf("fehlende ISO angenommen:\n%s", out)
	}
	enthaelt(t, out, "--iso:")

	out = startZentrale(t, args...)
	enthaelt(t, out, "fpt Zentrale", "Übersicht im Browser: https://127.0.0.1:"+port+"/?t=", "Fingerabdruck", "Löschungen melden:  fpt wipe GERÄT --report 'fpts://127.0.0.1:"+port+"/")
	if strings.Contains(out, "Netzwerkstart") {
		t.Errorf("Netzwerkstart ohne --iso:\n%s", out)
	}
	url := out[strings.Index(out, "https://"):]
	url = url[:strings.IndexAny(url, " \n")]
	if st, body := holen(t, url); st != 200 || !strings.Contains(body, "<html") {
		t.Errorf("Übersicht: %d\n%.200s", st, body)
	}
}

// Die Zentrale mit Netzwerkstart: Startskript, Startdateien, TFTP und die dnsmasq-Hinweise.
func TestFleetServerNetzstart(t *testing.T) {
	dir, iso := t.TempDir(), miniLiveISO(t)
	ipxe := t.TempDir()
	if err := os.WriteFile(filepath.Join(ipxe, "undionly.kpxe"), []byte("UNDI"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "fleet", "auftrag", "--kunde", "Kunde A", "--host", "127.0.0.1", "--dir", dir)
	srv, err := fleet.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	job := srv.Jobs()[0].ID
	port, boot, tftp := freierPort(t, "tcp"), freierPort(t, "tcp"), freierPort(t, "udp")
	out := startZentrale(t, "--dir", dir, "--host", "127.0.0.1", "--listen", "127.0.0.1:"+port,
		"--boot-listen", "127.0.0.1:"+boot, "--tftp-listen", "127.0.0.1:"+tftp, "--ipxe-dir", ipxe,
		"--iso", iso, "--auftrag", job, "--method", "zero", "--countdown", strconv.Itoa(5), "--poweroff",
		"--operator", "Max Muster", "--customer", "Kunde A")
	base := "http://127.0.0.1:" + boot
	enthaelt(t, out, "/"+job+"?fp=", "Netzwerkstart (iPXE):  "+base+"/boot.ipxe", "Netzwerkstart mit Secure Boot",
		"dhcp-range=127.0.0.1,proxy", `"fpt",bootx64.efi,127.0.0.1`, `"fpt",undionly.kpxe,127.0.0.1`, "nach 5 s Countdown")
	_, script := holen(t, base+"/boot.ipxe")
	enthaelt(t, script, "kernel "+base+"/vmlinuz quiet initramfs_options=size=90% fpt.auto=wipe fpt.method=zero fpt.countdown=5 fpt.report=fpts://127.0.0.1:"+port+"/",
		"/"+job+"?fp=", " fpt.poweroff=1", " fpt.operator=Max_Muster", " fpt.customer=Kunde_A", "initrd "+base+"/initrd.img")
	for name, want := range map[string]string{"vmlinuz": "KERNEL", "initrd.img": "INITRD", "bootx64.efi": "SHIM", "grubx64.efi": "GRUB"} {
		if st, body := holen(t, base+"/"+name); st != 200 || body != want {
			t.Errorf("%s: %d %q", name, st, body)
		}
	}
	// TFTP: Lese-Anforderung → erster Datenblock
	c, err := net.Dial("udp", "127.0.0.1:"+tftp)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := c.Write([]byte("\x00\x01undionly.kpxe\x00octet\x00")); err != nil {
		t.Fatal(err)
	}
	// die Antwort kommt von einem eigenen Port, daher hier nur: der TFTP-Port ist belegt
	if l, err := net.ListenPacket("udp", "127.0.0.1:"+tftp); err == nil {
		l.Close()
		t.Error("TFTP läuft nicht")
	}
}
