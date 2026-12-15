package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func gzipTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Gzip())
	big := strings.Repeat(`{"title":"任务","status":"pending"},`, 200)
	r.GET("/api/big", func(c *gin.Context) { c.Data(http.StatusOK, "application/json; charset=utf-8", []byte(big)) })
	r.GET("/api/small", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/api/png", func(c *gin.Context) { c.Data(http.StatusOK, "image/png", bytes.Repeat([]byte{1}, 4096)) })
	r.GET("/api/empty", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/api/notfound", func(c *gin.Context) { c.JSON(http.StatusNotFound, gin.H{"error": strings.Repeat("x", 2000)}) })
	r.Handle("PROPFIND", "/dav/x", func(c *gin.Context) { c.Data(207, "application/xml", []byte(big)) })
	return r
}

func doGzipReq(r http.Handler, method, path, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if accept != "" {
		req.Header.Set("Accept-Encoding", accept)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestGzipCompressesLargeJSON(t *testing.T) {
	r := gzipTestRouter()
	w := doGzipReq(r, http.MethodGet, "/api/big", "gzip, deflate, br")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if got := w.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if w.Header().Get("Content-Length") != "" {
		t.Fatalf("Content-Length must be dropped when compressing")
	}
	if !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("missing Vary: Accept-Encoding")
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(plain), `{"title":"任务"`) || len(plain) < 4000 {
		t.Fatalf("unexpected decompressed body (%d bytes)", len(plain))
	}
}

func TestGzipSkipsWhenNotAcceptedOrIneligible(t *testing.T) {
	r := gzipTestRouter()
	cases := []struct {
		name, method, path, accept string
		wantCode                   int
	}{
		{"no accept", http.MethodGet, "/api/big", "", 200},
		{"refused q=0", http.MethodGet, "/api/big", "gzip;q=0", 200},
		{"small body", http.MethodGet, "/api/small", "gzip", 200},
		{"binary", http.MethodGet, "/api/png", "gzip", 200},
		{"no content", http.MethodGet, "/api/empty", "gzip", 204},
		{"dav", "PROPFIND", "/dav/x", "gzip", 207},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doGzipReq(r, tc.method, tc.path, tc.accept)
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantCode)
			}
			if got := w.Header().Get("Content-Encoding"); got != "" {
				t.Fatalf("Content-Encoding = %q, want identity", got)
			}
		})
	}
	if w := doGzipReq(r, http.MethodGet, "/api/small", "gzip"); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("small body corrupted: %q", w.Body.String())
	}
}

func TestGzipKeepsErrorStatus(t *testing.T) {
	r := gzipTestRouter()
	w := doGzipReq(r, http.MethodGet, "/api/notfound", "gzip")
	if w.Code != http.StatusNotFound || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("status=%d encoding=%q", w.Code, w.Header().Get("Content-Encoding"))
	}
}

func TestAuthThrottleBlocksAfterFailuresAndResetsOnSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	th := NewAuthThrottle(3, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	th.now = func() time.Time { return now }
	okNext := false
	r := gin.New()
	r.POST("/login", th.Handler(), func(c *gin.Context) {
		if okNext {
			c.JSON(http.StatusOK, gin.H{"token": "t"})
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": "bad"})
	})
	post := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/login", nil))
		return w
	}
	for i := 0; i < 3; i++ {
		if w := post(); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d", i, w.Code)
		}
	}
	w := post()
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("want 429 with Retry-After 60, got %d %q", w.Code, w.Header().Get("Retry-After"))
	}
	// The window slides: once the oldest failure ages out, one more try is allowed.
	now = now.Add(61 * time.Second)
	okNext = true
	if w := post(); w.Code != http.StatusOK {
		t.Fatalf("after window: status %d", w.Code)
	}
	okNext = false
	for i := 0; i < 2; i++ {
		post()
	}
	if w := post(); w.Code != http.StatusUnauthorized {
		t.Fatalf("success must clear failures; got %d", w.Code)
	}
}
