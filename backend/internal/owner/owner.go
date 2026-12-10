// Package owner gives each browser an anonymous identity so per-visitor data
// (Pomodoro and Stopwatch logs) stays private without accounts.
//
// A middleware hands every browser a random session cookie. Handlers never see
// the cookie value: they get an owner key, the SHA-256 of it, which is what
// the stores filter and save by. A leaked database or log therefore can't be
// replayed as a cookie.
//
// Known limit: a sibling subdomain could plant its own tools_sid in a victim's
// browser (cookie tossing) and so fix the victim's identity. A __Host- prefix
// would stop that, but it needs Path=/ and Secure, which breaks plain-HTTP
// localhost development, so it is not used.
package owner

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	// CookieName is the name of the anonymous session cookie.
	CookieName = "tools_sid"

	// cookiePath limits the cookie to the API; the frontend never reads it.
	cookiePath = "/api"
	// cookieMaxAge is one year, in seconds.
	cookieMaxAge = 365 * 24 * 60 * 60

	sidBytes = 16
	ctxKey   = "owner.key"
)

// Middleware identifies the browser behind a request and stores its owner key
// in the Gin context (read it with From).
//
// A valid tools_sid cookie (exactly 32 lowercase hex characters) is reused. A
// missing or malformed one is replaced by a fresh random value. The cookie is
// re-sent on every request, so the one-year expiry slides forward while the
// browser stays in use. The cookie is HttpOnly, SameSite=Lax and limited to
// /api, and Secure when the request came in over HTTPS (directly or through a
// proxy that sets X-Forwarded-Proto), so plain http://localhost still works.
//
// If the system's random source fails, the request is aborted with a 500.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sid, err := c.Cookie(CookieName)
		if err != nil || !validSID(sid) {
			sid, err = newSID()
			if err != nil {
				log.Printf("owner: generate session id: %v", err)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "could not create session"})
				return
			}
		}

		// security: Secure follows the request scheme on purpose, so plain-HTTP
		// localhost development keeps working; production is HTTPS via Traefik.
		http.SetCookie(c.Writer, &http.Cookie{ // #nosec G124 -- Secure set per request, HttpOnly and SameSite always set
			Name:     CookieName,
			Value:    sid,
			Path:     cookiePath,
			MaxAge:   cookieMaxAge,
			HttpOnly: true,
			Secure:   isHTTPS(c.Request),
			SameSite: http.SameSiteLaxMode,
		})
		c.Set(ctxKey, key(sid))
		c.Next()
	}
}

// From returns the owner key of the request, or "" when Middleware did not
// run. Callers must treat "" as an error rather than as an owner.
func From(c *gin.Context) string {
	return c.GetString(ctxKey)
}

// key derives the owner key from a cookie value.
func key(sid string) string {
	sum := sha256.Sum256([]byte(sid))
	return hex.EncodeToString(sum[:])
}

func newSID() (string, error) {
	b := make([]byte, sidBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// validSID reports whether s is exactly 32 lowercase hex characters.
func validSID(s string) bool {
	if len(s) != sidBytes*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
