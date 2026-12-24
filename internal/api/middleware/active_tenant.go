package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)

// AllowWebhookTenant gates a webhook delivery on the tenant being active, using
// the shared TenantAccess policy. It aborts the request when the tenant is
// inactive (403) or the lookup fails (500) and reports whether the request may
// continue. No body is read, no secret validated, no dedup invoked here.
func AllowWebhookTenant(c *gin.Context, repo repository.TenantRepository, id string) bool {
	ok, err := (service.TenantAccess{Repo: repo}).IsTenantActive(c.Request.Context(), id)
	if err != nil {
		c.AbortWithStatusJSON(500, gin.H{"error": "tenant lookup failed"})
		return false
	}
	if !ok {
		c.AbortWithStatusJSON(403, gin.H{"error": "tenant inactive"})
		return false
	}
	return true
}

// RequireActiveTenant blocks inactive tenants on webhook routes by resolving the
// channel's tenant from the :channelId path param. A missing channel delegates to
// the original handler instead of inventing a response; Teams-style routes without
// a :channelId pass through to their own pre-authenticated delivery flow.
func RequireActiveTenant(channels repository.ChannelRepository, tenants repository.TenantRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.Param("channelId")
		if id == "" {
			c.Next()
			return
		}
		ch, err := channels.FindByID(c.Request.Context(), id)
		if apperrors.IsNotFound(err) || (err == nil && ch == nil) {
			c.Next()
			return
		}
		if err != nil {
			c.AbortWithStatusJSON(500, gin.H{"error": "channel lookup failed"})
			return
		}
		if AllowWebhookTenant(c, tenants, ch.TenantID) {
			c.Next()
		}
	}
}

// RequireActiveSender blocks inactive tenants on the authenticated group route
// that publishes directly. It reuses the TenantAccess policy and surfaces the
// domain error (403 FORBIDDEN "Tenant is inactive") via abortWithError.
func RequireActiveSender(tenants repository.TenantRepository) gin.HandlerFunc {
	access := service.TenantAccess{Repo: tenants}
	return func(c *gin.Context) {
		if err := access.Require(c.Request.Context(), GetTenantID(c)); err != nil {
			abortWithError(c, apperrors.GetAppError(err))
			return
		}
		c.Next()
	}
}
