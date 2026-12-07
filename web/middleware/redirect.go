package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// RedirectMiddleware returns a Gin middleware that handles URL redirections.
// It provides backward compatibility by redirecting old '/xui' paths to new '/panel' paths,
// including API endpoints. The middleware performs permanent redirects (301) for SEO purposes.
func RedirectMiddleware(basePath string) gin.HandlerFunc {
	redirects := []struct {
		from string
		to   string
	}{
		{from: basePath + "panel/API", to: basePath + "panel/api"},
		{from: basePath + "xui/API", to: basePath + "panel/api"},
		{from: basePath + "xui", to: basePath + "panel"},
	}

	return func(c *gin.Context) {
		path := c.Request.URL.Path
		for _, rule := range redirects {
			if strings.HasPrefix(path, rule.from) {
				newPath := rule.to + path[len(rule.from):]
				if c.Request.URL.RawQuery != "" {
					newPath += "?" + c.Request.URL.RawQuery
				}
				c.Redirect(http.StatusMovedPermanently, newPath)
				c.Abort()
				return
			}
		}

		c.Next()
	}
}
