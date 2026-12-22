# Provisionamento de owner de plataforma — Track E Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir exclusivamente ao `super_admin` consultar, criar, redefinir a senha e desativar/reativar o único owner de cada tenant.

**Architecture:** Montar quatro endpoints Gin em `groups.platform` de A, passando somente o tenant do path ao `UserService`. Compartilhar a criação interna com D sem abrir `Create` para owner; PostgreSQL arbitra a corrida por tenant e os métodos de escrita por coluna preservam credenciais e papel.

**Tech Stack:** Go, Gin, testify, bcrypt, pgx/v5, PostgreSQL 16, goose/v3, swag v1.16.4.

## Global Constraints

- Fonte: `spec-05-platform-owner-provisioning.md`; dependências `spec-04-tenant-role-guards.md` R1–R3 e A; `plano-issue-13-orchestrator.md` Tasks 6, 12, 25 e 26.
- Base `/api/v1`; `401` sem autenticação, `403` para usuário de tenant. Nunca aceitar papel/scope do corpo. Sem convite, troca obrigatória, revogação de tokens, UI ou mudanças de RBAC.
- Senhas de no mínimo 8 caracteres; nunca retornar/logar senha ou hash. `owner` ativo por padrão, inclusive inativo ocupa a vaga. E-mail único global **na aplicação**, sem índice global ou saneamento automático de legado.
- Erros de `pkg/errors` e envelope `Response`; usar `UserResponse` e, para reset, `200` com `data.message = "Owner password updated"`.
- Um arquivo por tarefa. Cada implementador entrega comando, saída/razão do RED ou GREEN, diff do único arquivo sem commit. **Commit (controller only):** apenas o controlador commita serialmente esse arquivo, com `code-review-graph update` antes (ou `build` se mudou de branch), e exige revisão individual antes de liberar dependentes. Usar `gofmt -w` somente no Go escrito, nunca nos gerados.

---

## Entrada obrigatória — antes de qualquer despacho

- [ ] Controlador: confirmar Task 12 `APROVADO`, merges A e D (16 e 25), árvore limpa e `git branch --show-current` = `feat/issue-13-owner-provisioning` em `../linktor-13-owner`. `git fetch origin main` e `git rebase origin/main`; registrar SHA base/head e confirmar `git merge-base --is-ancestor origin/main HEAD`. Não executar este rascunho sobre 4808541 sem D.
- [ ] Conferir `rg -n 'ensureEmail|FindByEmail|FindOwner|UpdateForTenant|DeleteForTenant|HashPassword|lockEmail' internal/application/service internal/infrastructure/database/user_repo.go pkg/testutil/mock_user_repo.go` e `rg -n 'groups.platform|registerAccessGroups|RequirePlatformScope|RequireRole' cmd/server/main.go`. Verificar também construtores de auth após C, binding de D, nome do parâmetro `:id` após B, versão livre 24 e testes de guards. `RequirePlatformScope` sozinho não verifica papel; manter `Authenticate` + `RequireRole(super_admin)` + scope vazio de A.
- [ ] Contrato esperado de D: criação normal restringe `admin|supervisor|agent`, normaliza `strings.ToLower(strings.TrimSpace(email))`, chama helper compartilhado (ex.: `ensureEmailAvailable(ctx context.Context, email string) error`), usa `UserRepository.FindByEmail(context.Context,string) (*entity.User,error)` com `LOWER(email)=LOWER($1)` incluindo plataforma, ausência permite prosseguir, falha operacional não, colisão → `409 CONFLICT "Email already in use"`. Login aceita outra caixa. Preservar checagem transacional de D sob `lockEmail`; se ainda houver somente o filtro de A para plataforma, confirmar com D a garantia para criações concorrentes antes de executar; não duplicar a política em E. Confirmar bloqueio PUT/DELETE owner local 403 e externo 404. Reusar o nome/assinatura real via extração do trecho comum de `Create` na T9; se inline, extrair uma vez, nunca copiar. Se a regra/guardas faltarem, bloquear até D fornecer o contrato. **Qualquer ajuste necessário no plano**, inclusive por divergência de assinatura, atualizar no branch e repetir Task 12 até `APROVADO` antes de executar.
- [ ] Baseline: `go test -count=1 ./pkg/testutil ./internal/api/handlers ./internal/application/service ./internal/infrastructure/database ./cmd/server`. Registrar falhas anteriores separadamente. Para integração criar instância exclusiva local; nunca apontar para banco compartilhado: `TestPlatformHTTP` derruba `public`. PowerShell no worktree, repassar env a cada executor:

```powershell
$env:LINKTOR_DATABASE_HOST='127.0.0.1'
$env:LINKTOR_DATABASE_PORT='55473'
$env:LINKTOR_DATABASE_DATABASE='linktor_track_a_test'
$env:LINKTOR_DATABASE_USER='linktor'
$env:LINKTOR_DATABASE_PASSWORD=[guid]::NewGuid().ToString()
$cid=docker run -d --rm -p 127.0.0.1:55473:5432 -e POSTGRES_DB=linktor_track_a_test -e POSTGRES_USER=linktor -e "POSTGRES_PASSWORD=$env:LINKTOR_DATABASE_PASSWORD" pgvector/pgvector:pg16
if ($LASTEXITCODE -ne 0) { throw 'Não iniciar testes sem container exclusivo' }
docker port $cid 5432
docker exec $cid pg_isready -h 127.0.0.1 -U linktor -d linktor_track_a_test
```

Exigir porta indicada e `accepting connections` antes do teste. `platformDB` cria e remove banco próprio via `postgres`; não rodar a suíte integration inteira. Ao final `docker stop $cid` apenas para o ID desta execução.

## Mapa de arquivos e convenções

| Tarefas | Arquivos relativos à raiz e responsabilidade |
|---|---|
| 1, 3, 5, 6 | `internal/infrastructure/database/{migrations_00024_integration_test.go,migrations/00024_users_one_owner_per_tenant.sql,owner_repo_integration_test.go,user_repo.go}` — integridade e consulta |
| 2, 4, 7 | `pkg/testutil/{owner_repo_test.go,mock_repos.go}`, `internal/domain/repository/user.go` — mock e contrato |
| 8, 9 | `internal/application/service/{owner_test.go,user.go}` — invariantes, autenticação e ciclo |
| 10, 11 | `internal/api/handlers/{platform_owner_test.go,platform_owner.go}` — contrato HTTP e godoc |
| 12, 13 | `cmd/server/{platform_integration_test.go,main.go}` — montagem real com JWT e PostgreSQL |
| 14–16 | `docs/{docs.go,swagger.json,swagger.yaml}` — regeneração por formato |

`MockUserRepository` e `cloneUser` estão em **mock_user_repo.go**, não em `mock_repos.go`; adicionar somente o método no segundo, mesmo pacote e imports existentes, respeitando o mapa. A atualização genérica `Update` é de perfil: usar `UpdatePassword`/`UpdateStatus` (ambos escopados por ID + tenant, `updated_at` no SQL). `HashPassword` é de `internal/application/service/auth.go`, não do seed. RBAC em `internal/domain/entity/role.go`: `SystemRolePermissions("owner")` fornece `*`/`manage`; não cadastrar permissões novas.

Nos blocos Go usar o pacote do diretório, imports conforme símbolos (`github.com/msgfy/linktor/` + caminhos do mapa ou `internal/domain/entity`, `internal/infrastructure/config`, `internal/api/middleware`, `pkg/testutil`, `pkg/errors` como `app`; `github.com/stretchr/testify/require`, `github.com/google/uuid`, `github.com/gin-gonic/gin`, `github.com/jackc/pgx/v5[/pgconn]`, `golang.org/x/crypto/bcrypt`, demais stdlib). Em `user.go` já há `errors` de `pkg/errors`: usar esse nome. Testes de banco começam com `//go:build integration`, linha vazia e `package database`. RED por símbolo novo só vale se for o único motivo; repetir após implementação e exigir asserções executadas, sem skip. Reservar leitura de pacote compartilhado durante cada prova, inclusive `swag` e `go test`, sem editar arquivos de outra tarefa.

## RASTREABILIDADE

| Critério de aceite spec 05 | Tarefas | Evidência |
|---|---|---|
| 1. Super admin cria com senha e acesso total | 7–13 | `TestOwnerService`, `TestPlatformOwner`, `TestPlatformHTTP`: 7/8 caracteres, 201 pelo path, bcrypt, login, wildcard e `/users` |
| 2. Um owner e e-mail global | 1–11, 12–13 | `TestMigration00024Owner`, `TestOwnerRepository`, `TestMockOwner`, `TestOwnerService`, `TestPlatformOwner`, `TestPlatformHTTP`: 23505→409, down/up, inativo, outro tenant/plataforma, quota |
| 3. Reset e status | 8–13 | senha antiga recusada, nova aceita, `inactive` bloqueia e `active` restaura, GET/PUT sem owner 404 |
| 4. Isolamento e proteção `/users` | 10–13 | JWT real 401/403 nos quatro métodos e PUT/DELETE local 403 versus externo 404 |
| 5. Swagger e qualidade | 11, 14–16 + gate | quatro operações, três artefatos regenerados, vet/build/test |

## Phase 1: Contratos de persistência

> **Execution:** não bloqueante, nível 1, 2 tarefas, um subagente independente por tarefa assim que disponível, sem barreira de fase.

### Task 1: Especificar up/down e violação real

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/database/migrations_00024_integration_test.go`

**Interfaces:** consome `platformDB(t,23)`, `newGooseProvider(t,db)` e `seedBareTenant(t,ctx,db)` de A; produz `TestMigration00024Owner`.

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestMigration00024Owner$'`

- [ ] Escrever o teste abaixo no PostgreSQL descartável.

```go
func TestMigration00024Owner(t *testing.T) {
    ctx, db := t.Context(), platformDB(t,23)
    p := newGooseProvider(t,db)
    a,b := seedBareTenant(t,ctx,db),seedBareTenant(t,ctx,db)
    check := func(want int64, present bool) {
        v,err := p.GetDBVersion(ctx); require.NoError(t,err); require.Equal(t,want,v)
        var found bool
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT to_regclass('public.users_one_owner_per_tenant') IS NOT NULL`).Scan(&found))
        require.Equal(t,present,found); t.Log(v,found)
    }
    insert := func(id,role string) error {
        _,err := db.Pool.Exec(ctx,`INSERT INTO users(tenant_id,email,password_hash,name,role) VALUES($1,$2,'hash','Test',$3)`,id,uuid.NewString()+"@test.org",role)
        return err
    }
    check(23,false)
    require.NoError(t,insert(a,"owner"))
    _,err := p.UpTo(ctx,24); require.NoError(t,err); check(24,true)
    require.NoError(t,insert(b,"owner"))
    for range 2 { require.NoError(t,insert(a,"agent")) }
    var pe *pgconn.PgError
    require.ErrorAs(t,insert(a,"owner"),&pe)
    require.Equal(t,"23505",pe.Code); require.Equal(t,"users_one_owner_per_tenant",pe.ConstraintName)
    t.Log(pe.Code,pe.ConstraintName)
    _,err = p.DownTo(ctx,23); require.NoError(t,err); check(23,false)
    require.NoError(t,insert(a,"owner"))
    _,err = p.UpTo(ctx,24); require.Error(t,err); check(23,false)
}
```

- [ ] Rodar Verify. RED: versão 24 indisponível ou versão continua 23, não erro de conexão.

### Task 2: Especificar mock desacoplado

**Depends on:** []

**Files:**
- Create: `pkg/testutil/owner_repo_test.go`

**Interfaces:** consome `NewMockUserRepository() *MockUserRepository`; produz `TestMockOwner`.

**Verify:** `go test -count=1 -v ./pkg/testutil -run '^TestMockOwner$'`

- [ ] Em `package testutil` escrever:

```go
func TestMockOwner(t *testing.T) {
    m,ctx := NewMockUserRepository(),t.Context()
    m.Users["a"]=&entity.User{ID:"a",TenantID:"A",Role:entity.UserRoleOwner,Status:entity.UserStatusInactive}
    m.Users["b"]=&entity.User{ID:"b",TenantID:"B",Role:entity.UserRoleAdmin}
    _,err:=m.FindOwnerByTenant(ctx,"B")
    require.Equal(t,app.ErrCodeUserNotFound,app.GetAppError(err).Code)
    u,err:=m.FindOwnerByTenant(ctx,"A"); require.NoError(t,err); require.Equal(t,"a",u.ID)
    u.Name="changed"; require.Empty(t,m.Users["a"].Name)
    m.ReturnError=context.Canceled
    _,err=m.FindOwnerByTenant(ctx,"A"); require.ErrorIs(t,err,context.Canceled)
}
```

- [ ] Verify RED: `m.FindOwnerByTenant undefined`.

## Phase 2: Índice e mock

> **Execution:** nível 2 não bloqueante, 2 tarefas, um subagente independente por tarefa liberada por suas dependências, sem barreira.

### Task 3: Proteger a vaga inclusive para inativos

**Depends on:** [1]

**Files:**
- Create: `internal/infrastructure/database/migrations/00024_users_one_owner_per_tenant.sql`

**Interfaces:** consome T1; produz índice `users_one_owner_per_tenant` detectável por `pgconn.PgError.ConstraintName`.

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestMigration00024Owner$'`

- [ ] Confirmar RED e escrever:

```sql
-- +goose Up
-- Legacy duplicates must be resolved manually before retrying; never delete owners here.
-- SELECT tenant_id FROM users WHERE role='owner' AND tenant_id IS NOT NULL GROUP BY tenant_id HAVING count(*) > 1;
CREATE UNIQUE INDEX IF NOT EXISTS users_one_owner_per_tenant
ON users(tenant_id) WHERE role = 'owner' AND tenant_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS users_one_owner_per_tenant;
```

- [ ] Verify GREEN: guardar 23→24→23, 23505 com nome correto, duplicata aceita após down, novo up com legado rejeitado sem exclusão.

### Task 4: Implementar consulta no mock

**Depends on:** [2]

**Files:**
- Modify: `pkg/testutil/mock_repos.go` — antes de `MockContactRepository`

**Interfaces:** consome `cloneUser(*entity.User) *entity.User`; produz método testado por T2.

**Verify:** `go test -count=1 -v ./pkg/testutil -run '^TestMockOwner$'`

- [ ] Confirmar RED e inserir:

```go
func (m *MockUserRepository) FindOwnerByTenant(ctx context.Context, tenantID string) (*entity.User,error) {
    if m.ReturnError!=nil { return nil,m.ReturnError }
    for _,u:=range m.Users {
        if u.TenantID==tenantID && u.Role==entity.UserRoleOwner { return cloneUser(u),nil }
    }
    return nil,errors.New(errors.ErrCodeUserNotFound,"Owner not found")
}
```

- [ ] Verify GREEN: sem alias, sem filtrar status ou devolver admin.

## Phase 3: Consulta PostgreSQL

> **Execution:** nível 3 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 5: Reproduzir corrida ignorando o pré-check do serviço

**Depends on:** [3]

**Files:**
- Create: `internal/infrastructure/database/owner_repo_integration_test.go`

**Interfaces:** consome banco v24 e `NewUserRepository(db)`; produz `TestOwnerRepository`.

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestOwnerRepository$'`

- [ ] Inserir diretamente pelo repo dois owners distintos, sem depender de timing de goroutines:

```go
func TestOwnerRepository(t *testing.T) {
    ctx,db:=t.Context(),platformDB(t,24)
    r:=NewUserRepository(db)
    a,b:=seedBareTenant(t,ctx,db),seedBareTenant(t,ctx,db)
    add:=func(id string,role entity.UserRole) (*entity.User,error) {
        u:=entity.NewUser(id,uuid.NewString()+"@test.org","hash","Test",role)
        u.ID=uuid.NewString()
        return u,r.Create(ctx,u)
    }
    _,err:=add(b,entity.UserRoleAdmin); require.NoError(t,err)
    u,err:=add(a,entity.UserRoleOwner); require.NoError(t,err)
    require.NoError(t,r.UpdateStatus(ctx,u.ID,a,entity.UserStatusInactive))
    _,err=r.FindOwnerByTenant(ctx,b); require.Equal(t,app.ErrCodeUserNotFound,app.GetAppError(err).Code)
    _,err=add(b,entity.UserRoleOwner); require.NoError(t,err)
    _,err=add(a,entity.UserRoleOwner)
    var ae *app.AppError
    require.ErrorAs(t,err,&ae); require.Equal(t,409,ae.StatusCode)
    require.Equal(t,app.ErrCodeConflict,ae.Code); require.Equal(t,"Tenant already has an owner",ae.Message)
    got,err:=r.FindOwnerByTenant(ctx,a); require.NoError(t,err)
    require.Equal(t,u.ID,got.ID); require.Equal(t,a,got.TenantID)
    require.Equal(t,entity.UserStatusInactive,got.Status)
}
```

- [ ] Verify RED: método ausente; ao implementar a consulta antes do mapeamento exigir RED 500 em vez de 409.

## Phase 4: Adaptador PostgreSQL

> **Execution:** nível 4 não bloqueante, 1 tarefa, um subagente independente ao ficar disponível, sem barreira.

### Task 6: Buscar owner e distinguir o índice no INSERT

**Depends on:** [5]

**Files:**
- Modify: `internal/infrastructure/database/user_repo.go` — imports, `Create` e antes de `FindByEmail`

**Interfaces:** consome T5; produz `(*UserRepository).FindOwnerByTenant(context.Context,string) (*entity.User,error)` e `Create` com conflito tipado.

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^(TestOwnerRepository|TestMigration00024Owner|TestPlatformUserRepository)$'`

- [ ] Usar `errors` já importado de `pkg/errors`. Inserir:

```go
func (r *UserRepository) FindOwnerByTenant(ctx context.Context, tenantID string) (*entity.User,error) {
    u,err:=r.scanUser(r.db.Pool.QueryRow(ctx,`SELECT id,tenant_id,email,password_hash,name,role,avatar_url,
        status,last_login_at,created_at,updated_at FROM users WHERE tenant_id=$1 AND role='owner' LIMIT 1`,tenantID))
    if err==pgx.ErrNoRows { return nil,errors.New(errors.ErrCodeUserNotFound,"Owner not found") }
    if err!=nil { return nil,errors.Wrap(err,errors.ErrCodeInternal,"failed to find owner") }
    return u,nil
}
```

- [ ] Verify RED de colisão. Importar `stderrors "errors"` e `github.com/jackc/pgx/v5/pgconn` se ainda não presentes; no erro de `tx.Exec` do INSERT, **antes** de eventual tratamento genérico de D, reaproveitar o `PgError` se já extraído:

```go
var pe *pgconn.PgError
if stderrors.As(err,&pe) && pe.Code=="23505" && pe.ConstraintName=="users_one_owner_per_tenant" {
    return errors.New(errors.ErrCodeConflict,"Tenant already has an owner")
}
```

- [ ] Verify GREEN. Manter rollback, lock, checagem e erros de e-mail de D; não converter outras constraints em conflito de owner.

## Phase 5: Publicar o contrato

> **Execution:** nível 5 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 7: Expor consulta na interface após os dois implementadores

**Depends on:** [4, 6]

**Files:**
- Modify: `internal/domain/repository/user.go` — `UserRepository` após `FindByID`

**Interfaces:** consome implementações T4/T6; produz método comum para `UserService`.

**Verify:** `go test -count=1 ./pkg/testutil ./internal/infrastructure/database ./internal/application/service ./internal/api/handlers ./cmd/server`

- [ ] Registrar baseline verde e `rg 'FindOwnerByTenant' internal/domain/repository/user.go` sem resultado. Inserir:

```go
FindOwnerByTenant(ctx context.Context, tenantID string) (*entity.User, error)
```

- [ ] Repetir busca e Verify GREEN, sem quebrar injeção do mock ou repo concreto.

## Phase 6: Contrato de negócio

> **Execution:** nível 6 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 8: Especificar ciclo de vida, quota e login

**Depends on:** [7]

**Files:**
- Create: `internal/application/service/owner_test.go`

**Interfaces:** consome `repository.UserRepository.FindOwnerByTenant` via `NewUserService`; produz `TestOwnerService` em `package service`.

**Verify:** `go test -count=1 -v ./internal/application/service -run '^TestOwnerService$'`

- [ ] Escrever contrato com mocks e auth real, sem seed de permissões artificial:

```go
func TestOwnerService(t *testing.T) {
    ctx:=t.Context()
    users,tenants:=testutil.NewMockUserRepository(),testutil.NewMockTenantRepository()
    s:=NewUserService(users,tenants)
    a,b:=uuid.NewString(),uuid.NewString()
    for _,id:=range []string{a,b} {
        x:=entity.NewTenant("Test",id,entity.PlanFree); x.ID=id
        require.NoError(t,tenants.Create(ctx,x))
    }
    code:=func(err error,want app.ErrorCode) {
        t.Helper(); var e *app.AppError; require.ErrorAs(t,err,&e); require.Equal(t,want,e.Code)
    }
    create:=func(id,email,pass string) (*entity.User,error) {
        return s.CreateOwnerForTenant(ctx,id," Maria ",email,pass)
    }
    _,err:=create(uuid.NewString(),"x@test.org","12345678"); code(err,app.ErrCodeTenantNotFound)
    _,err=create(a,"x@test.org","1234567"); code(err,app.ErrCodeValidation)
    code(s.ResetOwnerPassword(ctx,a,"12345678"),app.ErrCodeUserNotFound)
    _,err=s.SetOwnerStatus(ctx,a,entity.UserStatusActive); code(err,app.ErrCodeUserNotFound)
    u,err:=create(a," Maria@Test.org ","12345678"); require.NoError(t,err)
    require.Equal(t,"maria@test.org",u.Email); require.Equal(t,"Maria",u.Name)
    require.Equal(t,a,u.TenantID); require.Equal(t,entity.UserRoleOwner,u.Role)
    require.Equal(t,entity.UserStatusActive,u.Status)
    n,err:=users.CountByTenant(ctx,a); require.NoError(t,err); require.EqualValues(t,1,n)
    initial:=u.PasswordHash
    require.NoError(t,bcrypt.CompareHashAndPassword([]byte(initial),[]byte("12345678")))
    auth:=NewAuthService(users,&config.JWTConfig{Secret:uuid.NewString(),Issuer:"test",AccessTokenTTL:15,RefreshTokenTTL:168})
    login:=func(pass string,ok bool) {
        t.Helper(); result,err:=auth.Login(ctx,"MARIA@test.org",pass)
        if !ok { code(err,app.ErrCodeInvalidCredentials); return }
        require.NoError(t,err); require.NotEmpty(t,result.AccessToken)
        require.Equal(t,a,result.User.TenantID); require.Equal(t,entity.UserRoleOwner,result.User.Role)
        role:=entity.Role{Permissions:entity.SystemRolePermissions(string(result.User.Role))}
        require.Contains(t,role.Permissions,entity.Permission{Resource:"*",Action:"manage"})
        require.True(t,role.Has("any-resource","delete"))
    }
    login("12345678",true)
    _,err=create(b," MARIA@test.org ","12345678"); code(err,app.ErrCodeConflict)
    code(s.ResetOwnerPassword(ctx,a,"1234567"),app.ErrCodeValidation)
    require.NoError(t,s.ResetOwnerPassword(ctx,a,"abcdefgh"))
    require.NotEqual(t,initial,users.Users[u.ID].PasswordHash)
    login("12345678",false); login("abcdefgh",true)
    _,err=s.SetOwnerStatus(ctx,a,"suspended"); code(err,app.ErrCodeValidation)
    _,err=s.SetOwnerStatus(ctx,a,entity.UserStatusInactive); require.NoError(t,err)
    login("abcdefgh",false)
    _,err=create(a,"new@test.org","12345678"); code(err,app.ErrCodeConflict)
    _,err=s.SetOwnerStatus(ctx,a,entity.UserStatusActive); require.NoError(t,err)
    login("abcdefgh",true)
    for i:=0;i<tenants.Tenants[b].Limits.MaxUsers;i++ {
        id:=uuid.NewString()
        users.Users[id]=&entity.User{ID:id,TenantID:b,Role:entity.UserRoleAgent}
    }
    _,err=create(b,"other@test.org","12345678"); code(err,app.ErrCodeQuotaExceeded)
    users.ReturnError=app.Internal("db")
    _,err=create(b,"other@test.org","12345678"); code(err,app.ErrCodeInternal)
}
```

- [ ] Verify RED: os métodos de plataforma de `UserService` ainda não existem.

## Phase 7: Serviço

> **Execution:** nível 7 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 9: Compartilhar criação e escrever só a coluna solicitada

**Depends on:** [8]

**Files:**
- Modify: `internal/application/service/user.go` — imports, `Create` e métodos de owner

**Interfaces:** consome T7/T8, helper D, `HashPassword(string) (string,error)`; produz os quatro métodos abaixo.

**Verify:** `go test -count=1 -v ./internal/application/service -run 'Owner|UserService|Login'`

- [ ] Confirmar RED. Manter validação de papéis de D no `Create` público, sem bypass. Extrair, sem duplicar, o trecho de D de quota até `return user,nil` para `func (s *UserService) createForTenant(ctx context.Context, tenant *entity.Tenant, input *CreateUserInput) (*entity.User,error)`. No lugar dele em `Create` deixar `return s.createForTenant(ctx,tenant,input)`. Se normalização/helper estavam antes da quota, movê-los também para o trecho comum mantendo a ordem de D. O trecho comum deve usar `tenant.Limits.MaxUsers > 0` quando `Limits != nil`, `CountByTenant`, erro `ErrCodeQuotaExceeded "Maximum number of users reached"`, helper D, `HashPassword`, `entity.NewUser`, UUID e `userRepo.Create` preservando AppErrors inclusive 409. Não passar owner pelo método público.
- [ ] Importar `strings`, `unicode/utf8` se ausentes. Preservar erros tipados do repositório real; o mock atual devolve erro simples para ausência. Implementar:

```go
func (s *UserService) ownerTenant(ctx context.Context,id string) (*entity.Tenant,error) {
    if len(id)!=36 || uuid.Validate(id)!=nil { return nil,errors.New(errors.ErrCodeTenantNotFound,"Tenant not found") }
    tenant,err:=s.tenantRepo.FindByID(ctx,id)
    if err!=nil {
        if errors.IsAppError(err) { return nil,err }
        return nil,errors.New(errors.ErrCodeTenantNotFound,"Tenant not found")
    }
    return tenant,nil
}

func (s *UserService) GetOwnerForTenant(ctx context.Context,id string) (*entity.User,error) {
    tenant,err:=s.ownerTenant(ctx,id)
    if err!=nil { return nil,err }
    return s.userRepo.FindOwnerByTenant(ctx,tenant.ID)
}

func validateOwnerPassword(pass string) error {
    if utf8.RuneCountInString(pass)<8 || len(pass)>72 { return errors.Validation("Invalid password") }
    return nil
}

func (s *UserService) CreateOwnerForTenant(ctx context.Context,id,name,email,pass string) (*entity.User,error) {
    name=strings.TrimSpace(name)
    if name=="" { return nil,errors.Validation("Name is required") }
    if err:=validateOwnerPassword(pass);err!=nil { return nil,err }
    tenant,err:=s.ownerTenant(ctx,id)
    if err!=nil { return nil,err }
    _,err=s.userRepo.FindOwnerByTenant(ctx,tenant.ID)
    if err==nil { return nil,errors.New(errors.ErrCodeConflict,"Tenant already has an owner") }
    if e:=errors.GetAppError(err); e==nil || e.Code!=errors.ErrCodeUserNotFound { return nil,err }
    return s.createForTenant(ctx,tenant,&CreateUserInput{TenantID:tenant.ID,Name:name,Email:email,Password:pass,Role:entity.UserRoleOwner})
}

func (s *UserService) ResetOwnerPassword(ctx context.Context,id,pass string) error {
    if err:=validateOwnerPassword(pass);err!=nil { return err }
    u,err:=s.GetOwnerForTenant(ctx,id)
    if err!=nil { return err }
    hash,err:=HashPassword(pass)
    if err!=nil { return errors.Wrap(err,errors.ErrCodeInternal,"Failed to hash password") }
    return s.userRepo.UpdatePassword(ctx,u.ID,u.TenantID,hash)
}

func (s *UserService) SetOwnerStatus(ctx context.Context,id string,status entity.UserStatus) (*entity.User,error) {
    if status!=entity.UserStatusActive && status!=entity.UserStatusInactive { return nil,errors.Validation("Invalid status") }
    u,err:=s.GetOwnerForTenant(ctx,id)
    if err!=nil { return nil,err }
    if err=s.userRepo.UpdateStatus(ctx,u.ID,u.TenantID,status);err!=nil { return nil,err }
    return s.userRepo.FindOwnerByTenant(ctx,u.TenantID)
}
```

- [ ] O repositório concreto de tenant já tipa tanto ausência como falha interna; manter o fallback de ausência de `Create` para o mock simples sem alterar outro arquivo. O teto de 72 **bytes** evita transformar rejeição de bcrypt em 500; não truncar. Verify GREEN, inclusive criação normal de D e login.

## Phase 8: Contrato HTTP

> **Execution:** nível 8 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 10: Especificar respostas e guardas em Gin

**Depends on:** [9]

**Files:**
- Create: `internal/api/handlers/platform_owner_test.go`

**Interfaces:** consome T9; produz `TestPlatformOwner`, espera `NewPlatformOwnerHandler(*service.UserService).Register(*gin.RouterGroup)`.

**Verify:** `go test -count=1 -v ./internal/api/handlers -run '^TestPlatformOwner$'`

- [ ] Em `package handlers` usar JWT gerado por login com mocks; não simular a decisão de autorização.

```go
func TestPlatformOwner(t *testing.T) {
    ctx:=t.Context()
    users,tenants:=testutil.NewMockUserRepository(),testutil.NewMockTenantRepository()
    a,b:=uuid.NewString(),uuid.NewString()
    for _,id:=range []string{a,b} {
        x:=entity.NewTenant("Tenant",id,entity.PlanFree); x.ID=id
        require.NoError(t,tenants.Create(ctx,x))
    }
    auth:=service.NewAuthService(users,&config.JWTConfig{Secret:uuid.NewString(),Issuer:"test",AccessTokenTTL:15,RefreshTokenTTL:168})
    hash,err:=service.HashPassword("12345678"); require.NoError(t,err)
    token:=func(id,email string,role entity.UserRole) string {
        u:=entity.NewUser(id,email,hash,"User",role); u.ID=uuid.NewString()
        require.NoError(t,users.Create(ctx,u))
        res,err:=auth.Login(ctx,email,"12345678"); require.NoError(t,err); return res.AccessToken
    }
    root:=token("","root@test.org",entity.UserRoleSuperAdmin)
    admin:=token(a,"admin@test.org",entity.UserRoleAdmin)
    r:=gin.New(); mw:=middleware.NewAuthMiddleware(auth,nil)
    g:=r.Group("/api/v1",mw.Authenticate(),mw.RequireRole("super_admin"),middleware.RequirePlatformScope())
    NewPlatformOwnerHandler(service.NewUserService(users,tenants)).Register(g)
    call:=func(tok,method,id,suffix,body string,want int) string {
        t.Helper()
        req:=httptest.NewRequest(method,"/api/v1/admin/tenants/"+id+"/owner"+suffix,strings.NewReader(body))
        req.Header.Set("Content-Type","application/json")
        if tok!="" { req.Header.Set("Authorization","Bearer "+tok) }
        w:=httptest.NewRecorder(); r.ServeHTTP(w,req); require.Equal(t,want,w.Code,method,suffix)
        text:=w.Body.String(); require.NotContains(t,text,`"password"`); require.NotContains(t,text,"password_hash")
        require.NotContains(t,text,"12345678"); require.NotContains(t,text,"$2")
        return text
    }
    body:=fmt.Sprintf(`{"tenant_id":"%s","role":"admin","name":" Maria ","email":" Maria@Test.org ","password":"12345678"}`,a)
    pass:=`{"password":"abcdefgh"}`
    active:=`{"status":"active"}`
    for _,op:=range []struct{method,suffix,body string}{{"GET","",""},{"POST","",body},{"PUT","/password",pass},{"PUT","/status",active}} {
        call("",op.method,b,op.suffix,op.body,401)
        call(admin,op.method,b,op.suffix,op.body,403)
        for _,bad:=range []string{"bad",uuid.NewString()} {
            require.Contains(t,call(root,op.method,bad,op.suffix,op.body,404),"TENANT_NOT_FOUND")
        }
        if op.method!="POST" {
            out:=call(root,op.method,b,op.suffix,op.body,404)
            require.Contains(t,out,"USER_NOT_FOUND"); require.Contains(t,out,"Owner not found")
        }
        if op.method!="GET" { call(root,op.method,b,op.suffix,"{",400) }
    }
    for _,bad:=range []string{strings.Replace(body,"Maria "," ",1),strings.Replace(body,"Maria@Test.org","bad",1),strings.Replace(body,"12345678","1234567",1),`{}`} {
        call(root,"POST",b,"",bad,400)
    }
    for _,email:=range []string{"ADMIN@test.org","ROOT@test.org"} {
        require.Contains(t,call(root,"POST",b,"",strings.Replace(body,"Maria@Test.org",email,1),409),"Email already in use")
    }
    out:=call(root,"POST",b,"",body,201)
    for _,v:=range []string{`"tenant_id":"`+b+`"`,`"role":"owner"`,`"status":"active"`,`"email":"maria@test.org"`} { require.Contains(t,out,v) }
    require.Contains(t,call(root,"GET",b,"","",200),`"role":"owner"`)
    require.Contains(t,call(root,"POST",b,"",body,409),"Tenant already has an owner")
    call(root,"PUT",b,"/password",`{"password":"short"}`,400)
    require.Contains(t,call(root,"PUT",b,"/password",pass,200),"Owner password updated")
    call(root,"PUT",b,"/status",`{"status":"suspended"}`,400)
    for _,status:=range []string{"inactive","active"} {
        field:=`"status":"`+status+`"`
        out=call(root,"PUT",b,"/status",`{`+field+`,"role":"agent"}`,200)
        require.Contains(t,out,field); require.Contains(t,out,`"role":"owner"`)
    }
    tenants.Tenants[a].Limits.MaxUsers=1
    require.Contains(t,call(root,"POST",a,"",strings.Replace(body,"Maria@Test.org","free@test.org",1),402),"QUOTA_EXCEEDED")
}
```

- [ ] Verify RED: construtor ausente.

## Phase 9: Handler

> **Execution:** nível 9 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 11: Implementar DTOs, registro e godoc

**Depends on:** [10]

**Files:**
- Create: `internal/api/handlers/platform_owner.go`

**Interfaces:** consome os quatro métodos T9 e `toUserResponse`; produz `NewPlatformOwnerHandler(s *service.UserService) *PlatformOwnerHandler` e `Register(platform *gin.RouterGroup)`.

**Verify:** `go test -count=1 -v ./internal/api/handlers -run 'PlatformOwner|UserHandler'`

- [ ] Confirmar RED. Em `package handlers` decodificar criação com `encoding/json` antes de `binding.Validator.ValidateStruct` (import `github.com/gin-gonic/gin/binding`) para trim antes do `email`; demais DTOs com `ShouldBindJSON`. Não usar `MustGetTenantID`.

```go
// CreatePlatformOwnerRequest defines the initial owner credentials.
type CreatePlatformOwnerRequest struct {
    Name string `json:"name" binding:"required"`
    Email string `json:"email" binding:"required,email" format:"email"`
    Password string `json:"password" binding:"required,min=8" minLength:"8"`
}
// OwnerPasswordRequest sets a new password without the current one.
type OwnerPasswordRequest struct { Password string `json:"password" binding:"required,min=8" minLength:"8"` }
// OwnerStatusRequest controls tenant owner login.
type OwnerStatusRequest struct { Status entity.UserStatus `json:"status" binding:"required,oneof=active inactive" enums:"active,inactive"` }
// OwnerPasswordResponse confirms the password change.
type OwnerPasswordResponse struct { Message string `json:"message"` }
type PlatformOwnerHandler struct { users *service.UserService }
func NewPlatformOwnerHandler(s *service.UserService) *PlatformOwnerHandler { return &PlatformOwnerHandler{users:s} }
func (h *PlatformOwnerHandler) Register(platform *gin.RouterGroup) {
    g:=platform.Group("/admin/tenants/:id/owner")
    g.GET("",h.Get); g.POST("",h.Create)
    g.PUT("/password",h.ResetPassword); g.PUT("/status",h.SetStatus)
}

// Get godoc
// @Summary Get tenant owner
// @Tags platform
// @Produce json
// @Security BearerAuth
// @Param id path string true "Tenant UUID"
// @Success 200 {object} Response{data=UserResponse}
// @Failure 401,403,404,500 {object} Response
// @Router /admin/tenants/{id}/owner [get]
func (h *PlatformOwnerHandler) Get(c *gin.Context) {
    u,err:=h.users.GetOwnerForTenant(c.Request.Context(),c.Param("id"))
    if err!=nil { RespondError(c,err); return }
    RespondSuccess(c,toUserResponse(u))
}

// Create godoc
// @Summary Create tenant owner
// @Tags platform
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Tenant UUID"
// @Param request body CreatePlatformOwnerRequest true "Initial owner"
// @Success 201 {object} Response{data=UserResponse}
// @Failure 400,401,402,403,404,409,500 {object} Response
// @Router /admin/tenants/{id}/owner [post]
func (h *PlatformOwnerHandler) Create(c *gin.Context) {
    var req CreatePlatformOwnerRequest
    raw,err:=c.GetRawData()
    if err!=nil || json.Unmarshal(raw,&req)!=nil { RespondValidationError(c,"Invalid request body",nil); return }
    req.Name=strings.TrimSpace(req.Name); req.Email=strings.TrimSpace(req.Email)
    if binding.Validator.ValidateStruct(&req)!=nil { RespondValidationError(c,"Invalid request body",nil); return }
    u,err:=h.users.CreateOwnerForTenant(c.Request.Context(),c.Param("id"),req.Name,req.Email,req.Password)
    if err!=nil { RespondError(c,err); return }
    RespondCreated(c,toUserResponse(u))
}

// ResetPassword godoc
// @Summary Reset tenant owner password
// @Tags platform
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Tenant UUID"
// @Param request body OwnerPasswordRequest true "New password"
// @Success 200 {object} Response{data=OwnerPasswordResponse}
// @Failure 400,401,403,404,500 {object} Response
// @Router /admin/tenants/{id}/owner/password [put]
func (h *PlatformOwnerHandler) ResetPassword(c *gin.Context) {
    var req OwnerPasswordRequest
    if c.ShouldBindJSON(&req)!=nil { RespondValidationError(c,"Invalid request body",nil); return }
    if err:=h.users.ResetOwnerPassword(c.Request.Context(),c.Param("id"),req.Password);err!=nil { RespondError(c,err); return }
    RespondSuccess(c,OwnerPasswordResponse{Message:"Owner password updated"})
}

// SetStatus godoc
// @Summary Activate or deactivate tenant owner
// @Tags platform
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Tenant UUID"
// @Param request body OwnerStatusRequest true "Owner status"
// @Success 200 {object} Response{data=UserResponse}
// @Failure 400,401,403,404,500 {object} Response
// @Router /admin/tenants/{id}/owner/status [put]
func (h *PlatformOwnerHandler) SetStatus(c *gin.Context) {
    var req OwnerStatusRequest
    if c.ShouldBindJSON(&req)!=nil { RespondValidationError(c,"Invalid request body",nil); return }
    u,err:=h.users.SetOwnerStatus(c.Request.Context(),c.Param("id"),req.Status)
    if err!=nil { RespondError(c,err); return }
    RespondSuccess(c,toUserResponse(u))
}
```

- [ ] Verify GREEN: quatro contratos, status, erros e ausência de segredos.

## Phase 10: Composição real

> **Execution:** nível 10 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 12: Exercitar tokens e rotas de produção

**Depends on:** [11]

**Files:**
- Modify: `cmd/server/platform_integration_test.go` — `TestPlatformHTTP`

**Interfaces:** consome handler T11, fixtures `groups`, `call`, `login`, `ids`, `users`, `tenantRepo`, `token` de A e guardas de D; requer `registerOwnerRoutes(*gin.RouterGroup,*handlers.PlatformOwnerHandler)` na T13.

**Verify:** `go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'`

- [ ] Só no container isolado da entrada. Após `require.NotNil(t, groups.platform)` inserir:

```go
registerOwnerRoutes(groups.platform,handlers.NewPlatformOwnerHandler(service.NewUserService(users,tenantRepo)))
```

- [ ] Após `adminLogin := login("admin@test.org")` (A já criou owner em `ids[0]`), usar B livre. Não alterar asserts de A:

```go
base:="/admin/tenants/"+ids[1]+"/owner"
ownerA:=login("owner@test.org")
for _,op:=range []struct{method,path string}{{"GET",base},{"POST",base},{"PUT",base+"/password"},{"PUT",base+"/status"}} {
    call(op.method,op.path,"",nil,401)
    for _,jwt:=range []string{adminLogin.AccessToken,ownerA.AccessToken} { call(op.method,op.path,jwt,nil,403) }
}
body:=gin.H{"tenant_id":ids[0],"email":"OWNER@Test.org","name":"B","password":"12345678"}
call("POST",base,token,body,409)
body["email"]="ROOT@test.org"; call("POST",base,token,body,409)
body["email"]="B-owner@test.org"
var created struct { Data handlers.UserResponse `json:"data"` }
require.NoError(t,json.Unmarshal(call("POST",base,token,body,201),&created))
require.Equal(t,ids[1],created.Data.TenantID); require.Equal(t,"owner",created.Data.Role)
require.Equal(t,"active",created.Data.Status); require.NotEmpty(t,created.Data.ID)
body["email"]="other@test.org"; call("POST",base,token,body,409)
call("GET",base,token,nil,200)
ownerLogin:=func(p string,want int) string {
    t.Helper()
    raw:=call("POST","/auth/login","",gin.H{"email":"B-OWNER@test.org","password":p},want)
    if want!=200 { return "" }
    var out struct { Data handlers.LoginResponse `json:"data"` }
    require.NoError(t,json.Unmarshal(raw,&out)); require.Equal(t,created.Data.ID,out.Data.User.ID)
    require.NotEmpty(t,out.Data.AccessToken); return out.Data.AccessToken
}
call("GET","/users",ownerLogin("12345678",200),nil,200)
for _,method:=range []string{"PUT","DELETE"} {
    change:=gin.H{"status":"inactive"}
    call(method,"/users/"+ownerA.User.ID,adminLogin.AccessToken,change,403)
    call(method,"/users/"+created.Data.ID,adminLogin.AccessToken,change,404)
}
before,err:=users.FindByID(ctx,created.Data.ID); require.NoError(t,err)
call("PUT",base+"/password",token,gin.H{"password":"abcdefgh"},200)
after,err:=users.FindByID(ctx,created.Data.ID); require.NoError(t,err)
require.NotEqual(t,before.PasswordHash,after.PasswordHash)
ownerLogin("12345678",401); ownerLogin("abcdefgh",200)
call("PUT",base+"/status",token,gin.H{"status":"inactive"},200)
ownerLogin("abcdefgh",401)
call("PUT",base+"/status",token,gin.H{"status":"active"},200)
ownerLogin("abcdefgh",200)
```

- [ ] Verify RED: `registerOwnerRoutes` ausente. Registrar o baseline sem rodar em banco não isolado.

## Phase 11: Montagem

> **Execution:** nível 11 não bloqueante, 1 tarefa, um subagente independente assim que disponível, sem barreira.

### Task 13: Ligar ao único grupo de plataforma

**Depends on:** [12]

**Files:**
- Modify: `cmd/server/main.go` — imediatamente após `groups := registerAccessGroups(...)` em main e junto a `registerAccessGroups`

**Interfaces:** consome `groups.platform`, `userService`, T11/T12; produz composição para teste e parser swag.

**Verify:** `go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'`

- [ ] Confirmar RED. Definir junto à composição, sem novo middleware ou grupo paralelo:

```go
func registerOwnerRoutes(platform *gin.RouterGroup,h *handlers.PlatformOwnerHandler) {
    h.Register(platform)
}
```

- [ ] Em main adicionar a chamada, não em `groups.protected`:

```go
registerOwnerRoutes(groups.platform,handlers.NewPlatformOwnerHandler(userService))
```

- [ ] Verify GREEN com `TestPlatformHTTP` real. Conferir `rg -n -F 'registerOwnerRoutes(groups.platform' cmd/server/main.go`; exigir uma chamada. Não confundir teste da função com prova da chamada em main.

## Phase 12: Swagger pós-rebase

> **Execution:** nível 12 não bloqueante, 3 tarefas, um subagente independente por tarefa assim que disponível, sem barreira. Cada formato lê o entrypoint final T13 e escreve exclusivamente o próprio artefato; reservar leitura dos gerados durante testes Go.

### Task 14: Documento embutido

**Depends on:** [13]

**Files:**
- Modify: `docs/docs.go`

**Interfaces:** consome `cmd/server/main.go` e godoc de T11; produz registro Go do Swagger.

**Verify:** `go test -count=1 ./docs` e `rg -n '/admin/tenants/\{id\}/owner' docs/docs.go`

- [ ] Registrar busca RED. Executar `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]' --outputTypes go`.
- [ ] Verify GREEN: compila e contém três paths, GET e POST na base e dois PUT. Não editar gerado manualmente.

### Task 15: Documento JSON

**Depends on:** [13]

**Files:**
- Modify: `docs/swagger.json`

**Interfaces:** consome entrypoint T13 e anotações T11; produz `paths` e `definitions` JSON.

**Verify:** `go test -count=1 ./internal/api/handlers -run '^TestPlatformOwner$'` e probe PowerShell abaixo.

- [ ] Rodar probe RED, executar `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]' --outputTypes json`.
- [ ] Verify GREEN incluindo probe das quatro operações:

```powershell
$doc=Get-Content -Raw docs/swagger.json | ConvertFrom-Json
$base='/admin/tenants/{id}/owner'
foreach ($op in @('get::200','post::201','put:/password:200','put:/status:200')) {
  $method,$suffix,$status=$op.Split(':')
  $route=$doc.paths.($base+$suffix).$method
  if (!$route.responses.$status -or !$route.responses.'401' -or !$route.responses.'403' -or !$route.responses.'404' -or !$route.security) { throw $op }
}
if (!$doc.paths.$base.post.responses.'409' -or !$doc.paths.$base.post.responses.'402') { throw 'POST incompleto' }
```

### Task 16: Documento YAML

**Depends on:** [13]

**Files:**
- Modify: `docs/swagger.yaml`

**Interfaces:** consome entrypoint T13 e anotações T11; produz versão YAML.

**Verify:** `go test -count=1 ./internal/api/handlers -run '^TestPlatformOwner$'` e `rg -A 60 '/admin/tenants/\{id\}/owner' docs/swagger.yaml`

- [ ] Confirmar ausência dos paths; executar `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]' --outputTypes yaml`.
- [ ] Verify GREEN: quatro operações, segurança, `CreatePlatformOwnerRequest`, `OwnerPasswordRequest`, `OwnerPasswordResponse`, `OwnerStatusRequest`, `UserResponse`, enum `active|inactive`. Preservar rotas de B já integradas.

## Gate de saída — Task 26 do orquestrador

- [ ] Todas as tarefas de E aprovadas e commitadas, SHAs e evidência vermelho→verde por contrato. No head final executar separadamente, exigir exit 0 em cada comando:

```powershell
go vet ./...
go build ./...
make test
go test ./internal/api/handlers/... ./internal/application/service/... ./internal/infrastructure/database/...
go test -count=1 -v ./pkg/testutil ./internal/application/service ./internal/api/handlers -run 'TestMockOwner|TestOwnerService|TestPlatformOwner'
go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^(TestMigration00024Owner|TestOwnerRepository)$'
go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'
```

- [ ] (a) Registrar 201 `super_admin` → owner do path, senha mínima 8, 409 de e-mail global em outra caixa, login e wildcard existente `*`/`manage` (T8–13).
- [ ] (b) Anexar PostgreSQL real 23→24→23 e erro `23505 users_one_owner_per_tenant` no segundo owner, convertido em 409 mesmo sem pré-check (T1,3,5,6).
- [ ] (c) Registrar reset pelo `super_admin`, hash mudado e login 200→401→200 na desativação/reativação (T8–13).
- [ ] (d) Anexar quatro respostas 403 para usuário de tenant nas rotas de owner (T10–13).
- [ ] (e) Anexar PUT/DELETE `/users` por admin local 403 herdado de D e externo 404 (T12–13).
- [ ] (f) Swagger pós-rebase, incluindo sobreposição B/E. Provar reprodução sem alterar o worktree, com saída temporária exclusiva, e exigir `git status --short` limpo:

```powershell
$out=Join-Path $env:TEMP ("owner-swag-"+[guid]::NewGuid())
try {
  swag init -g cmd/server/main.go -o (Join-Path $out 'docs') --parseInternal --templateDelims '[[,]]'
  if ($LASTEXITCODE -ne 0) { throw 'swag' }
  foreach ($file in 'docs.go','swagger.json','swagger.yaml') {
    git diff --no-index --ignore-cr-at-eol -- "docs/$file" "$out/docs/$file"
    if ($LASTEXITCODE -ne 0) { throw $file }
  }
} finally { if (Test-Path $out) { Remove-Item -Recurse -Force $out } }
git status --short
```

Sem integração real, testes pulados, artefato divergente ou gate vermelho: não avançar para Task 27.
