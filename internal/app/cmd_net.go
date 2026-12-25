package app

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "netz", aliases: []string{"net", "network"}, group: "Werkzeuge",
		short: "Netzwerk: Karten, Kabel, Adressen und fehlende Treiber anzeigen; im Live-System mit WLAN verbinden",
		usage: "netz                 (Netzwerkkarten, Kabel, Adresse, Karten ohne Treiber)\n" +
			"       netz wlan [NAME]     (Live-System: WLAN suchen und verbinden – WPA2/WPA3 mit Passwort oder offen)",
		run: cmdNet})
	register(&command{name: "neustart", aliases: []string{"reboot"}, group: "Werkzeuge",
		short: "Live-System: Rechner neu starten", usage: "neustart", run: func([]string) error { return livePower("reboot") }})
	register(&command{name: "ausschalten", aliases: []string{"poweroff"}, group: "Werkzeuge",
		short: "Live-System: Rechner ausschalten", usage: "ausschalten", run: func([]string) error { return livePower("poweroff") }})
}

// sysRoot ist im Test austauschbar (nachgebautes /sys).
var sysRoot = "/sys"

type netAdapter struct {
	Name, Kind, Driver string
	Carrier            int // 1 Kabel/Verbindung da, 0 nicht, -1 unbekannt (Karte aus)
	Addrs              []string
}

type netNoDriver struct{ ID, What string }

// netVendors: Hersteller der häufigsten Netzwerkchips (PCI-Kennung) für verständliche Meldungen.
var netVendors = map[string]string{"8086": "Intel", "10ec": "Realtek", "14e4": "Broadcom", "168c": "Qualcomm Atheros",
	"17cb": "Qualcomm", "14c3": "MediaTek", "1969": "Qualcomm Atheros", "1d6a": "Aquantia/Marvell", "11ab": "Marvell",
	"10de": "NVIDIA", "1106": "VIA", "197b": "JMicron", "1814": "Ralink", "1b4b": "Marvell", "15b3": "Mellanox"}

func readSys(p ...string) string {
	b, err := os.ReadFile(filepath.Join(append([]string{sysRoot}, p...)...))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// netDiagnose liest Netzwerkkarten und Karten ohne Treiber aus /sys (nur Linux; sonst leer).
func netDiagnose() ([]netAdapter, []netNoDriver) {
	var ads []netAdapter
	ents, _ := os.ReadDir(filepath.Join(sysRoot, "class/net"))
	for _, e := range ents {
		n := e.Name()
		base := filepath.Join(sysRoot, "class/net", n)
		if n == "lo" {
			continue
		}
		if _, err := os.Stat(filepath.Join(base, "device")); err != nil {
			continue // virtuell (Brücke, VPN, Container)
		}
		a := netAdapter{Name: n, Kind: "Ethernet", Carrier: -1}
		if _, err := os.Stat(filepath.Join(base, "wireless")); err == nil {
			a.Kind = "WLAN"
		} else if _, err := os.Stat(filepath.Join(base, "phy80211")); err == nil {
			a.Kind = "WLAN"
		}
		if d, err := filepath.EvalSymlinks(filepath.Join(base, "device")); err == nil && strings.Contains(d, "/usb") && a.Kind != "WLAN" {
			a.Kind = "USB-Netzwerk"
		}
		if l, err := os.Readlink(filepath.Join(base, "device/driver")); err == nil {
			a.Driver = filepath.Base(l)
		}
		if a.Driver == "ipheth" || a.Driver == "rndis_host" || a.Driver == "cdc_ncm" {
			a.Kind = "Handy (USB-Tethering)"
		}
		switch readSys("class/net", n, "carrier") {
		case "1":
			a.Carrier = 1
		case "0":
			a.Carrier = 0
		}
		if ifi, err := net.InterfaceByName(n); err == nil {
			addrs, _ := ifi.Addrs()
			for _, ad := range addrs {
				if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.To4() != nil {
					a.Addrs = append(a.Addrs, ipn.IP.String())
				}
			}
		}
		ads = append(ads, a)
	}
	var missing []netNoDriver
	devs, _ := os.ReadDir(filepath.Join(sysRoot, "bus/pci/devices"))
	for _, d := range devs {
		cls := readSys("bus/pci/devices", d.Name(), "class")
		if !strings.HasPrefix(cls, "0x02") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(sysRoot, "bus/pci/devices", d.Name(), "driver")); err == nil {
			continue
		}
		v := strings.TrimPrefix(readSys("bus/pci/devices", d.Name(), "vendor"), "0x")
		p := strings.TrimPrefix(readSys("bus/pci/devices", d.Name(), "device"), "0x")
		what := ui.T("Netzwerkkarte")
		if strings.HasPrefix(cls, "0x0280") {
			what = ui.T("WLAN-Karte")
		}
		if name := netVendors[v]; name != "" {
			what += " " + name
		}
		missing = append(missing, netNoDriver{ID: v + ":" + p, What: what})
	}
	sort.Slice(ads, func(i, j int) bool { return ads[i].Name < ads[j].Name })
	return ads, missing
}

// showNetDiagnosis erklärt den Netzwerkzustand in verständlichen Sätzen.
func showNetDiagnosis() {
	if runtime.GOOS != "linux" {
		return
	}
	ads, missing := netDiagnose()
	if len(ads) == 0 && len(missing) == 0 {
		ui.Warn("Keine Netzwerkkarte erkannt.")
	}
	hasWLAN := false
	for _, a := range ads {
		label := a.Name + " (" + ui.T(a.Kind)
		if a.Driver != "" {
			label += ", " + ui.T("Treiber") + " " + a.Driver
		}
		label += ")"
		switch {
		case len(a.Addrs) > 0:
			ui.OK("%s: verbunden, Adresse %s", label, strings.Join(a.Addrs, ", "))
		case a.Kind == "WLAN":
			hasWLAN = true
			ui.Warn("%s: nicht mit einem WLAN verbunden", label)
		case a.Carrier == 0:
			ui.Warn("%s: kein Kabel bzw. keine Verbindung zum Router/Switch", label)
		case a.Carrier == 1:
			ui.Warn("%s: Kabel steckt, wartet auf eine Adresse vom Router (DHCP)", label)
		default:
			ui.Warn("%s: ausgeschaltet bzw. noch nicht bereit", label)
		}
	}
	for _, m := range missing {
		ui.Warn("%s %s: kein passender Treiber im Live-System – diese Karte kann nicht verwendet werden. Bitte die Kennung %s melden; bis dahin USB-Tethering oder einen USB-Netzwerkadapter verwenden.", m.What, m.ID, m.ID)
	}
	if hasWLAN {
		if runningLive() {
			ui.Info("Mit WLAN verbinden: im Menü „Netzwerk & WLAN“ oder fpt netz wlan")
		} else {
			ui.Info("WLAN bitte über die Netzwerkeinstellungen des Systems verbinden.")
		}
	}
}

func cmdNet(args []string) error {
	if len(args) > 0 && (args[0] == "wlan" || args[0] == "wifi") {
		name := ""
		if len(args) > 1 {
			name = strings.Join(args[1:], " ")
		}
		return wlanConnect(name)
	}
	ui.Header("Netzwerk")
	if runtime.GOOS != "linux" {
		ui.Info("Netzwerk-Diagnose gibt es nur unter Linux (Live-System).")
		return nil
	}
	showNetDiagnosis()
	return nil
}

// ---- WLAN (Live-System) ----

type wlanNet struct {
	SSID, Flags string
	Signal      int
}

func (n wlanNet) security() string {
	switch {
	case strings.Contains(n.Flags, "EAP"):
		return "eap"
	case strings.Contains(n.Flags, "SAE") && !strings.Contains(n.Flags, "PSK"):
		return "sae"
	case strings.Contains(n.Flags, "PSK") || strings.Contains(n.Flags, "SAE"):
		return "psk"
	case strings.Contains(n.Flags, "WEP"):
		return "wep"
	}
	return "open"
}

// parseScanResults liest „wpa_cli scan_results“ (bssid, Frequenz, Signal, Flags, Name; tab-getrennt):
// je Name der stärkste Sender, verborgene Netze ohne Namen weggelassen, stärkste zuerst.
func parseScanResults(out string) []wlanNet {
	best := map[string]wlanNet{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) < 5 || f[4] == "" || strings.HasPrefix(f[4], "\\x00") {
			continue
		}
		sig, err := strconv.Atoi(f[2])
		if err != nil {
			continue
		}
		n := wlanNet{SSID: unescapeSSID(f[4]), Flags: f[3], Signal: sig}
		if o, ok := best[n.SSID]; !ok || sig > o.Signal {
			best[n.SSID] = n
		}
	}
	var list []wlanNet
	for _, n := range best {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Signal != list[j].Signal {
			return list[i].Signal > list[j].Signal
		}
		return list[i].SSID < list[j].SSID
	})
	return list
}

// unescapeSSID: wpa_cli schreibt Sonderzeichen als \xNN (z. B. Umlaute in UTF-8).
func unescapeSSID(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b = append(b, byte(v))
				i += 3
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"') {
			i++
		}
		b = append(b, s[i])
	}
	return string(b)
}

// signalBars: Empfangsstärke in dBm als Balken.
func signalBars(dbm int) string {
	n := 1
	switch {
	case dbm >= -55:
		n = 4
	case dbm >= -67:
		n = 3
	case dbm >= -75:
		n = 2
	}
	return strings.Repeat("▮", n) + strings.Repeat("▯", 4-n)
}

// wpaQuote: Name/Passwort für wpa_cli set_network – als Hex-Zeichenkette, damit Leer-, Sonder- und
// Anführungszeichen ohne Umweg ankommen (wpa_supplicant nimmt ssid und psk-Passphrase auch hex).
func wpaHex(s string) string { return fmt.Sprintf("%x", []byte(s)) }

var wpaCtrl = "/run/wpa_supplicant"

func wpaCli(iface string, args ...string) (string, error) {
	out, err := exec.Command("wpa_cli", append([]string{"-p", wpaCtrl, "-i", iface}, args...)...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("wpa_cli %s: %v %s", strings.Join(args, " "), err, s)
	}
	if s == "FAIL" {
		return s, fmt.Errorf("wpa_cli %s: abgelehnt", args[0])
	}
	return s, nil
}

func wlanInterfaces() []string {
	var out []string
	ads, _ := netDiagnose()
	for _, a := range ads {
		if a.Kind == "WLAN" {
			out = append(out, a.Name)
		}
	}
	return out
}

// waitWLANDrivers: WLAN-Treiber und Firmware lädt das Live-System nach dem Menü im Hintergrund.
func waitWLANDrivers() {
	for i := 0; i < 20 && len(wlanInterfaces()) == 0; i++ {
		if _, err := os.Stat("/tmp/.module-fertig"); err == nil {
			return
		}
		if i == 0 {
			ui.Info("WLAN-Treiber werden noch geladen …")
		}
		time.Sleep(time.Second)
	}
}

func wlanConnect(want string) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("WLAN verbinden gibt es nur im fpt-Live-System – sonst über die Netzwerkeinstellungen des Systems")
	}
	if !runningLive() && os.Getenv("FPT_WLAN_TEST") == "" {
		return fmt.Errorf("WLAN bitte über die Netzwerkeinstellungen des Systems verbinden (fpt netz wlan ist für das Live-System)")
	}
	if _, err := exec.LookPath("wpa_supplicant"); err != nil {
		return fmt.Errorf("wpa_supplicant fehlt – dieses Live-System kann kein WLAN (neueren fpt-Live-Stick erstellen)")
	}
	waitWLANDrivers()
	ifs := wlanInterfaces()
	if len(ifs) == 0 {
		showNetDiagnosis()
		return fmt.Errorf("keine WLAN-Karte gefunden (oder ohne Treiber, siehe oben) – USB-Tethering oder Netzwerkkabel verwenden")
	}
	iface := ifs[0]
	if err := startWPA(iface); err != nil {
		return err
	}
	ui.Info("Suche WLAN-Netze (%s) …", iface)
	var list []wlanNet
	for try := 0; try < 3 && len(list) == 0; try++ {
		_, _ = wpaCli(iface, "scan")
		time.Sleep(4 * time.Second)
		out, err := wpaCli(iface, "scan_results")
		if err != nil {
			return err
		}
		list = parseScanResults(out)
	}
	if len(list) == 0 {
		return fmt.Errorf("kein WLAN in Reichweite gefunden")
	}
	pick, err := chooseWLAN(list, want)
	if err != nil {
		return err
	}
	sec := pick.security()
	if sec == "eap" || sec == "wep" {
		return fmt.Errorf("„%s“ nutzt %s – das kann das Live-System nicht (Firmen-WLAN mit Benutzername bzw. veraltetes WEP). Handy-Hotspot oder Kabel verwenden", pick.SSID, map[string]string{"eap": "WPA-Enterprise", "wep": "WEP"}[sec])
	}
	pass := ""
	if sec != "open" {
		pass = os.Getenv("FPT_WLAN_PASS")
		if pass == "" {
			pass = ui.ReadPassword(ui.Tf("WLAN-Passwort für „%s“: ", pick.SSID))
		}
		if len(pass) < 8 || len(pass) > 63 {
			return fmt.Errorf("WLAN-Passwörter haben 8 bis 63 Zeichen")
		}
	}
	if err := joinWLAN(iface, pick, pass); err != nil {
		return err
	}
	ui.OK("Mit „%s“ verbunden – frage Adresse an …", pick.SSID)
	if ip := wlanAddress(iface); ip != nil {
		ui.OK("WLAN bereit: Adresse %s", ip)
		return nil
	}
	return fmt.Errorf("mit „%s“ verbunden, aber keine Adresse vom Router erhalten", pick.SSID)
}

// startWPA startet den WLAN-Dienst, falls er noch nicht läuft.
func startWPA(iface string) error {
	if _, err := os.Stat(filepath.Join(wpaCtrl, iface)); err == nil {
		return nil
	}
	_ = os.MkdirAll("/tmp", 0o755)
	conf := "/tmp/wpa_supplicant.conf"
	if err := os.WriteFile(conf, []byte("ctrl_interface="+wpaCtrl+"\nupdate_config=0\n"), 0o600); err != nil {
		return err
	}
	_ = exec.Command("ip", "link", "set", iface, "up").Run()
	if out, err := exec.Command("wpa_supplicant", "-B", "-i", iface, "-c", conf, "-D", "nl80211,wext").CombinedOutput(); err != nil {
		return fmt.Errorf("WLAN-Dienst startet nicht: %v %s", err, strings.TrimSpace(string(out)))
	}
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(filepath.Join(wpaCtrl, iface)); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// chooseWLAN nimmt das gewünschte Netz oder fragt nach.
func chooseWLAN(list []wlanNet, want string) (*wlanNet, error) {
	if want != "" {
		for i := range list {
			if list[i].SSID == want {
				return &list[i], nil
			}
		}
		return nil, fmt.Errorf("WLAN „%s“ nicht gefunden", want)
	}
	for i, n := range list {
		if i >= 20 {
			break
		}
		lock := ""
		if n.security() != "open" {
			lock = " 🔒"
		}
		ui.Printf("  %2d) %s %s%s\n", i+1, signalBars(n.Signal), n.SSID, lock)
	}
	a := ui.Ask("Nummer des WLANs (0 = abbrechen)", "1")
	k, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil || k < 1 || k > len(list) || k > 20 {
		return nil, fmt.Errorf("abgebrochen")
	}
	return &list[k-1], nil
}

// joinWLAN meldet sich am Netz an und wartet auf die Verbindung.
func joinWLAN(iface string, pick *wlanNet, pass string) error {
	sec := pick.security()
	_, _ = wpaCli(iface, "remove_network", "all")
	id, err := wpaCli(iface, "add_network")
	if err != nil {
		return err
	}
	set := [][]string{{"ssid", wpaHex(pick.SSID)}}
	switch sec {
	case "open":
		set = append(set, []string{"key_mgmt", "NONE"})
	case "sae":
		set = append(set, []string{"key_mgmt", "SAE"}, []string{"sae_password", `"` + pass + `"`}, []string{"ieee80211w", "2"})
	default: // WPA2 und Übergangsmodus WPA2/WPA3
		km := "WPA-PSK"
		if strings.Contains(pick.Flags, "SAE") {
			km = "WPA-PSK SAE"
			set = append(set, []string{"sae_password", `"` + pass + `"`}, []string{"ieee80211w", "1"})
		}
		set = append(set, []string{"key_mgmt", km}, []string{"psk", `"` + pass + `"`})
	}
	for _, kv := range set {
		if _, err := wpaCli(iface, "set_network", id, kv[0], kv[1]); err != nil {
			return err
		}
	}
	if _, err := wpaCli(iface, "select_network", id); err != nil {
		return err
	}
	ui.Info("Verbinde mit „%s“ …", pick.SSID)
	for i := 0; i < 30; i++ {
		time.Sleep(time.Second)
		st, _ := wpaCli(iface, "status")
		if strings.Contains(st, "wpa_state=COMPLETED") {
			return nil
		}
	}
	_, _ = wpaCli(iface, "remove_network", id)
	if sec == "open" {
		return fmt.Errorf("Verbindung mit „%s“ kam nicht zustande", pick.SSID)
	}
	return fmt.Errorf("Verbindung mit „%s“ kam nicht zustande – Passwort falsch?", pick.SSID)
}

// wlanAddress holt eine Adresse vom Router; nil, wenn keine kommt.
func wlanAddress(iface string) net.IP {
	if _, err := exec.LookPath("udhcpc"); err == nil {
		_ = exec.Command("udhcpc", "-n", "-q", "-t", "8", "-T", "2", "-i", iface, "-s", "/usr/share/udhcpc/default.script").Run()
	}
	for i := 0; i < 20; i++ {
		if ifi, err := net.InterfaceByName(iface); err == nil {
			addrs, _ := ifi.Addrs()
			for _, ad := range addrs {
				if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.To4() != nil {
					return ipn.IP
				}
			}
		}
		time.Sleep(time.Second)
	}
	return nil
}

// ---- Neustart/Ausschalten (Live-System) ----

var powerCmd = func(what string) error { return exec.Command(what, "-f").Run() }

func livePower(what string) error {
	if !runningLive() {
		return fmt.Errorf("nur im fpt-Live-System – sonst bitte über das Betriebssystem neu starten bzw. ausschalten")
	}
	exec.Command("sync").Run()
	if what == "reboot" {
		ui.Info("Starte neu …")
	} else {
		ui.Info("Schalte aus …")
	}
	return powerCmd(what)
}
