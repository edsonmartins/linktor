package handlers

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	app "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

// TestPlatformOwner fixes the HTTP contract of the platform owner routes
// (GET/POST /admin/tenants/:id/owner, PUT /password, PUT /status) through the
// real middleware chain (Authenticate + RequireRole("super_admin") +
// RequirePlatformScope) with JWTs produced by real logins over mocks: the
// authorization decision is exercised, never simulated.
func TestPlatformOwner(t *testing.T) {
	ctx := t.Context()
	users, tenants := testutil.NewMockUserRepository(), testutil.NewMockTenantRepository()
	a, b := uuid.NewString(), uuid.NewString()
	for _, id := range []string{a, b} {
		x := entity.NewTenant("Tenant", id, entity.PlanFree)
		x.ID = id
		require.NoError(t, tenants.Create(ctx, x))
	}
	auth := service.NewAuthService(users, &config.JWTConfig{Secret: uuid.NewString(), Issuer: "test", AccessTokenTTL: 15, RefreshTokenTTL: 168}, tenants)
	hash, err := service.HashPassword("12345678")
	require.NoError(t, err)
	token := func(id, email string, role entity.UserRole) string {
		u := entity.NewUser(id, email, hash, "User", role)
		u.ID = uuid.NewString()
		require.NoError(t, users.Create(ctx, u))
		res, err := auth.Login(ctx, email, "12345678")
		require.NoError(t, err)
		return res.AccessToken
	}
	root := token("", "root@test.org", entity.UserRoleSuperAdmin)
	admin := token(a, "admin@test.org", entity.UserRoleAdmin)
	r := gin.New()
	mw := middleware.NewAuthMiddleware(auth, nil)
	g := r.Group("/api/v1", mw.Authenticate(), mw.RequireRole("super_admin"), middleware.RequirePlatformScope())
	NewPlatformOwnerHandler(service.NewUserService(users, tenants)).Register(g)
	call := func(tok, method, id, suffix, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin/tenants/"+id+"/owner"+suffix, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, method, suffix)
		text := w.Body.String()
		require.NotContains(t, text, `"password"`)
		require.NotContains(t, text, "password_hash")
		require.NotContains(t, text, "12345678")
		require.NotContains(t, text, "$2")
		return text
	}
	body := fmt.Sprintf(`{"tenant_id":"%s","role":"admin","name":" Maria ","email":" Maria@Test.org ","password":"12345678"}`, a)
	pass := `{"password":"abcdefgh"}`
	active := `{"status":"active"}`
	for _, op := range []struct{ method, suffix, body string }{
		{"GET", "", ""},
		{"POST", "", body},
		{"PUT", "", body},
		{"PUT", "/password", pass},
		{"PUT", "/status", active},
	} {
		call("", op.method, b, op.suffix, op.body, 401)
		call(admin, op.method, b, op.suffix, op.body, 403)
		for _, bad := range []string{"bad", uuid.NewString()} {
			require.Contains(t, call(root, op.method, bad, op.suffix, op.body, 404), "TENANT_NOT_FOUND")
		}
		if op.method != "POST" {
			out := call(root, op.method, b, op.suffix, op.body, 404)
			require.Contains(t, out, "USER_NOT_FOUND")
			require.Contains(t, out, "Owner not found")
		}
		if op.method != "GET" {
			call(root, op.method, b, op.suffix, "{", 400)
		}
	}
	for _, bad := range []string{
		strings.Replace(body, "Maria ", " ", 1),
		strings.Replace(body, "Maria@Test.org", "bad", 1),
		strings.Replace(body, "12345678", "1234567", 1),
		`{}`,
	} {
		call(root, "POST", b, "", bad, 400)
	}
	for _, email := range []string{"ADMIN@test.org", "ROOT@test.org"} {
		require.Contains(t, call(root, "POST", b, "", strings.Replace(body, "Maria@Test.org", email, 1), 409), "Email already in use")
	}
	out := call(root, "POST", b, "", body, 201)
	for _, v := range []string{`"tenant_id":"` + b + `"`, `"role":"owner"`, `"status":"active"`, `"email":"maria@test.org"`} {
		require.Contains(t, out, v)
	}
	require.Contains(t, call(root, "GET", b, "", "", 200), `"role":"owner"`)
	require.Contains(t, call(root, "POST", b, "", body, 409), "Tenant already has an owner")
	call(root, "PUT", b, "/password", `{"password":"short"}`, 400)
	require.Contains(t, call(root, "PUT", b, "/password", pass, 200), "Owner password updated")
	call(root, "PUT", b, "/status", `{"status":"suspended"}`, 400)
	for _, status := range []string{"inactive", "active"} {
		field := `"status":"` + status + `"`
		out = call(root, "PUT", b, "/status", `{`+field+`,"role":"agent"}`, 200)
		require.Contains(t, out, field)
		require.Contains(t, out, `"role":"owner"`)
	}
	update := func(name, email string) string {
		return fmt.Sprintf(`{"name":%q,"email":%q}`, name, email)
	}
	for _, bad := range []string{
		`{"email":"new@test.org"}`,
		`{"name":"New Name"}`,
		`{"name":"   ","email":"new@test.org"}`,
		`{"name":"New Name","email":"bad"}`,
	} {
		call(root, "PUT", b, "", bad, 400)
	}
	for _, email := range []string{"ADMIN@test.org", "ROOT@test.org"} {
		require.Contains(t, call(root, "PUT", b, "", update("Maria", email), 409), "Email already in use")
	}
	out = call(root, "PUT", b, "", update(" Maria Editada ", " NOVA@Test.org "), 200)
	for _, v := range []string{`"name":"Maria Editada"`, `"email":"nova@test.org"`, `"role":"owner"`, `"status":"active"`} {
		require.Contains(t, out, v)
	}
	require.Contains(t, call(root, "PUT", b, "", update("Maria Editada", "nova@test.org"), 200), `"email":"nova@test.org"`)
	require.Contains(t, call(root, "GET", b, "", "", 200), `"email":"nova@test.org"`)
	_, err = auth.Login(ctx, "nova@test.org", "abcdefgh")
	require.NoError(t, err)
	_, err = auth.Login(ctx, "maria@test.org", "abcdefgh")
	require.Equal(t, app.ErrCodeInvalidCredentials, app.GetAppError(err).Code)
	tenants.Tenants[a].Limits.MaxUsers = 1
	require.Contains(t, call(root, "POST", a, "", strings.Replace(body, "Maria@Test.org", "free@test.org", 1), 402), "QUOTA_EXCEEDED")
}
