package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupUserTest(t *testing.T) (*UserHandler, *testutil.MockUserRepository, *testutil.MockTenantRepository) {
	t.Helper()

	userRepo := testutil.NewMockUserRepository()
	tenantRepo := testutil.NewMockTenantRepository()

	userService := service.NewUserService(userRepo, tenantRepo)
	handler := NewUserHandler(userService)

	return handler, userRepo, tenantRepo
}

func TestUserHandler_List(t *testing.T) {
	handler, userRepo, _ := setupUserTest(t)

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Email:    "alice@example.com",
		Name:     "Alice",
		Role:     entity.UserRoleAdmin,
		Status:   entity.UserStatusActive,
	}
	userRepo.Users["user-2"] = &entity.User{
		ID:       "user-2",
		TenantID: "tenant-1",
		Email:    "bob@example.com",
		Name:     "Bob",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	w, c := newTestContext(http.MethodGet, "/users", nil)
	c.Set("tenant_id", "tenant-1")

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.True(t, resp.Success)
	assert.NotNil(t, resp.Data)
	assert.NotNil(t, resp.Meta)

	dataList, ok := resp.Data.([]interface{})
	require.True(t, ok)
	assert.Len(t, dataList, 2)
}

func TestUserHandler_List_NoTenantID(t *testing.T) {
	handler, _, _ := setupUserTest(t)

	w, c := newTestContext(http.MethodGet, "/users", nil)
	// Do not set tenant_id

	handler.List(c)

	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestUserHandler_Get(t *testing.T) {
	handler, userRepo, _ := setupUserTest(t)

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Email:    "alice@example.com",
		Name:     "Alice",
		Role:     entity.UserRoleAdmin,
		Status:   entity.UserStatusActive,
	}

	w, c := newTestContext(http.MethodGet, "/users/user-1", nil)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "user-1"}}

	handler.Get(c)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.True(t, resp.Success)

	dataMap := resp.Data.(map[string]interface{})
	assert.Equal(t, "user-1", dataMap["id"])
	assert.Equal(t, "alice@example.com", dataMap["email"])
	assert.Equal(t, "Alice", dataMap["name"])
}

func TestUserHandler_Get_NotFound(t *testing.T) {
	handler, _, _ := setupUserTest(t)

	w, c := newTestContext(http.MethodGet, "/users/nonexistent", nil)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "nonexistent"}}

	handler.Get(c)

	assert.NotEqual(t, http.StatusOK, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.False(t, resp.Success)
}

func TestUserHandler_Get_WrongTenant(t *testing.T) {
	handler, userRepo, _ := setupUserTest(t)

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-2",
		Email:    "alice@example.com",
		Name:     "Alice",
		Role:     entity.UserRoleAdmin,
		Status:   entity.UserStatusActive,
	}

	w, c := newTestContext(http.MethodGet, "/users/user-1", nil)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "user-1"}}

	handler.Get(c)

	assert.Equal(t, http.StatusNotFound, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.False(t, resp.Success)
	assert.Equal(t, "NOT_FOUND", resp.Error.Code)
}

func TestUserHandler_Create(t *testing.T) {
	handler, _, tenantRepo := setupUserTest(t)

	tenantRepo.Tenants["tenant-1"] = &entity.Tenant{
		ID:   "tenant-1",
		Name: "Test Tenant",
		Slug: "test-tenant",
	}

	body := CreateUserRequest{
		Email:    "new@example.com",
		Password: "password123",
		Name:     "New User",
		Role:     "agent",
	}

	w, c := newTestContext(http.MethodPost, "/users", body)
	c.Set("tenant_id", "tenant-1")

	handler.Create(c)

	assert.Equal(t, http.StatusCreated, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.True(t, resp.Success)

	dataMap := resp.Data.(map[string]interface{})
	assert.Equal(t, "new@example.com", dataMap["email"])
	assert.Equal(t, "New User", dataMap["name"])
	assert.Equal(t, "agent", dataMap["role"])
}

func TestUserHandler_Create_InvalidBody(t *testing.T) {
	handler, _, _ := setupUserTest(t)

	// Missing required fields
	body := map[string]string{
		"email": "bad",
	}

	w, c := newTestContext(http.MethodPost, "/users", body)
	c.Set("tenant_id", "tenant-1")

	handler.Create(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.False(t, resp.Success)
	assert.Equal(t, "VALIDATION_ERROR", resp.Error.Code)
}

func TestUserHandler_Update(t *testing.T) {
	handler, userRepo, _ := setupUserTest(t)

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Email:    "alice@example.com",
		Name:     "Alice",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	newName := "Alice Updated"
	body := UpdateUserRequest{
		Name: &newName,
	}

	w, c := newTestContext(http.MethodPut, "/users/user-1", body)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "user-1"}}

	handler.Update(c)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.True(t, resp.Success)

	dataMap := resp.Data.(map[string]interface{})
	assert.Equal(t, "Alice Updated", dataMap["name"])
}

func TestUserHandler_Update_NotFound(t *testing.T) {
	handler, _, _ := setupUserTest(t)

	newName := "Updated"
	body := UpdateUserRequest{
		Name: &newName,
	}

	w, c := newTestContext(http.MethodPut, "/users/nonexistent", body)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "nonexistent"}}

	handler.Update(c)

	assert.NotEqual(t, http.StatusOK, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.False(t, resp.Success)
}

func TestUserHandler_Delete(t *testing.T) {
	handler, userRepo, _ := setupUserTest(t)

	userRepo.Users["user-2"] = &entity.User{
		ID:       "user-2",
		TenantID: "tenant-1",
		Email:    "bob@example.com",
		Name:     "Bob",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	w, c := newTestContext(http.MethodDelete, "/users/user-2", nil)
	c.Set("tenant_id", "tenant-1")
	c.Set("user_id", "user-1") // Different from the user being deleted
	c.Params = gin.Params{{Key: "id", Value: "user-2"}}

	handler.Delete(c)

	gotCode := w.Code
	if gotCode == http.StatusOK {
		gotCode = c.Writer.Status()
	}
	assert.Equal(t, http.StatusNoContent, gotCode)
}

func TestUserHandler_Delete_SelfDeletion(t *testing.T) {
	handler, userRepo, _ := setupUserTest(t)

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Email:    "alice@example.com",
		Name:     "Alice",
		Role:     entity.UserRoleAdmin,
		Status:   entity.UserStatusActive,
	}

	w, c := newTestContext(http.MethodDelete, "/users/user-1", nil)
	c.Set("tenant_id", "tenant-1")
	c.Set("user_id", "user-1") // Same as the user being deleted
	c.Params = gin.Params{{Key: "id", Value: "user-1"}}

	handler.Delete(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var resp Response
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.False(t, resp.Success)
	assert.Equal(t, "VALIDATION_ERROR", resp.Error.Code)
}

// checkTenantHTTP exercises one tenant user-management request through the
// real handler + service stack behind the production middleware chain
// (RequireTenantUser + RequireRole("admin","owner")) reproduced from
// cmd/server/main.go, without token or database. Every call gets a fresh
// fixture: tenant "a" with owner/admin/member, a foreign-tenant owner, and a
// platform super_admin, so the actor and the target roles are both realistic.
func checkTenantHTTP(t *testing.T, actor, method, path string, body any, want int, code string) {
	t.Helper()
	h, repo, tenants := setupUserTest(t)
	tenants.Tenants["a"] = &entity.Tenant{ID: "a"}
	for _, x := range []struct {
		id, tenant string
		role       entity.UserRole
	}{
		{"owner", "a", "owner"}, {"admin", "a", "admin"}, {"member", "a", "agent"},
		{"foreign", "b", "owner"}, {"root", "", "super_admin"},
	} {
		repo.Users[x.id] = &entity.User{ID: x.id, TenantID: x.tenant, Role: x.role,
			Email: x.id + "@Test.Org", Name: x.id, Status: "active"}
	}
	before := make(map[string]entity.User)
	for id, u := range repo.Users {
		before[id] = *u
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.TenantIDKey, "a")
		c.Set(middleware.UserIDKey, actor)
		c.Set(middleware.UserRoleKey, actor)
		c.Next()
	}, middleware.RequireTenantUser(), middleware.NewAuthMiddleware(nil, nil).RequireRole("admin", "owner"))
	r.POST("/users", h.Create)
	r.GET("/users", h.List)
	r.PUT("/users/:id", h.Update)
	r.DELETE("/users/:id", h.Delete)
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	if body == nil {
		raw = nil
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, want, w.Code, "%s %s %s", method, path, w.Body.String())
	if want >= 400 {
		require.Len(t, repo.Users, len(before))
		for id, old := range before {
			require.Equal(t, &old, repo.Users[id])
		}
		if actor != "owner" && actor != "admin" {
			var denied struct {
				Code string `json:"code"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &denied))
			require.Equal(t, code, denied.Code)
			return
		}
	}
	var resp Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if want >= 400 {
		require.NotNil(t, resp.Error)
		require.Equal(t, code, resp.Error.Code)
		if want == 403 {
			require.Equal(t, "Owner account is managed by platform", resp.Error.Message)
		}
		if want == 409 {
			require.Equal(t, "Email already in use", resp.Error.Message)
		}
		return
	}
	require.True(t, resp.Success)
	switch method {
	case "POST":
		fields := body.(map[string]string)
		data := resp.Data.(map[string]any)
		u := repo.Users[data["id"].(string)]
		require.NotNil(t, u)
		require.Equal(t, "a", u.TenantID)
		require.Equal(t, "a", data["tenant_id"])
		require.Equal(t, fields["role"], string(u.Role))
		require.Equal(t, "new@test.org", u.Email)
	case "GET":
		list := resp.Data.([]any)
		require.Len(t, list, 3)
		for _, item := range list {
			require.Equal(t, "a", item.(map[string]any)["tenant_id"])
		}
	case "PUT":
		fields := body.(map[string]string)
		u := repo.Users["member"]
		if v, ok := fields["role"]; ok {
			require.Equal(t, v, string(u.Role))
		}
		if v, ok := fields["status"]; ok {
			require.Equal(t, v, string(u.Status))
		}
		if v, ok := fields["name"]; ok {
			require.Equal(t, v, u.Name)
		}
		require.Equal(t, "member@Test.Org", u.Email)
	}
}

// TestTenantUsersHTTP fixes the tenant user HTTP matrix (spec-04 R1-R3): Gin
// binding guards role/status at the boundary, the service guards delegation
// and global email uniqueness, and the handler guards owner protection. RED
// until the handler is fixed: binding has no role/status validation, explicit
// null role/status reaches the service as nil (200), emails with spaces are
// rejected by Gin before the service trims them, and owner self-deletion is
// short-circuited by the handler's self-delete check before the owner guard.
func TestTenantUsersHTTP(t *testing.T) {
	post := func(role, email string) map[string]string {
		return map[string]string{"tenant_id": "b", "role": role, "email": email, "password": "password123", "name": "New"}
	}
	t.Run("binding", func(t *testing.T) {
		for _, bad := range []string{"owner", "super_admin", "unknown", ""} {
			require.Error(t, binding.Validator.ValidateStruct(&UpdateUserRequest{Role: &bad}))
			require.Error(t, binding.Validator.ValidateStruct(&UpdateUserRequest{Status: &bad}))
		}
	})
	for _, actor := range []string{"owner", "admin"} {
		t.Run(actor, func(t *testing.T) {
			for i, role := range []string{"admin", "supervisor", "agent"} {
				t.Run("create/"+role, func(t *testing.T) {
					checkTenantHTTP(t, actor, "POST", "/users", post(role, "New@Test.Org"), 201, "")
				})
				t.Run("update/"+role, func(t *testing.T) {
					status := []string{"active", "inactive", "suspended"}[i]
					checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]string{"role": role, "status": status, "email": "other@test.org"}, 200, "")
				})
			}
			for _, role := range []string{"owner", "super_admin", "", "unknown"} {
				t.Run("deny-post/"+role, func(t *testing.T) {
					checkTenantHTTP(t, actor, "POST", "/users", post(role, "new@test.org"), 400, "VALIDATION_ERROR")
				})
				t.Run("deny-put/"+role, func(t *testing.T) {
					checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]string{"role": role}, 400, "VALIDATION_ERROR")
				})
			}
			for _, field := range []string{"role", "status"} {
				t.Run("null-put/"+field, func(t *testing.T) {
					checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]any{field: nil}, 400, "VALIDATION_ERROR")
				})
			}
			t.Run("partial", func(t *testing.T) {
				checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]string{"name": "Renamed"}, 200, "")
				checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]string{"role": "supervisor"}, 200, "")
				checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]string{"status": "inactive"}, 200, "")
			})
			for field, value := range map[string]string{"name": "Edit", "role": "agent", "status": "inactive", "avatar_url": "https://example.org/a"} {
				t.Run("protect/"+field, func(t *testing.T) {
					checkTenantHTTP(t, actor, "PUT", "/users/owner", map[string]string{field: value}, 403, "FORBIDDEN")
				})
			}
			t.Run("protect/delete", func(t *testing.T) {
				checkTenantHTTP(t, actor, "DELETE", "/users/owner", nil, 403, "FORBIDDEN")
			})
			for _, target := range []string{"foreign", "root"} {
				t.Run("hidden/"+target, func(t *testing.T) {
					checkTenantHTTP(t, actor, "PUT", "/users/"+target, map[string]string{"name": "Changed"}, 404, "USER_NOT_FOUND")
					checkTenantHTTP(t, actor, "DELETE", "/users/"+target, nil, 404, "USER_NOT_FOUND")
				})
			}
			for _, email := range []string{"MEMBER@test.org", "FOREIGN@test.org", "ROOT@test.org", " foreign@test.org "} {
				t.Run("taken/"+email, func(t *testing.T) {
					checkTenantHTTP(t, actor, "POST", "/users", post("agent", email), 409, "CONFLICT")
				})
			}
			t.Run("trim", func(t *testing.T) {
				checkTenantHTTP(t, actor, "POST", "/users", post("agent", " New@Test.Org "), 201, "")
				checkTenantHTTP(t, actor, "POST", "/users", post("agent", " bad "), 400, "VALIDATION_ERROR")
			})
			checkTenantHTTP(t, actor, "PUT", "/users/member", map[string]string{"status": "deleted"}, 400, "VALIDATION_ERROR")
			checkTenantHTTP(t, actor, "GET", "/users", nil, 200, "")
		})
	}
	checkTenantHTTP(t, "admin", "DELETE", "/users/admin", nil, 400, "VALIDATION_ERROR")
	for _, actor := range []string{"agent", "supervisor", "super_admin"} {
		checkTenantHTTP(t, actor, "POST", "/users", post("agent", "new@test.org"), 403, "FORBIDDEN")
	}
}
