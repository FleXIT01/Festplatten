package disk

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Auswertung dessen, was Windows und macOS über den Anschluss sagen. Ohne Systemzugriffe, damit sie überall testbar
// ist. Im Zweifel bleibt die Angabe leer.

// usbVersion rechnet bcdUSB aus dem Geräte-Deskriptor um (0x0210 = 2.10).
func usbVersion(bcd uint64) float64 {
	return float64(bcd>>8) + float64(bcd>>4&0xf)/10 + float64(bcd&0xf)/100
}

// windowsUSBLink: speed und bcd aus USB_NODE_CONNECTION_INFORMATION_EX, flags aus der Fassung V2 (v2: die gab es).
func windowsUSBLink(speed byte, bcd uint16, flags uint32, v2 bool) Link {
	const atSuper, superCapable, atSuperPlus = 1, 2, 4
	var mbit float64
	switch {
	case v2 && flags&atSuperPlus != 0: // 10 oder 20 Gbit/s – welches, sagt diese Abfrage nicht
		return Link{}
	case v2 && flags&atSuper != 0, v2 && speed == 3:
		mbit = 5000
	case speed == 2 && (v2 || bcd < 0x0300): // ohne V2 meldet Windows 7 auch bei USB 3 manchmal „High Speed“
		mbit = 480
	case speed == 1:
		mbit = 12
	default:
		return Link{}
	}
	l := usbLink(mbit, usbVersion(uint64(bcd)))
	if v2 && mbit < 5000 { // Windows weiß selbst, ob das Gerät mehr kann
		if flags&superCapable != 0 {
			l.Best, l.OldUSB2 = "USB 3", false
		} else {
			l.Best = ""
		}
	}
	return l
}

// windowsPCIeLink: Die Geschwindigkeiten kommen als Generation (1 = 2,5 GT/s, 2 = 5 GT/s, 3 = 8 GT/s …).
func windowsPCIeLink(speed, width, maxSpeed, maxWidth uint32) Link {
	gt := map[uint32]float64{1: 2.5, 2: 5, 3: 8, 4: 16, 5: 32, 6: 64}
	if width > 32 || maxWidth > 32 {
		return Link{}
	}
	return pcieLink(gt[speed], int(width), gt[maxSpeed], int(maxWidth))
}

// SATAIdentifyLink liest aus IDENTIFY DEVICE, wie schnell die SATA-Verbindung gerade ist (Wort 77). Viele ältere
// Laufwerke lassen das Wort leer; dann bleibt die Angabe leer.
func SATAIdentifyLink(raw []byte) Link {
	if len(raw) < 512 {
		return Link{}
	}
	word := func(n int) uint16 { return uint16(raw[2*n]) | uint16(raw[2*n+1])<<8 }
	if w := word(76); w == 0 || w == 0xffff || w&1 != 0 { // kein SATA-Laufwerk
		return Link{}
	}
	w := word(77)
	if w == 0xffff {
		return Link{}
	}
	return sataLink(map[uint16]float64{1: 1.5, 2: 3, 3: 6}[w>>1&7])
}

// ioregUSBLink wertet „ioreg -a -r -c IOUSBHostDevice -l“ aus: das USB-Gerät, unter dem das Laufwerk bsd hängt.
func ioregUSBLink(out []byte, bsd string) Link {
	root, err := ParsePlist(out)
	if err != nil {
		return Link{}
	}
	var find func(v interface{}, dev map[string]interface{}) map[string]interface{}
	find = func(v interface{}, dev map[string]interface{}) map[string]interface{} {
		switch x := v.(type) {
		case []interface{}:
			for _, c := range x {
				if d := find(c, dev); d != nil {
					return d
				}
			}
		case map[string]interface{}:
			if _, ok := x["idVendor"]; ok && x["bcdUSB"] != nil {
				dev = x
			}
			if PlistString(x, "BSD Name") == bsd {
				return dev
			}
			return find(x["IORegistryEntryChildren"], dev)
		}
		return nil
	}
	dev := find(root, nil)
	if dev == nil {
		return Link{}
	}
	mbit := float64(PlistInt(dev, "UsbLinkSpeed")) / 1e6
	if mbit <= 0 { // ältere Systeme: nur die Stufe (1 = Full, 2 = High, 3 = SuperSpeed; darüber nicht eindeutig)
		mbit = map[int64]float64{1: 12, 2: 480, 3: 5000}[PlistInt(dev, "Device Speed")]
	}
	return usbLink(mbit, usbVersion(uint64(PlistInt(dev, "bcdUSB"))))
}

// profilerValues sucht in der JSON-Ausgabe von system_profiler den Eintrag des Laufwerks bsd und liefert, was dort
// und bei seinen übergeordneten Einträgen (Anschluss) unter keys steht.
func profilerValues(out []byte, bsd string, keys ...string) map[string]string {
	var root interface{}
	if json.Unmarshal(out, &root) != nil {
		return nil
	}
	var find func(v interface{}) map[string]string
	find = func(v interface{}) map[string]string {
		switch x := v.(type) {
		case []interface{}:
			for _, c := range x {
				if m := find(c); m != nil {
					return m
				}
			}
		case map[string]interface{}:
			var m map[string]string
			if x["bsd_name"] == bsd {
				m = map[string]string{}
			} else {
				for k, c := range x {
					if k != "volumes" { // Partitionen heißen wie das Laufwerk, sind es aber nicht
						if m = find(c); m != nil {
							break
						}
					}
				}
			}
			if m != nil {
				for _, k := range keys {
					if s, ok := x[k].(string); ok && m[k] == "" {
						m[k] = s
					}
				}
			}
			return m
		}
		return nil
	}
	return find(root)
}

// leading liest die Zahl am Anfang, auch mit Komma („3 Gigabit“, „16,0 GT/s“, „x4“).
func leading(s string) float64 {
	f := strings.Fields(strings.TrimPrefix(strings.Replace(s, ",", ".", 1), "x"))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// profilerSATALink wertet „system_profiler -json SPSerialATADataType“ aus.
func profilerSATALink(out []byte, bsd string) Link {
	v := profilerValues(out, bsd, "spsata_negotiatedlinkspeed")
	return sataLink(leading(v["spsata_negotiatedlinkspeed"]))
}

// profilerNVMeLink wertet „system_profiler -json SPNVMeDataType“ aus. Was das Laufwerk höchstens könnte, steht dort
// nicht.
func profilerNVMeLink(out []byte, bsd string) Link {
	v := profilerValues(out, bsd, "spnvme_linkspeed", "spnvme_linkwidth")
	return pcieLink(leading(v["spnvme_linkspeed"]), int(leading(v["spnvme_linkwidth"])), 0, 0)
}
