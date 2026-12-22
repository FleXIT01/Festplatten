package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Nachgebautes /sys: Realtek-Karte mit Kabel, Intel-WLAN, Handy per USB-Tethering, Karte ohne Treiber.
func TestNetDiagnose(t *testing.T) {
	skipOnWindows(t, "/sys-Pfade enthalten Doppelpunkte")
	root := t.TempDir()
	old := sysRoot
	sysRoot = root
	defer func() { sysRoot = old }()
	mk := func(p, content string) {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		full := filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.Symlink(target, full); err != nil {
			t.Fatal(err)
		}
	}
	dev := func(name, devpath, driver string) {
		mk(devpath+"/vendor", "0x0000")
		link(filepath.Join(root, devpath), "class/net/"+name+"/device")
		mk("drivers/"+driver+"/x", "")
		link(filepath.Join(root, "drivers", driver), devpath+"/driver")
	}
	dev("enp3s0", "devices/pci0000:00/0000:03:00.0", "r8169")
	mk("class/net/enp3s0/carrier", "1")
	dev("wlp2s0", "devices/pci0000:00/0000:02:00.0", "iwlwifi")
	mk("class/net/wlp2s0/wireless/x", "")
	dev("usb0", "devices/pci0000:00/0000:00:14.0/usb1/1-2/1-2:1.0", "rndis_host")
	mk("class/net/usb0/carrier", "0")
	mk("class/net/lo/carrier", "1")
	mk("class/net/docker0/carrier", "0") // virtuell, ohne device
	// PCI: Karte mit Treiber, WLAN-Karte ohne Treiber, Grafikkarte
	mk("bus/pci/devices/0000:03:00.0/class", "0x020000")
	link(filepath.Join(root, "drivers/r8169"), "bus/pci/devices/0000:03:00.0/driver")
	mk("bus/pci/devices/0000:04:00.0/class", "0x028000")
	mk("bus/pci/devices/0000:04:00.0/vendor", "0x14c3")
	mk("bus/pci/devices/0000:04:00.0/device", "0x0717")
	mk("bus/pci/devices/0000:01:00.0/class", "0x030000")

	ads, missing := netDiagnose()
	if len(ads) != 3 {
		t.Fatalf("Karten: %+v", ads)
	}
	want := map[string][2]string{"enp3s0": {"Ethernet", "r8169"}, "wlp2s0": {"WLAN", "iwlwifi"}, "usb0": {"Handy (USB-Tethering)", "rndis_host"}}
	for _, a := range ads {
		w := want[a.Name]
		if a.Kind != w[0] || a.Driver != w[1] {
			t.Errorf("%s: %s/%s, erwartet %v", a.Name, a.Kind, a.Driver, w)
		}
	}
	if ads[0].Name != "enp3s0" || ads[0].Carrier != 1 || ads[1].Carrier != 0 {
		t.Errorf("Kabelzustand: %+v", ads)
	}
	if len(missing) != 1 || missing[0].ID != "14c3:0717" || missing[0].What != "WLAN-Karte MediaTek" {
		t.Errorf("ohne Treiber: %+v", missing)
	}
}

func TestParseScanResults(t *testing.T) {
	out := "bssid / frequency / signal level / flags / ssid\n" +
		"aa:bb:cc:00:00:01\t2412\t-70\t[WPA2-PSK-CCMP][ESS]\tHeimnetz\n" +
		"aa:bb:cc:00:00:02\t5180\t-48\t[WPA2-PSK-CCMP][ESS]\tHeimnetz\n" +
		"aa:bb:cc:00:00:03\t2437\t-60\t[ESS]\tCafé\\xc3\\xa9 Gäste\n" +
		"aa:bb:cc:00:00:04\t2462\t-80\t[WPA2-EAP-CCMP][ESS]\tFirma\n" +
		"aa:bb:cc:00:00:05\t2462\t-50\t[WPA2-PSK-CCMP][ESS]\t\n" +
		"aa:bb:cc:00:00:06\t5200\t-66\t[RSN-SAE-CCMP][ESS]\tNur WPA3\n" +
		"aa:bb:cc:00:00:07\t5200\t-90\t[WPA2-PSK+SAE-CCMP][ESS]\tGemischt\n"
	l := parseScanResults(out)
	if len(l) != 5 {
		t.Fatalf("%+v", l)
	}
	if l[0].SSID != "Heimnetz" || l[0].Signal != -48 || l[0].security() != "psk" {
		t.Errorf("stärkstes zuerst, Doppelte zusammengefasst: %+v", l[0])
	}
	sec := map[string]string{}
	for _, n := range l {
		sec[n.SSID] = n.security()
	}
	if sec["Caféé Gäste"] != "open" || sec["Firma"] != "eap" || sec["Nur WPA3"] != "sae" || sec["Gemischt"] != "psk" {
		t.Errorf("Absicherung: %v", sec)
	}
	if signalBars(-48) != "▮▮▮▮" || signalBars(-90) != "▮▯▯▯" {
		t.Error("Balken")
	}
	if wpaHex("a b\"") != "61206222" {
		t.Error(wpaHex("a b\""))
	}
}

func TestLivePowerOnlyInLive(t *testing.T) {
	t.Setenv("FPT_LIVE", "")
	called := ""
	old := powerCmd
	powerCmd = func(w string) error { called = w; return nil }
	defer func() { powerCmd = old }()
	if h, _ := os.Hostname(); h != "fpt-live" {
		if err := livePower("reboot"); err == nil || called != "" {
			t.Fatal("außerhalb des Live-Systems darf nichts neu starten")
		}
	}
	t.Setenv("FPT_LIVE", "1")
	if err := livePower("reboot"); err != nil || called != "reboot" {
		t.Fatal(err, called)
	}
}

// Neustart/Ausschalten über die Oberfläche: nur im Live-System und nur mit Rechtestufe „alles“.
func TestGUIPower(t *testing.T) {
	got := make(chan string, 1)
	old := powerCmd
	powerCmd = func(w string) error { got <- w; return nil }
	defer func() { powerCmd = old }()
	post := func(s *guiServer, body string) int {
		w := httptest.NewRecorder()
		s.powerH(w, httptest.NewRequest("POST", "/api/power", strings.NewReader(body)))
		return w.Code
	}
	t.Setenv("FPT_LIVE", "")
	if h, _ := os.Hostname(); h != "fpt-live" {
		if c := post(&guiServer{}, `{"what":"reboot"}`); c != 403 {
			t.Fatalf("außerhalb Live: %d", c)
		}
	}
	t.Setenv("FPT_LIVE", "1")
	if c := post(&guiServer{}, `{"what":"format"}`); c != 400 {
		t.Fatalf("unbekannte Aktion: %d", c)
	}
	if c := post(&guiServer{rights: "retten"}, `{"what":"poweroff"}`); c != 403 {
		t.Fatalf("Rechtestufe retten: %d", c)
	}
	if c := post(&guiServer{rights: "alles"}, `{"what":"poweroff"}`); c != 200 {
		t.Fatalf("alles: %d", c)
	}
	select {
	case w := <-got:
		if w != "poweroff" {
			t.Fatal(w)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("kein Ausschalten ausgelöst")
	}
}
