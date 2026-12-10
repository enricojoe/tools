package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// fakeClock is a manually advanced clock, safe for concurrent use.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestLimiter(clock *fakeClock) *Limiter {
	return New(rate.Every(2*time.Second), 10, clock.Now)
}

func TestAllowBurstThenDeny(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)

	for i := 1; i <= 10; i++ {
		if ok, _ := l.Allow("1.1.1.1"); !ok {
			t.Fatalf("call %d denied, want allowed within the burst", i)
		}
	}
	ok, wait := l.Allow("1.1.1.1")
	if ok {
		t.Fatal("call 11 allowed, want denied")
	}
	if wait <= 0 || wait > 2*time.Second {
		t.Errorf("wait = %v, want within (0, 2s]", wait)
	}
}

func TestAllowKeysAreIndependent(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)
	for range 10 {
		l.Allow("1.1.1.1")
	}
	if ok, _ := l.Allow("1.1.1.1"); ok {
		t.Fatal("first IP allowed past its burst")
	}
	if ok, _ := l.Allow("2.2.2.2"); !ok {
		t.Fatal("second IP denied, want unaffected")
	}
}

func TestAllowRefills(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)
	for range 10 {
		l.Allow("1.1.1.1")
	}

	clock.Advance(1900 * time.Millisecond)
	if ok, _ := l.Allow("1.1.1.1"); ok {
		t.Fatal("allowed before a token refilled")
	}
	clock.Advance(100 * time.Millisecond)
	if ok, _ := l.Allow("1.1.1.1"); !ok {
		t.Fatal("denied after 2s, want one token refilled")
	}
	if ok, _ := l.Allow("1.1.1.1"); ok {
		t.Fatal("allowed a second call after only one token refilled")
	}
}

func TestDeniedCallsDoNotExtendTheWait(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)
	for range 10 {
		l.Allow("1.1.1.1")
	}
	for range 50 {
		l.Allow("1.1.1.1")
	}
	clock.Advance(2 * time.Second)
	if ok, _ := l.Allow("1.1.1.1"); !ok {
		t.Fatal("denied after 2s: rejected calls must not consume tokens")
	}
}

func TestSweepRemovesIdleClients(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)
	l.Allow("1.1.1.1")
	l.Allow("2.2.2.2")
	if got := l.size(); got != 2 {
		t.Fatalf("size = %d, want 2", got)
	}

	// 2.2.2.2 stays active; 1.1.1.1 goes quiet.
	clock.Advance(idleTimeout / 2)
	l.Allow("2.2.2.2")
	clock.Advance(idleTimeout/2 + time.Second)
	l.Allow("2.2.2.2") // triggers the sweep

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.clients["1.1.1.1"]; ok {
		t.Error("idle client 1.1.1.1 still tracked")
	}
	if _, ok := l.clients["2.2.2.2"]; !ok {
		t.Error("active client 2.2.2.2 was removed")
	}
}

func TestSweepIsThrottled(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)
	l.Allow("1.1.1.1")

	// Idle for longer than idleTimeout, but the last sweep was too recent to
	// run again: the client is kept until the next interval.
	clock.Advance(idleTimeout + time.Second)
	l.mu.Lock()
	l.lastSweep = clock.Now()
	l.mu.Unlock()
	l.Allow("2.2.2.2")
	if got := l.size(); got != 2 {
		t.Fatalf("size = %d, want 2 (sweep skipped)", got)
	}

	clock.Advance(sweepInterval)
	l.Allow("2.2.2.2")
	if got := l.size(); got != 1 {
		t.Fatalf("size = %d, want 1 (idle client swept)", got)
	}
}

func TestClientKey(t *testing.T) {
	tests := []struct {
		name, ip, want string
	}{
		{"ipv4", "1.2.3.4", "1.2.3.4"},
		{"ipv4-mapped ipv6", "::ffff:1.2.3.4", "1.2.3.4"},
		{"ipv6 becomes its /64", "2001:db8:1:2:aaaa:bbbb:cccc:dddd", "2001:db8:1:2::/64"},
		{"ipv6 with zone", "fe80::1%eth0", "fe80::/64"},
		{"not an ip", "unix-socket", "unix-socket"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clientKey(tt.ip); got != tt.want {
				t.Errorf("clientKey(%q) = %q, want %q", tt.ip, got, tt.want)
			}
		})
	}
}

func TestAllowGroupsClientsByNetwork(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)

	// Ten different addresses in one /64 use up one shared burst.
	for i := range 10 {
		ip := "2001:db8:1:2::" + strconv.Itoa(i+1)
		if ok, _ := l.Allow(ip); !ok {
			t.Fatalf("%s denied within the burst", ip)
		}
	}
	if ok, _ := l.Allow("2001:db8:1:2:ffff::1"); ok {
		t.Error("another address in the same /64 got a fresh bucket")
	}
	if ok, _ := l.Allow("2001:db8:1:3::1"); !ok {
		t.Error("an address in a different /64 was limited")
	}

	// An IPv4-mapped address and the plain IPv4 address are one client.
	for range 10 {
		l.Allow("1.2.3.4")
	}
	if ok, _ := l.Allow("::ffff:1.2.3.4"); ok {
		t.Error("mapped form of 1.2.3.4 got a fresh bucket")
	}
}

func TestAllowCapsTrackedClients(t *testing.T) {
	clock := newFakeClock()
	l := newTestLimiter(clock)
	l.maxKeys = 3

	for _, ip := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"} {
		if ok, _ := l.Allow(ip); !ok {
			t.Fatalf("%s denied below the cap", ip)
		}
	}
	ok, wait := l.Allow("10.0.0.4")
	if ok || wait <= 0 {
		t.Fatalf("new client at the cap: ok=%v wait=%v, want denied with a wait", ok, wait)
	}
	if got := l.size(); got != 3 {
		t.Errorf("size = %d, want 3: a refused client must not be tracked", got)
	}
	// Existing clients are not evicted and keep working.
	if ok, _ := l.Allow("10.0.0.1"); !ok {
		t.Error("existing client denied at the cap")
	}

	// Once the others go idle, a sweep makes room.
	clock.Advance(idleTimeout + time.Second)
	if ok, _ := l.Allow("10.0.0.4"); !ok {
		t.Error("new client still denied after idle clients could be swept")
	}
	if got := l.size(); got != 1 {
		t.Errorf("size = %d, want 1 after the sweep", got)
	}
}

func TestAllowConcurrent(t *testing.T) {
	l := New(rate.Every(time.Hour), 10, time.Now)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for range 100 {
		wg.Go(func() {
			if ok, _ := l.Allow("1.1.1.1"); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != 10 {
		t.Errorf("allowed = %d, want exactly the burst of 10", allowed)
	}
}

func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	clock := newFakeClock()
	l := newTestLimiter(clock)
	r := gin.New()
	r.Use(l.Middleware())
	r.POST("/w", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	do := func(remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/w", nil)
		req.RemoteAddr = remote + ":4000"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	for i := 1; i <= 10; i++ {
		if w := do("203.0.113.1"); w.Code != http.StatusNoContent {
			t.Fatalf("request %d: status = %d, want 204", i, w.Code)
		}
	}
	w := do("203.0.113.1")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("request 11: status = %d, want 429", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2", got)
	}
	if body := strings.TrimSpace(w.Body.String()); body != `{"error":"too many requests, try again shortly"}` {
		t.Errorf("body = %q", body)
	}

	if w := do("203.0.113.2"); w.Code != http.StatusNoContent {
		t.Errorf("other IP: status = %d, want 204", w.Code)
	}

	clock.Advance(2 * time.Second)
	if w := do("203.0.113.1"); w.Code != http.StatusNoContent {
		t.Errorf("after refill: status = %d, want 204", w.Code)
	}
}

func TestMiddlewareRetryAfterAtLeastOneSecond(t *testing.T) {
	gin.SetMode(gin.TestMode)
	clock := newFakeClock()
	l := newTestLimiter(clock)
	r := gin.New()
	r.Use(l.Middleware())
	r.POST("/w", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	send := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/w", nil))
		return w
	}
	for range 10 {
		send()
	}
	clock.Advance(1999 * time.Millisecond) // 1ms until the next token
	w := send()
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
}
