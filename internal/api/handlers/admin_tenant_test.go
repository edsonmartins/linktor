package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

func TestAdminTenantHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := testutil.NewMockTenantRepository()
	h := NewAdminTenantHandler(service.NewTenantService(repo, nil, nil, nil))
	r := gin.New()
	role, tenant := "super_admin", ""
	auth := middleware.NewAuthMiddleware(nil, nil)
	g := r.Group("/admin/tenants", func(c *gin.Context) {
		c.Set(middleware.UserRoleKey, role)
		c.Set(middleware.TenantIDKey, tenant)
	}, auth.RequireRole(string(entity.UserRoleSuperAdmin)), middleware.RequirePlatformScope())
	g.POST("", h.Create)
	g.GET("", h.List)
	g.GET("/:id", h.Get)
	g.PUT("/:id", h.Update)
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/admin/tenants"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, "%s %s %s: %s", method, path, body, w.Body.String())
		if code := map[int]string{400: "VALIDATION_ERROR", 404: "TENANT_NOT_FOUND", 409: "CONFLICT"}[want]; code != "" {
			var out Response
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
			require.NotNil(t, out.Error)
			require.Equal(t, code, out.Error.Code)
		}
		if want == 403 {
			require.Contains(t, w.Body.String(), `"code":"FORBIDDEN"`)
		}
		return w.Body.Bytes()
	}
	decode := func(b []byte) entity.Tenant {
		var out struct{ Data entity.Tenant }
		require.NoError(t, json.Unmarshal(b, &out))
		return out.Data
	}
	for _, v := range []string{"null", `""`, `"free"`, `"professional"`} {
		call("POST", "", `{"name":"A","slug":"a","plan":`+v+`}`, 400)
	}
	for _, body := range []string{`null`, `{`, `{} {}`, `{}`, `{"name":"A","slug":"A"}`, `{"name":" ","slug":"a"}`, `{"name":"A","slug":"a","settings":{"x":null}}`, `{"name":"A","slug":"a","settings":null}`} {
		call("POST", "", body, 400)
	}
	require.Empty(t, repo.Tenants)
	const body = `{"name":" Alpha ","slug":"needle","settings":{"old":"1"},"tenant_id":"ignored"}`
	a := decode(call("POST", "", body, 201))
	require.NoError(t, uuid.Validate(a.ID))
	require.Equal(t, "Alpha", a.Name)
	require.Equal(t, entity.PlanFree, a.Plan)
	require.Equal(t, entity.TenantStatusActive, a.Status)
	require.Equal(t, entity.GetPlanLimits(entity.PlanFree), a.Limits)
	require.Equal(t, map[string]string{"old": "1"}, a.Settings)
	call("POST", "", body, 409)
	b := decode(call("POST", "", `{"name":"Beta","slug":"beta"}`, 201))
	require.Equal(t, map[string]string{}, b.Settings)
	path := "/" + a.ID
	require.Equal(t, a, decode(call("GET", path+"?tenant_id="+b.ID, "", 200)))
	for _, id := range []string{"bad", uuid.NewString()} {
		call("GET", "/"+id, "", 404)
		call("PUT", "/"+id, `{}`, 404)
	}
	for _, bad := range []string{`{`, `null`, `{"slug":"needle"}`, `{"slug":null}`, `{"plan":null}`, `{"plan":"free"}`, `{"limits":{}}`, `{"limits":null}`, `{"status":"bad"}`, `{"status":null}`, `{"name":null}`, `{"name":" "}`, `{"settings":[]}`, `{"settings":null}`, `{"settings":{"a":1}}`, `{"settings":{"a":null}}`} {
		call("PUT", path, bad, 400)
	}
	require.Equal(t, a, decode(call("GET", path, "", 200)))
	got := decode(call("PUT", path+"?tenant_id="+b.ID, `{"tenant_id":"`+b.ID+`","status":"suspended"}`, 200))
	a.UpdatedAt, a.Status = got.UpdatedAt, entity.TenantStatusSuspended
	require.Equal(t, a, got)
	require.Equal(t, b, decode(call("GET", "/"+b.ID, "", 200)))
	call("GET", "?status=unknown", "", 400)
	for _, v := range []struct {
		query             string
		page, size, total int
		ids               []string
	}{
		{"?status=suspended&q=%20NEEDLE%20", 1, 20, 1, []string{a.ID}},
		{"?page=0&page_size=101&q=alpha", 1, 20, 1, []string{a.ID}},
		{"?page=x&page_size=0&status=active", 1, 20, 1, []string{b.ID}},
		{"?page=2&page_size=1&status=suspended", 2, 1, 1, []string{}},
		{"?status=cancelled", 1, 20, 0, []string{}},
		{"?q=absent", 1, 20, 0, []string{}},
	} {
		var out struct {
			Data []entity.Tenant
			Meta MetaResponse
		}
		require.NoError(t, json.Unmarshal(call("GET", v.query, "", 200), &out))
		require.NotNil(t, out.Data)
		ids := []string{}
		for _, x := range out.Data {
			ids = append(ids, x.ID)
		}
		require.Equal(t, v.ids, ids)
		pages := (v.total + v.size - 1) / v.size
		require.Equal(t, MetaResponse{Page: v.page, PageSize: v.size, TotalItems: int64(v.total), TotalPages: pages, HasPrev: v.page > 1, HasNext: v.page < pages}, out.Meta)
	}
	got = decode(call("PUT", path, `{"name":" New ","settings":{"new":"2"}}`, 200))
	require.Equal(t, "New", got.Name)
	require.Equal(t, entity.TenantStatusSuspended, got.Status)
	require.Equal(t, map[string]string{"new": "2"}, got.Settings)
	got = decode(call("PUT", path, `{"status":"active","settings":{}}`, 200))
	require.Equal(t, map[string]string{}, got.Settings)
	require.Equal(t, entity.TenantStatusActive, got.Status)
	require.Equal(t, got, decode(call("GET", path, "", 200)))
	for _, role = range []string{"admin", "owner", "agent", "super_admin"} {
		tenant = a.ID
		call("POST", "", body, 403)
		call("GET", "", "", 403)
		call("GET", path, "", 403)
		call("PUT", path, `{}`, 403)
	}
}
