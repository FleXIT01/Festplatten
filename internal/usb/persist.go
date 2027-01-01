package usb

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// MinPersistence: Darunter ist der Speicher nach den ersten Aktualisierungen voll.
const MinPersistence = 1 << 30

// Persistence beschreibt, wie sich ein Live-System Daten merkt.
type Persistence struct {
	Label   string // Name der Partition, nach der das System sucht („casper-rw“ kennen alte und neue Ubuntu-Versionen)
	Files   map[string]string
	keyword string // Startparameter
	kernel  string // daran erkennt fpt die richtigen Menüzeilen
}

// persistenceOf erkennt die zwei verbreiteten Verfahren: casper (Ubuntu, Mint …) und live-boot (Debian, Kali …).
func persistenceOf(list []*fsx.FileEntry) *Persistence {
	for _, e := range list {
		p := strings.ToLower(strings.ReplaceAll(e.Path, "\\", "/"))
		p = "/" + strings.TrimPrefix(p, "/")
		switch {
		case strings.HasPrefix(p, "/casper/") && strings.HasSuffix(p, ".squashfs"):
			return &Persistence{Label: "casper-rw", keyword: "persistent", kernel: "/casper/"}
		case strings.HasPrefix(p, "/live/") && strings.HasSuffix(p, ".squashfs"):
			return &Persistence{Label: "persistence", keyword: "persistence", kernel: "boot=live",
				Files: map[string]string{"persistence.conf": "/ union\n"}}
		}
	}
	return nil
}

var errNoPersistence = fmt.Errorf("Dieses System kann sich auf dem Stick keine Daten merken. Das geht bei Ubuntu, Linux Mint, Debian Live, Kali Live und ihren Verwandten")

// CheckPersistence sagt vor dem Löschen des Sticks, ob es mit diesem ISO geht.
func CheckPersistence(iso disk.Device) error {
	f, err := fsx.OpenISO9660(iso, 0)
	if err != nil {
		return errNoPersistence
	}
	list, err := f.List(false, nil)
	if err != nil {
		return err
	}
	p := persistenceOf(list)
	if p == nil {
		return errNoPersistence
	}
	edits, err := p.menuEdits(iso, f, list)
	if err == nil && len(edits) == 0 {
		err = errNoPersistence
	}
	return err
}

// AddPersistence macht aus einem fertig geschriebenen Live-Stick einen, der sich Daten merkt: Das Startmenü bekommt an
// Ort und Stelle den nötigen Parameter, dahinter kommt eine ext4-Partition. isoSize ist die Länge des Abbilds, size die
// gewünschte Größe (0 = der ganze Rest). Geliefert wird die wirkliche Größe.
func AddPersistence(d disk.Device, isoSize, size int64) (int64, error) {
	if d.SectorSize() != 512 {
		return 0, fmt.Errorf("Der Datenspeicher geht nur auf Sticks mit 512-Byte-Sektoren")
	}
	rw := sectorRW{d}
	f, err := fsx.OpenISO9660(rw, 0)
	if err != nil {
		return 0, err
	}
	list, err := f.List(false, nil)
	if err != nil {
		return 0, err
	}
	p := persistenceOf(list)
	if p == nil {
		return 0, errNoPersistence
	}
	edits, err := p.menuEdits(rw, f, list)
	if err != nil {
		return 0, err
	}
	if len(edits) == 0 {
		return 0, errNoPersistence
	}
	start := (isoSize + part.Align - 1) / part.Align * part.Align
	end := (d.Size() - part.Align) / part.Align * part.Align // Platz für die Sicherung der Tabelle
	if size > 0 && start+size < end {
		end = (start + size) / part.Align * part.Align
	}
	if end-start < MinPersistence || size > 0 && end-start < size/part.Align*part.Align {
		return 0, fmt.Errorf("Auf dem Stick ist zu wenig Platz für den Datenspeicher (frei nach dem System: %d MB)", (d.Size()-start)>>20)
	}
	// Erst formatieren, dann eintragen: Bricht es ab, sucht das System nicht nach einer halben Partition.
	if err := fsx.FormatExt4(rw, start, end-start, p.Label, p.Files); err != nil {
		return 0, err
	}
	if err := addAfterISO(d, start, end-start, "linux"); err != nil {
		return 0, err
	}
	for _, e := range edits {
		if _, err := rw.WriteAt(e.data, e.off); err != nil {
			return 0, err
		}
		back := make([]byte, len(e.data))
		if _, err := rw.ReadAt(back, e.off); err != nil || !bytes.Equal(back, e.data) {
			return 0, fmt.Errorf("Startmenü falsch zurückgelesen (Stick defekt?)")
		}
	}
	if err := d.Sync(); err != nil {
		return 0, err
	}
	_ = disk.RereadPartitions(d)
	return end - start, nil
}

// addAfterISO trägt die Partition hinter dem Abbild ein. Die Einträge des Abbilds bleiben, wie sie sind: Sie
// überlappen sich bei solchen Abbildern absichtlich, und manches BIOS startet nur mit genau diesem Aufbau.
func addAfterISO(d disk.Device, start, size int64, typ string) error {
	b, err := disk.ReadSectors(d, 0, 4096)
	if err != nil {
		return err
	}
	mbr := append([]byte{}, b[:512]...)
	le := binary.LittleEndian
	for i := 446; i < 510; i += 16 {
		if mbr[i+4] == 0xEE {
			t, err := part.Read(d)
			if err != nil {
				return err
			}
			if t.Kind != "gpt" {
				return fmt.Errorf("Die Partitionstabelle des Abbilds ist nicht lesbar")
			}
			t.DiskSectors = uint64(d.Size() / 512)
			if _, err := t.Add(start, size, typ, "fpt-daten"); err != nil {
				return err
			}
			if err := part.Write(d, t); err != nil {
				return err
			}
			le.PutUint32(mbr[i+12:], sectors32(d.Size()/512-1))
			return writeMBRSector(d, mbr)
		}
	}
	if mbr[510] != 0x55 || mbr[511] != 0xAA {
		return fmt.Errorf("Die Partitionstabelle des Abbilds ist nicht lesbar")
	}
	if (start+size)/512 > 1<<32-1 {
		return fmt.Errorf("Der Stick ist für diese Partitionstabelle zu groß (höchstens 2 TB)")
	}
	for i := 446; i < 510; i += 16 {
		if mbr[i+4] == 0 && le.Uint32(mbr[i+12:]) == 0 {
			id := byte(0x83)
			if typ == "fat32" {
				id = 0x0C
			}
			copy(mbr[i:], []byte{0, 0xFE, 0xFF, 0xFF, id, 0xFE, 0xFF, 0xFF})
			le.PutUint32(mbr[i+8:], uint32(start/512))
			le.PutUint32(mbr[i+12:], uint32(size/512))
			return writeMBRSector(d, mbr)
		}
	}
	return fmt.Errorf("In der Partitionstabelle des Abbilds ist kein Platz mehr")
}

func sectors32(n int64) uint32 {
	if n > 1<<32-1 {
		return 1<<32 - 1
	}
	return uint32(n)
}

func writeMBRSector(d disk.Device, mbr []byte) error {
	_, err := sectorRW{d}.WriteAt(mbr, 0)
	return err
}

// edit ersetzt Bytes an einer festen Stelle, die Länge bleibt gleich.
type edit struct {
	off  int64
	data []byte
}

// menuEdits sucht die Startmenüs und ihre Einträge in den Prüfsummenlisten.
func (p *Persistence) menuEdits(r fsx.ReaderAt, f *fsx.ISO9660, list []*fsx.FileEntry) ([]edit, error) {
	var out []edit
	type change struct{ old, new []byte }
	changed := map[string]change{}
	sums := map[string]*fsx.FileEntry{}
	for _, e := range list {
		path := "/" + strings.TrimPrefix(strings.ReplaceAll(e.Path, "\\", "/"), "/")
		low := strings.ToLower(path)
		if e.Dir || e.Size <= 0 || e.Size > 4<<20 {
			continue
		}
		if low == "/md5sum.txt" || low == "/sha256sum.txt" {
			sums[path] = e
			continue
		}
		if !strings.HasSuffix(low, ".cfg") || strings.HasSuffix(low, "/loopback.cfg") {
			continue
		}
		var b bytes.Buffer
		if err := f.Recover(e, &b); err != nil {
			return nil, err
		}
		text, n := p.menu(b.String())
		if n == 0 {
			continue
		}
		off, ok := f.Position(e)
		if !ok || int64(b.Len()) != e.Size || len(text) != b.Len() {
			return nil, fmt.Errorf("Startmenü %s lässt sich nicht anpassen", path)
		}
		changed[path] = change{append([]byte{}, b.Bytes()...), []byte(text)}
		out = append(out, edit{off, []byte(text)})
	}
	for path, e := range sums {
		off, ok := f.Position(e)
		if len(changed) == 0 || !ok {
			continue
		}
		var b bytes.Buffer
		if err := f.Recover(e, &b); err != nil {
			return nil, err
		}
		text, sum := b.String(), md5Hex
		if strings.Contains(strings.ToLower(path), "sha256") {
			sum = sha256Hex
		}
		for name, c := range changed {
			for _, sep := range []string{"  .", "  ", " *.", " *"} {
				n := name
				if !strings.HasSuffix(sep, ".") {
					n = strings.TrimPrefix(n, "/")
				}
				text = strings.Replace(text, sum(c.old)+sep+n+"\n", sum(c.new)+sep+n+"\n", 1)
			}
		}
		if text != b.String() {
			out = append(out, edit{off, []byte(text)})
		}
	}
	return out, nil
}

func md5Hex(b []byte) string    { s := md5.Sum(b); return hex.EncodeToString(s[:]) }
func sha256Hex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// menu setzt den Parameter in jede passende Startzeile. Der Platz kommt von „quiet“ und „splash“, die nur das
// Startbild betreffen; so bleibt die Datei gleich lang und das ISO unverändert.
func (p *Persistence) menu(text string) (string, int) {
	lines, n := strings.SplitAfter(text, "\n"), 0
	for i, line := range lines {
		body := strings.TrimRight(line, "\r\n")
		words := strings.Fields(body)
		if len(words) < 2 || !strings.Contains(body, p.kernel) {
			continue
		}
		switch strings.ToLower(words[0]) {
		case "linux", "linuxefi", "append":
		default:
			continue
		}
		if hasWord(words, p.keyword) {
			n++
			continue
		}
		indent := body[:strings.Index(body, words[0])]
		for _, drop := range []string{"", "splash", "quiet"} {
			words = without(words, drop)
			fit := indent + strings.Join(withParam(words, p.keyword), " ")
			if len(fit) <= len(body) {
				lines[i] = fit + strings.Repeat(" ", len(body)-len(fit)) + line[len(body):]
				n++
				break
			}
		}
	}
	return strings.Join(lines, ""), n
}

func hasWord(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

func without(words []string, drop string) []string {
	var out []string
	for _, w := range words {
		if w != drop {
			out = append(out, w)
		}
	}
	return out
}

// withParam fügt den Parameter vor „---“ ein, sonst am Ende.
func withParam(words []string, param string) []string {
	var out []string
	done := false
	for _, w := range words {
		if (w == "---" || w == "--") && !done {
			out, done = append(out, param), true
		}
		out = append(out, w)
	}
	if !done {
		out = append(out, param)
	}
	return out
}
