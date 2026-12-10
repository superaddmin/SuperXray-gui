package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/superaddmin/SuperXray-gui/v2/database"
)

// DatabaseLeaseMiddleware drains active requests before a database import.
// The import handler and dependency probe acquire their own leases.
func DatabaseLeaseMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		route := c.FullPath()
		if !strings.HasSuffix(route, "/server/importDB") && !strings.HasSuffix(route, "/api/v1/health/dependencies") {
			release := database.AcquireReadLease()
			defer release()
		}
		c.Next()
	}
}
