// Package vault erstellt und öffnet verschlüsselte Datei-Tresore: ein Ordner wird als tar gepackt und
// in einen LUKS2-Container (AES-256-XTS, Argon2id) gelegt. Der Tresor lässt sich mit fpt überall öffnen
// und unter Linux auch mit cryptsetup einbinden.
//
// Abstreitbarkeit (einfach): Mit einem zweiten Kennwort kann ein verborgener zweiter Tresor im selben
// Bereich liegen. Es ist KEIN vollwertiges verstecktes Volume wie bei VeraCrypt (zwei LUKS2-Köpfe sind
// für Fachleute erkennbar) – aber ohne das zweite Kennwort bleiben die verborgenen Daten unlesbar.
package vault

import (
	"archive/tar"
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
)

var fastForTest *fde.CreateOptions // in Tests gesetzt, um Argon2 zu beschleunigen

// SetFastKDF beschleunigt die Schlüsselableitung (nur für Tests).
func SetFastKDF(o *fde.CreateOptions) { fastForTest = o }

func kdf(label string) fde.CreateOptions {
	if fastForTest != nil {
		o := *fastForTest
		o.Label = label
		return o
	}
	return fde.CreateOptions{Label: label}
}

// ErrStopped: vom Benutzer abgebrochen.
var ErrStopped = errors.New("abgebrochen")

// packer packt Ordner in Tresore, ohne sie in den Arbeitsspeicher zu laden.
type packer struct {
	stop func() bool // nil: läuft immer durch
	skip []string    // eigene Zwischendateien, falls der Tresor im gepackten Ordner entsteht
}

func (p *packer) stopped() bool { return p.stop != nil && p.stop() }

// tarFolder packt einen Ordner (rekursiv) als tar. measure schreibt statt der Inhalte Nullen: für die Größe vorab.
func (p *packer) tarFolder(w io.Writer, dir string, measure bool) error {
	tw := tar.NewWriter(w)
	err := filepath.Walk(dir, func(name string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if p.stopped() {
			return ErrStopped
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil || rel == "." || p.own(fi) {
			return nil
		}
		h, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		if measure {
			_, err = io.CopyN(tw, zeros{}, fi.Size())
			return err
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func (p *packer) own(fi os.FileInfo) bool {
	for _, n := range p.skip {
		if st, err := os.Stat(n); err == nil && os.SameFile(st, fi) {
			return true
		}
	}
	return false
}

// size: So viele Bytes braucht der gepackte Ordner.
func (p *packer) size(dir string) (int64, error) {
	var n counter
	err := p.tarFolder(&n, dir, true)
	return int64(n), err
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 0
	}
	return len(b), nil
}

type counter int64

func (c *counter) Write(b []byte) (int, error) { *c += counter(len(b)); return len(b), nil }

func untar(r io.Reader, dir string) (n int, err error) {
	tr := tar.NewReader(r)
	nl := atomicfile.NewNachlauf()
	defer func() { // auch nach einem Fehler: was ganz ausgepackt ist, bekommt seinen Namen
		for _, f := range nl.Wait() {
			_ = os.Remove(f.Temp)
			n--
			if err == nil {
				err = f.Err
			}
		}
	}()
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return n, err
		}
		// Pfad-Sicherheit: kein Ausbruch aus dir
		clean := filepath.Clean("/" + h.Name)
		target := filepath.Join(dir, clean)
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) && target != filepath.Clean(dir) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return n, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return n, err
			}
			if err := untarFile(nl, tr, target); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// untarFile schreibt eine Datei neben target; den Namen bekommt sie, sobald sie ganz auf dem Datenträger liegt.
func untarFile(nl *atomicfile.Nachlauf, r io.Reader, target string) error {
	if nl.Taken(target) { // derselbe Name zweimal: die Reihenfolge muss stimmen
		for _, f := range nl.Wait() {
			return f.Err
		}
	}
	tmp := atomicfile.Temp(filepath.Dir(target))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp) // keine halbe Datei
		return atomicfile.Named(err, tmp, target)
	}
	nl.Replace(tmp, target)
	return nil
}

// Im Container stehen vorne 8 Byte Länge (Little Endian), dann das tar.
const headLen = 8

// blockSize: In so großen, ausgerichteten Stücken wird ver- und entschlüsselt.
const blockSize = 1 << 20

// volWriter schreibt fortlaufend ins Volume, höchstens bis end.
type volWriter struct {
	p        *packer
	v        *fde.Volume
	off, end int64
}

func (w *volWriter) Write(b []byte) (int, error) {
	if w.p.stopped() {
		return 0, ErrStopped
	}
	if w.off+int64(len(b)) > w.end {
		return 0, errChanged
	}
	n, err := w.v.WriteAt(b, w.off)
	w.off += int64(n)
	return n, err
}

var errChanged = errors.New("der Ordner hat sich während des Packens geändert – bitte noch einmal versuchen")

// fill packt dir in das Volume; size ist die vorab ermittelte Länge des tar.
func (p *packer) fill(v *fde.Volume, dir string, size int64) error {
	if err := disk.Grow(v, headLen+size); err != nil {
		return err
	}
	vw := &volWriter{p: p, v: v, end: headLen + size}
	w := bufio.NewWriterSize(vw, blockSize)
	var head [headLen]byte
	binary.LittleEndian.PutUint64(head[:], uint64(size))
	_, _ = w.Write(head[:])
	if err := p.tarFolder(w, dir, false); err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if vw.off != vw.end {
		return errChanged
	}
	return v.Sync()
}

// payload liefert das tar im Volume.
func (p *packer) payload(v *fde.Volume) (io.Reader, error) {
	var head [headLen]byte
	if _, err := v.ReadAt(head[:], 0); err != nil {
		return nil, err
	}
	n := int64(binary.LittleEndian.Uint64(head[:]))
	if n <= 0 || n > v.Size()-headLen {
		return nil, fmt.Errorf("Tresor beschädigt oder falsches Kennwort")
	}
	r := bufio.NewReaderSize(&volReader{p: p, r: io.NewSectionReader(v, 0, headLen+n)}, blockSize)
	_, err := r.Discard(headLen)
	return r, err
}

type volReader struct {
	p *packer
	r io.Reader
}

func (r *volReader) Read(b []byte) (int, error) {
	if r.p.stopped() {
		return 0, ErrStopped
	}
	return r.r.Read(b)
}

// Create legt einen Tresor an. hiddenDir/hiddenPw optional: zweiter, verborgener Tresor. Bei einem Fehler oder Abbruch
// (stop, darf nil sein) bleibt nichts Halbes liegen, und ein vorhandener Tresor gleichen Namens bleibt unberührt.
func Create(path, srcDir string, pw []byte, hiddenDir string, hiddenPw []byte, stop func() bool) error {
	p := &packer{stop: stop}
	size, err := p.size(srcDir)
	if err != nil {
		return err
	}
	var hidSize int64
	minSize := size + headLen + 1<<20
	if hiddenDir != "" {
		if hidSize, err = p.size(hiddenDir); err != nil {
			return err
		}
		// zweiter Container beginnt bei hiddenOffset und braucht 16 MiB Kopf + Nutzdaten
		minSize = hiddenOffset(size) + hidSize + headLen + 1<<20
	}
	return atomicfile.Create(path, func(tmp string) error {
		p.skip = []string{tmp, tmp + ".hid"}
		if err := p.create(tmp, srcDir, pw, "fpt-vault", size, minSize); err != nil {
			return err
		}
		if hiddenDir == "" {
			return nil
		}
		return p.addHidden(tmp, hiddenDir, hiddenPw, hidSize, hiddenOffset(size))
	})
}

func (p *packer) create(path, dir string, pw []byte, label string, size, minSize int64) error {
	o := kdf(label)
	o.MinSize = minSize
	v, err := fde.CreateLUKS2(path, pw, o)
	if err != nil {
		return err
	}
	err = p.fill(v, dir, size)
	if cerr := v.Close(); err == nil {
		err = cerr
	}
	return err
}

// Open öffnet einen Tresor und entpackt ihn nach destDir. Es wird zuerst der sichtbare, dann der
// verborgene Tresor mit dem Kennwort versucht.
func Open(path string, pw []byte, destDir string, stop func() bool) (n int, hidden bool, err error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, false, err
	}
	p := &packer{stop: stop}
	for _, hidden := range []bool{false, true} {
		v, err := openVol(path, pw, hidden)
		if err != nil {
			continue
		}
		defer v.Close()
		if r, err := p.payload(v); err == nil {
			n, err := untar(r, destDir)
			return n, hidden, err
		}
	}
	return 0, false, fmt.Errorf("Tresor lässt sich mit diesem Kennwort nicht öffnen")
}

// hiddenOffset wählt den Beginn des verborgenen Tresors (hinter dem sichtbaren Nutzbereich, auf 4 MiB
// ausgerichtet).
func hiddenOffset(visibleLen int64) int64 {
	const dataOff = 16 << 20 // luksDataOffset
	region := visibleLen + headLen + (1 << 20)
	off := dataOff + ((region + (4<<20 - 1)) &^ (4<<20 - 1))
	return off
}

// addHidden baut einen zweiten LUKS2-Container (eigenes Kennwort) und schreibt ihn ab off in die Tresordatei. Beim
// Öffnen wird er an seinem Kopf wiedergefunden.
func (p *packer) addHidden(path, dir string, pw []byte, size, off int64) error {
	tmp := path + ".hid"
	defer os.Remove(tmp)
	if err := p.create(tmp, dir, pw, "fpt-vault-hidden", size, size+headLen+1<<20); err != nil {
		return err
	}
	in, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if ost, err := out.Stat(); err != nil || off+st.Size() > ost.Size() {
		return fmt.Errorf("Tresordatei zu klein für den verborgenen Teil")
	}
	if _, err := out.Seek(off, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.CopyBuffer(struct{ io.Writer }{out}, &volReader{p: p, r: in}, make([]byte, blockSize)); err != nil {
		return err
	}
	return out.Sync()
}

// openVol öffnet den Container an Offset 0 (sichtbar) oder am zweiten LUKS-Kopf (verborgen).
func openVol(path string, pw []byte, hidden bool) (*fde.Volume, error) {
	d, err := disk.Open(path, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	off := int64(0)
	if hidden {
		off, err = secondLUKS(path)
		if err != nil {
			d.Close()
			return nil, err
		}
	}
	v, err := fde.OpenLUKS(d, off, pw)
	if err != nil {
		d.Close()
		return nil, err
	}
	return v, nil
}

// secondLUKS findet den Offset des zweiten LUKS-Primärkopfes (verborgener Tresor).
func secondLUKS(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	magic := []byte("LUKS\xba\xbe")
	buf := make([]byte, 1<<20)
	var pos int64
	for {
		n, err := f.ReadAt(buf, pos)
		if n > 0 {
			// erste 6 Byte bei pos==0 (sichtbarer Kopf) überspringen
			start := 0
			if pos == 0 {
				start = 1
			}
			if i := bytes.Index(buf[start:n], magic); i >= 0 {
				return pos + int64(start+i), nil
			}
		}
		if err != nil || n < len(buf) {
			break
		}
		pos += int64(n) - int64(len(magic))
	}
	return 0, fmt.Errorf("kein verborgener Tresor gefunden")
}
