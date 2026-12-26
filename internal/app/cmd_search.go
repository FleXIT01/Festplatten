package app

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "search", aliases: []string{"suchen", "grep"}, group: "Datenrettung",
		short: "Stichwort oder Bytefolge in einem Laufwerk/Image suchen (forensische Suche)",
		usage: `search QUELLE MUSTER [--hex] [--ignore-case] [--utf16] [--max 100] [--context 32] [--start 0] [--end 0]
       Durchsucht Rohdaten nach Text (Standard), einer Hex-Folge (--hex, z. B. 504b0304) oder beidem als
       UTF-16 (--utf16, für Windows). Meldet Fundstellen mit Offset und Umgebung – auch in freiem Speicher
       und gelöschten Bereichen.`,
		run: cmdSearch})
}

// searchPatterns: die gesuchten Bytefolgen und ihre Bezeichnung.
func searchPatterns(text string, asHex, utf16le bool) (pats [][]byte, label []string, err error) {
	if asHex {
		b, err := hex.DecodeString(strings.ReplaceAll(text, " ", ""))
		if err != nil || len(b) == 0 {
			return nil, nil, fmt.Errorf("ungültige Hex-Folge %q", text)
		}
		return [][]byte{b}, []string{"hex"}, nil
	}
	pats, label = [][]byte{[]byte(text)}, []string{"text"}
	if utf16le {
		u := utf16.Encode([]rune(text))
		b := make([]byte, len(u)*2)
		for i, r := range u {
			b[i*2], b[i*2+1] = byte(r), byte(r>>8)
		}
		pats, label = append(pats, b), append(label, "utf16")
	}
	return pats, label, nil
}

// readOrZero liest b ab off; was sich auch sektorweise nicht lesen lässt, wird zu Nullen.
func readOrZero(d disk.Device, b []byte, off int64) {
	if disk.ReadFull(d, b, off) == nil {
		return
	}
	ss := d.SectorSize()
	for s := 0; s < len(b); s += ss {
		part := b[s:]
		if len(part) > ss {
			part = part[:ss]
		}
		if disk.ReadFull(d, part, off+int64(s)) != nil {
			for k := range part {
				part[k] = 0
			}
		}
	}
}

func cmdSearch(args []string) error {
	c := find("search")
	fs := flags(c)
	asHex := fs.Bool("hex", false, "Muster ist eine Hex-Folge")
	ic := fs.Bool("ignore-case", false, "Groß-/Kleinschreibung ignorieren (nur Text)")
	u16 := fs.Bool("utf16", false, "auch als UTF-16LE suchen (Windows-Text)")
	max := fs.Int("max", 100, "höchstens so viele Fundstellen")
	ctx := fs.Int("context", 32, "Bytes Umgebung je Fund")
	startS := fs.String("start", "0", "Startoffset (Bytes)")
	endS := fs.String("end", "0", "Endoffset (0 = Laufwerksende)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	start, err := ui.ParseSize(*startS)
	if err != nil {
		return err
	}
	end, err := ui.ParseSize(*endS)
	if err != nil {
		return err
	}
	d, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer d.Close()
	if end <= 0 || end > d.Size() {
		end = d.Size()
	}
	fold := *ic && !*asHex
	pats, label, err := searchPatterns(pos[1], *asHex, *u16)
	if err != nil {
		return err
	}
	if fold {
		for i := range pats {
			pats[i] = bytes.ToLower(pats[i])
		}
	}

	ui.Header(ui.Tf("Suche in %s", pos[0]))
	const chunk = 8 << 20
	overlap := int64(64)
	for i := range pats {
		if int64(len(pats[i])) > overlap {
			overlap = int64(len(pats[i]))
		}
	}
	buf := disk.AlignedBuf(chunk + int(overlap))
	found := 0
	p := ui.NewProgress("Durchsuche", end-start)
	for base := start; base < end && found < *max; base += chunk {
		if stopped() {
			break
		}
		n := int64(chunk) + overlap
		if base+n > end {
			n = end - base
		}
		b := buf[:n]
		readOrZero(d, b, base)
		hay := b
		if fold {
			hay = bytes.ToLower(append([]byte(nil), b...))
		}
		for i, pat := range pats {
			from := 0
			for found < *max {
				j := bytes.Index(hay[from:], pat)
				if j < 0 {
					break
				}
				abs := base + int64(from+j)
				from += j + 1
				if int64(from-1) >= int64(chunk) { // Überlappung: erst im nächsten Block zählen
					break
				}
				found++
				printHit(d, abs, len(pat), label[i], int64(*ctx))
			}
		}
		p.Set(base + n - start - overlap)
	}
	p.Finish()
	if stopped() {
		return fmt.Errorf("abgebrochen – %d Fundstelle(n) bis dahin, der Rest ist nicht durchsucht", found)
	}
	if found == 0 {
		ui.Info("Keine Fundstelle.")
	} else {
		ui.OK("%d Fundstelle(n)%s", found, map[bool]string{true: " (Obergrenze erreicht – mit --max erhöhen)", false: ""}[found >= *max])
	}
	return nil
}

func printHit(d disk.Device, off int64, patLen int, kind string, ctx int64) {
	from := off - ctx
	if from < 0 {
		from = 0
	}
	b := make([]byte, int64(patLen)+2*ctx)
	nn, _ := d.ReadAt(b, from)
	b = b[:nn]
	var printable strings.Builder
	for _, c := range b {
		if c >= 32 && c < 127 {
			printable.WriteByte(c)
		} else {
			printable.WriteByte('.')
		}
	}
	ui.Printf("  @ %d (0x%X) [%s]  %s\n", off, off, kind, printable.String())
}
