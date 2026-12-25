package app

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
)

// Die Dateien der Oberfläche stecken im Programm. Übers Netz (Handy) zählt ihre Größe: Texte gehen komprimiert
// hinaus, und beim nächsten Laden reicht die Bestätigung, dass sich nichts geändert hat.

type staticFile struct {
	body []byte
	etag string
	typ  string

	once sync.Once
	gz   []byte
}

func (f *staticFile) zipped() []byte {
	f.once.Do(func() {
		var z bytes.Buffer
		w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
		_, _ = w.Write(f.body)
		_ = w.Close()
		f.gz = z.Bytes()
	})
	return f.gz
}

// fromHere: Anfrage vom selben Rechner – dort kostet Komprimieren nur Zeit.
func fromHere(r *http.Request) bool {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

var staticCache sync.Map // Name → *staticFile

func loadStatic(name string) (*staticFile, bool) {
	if f, ok := staticCache.Load(name); ok {
		return f.(*staticFile), true
	}
	b, err := webFiles.ReadFile("web/" + name)
	if err != nil {
		return nil, false
	}
	sum := sha256.Sum256(b)
	f := &staticFile{body: b, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, typ: mimeType(name)}
	c, _ := staticCache.LoadOrStore(name, f)
	return c.(*staticFile), true
}

// mimeType verlässt sich bei den eigenen Dateien nicht auf die Einstellungen des Systems: Unter Windows steht in der
// Registry für .js manchmal text/plain, dann lädt der Browser die Seite nicht.
func mimeType(name string) string {
	switch path.Ext(name) {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".png":
		return "image/png"
	}
	return mime.TypeByExtension(path.Ext(name))
}

func serveStatic(w http.ResponseWriter, r *http.Request) {
	f, ok := loadStatic(strings.TrimPrefix(r.URL.Path, "/static/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-cache") // zwischenspeichern ja, aber jedes Mal nachfragen
	h.Set("Vary", "Accept-Encoding")
	h.Set("ETag", f.etag)
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", f.typ)
	b := f.body
	if path.Ext(r.URL.Path) != ".png" && !fromHere(r) && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		b = f.zipped()
	}
	_, _ = w.Write(b)
}
