// Package zipaes schreibt und liest ZIP-Dateien mit AES-256 nach der WinZip-Spezifikation (AE-1/AE-2) –
// zu öffnen mit 7-Zip, WinRAR, WinZip, Keka usw. Dateinamen und Größen bleiben in ZIP immer sichtbar.
package zipaes

import (
	"archive/zip"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/cp850"
	"github.com/flexit01/festplatten/internal/crypt"
)

const (
	method   = 99     // „AES-verschlüsselt“; das eigentliche Verfahren steht im Zusatzfeld
	extraID  = 0x9901 // Zusatzfeld „AE“
	macLen   = 10
	kdfRound = 1000 // von der Spezifikation fest vorgegeben
)

// ErrPassword: falsches Kennwort.
var ErrPassword = errors.New("falsches Kennwort")

func keys(pw, salt []byte, n int) (enc, mac, check []byte) {
	k := crypt.PBKDF2(sha1.New, pw, salt, kdfRound, 2*n+2)
	return k[:n], k[n : 2*n], k[2*n:]
}

// ctr ist AES-CTR mit little-endian-Zähler ab 1 (Besonderheit von WinZip).
type ctr struct {
	b       cipher.Block
	n       uint64
	in, out [aes.BlockSize]byte
	pos     int
}

func newCTR(key []byte) (*ctr, error) {
	b, err := aes.NewCipher(key)
	return &ctr{b: b, pos: aes.BlockSize}, err
}

func (c *ctr) xor(p []byte) {
	for i := range p {
		if c.pos == aes.BlockSize {
			c.n++
			binary.LittleEndian.PutUint64(c.in[:], c.n)
			c.b.Encrypt(c.out[:], c.in[:])
			c.pos = 0
		}
		p[i] ^= c.out[c.pos]
		c.pos++
	}
}

// encWriter verschlüsselt, was hindurchfließt, und zählt mit.
type encWriter struct {
	w   io.Writer
	c   *ctr
	mac hash.Hash
	n   uint64
	buf []byte
}

func (e *encWriter) Write(p []byte) (int, error) {
	e.buf = append(e.buf[:0], p...)
	e.c.xor(e.buf)
	e.mac.Write(e.buf)
	e.n += uint64(len(p))
	return e.w.Write(e.buf)
}

// Options steuert Create.
type Options struct {
	Progress func(n int64)              // gelesene Bytes
	Stop     func() bool                // Abbruch gewünscht
	Skip     func(name string, e error) // Eintrag übersprungen (keine normale Datei)
}

// Create packt Dateien und Ordner verschlüsselt nach out. Entsteht unter einem Zwischennamen und wird erst am
// Ende umbenannt; bei einem Fehler bleibt nichts Halbes liegen. Liefert die Anzahl der Dateien.
func Create(out string, srcs []string, pw []byte, o Options) (files int, err error) {
	if len(pw) == 0 {
		return 0, errors.New("kein Kennwort angegeben")
	}
	tmp, err := os.CreateTemp(filepath.Dir(out), ".fpt-zip-*")
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	own, err := tmp.Stat()
	if err != nil {
		return 0, err
	}
	zw := zip.NewWriter(tmp)
	seen := map[string]bool{}
	for _, src := range srcs {
		src = filepath.Clean(src)
		abs, err := filepath.Abs(src)
		if err != nil {
			return files, err
		}
		root := filepath.Base(abs)
		if root == string(filepath.Separator) || strings.HasSuffix(root, `\`) || root == "." {
			root = "Laufwerk"
		}
		for base, i := root, 2; seen[root]; i++ { // zwei gleichnamige Quellen
			root = fmt.Sprintf("%s (%d)", base, i)
		}
		seen[root] = true
		err = filepath.Walk(abs, func(p string, fi os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if o.Stop != nil && o.Stop() {
				return errors.New("abgebrochen")
			}
			if os.SameFile(fi, own) {
				return nil
			}
			if old, e := os.Stat(out); e == nil && os.SameFile(fi, old) { // frühere Fassung derselben ZIP-Datei
				return nil
			}
			rel, err := filepath.Rel(abs, p)
			if err != nil {
				return err
			}
			name := path.Join(root, filepath.ToSlash(rel))
			if fi.IsDir() {
				h := &zip.FileHeader{Name: name + "/", Flags: 0x800}
				h.SetMode(fi.Mode())
				setTime(h, fi.ModTime())
				_, err := zw.CreateRaw(h)
				return err
			}
			if !fi.Mode().IsRegular() {
				if o.Skip != nil {
					o.Skip(p, errors.New("Verknüpfung oder Sonderdatei"))
				}
				return nil
			}
			files++
			return add(zw, name, p, fi, pw, o)
		})
		if err != nil {
			var pe *os.PathError
			if errors.As(err, &pe) {
				err = named(pe.Path, pe.Err)
			}
			return files, err
		}
	}
	if err = zw.Close(); err != nil {
		return files, err
	}
	if err = tmp.Sync(); err != nil {
		return files, err
	}
	if err = tmp.Close(); err != nil {
		return files, err
	}
	err = os.Rename(tmp.Name(), out)
	return files, err
}

// setTime schreibt die Ortszeit ins DOS-Feld (CreateRaw übernimmt den Kopf unverändert).
func setTime(h *zip.FileHeader, t time.Time) {
	t = t.Local()
	if t.Year() < 1980 {
		t = time.Date(1980, 1, 1, 0, 0, 0, 0, time.Local)
	}
	h.ModifiedDate = uint16(t.Day() + int(t.Month())<<5 + (t.Year()-1980)<<9)
	h.ModifiedTime = uint16(t.Second()/2 + t.Minute()<<5 + t.Hour()<<11)
}

func add(zw *zip.Writer, name, p string, fi os.FileInfo, pw []byte, o Options) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	ek, mk, check := keys(pw, salt, 32)
	h := &zip.FileHeader{Name: name, Method: method, Flags: 0x1 | 0x8 | 0x800, // verschlüsselt, Größen dahinter, UTF-8
		Extra: []byte{0x01, 0x99, 7, 0, 2, 0, 'A', 'E', 3, byte(zip.Deflate), 0}} // AE-2 (ohne CRC), AES-256
	h.SetMode(fi.Mode())
	setTime(h, fi.ModTime())
	h.CreatorVersion = h.CreatorVersion&0xff00 | 51
	h.ReaderVersion = 51
	if fi.Size() >= 0xF0000000 { // Größe steht erst nachher fest; ZIP64 trotzdem gleich ankündigen
		h.UncompressedSize64 = uint64(fi.Size())
	}
	w, err := zw.CreateRaw(h)
	if err != nil {
		return err
	}
	if _, err := w.Write(append(salt, check...)); err != nil {
		return err
	}
	c, err := newCTR(ek)
	if err != nil {
		return err
	}
	e := &encWriter{w: w, c: c, mac: hmac.New(sha1.New, mk)}
	d, err := flate.NewWriter(e, flate.DefaultCompression)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	var n int64
	for {
		k, err := f.Read(buf)
		if k > 0 {
			if _, err := d.Write(buf[:k]); err != nil {
				return err
			}
			n += int64(k)
			if o.Progress != nil {
				o.Progress(int64(k))
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if o.Stop != nil && o.Stop() {
			return errors.New("abgebrochen")
		}
	}
	if err := d.Close(); err != nil {
		return err
	}
	if _, err := w.Write(e.mac.Sum(nil)[:macLen]); err != nil {
		return err
	}
	h.UncompressedSize64 = uint64(n)
	h.CompressedSize64 = e.n + uint64(len(salt)+len(check)+macLen)
	h.UncompressedSize, h.CompressedSize = clip(h.UncompressedSize64), clip(h.CompressedSize64)
	return nil
}

// named setzt den Dateinamen in Anführungszeichen vor die Meldung (Fehlerberichte lassen ihn dann weg).
func named(name string, err error) error {
	if errors.Is(err, ErrPassword) {
		return err
	}
	return fmt.Errorf("„%s“: %w", name, err)
}

func clip(n uint64) uint32 {
	if n > 0xFFFFFFFF {
		return 0xFFFFFFFF
	}
	return uint32(n)
}

// Encrypted meldet, ob die ZIP-Datei AES-verschlüsselte Einträge hat.
func Encrypted(p string) bool {
	r, err := openZip(p)
	if err != nil {
		return false
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Method == method {
			return true
		}
	}
	return false
}

// Extract entpackt nach dir (auch unverschlüsselte Einträge). Vorhandene Dateien werden nicht überschrieben;
// Einträge, die aus dir hinausführen würden, sind ein Fehler.
func Extract(p, dir string, pw []byte, o Options) (files int, err error) {
	r, err := openZip(p)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	nl := atomicfile.NewNachlauf()
	defer func() { // auch nach einem Fehler: was ganz ausgepackt ist, bekommt seinen Namen
		for _, f := range nl.Wait() {
			_ = os.Remove(f.Temp)
			files--
			if err == nil {
				err = f.Err
			}
		}
	}()
	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		clean := path.Clean("/" + name)[1:]
		if clean == "" {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.Contains("/"+name+"/", "/../") || strings.ContainsAny(clean, ":\x00") && filepath.Separator == '\\' {
			return files, fmt.Errorf("unsicherer Name in der ZIP-Datei: %q", f.Name)
		}
		dst := filepath.Join(dir, filepath.FromSlash(clean))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return files, err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			if o.Skip != nil {
				o.Skip(f.Name, errors.New("Verknüpfung oder Sonderdatei"))
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return files, err
		}
		if err := extract(nl, f, dst, pw, o); err != nil {
			return files, named(f.Name, err)
		}
		files++
	}
	return files, nil
}

func extract(nl *atomicfile.Nachlauf, f *zip.File, dst string, pw []byte, o Options) (err error) {
	if _, serr := os.Lstat(dst); serr == nil || nl.Taken(dst) {
		return &os.PathError{Op: "open", Path: dst, Err: os.ErrExist}
	}
	tmp := atomicfile.Temp(filepath.Dir(dst))
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(tmp)
			err = atomicfile.Named(err, tmp, dst)
			return
		}
		os.Chtimes(tmp, time.Now(), f.Modified)
		nl.Commit(tmp, dst)
	}()
	return decode(f, &countWriter{w: out, o: o}, pw)
}

// Verify liest und entschlüsselt alle Dateien und vergleicht die Prüfsummen, ohne etwas zu schreiben.
func Verify(p string, pw []byte, o Options) (files int, err error) {
	r, err := openZip(p)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	for _, f := range r.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if err := decode(f, &countWriter{w: io.Discard, o: o}, pw); err != nil {
			return files, named(f.Name, err)
		}
		files++
	}
	return files, nil
}

// decode schreibt den Inhalt eines Eintrags entschlüsselt und geprüft nach w.
func decode(f *zip.File, w io.Writer, pw []byte) error {
	if f.Method != method {
		if f.Flags&1 != 0 {
			return errors.New("altes ZIP-Kennwortverfahren (ZipCrypto) wird nicht unterstützt")
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		_, err = io.Copy(w, r)
		return err
	}
	ver, strength, actual, ok := aesExtra(f.Extra)
	if !ok || strength < 1 || strength > 3 {
		return errors.New("beschädigte AES-Angaben")
	}
	kn := 8 + 8*int(strength) // 16, 24, 32 Byte
	raw, err := f.OpenRaw()
	if err != nil {
		return err
	}
	head := make([]byte, kn/2+2)
	n := int64(f.CompressedSize64) - int64(len(head)) - macLen
	if n < 0 {
		return errors.New("beschädigter Eintrag")
	}
	if _, err := io.ReadFull(raw, head); err != nil {
		return err
	}
	ek, mk, check := keys(pw, head[:kn/2], kn)
	if subtle.ConstantTimeCompare(check, head[kn/2:]) != 1 {
		return ErrPassword
	}
	c, err := newCTR(ek)
	if err != nil {
		return err
	}
	dec := &decReader{r: io.LimitReader(raw, n), c: c, mac: hmac.New(sha1.New, mk)}
	sum := crc32.NewIEEE()
	var plain io.Reader = dec
	switch actual {
	case zip.Store:
	case zip.Deflate:
		fr := flate.NewReader(dec)
		defer fr.Close()
		plain = fr
	default:
		return fmt.Errorf("Packverfahren %d wird nicht unterstützt", actual)
	}
	if _, err := io.Copy(io.MultiWriter(w, sum), plain); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, dec); err != nil {
		return err
	}
	tag := make([]byte, macLen)
	if _, err := io.ReadFull(raw, tag); err != nil {
		return err
	}
	if !hmac.Equal(tag, dec.mac.Sum(nil)[:macLen]) || ver == 1 && sum.Sum32() != f.CRC32 {
		return errors.New("Prüfsumme falsch – Datei beschädigt oder verändert")
	}
	return nil
}

type countWriter struct {
	w io.Writer
	o Options
}

func (c *countWriter) Write(p []byte) (int, error) {
	if c.o.Stop != nil && c.o.Stop() {
		return 0, errors.New("abgebrochen")
	}
	n, err := c.w.Write(p)
	if c.o.Progress != nil {
		c.o.Progress(int64(n))
	}
	return n, err
}

type decReader struct {
	r   io.Reader
	c   *ctr
	mac hash.Hash
}

func (d *decReader) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	d.mac.Write(p[:n])
	d.c.xor(p[:n])
	return n, err
}

func aesExtra(b []byte) (ver uint16, strength byte, actual uint16, ok bool) {
	for len(b) >= 4 {
		id, n := binary.LittleEndian.Uint16(b), int(binary.LittleEndian.Uint16(b[2:]))
		if b = b[4:]; n > len(b) {
			return
		}
		if id == extraID && n >= 7 {
			return binary.LittleEndian.Uint16(b), b[4], binary.LittleEndian.Uint16(b[5:]), true
		}
		b = b[n:]
	}
	return
}

// openZip öffnet ein Archiv und stellt die Namen richtig: 7-Zip und der Explorer speichern Umlaute unter Windows
// ohne UTF-8-Kennzeichen in der DOS-Kodierung.
func openZip(p string) (*zip.ReadCloser, error) {
	r, err := zip.OpenReader(p)
	if err != nil {
		return r, err
	}
	for _, f := range r.File {
		if f.Flags&0x800 != 0 || utf8.ValidString(f.Name) {
			continue
		}
		f.Name = cp850.String([]byte(f.Name))
	}
	return r, nil
}
