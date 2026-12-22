# Super admin de plataforma — trilha A da issue #13 — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Autenticar um `super_admin` sem tenant e reservar a ele a observabilidade global, isolando as rotas de tenant.

**Architecture:** PostgreSQL guarda `NULL`; o repositório traduz para `TenantID == ""` sem mudar interfaces, login ou JWT. Gin separa perfil comum, plataforma e tenant antes dos handlers. Somente as consultas de observabilidade especificadas tratam escopo vazio como global.

**Tech Stack:** Go 1.26.0, Gin, pgx/v5, Goose v3, PostgreSQL 16 com pgvector, bcrypt, testify, httptest.

## Global Constraints

- Fonte: [spec 01, R1–R4](spec-01-platform-super-admin.md); [orquestrador, Tasks 8 e 14–16](plano-issue-13-orchestrator.md). Apenas `E:\projetos\linktor-13-foundation`, `feat/issue-13-super-admin-foundation`, base `main` em `e57fc38`. Executar somente após `APROVADO` do plano.
- Sem gestão de tenants/owner, suspensão, novas validações do CRUD de usuários, UI, revogação ou reconsulta por request. Não criar `00024`. Sem credenciais padrão de plataforma. Identificadores e comentários em inglês.
- Apenas o controlador despacha (`dev-junior`, revisão por `revisor-pleno`, fallbacks e ciclo do `AGENTS.md`). Um arquivo por tarefa, sem commit pelo implementador. **Commit (controller only):** após o relato, antes da revisão, atualizar o índice com `code-review-graph update` (se outra branch, `code-review-graph build`), commitar serialmente só o arquivo da tarefa. Liberar dependentes apenas após aprovação e commit.
- Em cada tarefa de teste, escrever primeiro o teste indicado; em cada implementação, reproduzir o vermelho antes da edição e repetir **Verify** depois. Rodar `gofmt -w` apenas no arquivo Go da tarefa. Guardar comando, SHA, saída relevante e status nos relatos, nunca senhas, hashes, JWT ou chaves. Uma falha de ambiente, teste ausente ou skip não vale como vermelho/verde. Símbolo novo ausente é vermelho de contrato; exigir também as falhas comportamentais SQL abaixo.
- Blocos Go mostram os corpos a inserir, com imports pelos nomes usados: módulo `github.com/msgfy/linktor`, pacotes locais conforme mapa, `config` em `internal/infrastructure/config`, `apperrors` em `pkg/errors`, `logger` em `pkg/logger`, `github.com/stretchr/testify/require`, `github.com/google/uuid`, `golang.org/x/crypto/bcrypt`, `github.com/gin-gonic/gin`. Testes no pacote do arquivo de produção, sem sufixo `_test` no package. Todos os `*_integration_test.go` iniciam com `//go:build integration` e linha vazia. Sem `t.Parallel()`.

---

## Mapa de arquivos e decisões

| Produção | Teste novo | Responsabilidade |
|---|---|---|
| `internal/domain/entity/user.go` | `internal/domain/entity/platform_user_test.go` | Papel e JSON; `internal/domain/entity/role.go` já exclui nomes desconhecidos, não editar. |
| `internal/infrastructure/database/migrations/00023_super_admin_platform_user.sql` (novo) | `internal/infrastructure/database/migrations_00023_integration_test.go` | Nulabilidade e reversão destrutiva restrita; fixture descartável. |
| `internal/api/middleware/tenant_scope.go` (novo) | `internal/api/middleware/tenant_scope_test.go` | Guardas; `internal/api/middleware/auth.go` já põe as claims inclusive vazias e oferece `RequireRole`/`abortWithError`. |
| `internal/application/service/user.go` | `internal/application/service/user_test.go` (modificar) | Propagar conflito do repositório como 409; não implementar as regras da trilha D. |
| `internal/api/handlers/websocket.go` | `internal/api/handlers/websocket_test.go` (modificar) | Identidade do WebSocket vem do contexto autenticado; remover releitura do JWT. |
| `internal/infrastructure/database/user_repo.go` | `internal/infrastructure/database/platform_user_integration_test.go` | Tradução de UUID, INV-001, colisão com identidade de plataforma no `Create` e desempate do `FindByEmail` para a conta de plataforma. Interface estável: `pkg/testutil/mock_repos.go` não precisa mudar; o mock real está em `pkg/testutil/mock_user_repo.go`, somente leitura. |
| `internal/infrastructure/database/observability_repo.go` | `internal/infrastructure/database/platform_observability_integration_test.go` | SQL por escopo, mantendo `GetLogsByChannel` restrito. |
| `internal/infrastructure/database/seed.go` | `internal/infrastructure/database/platform_seed_integration_test.go` | Bootstrap validado e independente do seed demo; reset não apaga a conta de plataforma. |
| `cmd/server/main.go` | `cmd/server/platform_integration_test.go` | Startup, grupos de produção (`platform`/`protected`), registro real das rotas de tenant testável e contrato `platform` para B/E; testar via `internal/api/handlers/observability.go` → `internal/application/service/observability.go` → PostgreSQL. Ambos já repassam o tenant sem rejeitar `""`; não duplicar lógica. |

Nenhuma escrita fora do mapa. `internal/api/handlers/user.go` aceita hoje role arbitrária em update: **não** confiar somente no nome do papel para liberar plataforma. Exigir também tenant vazio, sem implementar o CRUD da trilha D. O servidor em `release` pula `db.Seed`: chamar somente o bootstrap nesse ramo, nunca habilitar demo por causa das novas envs.

**Contrato exportado de montagem para as trilhas B (spec 02) e E (spec 05):** `registerAccessGroups` tem a assinatura `func registerAccessGroups(api *gin.RouterGroup, auth *middleware.AuthMiddleware, limiter *middleware.RateLimiter, profile *handlers.AuthHandler, obs *handlers.ObservabilityHandler) accessGroups` e retorna `accessGroups{platform, protected *gin.RouterGroup}`, ambos não nulos; `platform` fica sob `api` (`/api/v1`) com a cadeia `Authenticate()`, rate limit, `RequireRole("super_admin")` e `RequirePlatformScope()`, e `protected` com `Authenticate()`, rate limit e `RequireTenantUser()`. A chamada em `main` é `groups := registerAccessGroups(api, authMiddleware, rateLimiter, authHandler, observabilityHandler)`; `groups.platform` é o ponto único de montagem de B/E a partir de `main` (onde `tenantService`, `userService` etc. estão em escopo): B monta `/admin/tenants` e `/admin/tenants/:id` nele (ex.: `registerAdminTenantRoutes(groups.platform, handlers.NewAdminTenantHandler(tenantService))`) e E monta `/admin/tenants/:id/owner` e demais verbos do owner nele. B/E não recriam grupo nem guardas, não usam o `platform` local de dentro de `registerAccessGroups` como contrato e não registram rotas de plataforma em `protected`. Serviços necessários a B/E entram como novos parâmetros: nas funções de registro chamadas em `main` com `groups.platform`, ou — se alguma trilha estender `registerAccessGroups` para registrar internamente — como novos parâmetros da assinatura, com ambos os chamadores (`main` e `TestPlatformHTTP` da T17) atualizados e o retorno `accessGroups{platform, protected}` preservado. **Para o orquestrador:** atualizar os planos B/E a este contrato antes dos gates de execução (B não pode chamar `registerAdminTenantRoutes(platform, ...)` dentro de `registerAccessGroups` sem passar `tenantService`/handler como novo parâmetro; prefira montar em `main` sobre `groups.platform`; E mantém o retorno `accessGroups` e, se registrar dentro de `registerAccessGroups`, passa `userService` como novo parâmetro e atualiza os dois chamadores). `internal/api/handlers/user.go`, `internal/application/service/user.go` e `internal/infrastructure/database/user_repo.go` são tocados também por D/E; rebase resolve os acréscimos.

### Preparação e isolamento (PowerShell na raiz)

Reservar leitura do pacote e suas dependências enquanto roda cada `go test` (inclusive migrations embarcadas); não misturar uma edição concorrente com a coleta de evidência. Usar um PostgreSQL descartável por executor de integração, sem volumes; em uma mesma sessão, serializar os comandos que usam o mesmo banco. Inicializar na sessão de cada executor:

```powershell
if ((git branch --show-current) -ne 'feat/issue-13-super-admin-foundation') { throw 'wrong branch' }
go version
$env:LINKTOR_DATABASE_HOST='127.0.0.1'
$env:LINKTOR_DATABASE_DATABASE='linktor_track_a_test'
$env:LINKTOR_DATABASE_USER='linktor'
$env:LINKTOR_DATABASE_PASSWORD=[guid]::NewGuid().ToString('N')
$pg = docker run --rm -d -p 127.0.0.1::5432 -e "POSTGRES_DB=$env:LINKTOR_DATABASE_DATABASE" -e "POSTGRES_USER=$env:LINKTOR_DATABASE_USER" -e "POSTGRES_PASSWORD=$env:LINKTOR_DATABASE_PASSWORD" pgvector/pgvector:pg16
if ($LASTEXITCODE -ne 0) { throw 'postgres unavailable' }
$env:LINKTOR_DATABASE_PORT=((docker port $pg 5432/tcp) -split ':')[-1]
docker exec $pg pg_isready -h 127.0.0.1 -U linktor -d linktor_track_a_test
```

Só executar com `accepting connections` na instância criada; repetir `pg_isready` se ainda inicializando. As fixtures **apagam o schema public**; nunca apontar para base compartilhada. Ao terminar, inclusive em falha, `docker stop $pg`. Sem Docker, exigir PostgreSQL real equivalente, exclusivo e descartável nas mesmas variáveis; sem banco, bloquear o gate.

## Phase 1: Contratos independentes

> **Execution:** nível 1 sem barreira; 5 tarefas, um subagente independente por tarefa, despacho imediato conforme disponibilidade dos arquivos.

### Task 1: Contrato de identidade e RBAC

**Depends on:** []

**Files:**
- Create: `internal/domain/entity/platform_user_test.go`

**Verify:** `go test -count=1 -v ./internal/domain/entity -run '^TestPlatformRole$'`

**Interfaces:** consome `NewUser`, `SystemRoleNames`, `SystemRolePermissions`, `Role.Has`; produz `TestPlatformRole(t *testing.T)`.

- [ ] Escrever o teste em `package entity`:

```go
func TestPlatformRole(t *testing.T) {
    u := NewUser("", "root@example.test", "hash", "Root", UserRoleSuperAdmin)
    b, err := json.Marshal(u)
    require.NoError(t, err)
    require.Contains(t, string(b), `"role":"super_admin"`)
    require.Contains(t, string(b), `"tenant_id":""`)
    require.NotContains(t, SystemRoleNames(), string(u.Role))
    require.Empty(t, SystemRolePermissions(string(u.Role)))
    require.False(t, u.IsAdmin() || u.CanManageUsers() || u.CanManageChannels())
    owner := Role{Permissions: SystemRolePermissions(SystemRoleOwner)}
    require.Contains(t, owner.Permissions, Permission{Resource:"*", Action:ActionManage})
    require.True(t, owner.Has("any", ActionDelete))
}
```

- [ ] **Done:** registrar `undefined: UserRoleSuperAdmin` em Verify; entregar só o teste.

### Task 2: Provar 22 → 23 → 22 em PostgreSQL

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/database/migrations_00023_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestMigration00023Platform$'`

**Interfaces:** reusa `testDBConfig(t)`, `newGooseProvider(t, db)` e `seedBareTenant(t, ctx, db)`; produz `platformDB(t *testing.T, version int64) *PostgresDB` e o teste.

- [ ] Criar fixture com guarda antes de qualquer reset, e teste em `package database`:

```go
func platformDB(t *testing.T, version int64) *PostgresDB {
    t.Helper()
    cfg := testDBConfig(t)
    require.Equal(t, "linktor_track_a_test", cfg.Database)
    require.Equal(t, "127.0.0.1", cfg.Host)
    db, err := NewPostgresDB(cfg)
    require.NoError(t, err)
    t.Cleanup(db.Close)
    _, err = db.Pool.Exec(t.Context(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
    require.NoError(t, err)
    _, err = newGooseProvider(t,db).UpTo(t.Context(),version)
    require.NoError(t, err)
    return db
}

func TestMigration00023Platform(t *testing.T) {
    ctx := t.Context()
    db := platformDB(t,22)
    p := newGooseProvider(t,db)
    check := func(version int64, nullable string) {
        v, err := p.GetDBVersion(ctx)
        require.NoError(t,err)
        require.Equal(t,version,v)
        var got string
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT is_nullable FROM information_schema.columns
            WHERE table_schema='public' AND table_name='users' AND column_name='tenant_id'`).Scan(&got))
        require.Equal(t,nullable,got)
        t.Logf("version=%d nullable=%s",v,got)
    }
    check(22,"NO")
    a := seedBareTenant(t,ctx,db)
    _, err := db.Pool.Exec(ctx,`INSERT INTO users(tenant_id,email,password_hash,name,role)
        VALUES ($1,'member@test.org','h','A','agent'),($1,'legacy@test.org','h','B','super_admin')`,a)
    require.NoError(t,err)
    _, err = p.UpTo(ctx,23)
    require.NoError(t,err)
    check(23,"YES")
    const insert = `INSERT INTO users(tenant_id,email,password_hash,name,role)
        VALUES (NULL,'platform@test.org','h','Root','super_admin')`
    _, err = db.Pool.Exec(ctx,insert)
    require.NoError(t,err)
    _, err = p.DownTo(ctx,22)
    require.NoError(t,err)
    check(22,"NO")
    var total, kept int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*),count(*) FILTER (WHERE tenant_id=$1) FROM users`,a).Scan(&total,&kept))
    require.Equal(t,2,total)
    require.Equal(t,2,kept)
    _, err = db.Pool.Exec(ctx,insert)
    var pgErr *pgconn.PgError
    require.ErrorAs(t,err,&pgErr)
    require.Equal(t,"23502",pgErr.Code)
}
```

- [ ] **Done:** importar `github.com/jackc/pgx/v5/pgconn`; registrar versão 22 real e falha ao alcançar 23, não falha de extensão ou conexão.

### Task 3: Matriz das guardas de escopo

**Depends on:** []

**Files:**
- Create: `internal/api/middleware/tenant_scope_test.go`

**Verify:** `go test -count=1 -v ./internal/api/middleware -run '^TestPlatformScopes$'`

**Interfaces:** consome `UserRoleKey`, `TenantIDKey`; especifica `RequireTenantUser() gin.HandlerFunc` e `RequirePlatformScope() gin.HandlerFunc` em composição com `RequireRole`.

- [ ] Escrever a matriz em `package middleware`, sem simular sucesso após abort:

```go
func TestPlatformScopes(t *testing.T) {
    m := NewAuthMiddleware(nil,nil)
    for _, tc := range []struct{ role, tenant string; tenantCode, platformCode int }{
        {"super_admin","",403,204},{"super_admin","A",403,403},{"admin","",403,403},
        {"owner","A",204,403},{"admin","A",204,403},{"agent","A",204,403},
        {"supervisor","A",204,403},{APIKeyRole,"A",204,403},
    } {
        r := gin.New()
        r.Use(func(c *gin.Context){ c.Set(UserRoleKey,tc.role); c.Set(TenantIDKey,tc.tenant); c.Next() })
        called := false
        end := func(c *gin.Context){ called = true; c.Status(204) }
        r.GET("/tenant",RequireTenantUser(),end)
        r.GET("/platform",m.RequireRole("super_admin"),RequirePlatformScope(),end)
        for path, want := range map[string]int{"/tenant":tc.tenantCode,"/platform":tc.platformCode} {
            called = false
            w := httptest.NewRecorder()
            r.ServeHTTP(w,httptest.NewRequest("GET",path,nil))
            require.Equal(t,want,w.Code,"%s %s",tc.role,path)
            require.Equal(t,want==204,called)
            if want==403 { require.Contains(t,w.Body.String(),`"code":"FORBIDDEN"`) }
        }
    }
}
```

- [ ] **Done:** Verify acusa funções de escopo ausentes, sem falha nos imports.

### Task 4: Contrato de propagação do conflito de e-mail no serviço

**Depends on:** []

**Files:**
- Modify: `internal/application/service/user_test.go` (só acrescentar o teste e o import de `pkg/errors`)

**Verify:** `go test -count=1 -v ./internal/application/service -run '^TestUserService_Create_RepoConflictPropagates$'`

**Interfaces:** consome `setupUserService`, `MockUserRepository.ReturnError`, `CreateUserInput`; produz `TestUserService_Create_RepoConflictPropagates(t *testing.T)`.

- [ ] Em `package service`, importar `pkg/errors` e acrescentar o teste (o repositório devolve `*errors.AppError` de conflito; hoje o serviço o reembrulha como `INTERNAL_ERROR`):

```go
func TestUserService_Create_RepoConflictPropagates(t *testing.T) {
    svc, userRepo, _ := setupUserService()
    userRepo.ReturnError = errors.New(errors.ErrCodeConflict, "Email already in use")

    _, err := svc.Create(context.Background(), &CreateUserInput{
        TenantID: "tenant-1",
        Email:    "taken@test.org",
        Password: "password123",
        Name:     "User",
        Role:     entity.UserRoleAgent,
    })

    var app *errors.AppError
    require.ErrorAs(t, err, &app)
    assert.Equal(t, errors.ErrCodeConflict, app.Code)
}
```

- [ ] **Done:** Verify acusa `INTERNAL_ERROR` em vez de `CONFLICT`, sem falha nos imports.

### Task 5: Contrato de identidade do WebSocket pelo contexto

**Depends on:** []

**Files:**
- Modify: `internal/api/handlers/websocket_test.go` (só alterar `TestNewWebSocketHandler` e acrescentar os dois testes)

**Verify:** `go test -count=1 -v ./internal/api/handlers -run '^(TestWebSocketHandler_UsesContextIdentity|TestWebSocketHandler_RequiresContextIdentity|TestNewWebSocketHandler)$'`

**Interfaces:** consome `NewAgentHub`, `WebSocketHandler`, `WSMessage`, `WSEventConnected`, `middleware.UserIDKey`/`TenantIDKey`/`UserEmailKey`; especifica `NewWebSocketHandler(hub *AgentHub) *WebSocketHandler` (sem segredo JWT) e `HandleConnection` lendo apenas o contexto.

- [ ] Em `package handlers`, importar `net/http`, `net/http/httptest`, `strings`, `time`, `github.com/gorilla/websocket` e `github.com/msgfy/linktor/internal/api/middleware`; substituir `TestNewWebSocketHandler` (remove a asserção de `jwtSecret` e a chamada de 2 argumentos) e acrescentar:

```go
func TestNewWebSocketHandler(t *testing.T) {
    gin.SetMode(gin.TestMode)
    hub := NewAgentHub()
    handler := NewWebSocketHandler(hub)
    require.NotNil(t, handler)
    assert.Equal(t, hub, handler.hub)
}

func TestWebSocketHandler_UsesContextIdentity(t *testing.T) {
    gin.SetMode(gin.TestMode)
    hub := NewAgentHub()
    go hub.Run()
    h := NewWebSocketHandler(hub)
    r := gin.New()
    r.Use(func(c *gin.Context) {
        c.Set(middleware.UserIDKey, "user-1")
        c.Set(middleware.TenantIDKey, "tenant-1")
        c.Set(middleware.UserEmailKey, "agent@test.org")
        c.Next()
    })
    r.GET("/ws", h.HandleConnection)
    srv := httptest.NewServer(r)
    t.Cleanup(srv.Close)

    conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?token=ignored", nil)
    require.NoError(t, err)
    require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
    defer conn.Close()
    require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
    var msg WSMessage
    require.NoError(t, conn.ReadJSON(&msg))
    require.Equal(t, WSEventConnected, msg.Type)
    payload, ok := msg.Payload.(map[string]interface{})
    require.True(t, ok)
    require.Equal(t, "user-1", payload["user_id"])
    require.Equal(t, "tenant-1", payload["tenant_id"])
}

func TestWebSocketHandler_RequiresContextIdentity(t *testing.T) {
    gin.SetMode(gin.TestMode)
    h := NewWebSocketHandler(NewAgentHub())
    r := gin.New()
    r.GET("/ws", h.HandleConnection)
    w := httptest.NewRecorder()
    r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ws?token=x", nil))
    require.Equal(t, http.StatusUnauthorized, w.Code)
}
```

- [ ] **Done:** Verify falha por aridade/símbolo ausente (vermelho de contrato) e, após o verde de T9, o token de query é ignorado e a identidade é a do contexto.

## Phase 2: Implementações de contrato

> **Execution:** nível 2 sem barreira; 4 tarefas, um subagente independente por tarefa, despachado assim que suas dependências estiverem aprovadas e commitadas e seu arquivo livre.

### Task 6: Representar o papel sem herdar privilégios de tenant

**Depends on:** [1]

**Files:**
- Modify: `internal/domain/entity/user.go:10-29`

**Verify:** `go test -count=1 -v ./internal/domain/entity -run '^TestPlatformRole$'`

**Interfaces:** consome o contrato de T1; produz `entity.UserRoleSuperAdmin` tipado `UserRole`.

- [ ] Reproduzir o vermelho. No bloco `const` de `UserRole`, inserir a constante; manter a tag do campo e documentar seu valor vazio:

```go
UserRoleSuperAdmin UserRole = "super_admin"
```

```go
TenantID string `json:"tenant_id"` // Empty for platform users.
```

- [ ] **Done:** Verify verde sem alterar helpers de tenant nem o registro de papéis.

### Task 7: Aplicar migration reversível

**Depends on:** [2]

**Files:**
- Create: `internal/infrastructure/database/migrations/00023_super_admin_platform_user.sql`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestMigration00023Platform$'`

**Interfaces:** teste de T2; produz versão Goose 23, mantendo FK e baseline.

- [ ] Confirmar vermelho de T2, criar:

```sql
-- +goose Up
ALTER TABLE users ALTER COLUMN tenant_id DROP NOT NULL;

-- +goose Down
-- Destructive rollback: platform super admins are permanently deleted.
DELETE FROM users WHERE role = 'super_admin' AND tenant_id IS NULL;
ALTER TABLE users ALTER COLUMN tenant_id SET NOT NULL;
```

- [ ] **Done:** Verify exibe `22 NO`, `23 YES`, `22 NO`, preserva os dois registros de tenant e comprova SQLSTATE `23502`. Não apagar outros nulos para forçar o rollback.

### Task 8: Propagar o conflito de e-mail do repositório

**Depends on:** [4]

**Files:**
- Modify: `internal/application/service/user.go:79-82`

**Verify:** `go test -count=1 -v ./internal/application/service -run '^TestUserService_Create_RepoConflictPropagates$'`

**Interfaces:** consome T4; mantém `CreateUserInput` e `UserService.Create`; produz o retorno direto do `*errors.AppError` devolvido por `userRepo.Create` (409 para colisão de plataforma), sem reembrulhar como `ErrCodeInternal`.

- [ ] Reproduzir o vermelho. Substituir o tratamento de erro de `s.userRepo.Create` por:

```go
if err := s.userRepo.Create(ctx, user); err != nil {
    if errors.IsAppError(err) {
        return nil, err
    }
    return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to create user")
}
```

- [ ] **Done:** Verify verde; o `CONFLICT` do repositório chega ao handler como 409 sem alterar as demais regras do serviço.

### Task 9: Usar a identidade autenticada no WebSocket

**Depends on:** [5]

**Files:**
- Modify: `internal/api/handlers/websocket.go:236-289`

**Verify:** `go test -count=1 -v ./internal/api/handlers -run '^(TestWebSocketHandler_UsesContextIdentity|TestWebSocketHandler_RequiresContextIdentity|TestNewWebSocketHandler)$'`

**Interfaces:** consome T5 e `middleware.GetUserID`/`GetTenantID`/`GetUserEmail`; produz `NewWebSocketHandler(hub *AgentHub) *WebSocketHandler` e `HandleConnection(c *gin.Context)` lendo somente o contexto preenchido por `Authenticate`, sem query, cookie nem JWT.

- [ ] Remover o campo `jwtSecret`, o import `github.com/golang-jwt/jwt/v5` e o bloco de extração/parsing de token de `HandleConnection`; trocar o construtor e o início do handler por:

```go
type WebSocketHandler struct {
    hub      *AgentHub
    upgrader websocket.Upgrader
}

func NewWebSocketHandler(hub *AgentHub) *WebSocketHandler {
    return &WebSocketHandler{
        hub: hub,
        upgrader: websocket.Upgrader{
            ReadBufferSize:  1024,
            WriteBufferSize: 1024,
            CheckOrigin: func(r *http.Request) bool {
                return isWebSocketOriginAllowed(r)
            },
        },
    }
}

// HandleConnection handles WebSocket upgrade and connection
func (h *WebSocketHandler) HandleConnection(c *gin.Context) {
    userID := middleware.GetUserID(c)
    tenantID := middleware.GetTenantID(c)
    email := middleware.GetUserEmail(c)
    if userID == "" || tenantID == "" {
        c.JSON(http.StatusUnauthorized, gin.H{"error": "missing identity"})
        return
    }

    // Upgrade connection
    conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
    if err != nil {
        return
    }
```

- [ ] Manter o restante de `HandleConnection` (criação de `AgentClient`, `h.hub.register`, `connected` e pumps) e `isWebSocketOriginAllowed` inalterados.

- [ ] **Done:** Verify verde; a guarda e o WebSocket usam a mesma identidade de `AuthMiddleware.Authenticate`; `main` atualiza a chamada do construtor em T18.

## Phase 3: Guardas e contratos SQL

> **Execution:** nível 3 sem barreira; 3 tarefas, um subagente independente por tarefa, despachado ao liberar suas dependências aprovadas e commitadas e seu arquivo.

### Task 10: Exercitar UUID nulo, defesa INV-001 e colisão de e-mail com a plataforma

**Depends on:** [6, 7]

**Files:**
- Create: `internal/infrastructure/database/platform_user_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformUserRepository$'`

**Interfaces:** consome `platformDB(t,23)`, `entity.UserRoleSuperAdmin` (T6), migration 23 (T7) e `NewUserRepository`; produz `TestPlatformUserRepository(t *testing.T)`.

- [ ] Escrever em `package database`:

```go
func TestPlatformUserRepository(t *testing.T) {
    ctx, db := t.Context(), platformDB(t,23)
    a,b := seedBareTenant(t,ctx,db),seedBareTenant(t,ctx,db)
    r := NewUserRepository(db)
    p := entity.NewUser("","root@test.org","hash","Root",entity.UserRoleSuperAdmin)
    u := entity.NewUser(b,"member@test.org","hash","Member",entity.UserRoleAgent)
    for _, x := range []*entity.User{p,u} {
        x.ID = uuid.NewString()
        require.NoError(t,r.Create(ctx,x))
    }
    var isNull bool
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT tenant_id IS NULL FROM users WHERE id=$1`,p.ID).Scan(&isNull))
    require.True(t,isNull)
    t.Log("platform tenant_id IS NULL")
    byEmail,err := r.FindByEmail(ctx,p.Email)
    require.NoError(t,err)
    require.Equal(t,p.ID,byEmail.ID)
    require.Empty(t,byEmail.TenantID)
    for _, tc := range []struct{ target *entity.User; scope string }{{p,a},{u,a},{u,""}} {
        forged := *tc.target
        forged.TenantID,forged.Name = tc.scope,"changed"
        for _, err := range []error{r.Update(ctx,&forged),r.Delete(ctx,forged.ID,tc.scope)} {
            var app *apperrors.AppError
            require.ErrorAs(t,err,&app)
            require.Equal(t,apperrors.ErrCodeUserNotFound,app.Code)
        }
        got,err := r.FindByID(ctx,forged.ID)
        require.NoError(t,err)
        require.Equal(t,tc.target.Name,got.Name)
        require.Equal(t,tc.target.TenantID,got.TenantID)
    }
    for _, dup := range []*entity.User{
        entity.NewUser(a,p.Email,"hash","Dup",entity.UserRoleAgent),
        entity.NewUser("",u.Email,"hash","Dup",entity.UserRoleSuperAdmin),
    } {
        dup.ID = uuid.NewString()
        err := r.Create(ctx,dup)
        var app *apperrors.AppError
        require.ErrorAs(t,err,&app)
        require.Equal(t,apperrors.ErrCodeConflict,app.Code)
        _, err = r.FindByID(ctx,dup.ID)
        require.Error(t,err)
    }
    _, err = db.Pool.Exec(ctx,`INSERT INTO users(tenant_id,email,password_hash,name,role)
        VALUES ($1,$2,'h','Legacy','agent')`,a,p.Email)
    require.NoError(t,err)
    legacy,err := r.FindByEmail(ctx,p.Email)
    require.NoError(t,err)
    require.Equal(t,p.ID,legacy.ID)
    require.Empty(t,legacy.TenantID)
    p.Name="Updated"
    require.NoError(t,r.Update(ctx,p))
    got,err := r.FindByID(ctx,p.ID)
    require.NoError(t,err)
    require.Equal(t,"Updated",got.Name)
    require.Empty(t,got.TenantID)
    members,n,err := r.FindByTenant(ctx,b,NewListParams())
    require.NoError(t,err)
    require.EqualValues(t,1,n)
    require.Len(t,members,1)
    require.Equal(t,u.ID,members[0].ID)
    require.NoError(t,r.Delete(ctx,p.ID,""))
    _,err = r.FindByID(ctx,p.ID)
    require.Error(t,err)
}
```

- [ ] **Done:** capturar falha ao criar o UUID vazio, não erro de migration; registrar também que a criação de tenant com e-mail da plataforma e a criação de plataforma com e-mail de tenant devem devolver `CONFLICT`, e que `FindByEmail` com duplicata legada devolve a linha de plataforma.

### Task 11: Fixar resultados de observabilidade em dois tenants

**Depends on:** [7]

**Files:**
- Create: `internal/infrastructure/database/platform_observability_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformObservability$'`

**Interfaces:** usa schema 23 de T7, `platformDB`, `seedConversation(t,ctx,db) string` e `NewObservabilityRepository(db)`; produz `TestPlatformObservability(t *testing.T)`.

- [ ] Em `package database`, criar uma conversa por tenant, tempos distintos e um log antigo e recente por tenant:

```go
func TestPlatformObservability(t *testing.T) {
    ctx,db := t.Context(),platformDB(t,23)
    r := NewObservabilityRepository(db)
    exec := func(q string,args ...any) {
        t.Helper()
        _,err := db.Pool.Exec(ctx,q,args...)
        require.NoError(t,err)
    }
    var ids,channels [2]string
    for i := range ids {
        conv := seedConversation(t,ctx,db)
        require.NoError(t,db.Pool.QueryRow(ctx,`UPDATE conversations SET
            first_reply_at=created_at+make_interval(secs=>$2::int)
            WHERE id=$1 RETURNING tenant_id,channel_id`,conv,1+2*i).Scan(&ids[i],&channels[i]))
        exec(`INSERT INTO messages(conversation_id,sender_type,content) VALUES ($1,'contact','ok')`,conv)
        exec(`INSERT INTO message_logs(tenant_id,channel_id,level,source,message,created_at)
            VALUES ($1,$2,'error','system','new',now()-interval '1 minute'),
                   ($1,$2,'info','channel','old',now()-interval '40 days')`,ids[i],channels[i])
    }
    for _, tc := range []struct{ scope string; n,avg int64 }{{"",2,2000},{ids[0],1,1000},{ids[1],1,3000}} {
        t.Run("scope-"+tc.scope,func(t *testing.T) {
            f := entity.MessageLogFilter{TenantID:tc.scope,StartDate:time.Now().Add(-time.Hour),
                EndDate:time.Now().Add(time.Hour),Limit:1}
            logs,err := r.GetLogs(ctx,f)
            require.NoError(t,err)
            require.Equal(t,tc.n,logs.Total)
            require.Len(t,logs.Logs,1)
            require.Equal(t,tc.n>1,logs.HasMore)
            if tc.scope!="" { require.Equal(t,tc.scope,logs.Logs[0].TenantID) }
            f.ChannelID,f.Level,f.Source = channels[0],"error","system"
            filtered,err := r.GetLogs(ctx,f)
            require.NoError(t,err)
            require.Equal(t,tc.scope!=ids[1],filtered.Total==1)
            f.Offset=1
            page,err := r.GetLogs(ctx,f)
            require.NoError(t,err)
            require.Empty(t,page.Logs)
            s,err := r.GetSystemStats(ctx,entity.StatsFilter{TenantID:tc.scope,Period:entity.StatsPeriodHour})
            require.NoError(t,err)
            require.Equal(t,tc.n,s.Messages.Total)
            var hourly int64
            for _,h := range s.Messages.PerHour { hourly+=h.Count }
            require.Equal(t,tc.n,hourly)
            require.Len(t,s.Messages.ByChannel,int(tc.n))
            require.EqualValues(t,tc.n,s.Channels.Total)
            require.Equal(t,tc.n,s.Conversations.Active)
            require.Equal(t,tc.avg,s.ResponseTime.AvgMs)
            require.GreaterOrEqual(t,s.ResponseTime.P95Ms,tc.avg)
            require.GreaterOrEqual(t,s.ResponseTime.P99Ms,s.ResponseTime.P95Ms)
            require.Equal(t,tc.n,s.Errors.LastHour)
            require.Equal(t,tc.n,s.Errors.Last24h)
            require.Equal(t,[]entity.SourceErrorCount{{Source:"system",Count:tc.n}},s.Errors.BySource)
            t.Logf("messages=%d errors=%d avg_ms=%d",s.Messages.Total,s.Errors.LastHour,s.ResponseTime.AvgMs)
        })
    }
    n,err := r.CleanupOldLogs(ctx,ids[0],30)
    require.NoError(t,err)
    require.EqualValues(t,1,n)
    var remaining string
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT tenant_id FROM message_logs WHERE message='old'`).Scan(&remaining))
    require.Equal(t,ids[1],remaining)
    exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
          VALUES ($1,'info','channel','old',now()-interval '40 days')`,ids[0])
    n,err = r.CleanupOldLogs(ctx,"",30)
    require.NoError(t,err)
    require.EqualValues(t,2,n)
    var recent int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(DISTINCT tenant_id) FROM message_logs WHERE message='new'`).Scan(&recent))
    require.Equal(t,2,recent)
}
```

- [ ] **Done:** registrar falha de escopo vazio em SQL; guardar também erros de codificação de intervalo revelados por pgx.

### Task 12: Abortar escopos incompatíveis

**Depends on:** [3, 6]

**Files:**
- Create: `internal/api/middleware/tenant_scope.go`

**Verify:** `go test -count=1 -v ./internal/api/middleware -run 'TestPlatformScopes|TestAuthenticate'`

**Interfaces:** consome T3, `entity.UserRoleSuperAdmin` (T6), `GetTenantID`, `GetUserRole`, `abortWithError`; produz as duas funções Gin abaixo. `RequirePlatformScope` complementa, não substitui `RequireRole`.

- [ ] Reproduzir vermelho. Em `package middleware`, importar `pkg/errors` como `apperrors`:

```go
func RequireTenantUser() gin.HandlerFunc {
    return func(c *gin.Context) {
        if GetUserRole(c)==string(entity.UserRoleSuperAdmin) || GetTenantID(c)=="" {
            abortWithError(c,apperrors.Forbidden("tenant user required"))
            return
        }
        c.Next()
    }
}

func RequirePlatformScope() gin.HandlerFunc {
    return func(c *gin.Context) {
        if GetTenantID(c)!="" {
            abortWithError(c,apperrors.Forbidden("platform scope required"))
            return
        }
        c.Next()
    }
}
```

- [ ] **Done:** Verify verde, inclusive token de refresh recusado como acesso; não usar `MustGetTenantID`, que geraria 401.

## Phase 4: Persistência e agregação

> **Execution:** nível 4 sem barreira; 2 tarefas, um subagente independente por tarefa assim que suas dependências estiverem aprovadas e commitadas e o arquivo livre.

### Task 13: Traduzir tenant vazio nas operações de usuário e impedir colisão com a plataforma

**Depends on:** [10]

**Files:**
- Modify: `internal/infrastructure/database/user_repo.go:25-211`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run 'TestPlatformUserRepository|TestUserRepository_TenantIsolation_DefenseInDepth'`

**Interfaces:** consome T10; mantém `Create(ctx,*entity.User) error`, `FindByID`/`FindByEmail(ctx,string) (*entity.User,error)`, `Update(ctx,*entity.User) error`, `Delete(ctx,id,tenantID string) error` (ctx é `context.Context`). Produz `CONFLICT` para colisão com a identidade de plataforma e desempate determinístico do `FindByEmail`.

- [ ] Reproduzir T10. Em `Create`, abrir transação e consultar `SELECT EXISTS(SELECT 1 FROM users WHERE email = $1 AND (tenant_id IS NULL OR $2 = ''))` com `user.Email,user.TenantID`; se existir, retornar `errors.New(errors.ErrCodeConflict, "Email already in use")`. Sem `LOCK TABLE users`: esta tarefa mantém só a checagem de colisão plataforma/tenant; a serialização global pelo contrato compartilhado de e-mail (chave normalizada + advisory lock + `LOWER(email)`) é da Task 3 de D, que substitui esta checagem. Executar o mesmo `INSERT` de 11 parâmetros em `tx.Exec` com `VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, envolver erro SQL em `errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")` e concluir com `tx.Commit(ctx)` (com `defer tx.Rollback(ctx)`). Sem mexer no formato dos 11 argumentos além do `user.TenantID` passado como está:

```go
tx, err := r.db.Pool.Begin(ctx)
if err != nil {
    return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
}
defer tx.Rollback(ctx)
var taken bool
if err := tx.QueryRow(ctx, `SELECT EXISTS(
    SELECT 1 FROM users WHERE email = $1 AND (tenant_id IS NULL OR $2 = '')
)`, user.Email, user.TenantID).Scan(&taken); err != nil {
    return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
}
if taken {
    return errors.New(errors.ErrCodeConflict, "Email already in use")
}
if _, err := tx.Exec(ctx, query,
    user.ID, user.TenantID, user.Email, user.PasswordHash, user.Name,
    string(user.Role), user.AvatarURL, string(user.Status), user.LastLoginAt, user.CreatedAt, user.UpdatedAt,
); err != nil {
    return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
}
return tx.Commit(ctx)
```

- [ ] Nos dois SELECT globais (`FindByID` e `FindByEmail`), trocar as colunas iniciais por `SELECT id, COALESCE(tenant_id::text, ''), email, password_hash, name, role, avatar_url,` (mantendo `status, last_login_at, created_at, updated_at`). Em `FindByEmail`, acrescentar desempate para a identidade de plataforma em duplicatas legadas:

```sql
WHERE email = $1
ORDER BY users.tenant_id NULLS FIRST, users.created_at ASC
LIMIT 1
```

- [ ] Substituir os predicados de `Update` e `Delete`, respectivamente:

```sql
WHERE id = $9 AND tenant_id IS NOT DISTINCT FROM NULLIF($10, '')::uuid
```

```sql
DELETE FROM users WHERE id = $1 AND tenant_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid
```

- [ ] **Done:** Verify verde com `RowsAffected()==0` ainda not-found; `Create` recusa colisão com a plataforma (tenant bloqueia e-mail de plataforma; plataforma bloqueia qualquer e-mail existente) e continua aceitando e-mails repetidos entre tenants distintos sem `LOCK TABLE users` (a Task 3 de D substitui a checagem pelo contrato global normalizado com advisory lock); `FindByEmail` devolve a linha de plataforma mesmo com duplicata legada. Conferir `git diff -- internal/infrastructure/database/user_repo.go`: não alterar `FindByTenantAndEmail`, `FindByTenant`, `CountByTenant`, `FindAvailableAgents` ou scanners.

### Task 14: Remover apenas a restrição de tenant no escopo global

**Depends on:** [11]

**Files:**
- Modify: `internal/infrastructure/database/observability_repo.go:44-411`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformObservability$'`

**Interfaces:** consome T11; preserva `repository.ObservabilityRepository`, `entity.MessageLogFilter`, `entity.StatsFilter`, retornos e períodos.

- [ ] Confirmar vermelho. Em `GetLogs` substituir a construção inicial até `argIdx := 4` pelo trecho abaixo. Manter os filtros seguintes, count e paginação na mesma base:

```go
baseQuery := ` FROM message_logs ml LEFT JOIN channels ch ON ch.id = ml.channel_id
               WHERE ml.created_at >= $1 AND ml.created_at <= $2`
args := []interface{}{filter.StartDate,filter.EndDate}
if filter.TenantID!="" {
    baseQuery += ` AND ml.tenant_id = $3`
    args = append(args,filter.TenantID)
}
argIdx := len(args)+1
```

- [ ] Nas queries fixas manter `$1` como texto e converter apenas `NULLIF`; usar os predicados entre parênteses abaixo. Não aplicar a `GetLogsByChannel`, `CreateLog` ou a outras tabelas. Não interpolar valores.

```sql
-- GetSystemStats: channelQuery, convQuery, rtQuery
-- GetErrorStats: query, bySourceQuery; CleanupOldLogs: query
WHERE ($1::text = '' OR tenant_id = NULLIF($1::text, '')::uuid)
```

```sql
-- GetMessageStats: totalQuery, perHourQuery
WHERE ($1::text = '' OR c.tenant_id = NULLIF($1::text, '')::uuid)
```

```sql
-- GetMessageStats: byChannelQuery
WHERE ($1::text = '' OR ch.tenant_id = NULLIF($1::text, '')::uuid)
```

- [ ] Preservar os `AND` de datas, nível e first reply. Em `totalQuery` e no `LEFT JOIN` de `byChannelQuery` usar `m.created_at >= NOW() - $2::text::interval` para receber `interval` string; em cleanup usar `AND created_at < NOW() - make_interval(days => $2::int)` para receber `retentionDays` int. Em `rtQuery`, converter os agregados para os `int64` de `ResponseTimeStats` e propagar erro SQL no lugar de ocultá-lo (sem dados já resulta em zero):

```sql
SELECT COALESCE(AVG(EXTRACT(EPOCH FROM (first_reply_at-created_at))*1000),0)::bigint AS avg_ms,
       COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (first_reply_at-created_at))*1000),0)::bigint AS p95_ms,
       COALESCE(PERCENTILE_CONT(0.99) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (first_reply_at-created_at))*1000),0)::bigint AS p99_ms
```

```go
if err := r.db.Pool.QueryRow(ctx,rtQuery,filter.TenantID).Scan(&rtStats.AvgMs,&rtStats.P95Ms,&rtStats.P99Ms); err!=nil {
    return nil,err
}
```

- [ ] **Done:** Verify verde nos três escopos; totais `2/1/1`, médias `2000/1000/3000`, cleanup `1` local e `2` global. Preservar erros de `rows.Err()` e `channelRows.Err()` ao concluir os loops de `GetMessageStats` (`if err := rows.Err(); err != nil { return nil, err }` e `if err := channelRows.Err(); err != nil { return nil, err }`).

## Phase 5: Contrato do bootstrap

> **Execution:** nível 5 sem barreira; 1 tarefa, um subagente independente assim que sua dependência estiver aprovada e commitada e o arquivo livre.

### Task 15: Testar bootstrap com base povoada, credenciais inválidas e reset concorrente

**Depends on:** [13]

**Files:**
- Create: `internal/infrastructure/database/platform_seed_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformSeed'`

**Interfaces:** usa T13 para criar e reler contas reais, `(*PostgresDB).Seed(context.Context) error`, `SeedSuperAdmin(ctx) error` e `resetDemoData(ctx context.Context, tx pgx.Tx) error` (T16); produz `TestPlatformSeed`, `TestPlatformSeedReservedDemoEmail`, `TestPlatformSeedResetPreservesPlatform` e `TestPlatformSeedConcurrentReset`.

- [ ] Em `package database`, isolar envs com `t.Setenv`; testar ausência, valores parciais, credenciais inválidas, conflito, reconciliação, reset que preserva a conta de plataforma e dois `Seed` concorrentes:

```go
func TestPlatformSeed(t *testing.T) {
    ctx, db := t.Context(),platformDB(t,23)
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    r := NewUserRepository(db)
    u := entity.NewUser(seedBareTenant(t,ctx,db),"taken@test.org","unchanged","Member",entity.UserRoleAgent)
    u.ID=uuid.NewString()
    require.NoError(t,r.Create(ctx,u))
    const email="root@test.org"
    pass:=uuid.NewString()
    seed := func(e,p string) {
        t.Helper()
        t.Setenv("SEED_SUPER_ADMIN_EMAIL",e)
        t.Setenv("SEED_SUPER_ADMIN_PASSWORD",p)
        require.NoError(t,db.Seed(ctx))
    }
    count := func(want int) {
        t.Helper()
        var n int
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM users`).Scan(&n))
        require.Equal(t,want,n)
    }
    for _, pair := range [][2]string{{"",""},{"",pass},{email,""},{u.Email,pass},{"TAKEN@test.org",pass},{"not-an-email",pass},{email,"12345"}} {
        seed(pair[0],pair[1])
        count(1)
    }
    original,err:=r.FindByID(ctx,u.ID)
    require.NoError(t,err)
    require.Equal(t,u.PasswordHash,original.PasswordHash)
    require.Equal(t,u.Role,original.Role)
    require.Equal(t,u.TenantID,original.TenantID)
    seed(email,pass)
    count(2)
    root := func(password string) *entity.User {
        t.Helper()
        p,err:=r.FindByEmail(ctx,email)
        require.NoError(t,err)
        require.Empty(t,p.TenantID)
        require.Equal(t,entity.UserRoleSuperAdmin,p.Role)
        require.Equal(t,entity.UserStatusActive,p.Status)
        require.NoError(t,bcrypt.CompareHashAndPassword([]byte(p.PasswordHash),[]byte(password)))
        return p
    }
    p:=root(pass)
    seed(email,pass)
    count(2)
    again:=root(pass)
    require.Equal(t,p.ID,again.ID)
    require.Equal(t,p.PasswordHash,again.PasswordHash)
    seed(" Root@TEST.org ",pass)
    count(2)
    require.Equal(t,p.ID,root(pass).ID)
    seed("not-an-email",uuid.NewString())
    seed(email,"12345")
    count(2)
    require.Equal(t,p.ID,root(pass).ID)
    p.Status=entity.UserStatusInactive
    require.NoError(t,r.Update(ctx,p))
    next:=uuid.NewString()
    seed(email,next)
    count(2)
    require.Equal(t,p.ID,root(next).ID)
    seed("","")
    count(2)
    require.Equal(t,p.ID,root(next).ID)
}

func TestPlatformSeedReservedDemoEmail(t *testing.T) {
    db:=platformDB(t,23)
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","admin@demo.com")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD",uuid.NewString())
    require.NoError(t,db.Seed(t.Context()))
    var total,platform int
    require.NoError(t,db.Pool.QueryRow(t.Context(),`SELECT count(*),count(*) FILTER
        (WHERE tenant_id IS NULL AND role='super_admin') FROM users WHERE email='admin@demo.com'`).Scan(&total,&platform))
    require.Equal(t,1,total)
    require.Equal(t,1,platform)
}

func TestPlatformSeedResetPreservesPlatform(t *testing.T) {
    ctx, db := t.Context(),platformDB(t,23)
    t.Setenv("SEED_RESET_DESTRUCTIVE","true")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","root@test.org")
    pass := uuid.NewString()
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD",pass)
    require.NoError(t,db.SeedSuperAdmin(ctx))
    tenantID := seedBareTenant(t,ctx,db)
    r := NewUserRepository(db)
    u := entity.NewUser(tenantID,"member@test.org","hash","Member",entity.UserRoleAgent)
    u.ID=uuid.NewString()
    require.NoError(t,r.Create(ctx,u))
    tx,err:=db.Pool.Begin(ctx)
    require.NoError(t,err)
    require.NoError(t,resetDemoData(ctx,tx))
    require.NoError(t,tx.Commit(ctx))
    root,err:=r.FindByEmail(ctx,"root@test.org")
    require.NoError(t,err)
    require.Empty(t,root.TenantID)
    require.NoError(t,bcrypt.CompareHashAndPassword([]byte(root.PasswordHash),[]byte(pass)))
    _,err=r.FindByID(ctx,u.ID)
    var app *apperrors.AppError
    require.ErrorAs(t,err,&app)
    require.Equal(t,apperrors.ErrCodeUserNotFound,app.Code)
    var tenants int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM tenants`).Scan(&tenants))
    require.Zero(t,tenants)
}

func TestPlatformSeedConcurrentReset(t *testing.T) {
    ctx, db := t.Context(),platformDB(t,23)
    pass := uuid.NewString()
    t.Setenv("SEED_RESET_DESTRUCTIVE","true")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","root@test.org")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD",pass)
    errs:=make(chan error,2)
    var wg sync.WaitGroup
    for range 2 {
        wg.Add(1)
        go func(){ defer wg.Done(); errs<-db.Seed(ctx) }()
    }
    wg.Wait()
    close(errs)
    for err:=range errs { require.NoError(t,err) }
    var platform,demo,tenants int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FILTER (WHERE tenant_id IS NULL AND role='super_admin'),
        count(*) FILTER (WHERE tenant_id IS NOT NULL), count(DISTINCT tenant_id) FILTER (WHERE tenant_id IS NOT NULL)
        FROM users`).Scan(&platform,&demo,&tenants))
    require.Equal(t,1,platform)
    require.Equal(t,2,demo)
    require.Equal(t,1,tenants)
    root,err:=NewUserRepository(db).FindByEmail(ctx,"root@test.org")
    require.NoError(t,err)
    require.NoError(t,bcrypt.CompareHashAndPassword([]byte(root.PasswordHash),[]byte(pass)))
}
```

- [ ] **Done:** Verify falha por símbolo ausente (`resetDemoData`) e por comportamento: hoje `users > 0` impede o bootstrap, a conta demo não é de plataforma, credenciais inválidas criam/alteram conta e o reset apaga a conta de plataforma. `TestPlatformSeedResetPreservesPlatform` reproduz o `DELETE FROM users` antigo sobre base com plataforma; `TestPlatformSeedConcurrentReset` exige que só um startup semeie demo e que a conta de plataforma fique única e ativa. O `TestPlatformSeed` cobre e-mail de tenant em outra caixa (`TAKEN@test.org`) bloqueando o bootstrap e a conciliação idempotente com env em caixa/espaços normalizada para a mesma conta. O seed demo atual imprime a senha aleatória: excluir essa linha do relato. Conferir no verde também os níveis de log de T16.

## Phase 6: Bootstrap idempotente, validado e serializado

> **Execution:** nível 6 sem barreira; 1 tarefa, um subagente independente despachado ao liberar a dependência aprovada e commitada e o arquivo.

### Task 16: Garantir a identidade configurada sem promover outra conta e sem apagá-la no reset

**Depends on:** [15]

**Files:**
- Modify: `internal/infrastructure/database/seed.go:3-75`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run 'TestPlatformSeed|TestSeedResetDestructive|TestGenerateSeedPassword'`

**Interfaces:** consome T15; produz `(*PostgresDB).SeedSuperAdmin(ctx context.Context) error`, `(*PostgresDB).seedPlatform(ctx context.Context, allowReset bool) (int64, error)`, `applyPlatformBootstrap(ctx, tx, email, password) error`, `validSuperAdminCredentials(email, password string) bool` e `resetDemoData(ctx context.Context, tx pgx.Tx) error`; preserva `Seed(ctx context.Context) error`.

- [ ] Reproduzir vermelho. A unicidade atual é `(tenant_id,email)`, incapaz de serializar duas inserções com `NULL`. Seguir o contrato compartilhado de e-mail A/D: no bootstrap, `key = strings.ToLower(strings.TrimSpace(email))`, primeiro passo da transação `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))` com a `key` (mesmo lock do `UserRepository.Create` da Task 3 de D), checagem global `LOWER(email) = $key`, inserção com `email = $key` e update da conta elegível por `id`; sem `LOCK TABLE users`. A decisão de reset, a contagem e o bootstrap continuam numa transação única, serializados por outro `pg_advisory_xact_lock` de duas chaves (espaço distinto do lock de e-mail de 64 bits), tomado antes do lock da `key` em ordem fixa, evitando que outro startup apague a conta de plataforma. Validar e-mail e senha com os mesmos tags de `LoginRequest` em `handlers/auth.go` (`binding:"required,email"` e `binding:"required,min=6"`) **antes de gravar**; não logar segredo. Importar `strings`, `github.com/gin-gonic/gin/binding` e `github.com/jackc/pgx/v5` no arquivo. Inserir:

```go
func validSuperAdminCredentials(email, password string) bool {
    return binding.Validator.ValidateStruct(&struct {
        Email    string `binding:"required,email"`
        Password string `binding:"required,min=6"`
    }{Email: email, Password: password}) == nil
}

func resetDemoData(ctx context.Context, tx pgx.Tx) error {
    for _, query := range []string{
        "DELETE FROM messages",
        "DELETE FROM conversations",
        "DELETE FROM contact_identities",
        "DELETE FROM contacts",
        "DELETE FROM channels",
        "DELETE FROM users WHERE tenant_id IS NOT NULL",
        "DELETE FROM tenants",
    } {
        if _, err := tx.Exec(ctx, query); err != nil {
            return err
        }
    }
    return nil
}

func applyPlatformBootstrap(ctx context.Context, tx pgx.Tx, email, password string) error {
    key := strings.ToLower(strings.TrimSpace(email))
    if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
        return err
    }
    var count int
    var eligible bool
    var id, hash, status string
    err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(bool_and(tenant_id IS NULL AND role=$2),false),
        COALESCE(min(id::text),''),COALESCE(min(password_hash),''),COALESCE(min(status),'')
        FROM users WHERE LOWER(email)=$1`,
        key, string(entity.UserRoleSuperAdmin)).Scan(&count, &eligible, &id, &hash, &status)
    if err != nil { return err }
    if count > 1 || (count == 1 && !eligible) {
        logger.Error("Super admin bootstrap skipped: email already in use")
        return nil
    }
    if count == 0 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
        b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
        if err != nil { return err }
        hash = string(b)
    } else if status == string(entity.UserStatusActive) {
        return nil
    }
    if count == 0 {
        _, err = tx.Exec(ctx, `INSERT INTO users(tenant_id,email,password_hash,name,role,status)
            VALUES(NULL,$1,$2,'Super Admin',$3,'active')`, key, hash, string(entity.UserRoleSuperAdmin))
    } else {
        _, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2,status='active',updated_at=now()
            WHERE id=$1`, id, hash)
    }
    return err
}

// seedPlatform serializes the reset decision, the pre-bootstrap count and the
// platform bootstrap with one two-key advisory lock and then takes the shared
// per-email lock in applyPlatformBootstrap (fixed order, no table lock). It
// returns the user count observed before the platform insert.
func (db *PostgresDB) seedPlatform(ctx context.Context, allowReset bool) (int64, error) {
    email := strings.TrimSpace(os.Getenv("SEED_SUPER_ADMIN_EMAIL"))
    password := os.Getenv("SEED_SUPER_ADMIN_PASSWORD")
    bootstrap := email != "" && password != ""
    if !bootstrap {
        logger.Warn("Super admin bootstrap skipped: missing credentials")
    } else if !validSuperAdminCredentials(email, password) {
        logger.Error("Super admin bootstrap skipped: invalid credentials")
        bootstrap = false
    }
    tx, err := db.Pool.Begin(ctx)
    if err != nil { return 0, err }
    defer tx.Rollback(ctx)
    // Two-key advisory lock: disjoint from the 64-bit email-key lock taken
    // next in applyPlatformBootstrap, always acquired before it.
    if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('linktor:seed_platform'), 0)`); err != nil { return 0, err }
    var userCount int64
    if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil { return 0, err }
    if allowReset && userCount == 0 && seedResetDestructiveEnabled() {
        logger.Warn("SEED_RESET_DESTRUCTIVE=true: wiping demo data before seeding")
        if err = resetDemoData(ctx, tx); err != nil { return 0, err }
    }
    if bootstrap {
        if err = applyPlatformBootstrap(ctx, tx, email, password); err != nil { return 0, err }
    }
    return userCount, tx.Commit(ctx)
}

func (db *PostgresDB) SeedSuperAdmin(ctx context.Context) error {
    _, err := db.seedPlatform(ctx, false)
    return err
}
```

- [ ] Em `Seed`, remover a contagem/early-return e o bloco de reset antigos do topo; manter o restante do seed demo. Trocar o início por (a contagem retornada é a **anterior** ao bootstrap, para não suprimir demo em banco vazio; o reset já ocorreu sob o advisory lock e `DELETE FROM users WHERE tenant_id IS NOT NULL` nunca apaga a plataforma):

```go
func (db *PostgresDB) Seed(ctx context.Context) error {
    userCount, err := db.seedPlatform(ctx, true)
    if err != nil {
        return err
    }
    if userCount > 0 {
        logger.Info("Database already seeded, skipping...")
        return nil
    }
    email := strings.TrimSpace(os.Getenv("SEED_SUPER_ADMIN_EMAIL"))
    if os.Getenv("SEED_SUPER_ADMIN_PASSWORD") != "" && (email == "admin@demo.com" || email == "agent@demo.com") {
        logger.Warn("Demo seed skipped: reserved platform email")
        return nil
    }
    logger.Info("Seeding database with initial data...")
```

- [ ] **Done:** Verify verde, saída `WARN` para ausência/parcial, `ERROR` para e-mail ocupado e credenciais inválidas, sem senha de plataforma. Conferir que erro SQL ou bcrypt retorna ao chamador e não vira criação alternativa. Explicitar no relato: com as duas envs persistentes o próximo startup reconcilia senha/status da conta de plataforma configurada, inclusive após mudança via `/me/password`; o reset opt-in preserva a conta de plataforma e a decisão/count/bootstrap são serializados pelo `pg_advisory_xact_lock` de duas chaves (tomado antes do lock de e-mail do contrato A/D), sem `LOCK TABLE users`.

## Phase 7: Contrato de borda HTTP

> **Execution:** nível 7 sem barreira; 1 tarefa, um subagente independente assim que as dependências estiverem aprovadas e commitadas e o arquivo livre.

### Task 17: Provar startup, login, refresh, isolamento em rotas reais, WebSocket e observabilidade ponta a ponta

**Depends on:** [12, 14, 16, 8, 9]

**Files:**
- Create: `cmd/server/platform_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'`

**Interfaces:** usa guardas T12 via grupos de produção, SQL T14, bootstrap T16, propagação de conflito T8 e identidade WS T9. Especifica:

```go
type accessGroups struct {
    platform  *gin.RouterGroup
    protected *gin.RouterGroup
}

func registerAccessGroups(api *gin.RouterGroup,auth *middleware.AuthMiddleware,limiter *middleware.RateLimiter,
    profile *handlers.AuthHandler,obs *handlers.ObservabilityHandler) accessGroups

func registerTenantRoutes(protected *gin.RouterGroup,deps tenantRouteDeps)

func seedStartup(ctx context.Context,db *database.PostgresDB,demo bool) error
```

- `tenantRouteDeps` é definido pela T18 com os campos nominais listados na T18 (um por variável local usada no bloco de rotas de tenant em `main.go`, incluindo `permission *middleware.PermissionMiddleware`); a T17 preenche só `tenantHandler`, `userHandler`, `auditMw`, `authMiddleware` e `wsHandler` e deixa `permission` e os demais nil — `RequireTenantUser` aborta com 403 antes de `Require`/handlers.
- `groups.platform` é o ponto único de montagem exportado para B/E em `main` (`groups := registerAccessGroups(...)`), herdando `/api/v1`, `Authenticate`, limite, `RequireRole("super_admin")` e `RequirePlatformScope()`; `groups.protected` é o grupo real das rotas de tenant. O teste registra um probe autenticado em `groups.platform` no caminho não contratado `GET /admin/platform-probe` (não usar `/admin/tenants`, reservado à trilha B, para não colidir no servidor mesclado) para provar que o ponto de montagem de B/E herda as guardas, e registra todas as rotas de tenant reais via `registerTenantRoutes(groups.protected, ...)`, sem sentinelas. Só os campos usados nas rotas exercitadas positivamente (`tenantHandler`, `userHandler`, `auditMw`, `authMiddleware`, `wsHandler`) são reais; os demais ficam nil, inclusive `permission`, porque as guardas abortam 403/401 antes de `Require`/handlers. O teste não reconstrói as guardas, `/me`, `/observability`, rotas de tenant nem `/ws`.

- [ ] Em `package main` abrir o PostgreSQL descartável com as mesmas envs (helpers privados de `package database` não são exportados). Exercitar o ramo sem demo primeiro sem envs, depois com credencial inválida (não cria nada) e depois com credenciais válidas; conectar os handlers reais. Blocos seguintes são sequenciais, no mesmo arquivo:

```go
func TestPlatformHTTP(t *testing.T) {
    ctx:=t.Context()
    require.Equal(t,"127.0.0.1",os.Getenv("LINKTOR_DATABASE_HOST"))
    require.Equal(t,"linktor_track_a_test",os.Getenv("LINKTOR_DATABASE_DATABASE"))
    port,err:=strconv.Atoi(os.Getenv("LINKTOR_DATABASE_PORT"))
    require.NoError(t,err)
    db,err:=database.NewPostgresDB(&config.DatabaseConfig{
        Host:"127.0.0.1",Port:port,Database:"linktor_track_a_test",SSLMode:"disable",
        User:os.Getenv("LINKTOR_DATABASE_USER"),Password:os.Getenv("LINKTOR_DATABASE_PASSWORD"),
        MaxOpenConns:5,MaxIdleConns:1,MaxLifetime:5,
    })
    require.NoError(t,err)
    defer db.Close()
    exec:=func(q string,args ...any) {
        t.Helper()
        _,err:=db.Pool.Exec(ctx,q,args...)
        require.NoError(t,err)
    }
    exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
    require.NoError(t,db.RunMigrations(ctx))
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD","")
    require.NoError(t,seedStartup(ctx,db,false))
    var n int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM users`).Scan(&n))
    require.Zero(t,n)
    pass:=uuid.NewString()
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","not-an-email")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD",pass)
    require.NoError(t,seedStartup(ctx,db,false))
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM users`).Scan(&n))
    require.Zero(t,n)
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","root@test.org")
    require.NoError(t,seedStartup(ctx,db,false))
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM tenants`).Scan(&n))
    require.Zero(t,n)
    users:=database.NewUserRepository(db)
    tenantRepo:=database.NewTenantRepository(db)
    tenantService:=service.NewTenantService(tenantRepo,users,nil,nil)
    auditMw:=middleware.NewAuditMiddleware(service.NewAuditService(database.NewAuditLogRepository(db)))
    hub:=handlers.NewAgentHub()
    go hub.Run()
    auth:=service.NewAuthService(users,&config.JWTConfig{Secret:uuid.NewString(),Issuer:"track-a",AccessTokenTTL:15,RefreshTokenTTL:168})
    keys:=service.NewAPIKeyService(database.NewAPIKeyRepository(db))
    profile:=handlers.NewAuthHandler(auth,service.NewUserService(users,tenantRepo),handlers.AuthCookieConfig{})
    obsService:=service.NewObservabilityService(database.NewObservabilityRepository(db),nil)
    obs:=handlers.NewObservabilityHandler(obsService)
    r:=gin.New()
    r.Use(func(c *gin.Context) {
        c.Next()
        if c.FullPath()=="/api/v1/me" && c.Writer.Status()==200 {
            tenant,ok:=c.Get(middleware.TenantIDKey)
            require.True(t,ok)
            require.Equal(t,"",tenant)
            require.Equal(t,"super_admin",middleware.GetUserRole(c))
        }
    })
    api:=r.Group("/api/v1")
    api.POST("/auth/login",profile.Login)
    api.POST("/auth/refresh",profile.RefreshToken)
    authMw:=middleware.NewAuthMiddleware(auth,keys)
    groups:=registerAccessGroups(api,authMw,nil,profile,obs)
    require.NotNil(t,groups.platform)
    require.NotNil(t,groups.protected)
    mountCalled:=false
    groups.platform.GET("/admin/platform-probe",func(c *gin.Context){ mountCalled=true; c.Status(204) })
    registerTenantRoutes(groups.protected,tenantRouteDeps{
        tenantHandler:handlers.NewTenantHandler(tenantService),
        userHandler:handlers.NewUserHandler(service.NewUserService(users,tenantRepo)),
        auditMw:auditMw,
        authMiddleware:authMw,
        wsHandler:handlers.NewWebSocketHandler(hub),
    })
    call:=func(method,path,token string,body any,want int) []byte {
        t.Helper()
        b,err:=json.Marshal(body)
        require.NoError(t,err)
        req:=httptest.NewRequest(method,"/api/v1"+path,bytes.NewReader(b))
        req.Header.Set("Content-Type","application/json")
        if strings.HasPrefix(token,"key:") {
            req.Header.Set(middleware.APIKeyHeader,strings.TrimPrefix(token,"key:"))
        } else if token!="" { req.Header.Set("Authorization","Bearer "+token) }
        w:=httptest.NewRecorder()
        r.ServeHTTP(w,req)
        require.Equal(t,want,w.Code,method,path)
        if want==403 { require.Contains(t,w.Body.String(),`"code":"FORBIDDEN"`) }
        t.Logf("%s %s -> %d",method,path,w.Code)
        return w.Body.Bytes()
    }
    login:=func(email string) handlers.LoginResponse {
        var out struct{ Data handlers.LoginResponse `json:"data"` }
        require.NoError(t,json.Unmarshal(call("POST","/auth/login","",gin.H{"email":email,"password":pass},200),&out))
        require.NotEmpty(t,out.Data.AccessToken)
        require.NotEmpty(t,out.Data.RefreshToken)
        return out.Data
    }
    root:=login("root@test.org")
    var refreshed struct{ Data handlers.RefreshResponse `json:"data"` }
    require.NoError(t,json.Unmarshal(call("POST","/auth/refresh","",gin.H{"refresh_token":root.RefreshToken},200),&refreshed))
    require.NotEmpty(t,refreshed.Data.RefreshToken)
    for _,tok:=range []string{root.AccessToken,refreshed.Data.AccessToken} {
        claims,err:=auth.ValidateAccessToken(tok)
        require.NoError(t,err)
        require.Equal(t,"super_admin",claims.Role)
        require.Empty(t,claims.TenantID)
        require.Equal(t,root.User.ID,claims.UserID)
        me:=call("GET","/me",tok,nil,200)
        require.Contains(t,string(me),`"tenant_id":""`)
        require.Contains(t,string(me),`"role":"super_admin"`)
    }
    token:=refreshed.Data.AccessToken
    call("PUT","/me",token,gin.H{"name":"Updated"},200)
    require.Contains(t,string(call("GET","/me",token,nil,200)),`"name":"Updated"`)
    require.False(t,mountCalled)
    call("GET","/admin/platform-probe",token,nil,204)
    require.True(t,mountCalled)
    var tenantRoutes []string
    for _,route:=range r.Routes() {
        path:=route.Path
        if !strings.HasPrefix(path,"/api/v1/") || path=="/api/v1/me" || strings.HasPrefix(path,"/api/v1/me/") ||
            strings.HasPrefix(path,"/api/v1/observability") || strings.HasPrefix(path,"/api/v1/admin/") ||
            strings.HasPrefix(path,"/api/v1/auth/") { continue }
        tenantRoutes=append(tenantRoutes,path)
        call(route.Method,strings.TrimPrefix(path,"/api/v1"),token,nil,403)
    }
    require.Greater(t,len(tenantRoutes),100)
    for _,path:=range []string{"/api/v1/ws","/api/v1/tenant","/api/v1/users","/api/v1/conversations"} {
        require.Contains(t,tenantRoutes,path)
    }
    for _,bad:=range []string{"","invalid",root.RefreshToken} {
        for _,path:=range []string{"/me","/tenant","/observability/logs","/ws"} { call("GET",path,bad,nil,401) }
    }
    t.Logf("real tenant routes=%d",len(tenantRoutes))
```

- [ ] Continuar a função com duas organizações, uma mensagem e dois logs por organização. Usar o serviço com tenant preenchido como controle, sem alterar o roteamento de produção:

```go
    ids:=[]string{uuid.NewString(),uuid.NewString()}
    for _,id:=range ids {
        ch,contact,conv:=uuid.NewString(),uuid.NewString(),uuid.NewString()
        exec(`INSERT INTO tenants(id,name,slug) VALUES ($1,'Test',$2)`,id,"t-"+id)
        exec(`INSERT INTO channels(id,tenant_id,name,type) VALUES ($1,$2,'Channel','webchat')`,ch,id)
        exec(`INSERT INTO contacts(id,tenant_id,name) VALUES ($1,$2,'Test')`,contact,id)
        exec(`INSERT INTO conversations(id,tenant_id,channel_id,contact_id) VALUES ($1,$2,$3,$4)`,conv,id,ch,contact)
        exec(`INSERT INTO messages(conversation_id,sender_type,content) VALUES ($1,'contact','text')`,conv)
        exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
              VALUES ($1,'error','system','new',now()-interval '1 minute'),
                     ($1,'info','channel','old',now()-interval '40 days')`,id)
    }
    local,err:=obsService.GetSystemStats(ctx,ids[0],entity.StatsPeriodDay)
    require.NoError(t,err)
    require.EqualValues(t,1,local.Messages.Total)
    localLogs,err:=obsService.GetLogs(ctx,ids[0],"","","",time.Now().Add(-time.Hour),time.Now(),10,0)
    require.NoError(t,err)
    require.Len(t,localLogs.Logs,1)
    require.Equal(t,ids[0],localLogs.Logs[0].TenantID)
    removed,err:=obsService.CleanupOldLogs(ctx,ids[0],30)
    require.NoError(t,err)
    require.EqualValues(t,1,removed)
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM message_logs WHERE tenant_id=$1 AND message='old'`,ids[1]).Scan(&n))
    require.Equal(t,1,n)
    exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
          VALUES ($1,'info','channel','old',now()-interval '40 days')`,ids[0])
    key,err:=keys.Create(ctx,&service.CreateAPIKeyInput{TenantID:ids[0],Name:"Test"})
    require.NoError(t,err)
    hash,err:=bcrypt.GenerateFromPassword([]byte(pass),bcrypt.MinCost)
    require.NoError(t,err)
    for _,role:=range []string{"admin","owner","supervisor","agent","api","super_admin"} {
        t.Logf("tenant role=%s",role)
        credential:="key:"+key.Key
        if role!="api" {
            u:=entity.NewUser(ids[0],role+"@test.org",string(hash),"Tenant",entity.UserRole(role))
            u.ID=uuid.NewString()
            require.NoError(t,users.Create(ctx,u))
            credential=login(u.Email).AccessToken
        }
        for _,path:=range []string{"/logs","/stats","/queue","/queue/stream","/whatsapp-version"} {
            call("GET","/observability"+path,credential,nil,403)
        }
        for _,path:=range []string{"/logs/cleanup","/queue/reset-consumer","/whatsapp-version/check"} {
            call("POST","/observability"+path,credential,nil,403)
        }
        call("GET","/admin/platform-probe",credential,nil,403)
        wantTenant:=200
        if role=="super_admin" { wantTenant=403 }
        call("GET","/tenant",credential,nil,wantTenant)
    }
    adminLogin:=login("admin@test.org")
    conflict:=call("POST","/users",adminLogin.AccessToken,gin.H{"email":"root@test.org","password":pass,"name":"Dup","role":"agent"},409)
    require.Contains(t,string(conflict),`"code":"CONFLICT"`)
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM users WHERE email='root@test.org'`).Scan(&n))
    require.Equal(t,1,n)
    require.Equal(t,root.User.ID,login("root@test.org").User.ID)
    wsSrv:=httptest.NewServer(r)
    t.Cleanup(wsSrv.Close)
    wsBase:="ws"+strings.TrimPrefix(wsSrv.URL,"http")+"/api/v1/ws"
    conn,resp,err:=websocket.DefaultDialer.Dial(wsBase+"?token="+url.QueryEscape(token),
        http.Header{"Cookie":{"access_token="+adminLogin.AccessToken}})
    require.NoError(t,err)
    require.Equal(t,http.StatusSwitchingProtocols,resp.StatusCode)
    require.NoError(t,conn.SetReadDeadline(time.Now().Add(2*time.Second)))
    var connected handlers.WSMessage
    require.NoError(t,conn.ReadJSON(&connected))
    require.Equal(t,handlers.WSEventConnected,connected.Type)
    payload,ok:=connected.Payload.(map[string]interface{})
    require.True(t,ok)
    require.Equal(t,ids[0],payload["tenant_id"])
    require.Equal(t,adminLogin.User.ID,payload["user_id"])
    require.NoError(t,conn.Close())
    _,resp,err=websocket.DefaultDialer.Dial(wsBase+"?token="+url.QueryEscape(adminLogin.AccessToken),nil)
    if resp!=nil { resp.Body.Close() }
    require.Error(t,err)
```

- [ ] Concluir a função com respostas reais (logs/stats/cleanup **sem** envelope `data`), conferir persistência e senha:

```go
    var logs entity.LogsResponse
    require.NoError(t,json.Unmarshal(call("GET","/observability/logs",token,nil,200),&logs))
    require.EqualValues(t,2,logs.Total)
    require.Len(t,logs.Logs,2)
    require.ElementsMatch(t,ids,[]string{logs.Logs[0].TenantID,logs.Logs[1].TenantID})
    var stats entity.SystemStats
    require.NoError(t,json.Unmarshal(call("GET","/observability/stats",token,nil,200),&stats))
    require.EqualValues(t,2,stats.Messages.Total)
    require.EqualValues(t,2,stats.Errors.Last24h)
    require.Equal(t,2,stats.Channels.Total)
    require.EqualValues(t,2,stats.Conversations.Active)
    result:=call("POST","/observability/logs/cleanup",token,gin.H{"retention_days":30},200)
    require.JSONEq(t,`{"success":true,"deleted_count":2}`,string(result))
    for _,id:=range ids {
        var total,recent int
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*),count(*) FILTER(WHERE message='new')
            FROM message_logs WHERE tenant_id=$1`,id).Scan(&total,&recent))
        require.Equal(t,1,total)
        require.Equal(t,1,recent)
    }
    t.Logf("tenants=%v logs=%d messages=%d removed=2 retained=2",ids,logs.Total,stats.Messages.Total)
    next:=uuid.NewString()
    call("PUT","/me/password",token,gin.H{"current_password":pass,"new_password":next},200)
    pass=next
    require.Equal(t,root.User.ID,login("root@test.org").User.ID)
}
```

- [ ] **Done:** Verify vermelho pelos símbolos de composição ausentes (`accessGroups`, `tenantRouteDeps`, `registerTenantRoutes`, `seedStartup`) e pela chamada antiga do construtor do WebSocket. A matriz de tenant percorre `r.Routes()` reais (mais de 100 rotas-método, incluindo `/api/v1/ws`, `/tenant`, `/users`, `/conversations`), não sentinelas; o handshake autenticado do WebSocket é exercitado com cookie de tenant e token de `super_admin` injetado em query (ignorado), provando a mesma identidade da guarda. `POST /users` com e-mail da plataforma retorna 409 e o login do `super_admin` continua 200. O probe `GET /admin/platform-probe` herda as guardas de `groups.platform` sem ocupar `/admin/tenants` (reservado à trilha B). Não chamar NATS ou WhatsApp externos: para filas e versão, matrizes de negação antes dos handlers; sucesso real de plataforma comprovado em logs/stats/cleanup.

## Phase 8: Integração no servidor

> **Execution:** nível 8 sem barreira; 1 tarefa, um subagente independente ao liberar a dependência aprovada e commitada e o arquivo.

### Task 18: Ligar bootstrap, grupos de acesso e rotas reais na composição de produção

**Depends on:** [17]

**Files:**
- Modify: `cmd/server/main.go` (startup, construtor do `wsHandler`, grupos de acesso, registro das rotas de tenant)

**Verify:** `go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'`

**Interfaces:** satisfaz todos os helpers da T17; recebe os objetos já construídos em `main`; entrega `accessGroups{platform, protected *gin.RouterGroup}` de `registerAccessGroups(api *gin.RouterGroup, auth *middleware.AuthMiddleware, limiter *middleware.RateLimiter, profile *handlers.AuthHandler, obs *handlers.ObservabilityHandler) accessGroups`; `registerTenantRoutes(protected *gin.RouterGroup, deps tenantRouteDeps)` contém o registro real das rotas de tenant, com `tenantRouteDeps` um campo por variável local usada no bloco e nomeado exatamente segundo a lista desta tarefa (inclui `permission *middleware.PermissionMiddleware`); `groups.platform`, retornado ao `main`, é o ponto único de montagem de B/E (herda `/api/v1`, `Authenticate`, limite, `RequireRole("super_admin")` e `RequirePlatformScope()`), com serviços necessários a B/E passados como novos parâmetros (na função de registro chamada em `main` sobre `groups.platform` ou, se registrado dentro de `registerAccessGroups`, como novos parâmetros da assinatura com ambos os chamadores atualizados).

- [ ] Confirmar vermelho. Substituir apenas a decisão de seed após `RunMigrations` por:

```go
demo := cfg.Server.Mode != "release" || os.Getenv("LINKTOR_SEED_DEMO") == "true"
if err := seedStartup(context.Background(),db,demo); err!=nil {
    logger.Error("Failed to seed database: "+err.Error())
}
```

- [ ] Atualizar a construção do WebSocket em `main` para a assinatura de T9: `wsHandler := handlers.NewWebSocketHandler(agentHub)`.

- [ ] Fora de `main`, definir `seedStartup`, `accessGroups` e `registerAccessGroups`. O limitador existente deve preceder todos os filhos; manter métodos, caminhos e handlers, sem prefixo `/platform` ou `/protected`:

```go
func seedStartup(ctx context.Context,db *database.PostgresDB,demo bool) error {
    if demo { return db.Seed(ctx) }
    logger.Info("Skipping demo database seed in release mode")
    return db.SeedSuperAdmin(ctx)
}

type accessGroups struct {
    platform  *gin.RouterGroup
    protected *gin.RouterGroup
}

func registerAccessGroups(api *gin.RouterGroup,auth *middleware.AuthMiddleware,limiter *middleware.RateLimiter,
    profile *handlers.AuthHandler,obs *handlers.ObservabilityHandler) accessGroups {
    authenticated:=api.Group("",auth.Authenticate())
    if limiter!=nil { authenticated.Use(limiter.Limit()) }
    authenticated.GET("/me",profile.Me)
    authenticated.PUT("/me",profile.UpdateMe)
    authenticated.PUT("/me/password",profile.ChangePassword)

    // platform is returned as groups.platform, the single mount point in main
    // for platform routes (specs 02/05), including /admin/tenants and
    // /admin/tenants/:id/owner; it inherits these guards.
    platform:=authenticated.Group("",auth.RequireRole(string(entity.UserRoleSuperAdmin)),middleware.RequirePlatformScope())
    observability:=platform.Group("/observability")
    observability.GET("/logs",obs.GetLogs)
    observability.POST("/logs/cleanup",obs.CleanupLogs)
    observability.GET("/queue",obs.GetQueueStats)
    observability.GET("/queue/:stream",obs.GetStreamInfo)
    observability.POST("/queue/reset-consumer",obs.ResetConsumer)
    observability.GET("/stats",obs.GetSystemStats)
    observability.GET("/whatsapp-version",handlers.GetWhatsAppClientVersion)
    observability.POST("/whatsapp-version/check",handlers.CheckWhatsAppClientVersion)

    protected:=authenticated.Group("",middleware.RequireTenantUser())
    return accessGroups{platform:platform,protected:protected}
}
```

- [ ] Mover o bloco `{ ... }` de rotas de tenant de `main` (de `protected.POST("/webchat/:channelId/widget-token", ...)` até `protected.GET("/ws", wsHandler.HandleConnection)`, já sem o antigo bloco `// Observability`) para `func registerTenantRoutes(protected *gin.RouterGroup, deps tenantRouteDeps)`. Declarar `tenantRouteDeps` com um campo por variável local usada no bloco, tipado como a variável atual e nomeado exatamente: `aiHandler`, `aiProviderCredentialHandler`, `analyticsHandler`, `apiKeyHandler`, `attachmentHandler`, `auditHandler`, `auditMw`, `authMiddleware`, `botHandler`, `callingHandler`, `callTracker`, `campaignHandler`, `cannedHandler`, `channelHandler`, `channelService`, `contactHandler`, `conversationHandler`, `ctwaHandler`, `flowHandler`, `gatewayHandler`, `groupHandler`, `knowledgeHandler`, `mediaHandler`, `messageHandler`, `oauthHandler`, `orderHandler`, `paymentsHandler`, `permission`, `roleHandler`, `sandboxAllowlistHandler`, `settingsHandler`, `templateHandler`, `tenantHandler`, `userHandler`, `vreHandler`, `waEmbeddedSignupHandler`, `whatsappAnalyticsHandler`, `whatsappFlowsHandler`, `wsHandler`. No corpo, trocar cada referência a essas variáveis por `deps.<nome>` (inclusive `rejectCallHandler(deps.channelService, deps.callTracker)`, `deps.permission.Require(...)` e `deps.wsHandler.HandleConnection`), preservando caminhos, métodos, escopos, papéis, auditoria e handlers; atualizar o comentário do WebSocket para identidade do contexto autenticado. Em `main`, substituir a criação de `protected`, `Use`, três rotas de perfil e o bloco de rotas por:

```go
groups := registerAccessGroups(api,authMiddleware,rateLimiter,authHandler,observabilityHandler)
registerTenantRoutes(groups.protected,tenantRouteDeps{
    aiHandler: aiHandler,
    aiProviderCredentialHandler: aiProviderCredentialHandler,
    analyticsHandler: analyticsHandler,
    apiKeyHandler: apiKeyHandler,
    attachmentHandler: attachmentHandler,
    auditHandler: auditHandler,
    auditMw: auditMw,
    authMiddleware: authMiddleware,
    botHandler: botHandler,
    callingHandler: callingHandler,
    callTracker: callTracker,
    campaignHandler: campaignHandler,
    cannedHandler: cannedHandler,
    channelHandler: channelHandler,
    channelService: channelService,
    contactHandler: contactHandler,
    conversationHandler: conversationHandler,
    ctwaHandler: ctwaHandler,
    flowHandler: flowHandler,
    gatewayHandler: gatewayHandler,
    groupHandler: groupHandler,
    knowledgeHandler: knowledgeHandler,
    mediaHandler: mediaHandler,
    messageHandler: messageHandler,
    oauthHandler: oauthHandler,
    orderHandler: orderHandler,
    paymentsHandler: paymentsHandler,
    permission: permission,
    roleHandler: roleHandler,
    sandboxAllowlistHandler: sandboxAllowlistHandler,
    settingsHandler: settingsHandler,
    templateHandler: templateHandler,
    tenantHandler: tenantHandler,
    userHandler: userHandler,
    vreHandler: vreHandler,
    waEmbeddedSignupHandler: waEmbeddedSignupHandler,
    whatsappAnalyticsHandler: whatsappAnalyticsHandler,
    whatsappFlowsHandler: whatsappFlowsHandler,
    wsHandler: wsHandler,
})
```

- [ ] **Done:** Verify verde; `git diff e57fc38 -- cmd/server/main.go` confirma que todo registro de tenant continua sob `groups.protected` via `registerTenantRoutes`, com escopos, papéis e auditoria preservados, e que o teste T17 exercita as rotas reais de `r.Routes()` (incluindo `/ws`) contra 403 de `super_admin` e 401. Conferir `groups.platform` disponível para B/E no `main` (ponto único de montagem sobre o grupo retornado; probe `GET /admin/platform-probe` herda as guardas e deixa `/admin/tenants` livre para B) e ausência de segundo registro de `/me` ou `/observability`; login/refresh, webhooks, mídia pública e o WebSocket público `/ws/:channelId` não foram movidos. Registrar o diff de grupos e a matriz HTTP.

## Rastreabilidade e gate de saída — controlador, sem nova escrita

| Critério de aceite da spec 01 | Tarefas | Verificação e evidência exigida |
|---|---|---|
| 1. Papel de plataforma sem tenant; migration aplica/reverte | 1, 2, 4, 6, 7, 8, 10, 13, 17, 18 | `TestPlatformRole`, `TestMigration00023Platform`, `TestPlatformUserRepository`, `TestUserRepository_TenantIsolation_DefenseInDepth`: JSON, RBAC sem super, wildcard owner, `22 NO → 23 YES → 22 NO`, NULL real, CRUD/guardas, colisão CRUD↔plataforma (`CONFLICT`) e `FindByEmail` desempatado para a plataforma mesmo com duplicata legada; `TestPlatformHTTP`: login e refresh com claims vazias, `POST /users` 409 e login do super_admin mantido. |
| 2. Observabilidade exclusiva, tenant 403, logs/stats/cleanup globais | 3, 11, 12, 14, 17, 18 | `TestPlatformScopes`, `TestPlatformObservability`, `TestPlatformHTTP`: negação para os cinco papéis de tenant inclusive API key nos oito caminhos e em `groups.platform`; 200 nos três handlers com SQL real, dois IDs, métricas e logs de ambos, dois antigos apagados e recentes preservados, controle local restrito. |
| 3. Super recebe 403 nas rotas de tenant; `/me` funciona | 3, 5, 9, 12, 17, 18 | `TestPlatformScopes` + `TestPlatformHTTP`: todas as rotas reais de tenant enumeradas de `r.Routes()` (mais de 100 rotas-método, inclusive `/ws`, `/tenant`, `/users`, `/conversations`) devolvem 403 `FORBIDDEN` para `super_admin`; handshake `/api/v1/ws` autenticado de tenant usa a identidade do contexto (ignora token em query) e nega `super_admin`; 401 ausente/inválido/refresh; GET/PUT de perfil e PUT de senha 200 com releitura e novo login. |
| 4. Bootstrap só com credenciais explícitas | 15, 16, 17, 18 | `TestPlatformSeed`, `TestPlatformSeedResetPreservesPlatform`, `TestPlatformSeedConcurrentReset`, `TestPlatformSeedReservedDemoEmail` e `TestPlatformHTTP`: ausência/parcial, aviso, credenciais inválidas não criam nem alteram conta, e-mail ocupado com erro sem sobrescrita, reset preserva a conta de plataforma sob advisory lock sem table lock, bcrypt ativo e idempotência, base povoada, release sem demo. |
| 5. Vet, build e testes da área verdes | 1–18 e comandos abaixo | Saídas por SHA, inclusive compilação dos mocks de handlers/serviços e integração real sem cache. |

- [ ] Com todas as tarefas aprovadas e commitadas, executar na raiz no mesmo SHA, usando a preparação PostgreSQL acima para os comandos `integration`. Interromper em qualquer exit code não zero:

```powershell
git rev-parse HEAD
git status --short
git diff --check e57fc38..HEAD
go vet ./...
go build ./...
go test ./internal/api/middleware/... ./internal/infrastructure/database/... ./internal/application/service/...
go test -count=1 ./internal/domain/entity/... ./internal/api/handlers/... ./cmd/server/... ./pkg/testutil/...
go test -count=1 -v ./internal/domain/entity ./internal/api/middleware ./internal/application/service ./internal/api/handlers -run 'TestPlatformRole|TestPlatformScopes|TestAuthenticate|TestUserService_Create_RepoConflictPropagates|TestWebSocketHandler|TestNewWebSocketHandler'
go test -tags=integration -count=1 -v ./internal/infrastructure/database -run 'TestMigration00023Platform|TestPlatformUserRepository|TestUserRepository_TenantIsolation_DefenseInDepth|TestPlatformSeed|TestPlatformObservability'
go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'
```

- [ ] Anexar ao relato da Task 14 do orquestrador as saídas vermelho → verde de **1→6, 2→7, 3→12, 4→8, 5→9, 10→13, 11→14, 15→16, 17→18**, níveis de log, resultado dos cinco critérios e SHA. Repetir gates e revisão após rebase, conforme Tasks 15–16 do orquestrador. Não abrir PR nem liberar as trilhas dependentes com falha, ausência de evidência ou teste pulado.
