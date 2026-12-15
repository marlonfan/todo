package middleware

import (
	"bufio"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

// gzipMinSize is the smallest body worth compressing; tiny JSON replies
// (status acks, 204s) cost more in gzip framing than they save.
const gzipMinSize = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	},
}

// Gzip compresses text responses (JSON API replies, the SPA shell, JS/CSS
// bundles, iCalendar feeds) for clients that accept it. Mobile sync payloads
// shrink ~5-10x, which matters most on cellular links.
//
// It leaves alone: HEAD requests, Range requests, CalDAV methods (some DAV
// clients mishandle compressed multistatus bodies), already-encoded
// responses, binary content types and bodies under gzipMinSize.
func Gzip() gin.HandlerFunc {
	return func(c *gin.Context) {
		req := c.Request
		if req.Method == http.MethodHead || req.Header.Get("Range") != "" ||
			!acceptsGzip(req.Header.Get("Accept-Encoding")) || isDAVPath(req.URL.Path) {
			c.Next()
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: c.Writer}
		c.Writer = gw
		defer gw.finish()
		c.Next()
	}
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		// "gzip;q=0" explicitly refuses it.
		params = strings.ReplaceAll(strings.TrimSpace(params), " ", "")
		return params != "q=0" && params != "q=0.0" && params != "q=0.00" && params != "q=0.000"
	}
	return false
}

func compressibleType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if ct == "" {
		return false
	}
	if mt, _, ok := strings.Cut(ct, ";"); ok {
		ct = strings.TrimSpace(mt)
	}
	switch {
	case strings.HasPrefix(ct, "text/"):
		return true
	case ct == "application/json", ct == "application/javascript", ct == "application/xml",
		ct == "application/manifest+json", ct == "image/svg+xml", ct == "application/wasm":
		return true
	case strings.HasSuffix(ct, "+json"), strings.HasSuffix(ct, "+xml"):
		return true
	}
	return false
}

// gzipResponseWriter buffers the first gzipMinSize bytes so small or
// non-compressible bodies go out untouched, then switches to streaming gzip.
type gzipResponseWriter struct {
	gin.ResponseWriter
	status      int
	wroteHeader bool // our deferred WriteHeader reached the client
	decided     bool
	compress    bool
	buf         []byte
	gz          *gzip.Writer
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader || w.decided {
		return
	}
	w.status = code
}

func (w *gzipResponseWriter) WriteHeaderNow() {
	// Called by gin for empty bodies (c.Status, AbortWithStatus).
	w.decide(true)
}

func (w *gzipResponseWriter) Status() int {
	if w.status != 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *gzipResponseWriter) Written() bool {
	return w.decided || w.status != 0 || w.ResponseWriter.Written()
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.decided {
		if w.status == 0 {
			w.status = http.StatusOK
		}
		if !w.eligible() {
			w.decide(false)
		} else {
			w.buf = append(w.buf, p...)
			if len(w.buf) < gzipMinSize {
				return len(p), nil
			}
			w.decide(false)
			return len(p), nil
		}
	}
	if w.compress {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

func (w *gzipResponseWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// eligible reports whether the response, as its headers stand, may be gzipped.
func (w *gzipResponseWriter) eligible() bool {
	h := w.ResponseWriter.Header()
	if h.Get("Content-Encoding") != "" || strings.Contains(h.Get("Content-Type"), "text/event-stream") {
		return false
	}
	switch w.status {
	case http.StatusNoContent, http.StatusNotModified, http.StatusPartialContent:
		return false
	}
	if w.status < 200 {
		return false
	}
	return compressibleType(h.Get("Content-Type"))
}

// decide sends the headers and flushes the buffer, compressed when the body
// is eligible and (unless final) large enough.
func (w *gzipResponseWriter) decide(final bool) {
	if w.decided {
		return
	}
	w.decided = true
	if w.status == 0 {
		w.status = http.StatusOK
	}
	h := w.ResponseWriter.Header()
	w.compress = len(w.buf) >= gzipMinSize && w.eligible()
	if w.compress {
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		addVary(h, "Accept-Encoding")
		if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") {
			// The compressed bytes differ from the identity representation.
			h.Set("ETag", "W/"+etag)
		}
	} else if w.eligibleType() {
		addVary(h, "Accept-Encoding")
	}
	w.ResponseWriter.WriteHeader(w.status)
	w.wroteHeader = true
	if w.compress {
		gz := gzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(w.ResponseWriter)
		w.gz = gz
		if len(w.buf) > 0 {
			_, _ = gz.Write(w.buf)
		}
	} else {
		if len(w.buf) > 0 {
			_, _ = w.ResponseWriter.Write(w.buf)
		} else if final {
			w.ResponseWriter.WriteHeaderNow()
		}
	}
	w.buf = nil
}

func (w *gzipResponseWriter) eligibleType() bool {
	return compressibleType(w.ResponseWriter.Header().Get("Content-Type"))
}

func (w *gzipResponseWriter) finish() {
	if !w.decided {
		if w.status == 0 && len(w.buf) == 0 {
			// Nothing was written; let gin write its default status.
			return
		}
		w.decide(true)
	}
	if w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriterPool.Put(w.gz)
		w.gz = nil
	}
}

func (w *gzipResponseWriter) Flush() {
	w.decide(false)
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	w.ResponseWriter.Flush()
}

func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.ResponseWriter.Hijack()
}

func (w *gzipResponseWriter) Size() int {
	return w.ResponseWriter.Size()
}

func addVary(h http.Header, value string) {
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}
