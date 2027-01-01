package imaging

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/ordered"
	"github.com/flexit01/festplatten/internal/pack"
	"github.com/flexit01/festplatten/internal/ui"
)

// imageBlock ist ein Stück der Quelle auf dem Weg in ein komprimiertes Abbild.
type imageBlock struct {
	b      []byte
	hashed *sync.WaitGroup // b wird bis dahin noch für die Prüfsumme gelesen
	shared bool            // gemeinsamer Nullblock, nicht wiederverwenden
}

type packedBlock struct {
	imageBlock
	z []byte
}

// partSize ist die Größe der einzeln gepackten Teile; bei wenig Arbeitsspeicher kleiner, das braucht ein Viertel der Puffer.
func partSize() int {
	if free, ok := mem.Available(); ok && free < 512<<20 {
		return 1 << 20
	}
	return 4 << 20
}

// createCompressed schreibt src als gzip-Datei aus einzeln komprimierten Blöcken. Gelesen wird der Reihe nach,
// komprimiert auf allen Kernen.
func createCompressed(src disk.Device, path string, o Options) (*Result, error) {
	if o.BlockSize <= 0 {
		o.BlockSize = partSize()
	}
	if o.Level == 0 {
		o.Level = gzip.DefaultCompression
	}
	if _, err := pack.New(true, o.Level); err != nil {
		return nil, err
	}
	size := src.Size()
	if o.Size > 0 && o.Size < size {
		size = o.Size
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	t0 := time.Now()
	res := &Result{Bytes: size}
	bw := bufio.NewWriterSize(disk.Braked(f), o.BlockSize)
	h := sha256.New()
	hashes := ordered.NewHashes(h)
	bs := int64(o.BlockSize)
	free := sync.Pool{New: func() interface{} { return disk.AlignedBuf(int(bs)) }}
	zero := make([]byte, bs)

	bad := &badList{}
	source := &blockReader{src: src, skip: o.SkipErrors, unused: o.Unused, stop: o.Stop, bad: bad}
	read := func(emit func(imageBlock) bool) error {
		for off := int64(0); off < size; off += bs {
			if stopped(o.Stop) {
				return errors.New("abgebrochen")
			}
			n := bs
			if size-off < n {
				n = size - off
			}
			var k imageBlock
			if covered(o.Unused, off, n) {
				k.b, k.shared = zero[:n], true // freier Bereich: Nullen statt Lesen
				res.Skipped += n
			} else {
				k.b = free.Get().([]byte)[:n]
				if err := source.read(k.b, off); err != nil {
					return blockError(err, off)
				}
			}
			k.hashed = hashes.Write(k.b)
			if !emit(k) {
				return nil
			}
		}
		return nil
	}
	compress := func() func(imageBlock) packedBlock {
		p, _ := pack.New(true, o.Level) // Stufe ist oben geprüft
		return func(k imageBlock) packedBlock { return packedBlock{k, p.Pack(k.b)} }
	}
	var done, stored int64
	write := func(k packedBlock) error {
		if _, err := bw.Write(k.z); err != nil {
			return err
		}
		done, stored = done+int64(len(k.b)), stored+int64(len(k.z))
		if o.Progress != nil {
			o.Progress.Set(done)
			o.Progress.SetExtra(fmt.Sprintf(" | Image %s", ui.SI(stored)))
		}
		if k.hashed.Wait(); !k.shared {
			free.Put(k.b[:bs])
		}
		return nil
	}
	err = ordered.Run(ordered.Workers(), read, compress, write)
	res.Bad = bad.ranges(size)
	res.ReadErrors = rangeBytes(res.Bad) / int64(src.SectorSize())
	hashes.Close()
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		return nil, err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res.SHA256 = hex.EncodeToString(h.Sum(nil))
	res.Elapsed = time.Since(t0)
	if o.Verify {
		return res, verifyCompressed(path, res, o)
	}
	return res, nil
}

func verifyCompressed(path string, res *Result, o Options) error {
	if o.Progress != nil {
		o.Progress.Reset("Image-Verifikation", res.Bytes)
	}
	disk.DropFileCache(path)
	sum, n, err := HashImage(path, o.Progress, o.Stop)
	if err != nil {
		return err
	}
	res.VerifyHash, res.Verified = sum, sum == res.SHA256 && n == res.Bytes
	if !res.Verified {
		return errors.New("VERIFIKATION FEHLGESCHLAGEN")
	}
	return nil
}

// ErrTruncated: Eine komprimierte Datei endet mittendrin.
var ErrTruncated = errors.New("die komprimierte Datei ist unvollständig – sie endet mittendrin")

// wholeReader meldet ein vorzeitiges Ende als ErrTruncated. Die Entpacker liefern dafür io.ErrUnexpectedEOF, was
// nach io.ReadFull nicht vom normalen Ende zu unterscheiden ist.
type wholeReader struct{ r io.Reader }

func (w wholeReader) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err == io.ErrUnexpectedEOF {
		err = ErrTruncated
	}
	return n, err
}

// gzipReader entpackt im Hintergrund: Dateien von fpt mit mehreren Kernen, andere der Reihe nach.
type gzipReader struct {
	*io.PipeReader
	done chan struct{}
}

// stop beendet das Entpacken, schließt die Quelle (ein hängendes Lesen aus dem Netz endet damit) und wartet.
func (g *gzipReader) stop(closeSrc func() error) error {
	g.PipeReader.Close()
	err := closeSrc()
	<-g.done
	return err
}

func newGzipReader(br *bufio.Reader) (*gzipReader, error) {
	h, _ := br.Peek(pack.MemberHeader)
	if _, err := gzip.NewReader(bytes.NewReader(append(append([]byte(nil), h...), make([]byte, 64)...))); err == gzip.ErrHeader {
		return nil, err // sofort melden, nicht erst beim Lesen
	}
	pr, pw := io.Pipe()
	g := &gzipReader{pr, make(chan struct{})}
	go func() {
		defer close(g.done)
		err := gunzipMembers(br, pw)
		if err == nil {
			err = gunzipRest(br, pw)
		}
		pw.CloseWithError(err)
	}()
	return g, nil
}

type unpacked struct {
	b   []byte
	err error
}

// gunzipMembers entpackt gleichzeitig, solange die Teilströme ihre Länge nennen (siehe pack.MemberSize).
func gunzipMembers(br *bufio.Reader, w io.Writer) error {
	return ordered.Run(ordered.Workers(), func(emit func([]byte) bool) error {
		for {
			h, _ := br.Peek(pack.MemberHeader)
			n, ok := pack.MemberSize(h)
			if !ok {
				return nil
			}
			z := make([]byte, n)
			if _, err := io.ReadFull(br, z); err != nil {
				if err == io.ErrUnexpectedEOF {
					err = ErrTruncated
				}
				return err
			}
			if !emit(z) {
				return nil
			}
		}
	}, func() func([]byte) unpacked {
		var zr gzip.Reader
		return func(z []byte) unpacked {
			r := bytes.NewReader(z)
			if err := zr.Reset(r); err != nil {
				return unpacked{err: err}
			}
			zr.Multistream(false)
			var b bytes.Buffer
			b.Grow(memberRawSize(z))
			if _, err := b.ReadFrom(&zr); err != nil {
				return unpacked{err: err}
			}
			if r.Len() != 0 {
				return unpacked{err: gzip.ErrChecksum} // Länge im Kopf passt nicht zum Inhalt
			}
			return unpacked{b: b.Bytes()}
		}
	}, func(u unpacked) error {
		if u.err == nil {
			_, u.err = w.Write(u.b)
		}
		return u.err
	})
}

// memberRawSize ist die entpackte Länge laut Ende des Teilstroms – nur ein Hinweis für den Puffer.
func memberRawSize(z []byte) int {
	t := z[len(z)-4:]
	n := int64(t[0]) | int64(t[1])<<8 | int64(t[2])<<16 | int64(t[3])<<24
	if n > 16<<20 {
		n = 16 << 20
	}
	return int(n) + bytes.MinRead
}

// gunzipRest entpackt alles Weitere der Reihe nach.
func gunzipRest(br *bufio.Reader, w io.Writer) error {
	if _, err := br.Peek(1); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	zr, err := gzip.NewReader(br)
	if err == io.ErrUnexpectedEOF {
		return ErrTruncated
	}
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(struct{ io.Writer }{w}, wholeReader{zr}, make([]byte, 1<<20))
	return err
}
