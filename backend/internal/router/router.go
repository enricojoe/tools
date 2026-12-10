package router

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
	"golang.org/x/time/rate"

	"backend/internal/handler"
	"backend/internal/middleware"
	"backend/internal/owner"
	"backend/internal/pomodoro"
	"backend/internal/ratelimit"
	"backend/internal/stopwatch"
)

// maxJSONBody caps JSON request bodies. The largest legitimate one (a
// stopwatch session with 1000 laps) is about 10 KB.
const maxJSONBody = 64 << 10

const (
	// writeRate and writeBurst cap session writes per client IP: 30 a minute
	// (one every 2 seconds), with a burst of 10.
	writeRate  = rate.Limit(0.5)
	writeBurst = 10
)

// New builds the HTTP router with all API routes registered. When staticDir is
// set, the built frontend in it is served for every other path.
//
// trustedProxies lists the IPs and CIDRs of the reverse proxies in front of
// the server; only they may set the client IP through X-Forwarded-For. With
// none, the client IP is the connection's address. Session writes are rate
// limited per client IP.
func New(db *sqlx.DB, staticDir string, trustedProxies []string) (*gin.Engine, error) {
	// gin.Default's Recovery can log request headers, which include cookies.
	r := gin.New()
	r.Use(gin.Logger(), recovery())
	// gin trusts every proxy unless told otherwise; nil trusts none.
	if len(trustedProxies) == 0 {
		trustedProxies = nil
	}
	if err := r.SetTrustedProxies(trustedProxies); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}
	writeLimit := ratelimit.New(writeRate, writeBurst, time.Now).Middleware()
	sessions := pomodoro.NewPostgresRepository(db)
	stopwatchSessions := stopwatch.NewStore()

	api := r.Group("/api")
	api.GET("/health", handler.Health(db))
	api.GET("/time", handler.ServerTime(time.Now))
	api.GET("/holidays", handler.Holidays(time.Now))
	api.GET("/colors", handler.Colors)
	api.GET("/units", handler.Units)
	api.GET("/units/convert", handler.ConvertUnits)
	api.GET("/lorem", handler.Lorem)
	// The image upload sets its own, larger limit in the handler.
	api.POST("/qr/decode", handler.QRDecode)

	// Every route that reads a request body belongs in jsonAPI or private (or,
	// like /qr/decode, must cap the body itself): api has no body limit.
	jsonAPI := api.Group("", middleware.BodyLimit(maxJSONBody))
	jsonAPI.POST("/qr", handler.QR)

	// Session logs are private per browser; only these routes set the cookie.
	// POST bodies must be JSON, so no cookie is issued for a rejected request.
	private := api.Group("", middleware.BodyLimit(maxJSONBody), handler.RequireJSON(), owner.Middleware())
	private.POST("/pomodoro/sessions", writeLimit, handler.CreatePomodoroSession(sessions, time.Now))
	private.GET("/pomodoro/sessions", handler.ListPomodoroSessions(sessions, time.Now))
	private.POST("/stopwatch/sessions", writeLimit, handler.CreateStopwatchSession(stopwatchSessions, time.Now))
	private.GET("/stopwatch/sessions", handler.ListStopwatchSessions(stopwatchSessions))
	private.DELETE("/stopwatch/sessions/:id", writeLimit, handler.DeleteStopwatchSession(stopwatchSessions))

	if staticDir != "" {
		r.NoRoute(serveFrontend(staticDir))
	}
	return r, nil
}

// serveFrontend serves files from dir and falls back to index.html, so
// client-side routes like /tools/qr-code load the app. Unknown /api paths
// stay a JSON 404.
func serveFrontend(dir string) gin.HandlerFunc {
	index := filepath.Join(dir, "index.html")
	return func(c *gin.Context) {
		p := path.Clean("/" + c.Request.URL.Path)
		if p == "/api" || strings.HasPrefix(p, "/api/") ||
			(c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}

		file := filepath.Join(dir, filepath.FromSlash(p))
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			if strings.HasPrefix(p, "/assets/") {
				// Vite puts a content hash in these file names.
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			}
			c.File(file)
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.File(index)
	}
}
