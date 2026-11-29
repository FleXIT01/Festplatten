package fleet

import (
	"bytes"
	"encoding/binary"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// tftpGet ist ein minimaler TFTP-Client für den Test.
func tftpGet(t *testing.T, srv net.Addr, name string, opts ...string) ([]byte, uint16, string) {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req := append([]byte{0, tftpRRQ}, name+"\x00octet\x00"+strings.Join(opts, "\x00")...)
	if len(opts) > 0 {
		req = append(req, 0)
	}
	if _, err := c.WriteTo(req, srv); err != nil {
		t.Fatal(err)
	}
	blk := 512
	var out []byte
	buf := make([]byte, 70000)
	var peer net.Addr
	for {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			t.Fatalf("keine Antwort: %v", err)
		}
		peer = from
		ack := []byte{0, tftpACK, 0, 0}
		switch binary.BigEndian.Uint16(buf) {
		case tftpERROR:
			return nil, binary.BigEndian.Uint16(buf[2:]), string(bytes.TrimRight(buf[4:n], "\x00"))
		case tftpOACK:
			f := strings.Split(string(buf[2:n]), "\x00")
			for i := 0; i+1 < len(f); i += 2 {
				if f[i] == "blksize" {
					blk, _ = strconv.Atoi(f[i+1])
				}
				if f[i] == "tsize" && f[i+1] == "0" {
					t.Error("tsize nicht gesetzt")
				}
			}
		case tftpDATA:
			copy(ack[2:], buf[2:4])
			out = append(out, buf[4:n]...)
			if n-4 < blk {
				_, _ = c.WriteTo(ack, peer)
				return out, 0, ""
			}
		}
		_, _ = c.WriteTo(ack, peer)
	}
}

func TestTFTP(t *testing.T) {
	big := bytes.Repeat([]byte("fpt-Netzwerkstart "), 20000) // 360 KB, mehrere Blöcke
	files := map[string][]byte{"bootx64.efi": big, "grub/grub.cfg": []byte("set timeout=5\n"), "leer": {}}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		_ = ServeTFTP(pc, func(n string) ([]byte, bool) { b, ok := files[n]; return b, ok }, nil)
	}()
	a := pc.LocalAddr()
	if b, _, _ := tftpGet(t, a, "bootx64.efi", "blksize", "1468", "tsize", "0"); !bytes.Equal(b, big) {
		t.Fatalf("Inhalt falsch (%d statt %d Bytes)", len(b), len(big))
	}
	if b, _, _ := tftpGet(t, a, "/bootx64.efi"); !bytes.Equal(b, big) { // ohne Optionen: 512er-Blöcke
		t.Fatal("ohne Optionen falsch")
	}
	if b, _, _ := tftpGet(t, a, "/grub/../grub/grub.cfg"); string(b) != "set timeout=5\n" {
		t.Fatalf("grub.cfg: %q", b)
	}
	if b, code, _ := tftpGet(t, a, "leer"); code != 0 || len(b) != 0 {
		t.Fatal("leere Datei")
	}
	if _, code, _ := tftpGet(t, a, "bootx64.efi.0"); code != 0 {
		t.Fatal(".0-Anhang von dnsmasq nicht toleriert")
	}
	if _, code, _ := tftpGet(t, a, "../../etc/passwd"); code != 1 {
		t.Fatalf("Pfad außerhalb: Fehlercode %d", code)
	}
	// Schreiben wird abgelehnt
	c, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer c.Close()
	_, _ = c.WriteTo(append([]byte{0, tftpWRQ}, "x\x00octet\x00"...), a)
	buf := make([]byte, 100)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, _, err := c.ReadFrom(buf); err != nil || binary.BigEndian.Uint16(buf) != tftpERROR || n < 4 || binary.BigEndian.Uint16(buf[2:]) != 2 {
		t.Fatal("WRQ nicht abgelehnt")
	}
}

func TestGrubConfigAndBootFile(t *testing.T) {
	s := &Server{}
	s.SetBootFiles([]byte("K"), []byte("I"))
	s.SetNetBoot(map[string][]byte{"bootx64.efi": []byte("S"), "grubx64.efi": []byte("G")},
		"quiet fpt.auto=wipe fpt.report=fpts://10.0.0.1:8443/abc?fp=12 fpt.operator=O'Neil")
	cfg := string(func() []byte { b, _ := s.BootFile("/grub/grub.cfg"); return b }())
	for _, want := range []string{"linux /vmlinuz 'quiet' 'fpt.auto=wipe' 'fpt.report=fpts://10.0.0.1:8443/abc?fp=12' 'fpt.operator=ONeil'", "initrd /initrd.img"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("grub.cfg ohne %q:\n%s", want, cfg)
		}
	}
	if !s.HasNetBoot() {
		t.Error("HasNetBoot")
	}
	for n, want := range map[string]string{"vmlinuz": "K", "/initrd.img": "I", "BOOTX64.EFI": "S", "efi/grubx64.efi": "G"} {
		if b, ok := s.BootFile(n); !ok || string(b) != want {
			t.Errorf("%s: %q", n, b)
		}
	}
	if _, ok := s.BootFile("mmx64.efi"); ok {
		t.Error("fehlende Datei geliefert")
	}
}
