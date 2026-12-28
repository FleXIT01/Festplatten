package disk

import "fmt"

// Link ist die Verbindung zwischen Laufwerk und Rechner, soweit das System sie verrät (SATA unter Windows: siehe SATAIdentifyLink).
type Link struct {
	Kind    string  // usb, sata, pcie; leer: unbekannt
	Name    string  // z. B. „USB 2 (480 Mbit/s)“
	MBs     float64 // was davon in der Praxis ankommt
	Best    string  // was das Laufwerk könnte, wenn der Anschluss es bremst; leer: nichts Besseres bekannt
	OldUSB2 bool    // das Laufwerk selbst kann nur USB 2
}

// usbLink: speed in Mbit/s, version ist die USB-Version, die das Gerät von sich nennt. An einem USB-2-Anschluss
// melden schnellere Geräte 2.10, reine USB-2-Geräte 2.00.
func usbLink(speed, version float64) Link {
	l := Link{Kind: "usb"}
	switch {
	case speed <= 0:
		return Link{}
	case speed <= 12:
		l.Name, l.MBs = "USB 1", speed/12
	case speed <= 480:
		l.Name, l.MBs = "USB 2 (480 Mbit/s)", 43
	default:
		l.Name, l.MBs = fmt.Sprintf("USB 3 (%g Gbit/s)", speed/1000), speed*0.092
		if speed > 5000 {
			l.MBs = speed * 0.105
		}
		return l
	}
	if version >= 2.09 {
		l.Best = "USB 3"
	} else {
		l.OldUSB2 = true
	}
	return l
}

// sataLink: ausgehandelte Geschwindigkeit in Gbit/s.
func sataLink(gbit float64) Link {
	mbs := map[float64]float64{1.5: 145, 3: 280, 6: 560}[gbit]
	if mbs == 0 {
		return Link{}
	}
	return Link{Kind: "sata", Name: fmt.Sprintf("SATA %g Gbit/s", gbit), MBs: mbs}
}

// pcieLink: Geschwindigkeit je Leitung in GT/s und Zahl der Leitungen, dazu das Höchste, was das Laufwerk kann.
func pcieLink(gt float64, lanes int, maxGT float64, maxLanes int) Link {
	gen := map[float64]int{2.5: 1, 5: 2, 8: 3, 16: 4, 32: 5, 64: 6}
	per := map[float64]float64{2.5: 210, 5: 420, 8: 880, 16: 1750, 32: 3500, 64: 7000}
	if gen[gt] == 0 || lanes <= 0 {
		return Link{}
	}
	l := Link{Kind: "pcie", Name: fmt.Sprintf("PCIe %d x%d", gen[gt], lanes), MBs: per[gt] * float64(lanes)}
	if gen[maxGT] != 0 && per[maxGT]*float64(maxLanes) > l.MBs {
		l.Best = fmt.Sprintf("PCIe %d x%d", gen[maxGT], maxLanes)
	}
	return l
}
