package middleware

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
)

// TestActiveTenant pins the Gin contract for the future active-tenant guards:
// RequireActiveTenant blocks inactive tenants on the webhook routes (Teams
// passes through to its own pre-authenticated delivery flow), and
// RequireActiveSender blocks them on the group route. Tenant not found maps to
// 403, unexpected failures to 500, and a missing channel delegates to the
// original handler instead of inventing a response.
func TestActiveTenant(t *testing.T) {
	channels, tenants := testutil.NewMockChannelRepository(), testutil.NewMockTenantRepository()
	channels.Channels["ch"] = &entity.Channel{ID: "ch", TenantID: "t"}
	tenant := &entity.Tenant{ID: "t", Status: "suspended"}
	tenants.Tenants["t"] = tenant
	r := gin.New()
	called := 0
	end := func(c *gin.Context) {
		called++
		b, e := io.ReadAll(c.Request.Body)
		require.NoError(t, e)
		require.Equal(t, "raw", string(b))
		c.Status(204)
	}
	hooks := r.Group("/webhooks", RequireActiveTenant(channels, tenants))
	hooks.Any("/whatsapp/:channelId", end)
	hooks.POST("/teams", end)
	r.POST("/group", func(c *gin.Context) {
		c.Set(TenantIDKey, "t")
		c.Set(UserRoleKey, APIKeyRole)
		c.Next()
	}, RequireTenantUser(), RequireActiveSender(tenants), end)
	call := func(method, path string, want, hits int) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader("raw")))
		require.Equal(t, want, w.Code)
		require.Equal(t, hits, called)
		if want == 403 && path != "/group" {
			require.JSONEq(t, `{"error":"tenant inactive"}`, w.Body.String())
		}
		if want == 403 && path == "/group" {
			require.Contains(t, w.Body.String(), "FORBIDDEN")
		}
	}
	p := "/webhooks/whatsapp/ch"
	call("POST", p, 403, 0)
	call("GET", p, 403, 0)
	call("POST", "/webhooks/teams", 204, 1)
	t.Run("group", func(t *testing.T) {
		call("POST", "/group", 403, 1)
	})
	tenant.Status = "cancelled"
	call("POST", p, 403, 1)
	tenant.Status = "active"
	call("POST", p, 204, 2)
	call("POST", "/group", 204, 3)
	tenants.ReturnError = apperrors.New(apperrors.ErrCodeTenantNotFound, "missing")
	call("POST", p, 403, 3)
	tenants.ReturnError = apperrors.Internal("db")
	call("POST", p, 500, 3)
	channels.ReturnError = apperrors.Internal("db")
	call("POST", p, 500, 3)
	channels.ReturnError = apperrors.New(apperrors.ErrCodeChannelNotFound, "missing")
	call("POST", p, 204, 4)
}
