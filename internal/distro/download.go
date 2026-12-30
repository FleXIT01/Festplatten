package distro

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// stallTimeout: so lange darf ein Download ohne ein einziges Byte stehen, dann wird abgebrochen.
var stallTimeout = 2 * time.Minute

// ErrStopped: auf Wunsch angehalten; die Teildatei bleibt zum Fortsetzen liegen.
var ErrStopped = errors.New("Download angehalten – erneut starten setzt ihn fort")

// errRange: Der Server hat ab dieser Stelle nichts mehr – die Teildatei gehört nicht (mehr) dazu.
var errRange = errors.New("Teildatei passt nicht zum Download")

// errMismatch: vollständig geladen, aber mit falscher Prüfsumme.
type errMismatch struct{ error }

// errStatus: Der Server hat geantwortet, aber mit einem Fehler.
type errStatus struct {
	error
	code int
}

// Temporary: Ein neuer Versuch kann helfen. Das gilt für alles, was die Leitung oder ein überlasteter Server verursacht,
// nicht für eine klare Absage (404), eine falsche Prüfsumme, ein volles Laufwerk oder den Wunsch anzuhalten.
func Temporary(err error) bool {
	var status errStatus
	var bad errMismatch
	var file *os.PathError
	switch {
	case err == nil, errors.Is(err, ErrStopped), errors.Is(err, errRange), errors.As(err, &bad), errors.As(err, &file):
		return false
	case errors.As(err, &status):
		return status.code >= 500 || status.code == http.StatusTooManyRequests || status.code == http.StatusRequestTimeout
	}
	return true
}

// Retry wiederholt f bei Störungen der Leitung bis zu fünfmal, mit immer längeren Pausen.
func (c *Client) Retry(f func() error) error {
	err := f()
	for i := 0; i < 4 && Temporary(err); i++ {
		ui.Info("Die Verbindung ist gestört, ich versuche es gleich noch einmal …")
		for end := time.Now().Add(retryPause << uint(i)); time.Now().Before(end); time.Sleep(retryPause / 10) {
			if c.stopped() {
				return ErrStopped
			}
		}
		err = f()
	}
	return err
}

func (c *Client) stopped() bool { return c.Stop != nil && c.Stop() }

// context endet beim Anhalten, auch wenn gerade nichts über die Leitung kommt.
func (c *Client) context() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if c.Stop != nil {
		go func() {
			t := time.NewTicker(200 * time.Millisecond)
			defer t.Stop()
			for !c.Stop() {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
			cancel()
		}()
	}
	return ctx, cancel
}

// open startet eine Anfrage ab Byte from (Range) und überwacht Stillstand.
func (c *Client) open(url string, from int64) (*http.Response, func(), error) {
	ctx, cancel := c.context()
	req, err := http.NewRequestWithContext(ctx, "GET", c.u(url), nil)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if c.UA != "" {
		req.Header.Set("User-Agent", c.UA)
	}
	if from > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		cancel()
		if c.stopped() {
			err = ErrStopped
		}
		return nil, nil, err
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && from > 0 {
		resp.Body.Close()
		cancel()
		return nil, nil, errRange
	}
	if resp.StatusCode != 200 && resp.StatusCode != 206 {
		resp.Body.Close()
		cancel()
		return nil, nil, errStatus{fmt.Errorf("%s: Antwort %d", url, resp.StatusCode), resp.StatusCode}
	}
	w := &watchdog{}
	w.t = time.AfterFunc(stallTimeout, func() { w.stalled.Store(true); cancel() })
	resp.Body = &watchBody{ReadCloser: resp.Body, w: w, stopped: c.stopped}
	return resp, func() { w.t.Stop(); cancel() }, nil
}

type watchdog struct {
	t       *time.Timer
	stalled atomic.Bool
}

type watchBody struct {
	io.ReadCloser
	w       *watchdog
	stopped func() bool
}

func (b *watchBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.w.t.Reset(stallTimeout)
	}
	if err != nil && err != io.EOF && b.stopped() {
		return n, ErrStopped
	}
	if err != nil && err != io.EOF && b.w.stalled.Load() {
		err = fmt.Errorf("Download steht seit %s still – Netzwerk prüfen und erneut starten (der Download wird fortgesetzt)", stallTimeout)
	}
	return n, err
}

// FileSHA256 hasht eine Datei (mit Fortschritt).
func FileSHA256(path string, p *ui.Progress) (string, int64, error) {
	return fileSum(sha256.New(), path, p)
}

func fileSum(h hash.Hash, path string, p *ui.Progress) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	n, err := copyProg(h, f, p)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func copyProg(w io.Writer, r io.Reader, p *ui.Progress) (int64, error) {
	buf := make([]byte, 1<<20)
	var n int64
	for {
		k, err := r.Read(buf)
		if k > 0 {
			if _, werr := w.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
			if p != nil {
				p.Add(int64(k))
			}
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// sum ist die erwartete Prüfsumme, mit dem passenden Rechner und seinem Namen für die Anzeige.
func (r *Release) sum() (want string, h hash.Hash, name string) {
	if r.SHA512 != "" {
		return r.SHA512, sha512.New(), "SHA-512"
	}
	return r.SHA256, sha256.New(), "SHA-256"
}

// Download lädt rel nach dest und prüft die Prüfsumme. Ein abgebrochener Download (dest.part)
// wird fortgesetzt; eine vorhandene, korrekte Datei wird nicht erneut geladen.
func (c *Client) Download(rel Release, dest string) error {
	if st, err := os.Stat(dest); err == nil && !st.IsDir() {
		want, h, _ := rel.sum()
		got, _, err := fileSum(h, dest, ui.NewProgress("Prüfe vorhandene Datei", st.Size()))
		if err == nil && got == want {
			ui.OK("%s ist schon vorhanden und geprüft", filepath.Base(dest))
			return nil
		}
	}
	return c.Fetch(rel, dest)
}

// Fetch ist Download, ohne eine vorhandene Datei anzusehen. Sie bleibt, bis die neue vollständig und geprüft ist.
func (c *Client) Fetch(rel Release, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	resumed, err := c.fetch(rel, dest)
	if bad := (errMismatch{}); resumed && (errors.Is(err, errRange) || errors.As(err, &bad)) {
		// Die Teildatei stammt von einer anderen Fassung (etwa vor einem Update geladen): einmal ganz von vorne.
		ui.Info("Die Teildatei passt nicht mehr – lade von vorne")
		_ = os.Remove(dest + ".part")
		_, err = c.fetch(rel, dest)
	}
	if err != nil && c.stopped() {
		return ErrStopped
	}
	return err
}

// FetchUnchecked lädt ohne Prüfsumme. Nur für Dateien, deren Signatur der Aufrufer danach selbst prüft.
func (c *Client) FetchUnchecked(rel Release, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dest + ".part")
	if _, err := c.load(rel, dest+".part", 0, sha256.New()); err != nil {
		if c.stopped() {
			return ErrStopped
		}
		return err
	}
	_ = os.Remove(dest)
	return os.Rename(dest+".part", dest)
}

// fetch ist ein Versuch; resumed sagt, ob er auf einer Teildatei aufbaut.
func (c *Client) fetch(rel Release, dest string) (resumed bool, err error) {
	part := dest + ".part"
	want, h, name := rel.sum()
	var have int64
	if st, err := os.Stat(part); err == nil && st.Size() > 0 {
		if _, n, err := hashInto(h, part); err == nil {
			have = n
		} else {
			h.Reset()
		}
	}
	if have == 0 || hex.EncodeToString(h.Sum(nil)) != want { // sonst schon vollständig, nur noch nicht umbenannt
		resumed, err = c.load(rel, part, have, h)
		if err != nil {
			return resumed, err
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		_ = os.Remove(part)
		return resumed, errMismatch{fmt.Errorf("Prüfsumme von %s stimmt nicht (erwartet %s, erhalten %s) – Datei verworfen", rel.File, want, got)}
	}
	_ = os.Remove(dest) // Windows: Rename überschreibt keine vorhandene Datei
	if err := os.Rename(part, dest); err != nil {
		return resumed, err
	}
	ui.OK("%s geladen und geprüft (%s %s)", rel.File, name, want)
	return resumed, nil
}

// load hängt den Rest ab Byte have an die Teildatei; h hat den Anfang schon gesehen.
func (c *Client) load(rel Release, part string, have int64, h hash.Hash) (resumed bool, err error) {
	resp, done, err := c.open(rel.URL, have)
	if err != nil {
		return have > 0, err
	}
	defer done()
	defer resp.Body.Close()
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if have > 0 && resp.StatusCode == 206 && strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes "+strconv.FormatInt(have, 10)+"-") {
		flag, resumed = os.O_WRONLY|os.O_APPEND, true
		ui.Info("Setze abgebrochenen Download fort (%s schon vorhanden)", ui.SI(have))
	} else {
		have = 0
		h.Reset()
		if resp.StatusCode == 206 {
			return false, fmt.Errorf("%s: unerwartete Teilantwort", rel.URL)
		}
	}
	f, err := os.OpenFile(part, flag, 0o644)
	if err != nil {
		return resumed, err
	}
	total := int64(-1)
	if resp.ContentLength >= 0 {
		total = have + resp.ContentLength
	}
	p := ui.NewProgress("Herunterladen", total)
	p.Set(have)
	_, err = copyProg(io.MultiWriter(f, h), resp.Body, p)
	cerr := f.Close()
	if err != nil {
		return resumed, fmt.Errorf("Download abgebrochen: %v (erneut starten setzt fort)", err)
	}
	if cerr != nil {
		return resumed, cerr
	}
	p.Finish()
	return resumed, nil
}

func hashInto(h hash.Hash, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	st, _ := f.Stat()
	var p *ui.Progress
	if st != nil && st.Size() > 256<<20 {
		p = ui.NewProgress("Prüfe Teildownload", st.Size())
	}
	n, err := copyProg(h, f, p)
	if p != nil {
		p.Finish()
	}
	return "", n, err
}

// Stream öffnet den Download als Datenstrom (ohne Zwischendatei, z. B. im Live-System ohne
// Platz). Verify muss nach dem Lesen aufgerufen werden: es liest den Rest und vergleicht die
// SHA-256 der gesamten Datei.
func (c *Client) Stream(rel Release) (*HashedStream, error) {
	resp, done, err := c.open(rel.URL, 0)
	if err != nil {
		return nil, err
	}
	return &HashedStream{r: resp.Body, done: done, h: sha256.New(), want: rel.SHA256, Size: resp.ContentLength}, nil
}

// HashedStream hasht beim Lesen mit.
type HashedStream struct {
	r    io.ReadCloser
	done func()
	h    hash.Hash
	want string
	Size int64 // Content-Length (−1 unbekannt)
	N    int64
}

func (s *HashedStream) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.h.Write(p[:n])
		s.N += int64(n)
	}
	return n, err
}

// Close beendet die Verbindung.
func (s *HashedStream) Close() error { s.done(); return s.r.Close() }

// Verify liest den Rest und prüft die Prüfsumme der ganzen Datei.
func (s *HashedStream) Verify() error {
	if _, err := io.Copy(io.Discard, s); err != nil {
		return fmt.Errorf("Download abgebrochen: %v", err)
	}
	if got := hex.EncodeToString(s.h.Sum(nil)); got != s.want {
		return fmt.Errorf("Prüfsumme des Downloads stimmt nicht (erwartet %s, erhalten %s)", s.want, got)
	}
	return nil
}
