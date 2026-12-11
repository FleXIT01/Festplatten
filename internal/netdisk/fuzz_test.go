package netdisk

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// FuzzServerRead: beliebige Anfragen aus dem Netz an /v1/read dürfen den Server nicht
// abstürzen lassen und nie mehr als 16 MiB bzw. Daten hinter dem Laufwerksende liefern.
func FuzzServerRead(f *testing.F) {
	f.Add("0", "0", "512", "1", true)
	f.Add("0", "4095", "4096", "", false)
	f.Add("-1", "9223372036854775807", "16777216", "1", true)
	f.Add("0", "4000", "2147483647", "", false)
	f.Fuzz(func(t *testing.T, dev, off, ln, z string, gz bool) {
		mem := testutil.NewMemDisk(4096)
		for i := range mem.Data {
			mem.Data[i] = byte(i * 7)
		}
		s := &Server{Devices: []disk.Device{mem}, Infos: []DevInfo{{Size: 4096, Sector: 512}}, Token: "t"}
		q := url.Values{"dev": {dev}, "off": {off}, "len": {ln}, "z": {z}}
		req := httptest.NewRequest("GET", "/v1/read?"+q.Encode(), nil)
		req.Header.Set("X-FPT-Token", "t")
		if gz {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		rec := httptest.NewRecorder()
		s.handler().ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "" {
			return
		}
		o, _ := strconv.ParseInt(off, 10, 64)
		body := rec.Body.Bytes()
		if o < 0 || o+int64(len(body)) > 4096 || !bytes.Equal(body, mem.Data[o:o+int64(len(body))]) {
			t.Fatalf("falsche Antwort: off=%q len=%q → %d Bytes", off, ln, len(body))
		}
	})
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// FuzzClientResponses: ein fehlerhafter oder bösartiger Server (zu kurze/lange Antworten,
// unsinnige Größenangaben) darf den Client nicht abstürzen lassen und nie falsche Daten als
// erfolgreich gelesen ausgeben – die Rettung würde sonst stille Nullen ins Image schreiben.
func FuzzClientResponses(f *testing.F) {
	f.Add(int64(8<<20), int64(0), 4096, 0, 0, uint8(0))
	f.Add(int64(8<<20), int64(1<<20-100), 300, 50, 0, uint8(1))
	f.Add(int64(3<<20), int64(2<<20), 2<<20, 0, 9, uint8(2))
	f.Add(int64(-5), int64(0), 10, 0, 0, uint8(0))
	f.Fuzz(func(t *testing.T, size, off int64, n, cut, extra int, mode uint8) {
		if n < 0 || n > 3<<20 || cut < 0 || extra < 0 || extra > 1<<16 {
			return
		}
		pat := func(o int64) byte { return byte(o*131 + o>>9) }
		calls := 0
		r := &Remote{base: "https://x", token: "t", info: DevInfo{Size: size, Sector: 512}, cache: map[int64][]byte{}}
		r.client = &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			q := req.URL.Query()
			o, _ := strconv.ParseInt(q.Get("off"), 10, 64)
			l, _ := strconv.Atoi(q.Get("len"))
			if l > 64<<20 {
				l = 64 << 20
			}
			b := make([]byte, 0, l+extra)
			for i := 0; i < l; i++ {
				b = append(b, pat(o+int64(i)))
			}
			switch mode % 4 {
			case 1: // zu kurz
				if cut < len(b) {
					b = b[:len(b)-cut]
				} else {
					b = b[:0]
				}
			case 2: // zu lang
				b = append(b, bytes.Repeat([]byte{0xEE}, extra)...)
			case 3: // E/A-Fehler gemeldet
				h := http.Header{"X-Fpt-Ioerror": {"1"}}
				return &http.Response{StatusCode: 502, Header: h, Body: io.NopCloser(strings.NewReader("defekt"))}, nil
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b))}, nil
		})}
		p := make([]byte, n)
		for i := range p {
			p[i] = 0x55
		}
		got, err := r.ReadAt(p, off)
		if got < 0 || got > n {
			t.Fatalf("ReadAt meldet %d Bytes bei Puffer %d", got, n)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		for i := 0; i < got; i++ {
			if p[i] != pat(off+int64(i)) {
				t.Fatalf("Byte %d (Offset %d) falsch als gelesen gemeldet: %#x statt %#x (Modus %d, %d Aufrufe)", i, off+int64(i), p[i], pat(off+int64(i)), mode%4, calls)
			}
		}
	})
}
