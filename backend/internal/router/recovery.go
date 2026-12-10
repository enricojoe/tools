package router

import (
	"errors"
	"log"
	"net/http"
	"runtime/debug"
	"syscall"

	"github.com/gin-gonic/gin"
)

// recovery turns a handler panic into a 500 JSON response. Unlike
// gin.Recovery it never logs the request: Gin's dump of a broken-pipe request
// would include the Cookie header, and so the tools_sid session cookie. Only
// the panic value and stack trace are logged.
//
// If the client went away (broken pipe, connection reset) or the response has
// already started, nothing more is written.
func recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				// Deliberate abort used by net/http; let the server handle it.
				panic(v)
			}
			if isClientGone(v) {
				log.Printf("panic: client connection closed: %v", v)
				c.Abort()
				return
			}
			log.Printf("panic recovered: %v\n%s", v, debug.Stack())
			if c.Writer.Written() {
				c.Abort()
				return
			}
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		}()
		c.Next()
	}
}

// isClientGone reports whether a panic value is a write to a connection the
// client has already closed.
func isClientGone(v any) bool {
	err, ok := v.(error)
	return ok && (errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET))
}
