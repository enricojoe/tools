// Package ratelimit limits how often one client (by IP address) may call an
// endpoint, with a token bucket per client.
package ratelimit

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

const (
	// idleTimeout is how long a client can stay silent before its bucket is
	// dropped. It is far longer than a bucket takes to refill, so a dropped
	// client restarts with a full bucket, exactly what it already had.
	idleTimeout = 10 * time.Minute
	// sweepInterval is the most often idle clients are looked for.
	sweepInterval = time.Minute
	// fullSweepGap is the most often a sweep is forced because the table is
	// full, so a flood of new keys cannot make every request scan the map.
	fullSweepGap = time.Second
	// maxKeys caps the tracked clients (about 200 bytes each).
	maxKeys = 100_000
	// ipv6Bits is the IPv6 prefix that counts as one client: a single
	// subscriber usually owns a whole /64, so per-address keys would hand an
	// attacker a fresh bucket for every address in it.
	ipv6Bits = 64
)

type client struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Limiter hands out one token bucket per client. It is safe for concurrent
// use.
//
// Idle clients are swept lazily while other requests come in, so there is no
// background goroutine to start or stop.
//
// The table is capped at maxKeys. When it is full and a new client arrives,
// idle clients are swept first; if that frees no room the new client is
// refused (429) rather than evicting a tracked one. The trade-off: during a
// flood of distinct addresses newcomers are blocked until entries go idle,
// but an attacker cannot push a well-behaved client out of the table to reset
// its bucket, and memory stays bounded.
type Limiter struct {
	limit   rate.Limit
	burst   int
	maxKeys int
	now     func() time.Time

	mu        sync.Mutex
	clients   map[string]*client
	lastSweep time.Time
}

// New returns a Limiter that refills each client's bucket at limit tokens per
// second up to burst. The clock is injected so tests can control time.
func New(limit rate.Limit, burst int, now func() time.Time) *Limiter {
	return &Limiter{
		limit:     limit,
		burst:     burst,
		maxKeys:   maxKeys,
		now:       now,
		clients:   make(map[string]*client),
		lastSweep: now(),
	}
}

// clientKey maps an IP address to the key its bucket is stored under: IPv4
// (and IPv4-mapped IPv6) addresses as themselves, IPv6 addresses as their
// /64. Text that is not an IP address is used as is.
func clientKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.WithZone("").Unmap()
	if addr.Is4() {
		return addr.String()
	}
	prefix, err := addr.Prefix(ipv6Bits)
	if err != nil {
		return ip
	}
	return prefix.String()
}

// Allow takes one token from the bucket of the client at ip. When the bucket
// is empty it returns false and how long to wait until a token is available;
// the denied call does not use up a token, so hammering does not extend the
// wait. A new client is also refused when the table is full.
func (l *Limiter) Allow(ip string) (bool, time.Duration) {
	key := clientKey(ip)

	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now() // under the lock, so times never go backwards per limiter
	l.sweep(now, sweepInterval)

	c, ok := l.clients[key]
	if !ok {
		if len(l.clients) >= l.maxKeys {
			l.sweep(now, fullSweepGap)
			if len(l.clients) >= l.maxKeys {
				return false, sweepInterval
			}
		}
		c = &client{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.clients[key] = c
	}
	c.lastSeen = now

	r := c.limiter.ReserveN(now, 1)
	if !r.OK() {
		// Only when burst is 0: no request could ever pass.
		return false, time.Duration(math.MaxInt64)
	}
	if delay := r.DelayFrom(now); delay > 0 {
		r.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// sweep drops clients idle for longer than idleTimeout, unless the last sweep
// was less than gap ago. The caller holds l.mu.
func (l *Limiter) sweep(now time.Time, gap time.Duration) {
	if now.Sub(l.lastSweep) < gap {
		return
	}
	l.lastSweep = now
	for key, c := range l.clients {
		if now.Sub(c.lastSeen) > idleTimeout {
			delete(l.clients, key)
		}
	}
}

// size returns how many clients are tracked.
func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.clients)
}

// Middleware rejects requests over the limit with 429 and a Retry-After
// header (whole seconds, at least 1). Clients are told apart by
// c.ClientIP(), so the engine's trusted proxies must be set correctly.
func (l *Limiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, wait := l.Allow(c.ClientIP())
		if ok {
			c.Next()
			return
		}
		seconds := int64(math.Ceil(wait.Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		c.Header("Retry-After", strconv.FormatInt(seconds, 10))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests, try again shortly"})
	}
}
