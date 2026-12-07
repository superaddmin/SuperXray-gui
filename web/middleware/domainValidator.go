// Package middleware provides HTTP middleware functions for the SuperXray web panel,
// including domain validation and URL redirection utilities.
package middleware

import (
	"net"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// DomainValidatorMiddleware returns a Gin middleware that validates the request domain.
// It extracts the host from the request, strips any port number, and compares it
// against the configured domain. Requests from unauthorized domains are rejected
// with HTTP 403 Forbidden status.
func DomainValidatorMiddleware(domain string) gin.HandlerFunc {
	expected := strings.Trim(strings.TrimSpace(domain), "[]")
	return func(c *gin.Context) {
		host := strings.TrimSpace(c.Request.Host)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		} else {
			host = strings.Trim(host, "[]")
		}

		if !strings.EqualFold(host, expected) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}

		c.Next()
	}
}
