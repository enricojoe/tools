package router

import (
	"bytes"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestServeFrontend(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", "<app>")
	write("favicon.svg", "<svg>")
	write("assets/index-abc123.js", "js")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/health", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	r.NoRoute(serveFrontend(dir))

	tests := []struct {
		name, method, path string
		wantCode           int
		wantBody           string
		wantCache          string
	}{
		{"root", http.MethodGet, "/", http.StatusOK, "<app>", "no-cache"},
		{"client route", http.MethodGet, "/tools/qr-code", http.StatusOK, "<app>", "no-cache"},
		{"static file", http.MethodGet, "/favicon.svg", http.StatusOK, "<svg>", ""},
		{"hashed asset", http.MethodGet, "/assets/index-abc123.js", http.StatusOK, "js", "public, max-age=31536000, immutable"},
		{"directory", http.MethodGet, "/assets", http.StatusOK, "<app>", "no-cache"},
		{"api route", http.MethodGet, "/api/health", http.StatusOK, "ok", ""},
		{"unknown api route", http.MethodGet, "/api/nope", http.StatusNotFound, `{"error":"not found"}`, ""},
		{"api root", http.MethodGet, "/api", http.StatusNotFound, `{"error":"not found"}`, ""},
		{"non-GET", http.MethodPost, "/tools/qr-code", http.StatusNotFound, `{"error":"not found"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))

			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantCode)
			}
			if body := strings.TrimSpace(w.Body.String()); body != tt.wantBody {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
			if got := w.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
		})
	}
}

func TestServeFrontendStaysInDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dist")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<app>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Call the handler directly: the router would reject the path before it.
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.URL.Path = "/../secret.txt"
	serveFrontend(dir)(c)

	if body := w.Body.String(); strings.Contains(body, "secret") {
		t.Fatalf("body = %q, served a file outside the folder", body)
	}
}

func TestSessionPostsRequireJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r, err := New(nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	post := func(contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/stopwatch/sessions", strings.NewReader(`{"elapsedMs":1000}`))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	w := post("text/plain")
	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain = %d, want 415", w.Code)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Errorf("a rejected request was given a cookie: %v", w.Header()["Set-Cookie"])
	}
	if w := post("application/json; charset=utf-8"); w.Code != http.StatusCreated {
		t.Errorf("json with charset = %d, want 201 (%s)", w.Code, w.Body)
	}
}

func TestRecoveryDoesNotLogCookies(t *testing.T) {
	const sid = "0123456789abcdef0123456789abcdef"
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(recovery())
	r.GET("/boom", func(c *gin.Context) { panic("kaboom") })
	r.GET("/pipe", func(c *gin.Context) {
		panic(&net.OpError{Op: "write", Err: os.NewSyscallError("write", syscall.EPIPE)})
	})

	for _, path := range []string{"/boom", "/pipe"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: "tools_sid", Value: sid})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		switch path {
		case "/boom":
			if w.Code != http.StatusInternalServerError || strings.TrimSpace(w.Body.String()) != `{"error":"internal error"}` {
				t.Errorf("panic = %d %s, want 500 internal error", w.Code, w.Body)
			}
		case "/pipe":
			if w.Body.Len() != 0 {
				t.Errorf("broken pipe wrote %q, want nothing", w.Body)
			}
		}
	}

	logged := buf.String()
	if !strings.Contains(logged, "kaboom") {
		t.Errorf("log = %q, want the panic value", logged)
	}
	if strings.Contains(logged, sid) || strings.Contains(logged, "tools_sid") {
		t.Errorf("log leaks the session cookie: %q", logged)
	}
}

func TestOnlySessionRoutesSetOwnerCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// The stopwatch store is in memory, so no database is needed here.
	r, err := New(nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path       string
		wantCookie bool
	}{
		{"/api/stopwatch/sessions", true},
		{"/api/colors", false},
		{"/api/time", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			got := false
			for _, c := range w.Result().Cookies() {
				got = got || c.Name == "tools_sid"
			}
			if got != tt.wantCookie {
				t.Errorf("tools_sid set = %v, want %v (status %d)", got, tt.wantCookie, w.Code)
			}
		})
	}
}

func TestJSONBodyLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// The routes under test never reach the database for these bodies.
	r, err := New(nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// A valid JSON object padded past the 64 KB limit.
	big := `{"content":"` + strings.Repeat("a", maxJSONBody+1000) + `"}`

	tests := []struct {
		name, path, body string
		wantCode         int
	}{
		{"qr too large", "/api/qr", big, http.StatusRequestEntityTooLarge},
		{"pomodoro too large", "/api/pomodoro/sessions", big, http.StatusRequestEntityTooLarge},
		{"stopwatch too large", "/api/stopwatch/sessions", big, http.StatusRequestEntityTooLarge},
		{"qr normal", "/api/qr", `{"content":"hello"}`, http.StatusOK},
		// Fits the limit, so the handler's own validation rejects it.
		{"pomodoro normal", "/api/pomodoro/sessions", `{"kind":"nope"}`, http.StatusBadRequest},
		{"stopwatch normal", "/api/stopwatch/sessions", `{"elapsedMs":1000}`, http.StatusCreated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, tt.wantCode, w.Body.String())
			}
			if tt.wantCode == http.StatusRequestEntityTooLarge {
				if want := `{"error":"request body too large"}`; strings.TrimSpace(w.Body.String()) != want {
					t.Errorf("body = %q, want %q", w.Body.String(), want)
				}
			}
		})
	}
}

func TestQRDecodeKeepsItsOwnLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r, err := New(nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// 200 KB is over the JSON limit but must reach the handler, which
	// rejects the junk as a bad image rather than as too large.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("image", "x.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte{0}, 200<<10)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/qr/decode", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code == http.StatusRequestEntityTooLarge {
		t.Fatal("status = 413, the JSON limit must not apply to /api/qr/decode")
	}
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a non-image upload (body %q)", w.Code, w.Body.String())
	}
}

// writeRequest sends one session write from remote, with an optional
// X-Forwarded-For header.
func writeRequest(r http.Handler, method, path, remote, forwardedFor string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remote + ":5000"
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestNewRateLimitsSessionWrites(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// The database is never reached: the empty body fails validation first.
	writes := []struct{ name, method, path string }{
		{"pomodoro create", http.MethodPost, "/api/pomodoro/sessions"},
		{"stopwatch create", http.MethodPost, "/api/stopwatch/sessions"},
		{"stopwatch delete", http.MethodDelete, "/api/stopwatch/sessions/abc"},
	}
	for _, tt := range writes {
		t.Run(tt.name, func(t *testing.T) {
			r, err := New(nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= writeBurst; i++ {
				if w := writeRequest(r, tt.method, tt.path, "203.0.113.1", ""); w.Code == http.StatusTooManyRequests {
					t.Fatalf("request %d limited, want allowed within the burst", i)
				}
			}
			w := writeRequest(r, tt.method, tt.path, "203.0.113.1", "")
			if w.Code != http.StatusTooManyRequests {
				t.Fatalf("request %d: status = %d, want 429", writeBurst+1, w.Code)
			}
			if w.Header().Get("Retry-After") == "" {
				t.Error("Retry-After header is missing")
			}
			if w := writeRequest(r, tt.method, tt.path, "203.0.113.2", ""); w.Code == http.StatusTooManyRequests {
				t.Error("another IP was limited")
			}
		})
	}
}

func TestNewSharesOneLimitAcrossWrites(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r, err := New(nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for range writeBurst {
		writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "203.0.113.1", "")
	}
	if w := writeRequest(r, http.MethodPost, "/api/pomodoro/sessions", "203.0.113.1", ""); w.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429: the limit is shared by all session writes", w.Code)
	}
}

func TestNewDoesNotLimitReads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r, err := New(nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 * writeBurst {
		req := httptest.NewRequest(http.MethodGet, "/api/time", nil)
		req.RemoteAddr = "203.0.113.1:5000"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %d: status = %d, want 200", i+1, w.Code)
		}
	}
}

func TestNewTrustedProxies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spoofed := []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"}

	t.Run("no trusted proxies ignores X-Forwarded-For", func(t *testing.T) {
		r, err := New(nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		// One real client rotating a spoofed header must still share one bucket.
		for i := range writeBurst {
			writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "203.0.113.1", spoofed[i%len(spoofed)])
		}
		w := writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "203.0.113.1", "198.51.100.77")
		if w.Code != http.StatusTooManyRequests {
			t.Errorf("status = %d, want 429: a spoofed header must not give a fresh bucket", w.Code)
		}
	})

	t.Run("trusted proxy CIDR uses X-Forwarded-For", func(t *testing.T) {
		r, err := New(nil, "", []string{"172.18.0.0/16"})
		if err != nil {
			t.Fatal(err)
		}
		// All traffic arrives from the proxy; clients are told apart by the header.
		for range writeBurst {
			writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "172.18.0.2", "198.51.100.1")
		}
		if w := writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "172.18.0.2", "198.51.100.1"); w.Code != http.StatusTooManyRequests {
			t.Errorf("same forwarded client: status = %d, want 429", w.Code)
		}
		if w := writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "172.18.0.2", "198.51.100.2"); w.Code == http.StatusTooManyRequests {
			t.Error("different forwarded client was limited")
		}
	})

	t.Run("header from an untrusted peer is ignored", func(t *testing.T) {
		r, err := New(nil, "", []string{"172.18.0.0/16"})
		if err != nil {
			t.Fatal(err)
		}
		for i := range writeBurst {
			writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "203.0.113.1", spoofed[i%len(spoofed)])
		}
		if w := writeRequest(r, http.MethodPost, "/api/stopwatch/sessions", "203.0.113.1", "198.51.100.77"); w.Code != http.StatusTooManyRequests {
			t.Errorf("status = %d, want 429", w.Code)
		}
	})

	t.Run("invalid proxy is an error", func(t *testing.T) {
		if _, err := New(nil, "", []string{"not-an-ip"}); err == nil {
			t.Error("want an error for an invalid trusted proxy")
		}
	})
}
