package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestPlatformScopes pins the tenant-scope guard matrix: RequireTenantUser
// rejects super_admin (with or without tenant) and tenantless callers;
// RequirePlatformScope only passes for an empty tenant, complementing
// RequireRole("super_admin") instead of replacing it.
func TestPlatformScopes(t *testing.T) {
	m := NewAuthMiddleware(nil, nil)
	for _, tc := range []struct {
		role, tenant             string
		tenantCode, platformCode int
	}{
		{"super_admin", "", 403, 204},
		{"super_admin", "A", 403, 403},
		{"admin", "", 403, 403},
		{"owner", "A", 204, 403},
		{"admin", "A", 204, 403},
		{"agent", "A", 204, 403},
		{"supervisor", "A", 204, 403},
		{APIKeyRole, "A", 204, 403},
	} {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set(UserRoleKey, tc.role)
			c.Set(TenantIDKey, tc.tenant)
			c.Next()
		})
		called := false
		end := func(c *gin.Context) {
			called = true
			c.Status(204)
		}
		r.GET("/tenant", RequireTenantUser(), end)
		r.GET("/platform", m.RequireRole("super_admin"), RequirePlatformScope(), end)
		for path, want := range map[string]int{"/tenant": tc.tenantCode, "/platform": tc.platformCode} {
			called = false
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			require.Equal(t, want, w.Code, "%s %s", tc.role, path)
			require.Equal(t, want == 204, called)
			if want == 403 {
				require.Contains(t, w.Body.String(), `"code":"FORBIDDEN"`)
			}
		}
	}
}
