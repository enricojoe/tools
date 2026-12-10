package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"backend/internal/owner"
)

// requireOwner returns the owner key of the request. Without one (the owner
// middleware is not installed on the route) it answers 500 and returns false,
// so a handler can never fall back to a shared empty owner.
func requireOwner(c *gin.Context) (string, bool) {
	id := owner.From(c)
	if id == "" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not identify session"})
		return "", false
	}
	return id, true
}
