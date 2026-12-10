package handler

import (
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
)

// RequireJSON rejects POST requests whose Content-Type is not
// application/json (parameters such as charset are fine) with a 415.
// ShouldBindJSON ignores the header, so without this a cross-origin form or
// fetch sending text/plain, which browsers allow without a CORS preflight,
// could reach the handlers.
func RequireJSON() gin.HandlerFunc {
	return func(c *gin.Context) {
		// ParseMediaType lower-cases the type and drops parameters; on a
		// malformed value it returns "", which is rejected too.
		mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if c.Request.Method == http.MethodPost && mediaType != "application/json" {
			c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, gin.H{"error": "Content-Type must be application/json"})
			return
		}
		c.Next()
	}
}
