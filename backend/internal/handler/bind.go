package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// bindJSON decodes the JSON request body into dst. On failure it responds
// with 413 when the body exceeded the size limit and 400 otherwise, and
// returns false.
func bindJSON(c *gin.Context, dst any) bool {
	err := c.ShouldBindJSON(dst)
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
		return false
	}
	badRequest(c, "invalid JSON body")
	return false
}
