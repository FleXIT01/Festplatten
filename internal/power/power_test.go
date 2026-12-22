package power

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeSys(t *testing.T) string {
	root := t.TempDir()
	dev := filepath.Join(root, "devices/pci0000:00/0000:00:14.0/usb1/1-1/1-1.3/1-1.3:1.0/host6/target6:0:0/6:0:0:0/block/sdz")
	os.MkdirAll(dev, 0o755)
	os.MkdirAll(filepath.Join(root, "block"), 0o755)
	os.Symlink(dev, filepath.Join(root, "block/sdz"))
	port := filepath.Join(root, "bus/usb/devices/1-1/1-1:1.0/1-1-port3")
	os.MkdirAll(port, 0o755)
	os.WriteFile(filepath.Join(port, "disable"), []byte("0"), 0o644)
	SysRoot = root
	t.Cleanup(func() { SysRoot = "/sys" })
	return port
}

func TestAutoFindsHubPort(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("nur Linux")
	}
	port := fakeSys(t)
	c, err := New("auto", "/dev/sdz", 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if c.hubPort != port {
		t.Fatalf("Port %s statt %s", c.hubPort, port)
	}
	if err := c.Cycle(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(port, "disable")); string(b) != "0" {
		t.Fatalf("Port nach dem Zyklus nicht wieder eingeschaltet: %q", b)
	}
	if _, err := New("usb-port:1-1:3", "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := New("usb-port:1-1:9", "", 0); err == nil {
		t.Fatal("nicht vorhandener Port akzeptiert")
	}
}

func TestCommand(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log mit Leerzeichen")
	spec := "cmd:echo {state} >> '" + log + "'"
	if runtime.GOOS == "windows" { // cmd.exe: Anführungszeichen; „echo off“ schriebe nichts, „echo(off“ schon
		spec = `cmd:echo({state}>> "` + log + `"`
	}
	c, err := New(spec, "", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Cycle(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); strings.Join(strings.Fields(string(b)), " ") != "off on" {
		t.Fatalf("Ablauf %q", b)
	}
	if _, err := New("quatsch", "", 0); err == nil {
		t.Fatal("unbekannte Angabe akzeptiert")
	}
}
