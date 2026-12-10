package owner

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// serve runs one request through Middleware and returns the response and the
// owner key the handler saw.
func serve(t *testing.T, mutate func(*http.Request)) (*httptest.ResponseRecorder, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var got string
	r := gin.New()
	r.GET("/api/x", Middleware(), func(c *gin.Context) {
		got = From(c)
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	if mutate != nil {
		mutate(req)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, got
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatalf("no %s cookie in %v", CookieName, w.Header()["Set-Cookie"])
	return nil
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestMiddlewareIssuesCookieWhenMissing(t *testing.T) {
	w, key := serve(t, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	c := sessionCookie(t, w)
	if !validSID(c.Value) {
		t.Errorf("cookie value %q, want 32 lowercase hex chars", c.Value)
	}
	if key != sha(c.Value) {
		t.Errorf("owner key = %q, want sha256 of the cookie", key)
	}
}

func TestMiddlewareIssuesDistinctCookies(t *testing.T) {
	w1, k1 := serve(t, nil)
	w2, k2 := serve(t, nil)
	if sessionCookie(t, w1).Value == sessionCookie(t, w2).Value || k1 == k2 {
		t.Error("two new browsers got the same session")
	}
}

func TestMiddlewareReusesValidCookie(t *testing.T) {
	const sid = "0123456789abcdef0123456789abcdef"
	w, key := serve(t, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CookieName, Value: sid}) })
	if got := sessionCookie(t, w).Value; got != sid {
		t.Errorf("cookie = %q, want the existing %q", got, sid)
	}
	if key != sha(sid) {
		t.Errorf("owner key = %q, want %q", key, sha(sid))
	}

	_, again := serve(t, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CookieName, Value: sid}) })
	if again != key {
		t.Errorf("same cookie gave owner keys %q and %q", key, again)
	}
}

func TestMiddlewareReplacesMalformedCookie(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"too short", "abc123"},
		{"too long", "0123456789abcdef0123456789abcdef0"},
		{"uppercase hex", "0123456789ABCDEF0123456789ABCDEF"},
		{"not hex", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"},
		{"injection attempt", "' OR 1=1 --xxxxxxxxxxxxxxxxxxxxxxx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, key := serve(t, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CookieName, Value: tt.value}) })
			c := sessionCookie(t, w)
			if c.Value == tt.value || !validSID(c.Value) {
				t.Errorf("cookie = %q, want a fresh valid value", c.Value)
			}
			if key != sha(c.Value) {
				t.Errorf("owner key = %q, want sha256 of the new cookie", key)
			}
		})
	}
}

func TestMiddlewareCookieAttributes(t *testing.T) {
	w, _ := serve(t, nil)
	c := sessionCookie(t, w)
	if !c.HttpOnly {
		t.Error("cookie is not HttpOnly")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax", c.SameSite)
	}
	if c.Path != "/api" {
		t.Errorf("Path = %q, want /api", c.Path)
	}
	if c.MaxAge != 365*24*60*60 {
		t.Errorf("MaxAge = %d, want one year", c.MaxAge)
	}
}

func TestMiddlewareSecureFlag(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*http.Request)
		want   bool
	}{
		{"plain http", nil, false},
		{"tls", func(r *http.Request) { r.TLS = &tls.ConnectionState{} }, true},
		{"forwarded https", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") }, true},
		{"forwarded HTTPS upper case", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "HTTPS") }, true},
		{"forwarded http", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := serve(t, tt.mutate)
			if got := sessionCookie(t, w).Secure; got != tt.want {
				t.Errorf("Secure = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOwnerKeyIsHashNotRawCookie(t *testing.T) {
	w, key := serve(t, nil)
	sid := sessionCookie(t, w).Value
	if key == sid || strings.Contains(key, sid) {
		t.Errorf("owner key %q exposes the cookie value", key)
	}
	if len(key) != 64 || key != sha(sid) {
		t.Errorf("owner key = %q, want 64-char sha256 hex of the cookie", key)
	}
}

func TestFromWithoutMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	if got := From(c); got != "" {
		t.Errorf("From = %q, want empty", got)
	}
}
