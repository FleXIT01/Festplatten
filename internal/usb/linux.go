package usb

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/ordered"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// wipeLen: so viel wird am Stick-Ende bzw. hinter dem Abbild genullt (GPT-Sicherung,
// alte Dateisystem-Kennungen).
const wipeLen = 1 << 20

// WriteOptions steuern WriteStream.
type WriteOptions struct {
	Size     int64 // entpackte Größe, falls bekannt (≤ 0: unbekannt)
	Verify   bool
	Progress *ui.Progress
	// WantSHA256: erwartete SHA-256 des entpackten Abbilds (optional, z. B. „extract_sha256“
	// von Raspberry Pi); stimmt sie nicht, ist das ein Fehler.
	WantSHA256 string
	Stop       *int32
}

// WriteStream schreibt ein (bereits entpacktes) Abbild aus r 1:1 auf den Stick und sorgt dafür,
// dass er danach sauber erkannt wird:
//   - vorher wird das letzte MiB des Sticks genullt – dort liegt die GPT-Sicherung einer
//     früheren Nutzung, die Firmware und Betriebssysteme sonst für eine beschädigte
//     Partitionstabelle halten;
//   - nachher wird 1 MiB hinter dem Abbild genullt, damit keine alten Dateisystem-Kennungen
//     direkt anschließen (wichtig für Abbilder, die beim ersten Start die Partition vergrößern);
//   - dann wird der Cache geleert, das Abbild vollständig zurückgelesen und verglichen und
//     das Betriebssystem liest die neue Partitionstabelle ein.
func WriteStream(r io.Reader, dst disk.Device, o WriteOptions) (*imaging.Result, error) {
	devSize := dst.Size()
	if o.Size > 0 && !dst.IsFile() && o.Size > devSize {
		return nil, fmt.Errorf("das Abbild (%s) ist größer als der Stick (%s)", ui.SI(o.Size), ui.SI(devSize))
	}
	ss := dst.SectorSize()
	if ss <= 0 {
		ss = 512
	}
	if err := zeroRange(dst, devSize-wipeLen, wipeLen, ss); err != nil {
		return nil, fmt.Errorf("Ende des Sticks löschen: %v", err)
	}
	if o.Progress != nil && o.Size > 0 {
		o.Progress.Reset("Schreibe Abbild", o.Size)
	}
	t0 := time.Now()
	off, sum, err := copyToStick(r, dst, o, ss)
	if err != nil {
		return nil, err
	}
	if off == 0 {
		return nil, fmt.Errorf("das Abbild ist leer")
	}
	if o.Size > 0 && off != o.Size {
		return nil, fmt.Errorf("Abbild unvollständig: %s statt %s", ui.SI(off), ui.SI(o.Size))
	}
	// Hinter dem Abbild nullen (ab der nächsten Sektorgrenze).
	after := (off + int64(ss) - 1) / int64(ss) * int64(ss)
	if dst.IsFile() {
		after = off
	}
	if n := devSize - after; n > 0 {
		if n > wipeLen {
			n = wipeLen
		}
		if err := zeroRange(dst, after, n, ss); err != nil {
			return nil, fmt.Errorf("hinter dem Abbild löschen: %v", err)
		}
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res := &imaging.Result{Bytes: off, SHA256: sum, Elapsed: time.Since(t0)}
	if o.WantSHA256 != "" && !strings.EqualFold(o.WantSHA256, res.SHA256) {
		return res, fmt.Errorf("Prüfsumme des entpackten Abbilds stimmt nicht (erwartet %s, erhalten %s)", o.WantSHA256, res.SHA256)
	}
	if o.Verify {
		if err := verifyStick(dst, res, streamBlock, o); err != nil {
			return res, err
		}
	}
	_ = disk.RereadPartitions(dst)
	return res, nil
}

const streamBlock = 4 << 20

type streamChunk struct {
	buf []byte
	n   int
}

// copyToStick liest, rechnet die SHA-256 und schreibt gleichzeitig: Der Stick wartet nicht auf das Entpacken oder
// Herunterladen und umgekehrt.
func copyToStick(r io.Reader, dst disk.Device, o WriteOptions, ss int) (off int64, sum string, err error) {
	h := sha256.New()
	free := sync.Pool{New: func() interface{} { return disk.AlignedBuf(streamBlock) }}
	stopped := func() bool { return o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 }
	read := func(emit func(streamChunk) bool) error {
		for {
			if stopped() {
				return fmt.Errorf("abgebrochen")
			}
			c := streamChunk{buf: free.Get().([]byte)}
			var rerr error
			c.n, rerr = io.ReadFull(r, c.buf)
			end := rerr == io.EOF || rerr == io.ErrUnexpectedEOF
			if rerr != nil && !end {
				return fmt.Errorf("Abbild lesen: %v", rerr)
			}
			if c.n > 0 && !emit(c) || end {
				return nil
			}
		}
	}
	hash := func() func(streamChunk) streamChunk { // genau ein Arbeiter: der Reihe nach
		return func(c streamChunk) streamChunk {
			h.Write(c.buf[:c.n])
			return c
		}
	}
	write := func(c streamChunk) error {
		if stopped() {
			return fmt.Errorf("abgebrochen")
		}
		if !dst.IsFile() && off+int64(c.n) > dst.Size() {
			return fmt.Errorf("das Abbild ist größer als der Stick (%s) – bitte einen größeren Stick nehmen", ui.SI(dst.Size()))
		}
		w := c.n
		if !dst.IsFile() && w%ss != 0 {
			w = (w + ss - 1) / ss * ss
			for i := c.n; i < w; i++ {
				c.buf[i] = 0
			}
		}
		if _, err := dst.WriteAt(c.buf[:w], off); err != nil {
			return fmt.Errorf("Schreibfehler bei %s: %v", ui.SI(off), err)
		}
		off += int64(c.n)
		free.Put(c.buf)
		if o.Progress != nil {
			o.Progress.Set(off)
		}
		return nil
	}
	if err := ordered.Run(1, read, hash, write); err != nil {
		return off, "", err
	}
	return off, hex.EncodeToString(h.Sum(nil)), nil
}

// verifyStick liest das Geschriebene am Cache vorbei zurück und vergleicht es.
func verifyStick(dst disk.Device, res *imaging.Result, bs int, o WriteOptions) error {
	if err := disk.FlushCache(dst); err != nil {
		return fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
	}
	if o.Progress != nil {
		o.Progress.Reset("Verifikation", res.Bytes)
	}
	vh, err := imaging.HashDevice(dst, res.Bytes, bs, o.Progress, o.Stop)
	if err != nil {
		return err
	}
	res.VerifyHash, res.Verified = vh, vh == res.SHA256
	if !res.Verified {
		return fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN – der Stick liefert andere Daten zurück, als geschrieben wurden (Stick defekt oder gefälscht?)")
	}
	return nil
}

// zeroRange nullt n Bytes ab off (auf Sektorgrenzen gerundet, innerhalb des Geräts).
func zeroRange(d disk.Device, off, n int64, ss int) error {
	if off < 0 {
		n += off
		off = 0
	}
	start := off / int64(ss) * int64(ss)
	end := (off + n + int64(ss) - 1) / int64(ss) * int64(ss)
	if sz := d.Size(); end > sz {
		end = sz / int64(ss) * int64(ss)
	}
	if end <= start {
		return nil
	}
	z := disk.AlignedBuf(int(end - start))
	for i := range z {
		z[i] = 0
	}
	_, err := d.WriteAt(z, start)
	return err
}

// ResetOptions: Name, Dateisystem (fat32, exfat, ext4) und Partitionsschema (mbr, gpt) eines Datensticks.
type ResetOptions struct{ Label, FS, Scheme string }

// Check prüft die Wahl, bevor der Stick gelöscht wird.
func (o ResetOptions) Check(size int64) error {
	max := map[string]int{"fat32": 11, "exfat": 11, "ext4": 16}[o.FS]
	if max == 0 {
		return fmt.Errorf("Dateisystem %q geht hier nicht. Möglich sind: fat32, exfat, ext4", o.FS)
	}
	if o.Scheme != "mbr" && o.Scheme != "gpt" {
		return fmt.Errorf("--scheme: mbr oder gpt")
	}
	if len([]rune(o.Label)) > max || o.FS == "ext4" && len(o.Label) > max {
		return fmt.Errorf("Der Name darf bei %s höchstens %d Zeichen haben", o.FS, max)
	}
	if o.Scheme == "mbr" && size > 2<<40 {
		return fmt.Errorf("Über 2 TB geht nur GPT")
	}
	if size < 70<<20 {
		return fmt.Errorf("der Stick ist mit %s zu klein", ui.SI(size))
	}
	return nil
}

// Reset macht aus einem Stick wieder einen normalen Datenstick mit FAT32 – lesbar unter Windows, macOS, Linux und auf
// Fernsehern/Autoradios.
func Reset(d disk.Device, label string) (int64, error) {
	return ResetAs(d, ResetOptions{Label: label, FS: "fat32", Scheme: "mbr"})
}

// ResetAs löscht alte Signaturen am Anfang und Ende (auch GPT-Sicherung, ISO-Kennung) und legt eine Partition über den
// ganzen Stick an.
func ResetAs(d disk.Device, o ResetOptions) (int64, error) { return resetWith(d, o, nil) }

// resetWith füllt die neue Partition mit fill (nil: bleibt leer), bevor die Tabelle sie dem System zeigt.
func resetWith(d disk.Device, o ResetOptions, fill func(off int64) error) (int64, error) {
	ss := d.SectorSize()
	if ss <= 0 {
		ss = 512
	}
	if err := o.Check(d.Size()); err != nil {
		return 0, err
	}
	// Anfang großzügig (ISO-Kennung liegt bei 32 KiB, hybride Abbilder bis einige MiB)
	if err := zeroRange(d, 0, 8*wipeLen, ss); err != nil {
		return 0, err
	}
	if err := zeroRange(d, d.Size()-wipeLen, wipeLen, ss); err != nil {
		return 0, err
	}
	t := part.NewTable(d, o.Scheme)
	typ := map[string]string{"fat32": "fat32", "exfat": "exfat", "ext4": "linux"}[o.FS]
	if o.Scheme == "gpt" && typ != "linux" {
		typ = "windows"
	}
	p, err := t.Add(0, 0, typ, "")
	if err != nil {
		return 0, err
	}
	if err := part.Blank(d, t); err != nil {
		return 0, err
	}
	pss := int64(t.SectorSize)
	off, size := int64(p.StartLBA)*pss, int64(p.Sectors())*pss
	switch o.FS {
	case "fat32":
		err = fsx.FormatFAT32(d, off, size, int(pss), o.Label, uint32(p.StartLBA))
	case "exfat":
		err = fsx.FormatExFAT(d, off, size, int(pss), o.Label, p.StartLBA)
	case "ext4":
		err = fsx.FormatExt4(sectorRW{d}, off, size, o.Label, nil)
	}
	if err == nil && fill != nil {
		err = fill(off)
	}
	if err != nil {
		return 0, err
	}
	return off, part.Write(d, t)
}

// WriteArchive legt einen FAT32-Stick an und entpackt ein tar-Archiv (bereits entpackt aus
// gz/xz …) darauf – für Systeme, die als Dateisammlung statt als Abbild kommen (z. B. Alpine
// für den Raspberry Pi). Symbolische Links kennt FAT nicht; sie werden gezählt und übersprungen.
func WriteArchive(r io.Reader, d disk.Device, label string, p *ui.Progress) (files int, skipped int, err error) {
	_, err = resetWith(d, ResetOptions{Label: label, FS: "fat32", Scheme: "mbr"}, func(off int64) error {
		files, skipped, err = unpackTar(r, d, off, p)
		return err
	})
	return files, skipped, err
}

func unpackTar(r io.Reader, d disk.Device, off int64, p *ui.Progress) (files int, skipped int, err error) {
	w, err := fsx.NewFATWriter(sectorRW{d}, off)
	if err != nil {
		return 0, 0, err
	}
	tr := tar.NewReader(r)
	for {
		hd, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return files, skipped, fmt.Errorf("Archiv lesen: %v", err)
		}
		name := path.Clean("/" + strings.TrimPrefix(hd.Name, "./"))
		if name == "/" {
			continue
		}
		switch hd.Typeflag {
		case tar.TypeDir:
			if err := w.Mkdir(name); err != nil {
				return files, skipped, err
			}
		case tar.TypeReg:
			if err := w.WriteFile(name, tr, hd.Size); err != nil {
				return files, skipped, err
			}
			files++
			if p != nil {
				p.Add(hd.Size)
			}
		default:
			skipped++
		}
	}
	if err := w.Close(); err != nil {
		return files, skipped, err
	}
	if files == 0 {
		return 0, skipped, fmt.Errorf("das Archiv enthält keine Dateien")
	}
	return files, skipped, nil
}
