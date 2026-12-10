package router

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// writeRequest sends one session write from remote, with an optional
// X-Forwarded-For header.
func writeRequest(r http.Handler, method, path, remote, forwardedFor string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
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
