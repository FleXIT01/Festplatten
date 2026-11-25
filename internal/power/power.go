// Package power schaltet hängende Laufwerke aus und wieder ein (Stromzyklus), damit
// eine Rettung ohne Eingreifen weiterlaufen kann:
//
//	auto                  Linux: USB-Port des Laufwerks am Hub abschalten (Hub mit Port-Schaltung nötig)
//	usb-port:HUB:PORT     Linux: bestimmter Hub-Port, z. B. usb-port:1-1:3
//	scsi-reattach         Linux: Laufwerk abmelden und Bus neu absuchen (ohne Stromunterbrechung)
//	cmd:BEFEHL            beliebiger Befehl, {state} wird durch off bzw. on ersetzt
//	                      (Relais, smarte Steckdose …), z. B. cmd:curl -s http://steckdose/cm?cmnd=Power%20{state}
package power

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// SysRoot ist die Wurzel des sysfs (für Tests austauschbar).
var SysRoot = "/sys"

// Cycler schaltet ein Laufwerk aus und wieder ein.
type Cycler struct {
	Spec    string
	OffTime time.Duration
	devPath string // z. B. /dev/sdb – für auto/scsi-reattach
	hubPort string // sysfs-Ordner des Hub-Ports (…/1-1-port3)
	cmd     string
}

// New wertet die Angabe aus; devPath ist das zu rettende Laufwerk.
func New(spec, devPath string, off time.Duration) (*Cycler, error) {
	if off <= 0 {
		off = 5 * time.Second
	}
	c := &Cycler{Spec: spec, OffTime: off, devPath: devPath}
	switch {
	case strings.HasPrefix(spec, "cmd:"):
		c.cmd = strings.TrimSpace(strings.TrimPrefix(spec, "cmd:"))
		if c.cmd == "" {
			return nil, errors.New("cmd: Befehl fehlt")
		}
	case spec == "auto":
		if runtime.GOOS != "linux" {
			return nil, errors.New("„auto“ gibt es nur unter Linux – sonst cmd:BEFEHL für ein Relais/eine smarte Steckdose verwenden")
		}
		p, err := usbPortOf(devPath)
		if err != nil {
			return nil, err
		}
		c.hubPort = p
	case strings.HasPrefix(spec, "usb-port:"):
		if runtime.GOOS != "linux" {
			return nil, errors.New("usb-port gibt es nur unter Linux")
		}
		f := strings.Split(strings.TrimPrefix(spec, "usb-port:"), ":")
		if len(f) != 2 {
			return nil, errors.New("Format: usb-port:HUB:PORT, z. B. usb-port:1-1:3")
		}
		p, err := findPortDir(f[0], f[1])
		if err != nil {
			return nil, err
		}
		c.hubPort = p
	case spec == "scsi-reattach":
		if runtime.GOOS != "linux" {
			return nil, errors.New("scsi-reattach gibt es nur unter Linux")
		}
	default:
		return nil, fmt.Errorf("unbekannte Angabe %q (auto, usb-port:HUB:PORT, scsi-reattach, cmd:BEFEHL)", spec)
	}
	return c, nil
}

// Describe beschreibt das Verfahren.
func (c *Cycler) Describe() string {
	switch {
	case c.cmd != "":
		return "Befehl: " + c.cmd
	case c.hubPort != "":
		return "USB-Hub-Port " + filepath.Base(c.hubPort)
	default:
		return "SCSI abmelden und neu absuchen"
	}
}

// Cycle schaltet aus, wartet OffTime und schaltet wieder ein.
func (c *Cycler) Cycle() error {
	switch {
	case c.cmd != "":
		if err := runCmd(strings.ReplaceAll(c.cmd, "{state}", "off")); err != nil {
			return fmt.Errorf("Ausschalten: %v", err)
		}
		time.Sleep(c.OffTime)
		if err := runCmd(strings.ReplaceAll(c.cmd, "{state}", "on")); err != nil {
			return fmt.Errorf("Einschalten: %v", err)
		}
	case c.hubPort != "":
		f := filepath.Join(c.hubPort, "disable")
		if err := os.WriteFile(f, []byte("1"), 0); err != nil {
			return fmt.Errorf("USB-Port abschalten (%s): %v – unterstützt der Hub Port-Schaltung?", f, err)
		}
		time.Sleep(c.OffTime)
		if err := os.WriteFile(f, []byte("0"), 0); err != nil {
			return fmt.Errorf("USB-Port einschalten: %v", err)
		}
	default:
		name := filepath.Base(c.devPath)
		_ = os.WriteFile(filepath.Join(SysRoot, "block", name, "device", "delete"), []byte("1"), 0)
		time.Sleep(c.OffTime)
		hosts, _ := filepath.Glob(filepath.Join(SysRoot, "class", "scsi_host", "host*", "scan"))
		for _, h := range hosts {
			_ = os.WriteFile(h, []byte("- - -"), 0)
		}
	}
	return nil
}

func runCmd(s string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", s)
	} else {
		cmd = exec.Command("sh", "-c", s)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// usbPortOf findet den Hub-Port, an dem ein Block-Gerät hängt (über sysfs).
func usbPortOf(devPath string) (string, error) {
	name := filepath.Base(devPath)
	real, err := filepath.EvalSymlinks(filepath.Join(SysRoot, "block", name))
	if err != nil {
		return "", fmt.Errorf("%s nicht im sysfs gefunden: %v", name, err)
	}
	// …/usb1/1-1/1-1.3/1-1.3:1.0/host6/… → USB-Gerät „1-1.3“ = Hub „1-1“, Port 3
	parts := strings.Split(real, string(filepath.Separator))
	dev := ""
	for _, p := range parts {
		if isUSBDev(p) {
			dev = p // tiefstes USB-Gerät (vor der Schnittstelle „:1.0“)
		}
	}
	if dev == "" {
		return "", fmt.Errorf("%s hängt nicht an USB – für SATA scsi-reattach oder cmd: (Relais) verwenden", name)
	}
	hub, port := splitUSB(dev)
	if hub == "" {
		return "", fmt.Errorf("USB-Gerät %s hängt direkt am Root-Hub ohne schaltbaren Port", dev)
	}
	return findPortDir(hub, port)
}

// isUSBDev: „1-1“, „2-1.4.2“ (keine Schnittstelle mit „:“, kein „usbN“).
func isUSBDev(s string) bool {
	if s == "" || strings.Contains(s, ":") || !strings.Contains(s, "-") {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// splitUSB: „1-1.3“ → Hub „1-1“, Port „3“; „1-4“ → Hub „usb1“ (Root-Hub), Port „4“.
func splitUSB(dev string) (string, string) {
	if i := strings.LastIndex(dev, "."); i > 0 {
		return dev[:i], dev[i+1:]
	}
	if i := strings.Index(dev, "-"); i > 0 {
		return "usb" + dev[:i], dev[i+1:]
	}
	return "", ""
}

func findPortDir(hub, port string) (string, error) {
	pat := filepath.Join(SysRoot, "bus", "usb", "devices", hub, hub+":1.0", "*-port"+port)
	if strings.HasPrefix(hub, "usb") {
		pat = filepath.Join(SysRoot, "bus", "usb", "devices", hub, strings.TrimPrefix(hub, "usb")+"-0:1.0", "usb*-port"+port)
	}
	m, _ := filepath.Glob(pat)
	if len(m) == 0 {
		return "", fmt.Errorf("Hub-Port %s:%s nicht gefunden (%s)", hub, port, pat)
	}
	if _, err := os.Stat(filepath.Join(m[0], "disable")); err != nil {
		return "", fmt.Errorf("Port %s kann nicht geschaltet werden (Kernel zu alt oder Hub ohne Port-Schaltung)", m[0])
	}
	return m[0], nil
}
