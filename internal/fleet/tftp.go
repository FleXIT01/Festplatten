package fleet

import (
	"encoding/binary"
	"errors"
	"net"
	"path"
	"strconv"
	"strings"
	"time"
)

// Kleiner, nur lesender TFTP-Server (RFC 1350 mit Optionen blksize/tsize/timeout nach
// RFC 2347–2349) für den Netzwerkstart: UEFI-Firmware holt damit den signierten shim,
// shim den signierten GRUB, GRUB Konfiguration, Kernel und Initrd. Schreiben ist nicht
// möglich, geliefert wird nur, was die Funktion files kennt.

const (
	tftpRRQ   = 1
	tftpWRQ   = 2
	tftpDATA  = 3
	tftpACK   = 4
	tftpERROR = 5
	tftpOACK  = 6
)

// TFTPFiles liefert den Inhalt einer angefragten Datei (Name ohne führenden Schrägstrich).
type TFTPFiles func(name string) ([]byte, bool)

// ServeTFTP beantwortet Leseanfragen auf conn, bis conn geschlossen wird.
func ServeTFTP(conn net.PacketConn, files TFTPFiles, logf func(string, ...interface{})) error {
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		pkt := append([]byte(nil), buf[:n]...)
		go tftpTransfer(pkt, addr, files, logf)
	}
}

func tftpError(c net.PacketConn, to net.Addr, code uint16, msg string) {
	b := make([]byte, 4, 5+len(msg))
	binary.BigEndian.PutUint16(b, tftpERROR)
	binary.BigEndian.PutUint16(b[2:], code)
	_, _ = c.WriteTo(append(append(b, msg...), 0), to)
}

// tftpName bereinigt den angefragten Namen; „..“ führt nie aus dem Startbereich hinaus.
func tftpName(n string) string {
	n = strings.ReplaceAll(n, "\\", "/")
	return strings.TrimPrefix(path.Clean("/"+n), "/")
}

func tftpTransfer(req []byte, client net.Addr, files TFTPFiles, logf func(string, ...interface{})) {
	c, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return
	}
	defer c.Close()
	name, data, blk, timeout, oack, code, msg := tftpParse(req, files)
	if code != 0 || data == nil {
		if code == 0 {
			return // zu kurze Anfrage
		}
		if code == 1 && logf != nil && !strings.HasPrefix(name, "grub/x86_64-efi/") { // GRUB fragt optionale Modullisten ab
			logf("TFTP: %s fragt %s – nicht vorhanden", client, name)
		}
		tftpError(c, client, code, msg)
		return
	}
	if logf != nil {
		logf("TFTP: %s holt %s (%d Bytes)", client, name, len(data))
	}
	ack := make([]byte, 1024)
	// sendAndWait schickt pkt und wartet auf die Bestätigung von Block want (mit Wiederholung)
	sendAndWait := func(pkt []byte, want uint16) error {
		for try := 0; try < 6; try++ {
			if _, err := c.WriteTo(pkt, client); err != nil {
				return err
			}
			deadline := time.Now().Add(timeout)
			for {
				_ = c.SetReadDeadline(deadline)
				n, from, err := c.ReadFrom(ack)
				if err != nil {
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						break // erneut senden
					}
					return err
				}
				if from.String() != client.String() || n < 4 {
					continue
				}
				switch binary.BigEndian.Uint16(ack) {
				case tftpACK:
					if binary.BigEndian.Uint16(ack[2:]) == want {
						return nil
					}
				case tftpERROR:
					return errors.New("vom Client abgebrochen")
				}
			}
		}
		return errors.New("keine Antwort")
	}
	if len(oack) > 0 {
		p := []byte{0, tftpOACK}
		for _, s := range oack {
			p = append(append(p, s...), 0)
		}
		if err := sendAndWait(p, 0); err != nil {
			return
		}
	}
	pkt := make([]byte, 4+blk)
	binary.BigEndian.PutUint16(pkt, tftpDATA)
	for n, off := uint16(1), 0; ; n++ {
		end := off + blk
		if end > len(data) {
			end = len(data)
		}
		binary.BigEndian.PutUint16(pkt[2:], n)
		l := copy(pkt[4:], data[off:end])
		if err := sendAndWait(pkt[:4+l], n); err != nil {
			return
		}
		off = end
		if l < blk {
			return
		}
	}
}

// tftpParse wertet eine Leseanfrage (RRQ) samt Optionen aus. code≠0: mit Fehler msg antworten;
// code=0 und data=nil (nur bei zu kurzer Anfrage): stillschweigend ignorieren.
func tftpParse(req []byte, files TFTPFiles) (name string, data []byte, blk int, timeout time.Duration, oack []string, code uint16, msg string) {
	if len(req) < 4 {
		return "", nil, 0, 0, nil, 0, ""
	}
	op := binary.BigEndian.Uint16(req)
	if op == tftpWRQ {
		return "", nil, 0, 0, nil, 2, "nur lesend"
	}
	if op != tftpRRQ {
		return "", nil, 0, 0, nil, 4, "unerwartete Anfrage"
	}
	fields := strings.Split(string(req[2:]), "\x00")
	if len(fields) < 2 {
		return "", nil, 0, 0, nil, 4, "Anfrage unvollständig"
	}
	name = tftpName(fields[0])
	data, ok := files(name)
	if !ok && strings.HasSuffix(name, ".0") { // dnsmasq hängt bei pxe-service teils „.0“ an
		data, ok = files(tftpName(strings.TrimSuffix(name, ".0")))
	}
	if !ok {
		return name, nil, 0, 0, nil, 1, "Datei nicht gefunden"
	}
	if data == nil {
		data = []byte{}
	}
	blk, timeout = 512, 2*time.Second
	for i := 2; i+1 < len(fields); i += 2 {
		k, v := strings.ToLower(fields[i]), fields[i+1]
		n, err := strconv.Atoi(v)
		if err != nil {
			continue
		}
		switch k {
		case "blksize":
			if n >= 8 {
				if n > 1468 { // ohne IP-Fragmentierung auf Ethernet
					n = 1468
				}
				blk = n
				oack = append(oack, k, strconv.Itoa(n))
			}
		case "tsize":
			oack = append(oack, k, strconv.Itoa(len(data)))
		case "timeout":
			if n >= 1 && n <= 255 {
				timeout = time.Duration(n) * time.Second
				oack = append(oack, k, strconv.Itoa(n))
			}
		}
	}
	return name, data, blk, timeout, oack, 0, ""
}
