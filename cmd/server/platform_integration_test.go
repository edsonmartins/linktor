//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/database"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// TestPlatformHTTP exercises the real production route table end to end:
// startup seeding, login/refresh, super_admin isolation on real tenant routes
// (403), the authenticated WebSocket handshake and observability against
// PostgreSQL. The env guards below pin the destructive fixture to the
// disposable per-executor database; composition symbols (accessGroups,
// registerAccessGroups, tenantRouteDeps, registerTenantRoutes, seedStartup)
// arrive with Task 18 — until then this file is the RED contract.
func TestPlatformHTTP(t *testing.T) {
	ctx := t.Context()
	require.Equal(t, "127.0.0.1", os.Getenv("LINKTOR_DATABASE_HOST"))
	require.Equal(t, "linktor_track_a_test", os.Getenv("LINKTOR_DATABASE_DATABASE"))
	port, err := strconv.Atoi(os.Getenv("LINKTOR_DATABASE_PORT"))
	require.NoError(t, err)
	db, err := database.NewPostgresDB(&config.DatabaseConfig{
		Host:         "127.0.0.1",
		Port:         port,
		Database:     "linktor_track_a_test",
		SSLMode:      "disable",
		User:         os.Getenv("LINKTOR_DATABASE_USER"),
		Password:     os.Getenv("LINKTOR_DATABASE_PASSWORD"),
		MaxOpenConns: 5,
		MaxIdleConns: 1,
		MaxLifetime:  5,
	})
	require.NoError(t, err)
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.Pool.Exec(ctx, q, args...)
		require.NoError(t, err)
	}
	exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	require.NoError(t, db.RunMigrations(ctx))
	t.Setenv("SEED_RESET_DESTRUCTIVE", "false")
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "")
	t.Setenv("SEED_SUPER_ADMIN_PASSWORD", "")
	require.NoError(t, seedStartup(ctx, db, false))
	var n int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n))
	require.Zero(t, n)
	pass := uuid.NewString()
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "not-an-email")
	t.Setenv("SEED_SUPER_ADMIN_PASSWORD", pass)
	require.NoError(t, seedStartup(ctx, db, false))
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n))
	require.Zero(t, n)
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "root@test.org")
	require.NoError(t, seedStartup(ctx, db, false))
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&n))
	require.Zero(t, n)
	users := database.NewUserRepository(db)
	tenantRepo := database.NewTenantRepository(db)
	tenantService := service.NewTenantService(tenantRepo, users, nil, nil)
	auditMw := middleware.NewAuditMiddleware(service.NewAuditService(database.NewAuditLogRepository(db)))
	hub := handlers.NewAgentHub()
	go hub.Run()
	auth := service.NewAuthService(users, &config.JWTConfig{Secret: uuid.NewString(), Issuer: "track-a", AccessTokenTTL: 15, RefreshTokenTTL: 168}, tenantRepo)
	keys := service.NewAPIKeyService(database.NewAPIKeyRepository(db))
	profile := handlers.NewAuthHandler(auth, service.NewUserService(users, tenantRepo), handlers.AuthCookieConfig{})
	obsService := service.NewObservabilityService(database.NewObservabilityRepository(db), nil)
	obs := handlers.NewObservabilityHandler(obsService)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Next()
		if c.FullPath() == "/api/v1/me" && c.Writer.Status() == 200 {
			tenant, ok := c.Get(middleware.TenantIDKey)
			require.True(t, ok)
			require.Equal(t, "", tenant)
			require.Equal(t, "super_admin", middleware.GetUserRole(c))
		}
	})
	api := r.Group("/api/v1")
	api.POST("/auth/login", profile.Login)
	api.POST("/auth/refresh", profile.RefreshToken)
	authMw := middleware.NewAuthMiddleware(auth, keys)
	groups := registerAccessGroups(api, authMw, nil, profile, obs, handlers.NewAdminTenantHandler(tenantService))
	require.NotNil(t, groups.platform)
	registerOwnerRoutes(groups.platform, handlers.NewPlatformOwnerHandler(service.NewUserService(users, tenantRepo)))
	require.NotNil(t, groups.protected)
	mountCalled := false
	groups.platform.GET("/admin/platform-probe", func(c *gin.Context) { mountCalled = true; c.Status(204) })
	registerTenantRoutes(groups.protected, tenantRouteDeps{
		tenantHandler:  handlers.NewTenantHandler(tenantService),
		tenantRepo:     tenantRepo,
		userHandler:    handlers.NewUserHandler(service.NewUserService(users, tenantRepo)),
		auditMw:        auditMw,
		authMiddleware: authMw,
		wsHandler:      handlers.NewWebSocketHandler(hub),
	})
	call := func(method, path, token string, body any, want int) []byte {
		t.Helper()
		b, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(token, "key:") {
			req.Header.Set(middleware.APIKeyHeader, strings.TrimPrefix(token, "key:"))
		} else if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, method, path)
		if want == 403 {
			require.Contains(t, w.Body.String(), `"code":"FORBIDDEN"`)
		}
		t.Logf("%s %s -> %d", method, path, w.Code)
		return w.Body.Bytes()
	}
	login := func(email string) handlers.LoginResponse {
		var out struct {
			Data handlers.LoginResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(call("POST", "/auth/login", "", gin.H{"email": email, "password": pass}, 200), &out))
		require.NotEmpty(t, out.Data.AccessToken)
		require.NotEmpty(t, out.Data.RefreshToken)
		return out.Data
	}
	root := login("root@test.org")
	var refreshed struct {
		Data handlers.RefreshResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(call("POST", "/auth/refresh", "", gin.H{"refresh_token": root.RefreshToken}, 200), &refreshed))
	require.NotEmpty(t, refreshed.Data.RefreshToken)
	for _, tok := range []string{root.AccessToken, refreshed.Data.AccessToken} {
		claims, err := auth.ValidateAccessToken(tok)
		require.NoError(t, err)
		require.Equal(t, "super_admin", claims.Role)
		require.Empty(t, claims.TenantID)
		require.Equal(t, root.User.ID, claims.UserID)
		me := call("GET", "/me", tok, nil, 200)
		require.Contains(t, string(me), `"tenant_id":""`)
		require.Contains(t, string(me), `"role":"super_admin"`)
	}
	token := refreshed.Data.AccessToken
	call("PUT", "/me", token, gin.H{"name": "Updated"}, 200)
	require.Contains(t, string(call("GET", "/me", token, nil, 200)), `"name":"Updated"`)
	require.False(t, mountCalled)
	call("GET", "/admin/platform-probe", token, nil, 204)
	require.True(t, mountCalled)
	var tenantRoutes []string
	for _, route := range r.Routes() {
		path := route.Path
		if !strings.HasPrefix(path, "/api/v1/") || path == "/api/v1/me" || strings.HasPrefix(path, "/api/v1/me/") ||
			strings.HasPrefix(path, "/api/v1/observability") || strings.HasPrefix(path, "/api/v1/admin/") ||
			strings.HasPrefix(path, "/api/v1/auth/") {
			continue
		}
		tenantRoutes = append(tenantRoutes, path)
		call(route.Method, strings.TrimPrefix(path, "/api/v1"), token, nil, 403)
	}
	require.Greater(t, len(tenantRoutes), 100)
	for _, path := range []string{"/api/v1/ws", "/api/v1/tenant", "/api/v1/users", "/api/v1/conversations"} {
		require.Contains(t, tenantRoutes, path)
	}
	for _, bad := range []string{"", "invalid", root.RefreshToken} {
		for _, path := range []string{"/me", "/tenant", "/observability/logs", "/ws", "/admin/platform-probe"} {
			call("GET", path, bad, nil, 401)
		}
	}
	t.Logf("real tenant routes=%d", len(tenantRoutes))
	ids := []string{uuid.NewString(), uuid.NewString()}
	for _, id := range ids {
		ch, contact, conv := uuid.NewString(), uuid.NewString(), uuid.NewString()
		exec(`INSERT INTO tenants(id,name,slug) VALUES ($1,'Test',$2)`, id, "t-"+id)
		exec(`INSERT INTO channels(id,tenant_id,name,type) VALUES ($1,$2,'Channel','webchat')`, ch, id)
		exec(`INSERT INTO contacts(id,tenant_id,name) VALUES ($1,$2,'Test')`, contact, id)
		exec(`INSERT INTO conversations(id,tenant_id,channel_id,contact_id) VALUES ($1,$2,$3,$4)`, conv, id, ch, contact)
		exec(`INSERT INTO messages(conversation_id,sender_type,content) VALUES ($1,'contact','text')`, conv)
		exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
		      VALUES ($1,'error','system','new',now()-interval '1 minute'),
		             ($1,'info','channel','old',now()-interval '40 days')`, id)
	}
	local, err := obsService.GetSystemStats(ctx, ids[0], entity.StatsPeriodDay)
	require.NoError(t, err)
	require.EqualValues(t, 1, local.Messages.Total)
	localLogs, err := obsService.GetLogs(ctx, ids[0], "", "", "", time.Now().Add(-time.Hour), time.Now(), 10, 0)
	require.NoError(t, err)
	require.Len(t, localLogs.Logs, 1)
	require.Equal(t, ids[0], localLogs.Logs[0].TenantID)
	removed, err := obsService.CleanupOldLogs(ctx, ids[0], 30)
	require.NoError(t, err)
	require.EqualValues(t, 1, removed)
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM message_logs WHERE tenant_id=$1 AND message='old'`, ids[1]).Scan(&n))
	require.Equal(t, 1, n)
	exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
	      VALUES ($1,'info','channel','old',now()-interval '40 days')`, ids[0])
	key, err := keys.Create(ctx, &service.CreateAPIKeyInput{TenantID: ids[0], Name: "Test"})
	require.NoError(t, err)
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	require.NoError(t, err)
	for _, role := range []string{"admin", "owner", "supervisor", "agent", "api", "super_admin"} {
		t.Logf("tenant role=%s", role)
		credential := "key:" + key.Key
		if role != "api" {
			u := entity.NewUser(ids[0], role+"@test.org", string(hash), "Tenant", entity.UserRole(role))
			u.ID = uuid.NewString()
			require.NoError(t, users.Create(ctx, u))
			credential = login(u.Email).AccessToken
		}
		for _, path := range []string{"/logs", "/stats", "/queue", "/queue/stream", "/whatsapp-version"} {
			call("GET", "/observability"+path, credential, nil, 403)
		}
		for _, path := range []string{"/logs/cleanup", "/queue/reset-consumer", "/whatsapp-version/check"} {
			call("POST", "/observability"+path, credential, nil, 403)
		}
		call("GET", "/admin/platform-probe", credential, nil, 403)
		for _, op := range [][2]string{{"POST", ""}, {"GET", ""}, {"GET", "/" + ids[0]}, {"PUT", "/" + ids[0]}} {
			call(op[0], "/admin/tenants"+op[1], credential, gin.H{}, 403)
		}
		wantTenant := 200
		if role == "super_admin" {
			wantTenant = 403
		}
		call("GET", "/tenant", credential, nil, wantTenant)
	}
	adminLogin := login("admin@test.org")
	// Prova-E: status transitions must leave the tenant's collections unchanged.
	// Named beforeRows because the platform block below declares `before` here.
	snapshot := func() []string {
		t.Helper()
		var values []string
		for _, source := range []string{
			"users x WHERE x.tenant_id=$1",
			"channels x WHERE x.tenant_id=$1",
			"messages x JOIN conversations v ON v.id=x.conversation_id WHERE v.tenant_id=$1",
			"message_logs x WHERE x.tenant_id=$1",
		} {
			var rows string
			q := fmt.Sprintf(`SELECT jsonb_agg(jsonb_build_array(x.xmin::text,x.ctid::text,to_jsonb(x)) ORDER BY x.id)::text FROM %s`, source)
			require.NoError(t, db.Pool.QueryRow(ctx, q, ids[0]).Scan(&rows))
			require.NotEmpty(t, rows)
			values = append(values, rows)
		}
		return values
	}
	beforeRows := snapshot()
	target, e := tenantRepo.FindByID(ctx, ids[0])
	require.NoError(t, e)
	for _, status := range []entity.TenantStatus{"suspended", "active"} {
		target.Status = status
		require.NoError(t, tenantRepo.Update(ctx, target))
		current, e := tenantRepo.FindByID(ctx, ids[0])
		require.NoError(t, e)
		require.Equal(t, status, current.Status)
		if status == "suspended" {
			call("POST", "/auth/login", "", gin.H{"email": "admin@test.org", "password": pass}, 403)
			call("POST", "/auth/refresh", "", gin.H{"refresh_token": adminLogin.RefreshToken}, 403)
			call("GET", "/tenant", adminLogin.AccessToken, nil, 200)
			call("GET", "/admin/platform-probe", token, nil, 204)
		}
		for i, rows := range snapshot() {
			require.True(t, beforeRows[i] == rows, "status=%s coleção=%d", status, i)
		}
		t.Logf("status=%s: quatro conjuntos preservados", status)
	}
	call("POST", "/auth/refresh", "", gin.H{"refresh_token": adminLogin.RefreshToken}, 200)
	conflict := call("POST", "/users", adminLogin.AccessToken, gin.H{"email": "root@test.org", "password": pass, "name": "Dup", "role": "agent"}, 409)
	require.Contains(t, string(conflict), `"code":"CONFLICT"`)
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE email='root@test.org'`).Scan(&n))
	require.Equal(t, 1, n)
	require.Equal(t, root.User.ID, login("root@test.org").User.ID)
	ownerBase := "/admin/tenants/" + ids[1] + "/owner"
	ownerA := login("owner@test.org")
	for _, op := range []struct{ method, path string }{
		{"GET", ownerBase}, {"POST", ownerBase},
		{"PUT", ownerBase + "/password"}, {"PUT", ownerBase + "/status"},
	} {
		call(op.method, op.path, "", nil, 401)
		for _, jwt := range []string{adminLogin.AccessToken, ownerA.AccessToken} {
			call(op.method, op.path, jwt, nil, 403)
		}
	}
	body := gin.H{"tenant_id": ids[0], "email": "OWNER@Test.org", "name": "B", "password": "12345678"}
	call("POST", ownerBase, token, body, 409)
	body["email"] = "ROOT@test.org"
	call("POST", ownerBase, token, body, 409)
	body["email"] = "B-owner@test.org"
	var createdOwner struct {
		Data handlers.UserResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(call("POST", ownerBase, token, body, 201), &createdOwner))
	require.Equal(t, ids[1], createdOwner.Data.TenantID)
	require.Equal(t, "owner", createdOwner.Data.Role)
	require.Equal(t, "active", createdOwner.Data.Status)
	require.NotEmpty(t, createdOwner.Data.ID)
	body["email"] = "other@test.org"
	call("POST", ownerBase, token, body, 409)
	call("GET", ownerBase, token, nil, 200)
	ownerLogin := func(p string, want int) string {
		t.Helper()
		raw := call("POST", "/auth/login", "", gin.H{"email": "B-OWNER@test.org", "password": p}, want)
		if want != 200 {
			return ""
		}
		var out struct {
			Data handlers.LoginResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(raw, &out))
		require.Equal(t, createdOwner.Data.ID, out.Data.User.ID)
		require.NotEmpty(t, out.Data.AccessToken)
		return out.Data.AccessToken
	}
	call("GET", "/users", ownerLogin("12345678", 200), nil, 200)
	for _, method := range []string{"PUT", "DELETE"} {
		change := gin.H{"status": "inactive"}
		call(method, "/users/"+ownerA.User.ID, adminLogin.AccessToken, change, 403)
		call(method, "/users/"+createdOwner.Data.ID, adminLogin.AccessToken, change, 404)
	}
	hashBefore, err := users.FindByID(ctx, createdOwner.Data.ID)
	require.NoError(t, err)
	call("PUT", ownerBase+"/password", token, gin.H{"password": "abcdefgh"}, 200)
	hashAfter, err := users.FindByID(ctx, createdOwner.Data.ID)
	require.NoError(t, err)
	require.NotEqual(t, hashBefore.PasswordHash, hashAfter.PasswordHash)
	ownerLogin("12345678", 401)
	ownerLogin("abcdefgh", 200)
	call("PUT", ownerBase+"/status", token, gin.H{"status": "inactive"}, 200)
	ownerLogin("abcdefgh", 401)
	call("PUT", ownerBase+"/status", token, gin.H{"status": "active"}, 200)
	ownerLogin("abcdefgh", 200)
	wsSrv := httptest.NewServer(r)
	t.Cleanup(wsSrv.Close)
	wsBase := "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/api/v1/ws"
	conn, resp, err := websocket.DefaultDialer.Dial(wsBase+"?token="+url.QueryEscape(token),
		http.Header{"Cookie": {"access_token=" + adminLogin.AccessToken}})
	require.NoError(t, err)
	require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	var connected handlers.WSMessage
	require.NoError(t, conn.ReadJSON(&connected))
	require.Equal(t, handlers.WSEventConnected, connected.Type)
	payload, ok := connected.Payload.(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, ids[0], payload["tenant_id"])
	require.Equal(t, adminLogin.User.ID, payload["user_id"])
	require.NoError(t, conn.Close())
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?token="+url.QueryEscape(adminLogin.AccessToken), nil)
	if resp != nil {
		resp.Body.Close()
	}
	require.Error(t, err)
	var logs entity.LogsResponse
	require.NoError(t, json.Unmarshal(call("GET", "/observability/logs", token, nil, 200), &logs))
	require.EqualValues(t, 2, logs.Total)
	require.Len(t, logs.Logs, 2)
	require.ElementsMatch(t, ids, []string{logs.Logs[0].TenantID, logs.Logs[1].TenantID})
	var stats entity.SystemStats
	require.NoError(t, json.Unmarshal(call("GET", "/observability/stats", token, nil, 200), &stats))
	require.EqualValues(t, 2, stats.Messages.Total)
	require.EqualValues(t, 2, stats.Errors.Last24h)
	require.Equal(t, 2, stats.Channels.Total)
	require.EqualValues(t, 2, stats.Conversations.Active)
	result := call("POST", "/observability/logs/cleanup", token, gin.H{"retention_days": 30}, 200)
	require.JSONEq(t, `{"success":true,"deleted_count":2}`, string(result))
	for _, id := range ids {
		var total, recent int
		require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE message='new')
			FROM message_logs WHERE tenant_id=$1`, id).Scan(&total, &recent))
		require.Equal(t, 1, total)
		require.Equal(t, 1, recent)
	}
	t.Logf("tenants=%v logs=%d messages=%d removed=2 retained=2", ids, logs.Total, stats.Messages.Total)
	next := uuid.NewString()
	call("PUT", "/me/password", token, gin.H{"current_password": pass, "new_password": next}, 200)
	pass = next
	require.Equal(t, root.User.ID, login("root@test.org").User.ID)
	rootToken := login("root@test.org").AccessToken
	const base = "/admin/tenants"
	for _, op := range [][2]string{{"POST", ""}, {"GET", ""}, {"GET", "/" + ids[0]}, {"PUT", "/" + ids[0]}} {
		call(op[0], base+op[1], "", gin.H{}, 401)
	}
	for _, route := range r.Routes() {
		if strings.HasPrefix(route.Path, "/api/v1"+base) {
			require.NotEqual(t, "DELETE", route.Method)
		}
	}
	foreign := entity.NewUser(ids[1], "foreign@test.org", string(hash), "Foreign", entity.UserRoleAgent)
	foreign.ID = uuid.NewString()
	require.NoError(t, users.Create(ctx, foreign))
	call("GET", "/users/"+foreign.ID, adminLogin.AccessToken, nil, 404)
	call("PUT", "/tenant", adminLogin.AccessToken, gin.H{"status": "suspended", "plan": "enterprise", "tenant_id": ids[1]}, 200)
	own, err := tenantRepo.FindByID(ctx, ids[0])
	require.NoError(t, err)
	require.Equal(t, entity.TenantStatusActive, own.Status)
	require.Equal(t, entity.PlanFree, own.Plan)
	other, err := tenantRepo.FindByID(ctx, ids[1])
	require.NoError(t, err)
	one := func(method, path string, body any, want int) entity.Tenant {
		var out struct{ Data entity.Tenant }
		require.NoError(t, json.Unmarshal(call(method, path, rootToken, body, want), &out))
		return out.Data
	}
	deltaPayload := gin.H{"name": "Delta", "slug": "track-b", "settings": gin.H{"key": "value"}}
	created := one("POST", base, deltaPayload, 201)
	require.Equal(t, entity.PlanFree, created.Plan)
	require.Equal(t, entity.GetPlanLimits(entity.PlanFree), created.Limits)
	require.Equal(t, entity.TenantStatusActive, created.Status)
	call("POST", base, rootToken, deltaPayload, 409)
	path := base + "/" + created.ID
	edited := one("PUT", path, gin.H{"name": "Edited Delta"}, 200)
	require.Equal(t, "Edited Delta", edited.Name)
	before := one("GET", path, nil, 200)
	for _, st := range []entity.TenantStatus{"suspended", "active"} {
		got := one("PUT", path+"?tenant_id="+ids[1], gin.H{"status": st, "tenant_id": ids[1]}, 200)
		require.Equal(t, st, got.Status)
		saved := one("GET", path, nil, 200)
		before.Status, before.UpdatedAt = st, saved.UpdatedAt
		require.Equal(t, before, saved)
		for _, q := range []string{"DELTA", "TRACK-B"} {
			var out struct {
				Data []entity.Tenant
				Meta handlers.MetaResponse
			}
			require.NoError(t, json.Unmarshal(call("GET", base+"?page=1&page_size=1&status="+string(st)+"&q="+q, rootToken, nil, 200), &out))
			require.Equal(t, []entity.Tenant{saved}, out.Data)
			require.EqualValues(t, 1, out.Meta.TotalItems)
			require.Equal(t, 1, out.Meta.PageSize)
		}
	}
	again, err := tenantRepo.FindByID(ctx, ids[1])
	require.NoError(t, err)
	require.Equal(t, other, again)
}
