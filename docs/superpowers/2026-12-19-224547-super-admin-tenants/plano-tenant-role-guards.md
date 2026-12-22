# Guardas de papéis do tenant — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Proteger o owner em `/users`, limitar os papéis delegáveis e impedir novos e-mails duplicados globalmente.

**Architecture:** Gin valida o payload; `UserService` decide sobre o alvo já escopado e compartilha a verificação de e-mail com a track E. PostgreSQL mantém a prioridade da identidade de plataforma no login e repete a checagem global sob o lock da track A para fechar a corrida entre consulta e inserção.

**Tech Stack:** Go 1.26, Gin, `pkg/errors`, testify, pgx/v5 e PostgreSQL local de testes.

## Global Constraints

- Fonte: [spec 04](spec-04-tenant-role-guards.md), R1–R3. [Orquestrador](plano-issue-13-orchestrator.md), Tasks 5, 11, 23 e 26. Worktree `../linktor-13-role-guards`, branch `feat/issue-13-tenant-role-guards`, base inspecionada `4808541`.
- Antes de executar: controlador confirma Tasks 11 e 16, rebaseia sobre `main` corrente e revalida contra A; qualquer mudança no plano exige novo `APROVADO` da Task 11.
- `admin` e `owner` delegam apenas `admin`, `supervisor`, `agent`; status `active|inactive|suspended`. Tenant vem da sessão. Em `PUT /users/:id`, `role` e `status` ausentes não alteram; `null` explícito é 400 `VALIDATION_ERROR` na fronteira HTTP antes do serviço, sem escrita. Não mudar RBAC, `/me`, senha, tokens, plataforma, rotas, UI ou e-mail por PUT.
- Sem migration, índice novo ou alteração de dados legados. Sem dependências novas.
- `400 VALIDATION_ERROR`; `403 FORBIDDEN "Owner account is managed by platform"`; `409 CONFLICT "Email already in use"`; outro tenant ou plataforma como alvo → 404 antes de verificar owner.
- Uma tarefa escreve um arquivo. Rodar `gofmt -w` só nele, registrar comando, subtestes, resultado e motivo do RED ou GREEN. Falha de compilação, ambiente, SKIP ou nenhum teste selecionado não contam. Deixar sem commit; só o controlador atualiza o grafo conforme `AGENTS.md`, commita o arquivo isolado e encaminha à revisão. RED intencional é o entregável das tarefas de teste.

---

## Premissas verificadas e mapa de arquivos

| Arquivo | Responsabilidade |
|---|---|
| `internal/infrastructure/database/platform_user_integration_test.go` | Trocar as duas expectativas antigas de reuso entre tenants; provar lookup, legado e corrida. |
| `internal/infrastructure/database/user_repo.go` | `FindByEmail` global e `Create` sob `lockEmail`. |
| `internal/application/service/user_test.go` | Contratos do mock, login, criação e escrita escopada. |
| `pkg/testutil/mock_user_repo.go` | Mock de usuários real após A; alinhar ausência e comparação. |
| `internal/application/service/user.go` | Helper de e-mail, validação e proteção do alvo. |
| `internal/api/handlers/user_test.go` | Matriz HTTP com middlewares reais e repositórios em memória. |
| `internal/api/handlers/user.go` | Normalização antes do binding, validação de PUT e autoexclusão. |

**Compatibilidade de escopo a confirmar pelo controlador antes do despacho:** a linha D do mapa diz “mocks”; após A, `pkg/testutil/mock_repos.go` contém `MockContactRepository.FindByEmail`, não o mock de usuário. Usar o arquivo real acima em vez de modificar contatos ou criar outro mock. Se o mapa literal não permitir essa substituição, resolver com o orquestrador antes de executar. `AuthService.Login` passa `email` diretamente a `FindByEmail`; para cumprir o comportamento de trim da R1 sem escrever em `auth.go` (track C), aplicar `strings.TrimSpace` na entrada desse lookup em ambos os adaptadores. É uma diferença de localização em relação à spec, não uma mudança no binding HTTP de `/login`. Confirmar essa decisão no gate do plano.

`f3d0f35` deixou `WHERE email = $1` no lookup e restringiu a colisão sob lock a `(tenant_id IS NULL OR $2::text = '')`. Só mudar o lookup deixa duas criações simultâneas passarem. D amplia o predicado da aplicação no mesmo `user_repo.go`, sem alterar `email_lock.go`, seed ou schema. `FindByTenantAndEmail` continua intacto.

**Contrato para E (spec 05, Task 26):** `func (s *UserService) ensureEmailAvailable(ctx context.Context, raw string) (string, error)` no pacote `service`. Recebe e-mail já validado, chama `repository.UserRepository.FindByEmail(ctx context.Context, email string) (*entity.User, error)` sem tenant, devolve a chave normalizada livre ou erro. E usa o retorno como e-mail do owner e propaga conflitos inclusive do `Create` transacional; não chama `UserService.Create` de tenant nem duplica a regra.

## Rastreabilidade

| Aceite da spec 04 | Tarefas | Evidência |
|---|---|---|
| Owner cria os três papéis no próprio tenant | 2, 4, 5, 6, 7 | `TestTenantUsersHTTP/owner/create` → três 201, tenant persistido da sessão apesar do body. |
| Admin não cria, edita, desativa nem muda papel do owner; nenhum dos dois atores altera/apaga owner | 2, 5, 6, 7 | `TestTenantUserWrites`, `TestTenantUsersHTTP` → 400 na criação proibida, 403 no alvo protegido, zero escritas, inclusive autoexclusão do owner. |
| Ninguém cria/promove owner ou super_admin em `/users` | 2, 5, 6, 7 | `TestTenantUserCreate`, `TestTenantUserWrites`, matriz POST/PUT em alvo comum → 400; ator não autorizado → 403. |
| E-mail usado em qualquer tenant → 409 | 1–7 | `TestPlatformUserRepository`, `TestTenantLookup`, `TestTenantUserCreate`, `TestTenantUsersHTTP` → caixa/espaços, outro tenant, próprio tenant, plataforma, corrida. |
| Testes e checks verdes | 1–7 + gate do controlador | Logs RED→GREEN, integração local e quatro comandos da Task 23. |

## Phase 1: Contratos executáveis

> **Execution:** nível 1 sem barreira; 2 tarefas, um subagente independente por tarefa, despacho imediato quando os arquivos estiverem livres e os pré-requisitos globais satisfeitos.

### Task 1: Expor a política antiga no PostgreSQL

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/database/platform_user_integration_test.go:30-192`

**Verify:** `go test -tags=integration ./internal/infrastructure/database -run '^TestPlatformUserRepository' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** consome `platformDB(t, 23)`, `seedBareTenant`, `Create` e `FindByEmail`; produz regressões `TestPlatformUserRepository`, `_EmailUniqueness` e `_ConcurrentCreatesAcrossTenants`.

- [ ] **1.** Executar Verify antes da edição. Usar somente PostgreSQL local descartável, `LINKTOR_DATABASE_HOST=127.0.0.1`, porta/credenciais de teste de `testDBConfig` e usuário com `CREATEDB`; `platformDB` cria e remove banco isolado. A baseline de A deve passar.
- [ ] **2.** Em `TestPlatformUserRepository`, após conferir `legacy` com o duplicado inserido via SQL, acrescentar:

```go
mixed, err := r.FindByEmail(ctx, " ROOT@Test.Org ")
require.NoError(t, err)
require.Equal(t, p.ID, mixed.ID)
require.Empty(t, mixed.TenantID)
```

- [ ] **3.** Em `_EmailUniqueness`, depois da asserção do e-mail original do membro, acrescentar o lookup abaixo como subteste para não interromper a matriz. Mover os dois casos do último loop (que aceitava duplicados) para a tabela do primeiro loop, que já exige `ErrCodeConflict`, ID ausente e uma linha. Apagar o último loop.

```go
t.Run("lookup", func(t *testing.T) {
    found, err := r.FindByEmail(ctx, " mEMBER@test.ORG ")
    require.NoError(t, err)
    require.Equal(t, tenantUser.ID, found.ID)
    require.Equal(t, "Member@Test.Org", found.Email)
})
```

```go
{b, tenantUser.Email}, {c, "MEMBER@test.ORG"},
```

- [ ] **4.** Em `_ConcurrentCreatesAcrossTenants` substituir `{"tenants@test.org", a, b, 2}` por `{"tenants@test.org", a, b, 1}`. Manter verificações de um vencedor, um conflito e uma linha, cenários de plataforma e `_CreateWaitsForEmailLock`.
- [ ] **5.** Executar Verify. RED: lookup não encontra a variante, `Create` aceita duplicado entre tenants e a corrida produz dois sucessos. Relatar separadamente.

### Task 2: Especificar contratos de consulta e serviço

**Depends on:** []

**Files:**
- Modify: `internal/application/service/user_test.go:422-438`

**Verify:** `go test ./internal/application/service -run '^Test(TenantLookup|TenantUserCreate|TenantUserWrites|UserService_Create_RepoConflictPropagates)$' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** usa `setupUserService`, `newTrackedUserService`, `newTestAuthService`, `createTestUser`, `MockUserRepository`; produz os testes selecionados acima para 4 e 5.

- [ ] **1.** Substituir `TestUserService_Create_RepoConflictPropagates` pelo teste e double abaixo: `ReturnError` também interrompe o lookup e deixaria de provar conflito no INSERT. O double registra a chave e injeta erro apenas na gravação.

```go
type tenantCreateRepo struct {
    *testutil.MockUserRepository
    lookup string
    writes int
}

func (r *tenantCreateRepo) FindByEmail(ctx context.Context, email string) (*entity.User, error) {
    r.lookup = email
    return r.MockUserRepository.FindByEmail(ctx, email)
}

func (r *tenantCreateRepo) Create(context.Context, *entity.User) error {
    r.writes++
    return errors.New(errors.ErrCodeConflict, "Email already in use")
}

func TestUserService_Create_RepoConflictPropagates(t *testing.T) {
    _, base, tenants := setupUserService()
    repo := &tenantCreateRepo{MockUserRepository: base}
    svc := NewUserService(repo, tenants)
    in := &CreateUserInput{TenantID:"tenant-1", Email:" Taken@Test.Org ", Password:"password123", Name:"User", Role:"agent"}
    _, err := svc.Create(t.Context(), in)
    require.Equal(t, 1, repo.writes)
    require.Equal(t, "taken@test.org", repo.lookup)
    requireTenantError(t, err, errors.ErrCodeConflict, 409)
    repo.ReturnError = errors.New(errors.ErrCodeInternal, "lookup failed")
    _, err = svc.Create(t.Context(), in)
    requireTenantError(t, err, errors.ErrCodeInternal, 500)
    require.Equal(t, 1, repo.writes)
}

func requireTenantError(t *testing.T, err error, code errors.ErrorCode, status int) {
    t.Helper()
    var app *errors.AppError
    require.ErrorAs(t, err, &app)
    require.Equal(t, code, app.Code)
    require.Equal(t, status, app.StatusCode)
}

func TestTenantLookup(t *testing.T) {
    svc, repo := newTestAuthService()
    u := createTestUser(t, "tenant-1", "Legacy@Test.Org", "password123")
    repo.Users[u.ID] = u
    _, err := repo.FindByEmail(t.Context(), "missing@test.org")
    requireTenantError(t, err, errors.ErrCodeUserNotFound, 404)
    result, err := svc.Login(t.Context(), " LEGACY@test.org ", "password123")
    require.NoError(t, err)
    require.Equal(t, u.ID, result.User.ID)
    require.Equal(t, "Legacy@Test.Org", repo.Users[u.ID].Email)
}
```

- [ ] **2.** Acrescentar criação direta sem Gin:

```go
func TestTenantUserCreate(t *testing.T) {
    in := CreateUserInput{TenantID:"tenant-1", Email:" Person@Test.Org ", Password:"password123", Name:"Person", Role:"agent"}
    for _, role := range []entity.UserRole{"owner","super_admin","","unknown"} {
        t.Run("deny-"+string(role), func(t *testing.T) {
            svc, repo, _ := setupUserService()
            bad := in
            bad.Role = role
            _, err := svc.Create(t.Context(), &bad)
            requireTenantError(t, err, errors.ErrCodeValidation, 400)
            require.Empty(t, repo.Users)
        })
    }
    for _, tenant := range []string{"tenant-1","tenant-2",""} {
        t.Run("taken-"+tenant, func(t *testing.T) {
            svc, repo, _ := setupUserService()
            role := entity.UserRoleAgent
            if tenant == "" { role = entity.UserRoleSuperAdmin }
            repo.Users["old"] = &entity.User{ID:"old", TenantID:tenant, Email:"PERSON@test.org", Role:role}
            _, err := svc.Create(t.Context(), &in)
            requireTenantError(t, err, errors.ErrCodeConflict, 409)
            require.Equal(t, "Email already in use", errors.GetAppError(err).Message)
            require.Len(t, repo.Users, 1)
            require.Equal(t, "PERSON@test.org", repo.Users["old"].Email)
        })
    }
    svc, repo, _ := setupUserService()
    u, err := svc.Create(t.Context(), &in)
    require.NoError(t, err)
    require.Equal(t, "person@test.org", repo.Users[u.ID].Email)
}
```

- [ ] **3.** Exercitar todas as famílias de escrita sem confiar só no HTTP:

```go
func TestTenantUserWrites(t *testing.T) {
    svc, repo, _ := newTrackedUserService()
    repo.Users["o"] = &entity.User{ID:"o", TenantID:"a", Role:"owner", Status:"active"}
    repo.Users["u"] = &entity.User{ID:"u", TenantID:"a", Role:"agent", Status:"active"}
    name, role, status := "Edited", entity.UserRoleAdmin, entity.UserStatusInactive
    for _, in := range []UpdateUserInput{{Name:&name},{Role:&role},{Status:&status},{Name:&name,Status:&status}} {
        _, err := svc.UpdateForTenant(t.Context(), "a", "o", &in)
        requireTenantError(t, err, errors.ErrCodeForbidden, 403)
        require.Equal(t, "Owner account is managed by platform", errors.GetAppError(err).Message)
    }
    requireTenantError(t, svc.DeleteForTenant(t.Context(), "a", "o"), errors.ErrCodeForbidden, 403)
    require.Contains(t, repo.Users, "o")
    for _, bad := range []entity.UserRole{"owner","super_admin","","unknown"} {
        _, err := svc.UpdateForTenant(t.Context(), "a", "u", &UpdateUserInput{Role:&bad})
        requireTenantError(t, err, errors.ErrCodeValidation, 400)
    }
    for _, bad := range []entity.UserStatus{"","deleted"} {
        _, err := svc.UpdateForTenant(t.Context(), "a", "u", &UpdateUserInput{Status:&bad})
        requireTenantError(t, err, errors.ErrCodeValidation, 400)
    }
    require.Zero(t, repo.updates + repo.profileUpdates + repo.combinedUpdates + len(repo.statusCalls))
}
```

- [ ] **4.** Executar Verify. RED: ausência sem código, papel indevido aceito, e-mail não normalizado, lookup ausente e owner mutável. Não introduzir referências a símbolos futuros.

## Phase 2: Adaptadores

> **Execution:** nível 2 sem barreira; 2 tarefas, um subagente independente por tarefa assim que suas próprias dependências estiverem aprovadas e commitadas e o arquivo livre.

### Task 3: Garantir a comparação global inclusive sob concorrência

**Depends on:** [1]

**Files:**
- Modify: `internal/infrastructure/database/user_repo.go:25-114`

**Verify:** `go test -tags=integration ./internal/infrastructure/database -run '^TestPlatformUserRepository' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** consome as regressões da Task 1 e `lockEmail(ctx, tx, user.Email) (string, error)` existente. Mantém `Create(ctx context.Context, user *entity.User) error` e `FindByEmail(ctx context.Context, email string) (*entity.User, error)`.

- [ ] **1.** Reproduzir RED de Verify com PostgreSQL local de teste.
- [ ] **2.** Corrigir comentário de `Create` para `// Create serializes global email collisions with bootstrap and other creates.` Substituir apenas a consulta de `taken` após `lockEmail`, mantendo `if taken`, rollback, INSERT, commit e valor recebido intactos:

```go
if err := tx.QueryRow(ctx, `SELECT EXISTS(
    SELECT 1 FROM users WHERE LOWER(email) = $1
)`, key).Scan(&taken); err != nil {
    return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
}
```

- [ ] **3.** Em `FindByEmail` substituir a cláusula e a invocação de `scanUser` como abaixo; manter `LIMIT 1`, `COALESCE`, `pgx.ErrNoRows` → `ErrCodeUserNotFound` e demais erros internos. `strings` já importado.

```sql
WHERE LOWER(email) = LOWER($1)
ORDER BY users.tenant_id NULLS FIRST, users.created_at ASC
LIMIT 1
```

```go
user, err := r.scanUser(r.db.Pool.QueryRow(ctx, query, strings.TrimSpace(email)))
```

- [ ] **4.** Executar Verify. GREEN: email legado intacto, plataforma primeiro, uma linha e um conflito por corrida; teste do lock e escritas específicas continuam verdes.

### Task 4: Alinhar o mock de usuários ao contrato do lookup

**Depends on:** [2]

**Files:**
- Modify: `pkg/testutil/mock_user_repo.go:3-72`

**Verify:** `go test ./internal/application/service -run '^Test(TenantLookup|AuthService_Login)$' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** consome `TestTenantLookup` da Task 2. Mantém `(*MockUserRepository).FindByEmail(ctx context.Context, email string) (*entity.User, error)` com erro tipado na ausência.

- [ ] **1.** Executar Verify; `TestTenantLookup` falha no `ErrorAs`.
- [ ] **2.** Importar `strings`. Somente em `FindByEmail`, preservar o retorno antecipado de `ReturnError` e substituir a busca restante. Para duplicados, priorizar plataforma e depois tenant/instante como no SQL, sem depender da ordem do mapa para tenants distintos.

```go
email = strings.TrimSpace(email)
var found *entity.User
for _, u := range m.Users {
    if !strings.EqualFold(u.Email, email) { continue }
    if found == nil || u.TenantID < found.TenantID ||
        (u.TenantID == found.TenantID && u.CreatedAt.Before(found.CreatedAt)) {
        found = u
    }
}
if found == nil {
    return nil, errors.New(errors.ErrCodeUserNotFound, "user not found")
}
return cloneUser(found), nil
```

- [ ] **3.** Executar Verify; GREEN no login com espaços e caixa e na ausência tipada. Os RED de criação/escrita da Task 2 permanecem até 5.

## Phase 3: Política de serviço

> **Execution:** nível 3 sem barreira; 1 tarefa, um subagente independente assim que sua dependência estiver aprovada e commitada e o arquivo livre.

### Task 5: Aplicar R1–R3 no serviço e entregar helper a E

**Depends on:** [4]

**Files:**
- Modify: `internal/application/service/user.go:3-189`

**Verify:** `go test ./internal/application/service -run '^Test(TenantLookup|TenantUserCreate|TenantUserWrites|UserService_.*)$' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** consome o mock da Task 4 e testes da 2 via 4. Produz `(*UserService).ensureEmailAvailable(ctx context.Context, raw string) (string, error)` para E e `(*UserService).GetManageableTenantUser(ctx context.Context, tenantID, id string) (*entity.User, error)` para o ramo de autoexclusão da 7. Preserva assinaturas de `Create`, `UpdateForTenant`, `DeleteForTenant`, `Update` e `Delete`.

- [ ] **1.** Executar Verify. Confirmar RED de `TestTenantUserCreate`, `TestTenantUserWrites` e `TestUserService_Create_RepoConflictPropagates`. Não depende da Task 3: testes usam mock.
- [ ] **2.** Importar `strings` e acrescentar:

```go
func tenantRoleAllowed(role entity.UserRole) bool {
    return role == entity.UserRoleAgent || role == entity.UserRoleSupervisor || role == entity.UserRoleAdmin
}

func (s *UserService) ensureEmailAvailable(ctx context.Context, raw string) (string, error) {
    email := strings.ToLower(strings.TrimSpace(raw))
    _, err := s.userRepo.FindByEmail(ctx, email)
    if err == nil {
        return "", errors.New(errors.ErrCodeConflict, "Email already in use")
    }
    if app := errors.GetAppError(err); app != nil && app.Code == errors.ErrCodeUserNotFound {
        return email, nil
    }
    return "", errors.Wrap(err, errors.ErrCodeInternal, "Failed to check email")
}
```

- [ ] **3.** No início de `Create` rejeitar papéis fora da lista. Depois das verificações existentes de tenant e quota substituir o bloco `FindByTenantAndEmail` pelo helper; manter hash, UUID, propagação de AppError na gravação e usar `email` no construtor:

```go
if !tenantRoleAllowed(input.Role) {
    return nil, errors.Validation("Invalid role")
}
```

```go
email, err := s.ensureEmailAvailable(ctx, input.Email)
if err != nil { return nil, err }
```

```go
user := entity.NewUser(input.TenantID, email, passwordHash, input.Name, input.Role)
```

- [ ] **4.** Acrescentar o guard de alvo após `GetByTenantAndID`. Não aplicar nas leituras, em `Update` genérico ou em `/me`. O `super_admin` sem tenant já é invisível; não aceitar escopo vazio.

```go
func (s *UserService) GetManageableTenantUser(ctx context.Context, tenantID, id string) (*entity.User, error) {
    user, err := s.GetByTenantAndID(ctx, tenantID, id)
    if err != nil { return nil, err }
    if tenantID == "" || user.Role == entity.UserRoleSuperAdmin {
        return nil, errors.New(errors.ErrCodeUserNotFound, "User not found")
    }
    if user.Role == entity.UserRoleOwner {
        return nil, errors.Forbidden("Owner account is managed by platform")
    }
    return user, nil
}
```

- [ ] **5.** Para não reler o alvo entre autorização e escrita, extrair em `Update` o trecho de `hasProfile :=` até `return user, nil` intacto para `applyUserUpdate` abaixo, declarando `var err error` antes de `hasProfile`. Em `Delete` extrair o trecho `if err := s.userRepo.Delete` até `return nil` intacto para `deleteUser`. Manter as leituras e respectivos erros nos métodos genéricos, terminando-os respectivamente com `return s.applyUserUpdate(ctx, user, input)` e `return s.deleteUser(ctx, id, tenantID)`.

```go
// Assinaturas dos dois blocos extraídos:
func (s *UserService) applyUserUpdate(ctx context.Context, user *entity.User, input *UpdateUserInput) (*entity.User, error)
func (s *UserService) deleteUser(ctx context.Context, id, tenantID string) error
```

- [ ] **6.** Substituir os métodos escopados, mantendo o tenant da requisição no DELETE e as escritas específicas de A:

```go
func (s *UserService) UpdateForTenant(ctx context.Context, tenantID, id string, input *UpdateUserInput) (*entity.User, error) {
    user, err := s.GetManageableTenantUser(ctx, tenantID, id)
    if err != nil { return nil, err }
    if input.Role != nil && !tenantRoleAllowed(*input.Role) {
        return nil, errors.Validation("Invalid role")
    }
    if input.Status != nil {
        switch *input.Status {
        case entity.UserStatusActive, entity.UserStatusInactive, entity.UserStatusSuspended:
        default:
            return nil, errors.Validation("Invalid status")
        }
    }
    return s.applyUserUpdate(ctx, user, input)
}

func (s *UserService) DeleteForTenant(ctx context.Context, tenantID, id string) error {
    user, err := s.GetManageableTenantUser(ctx, tenantID, id)
    if err != nil { return err }
    return s.deleteUser(ctx, user.ID, tenantID)
}
```

- [ ] **7.** Executar Verify; GREEN inclusive quota, tenant ausente, conflitos do insert, erro do lookup sem insert, isolamento e writes específicos. Informar ao controlador o contrato para E.

## Phase 4: Contrato HTTP

> **Execution:** nível 4 sem barreira; 1 tarefa, um subagente independente ao liberar a dependência aprovada e commitada e o arquivo.

### Task 6: Fixar a matriz HTTP e reproduzir os desvios do handler

**Depends on:** [5]

**Files:**
- Modify: `internal/api/handlers/user_test.go:3-346`

**Verify:** `go test ./internal/api/handlers -run '^TestTenantUsersHTTP$' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** consome `UserService` real com guardas da Task 5 e `setupUserTest(t)`; produz `TestTenantUsersHTTP`. Reproduz `RequireTenantUser()` e `RequireRole("admin","owner")` de `cmd/server/main.go`, sem depender de token ou banco.

- [ ] **1.** Importar `bytes`, `net/http/httptest`, `github.com/msgfy/linktor/internal/api/middleware` e `github.com/gin-gonic/gin/binding`. Acrescentar o executor com uma fixture nova por chamada, incluindo alvo não owner e ator owner real no caso de autoexclusão:

```go
func checkTenantHTTP(t *testing.T, actor, method, path string, body any, want int, code string) {
    t.Helper()
    h, repo, tenants := setupUserTest(t)
    tenants.Tenants["a"] = &entity.Tenant{ID:"a"}
    for _, x := range []struct{ id, tenant string; role entity.UserRole }{
        {"owner","a","owner"}, {"admin","a","admin"}, {"member","a","agent"},
        {"foreign","b","owner"}, {"root","","super_admin"},
    } {
        repo.Users[x.id] = &entity.User{ID:x.id, TenantID:x.tenant, Role:x.role,
            Email:x.id+"@Test.Org", Name:x.id, Status:"active"}
    }
    before := make(map[string]entity.User)
    for id, u := range repo.Users { before[id] = *u }
    r := gin.New()
    r.Use(func(c *gin.Context) {
        c.Set(middleware.TenantIDKey, "a")
        c.Set(middleware.UserIDKey, actor)
        c.Set(middleware.UserRoleKey, actor)
        c.Next()
    }, middleware.RequireTenantUser(), middleware.NewAuthMiddleware(nil,nil).RequireRole("admin","owner"))
    r.POST("/users", h.Create)
    r.GET("/users", h.List)
    r.PUT("/users/:id", h.Update)
    r.DELETE("/users/:id", h.Delete)
    raw, err := json.Marshal(body)
    require.NoError(t, err)
    if body == nil { raw = nil }
    req := httptest.NewRequest(method, path, bytes.NewReader(raw))
    req.Header.Set("Content-Type", "application/json")
    w := httptest.NewRecorder()
    r.ServeHTTP(w, req)
    require.Equal(t, want, w.Code, "%s %s %s", method, path, w.Body.String())
    if want >= 400 {
        require.Len(t, repo.Users, len(before))
        for id, old := range before { require.Equal(t, &old, repo.Users[id]) }
        if actor != "owner" && actor != "admin" {
            var denied struct{ Code string `json:"code"` }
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
        if want == 403 { require.Equal(t, "Owner account is managed by platform", resp.Error.Message) }
        if want == 409 { require.Equal(t, "Email already in use", resp.Error.Message) }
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
        for _, item := range list { require.Equal(t, "a", item.(map[string]any)["tenant_id"]) }
    case "PUT":
        fields := body.(map[string]string)
        u := repo.Users["member"]
        if v, ok := fields["role"]; ok { require.Equal(t, v, string(u.Role)) }
        if v, ok := fields["status"]; ok { require.Equal(t, v, string(u.Status)) }
        if v, ok := fields["name"]; ok { require.Equal(t, v, u.Name) }
        require.Equal(t, "member@Test.Org", u.Email)
    }
}
```

- [ ] **2.** Acrescentar matriz. O teste de binding separado impede que a defesa do serviço mascare ausência de validação em Gin.

```go
func TestTenantUsersHTTP(t *testing.T) {
    post := func(role, email string) map[string]string {
        return map[string]string{"tenant_id":"b","role":role,"email":email,"password":"password123","name":"New"}
    }
    t.Run("binding", func(t *testing.T) {
        for _, bad := range []string{"owner","super_admin","unknown",""} {
            require.Error(t, binding.Validator.ValidateStruct(&UpdateUserRequest{Role:&bad}))
            require.Error(t, binding.Validator.ValidateStruct(&UpdateUserRequest{Status:&bad}))
        }
    })
    for _, actor := range []string{"owner","admin"} {
        t.Run(actor, func(t *testing.T) {
            for i, role := range []string{"admin","supervisor","agent"} {
                t.Run("create/"+role, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"POST","/users",post(role,"New@Test.Org"),201,"")
                })
                t.Run("update/"+role, func(t *testing.T) {
                    status := []string{"active","inactive","suspended"}[i]
                    checkTenantHTTP(t,actor,"PUT","/users/member",map[string]string{"role":role,"status":status,"email":"other@test.org"},200,"")
                })
            }
            for _, role := range []string{"owner","super_admin","","unknown"} {
                t.Run("deny-post/"+role, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"POST","/users",post(role,"new@test.org"),400,"VALIDATION_ERROR")
                })
                t.Run("deny-put/"+role, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"PUT","/users/member",map[string]string{"role":role},400,"VALIDATION_ERROR")
                })
            }
            for _, field := range []string{"role","status"} {
                t.Run("null-put/"+field, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"PUT","/users/member",map[string]any{field:nil},400,"VALIDATION_ERROR")
                })
            }
            t.Run("partial", func(t *testing.T) {
                checkTenantHTTP(t,actor,"PUT","/users/member",map[string]string{"name":"Renamed"},200,"")
                checkTenantHTTP(t,actor,"PUT","/users/member",map[string]string{"role":"supervisor"},200,"")
                checkTenantHTTP(t,actor,"PUT","/users/member",map[string]string{"status":"inactive"},200,"")
            })
            for field, value := range map[string]string{"name":"Edit","role":"agent","status":"inactive","avatar_url":"https://example.org/a"} {
                t.Run("protect/"+field, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"PUT","/users/owner",map[string]string{field:value},403,"FORBIDDEN")
                })
            }
            t.Run("protect/delete", func(t *testing.T) {
                checkTenantHTTP(t,actor,"DELETE","/users/owner",nil,403,"FORBIDDEN")
            })
            for _, target := range []string{"foreign","root"} {
                t.Run("hidden/"+target, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"PUT","/users/"+target,map[string]string{"name":"Changed"},404,"USER_NOT_FOUND")
                    checkTenantHTTP(t,actor,"DELETE","/users/"+target,nil,404,"USER_NOT_FOUND")
                })
            }
            for _, email := range []string{"MEMBER@test.org","FOREIGN@test.org","ROOT@test.org"," foreign@test.org "} {
                t.Run("taken/"+email, func(t *testing.T) {
                    checkTenantHTTP(t,actor,"POST","/users",post("agent",email),409,"CONFLICT")
                })
            }
            t.Run("trim", func(t *testing.T) {
                checkTenantHTTP(t,actor,"POST","/users",post("agent"," New@Test.Org "),201,"")
                checkTenantHTTP(t,actor,"POST","/users",post("agent"," bad "),400,"VALIDATION_ERROR")
            })
            checkTenantHTTP(t,actor,"PUT","/users/member",map[string]string{"status":"deleted"},400,"VALIDATION_ERROR")
            checkTenantHTTP(t,actor,"GET","/users",nil,200,"")
        })
    }
    checkTenantHTTP(t,"admin","DELETE","/users/admin",nil,400,"VALIDATION_ERROR")
    for _, actor := range []string{"agent","supervisor","super_admin"} {
        checkTenantHTTP(t,actor,"POST","/users",post("agent","new@test.org"),403,"FORBIDDEN")
    }
}
```

- [ ] **3.** Executar Verify. RED em `binding`, `null-put/role` e `null-put/status` (hoje `null` vira ponteiro nil e retorna 200), e-mails com espaços (400 antes do serviço) e `owner/protect/delete` (400 de autoexclusão antes do guard). Demais cenários de serviço já devem passar, incluindo PUT válido contra owner, `partial`, 404 e 409 sem espaços.

## Phase 5: Fronteira Gin

> **Execution:** nível 5 sem barreira; 1 tarefa, um subagente independente assim que sua dependência estiver aprovada e commitada e o arquivo livre.

### Task 7: Validar DTOs e dar precedência ao owner na autoexclusão

**Depends on:** [6]

**Files:**
- Modify: `internal/api/handlers/user.go:3-300`

**Verify:** `go test ./internal/api/handlers -run '^Test(TenantUsersHTTP|UserHandler_.*)$' -count=1 -v`

**Commit (controller only):** somente o controlador, após o relato, antes da revisão.

**Interfaces:** consome `TestTenantUsersHTTP` e `GetManageableTenantUser(ctx context.Context, tenantID, id string) (*entity.User, error)` da Task 5 via 6. Mantém contratos HTTP e assinaturas dos handlers.

- [ ] **1.** Confirmar RED de Verify: `ShouldBindJSON` verifica `required,email` antes do serviço, `UpdateUserRequest` sem `oneof` deixa passar papel/status inválidos, `null-put/*` retorna 200 (ausente e `null` chegam como ponteiro nil) e `owner/protect/delete` cai na autoexclusão.
- [ ] **2.** Importar `encoding/json`, `fmt` e `strings`. Manter tags de POST (`required,email`, senha mínima 8, nome obrigatório e `required,oneof=agent supervisor admin`), sem `tenant_id`. Normalizar espaços no DTO antes de Gin validar; usar tipo local distinto para não recursar. Minúsculas continuam responsabilidade do helper.

```go
func (req *CreateUserRequest) UnmarshalJSON(data []byte) error {
    type payload CreateUserRequest
    if err := json.Unmarshal(data, (*payload)(req)); err != nil { return err }
    req.Email = strings.TrimSpace(req.Email)
    return nil
}
```

- [ ] **3.** Substituir somente os dois campos de `UpdateUserRequest` mantendo ponteiros (ausente não altera; string vazia é inválida), nome/avatar e mapeamento para `UpdateUserInput`. `binding:"omitempty,oneof=..."` sozinho não distingue ausência de `null` explícito: `encoding/json` converte ambos em ponteiro nil e o `omitempty` pula a validação. Um `UnmarshalJSON` próprio com `json.RawMessage` não ponteiro distingue os casos (ausente fica `nil`; `null` explícito chega como `"null"`) e retorna erro no `ShouldBindJSON`, antes do serviço, resultando em 400 `VALIDATION_ERROR` sem escrita; os campos seguem `*string` com as tags de binding e o `omitempty` JSON impede que marshaling de struct em teste emita `null` para campo ausente:

```go
Role   *string `json:"role,omitempty" binding:"omitempty,oneof=agent supervisor admin"`
Status *string `json:"status,omitempty" binding:"omitempty,oneof=active inactive suspended"`

func (req *UpdateUserRequest) UnmarshalJSON(data []byte) error {
    var raw struct {
        Name      *string         `json:"name"`
        Role      json.RawMessage `json:"role"`
        AvatarURL *string         `json:"avatar_url"`
        Status    json.RawMessage `json:"status"`
    }
    if err := json.Unmarshal(data, &raw); err != nil {
        return err
    }
    req.Name = raw.Name
    req.AvatarURL = raw.AvatarURL
    var err error
    if req.Role, err = decodeOptionalString(raw.Role, "role"); err != nil {
        return err
    }
    req.Status, err = decodeOptionalString(raw.Status, "status")
    return err
}

func decodeOptionalString(raw json.RawMessage, field string) (*string, error) {
    if raw == nil {
        return nil, nil
    }
    if strings.TrimSpace(string(raw)) == "null" {
        return nil, fmt.Errorf("%s cannot be null", field)
    }
    var value string
    if err := json.Unmarshal(raw, &value); err != nil {
        return nil, err
    }
    return &value, nil
}
```

- [ ] **4.** Em `Delete` substituir só o bloco `if id == currentUserID`. Consultar o papel persistido em vez de confiar em claims possivelmente antigas. Não remover a proteção de autoexclusão nem executar DELETE nesse ramo. Para os demais IDs manter `DeleteForTenant`:

```go
if id == currentUserID {
    if _, err := h.userService.GetManageableTenantUser(c.Request.Context(), tenantID, id); err != nil {
        RespondError(c, err)
        return
    }
    RespondValidationError(c, "Cannot delete your own account", nil)
    return
}
```

- [ ] **5.** Executar Verify. GREEN: `null` explícito em `role`/`status` → 400 `VALIDATION_ERROR` sem escrita, `partial` → 200, owner contra si → 403, admin contra si → 400, exclusão permitida → 204, binding inválido → 400 e espaços válidos → 201/409.

## Gate de saída — controlador, Task 23 do orquestrador

- [ ] Todas as tarefas D aprovadas e commitadas. Anexar logs RED→GREEN (1→3, 2→4/5, 6→7, incluindo `null-put/*` RED em 6 → GREEN em 7), inclusive execução da integração da Task 3 sem SKIP. Não tratar falha de infraestrutura como sucesso.
- [ ] Rodar os quatro comandos abaixo na raiz e exigir todos verdes. `make test` gera `coverage.out`; não versionar nem sobrescrever evidência preexistente.

```sh
go vet ./...
go build ./...
make test
go test ./internal/api/handlers/... ./internal/application/service/...
```

- [ ] Anexar a saída verbose das Tasks 5 e 7 com as quatro evidências da Task 23:
  - (a) `owner` cria `admin`, `supervisor` e `agent` do seu tenant;
  - (b) para atores `admin` e `owner`, `PUT` ou `DELETE` válido em `/users/:id` contra um `owner` existente do mesmo tenant retorna 403 `FORBIDDEN`;
  - (c) para esses atores, `POST /users` ou `PUT /users/:id` em alvo não owner solicitando `role=owner` ou `role=super_admin`, ou `PUT /users/:id` com `role` ou `status` explicitamente `null`, retorna 400 `VALIDATION_ERROR` sem escrita;
  - (d) e-mail já usado em qualquer tenant retorna 409 na criação.
- [ ] Entregar ao controlador para Task 24; na Task 26 revalidar E contra o helper e os guardas efetivamente mergeados.
