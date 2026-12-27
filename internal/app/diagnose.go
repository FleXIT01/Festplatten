package app

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Diagnose für Fehlermeldungen: alles, was man braucht, um „geht nicht“ aus der Ferne zu verstehen –
// Netzwerk samt Treibern, eingebaute Hardware mit Kennungen, Kernel-Meldungen, Laufwerke, Boot-Modus.
// Bewusst ohne Kennwörter, Schlüssel und Dateiinhalte; Werte von Optionen, die nach Geheimnis
// aussehen, werden nur mit ihrer Länge vermerkt. Es ist eine normale ZIP-Datei mit Textdateien.

// diagName: Dateiname mit Rechnername und Zeit, damit mehrere Diagnosen nicht kollidieren.
func diagName(now time.Time) string {
	h, _ := os.Hostname()
	h = regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(h, "_")
	if h == "" {
		h = "rechner"
	}
	return "fpt-diagnose-" + h + "-" + now.Format("20060102-150405") + ".zip"
}

// writeDiagnosis schreibt das Diagnose-Paket als ZIP.
func writeDiagnosis(w io.Writer) error {
	zw := zip.NewWriter(w)
	now := time.Now()
	add := func(name, content string) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, content)
		return err
	}
	files := []struct {
		name string
		fn   func() string
	}{
		{"zusammenfassung.txt", diagSummary},
		{"system.txt", diagSystem},
		{"netzwerk.txt", diagNetwork},
		{"laufwerke.txt", diagDisks},
		{"umgebung.txt", diagEnv},
	}
	if runtime.GOOS == "linux" {
		files = append(files, struct {
			name string
			fn   func() string
		}{"hardware.txt", diagHardware}, struct {
			name string
			fn   func() string
		}{"kernel.txt", diagKernel})
	}
	for _, f := range files {
		if err := add(f.name, f.fn()); err != nil {
			return err
		}
	}
	return zw.Close()
}

// diagSummary: das Wichtigste in ganzen Sätzen – das liest man zuerst.
func diagSummary() string {
	var b strings.Builder
	host, _ := os.Hostname()
	fmt.Fprintf(&b, "fpt-Diagnose – %s\n\n", time.Now().Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(&b, "fpt-Version:    %s\n", fpt.Version)
	fmt.Fprintf(&b, "Rechner:        %s\n", host)
	fmt.Fprintf(&b, "System:         %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if runningLive() {
		fmt.Fprintf(&b, "Umgebung:       fpt-Live-System\n")
	}
	fmt.Fprintf(&b, "Administrator:  %v\n", isAdmin())
	if runtime.GOOS == "linux" {
		mode, sb := bootMode()
		fmt.Fprintf(&b, "Boot-Modus:     %s\nSecure Boot:    %s\n", mode, sb)
	}
	b.WriteString("\nNetzwerk:\n")
	b.WriteString(netSummary())
	if ds, err := disk.List(); err == nil {
		fmt.Fprintf(&b, "\nLaufwerke:      %d erkannt (Einzelheiten: laufwerke.txt)\n", len(ds))
	} else {
		fmt.Fprintf(&b, "\nLaufwerke:      nicht lesbar (%v)\n", err)
	}
	b.WriteString("\nWeitere Dateien: system.txt, netzwerk.txt, laufwerke.txt, umgebung.txt" +
		map[bool]string{true: ", hardware.txt (Geräte mit Kennung und Treiber), kernel.txt (Kernel-Meldungen)", false: ""}[runtime.GOOS == "linux"] + "\n")
	return b.String()
}

// netSummary beschreibt jede Netzwerkkarte in einem Satz (wie „fpt netz“), Linux; sonst die Adressen.
func netSummary() string {
	var b strings.Builder
	if runtime.GOOS != "linux" {
		for _, l := range ifaceLines() {
			b.WriteString("  " + l + "\n")
		}
		return b.String()
	}
	ads, missing := netDiagnose()
	if len(ads) == 0 && len(missing) == 0 {
		b.WriteString("  Keine Netzwerkkarte erkannt.\n")
	}
	for _, a := range ads {
		label := a.Name + " (" + a.Kind
		if a.Driver != "" {
			label += ", Treiber " + a.Driver
		}
		label += ")"
		switch {
		case len(a.Addrs) > 0:
			fmt.Fprintf(&b, "  OK    %s: verbunden, Adresse %s\n", label, strings.Join(a.Addrs, ", "))
		case a.Kind == "WLAN":
			fmt.Fprintf(&b, "  --    %s: nicht mit einem WLAN verbunden\n", label)
		case a.Carrier == 0:
			fmt.Fprintf(&b, "  --    %s: kein Kabel bzw. keine Verbindung zum Router/Switch\n", label)
		case a.Carrier == 1:
			fmt.Fprintf(&b, "  --    %s: Kabel steckt, wartet auf eine Adresse vom Router (DHCP)\n", label)
		default:
			fmt.Fprintf(&b, "  --    %s: ausgeschaltet bzw. noch nicht bereit\n", label)
		}
	}
	for _, m := range missing {
		fmt.Fprintf(&b, "  FEHLT %s %s: kein passender Treiber\n", m.What, m.ID)
	}
	return b.String()
}

func diagSystem() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Festplatten-Toolkit (fpt)\nVersion: %s\nBetriebssystem: %s/%s\nGo: %s\nZeit: %s\n",
		fpt.Version, runtime.GOOS, runtime.GOARCH, runtime.Version(), time.Now().Format(time.RFC3339))
	if exe, err := os.Executable(); err == nil {
		fmt.Fprintf(&b, "Programm: %s\n", exe)
	}
	cfg := config.Load()
	fmt.Fprintf(&b, "\nEinstellungen (%s):\n", config.Path())
	for _, kv := range cfg.Masked() {
		fmt.Fprintf(&b, "  %-18s %s\n", kv[0]+":", kv[1])
	}
	return b.String()
}

// ifaceLines: Schnittstellen mit Zustand und IP-Adressen (alle Systeme). MAC-Adressen bleiben weg.
func ifaceLines() []string {
	var out []string
	ifs, err := net.Interfaces()
	if err != nil {
		return []string{"Schnittstellen nicht lesbar: " + err.Error()}
	}
	for _, i := range ifs {
		var addrs []string
		as, _ := i.Addrs()
		for _, a := range as {
			addrs = append(addrs, a.String())
		}
		out = append(out, fmt.Sprintf("%-16s %-40s %s", i.Name, i.Flags.String(), strings.Join(addrs, " ")))
	}
	return out
}

func diagNetwork() string {
	var b strings.Builder
	b.WriteString("Zusammenfassung:\n")
	b.WriteString(netSummary())
	b.WriteString("\nSchnittstellen:\n")
	for _, l := range ifaceLines() {
		b.WriteString("  " + l + "\n")
	}
	if runtime.GOOS == "linux" {
		if wl := wlanInterfaces(); len(wl) > 0 {
			fmt.Fprintf(&b, "\nWLAN-Schnittstellen: %s\n", strings.Join(wl, ", "))
		}
		if gw := defaultGateways(); len(gw) > 0 {
			fmt.Fprintf(&b, "\nStandard-Gateway: %s\n", strings.Join(gw, ", "))
		} else {
			b.WriteString("\nStandard-Gateway: keiner (kein Weg ins Internet)\n")
		}
		if rc, err := os.ReadFile("/etc/resolv.conf"); err == nil {
			var ns []string
			for _, l := range strings.Split(string(rc), "\n") {
				if f := strings.Fields(l); len(f) >= 2 && f[0] == "nameserver" {
					ns = append(ns, f[1])
				}
			}
			fmt.Fprintf(&b, "Namensserver: %s\n", strings.Join(ns, ", "))
		}
	}
	return b.String()
}

// defaultGateways liest die Standardwege aus /proc/net/route.
func defaultGateways() []string {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		x := strings.Fields(sc.Text())
		if len(x) < 3 || x[1] != "00000000" {
			continue
		}
		v, err := strconv.ParseUint(x[2], 16, 32)
		if err != nil {
			continue
		}
		out = append(out, fmt.Sprintf("%d.%d.%d.%d über %s", v&0xff, v>>8&0xff, v>>16&0xff, v>>24, x[0]))
	}
	return out
}

func diagDisks() string {
	var b strings.Builder
	ds, err := disk.List()
	if err != nil {
		return fmt.Sprintf("Laufwerke konnten nicht gelesen werden: %v\n", err)
	}
	for _, d := range ds {
		fmt.Fprintf(&b, "%s  %s  %s  %s  SN %s  %s", d.Path, ui.SI(d.Size), d.MediaType(), d.Model, d.Serial, d.Transport)
		if d.System {
			b.WriteString("  [System]")
		}
		if d.Removable {
			b.WriteString("  [Wechseldatenträger]")
		}
		b.WriteString("\n")
		for _, p := range d.Partitions {
			fmt.Fprintf(&b, "    %s  %s  %s\n", p.Path, ui.SI(p.Size), strings.Join(p.Mountpoints, " "))
		}
	}
	return b.String()
}

// secretName: Namen, deren Werte nur mit Länge erscheinen.
var secretName = regexp.MustCompile(`(?i)key|pass|token|secret|report|auth|pin`)

func diagEnv() string {
	var b strings.Builder
	var lines []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "FPT_") {
			continue
		}
		k, v, _ := strings.Cut(e, "=")
		if secretName.MatchString(k) {
			v = "(" + strconv.Itoa(len(v)) + " Zeichen, verborgen)"
		}
		lines = append(lines, k+"="+v)
	}
	sort.Strings(lines)
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// pciClasses: verständliche Namen für die wichtigsten Geräteklassen.
var pciClasses = map[string]string{"0100": "SCSI", "0101": "IDE", "0104": "RAID", "0106": "SATA", "0107": "SAS", "0108": "NVMe",
	"0200": "Ethernet", "0280": "WLAN", "0300": "Grafik", "0403": "Audio", "0c03": "USB", "0c80": "Thunderbolt", "0880": "System"}

// diagHardware listet PCI- und USB-Geräte mit Kennung und Treiber (aus /sys) – damit lässt sich
// ein fehlender Treiber gezielt nachrüsten.
func diagHardware() string {
	var b strings.Builder
	b.WriteString("PCI-Geräte (Steckplatz, Klasse, Kennung Hersteller:Gerät, Treiber):\n")
	devs, _ := os.ReadDir(filepath.Join(sysRoot, "bus/pci/devices"))
	for _, d := range devs {
		cls := strings.TrimPrefix(readSys("bus/pci/devices", d.Name(), "class"), "0x")
		v := strings.TrimPrefix(readSys("bus/pci/devices", d.Name(), "vendor"), "0x")
		p := strings.TrimPrefix(readSys("bus/pci/devices", d.Name(), "device"), "0x")
		name := ""
		if len(cls) >= 4 {
			name = pciClasses[cls[:4]]
		}
		drv := "KEIN TREIBER"
		if l, err := os.Readlink(filepath.Join(sysRoot, "bus/pci/devices", d.Name(), "driver")); err == nil {
			drv = filepath.Base(l)
		}
		vendor := netVendors[v]
		fmt.Fprintf(&b, "  %s  %-6s %-11s %s:%s  %-14s %s\n", d.Name(), cls, name, v, p, drv, vendor)
	}
	b.WriteString("\nUSB-Geräte (Anschluss, Kennung, Bezeichnung, Treiber der Schnittstellen):\n")
	usb, _ := os.ReadDir(filepath.Join(sysRoot, "bus/usb/devices"))
	for _, d := range usb {
		v := readSys("bus/usb/devices", d.Name(), "idVendor")
		if v == "" || strings.HasPrefix(d.Name(), "usb") {
			continue // Schnittstelle oder Root-Hub
		}
		p := readSys("bus/usb/devices", d.Name(), "idProduct")
		what := strings.TrimSpace(readSys("bus/usb/devices", d.Name(), "manufacturer") + " " + readSys("bus/usb/devices", d.Name(), "product"))
		var drivers []string
		for _, i := range usb {
			if !strings.HasPrefix(i.Name(), d.Name()+":") {
				continue
			}
			if l, err := os.Readlink(filepath.Join(sysRoot, "bus/usb/devices", i.Name(), "driver")); err == nil {
				drivers = append(drivers, filepath.Base(l))
			}
		}
		drv := strings.Join(drivers, ",")
		if drv == "" {
			drv = "KEIN TREIBER"
		}
		fmt.Fprintf(&b, "  %-10s %s:%s  %-14s %s\n", d.Name(), v, p, drv, what)
	}
	return b.String()
}

// cmdlineSecret: Kernel-Parameter, deren Werte nicht ins Paket gehören (z. B. Melde-Schlüssel der Zentrale).
var cmdlineSecret = regexp.MustCompile(`(?i)^[^=]*(key|pass|token|secret|report|auth)[^=]*=`)

// maskCmdline ersetzt Werte geheimer Parameter durch ihre Länge.
func maskCmdline(s string) string {
	f := strings.Fields(s)
	for i, x := range f {
		if loc := cmdlineSecret.FindStringIndex(x); loc != nil {
			f[i] = x[:loc[1]] + "(" + strconv.Itoa(len(x)-loc[1]) + " Zeichen, verborgen)"
		}
	}
	return strings.Join(f, " ")
}

// kernelLogInteresting: Zeilen, die bei Treiber- und Laufwerksproblemen weiterhelfen.
var kernelLogInteresting = regexp.MustCompile(`(?i)firmware|\bfail|\berror|timeout|\breset\b|not found|unable|denied|\bata[0-9]|nvme|\busb [0-9]|\b(eth|enp|enx|eno|wlan|wlp|wlx)[0-9a-z]*:|link (is )?(up|down)`)

func diagKernel() string {
	var b strings.Builder
	if v, err := os.ReadFile("/proc/version"); err == nil {
		b.WriteString("Kernel: " + strings.TrimSpace(string(v)) + "\n")
	}
	if c, err := os.ReadFile("/proc/cmdline"); err == nil {
		b.WriteString("Startparameter: " + maskCmdline(strings.TrimSpace(string(c))) + "\n")
	}
	if m, err := os.ReadFile("/proc/modules"); err == nil {
		var mods []string
		for _, l := range strings.Split(string(m), "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				mods = append(mods, f[0])
			}
		}
		sort.Strings(mods)
		fmt.Fprintf(&b, "\nGeladene Module (%d): %s\n", len(mods), strings.Join(mods, " "))
	}
	out, err := exec.Command("dmesg").Output()
	if err != nil || len(out) == 0 {
		fmt.Fprintf(&b, "\nKernel-Meldungen: nicht lesbar (%v)\n", err)
		return b.String()
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	var hits []string
	for _, l := range lines {
		if kernelLogInteresting.MatchString(l) {
			hits = append(hits, l)
		}
	}
	if len(hits) > 600 {
		hits = hits[len(hits)-600:]
	}
	fmt.Fprintf(&b, "\nAuffällige Kernel-Meldungen (%d):\n%s\n", len(hits), strings.Join(hits, "\n"))
	tail := lines
	if len(tail) > 400 {
		tail = tail[len(tail)-400:]
	}
	fmt.Fprintf(&b, "\nLetzte Kernel-Meldungen (%d):\n%s\n", len(tail), strings.Join(tail, "\n"))
	return b.String()
}

// saveDiagnosis legt das Paket ab: Datei, vorhandener Ordner (Name automatisch) oder – Linux und
// Live-System – ein USB-Stick, der dafür kurz eingehängt wird (wie beim Sichern der Zertifikate).
func saveDiagnosis(target string, force bool) (string, error) {
	name := diagName(time.Now())
	if target == "" {
		target = name
	}
	st, err := os.Stat(target)
	switch {
	case err == nil && st.IsDir():
		target = filepath.Join(target, name)
	case err == nil && st.Mode()&os.ModeDevice != 0:
		dir, done, err := mountForCerts(target, force)
		if err != nil {
			return "", err
		}
		p := filepath.Join(dir, name)
		werr := writeDiagnosisFile(p)
		if err := done(); err != nil && werr == nil {
			werr = fmt.Errorf("Aushängen: %v – Stick NICHT abziehen, sondern erneut versuchen", err)
		}
		if werr != nil {
			return "", werr
		}
		ui.OK("Stick ist ausgehängt und kann abgezogen werden.")
		return "USB-Stick: " + name, nil
	}
	return target, writeDiagnosisFile(target)
}

func writeDiagnosisFile(p string) error {
	f, err := createOutput(p)
	if err != nil {
		return err
	}
	if err := writeDiagnosis(f); err != nil {
		f.Close()
		os.Remove(p)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
