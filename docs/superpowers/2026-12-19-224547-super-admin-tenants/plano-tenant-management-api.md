# Gestão de tenants — Track B (#13) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir que somente o `super_admin` da plataforma crie, liste, consulte, edite, suspenda e reative tenants, com plano gratuito na criação e no seed.

**Architecture:** Gin monta quatro operações em `groups.platform` da track A. O handler distingue presença de campos de valores nulos; `TenantService` valida o domínio sem reutilizar o update de sessão; o repositório pgx pagina e garante unicidade mesmo em corrida.

**Tech Stack:** Go 1.26.0, Gin, google/uuid, pgx/v5, PostgreSQL 16 com pgvector, testify, httptest e swag v1.16.4.

## Global Constraints

- Fonte: `spec-02-tenant-management-api.md`; `plano-issue-13-orchestrator.md`, Tasks 3, 9, 16 e 17. Worktree `../linktor-13-tenant-api`, branch `feat/issue-13-tenant-management-api`, base inspecionada `4808541` (PR #26).
- Antes de executar: controlador confirma Task 9 `APROVADO` e Task 16 concluída, faz rebase na `main` corrente e reconfere `UserRoleSuperAdmin`, `tenant_id IS NULL`, `registerAccessGroups`, `RequirePlatformScope`, `RequireTenantUser` e os dois chamadores. Se qualquer contrato exigir revisão do plano, atualizar e repetir o gate da Task 9 **antes** de despachar.
- `/api/v1/admin/tenants`: POST e GET; `/:id`: GET e PUT. Sem DELETE, alteração de slug, planos, cobrança, owner, UI ou bloqueios de login/webhook/envio. Sem migration: 00023 é de A, 00024 de E. Não converter dados legados. Não mudar `GET/PUT /tenant`, `GetPlanLimits`, `UpdateTenantInput` ou `TenantService.Update`.
- `internal/infrastructure/database/postgres.go` já define `slug VARCHAR(100) UNIQUE NOT NULL`; `entity.NewTenant` inicializa status, settings, limits e timestamps, **não** ID. `ListParams` fica em `internal/domain/repository/user.go`. `RespondError` reconhece `*pkg/errors.AppError` direto; não encapsular 404/409 em erro genérico.
- Montagem: `authenticated` já aplica autenticação e limiter; `platform` exige papel e escopo sem tenant, `protected` exige usuário de tenant. Não chamar `MustGetTenantID` em B. `tenant_id` do cliente nunca participa da seleção. O único alvo individual é o UUID do path.
- Execução sem barreiras: uma tarefa por arquivo, um `dev-junior` novo por tarefa disponível, dependências aprovadas e commitadas, arquivos livres. Reservar também leituras concorrentes dos pacotes em teste e do gerador; não atribuir RED causado por outro executor à tarefa. Cada implementador roda `gofmt -w` somente no próprio Go manual, registra comando, saída RED/GREEN e entrega sem commit. Só controlador atualiza `code-review-graph update` (build se outra branch), commita o arquivo isolado e solicita revisão conforme `AGENTS.md`. RED explícito é o resultado esperado de uma tarefa de teste, nunca do gate final.
- Nos blocos Go, usar imports pelos identificadores mostrados: módulos locais sob `github.com/msgfy/linktor`, `apperrors` = `pkg/errors`, `require` = `github.com/stretchr/testify/require`; `uuid` = `github.com/google/uuid`; `gin` = `github.com/gin-gonic/gin`. Manter package e imports existentes usados. Rodar comandos desde a raiz em PowerShell.

---

## Mapa de arquivos e decisões

| Responsabilidade | Arquivos escritos (um por tarefa) |
|---|---|
| Persistência e seed | `internal/infrastructure/database/admin_tenant_integration_test.go`, `seed.go`, `tenant_repo.go` nesse diretório |
| Contrato e doubles | `pkg/testutil/tenant_list_test.go`, `pkg/testutil/mock_user_repo.go`, `pkg/testutil/mock_repos.go`, `internal/domain/repository/tenant.go` |
| Domínio de aplicação | `internal/application/service/tenant_test.go`, `internal/application/service/tenant.go` |
| HTTP e composição | `internal/api/handlers/admin_tenant_test.go`, `internal/api/handlers/admin_tenant.go`, `cmd/server/platform_integration_test.go`, `cmd/server/main.go` |
| Documentação gerada | `docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml` |

**Exceção explícita ao mapa:** `pkg/testutil/mock_user_repo.go:219-240` contém as buscas de `MockTenantRepository`, hoje com `fmt.Errorf` na ausência. Corrigir apenas essas ausências para `TENANT_NOT_FOUND`; não mascarar indisponibilidade como slug livre nem usar comparação textual no serviço. `List` fica em `mock_repos.go`, mesmo package. A busca por `FindBySlug` encontrou apenas esse mock e o repositório real. Implementar ambos antes de ampliar a interface evita quebrar todos os consumidores intermediários.

## Ambiente dos testes de integração

Cada executor das Tasks 1, 3, 4, 12 e 13 usa **seu próprio** PostgreSQL descartável. `platformDB(t,23)` cria um banco por teste; `TestPlatformHTTP` apaga o schema `public` e exige o nome abaixo. Nunca apontar para banco compartilhado. Em shell isolado, executar antes do teste:

```powershell
$env:LINKTOR_DATABASE_HOST='127.0.0.1'
$env:LINKTOR_DATABASE_DATABASE='linktor_track_a_test'
$env:LINKTOR_DATABASE_USER='linktor'
$env:LINKTOR_DATABASE_PASSWORD=[guid]::NewGuid().ToString('N')
$pg=docker run --rm -d -p 127.0.0.1::5432 -e "POSTGRES_DB=$env:LINKTOR_DATABASE_DATABASE" -e "POSTGRES_USER=$env:LINKTOR_DATABASE_USER" -e "POSTGRES_PASSWORD=$env:LINKTOR_DATABASE_PASSWORD" pgvector/pgvector:pg16
if ($LASTEXITCODE -ne 0 -or !$pg) { throw 'Postgres descartável indisponível' }
$env:LINKTOR_DATABASE_PORT=((docker port $pg 5432/tcp) -split ':')[-1]
if ($env:LINKTOR_DATABASE_PORT -notmatch '^\d+$') { throw 'Porta não isolada' }
docker exec $pg pg_isready -h 127.0.0.1 -U linktor -d linktor_track_a_test
```

Prosseguir apenas quando `pg_isready` retornar 0 e `docker port $pg 5432/tcp` confirmar o endpoint exclusivo; repetir a sonda durante a inicialização. Encerrar com `docker stop $pg` em `finally`. Falta de Postgres não é RED nem PASS: registrar impedimento e colher as evidências em executor habilitado antes do gate.

## Phase 1: Contratos observáveis

> **Execution:** nível 1, sem barreira; 2 tarefas, um subagente independente por tarefa assim que disponível.

### Task 1: Fixar seed, busca, ordenação, unicidade e atualização no PostgreSQL

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/database/admin_tenant_integration_test.go`

**Verify:** `go test -tags integration ./internal/infrastructure/database -run '^TestAdminTenant(DB|Seed)$' -count=1 -v` — RED em `professional`, ausência de List e conflito interno.

**Commit (controller only):** somente esse teste; implementador não commita.

**Interfaces:** Consome `platformDB(t,23)`, `Seed`, `NewTenantRepository`; produz `TestAdminTenantSeed` e `TestAdminTenantDB`. Asserção de interface local mantém o teste do seed compilável antes de List.

- [ ] Adicionar os dois testes com banco vazio e sem credenciais de plataforma:

```go
//go:build integration

package database

func TestAdminTenantSeed(t *testing.T) {
    db := platformDB(t,23)
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD","")
    t.Setenv("SEED_ADMIN_PASSWORD",uuid.NewString())
    require.NoError(t,db.Seed(t.Context()))
    x,err:=NewTenantRepository(db).FindBySlug(t.Context(),"demo")
    require.NoError(t,err)
    require.Equal(t,entity.PlanFree,x.Plan)
    require.Equal(t,entity.GetPlanLimits(entity.PlanFree),x.Limits)
}

func TestAdminTenantDB(t *testing.T) {
    ctx,r:=t.Context(),NewTenantRepository(platformDB(t,23))
    const a="00000000-0000-4000-8000-000000000001"
    const b="00000000-0000-4000-8000-000000000002"
    const c="00000000-0000-4000-8000-000000000003"
    for _,v:=range []struct{id,name,slug string; sec int64; status entity.TenantStatus}{
        {b,"Beta","needle-b",1,"active"},{a,`Needle%_\`,"alpha",1,"active"},{c,"Needle","gamma",2,"suspended"},
    } {
        x:=entity.NewTenant(v.name,v.slug,entity.PlanFree)
        x.ID,x.CreatedAt,x.Status=v.id,time.Unix(v.sec,0),v.status
        x.Settings["k"]="v"
        require.NoError(t,r.Create(ctx,x))
    }
    t.Run("conflict",func(t *testing.T){
        x:=entity.NewTenant("Dup","alpha",entity.PlanFree)
        x.ID=uuid.NewString()
        err:=r.Create(ctx,x)
        var app *apperrors.AppError
        require.ErrorAs(t,err,&app)
        require.Equal(t,apperrors.ErrCodeConflict,app.Code)
    })
    t.Run("list",func(t *testing.T){
        l,ok:=any(r).(interface{List(context.Context,*repository.ListParams,entity.TenantStatus,string)([]*entity.Tenant,int64,error)})
        require.True(t,ok,"List ausente")
        for _,v:=range []struct{status entity.TenantStatus; q string; page,size,total int; ids []string}{
            {"","",1,2,3,[]string{c,a}},{"","",2,2,3,[]string{b}},
            {"active","NeEdLe",1,20,2,[]string{a,b}},{"suspended","needle",1,20,1,[]string{c}},
            {"","%",1,20,1,[]string{a}},{"","_",1,20,1,[]string{a}},{"",`\`,1,20,1,[]string{a}},
            {"cancelled","",1,20,0,[]string{}},{"","",4,1,3,[]string{}},
        } {
            xs,n,err:=l.List(ctx,&repository.ListParams{Page:v.page,PageSize:v.size},v.status,v.q)
            require.NoError(t,err)
            require.NotNil(t,xs)
            require.EqualValues(t,v.total,n)
            ids:=[]string{}
            for _,x:=range xs { ids=append(ids,x.ID) }
            require.Equal(t,v.ids,ids,v.q)
        }
    })
    x,err:=r.FindByID(ctx,a)
    require.NoError(t,err)
    original:=*x
    for _,status:=range []entity.TenantStatus{"suspended","active"} {
        x.Status=status
        require.NoError(t,r.Update(ctx,x))
        got,err:=r.FindByID(ctx,a)
        require.NoError(t,err)
        original.Status,original.UpdatedAt=status,got.UpdatedAt
        require.Equal(t,original,*got)
    }
}
```

- [ ] Executar **Verify** e registrar falhas independentes; o `Update` existente deve preservar os campos.

### Task 2: Contrato do mock compartilhado

**Depends on:** []

**Files:**
- Create: `pkg/testutil/tenant_list_test.go`

**Verify:** `go test ./pkg/testutil -run '^TestTenantMock' -count=1 -v` — RED nas ausências sem código e na falta de List.

**Commit (controller only):** somente o teste, sem commit pelo implementador.

**Interfaces:** Consome `NewMockTenantRepository() *MockTenantRepository`; produz testes separados para as Tasks 5 e 6.

- [ ] Escrever em `package testutil`:

```go
func TestTenantMockMissing(t *testing.T) {
    r:=NewMockTenantRepository()
    for _,find:=range []func(context.Context,string)(*entity.Tenant,error){r.FindBySlug,r.FindByID} {
        _,err:=find(t.Context(),"missing")
        var app *apperrors.AppError
        require.ErrorAs(t,err,&app)
        require.Equal(t,apperrors.ErrCodeTenantNotFound,app.Code)
    }
}
func TestTenantMockList(t *testing.T) {
    r:=NewMockTenantRepository()
    l,ok:=any(r).(interface{List(context.Context,*repository.ListParams,entity.TenantStatus,string)([]*entity.Tenant,int64,error)})
    require.True(t,ok,"List ausente")
    for _,x:=range []*entity.Tenant{
        {ID:"b",Slug:"foo-b",Status:"active"},{ID:"a",Name:"Foo",Status:"active"},
        {ID:"c",Slug:"foo-c",Status:"suspended"},{ID:"d",Name:"other",Status:"active"},
    } { r.Tenants[x.ID]=x }
    p:=&repository.ListParams{Page:2,PageSize:1}
    xs,n,err:=l.List(t.Context(),p,"active","FOO")
    require.NoError(t,err)
    require.EqualValues(t,2,n)
    require.Equal(t,[]*entity.Tenant{r.Tenants["b"]},xs)
    r.ReturnError=apperrors.Internal("offline")
    _,_,err=l.List(t.Context(),p,"","")
    require.ErrorIs(t,err,r.ReturnError)
}
```

- [ ] Rodar **Verify** e registrar os dois motivos, sem acrescentar métodos nesta tarefa.

## Phase 2: Adaptadores

> **Execution:** nível 2, sem barreira; 4 tarefas, um subagente independente por tarefa liberada, reservando leituras dos pacotes durante verificações.

### Task 3: Criar demo gratuito

**Depends on:** [1]

**Files:**
- Modify: `internal/infrastructure/database/seed.go:177`

**Verify:** `go test -tags integration ./internal/infrastructure/database -run '^TestAdminTenantSeed$' -count=1 -v` — PASS com limites de free.

**Commit (controller only):** apenas `seed.go`; implementador não commita.

**Interfaces:** Consome `TestAdminTenantSeed`; mantém `(*PostgresDB).Seed(context.Context) error`.

- [ ] Confirmar RED em `PlanProfessional`.
- [ ] Substituir apenas a construção do demo, mantendo atribuição do ID, bootstrap de plataforma e early returns:

```go
tenant := entity.NewTenant("Demo Company", "demo", entity.PlanFree)
```

- [ ] Repetir **Verify** até GREEN; não atualizar registros existentes.

### Task 4: Listar com pgx e tratar colisão atômica de slug

**Depends on:** [1]

**Files:**
- Modify: `internal/infrastructure/database/tenant_repo.go:3-100`

**Verify:** `go test -tags integration ./internal/infrastructure/database -run '^TestAdminTenantDB$' -count=1 -v` — PASS em `conflict`, `list` e round-trip dos dois estados.

**Commit (controller only):** apenas o repositório concreto; implementador não commita.

**Interfaces:** Consome `TestAdminTenantDB`, `scanTenant(pgx.Row)`; produz `(*TenantRepository).List(context.Context,*repository.ListParams,entity.TenantStatus,string)([]*entity.Tenant,int64,error)` e `Create` com 409.

- [ ] Confirmar os RED da Task 1. No INSERT existente, após `VALUES (...)` acrescentar:

```sql
ON CONFLICT (slug) DO NOTHING
```

- [ ] Trocar `_, err = r.db.Pool.Exec` por `result, err := r.db.Pool.Exec`, sem alterar argumentos. Após o `if err != nil` atual, antes do retorno de sucesso:

```go
if result.RowsAffected()==0 { return errors.Conflict("Tenant slug already exists") }
```

Isso trata somente a unicidade de slug, inclusive quando outra criação ganhou após `FindBySlug`. Outras falhas permanecem internas.

- [ ] Importar `strings` e `repository`; compartilhar WHERE e parâmetros de contagem e página. Usar escape padrão de LIKE no PostgreSQL; `strings.NewReplacer` não reprocessa a saída.

```go
func (r *TenantRepository) List(ctx context.Context,p *repository.ListParams,status entity.TenantStatus,q string)([]*entity.Tenant,int64,error){
    const where=` FROM tenants WHERE ($1::text='' OR status=$1)
        AND (name ILIKE $2 OR slug ILIKE $2)`
    pattern:="%"+strings.NewReplacer(`\`,`\\`,`%`,`\%`,`_`,`\_`).Replace(q)+"%"
    var total int64
    if err:=r.db.Pool.QueryRow(ctx,"SELECT count(*)"+where,string(status),pattern).Scan(&total);err!=nil{
        return nil,0,errors.Wrap(err,errors.ErrCodeInternal,"failed to count tenants")
    }
    rows,err:=r.db.Pool.Query(ctx,`SELECT id,name,slug,plan,status,settings,limits,created_at,updated_at`+where+
        ` ORDER BY created_at DESC,id ASC LIMIT $3 OFFSET $4`,string(status),pattern,p.Limit(),p.Offset())
    if err!=nil{return nil,0,errors.Wrap(err,errors.ErrCodeInternal,"failed to list tenants")}
    defer rows.Close()
    out:=make([]*entity.Tenant,0)
    for rows.Next(){
        x,err:=r.scanTenant(rows)
        if err!=nil{return nil,0,errors.Wrap(err,errors.ErrCodeInternal,"failed to scan tenant")}
        out=append(out,x)
    }
    if err:=rows.Err();err!=nil{return nil,0,errors.Wrap(err,errors.ErrCodeInternal,"failed to read tenants")}
    return out,total,nil
}
```

- [ ] Repetir **Verify**. Não expor `Delete`, nem mudar `Update` de sessão.

### Task 5: Distinguir buscas ausentes de falhas no mock real

**Depends on:** [2]

**Files:**
- Modify: `pkg/testutil/mock_user_repo.go:219-240`

**Verify:** `go test ./pkg/testutil -run '^TestTenantMockMissing$' -count=1 -v` — PASS nos dois caminhos.

**Commit (controller only):** apenas o arquivo da exceção declarada; implementador não commita.

**Interfaces:** Consome `TestTenantMockMissing`; `FindByID` e `FindBySlug` continuam retornando `(*entity.Tenant,error)`.

- [ ] Confirmar RED por `fmt.Errorf`; manter `ReturnError` prioritário.
- [ ] Nos dois retornos de ausência de **tenant** usar o import `errors` já existente:

```go
return nil,errors.New(errors.ErrCodeTenantNotFound,"tenant not found")
```

- [ ] Rodar **Verify**; não mudar nenhum método de usuário.

### Task 6: Implementar List determinístico no mock

**Depends on:** [2]

**Files:**
- Modify: `pkg/testutil/mock_repos.go:1-15` (método após imports)

**Verify:** `go test ./pkg/testutil -run '^TestTenantMockList$' -count=1 -v` — PASS, página 2 contém `b`, total 2.

**Commit (controller only):** apenas o arquivo do método; implementador não commita.

**Interfaces:** Consome `TestTenantMockList`; produz o método `List` da Task 7 sobre `*MockTenantRepository`.

- [ ] Confirmar RED `List ausente`.
- [ ] Usar os imports já presentes:

```go
func (m *MockTenantRepository) List(ctx context.Context,p *repository.ListParams,status entity.TenantStatus,q string)([]*entity.Tenant,int64,error){
    if m.ReturnError!=nil{return nil,0,m.ReturnError}
    xs:=[]*entity.Tenant{}
    q=strings.ToLower(q)
    for _,x:=range m.Tenants {
        if status!="" && x.Status!=status {continue}
        if strings.Contains(strings.ToLower(x.Name),q)||strings.Contains(strings.ToLower(x.Slug),q){xs=append(xs,x)}
    }
    sort.Slice(xs,func(i,j int)bool{
        if xs[i].CreatedAt.Equal(xs[j].CreatedAt){return xs[i].ID<xs[j].ID}
        return xs[i].CreatedAt.After(xs[j].CreatedAt)
    })
    start:=min(p.Offset(),len(xs))
    return xs[start:min(start+p.Limit(),len(xs))],int64(len(xs)),nil
}
```

- [ ] Repetir **Verify**.

## Phase 3: Contrato comum

> **Execution:** nível 3, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 7: Publicar List na interface de domínio

**Depends on:** [4, 6]

**Files:**
- Modify: `internal/domain/repository/tenant.go:17-20`

**Verify:** `go test ./pkg/testutil ./internal/application/service ./internal/api/handlers ./internal/infrastructure/database ./cmd/server -run 'TestTenantMockList|TestTenantService_GetByID|TestNewTenantRepository' -count=1` — PASS sem implementador incompatível.

**Commit (controller only):** somente a interface; implementador não commita.

**Interfaces:** Consome métodos concretos das Tasks 4 e 6; expõe `repository.TenantRepository.List`.

- [ ] `go doc ./internal/domain/repository.TenantRepository` deve mostrar a ausência do método; registrar baseline verde dos adaptadores.
- [ ] Adicionar depois de `FindBySlug`, sem remover `Delete` interno:

```go
List(ctx context.Context, params *ListParams, status entity.TenantStatus, q string) ([]*entity.Tenant, int64, error)
```

- [ ] Repetir `go doc` para conferir assinatura e rodar **Verify**.

## Phase 4: Regras da plataforma em RED

> **Execution:** nível 4, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 8: Testar criação, conflito, preservação e falhas de infraestrutura

**Depends on:** [5, 7]

**Files:**
- Modify: `internal/application/service/tenant_test.go:1-20` (imports e novos testes)

**Verify:** `go test ./internal/application/service -run '^TestTenantPlatform' -count=1 -v` — RED nos novos métodos e DTO.

**Commit (controller only):** somente os testes; implementador não commita.

**Interfaces:** Consome `setupTenantService`, mock com erro tipado e `repository.TenantRepository.List`; produz testes da API `Create`, `List`, `GetPlatform`, `UpdatePlatform` especificada abaixo.

- [ ] Adicionar ao package `service`:

```go
type tenantRaceRepo struct{repository.TenantRepository}
func (tenantRaceRepo) Create(context.Context,*entity.Tenant)error{return apperrors.Conflict("duplicate")}

func TestTenantPlatform(t *testing.T){
    s,r,_:=setupTenantService()
    ctx:=t.Context()
    x,err:=s.Create(ctx," Acme ","acme",nil)
    require.NoError(t,err)
    require.NoError(t,uuid.Validate(x.ID))
    require.Equal(t,"Acme",x.Name)
    require.Equal(t,entity.PlanFree,x.Plan)
    require.Equal(t,entity.TenantStatusActive,x.Status)
    require.Equal(t,entity.GetPlanLimits(entity.PlanFree),x.Limits)
    require.Equal(t,map[string]string{},x.Settings)
    require.Equal(t,x,r.Tenants[x.ID])
    _,err=s.Create(ctx,"Dup","acme",nil)
    require.Equal(t,apperrors.ErrCodeConflict,apperrors.GetAppError(err).Code)
    race:=NewTenantService(tenantRaceRepo{r},nil,nil,nil)
    _,err=race.Create(ctx,"Race","race",nil)
    require.Equal(t,apperrors.ErrCodeConflict,apperrors.GetAppError(err).Code)
    xs,n,err:=s.List(ctx,repository.NewListParams(),"active","  ACME ")
    require.NoError(t,err)
    require.EqualValues(t,1,n)
    require.Equal(t,[]*entity.Tenant{x},xs)
    x.Plan=entity.PlanProfessional
    x.Limits=&entity.TenantLimits{MaxUsers:73}
    x.Settings=map[string]string{"old":"stay"}
    x.UpdatedAt=time.Unix(1,0)
    for _,st:=range []entity.TenantStatus{"suspended","active","cancelled"}{
        got,err:=s.UpdatePlatform(ctx,x.ID,PlatformTenantInput{Status:&st})
        require.NoError(t,err)
        require.Equal(t,st,got.Status)
        require.Equal(t,"acme",got.Slug)
        require.Equal(t,entity.PlanProfessional,got.Plan)
        require.Equal(t,&entity.TenantLimits{MaxUsers:73},got.Limits)
        require.Equal(t,map[string]string{"old":"stay"},got.Settings)
        require.True(t,got.UpdatedAt.After(time.Unix(1,0)))
    }
    r.ReturnError=apperrors.Internal("offline")
    _,err=s.Create(ctx,"Busy","busy",nil)
    require.ErrorIs(t,err,r.ReturnError)
    _,err=s.GetPlatform(ctx,x.ID)
    require.ErrorIs(t,err,r.ReturnError)
    _,err=s.UpdatePlatform(ctx,x.ID,PlatformTenantInput{})
    require.ErrorIs(t,err,r.ReturnError)
    _,_,err=s.List(ctx,repository.NewListParams(),"","")
    require.ErrorIs(t,err,r.ReturnError)
}

func TestTenantPlatformValidation(t *testing.T){
    s,r,_:=setupTenantService()
    for _,v:=range [][2]string{{" ","ok"},{strings.Repeat("é",256),"ok"},{"X",""},{"X","UP"},{"X","-a"},{"X","a-"},{"X","a--b"},{"X","a_b"},{"X"," a "},{"X",strings.Repeat("a",101)}} {
        _,err:=s.Create(t.Context(),v[0],v[1],nil)
        require.True(t,apperrors.IsValidation(err),v)
    }
    require.Empty(t,r.Tenants)
    _,err:=s.Create(t.Context(),strings.Repeat("é",255),strings.Repeat("a",100),nil)
    require.NoError(t,err)
}
```

- [ ] Executar **Verify** e guardar o RED de compilação; repetir após a Task 9 para evidenciar cada asserção.

## Phase 5: Regras da plataforma em GREEN

> **Execution:** nível 5, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 9: Separar operação de plataforma do update da sessão

**Depends on:** [8]

**Files:**
- Modify: `internal/application/service/tenant.go:3-59` (imports e bloco antes de `Update`)

**Verify:** `go test ./internal/application/service -run '^TestTenant(Platform|Service)' -count=1 -v` — PASS inclusive testes antigos.

**Commit (controller only):** somente o serviço; implementador não commita.

**Interfaces:** Consome `TestTenantPlatform*`, `TenantRepository`; produz as assinaturas abaixo. `GetByID` legado converte todo erro em 404 e aceita IDs de testes não UUID; manter intacto e separar a busca de plataforma.

- [ ] Confirmar RED da Task 8. Adicionar `regexp`, `strings`, `unicode/utf8` e `uuid`; manter `errors` do projeto.
- [ ] Implementar domínio e criação:

```go
type PlatformTenantInput struct{
    Name *string
    Status *entity.TenantStatus
    Settings map[string]string
}
var tenantSlugPattern=regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
func validTenantName(name string)bool{return name!="" && utf8.RuneCountInString(name)<=255}
func validTenantStatus(st entity.TenantStatus)bool{
    return st==entity.TenantStatusActive||st==entity.TenantStatusSuspended||st==entity.TenantStatusCancelled
}
func (s *TenantService) Create(ctx context.Context,name,slug string,settings map[string]string)(*entity.Tenant,error){
    name=strings.TrimSpace(name)
    if !validTenantName(name)||len(slug)>100||!tenantSlugPattern.MatchString(slug){
        return nil,errors.Validation("Invalid tenant name or slug")
    }
    _,err:=s.tenantRepo.FindBySlug(ctx,slug)
    if err==nil{return nil,errors.Conflict("Tenant slug already exists")}
    if app:=errors.GetAppError(err);app==nil||app.Code!=errors.ErrCodeTenantNotFound{return nil,err}
    x:=entity.NewTenant(name,slug,entity.PlanFree)
    x.ID=uuid.NewString()
    if settings!=nil{x.Settings=settings}
    if err:=s.tenantRepo.Create(ctx,x);err!=nil{return nil,err}
    return x,nil
}
```

- [ ] Implementar listagem e leitura (UUID canônico com hífens); PUT valida antes de persistir, substitui settings e não recalcula limites:

```go
func (s *TenantService) List(ctx context.Context,p *repository.ListParams,status entity.TenantStatus,q string)([]*entity.Tenant,int64,error){
    if status!=""&&!validTenantStatus(status){return nil,0,errors.Validation("Invalid tenant status")}
    return s.tenantRepo.List(ctx,p,status,strings.TrimSpace(q))
}
func (s *TenantService) GetPlatform(ctx context.Context,id string)(*entity.Tenant,error){
    if len(id)!=36||uuid.Validate(id)!=nil{return nil,errors.New(errors.ErrCodeTenantNotFound,"Tenant not found")}
    return s.tenantRepo.FindByID(ctx,id)
}
func (s *TenantService) UpdatePlatform(ctx context.Context,id string,in PlatformTenantInput)(*entity.Tenant,error){
    x,err:=s.GetPlatform(ctx,id)
    if err!=nil{return nil,err}
    next:=*x
    if in.Name!=nil{
        next.Name=strings.TrimSpace(*in.Name)
        if !validTenantName(next.Name){return nil,errors.Validation("Invalid tenant name")}
    }
    if in.Status!=nil{
        if !validTenantStatus(*in.Status){return nil,errors.Validation("Invalid tenant status")}
        next.Status=*in.Status
    }
    if in.Settings!=nil{next.Settings=in.Settings}
    next.UpdatedAt=time.Now()
    if err:=s.tenantRepo.Update(ctx,&next);err!=nil{return nil,err}
    return &next,nil
}
```

- [ ] Rodar **Verify**. Assegurar que `Create` propaga o segundo 409, sem comparar mensagens.

## Phase 6: Contrato HTTP

> **Execution:** nível 6, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 10: Cobrir as quatro operações, isolamento e erros em memória

**Depends on:** [9]

**Files:**
- Create: `internal/api/handlers/admin_tenant_test.go`

**Verify:** `go test ./internal/api/handlers -run '^TestAdminTenantHTTP$' -count=1 -v` — RED `undefined: NewAdminTenantHandler`.

**Commit (controller only):** somente o teste; implementador não commita.

**Interfaces:** Consome `service.NewTenantService`, `MockTenantRepository`, guards reais; exige `NewAdminTenantHandler(*service.TenantService)` e `Create/List/Get/Update(*gin.Context)`.

- [ ] Em `package handlers`, construir fixture com papel e escopo injetados somente no teste. Login real fica na Task 12. Os 403 vêm de `middleware.RequireRole`/`RequirePlatformScope`, que gravam JSON plano `{"code":"FORBIDDEN",...}` sem o envelope `Response`; por isso o helper valida 403 pelo corpo (padrão de `platform_integration_test.go:131-133`) e só 400/404/409 pelo envelope.

```go
func TestAdminTenantHTTP(t *testing.T){
    repo:=testutil.NewMockTenantRepository()
    h:=NewAdminTenantHandler(service.NewTenantService(repo,nil,nil,nil))
    r:=gin.New()
    role,tenant:="super_admin",""
    auth:=middleware.NewAuthMiddleware(nil,nil)
    g:=r.Group("/admin/tenants",func(c *gin.Context){
        c.Set(middleware.UserRoleKey,role)
        c.Set(middleware.TenantIDKey,tenant)
    },auth.RequireRole(string(entity.UserRoleSuperAdmin)),middleware.RequirePlatformScope())
    g.POST("",h.Create)
    g.GET("",h.List)
    g.GET("/:id",h.Get)
    g.PUT("/:id",h.Update)
    call:=func(method,path,body string,want int)[]byte{
        t.Helper()
        w:=httptest.NewRecorder()
        req:=httptest.NewRequest(method,"/admin/tenants"+path,strings.NewReader(body))
        req.Header.Set("Content-Type","application/json")
        r.ServeHTTP(w,req)
        require.Equal(t,want,w.Code,"%s %s %s: %s",method,path,body,w.Body.String())
        if code:=map[int]string{400:"VALIDATION_ERROR",404:"TENANT_NOT_FOUND",409:"CONFLICT"}[want];code!=""{
            var out Response
            require.NoError(t,json.Unmarshal(w.Body.Bytes(),&out))
            require.NotNil(t,out.Error)
            require.Equal(t,code,out.Error.Code)
        }
        if want==403{require.Contains(t,w.Body.String(),`"code":"FORBIDDEN"`)}
        return w.Body.Bytes()
    }
    decode:=func(b []byte)entity.Tenant{
        var out struct{Data entity.Tenant}
        require.NoError(t,json.Unmarshal(b,&out))
        return out.Data
    }
    for _,v:=range []string{"null",`""`,`"free"`,`"professional"`}{
        call("POST","",`{"name":"A","slug":"a","plan":`+v+`}`,400)
    }
    for _,body:=range []string{`null`,`{`,`{} {}`,`{}`,`{"name":"A","slug":"A"}`,`{"name":" ","slug":"a"}`,`{"name":"A","slug":"a","settings":{"x":null}}`,`{"name":"A","slug":"a","settings":null}`}{
        call("POST","",body,400)
    }
    require.Empty(t,repo.Tenants)
    const body=`{"name":" Alpha ","slug":"needle","settings":{"old":"1"},"tenant_id":"ignored"}`
    a:=decode(call("POST","",body,201))
    require.NoError(t,uuid.Validate(a.ID))
    require.Equal(t,"Alpha",a.Name)
    require.Equal(t,entity.PlanFree,a.Plan)
    require.Equal(t,entity.TenantStatusActive,a.Status)
    require.Equal(t,entity.GetPlanLimits(entity.PlanFree),a.Limits)
    require.Equal(t,map[string]string{"old":"1"},a.Settings)
    call("POST","",body,409)
    b:=decode(call("POST","",`{"name":"Beta","slug":"beta"}`,201))
    require.Equal(t,map[string]string{},b.Settings)
    path:="/"+a.ID
    require.Equal(t,a,decode(call("GET",path+"?tenant_id="+b.ID,"",200)))
    for _,id:=range []string{"bad",uuid.NewString()}{
        call("GET","/"+id,"",404)
        call("PUT","/"+id,`{}`,404)
    }
    for _,bad:=range []string{`{`,`null`,`{"slug":"needle"}`,`{"slug":null}`,`{"plan":null}`,`{"plan":"free"}`,`{"limits":{}}`,`{"limits":null}`,`{"status":"bad"}`,`{"status":null}`,`{"name":null}`,`{"name":" "}`,`{"settings":[]}`,`{"settings":null}`,`{"settings":{"a":1}}`,`{"settings":{"a":null}}`}{
        call("PUT",path,bad,400)
    }
    require.Equal(t,a,decode(call("GET",path,"",200)))
    got:=decode(call("PUT",path+"?tenant_id="+b.ID,`{"tenant_id":"`+b.ID+`","status":"suspended"}`,200))
    a.UpdatedAt,a.Status=got.UpdatedAt,entity.TenantStatusSuspended
    require.Equal(t,a,got)
    require.Equal(t,b,decode(call("GET","/"+b.ID,"",200)))
    call("GET","?status=unknown","",400)
    for _,v:=range []struct{query string;page,size,total int;ids []string}{
        {"?status=suspended&q=%20NEEDLE%20",1,20,1,[]string{a.ID}},
        {"?page=0&page_size=101&q=alpha",1,20,1,[]string{a.ID}},
        {"?page=x&page_size=0&status=active",1,20,1,[]string{b.ID}},
        {"?page=2&page_size=1&status=suspended",2,1,1,[]string{}},
        {"?status=cancelled",1,20,0,[]string{}},
        {"?q=absent",1,20,0,[]string{}},
    }{
        var out struct{Data []entity.Tenant;Meta MetaResponse}
        require.NoError(t,json.Unmarshal(call("GET",v.query,"",200),&out))
        require.NotNil(t,out.Data)
        ids:=[]string{}
        for _,x:=range out.Data{ids=append(ids,x.ID)}
        require.Equal(t,v.ids,ids)
        pages:=(v.total+v.size-1)/v.size
        require.Equal(t,MetaResponse{Page:v.page,PageSize:v.size,TotalItems:int64(v.total),TotalPages:pages,HasPrev:v.page>1,HasNext:v.page<pages},out.Meta)
    }
    got=decode(call("PUT",path,`{"name":" New ","settings":{"new":"2"}}`,200))
    require.Equal(t,"New",got.Name)
    require.Equal(t,entity.TenantStatusSuspended,got.Status)
    require.Equal(t,map[string]string{"new":"2"},got.Settings)
    got=decode(call("PUT",path,`{"status":"active","settings":{}}`,200))
    require.Equal(t,map[string]string{},got.Settings)
    require.Equal(t,entity.TenantStatusActive,got.Status)
    require.Equal(t,got,decode(call("GET",path,"",200)))
    for _,role=range []string{"admin","owner","agent","super_admin"}{
        tenant=a.ID
        call("POST","",body,403)
        call("GET","","",403)
        call("GET",path,"",403)
        call("PUT",path,`{}`,403)
    }
}
```

- [ ] Executar **Verify**. Não usar `time.Sleep`, ordem de mapas ou ordem de dois `time.Now()` para decidir qual tenant aparece.

## Phase 7: Adaptador Gin

> **Execution:** nível 7, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 11: Implementar handler e godoc dos quatro endpoints

**Depends on:** [10]

**Files:**
- Create: `internal/api/handlers/admin_tenant.go`

**Verify:** `go test ./internal/api/handlers -run '^Test(AdminTenantHTTP|TenantHandler_)' -count=1 -v` — GREEN em plataforma e sessão.

**Commit (controller only):** somente o handler; implementador não commita.

**Interfaces:** Consome `TestAdminTenantHTTP` e serviço da Task 9; produz `NewAdminTenantHandler(*service.TenantService) *AdminTenantHandler`, quatro `gin.HandlerFunc` por método e DTOs Swagger.

- [ ] Reproduzir RED. Em `package handlers`, decodificar um único objeto JSON. Usar `json.RawMessage` para detectar presença mesmo com `null`; `map[string]*string` detecta valores null que `map[string]string` converteria silenciosamente em `""`. Não usar `DisallowUnknownFields`: `tenant_id` é ignorado. Os DTOs tipados abaixo descrevem os corpos públicos no Swagger.

```go
type AdminTenantHandler struct{ svc *service.TenantService }
func NewAdminTenantHandler(s *service.TenantService)*AdminTenantHandler{return &AdminTenantHandler{svc:s}}
type CreateAdminTenantRequest struct{
    Name string `json:"name" binding:"required" maxLength:"255"`
    Slug string `json:"slug" binding:"required" maxLength:"100"`
    Settings map[string]string `json:"settings,omitempty"`
}
type UpdateAdminTenantRequest struct{
    Name *string `json:"name,omitempty" maxLength:"255"`
    Status *entity.TenantStatus `json:"status,omitempty" enums:"active,suspended,cancelled"`
    Settings map[string]string `json:"settings,omitempty"`
}
func adminTenantBody(c *gin.Context,create bool)(service.PlatformTenantInput,string,bool){
    var in service.PlatformTenantInput
    var fields map[string]json.RawMessage
    bad:=func()(service.PlatformTenantInput,string,bool){
        RespondValidationError(c,"Invalid tenant request",nil)
        return service.PlatformTenantInput{},"",false
    }
    dec:=json.NewDecoder(c.Request.Body)
    if dec.Decode(&fields)!=nil||fields==nil||dec.Decode(new(json.RawMessage))!=io.EOF{return bad()}
    if fields["plan"]!=nil||(!create&&(fields["slug"]!=nil||fields["limits"]!=nil)){return bad()}
    if raw:=fields["name"];create||raw!=nil{
        if json.Unmarshal(raw,&in.Name)!=nil||in.Name==nil{return bad()}
    }
    var slug string
    if create{
        if json.Unmarshal(fields["slug"],&slug)!=nil{return bad()}
    }else if raw:=fields["status"];raw!=nil{
        if json.Unmarshal(raw,&in.Status)!=nil||in.Status==nil{return bad()}
    }
    if raw:=fields["settings"];raw!=nil{
        var settings map[string]*string
        if json.Unmarshal(raw,&settings)!=nil||settings==nil{return bad()}
        in.Settings=make(map[string]string,len(settings))
        for k,v:=range settings{if v==nil{return bad()};in.Settings[k]=*v}
    }
    return in,slug,true
}
```

- [ ] Implementar as quatro operações. `page_size>100` volta a 20, não 100; proteger multiplicação do offset. Anotações adjacentes às funções, sem `/api/v1` no `@Router`.

```go
// Create godoc
// @Summary Create a free active tenant
// @Description Platform super_admin only. Lowercase slug with single hyphens; plan is forbidden.
// @Tags admin-tenants
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param request body CreateAdminTenantRequest true "Tenant"
// @Success 201 {object} Response{data=entity.Tenant}
// @Failure 400,401,403,409,500 {object} Response
// @Router /admin/tenants [post]
func(h *AdminTenantHandler)Create(c *gin.Context){
    in,slug,ok:=adminTenantBody(c,true)
    if !ok{return}
    x,err:=h.svc.Create(c.Request.Context(),*in.Name,slug,in.Settings)
    if err!=nil{RespondError(c,err);return}
    RespondCreated(c,x)
}

// List godoc
// @Summary List tenants for platform super_admin
// @Tags admin-tenants
// @Security BearerAuth
// @Produce json
// @Param page query int false "Page" minimum(1) default(1)
// @Param page_size query int false "Page size" minimum(1) maximum(100) default(20)
// @Param status query string false "Status" Enums(active,suspended,cancelled)
// @Param q query string false "Literal case-insensitive name or slug"
// @Success 200 {object} Response{data=[]entity.Tenant,meta=MetaResponse}
// @Failure 400,401,403,500 {object} Response
// @Router /admin/tenants [get]
func(h *AdminTenantHandler)List(c *gin.Context){
    p:=repository.NewListParams()
    if n,err:=strconv.Atoi(c.Query("page_size"));err==nil&&n>=1&&n<=100{p.PageSize=n}
    if n,err:=strconv.Atoi(c.Query("page"));err==nil&&n>=1&&n-1<=math.MaxInt/p.PageSize{p.Page=n}
    xs,total,err:=h.svc.List(c.Request.Context(),p,entity.TenantStatus(c.Query("status")),c.Query("q"))
    if err!=nil{RespondError(c,err);return}
    if xs==nil{xs=[]*entity.Tenant{}}
    pages:=(int(total)+p.PageSize-1)/p.PageSize
    RespondWithMeta(c,xs,&MetaResponse{Page:p.Page,PageSize:p.PageSize,TotalItems:total,TotalPages:pages,HasNext:p.Page<pages,HasPrev:p.Page>1})
}

// Get godoc
// @Summary Get a tenant for platform super_admin
// @Tags admin-tenants
// @Security BearerAuth
// @Produce json
// @Param id path string true "Tenant UUID"
// @Success 200 {object} Response{data=entity.Tenant}
// @Failure 401,403,404,500 {object} Response
// @Router /admin/tenants/{id} [get]
func(h *AdminTenantHandler)Get(c *gin.Context){
    x,err:=h.svc.GetPlatform(c.Request.Context(),c.Param("id"))
    if err!=nil{RespondError(c,err);return}
    RespondSuccess(c,x)
}

// Update godoc
// @Summary Update, suspend or reactivate a tenant as platform super_admin
// @Description Omitted fields stay unchanged. Settings replace the entire map. Slug, plan and limits are forbidden.
// @Tags admin-tenants
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Tenant UUID"
// @Param request body UpdateAdminTenantRequest true "Partial update"
// @Success 200 {object} Response{data=entity.Tenant}
// @Failure 400,401,403,404,500 {object} Response
// @Router /admin/tenants/{id} [put]
func(h *AdminTenantHandler)Update(c *gin.Context){
    in,_,ok:=adminTenantBody(c,false)
    if !ok{return}
    x,err:=h.svc.UpdatePlatform(c.Request.Context(),c.Param("id"),in)
    if err!=nil{RespondError(c,err);return}
    RespondSuccess(c,x)
}
```

- [ ] Rodar **Verify**. Não adicionar guards paralelos nem alterar `response.go`.

## Phase 8: Composição real em RED

> **Execution:** nível 8, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 12: Exercitar montagem de produção, autenticação e isolamento

**Depends on:** [11]

**Files:**
- Modify: `cmd/server/platform_integration_test.go:105-305`

**Verify:** `go test -tags integration ./cmd/server -run '^TestPlatformHTTP$' -count=1 -v` — RED pela nova dependência ainda ausente em `registerAccessGroups`; após Task 13, PASS com chamadas reais.

**Commit (controller only):** somente a fixture de integração; implementador não commita.

**Interfaces:** Consome `handlers.NewAdminTenantHandler(tenantService)` e `TestPlatformHTTP` de A. Exige sexto parâmetro de `registerAccessGroups` para que teste e produção usem a mesma montagem, sem nova tabela de rotas de teste.

- [ ] Trocar apenas a chamada da fixture:

```go
groups := registerAccessGroups(api,authMw,nil,profile,obs,handlers.NewAdminTenantHandler(tenantService))
```

- [ ] No laço existente `for _, role := range ...`, logo após a chamada a `/admin/platform-probe`, exercitar inclusive owner, admin, agent, supervisor, API key e papel de plataforma indevidamente escopado:

```go
for _,op:=range [][2]string{{"POST",""},{"GET",""},{"GET","/"+ids[0]},{"PUT","/"+ids[0]}}{
    call(op[0],"/admin/tenants"+op[1],credential,gin.H{},403)
}
```

- [ ] Anexar o bloco abaixo **após a linha 292**, antes do `}` que fecha `TestPlatformHTTP` (linha 293): depois das contagens globais de observabilidade (devem continuar vendo exatamente dois tenants) e da troca de senha, obter tokens novos. Os usuários do loop usam a senha antiga; reaproveitar `adminLogin.AccessToken` ainda válido. Manter o teste existente de 403 em `/tenant` e `/users`.

```go
rootToken:=login("root@test.org").AccessToken
const base="/admin/tenants"
for _,op:=range [][2]string{{"POST",""},{"GET",""},{"GET","/"+ids[0]},{"PUT","/"+ids[0]}}{
    call(op[0],base+op[1],"",gin.H{},401)
}
for _,route:=range r.Routes(){
    if strings.HasPrefix(route.Path,"/api/v1"+base){require.NotEqual(t,"DELETE",route.Method)}
}
foreign:=entity.NewUser(ids[1],"foreign@test.org",string(hash),"Foreign",entity.UserRoleAgent)
foreign.ID=uuid.NewString()
require.NoError(t,users.Create(ctx,foreign))
call("GET","/users/"+foreign.ID,adminLogin.AccessToken,nil,404)
call("PUT","/tenant",adminLogin.AccessToken,gin.H{"status":"suspended","plan":"enterprise","tenant_id":ids[1]},200)
own,err:=tenantRepo.FindByID(ctx,ids[0])
require.NoError(t,err)
require.Equal(t,entity.TenantStatusActive,own.Status)
require.Equal(t,entity.PlanFree,own.Plan)
other,err:=tenantRepo.FindByID(ctx,ids[1])
require.NoError(t,err)
one:=func(method,path string,body any,want int)entity.Tenant{
    var out struct{Data entity.Tenant}
    require.NoError(t,json.Unmarshal(call(method,path,rootToken,body,want),&out))
    return out.Data
}
deltaPayload:=gin.H{"name":"Delta","slug":"track-b","settings":gin.H{"key":"value"}}
created:=one("POST",base,deltaPayload,201)
require.Equal(t,entity.PlanFree,created.Plan)
require.Equal(t,entity.GetPlanLimits(entity.PlanFree),created.Limits)
require.Equal(t,entity.TenantStatusActive,created.Status)
call("POST",base,rootToken,deltaPayload,409)
path:=base+"/"+created.ID
edited:=one("PUT",path,gin.H{"name":"Edited Delta"},200)
require.Equal(t,"Edited Delta",edited.Name)
before:=one("GET",path,nil,200)
for _,st:=range []entity.TenantStatus{"suspended","active"}{
    got:=one("PUT",path+"?tenant_id="+ids[1],gin.H{"status":st,"tenant_id":ids[1]},200)
    require.Equal(t,st,got.Status)
    saved:=one("GET",path,nil,200)
    before.Status,before.UpdatedAt=st,saved.UpdatedAt
    require.Equal(t,before,saved)
    for _,q:=range []string{"DELTA","TRACK-B"}{
        var out struct{Data []entity.Tenant;Meta handlers.MetaResponse}
        require.NoError(t,json.Unmarshal(call("GET",base+"?page=1&page_size=1&status="+string(st)+"&q="+q,rootToken,nil,200),&out))
        require.Equal(t,[]entity.Tenant{saved},out.Data)
        require.EqualValues(t,1,out.Meta.TotalItems)
        require.Equal(t,1,out.Meta.PageSize)
    }
}
again,err:=tenantRepo.FindByID(ctx,ids[1])
require.NoError(t,err)
require.Equal(t,other,again)
```

- [ ] Rodar **Verify**; guardar o erro de aridade, não adicionar montagem manual. Verificar que o nome `before` fica local, que `deltaPayload` não colide com `payload` da linha 258 e que os access tokens não são registrados.

## Phase 9: Montagem única

> **Execution:** nível 9, sem barreira; 1 tarefa, um subagente independente assim que disponível.

### Task 13: Registrar apenas os quatro métodos no grupo platform

**Depends on:** [12]

**Files:**
- Modify: `cmd/server/main.go:1315-1319,1454-1468`

**Verify:** `go test -tags integration ./cmd/server -run '^TestPlatformHTTP$' -count=1 -v` e `go test ./cmd/server -count=1` — PASS, incluindo 401/403/404, CRUD sem DELETE e 200 após reativar.

**Commit (controller only):** apenas `main.go`; implementador não commita.

**Interfaces:** Consome a chamada da Task 12; `registerAccessGroups(api *gin.RouterGroup, auth *middleware.AuthMiddleware, limiter *middleware.RateLimiter, profile *handlers.AuthHandler, obs *handlers.ObservabilityHandler, admin *handlers.AdminTenantHandler) accessGroups`.

- [ ] Confirmar RED e procurar `git grep -n 'registerAccessGroups(' -- cmd/server`. Passar sexto argumento na chamada principal, reutilizando `tenantService` da linha 710:

```go
groups := registerAccessGroups(api,authMiddleware,rateLimiter,authHandler,observabilityHandler,handlers.NewAdminTenantHandler(tenantService))
```

- [ ] Acrescentar `admin *handlers.AdminTenantHandler` à assinatura conforme **Interfaces**. Antes da montagem de observabilidade e **após** `platform := authenticated.Group("", auth.RequireRole(string(entity.UserRoleSuperAdmin)), middleware.RequirePlatformScope())`:

```go
tenants := platform.Group("/admin/tenants")
tenants.POST("",admin.Create)
tenants.GET("",admin.List)
tenants.GET("/:id",admin.Get)
tenants.PUT("/:id",admin.Update)
```

- [ ] Rodar **Verify**; não alterar `groups.protected`, observabilidade nem `registerTenantRoutes`.

## Phase 10: Swagger pós-rebase

> **Execution:** nível 10, sem barreira; 3 tarefas, um subagente independente por tarefa disponível. Cada uma consome o entrypoint da Task 13 e as anotações da 11. Gerar em diretórios externos distintos, reservando leituras se houver outra escrita Go.

**Procedimento comum obrigatório das Tasks 14–16** (PowerShell, cada executor define `$file` conforme sua tarefa): usar `swag --version` v1.16.4 e o comando de `VERIFICACAO_FINAL.md`. Não gerar diretamente em `docs` (gravaria três arquivos). Validar a saída e copiar somente o alvo. Se houver drift de base, comparar em diretório externo com geração a partir de `git archive` da base pós-rebase, separar drift preexistente do delta B e interromper se houver mudança funcional alheia a B. Em rebase subsequente, regenerar, não resolver B/E escolhendo uma versão manual.

```powershell
$out=Join-Path $env:TEMP ("opencode\tenant-b-"+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $out -Force | Out-Null
try {
  swag init -g cmd/server/main.go -o $out --parseInternal --templateDelims '[[,]]'
  if ($LASTEXITCODE) { throw 'swag falhou' }
  $spec=Get-Content "$out/swagger.json" -Raw -Encoding UTF8 | ConvertFrom-Json
  $collection=$spec.paths.'/admin/tenants'
  $item=$spec.paths.'/admin/tenants/{id}'
  if (!$collection.post.responses.'201' -or !$collection.post.responses.'409' -or !$collection.get.responses.'200' -or !$item.get.responses.'200' -or !$item.put.responses.'200' -or $collection.delete -or $item.delete) { throw 'Rotas divergentes' }
  foreach ($op in @($collection.get,$collection.post,$item.get,$item.put)) {
    if (!$op.responses.'401' -or !$op.responses.'403' -or $op.tags -notcontains 'admin-tenants' -or $op.security[0].PSObject.Properties.Name -notcontains 'BearerAuth') { throw 'Contrato de segurança' }
  }
  foreach ($p in @('page','page_size','status','q')) { if ($collection.get.parameters.name -notcontains $p) { throw $p } }
  foreach ($s in @('handlers.CreateAdminTenantRequest','handlers.UpdateAdminTenantRequest','entity.Tenant')) { if (!$spec.definitions.$s) { throw $s } }
  $src=Join-Path $out $file
  $dst=Join-Path 'docs' $file
  if (!(Select-String -SimpleMatch '/admin/tenants/{id}' -Path $src -Quiet)) { throw 'Path ausente' }
  Copy-Item $src $dst
  if ((Get-FileHash $src).Hash -ne (Get-FileHash $dst).Hash) { throw 'Cópia divergente' }
  git diff --stat -- $dst
} finally { Remove-Item -Recurse -Force $out }
```

### Task 14: Regenerar documento Go

**Depends on:** [13]

**Files:**
- Modify: `docs/docs.go` (gerado integralmente)

**Verify:** `go test ./docs -count=1` — compila; procedimento comum valida hash, DTOs e quatro operações.

**Commit (controller only):** somente `docs/docs.go`; implementador não commita.

**Interfaces:** Consome `cmd/server/main.go` e godoc; produz template Go com delimitadores `[[,]]`.

- [ ] `Select-String -SimpleMatch '/admin/tenants' docs/docs.go` — baseline sem as quatro operações.
- [ ] Definir `$file='docs.go'` e executar o bloco PowerShell da Phase 10.
- [ ] Rodar **Verify** e revisar `git diff -- docs/docs.go`.

### Task 15: Regenerar documento JSON

**Depends on:** [13]

**Files:**
- Modify: `docs/swagger.json` (gerado integralmente)

**Verify:** `go test ./internal/api/handlers -run '^TestAdminTenantHTTP$' -count=1` — PASS; procedimento comum valida semântica JSON e hash.

**Commit (controller only):** somente `docs/swagger.json`; implementador não commita.

**Interfaces:** Consome entrypoint e godoc; produz paths e definitions Swagger 2.0 em JSON.

- [ ] `Select-String -SimpleMatch '/admin/tenants' docs/swagger.json` — baseline sem as quatro operações.
- [ ] Definir `$file='swagger.json'` e executar o bloco PowerShell da Phase 10.
- [ ] Rodar **Verify** e revisar `git diff -- docs/swagger.json`.

### Task 16: Regenerar documento YAML

**Depends on:** [13]

**Files:**
- Modify: `docs/swagger.yaml` (gerado integralmente)

**Verify:** `go test ./internal/api/handlers -run '^TestAdminTenantHTTP$' -count=1` — PASS; hash igual ao YAML emitido na geração validada e dois paths presentes.

**Commit (controller only):** somente `docs/swagger.yaml`; implementador não commita.

**Interfaces:** Consome entrypoint e godoc; produz a versão YAML das mesmas operações.

- [ ] `Select-String -SimpleMatch '/admin/tenants' docs/swagger.yaml` — baseline sem as quatro operações.
- [ ] Definir `$file='swagger.yaml'` e executar o bloco PowerShell da Phase 10.
- [ ] Rodar **Verify**, `Select-String -SimpleMatch '/admin/tenants' docs/swagger.yaml` e conferir `git diff -- docs/swagger.yaml`.

## RASTREABILIDADE — spec 02

| Critério de aceite | Tarefas | Evidência determinística |
|---|---|---|
| 1. Super admin cria, lista com paginação/status/nome/slug, consulta, edita, inativa e reativa | 1–2, 4–13 | `TestAdminTenantDB/list` (ILIKE, escapes, total, empate e página vazia), `TestTenantMock*`, `TestTenantPlatform*`, `TestAdminTenantHTTP` e `TestPlatformHTTP` com login real; 201/200, 400, 404 e 409 por pré-checagem e INSERT concorrente simulado por colisão |
| 2. API e seed nascem free | 1, 3, 8–13 | `TestAdminTenantSeed` lê demo persistido; `TestTenantPlatform`, `TestAdminTenantHTTP` e `TestPlatformHTTP` verificam plano e limites; `plan` presente inclusive null rejeitado |
| 3. Suspender preserva dados; reativar volta explicitamente a active | 1, 4, 8–13 | `TestAdminTenantDB`, `TestTenantPlatform` com plano legado e limites personalizados, PUT seguido de GET em `TestPlatformHTTP`, settings substituídos/limpos no unitário, B intacto, nenhuma rota DELETE |
| 4. Usuário de tenant recebe 403 | 10–13 | `TestAdminTenantHTTP` e `TestPlatformHTTP`: quatro rotas × admin/owner/agent, papel com tenant indevido, 401 sem credencial, 403 de plataforma em `/tenant` e `/users`, 404 de A lendo usuário de B |
| 5. Swagger atualizado, vet/build/testes verdes | 11, 13–16 e gate | quatro operações com BearerAuth, schemas, parâmetros e respostas nos três gerados pós-rebase; comandos abaixo com exit 0 |

## Gate de saída — Task 17 do orquestrador (controlador, sem arquivo adicional)

- [ ] Todas as tarefas do plano B aprovadas e commitadas; anexar evidência vermelho→verde e saídas dos três comandos, todos verdes:

```powershell
go vet ./...
go build ./...
go test ./internal/api/handlers/... ./internal/application/service/... ./internal/infrastructure/database/...
```

- [ ] Anexar logs das verificações das tarefas (inclusive `-tags integration`, não executadas pela suíte padrão), com evidência específica:
  - (a) `super_admin` cria, lista (paginação, filtro de status, busca por nome/slug), consulta, edita e inativa/reativa tenants;
  - (b) todo tenant criado pela API ou pelo seed nasce com `plan = 'free'`;
  - (c) inativação grava `status = suspended` preservando dados e reativação retorna explicitamente o tenant a `status = active`;
  - (d) usuário de tenant recebe 403 em `/admin/tenants`;
  - (e) swagger regenerado após o rebase (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`, sobreposição B/E) e atualizado.

Somente então seguir para a revisão do diff da Task 18 do orquestrador.
