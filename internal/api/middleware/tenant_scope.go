package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)

// RequireTenantUser guards tenant-scoped routes: super admins and tenantless
// callers have no tenant context to act in, so they are rejected with 403.
func RequireTenantUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		if GetUserRole(c) == string(entity.UserRoleSuperAdmin) || GetTenantID(c) == "" {
			abortWithError(c, apperrors.Forbidden("tenant user required"))
			return
		}
		c.Next()
	}
}

// RequirePlatformScope guards platform-admin routes: it only passes for
// tenantless callers and complements, never replaces, RequireRole.
func RequirePlatformScope() gin.HandlerFunc {
	return func(c *gin.Context) {
		if GetTenantID(c) != "" {
			abortWithError(c, apperrors.Forbidden("platform scope required"))
			return
		}
		c.Next()
	}
}
