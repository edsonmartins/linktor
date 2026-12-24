# Bloqueio de tenant inativo — Track C Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Impedir autenticação, ingestão e envio de mensagens de tenants não ativos e restaurar o fluxo ao reativar, sem mudar dados históricos.

**Architecture:** Consultar `TenantRepository.FindByID` sem cache nos pontos de decisão, reutilizando `Tenant.IsActive()` e separando ausência de falha transitória. Executar o guard antes do dedup, com pré-processamento autenticado específico do Teams compartilhado. Proteger também o consumo da fila, independentemente da origem.

**Tech Stack:** Go 1.26.0, Gin, `pkg/errors`, testify, `pkg/testutil`, JWT v5, NATS, Redis v9, PostgreSQL. Sem novas dependências.

## Global Constraints

- Fonte: [spec 03](spec-03-tenant-inactive-enforcement.md), R1–R4; [orquestrador](plano-issue-13-orchestrator.md), Tasks 4, 10, 16, 20. Branch `feat/issue-13-tenant-inactive-enforcement`, base inspecionada `4808541` com A. Antes da execução: controlador confirma 10 APROVADO e 16 mergeada, rebaseia na `main` corrente, reconfere chamadas, grupos e ordem Gin; qualquer ajuste exige nova aprovação da 10.
- **Decisão explícita do solicitante:** login **e refresh válidos** de tenant inativo → **403 `FORBIDDEN` `"Tenant is inactive"`**. Substitui somente o 401 de inatividade de R1/Erros/Testes da spec; refresh inválido continua 401 `TOKEN_INVALID`, cookies limpos em ambos os erros. A Task 20(a) exige bloquear os dois sem fixar código.
- **Conflito de escopo a resolver antes do despacho:** o mapa cita só `message.go`, mas `SendDirect` está em `internal/application/service/message_direct.go:94–236`. Antes de `Send` há reserva, possível retorno idempotente, criação de contato/conversa e outbox. A Task 17 é a única exceção proposta (três linhas nesse método); requer autorização explícita do responsável pelo mapa e aprovação da Task 10. Não executar fora do mapa sem autorização. Somente um guard HTTP ou em `Send` não cumpre R3 para chamadas diretas ao serviço.
- Apenas `active` passa; `suspended`, `cancelled`, ausente e outros estados não passam. Falha inesperada de banco → 500 genérico sem dados internos ou erro para retry no worker. `errors.IsNotFound` sobre erros de domínio reais; mocks de ausência devem usar `ReturnError = apperrors.New(apperrors.ErrCodeTenantNotFound, "missing")` ou `ErrCodeChannelNotFound`, pois mapas vazios retornam `fmt.Errorf`.
- Não criar migrations, gestão API/UI, revogação de JWT, cache, limpeza de histórico, alteração de leitura, teste de conexão ou sincronização de templates. Manter `RequireTenantUser`, `RequireRole("super_admin")`, `RequirePlatformScope`, `/me` e o grupo platform de A. Nunca confiar em ID do corpo para autorizar.
- **Protocolo por tarefa:** um arquivo; executar `Verify` antes e depois da mudança, `gofmt -w` só nele, anexar comando, nome de teste, falha prevista ou PASS e `git diff --check`; sem commit pelo implementador. Só o controlador atualiza o índice conforme AGENTS.md e commita esse arquivo antes da revisão. RED de contrato novo pode ser compilação apenas pelo símbolo/assinatura indicado; confirmar também falha comportamental com a assinatura instalada antes da guarda. `no tests to run`, skip, falha ambiental e erros alheios não contam.
- Reservar leitura de todo pacote que `go test` recompila enquanto rodar, inclusive dependências; não misturar mudanças concorrentes em verificação. Nos REDs de migração de construtor, registrar também diagnósticos conhecidos das outras fixtures do mesmo pacote; usar `go test -gcflags=all=-e` se o compilador truncar. Um pacote volta a compilar quando todas as chamadas desse pacote migrarem. Não tornar dependência de serviço opcional para contornar testes.

---

## Mapa de arquivos e interfaces

| Produção | Responsabilidade | Testes |
|---|---|---|
| `internal/application/service/auth.go` | `TenantAccess{Repo repository.TenantRepository}` com `IsTenantActive(context.Context,string) (bool,error)` e `Require(context.Context,string) error`; `NewAuthService(userRepo repository.UserRepository, config *config.JWTConfig, tenants repository.TenantRepository) *AuthService` | `auth_test.go` em service, handlers, middleware; `cmd/server/platform_integration_test.go` |
| `internal/application/service/message.go` | `NewMessageService` recebe sexto argumento `tenants repository.TenantRepository`; `Send` usa tenant da conversa | `message_test.go` em service e handlers, `message_sandbox_test.go` |
| `internal/application/service/message_direct.go` (condicional acima) | barreira antes de qualquer reserva | `internal/api/handlers/message_direct_test.go` |
| `internal/outbound/worker.go` | checker estrutural opcional, log e confirmação da falha | `tenant_worker_test.go` |
| `internal/api/middleware/active_tenant.go` | validar canal, resposta webhook comum e guarda de grupo | `active_tenant_test.go` |
| `internal/api/handlers/webhook.go` | separar pré-validação de entrega Teams | `cmd/server/tenant_webhooks_test.go` |
| `cmd/server/main.go` | dependências, registro real do grupo webhooks e rota de envio a grupo | `cmd/server/tenant_webhooks_test.go`, `platform_integration_test.go` |

Mocks existentes: `pkg/testutil/mock_user_repo.go`, `mock_repos.go`, `mock_producer.go`, `mock_whatomate.go`; nenhum precisa mudar. Nos blocos Go, manter imports existentes e importar identificadores usados: `apperrors` = `github.com/msgfy/linktor/pkg/errors`, `redisv9` = `github.com/redis/go-redis/v9`, `jwt` = `github.com/golang-jwt/jwt/v5`, `require` = `github.com/stretchr/testify/require`; pacotes internos seguem os caminhos do mapa e dos arquivos vizinhos.

## Rastreabilidade

| Critério da spec 03 | Tarefas | Verificação exigida |
|---|---|---|
| 1. Inativo bloqueia login/refresh | 1, 5, 8, 9, 10, 18 | `TestTenantAuth`, `TestInactiveCookies`, `TestAuthenticate_*` — 403 após credenciais; 401 antes, sem tokens |
| 1. Todos os webhooks, inclusive duplicatas | 3, 4, 12, 16, 18 | `TestTenantWebhookChain`, `TestActiveTenant` — router real, Redis, JWT e ausência de efeitos |
| 1. API, chave, grupo e fila | 2, 6, 7, 11, 13–15, 17, 18 | `TestTenantSend`, `TestDirectTenant`, `TestActiveTenant/group`, `TestTenantWorker` — zero escrita/publicação de entrada; falha terminal na fila |
| 1. Dados intactos | 1–4, 11, 14, 18 e prova E | snapshots independentes antes/depois, incluindo histórico de logs |
| 2. Reativação | 1–3, 5, 6, 8, 11, 14–18 | repetir no mesmo serviço/router/worker; evento recusado volta como `fresh` |
| 3. `super_admin` não afetado | 1, 5, 9, 10, 18 | `TestTenantAuth`, `TestPlatformScopes`, `TestPlatformHTTP` |
| 4. Testes e gates | 1–18 | RED→GREEN por tarefa, integrações explícitas e quatro comandos finais |

## Phase 1: Contratos independentes

> **Execution:** nível 1 não bloqueante; 4 tarefas, um subagente independente por tarefa assim que disponível, sem barreira de fase.

### Task 1: Autenticação e fixture de tenants

**Depends on:** []

**Files:**
- Modify: `internal/application/service/auth_test.go:18–397`

**Verify:** `go test ./internal/application/service -run 'TestTenantAuth|TestAuthService' -count=1 -v` — RED: terceiro argumento ainda ausente.

- [ ] Acrescentar `activeTenants("tenant-1")` como último argumento às quatro chamadas, inclusive após o literal de config de `svc2`. Adicionar:

```go
func activeTenants(ids ...string) *testutil.MockTenantRepository {
    r := testutil.NewMockTenantRepository()
    for _, id := range ids { r.Tenants[id] = &entity.Tenant{ID:id, Status:entity.TenantStatusActive} }
    return r
}

func TestTenantAuth(t *testing.T) {
    ctx := t.Context()
    users := testutil.NewMockUserRepository()
    u := createTestUser(t,"tenant-1","a@test.org","password123")
    users.Users[u.ID] = u
    tenants := activeTenants(u.TenantID)
    svc := NewAuthService(users,&config.JWTConfig{Secret:"test-secret",Issuer:"track-c",AccessTokenTTL:15,RefreshTokenTTL:24},tenants)
    login := func() (*LoginResult,error) { return svc.Login(ctx,u.Email,"password123") }
    first,err := login(); require.NoError(t,err)
    before := *u
    for _,status := range []entity.TenantStatus{"suspended","cancelled"} {
        tenants.Tenants[u.TenantID].Status = status
        got,e := login(); require.Nil(t,got); require.Error(t,e)
        require.Equal(t,errors.ErrCodeForbidden,errors.GetAppError(e).Code)
        require.Equal(t,403,errors.GetAppError(e).StatusCode)
        require.Equal(t,"Tenant is inactive",errors.GetAppError(e).Message)
        tok,e := svc.RefreshToken(ctx,first.RefreshToken); require.Nil(t,tok); require.Error(t,e)
        require.Equal(t,403,errors.GetAppError(e).StatusCode)
        require.Equal(t,errors.ErrCodeForbidden,errors.GetAppError(e).Code)
        require.Equal(t,before,*users.Users[u.ID])
        _,e = svc.ValidateAccessToken(first.AccessToken); require.NoError(t,e)
    }
    tenants.ReturnError = errors.Internal("db")
    _,err = svc.Login(ctx,u.Email,"wrong"); require.Equal(t,errors.ErrCodeInvalidCredentials,errors.GetAppError(err).Code)
    _,err = svc.RefreshToken(ctx,"bad"); require.Equal(t,errors.ErrCodeTokenInvalid,errors.GetAppError(err).Code)
    _,err = login(); require.Equal(t,500,errors.GetAppError(err).StatusCode)
    tenants.ReturnError = errors.New(errors.ErrCodeTenantNotFound,"missing")
    _,err = login(); require.Equal(t,403,errors.GetAppError(err).StatusCode)
    _,err = svc.RefreshToken(ctx,first.RefreshToken); require.Equal(t,403,errors.GetAppError(err).StatusCode)
    tenants.ReturnError = nil
    tenants.Tenants[u.TenantID].Status = "active"
    _,err = svc.RefreshToken(ctx,first.RefreshToken); require.NoError(t,err)
    _,err = login(); require.NoError(t,err)
    tenants.ReturnError = errors.Internal("must not consult")
    root := createTestUser(t,"","root@test.org","password123")
    root.ID,root.Role = "root",entity.UserRoleSuperAdmin
    users.Users[root.ID] = root
    result,err := svc.Login(ctx,root.Email,"password123"); require.NoError(t,err)
    _,err = svc.RefreshToken(ctx,result.RefreshToken); require.NoError(t,err)
}
```

- [ ] Rodar Verify; registrar RED e disponibilizar `activeTenants(ids ...string) *testutil.MockTenantRepository`.

### Task 2: Contrato da fila

**Depends on:** []

**Files:**
- Create: `internal/outbound/tenant_worker_test.go`

**Verify:** `go test ./internal/outbound -run '^TestTenantWorker$' -count=1 -v` — RED `SetTenantChecker undefined`.

- [ ] Em `package outbound`, reutilizar `workerForTest`, `attachmentRaw`, `flakyStatusPublisher`, `captureLogger`, `countingSender`; importar `context`, `errors`, `testing`, `entity`, `testutil`, `require`.

```go
type tenantProbe struct { active bool; err error }
func (p *tenantProbe) IsTenantActive(_ context.Context,id string)(bool,error){
    if id!="tenant-1" { return false,errors.New("wrong tenant") }
    return p.active,p.err
}
func TestTenantWorker(t *testing.T) {
    ctx := t.Context()
    pub,sender,logs := &flakyStatusPublisher{},&countingSender{},&captureLogger{}
    campaigns := testutil.NewMockCampaignRepository()
    campaigns.Recipients["r"] = &entity.CampaignRecipient{}
    w := workerForTest(t,"whatsapp",sender,pub,campaigns)
    w.SetChannelLogger(logs)
    raw := attachmentRaw("whatsapp")
    probe := &tenantProbe{err:errors.New("db")}
    w.SetTenantChecker(probe)
    require.ErrorIs(t,w.handle(ctx,raw),probe.err)
    require.Empty(t,pub.updates); require.Empty(t,logs.entries); require.Zero(t,sender.calls)
    probe.err = nil
    require.NoError(t,w.handle(ctx,raw))
    require.Len(t,logs.entries,1)
    require.Equal(t,"tenant_inactive",logs.entries[0].metadata["blocked_by"])
    require.Len(t,pub.updates,1)
    require.Equal(t,"failed",pub.updates[0].Status)
    require.Equal(t,"tenant_inactive",pub.updates[0].BlockedReason)
    require.Equal(t,raw.ID,pub.updates[0].MessageID)
    old := logs.entries[0]
    raw.ID = "retry"
    pub.failNext = true
    require.Error(t,w.handle(ctx,raw)); require.NoError(t,w.handle(ctx,raw))
    raw.ID = "campaign"
    raw.Metadata["campaign_recipient_id"] = "r"
    require.NoError(t,w.handle(ctx,raw))
    require.Equal(t,entity.RecipientFailed,campaigns.Recipients["r"].Status)
    require.Len(t,pub.updates,3); require.Equal(t,"failed",pub.updates[2].Status)
    require.Zero(t,sender.calls)
    delete(raw.Metadata,"campaign_recipient_id")
    raw.ID = "active"; probe.active = true
    require.NoError(t,w.handle(ctx,raw)); require.Equal(t,1,sender.calls)
    require.Equal(t,"sent",pub.updates[3].Status)
    raw.ID = "legacy"; w.SetTenantChecker(nil)
    require.NoError(t,w.handle(ctx,raw)); require.Equal(t,2,sender.calls)
    require.Equal(t,old,logs.entries[0])
}
```

- [ ] Rodar Verify; registrar RED do setter e manter fixtures sem rede.

### Task 3: Integração de produção Teams e demais webhooks

**Depends on:** []

**Files:**
- Create: `cmd/server/tenant_webhooks_test.go`

**Verify:** `go test -tags integration ./cmd/server -run '^TestTenantWebhookChain$' -count=1 -v` — RED `undefined: registerWebhookRoutes`. GREEN somente com Redis real na 18.

- [ ] Usar `//go:build integration`, linha vazia e `package main`. Servir OpenID/JWKS no transporte HTTP de teste, nunca trocar o validador por sucesso constante. Sem `t.Parallel`; restaurar transporte com cleanup. Importar `crypto/rand`, `crypto/rsa`, `encoding/base64`, `fmt`, `io`, `net/http`, `net/http/httptest`, `os`, `strings`, `testing`, `time`, `jwt`, `gin`, `redisv9`, `uuid`, `require`, `teams`, `entity`, `handlers`, `middleware`, `testutil`.

```go
type botKeys string
func (k botKeys) RoundTrip(r *http.Request)(*http.Response,error){
    var body string
    switch r.URL.String(){
    case "https://login.botframework.com/v1/.well-known/openidconfiguration":
        body = `{"jwks_uri":"https://keys.test/jwks"}`
    case "https://keys.test/jwks":
        body = fmt.Sprintf(`{"keys":[{"kid":"test","kty":"RSA","n":"%s","e":"AQAB"}]}`,k)
    default: return nil,fmt.Errorf("unexpected URL %s",r.URL)
    }
    return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(strings.NewReader(body)),Request:r},nil
}
func TestTenantWebhookChain(t *testing.T){
    key,err := rsa.GenerateKey(rand.Reader,2048); require.NoError(t,err)
    old := http.DefaultTransport
    http.DefaultTransport = botKeys(base64.RawURLEncoding.EncodeToString(key.N.Bytes()))
    t.Cleanup(func(){http.DefaultTransport=old})
    sign := func(issuer string) string {
        tok := jwt.NewWithClaims(jwt.SigningMethodRS256,jwt.MapClaims{"aud":"bot","iss":issuer,"exp":time.Now().Add(time.Hour).Unix()})
        tok.Header["kid"]="test"
        s,e := tok.SignedString(key); require.NoError(t,e); return "Bearer "+s
    }
    valid,bad := sign("https://api.botframework.com"),sign("https://wrong.test")
    port := os.Getenv("TRACK_C_REDIS_PORT"); require.NotEmpty(t,port)
    rd := redisv9.NewClient(&redisv9.Options{Addr:"127.0.0.1:"+port})
    defer rd.Close()
    require.NoError(t,rd.Ping(t.Context()).Err())
    tenants,channels,pub := testutil.NewMockTenantRepository(),testutil.NewMockChannelRepository(),testutil.NewMockProducer()
    tenant := &entity.Tenant{ID:"local",Status:"active"}; tenants.Tenants[tenant.ID]=tenant
    channels.Channels["ch"] = &entity.Channel{ID:"ch",TenantID:"local",Type:teams.ChannelType,
        Credentials:map[string]string{teams.CredAppID:"bot",teams.CredTenantID:"org"}}
    channels.Channels["other"] = &entity.Channel{ID:"other",TenantID:"unrelated",Type:teams.ChannelType,
        Credentials:map[string]string{teams.CredAppID:"bot",teams.CredTenantID:"other"}}
    h := handlers.NewWebhookHandler(channels,pub,nil,false,nil)
    r := gin.New()
    registerWebhookRoutes(r.Group("/api/v1"),middleware.NewRateLimiter(rd,nil),rd,channels,tenants,h,
        handlers.NewPaymentsHandler(channels),handlers.NewCallingHandler(channels),handlers.NewCTWAHandler(channels))
    post := func(path,body,token string,code int,dedup string,n int){
        t.Helper()
        req := httptest.NewRequest("POST","/api/v1/webhooks/"+path,strings.NewReader(body))
        req.Header.Set("Content-Type","application/json"); req.Header.Set("Authorization",token)
        w := httptest.NewRecorder(); r.ServeHTTP(w,req)
        require.Equal(t,code,w.Code,path+" "+w.Body.String())
        require.Equal(t,dedup,w.Header().Get("X-Webhook-Dedup"),path)
        if code==403 {require.JSONEq(t,`{"error":"tenant inactive"}`,w.Body.String())}
        require.Len(t,pub.InboundMessages,n); require.Empty(t,pub.StatusUpdates)
        t.Logf("%s %d dedup=%q inbound=%d",path,code,dedup,n)
    }
    for _,path := range []string{"teams","generic/ch"} {
        n := len(pub.InboundMessages)
        body := func()string{
            id := uuid.NewString()
            if path=="teams" {return fmt.Sprintf(`{"type":"message","id":"%s","text":"oi","conversation":{"id":"c"},"channelData":{"tenant":{"id":"org"}}}`,id)}
            return fmt.Sprintf(`{"message_id":"%s","content_type":"text","content":"oi"}`,id)
        }
        a,b := body(),body()
        post(path,a,valid,200,"fresh",n+1)
        require.Equal(t,"ch",pub.InboundMessages[n].ChannelID)
        post(path,a,valid,200,"duplicate",n+1)
        tenant.Status="suspended"
        if path=="teams" {
            post(path,a,bad,401,"",n+1)
            post(path,strings.Replace(a,`"org"`,`"unknown"`,1),valid,404,"",n+1)
        }
        post(path,a,valid,403,"",n+1)
        post(path,b,valid,403,"",n+1)
        tenant.Status="active"
        post(path,a,valid,200,"duplicate",n+1)
        post(path,b,valid,200,"fresh",n+2)
        post(path,b,valid,200,"duplicate",n+2)
    }
    tenant.Status="suspended"
    for _,p := range strings.Fields("whatsapp direto telegram teams slack twilio sms facebook messenger instagram rcs voice email generic status payments calls ctwa"){
        post(p+"/ch","{}",valid,403,"",4)
    }
    for _,p := range strings.Fields("sendgrid mailgun ses postmark"){post("email/ch/"+p,"{}",valid,403,"",4)}
}
```

- [ ] Rodar Verify e registrar RED. Não usar header de ID: o hash deve distinguir os dois corpos mesmo após leitura pelo pré-processador. A repetição de A depois de reativar prova que a chave não expirou nem foi removida.

### Task 4: Contrato Gin sem Redis

**Depends on:** []

**Files:**
- Create: `internal/api/middleware/active_tenant_test.go`

**Verify:** `go test ./internal/api/middleware -run '^TestActiveTenant$' -count=1 -v` — RED: guards inexistentes.

- [ ] Em `package middleware`, importar `io`, `net/http/httptest`, `strings`, `testing`, `gin`, `require`, `testutil`, `entity`, `apperrors`.

```go
func TestActiveTenant(t *testing.T){
    channels,tenants := testutil.NewMockChannelRepository(),testutil.NewMockTenantRepository()
    channels.Channels["ch"]=&entity.Channel{ID:"ch",TenantID:"t"}
    tenant := &entity.Tenant{ID:"t",Status:"suspended"}; tenants.Tenants["t"]=tenant
    r := gin.New()
    called := 0
    end := func(c *gin.Context){
        called++; b,e:=io.ReadAll(c.Request.Body); require.NoError(t,e); require.Equal(t,"raw",string(b))
        c.Status(204)
    }
    hooks:=r.Group("/webhooks",RequireActiveTenant(channels,tenants))
    hooks.Any("/whatsapp/:channelId",end)
    hooks.POST("/teams",end)
    r.POST("/group",func(c *gin.Context){c.Set(TenantIDKey,"t");c.Set(UserRoleKey,APIKeyRole);c.Next()},
        RequireTenantUser(),RequireActiveSender(tenants),end)
    call:=func(method,path string,want,hits int){
        t.Helper(); w:=httptest.NewRecorder()
        r.ServeHTTP(w,httptest.NewRequest(method,path,strings.NewReader("raw")))
        require.Equal(t,want,w.Code); require.Equal(t,hits,called)
        if want==403 && path!="/group" {require.JSONEq(t,`{"error":"tenant inactive"}`,w.Body.String())}
        if want==403 && path=="/group" {require.Contains(t,w.Body.String(),"FORBIDDEN")}
    }
    p:="/webhooks/whatsapp/ch"
    call("POST",p,403,0);call("GET",p,403,0)
    call("POST","/webhooks/teams",204,1)
    t.Run("group",func(t *testing.T){call("POST","/group",403,1)})
    tenant.Status="cancelled";call("POST",p,403,1)
    tenant.Status="active";call("POST",p,204,2);call("POST","/group",204,3)
    tenants.ReturnError=apperrors.New(apperrors.ErrCodeTenantNotFound,"missing");call("POST",p,403,3)
    tenants.ReturnError=apperrors.Internal("db");call("POST",p,500,3)
    channels.ReturnError=apperrors.Internal("db");call("POST",p,500,3)
    channels.ReturnError=apperrors.New(apperrors.ErrCodeChannelNotFound,"missing");call("POST",p,204,4)
}
```

- [ ] Rodar Verify. O último 204 é do handler sentinela: a ausência deve delegar ao handler original, não inventar resposta.

## Phase 2: Política de domínio e fila

> **Execution:** nível 2 não bloqueante; 2 tarefas, um subagente independente por tarefa assim que suas dependências estiverem aprovadas e commitadas e o arquivo livre.

### Task 5: Consulta compartilhada e R1

**Depends on:** [1]

**Files:**
- Modify: `internal/application/service/auth.go:52–145`

**Verify:** `go test ./internal/application/service -run 'TestTenantAuth|TestAuthService' -count=1 -v` — RED login devolve tokens → PASS.

- [ ] Injetar no construtor do mapa `access: TenantAccess{Repo: tenants}` em novo campo `access TenantAccess`; confirmar RED comportamental.
- [ ] Adicionar a política abaixo, sem dependência de HTTP ou do pacote outbound:

```go
type TenantAccess struct { Repo repository.TenantRepository }
func (a TenantAccess) IsTenantActive(ctx context.Context,id string)(bool,error){
    if a.Repo==nil { return false,errors.Internal("Tenant lookup unavailable") }
    if id=="" {return false,nil}
    tenant,err:=a.Repo.FindByID(ctx,id)
    if errors.IsNotFound(err){return false,nil}
    if err!=nil{return false,err}
    return tenant!=nil && tenant.IsActive(),nil
}
func (a TenantAccess) Require(ctx context.Context,id string) error {
    ok,err:=a.IsTenantActive(ctx,id)
    if err!=nil{return errors.Wrap(err,errors.ErrCodeInternal,"Tenant lookup failed")}
    if !ok{return errors.Forbidden("Tenant is inactive")}
    return nil
}
```

- [ ] Em `Login` após bcrypt e em `RefreshToken` após validar tipo, usuário do banco e status ativo, imediatamente antes dos tokens, inserir:

```go
if user.TenantID!="" {
    if err:=s.access.Require(ctx,user.TenantID);err!=nil{return nil,err}
}
```

- [ ] Rodar Verify. Não tocar em `ValidateAccessToken`, `UpdateLastLogin` ou cookies.

### Task 6: Bloqueio terminal no worker

**Depends on:** [2]

**Files:**
- Modify: `internal/outbound/worker.go:40–170`

**Verify:** `go test ./internal/outbound -run 'TestTenantWorker|TestWorker_' -count=1 -v` — RED sem guarda → PASS incluindo sandbox/anexos.

- [ ] Adicionar `tenantChecker TenantActiveChecker` a `Worker`, mais:

```go
type TenantActiveChecker interface { IsTenantActive(context.Context,string)(bool,error) }
func (w *Worker) SetTenantChecker(c TenantActiveChecker){ w.tenantChecker=c }
```

- [ ] Confirmar RED e incluir após `msg := translate(raw)` (preservar cancelamento de campanha), antes de capacidades, progresso, resolver ou sender:

```go
if w.tenantChecker!=nil {
    ok,err:=w.tenantChecker.IsTenantActive(ctx,raw.TenantID)
    if err!=nil{return err}
    if !ok {
        const reason = "tenant_inactive"
        const detail = "Tenant is inactive"
        w.logBlocked(ctx,raw,msg,reason,detail)
        if msg.CampaignRecipientID!="" && w.campaignRepo!=nil {
            if err:=w.campaignRepo.UpdateRecipientStatus(ctx,msg.CampaignRecipientID,entity.RecipientFailed,"",reason);err!=nil{return err}
        }
        return w.publishStatus(ctx,raw,"failed",detail,"",reason)
    }
}
```

- [ ] Rodar Verify. `recordFailure` por si só omite publicação para campanhas. `publishStatus` bem-sucedido retorna nil (ack); não engolir falha de infraestrutura nem repetir envio por recusa permanente.

## Phase 3: Consumidores do contrato de tenant

> **Execution:** nível 3 não bloqueante; 5 tarefas, um subagente independente por tarefa assim que disponível, sem aguardar outras cadeias. As tarefas 7–11 usam a política/assinatura da 5 ou verificam pacotes que a compilam.

### Task 7: Fixture sandbox

**Depends on:** [5]

**Files:**
- Modify: `internal/application/service/message_sandbox_test.go:36`

**Verify:** `go test ./internal/application/service -run '^TestMessageService_Send_(Sandbox|Production)' -count=1 -v` — baseline verde; RED de sexto argumento até 15.

- [ ] Usar a fixture da 1 na montagem de `setupSandboxMessageTest`:

```go
svc := NewMessageService(msgRepo,convRepo,channelRepo,contactRepo,nil,activeTenants("tenant1"))
```

- [ ] Rodar Verify; não remover teste de allowlist.

### Task 8: Refresh HTTP e expiração dos cookies

**Depends on:** [5]

**Files:**
- Modify: `internal/api/handlers/auth_test.go:19–42,174–205`

**Verify:** `go test ./internal/api/handlers -run 'TestInactiveCookies|TestLogin_|TestRefreshToken_' -count=1 -v` — falta terceiro argumento → PASS antes da migração dos testes de mensagem.

- [ ] Em `setupAuthTest` manter o mesmo repositório para os dois serviços:

```go
tenantRepo.Tenants["tenant-1"]=&entity.Tenant{ID:"tenant-1",Status:"active"}
authService:=service.NewAuthService(userRepo,jwtCfg,tenantRepo)
```

- [ ] Adicionar o teste HTTP e rodar Verify:

```go
func TestInactiveCookies(t *testing.T){
    h,users,tenants:=setupAuthTest(t)
    u:=createTestUser(t); users.Users[u.ID]=u
    login:=func()*httptest.ResponseRecorder{
        w,c:=newTestContext("POST","/auth/login",LoginRequest{Email:u.Email,Password:"password123"})
        h.Login(c);return w
    }
    w:=login();require.Equal(t,200,w.Code)
    var resp Response;require.NoError(t,json.Unmarshal(w.Body.Bytes(),&resp))
    token:=resp.Data.(map[string]interface{})["refresh_token"].(string)
    tenant:=tenants.Tenants[u.TenantID];tenant.Status="suspended"
    w=login();require.Equal(t,403,w.Code);require.Empty(t,w.Result().Cookies())
    refresh:=func()*httptest.ResponseRecorder{
        w,c:=newTestContext("POST","/auth/refresh",RefreshRequest{RefreshToken:token})
        h.RefreshToken(c);return w
    }
    w=refresh();require.Equal(t,403,w.Code);require.Contains(t,w.Body.String(),"FORBIDDEN")
    require.Len(t,w.Result().Cookies(),2)
    for _,cookie:=range w.Result().Cookies(){require.Negative(t,cookie.MaxAge);require.Empty(t,cookie.Value)}
    tenant.Status="active";require.Equal(t,200,refresh().Code);require.Equal(t,200,login().Code)
}
```

### Task 9: Fixture de autenticação do middleware

**Depends on:** [5]

**Files:**
- Modify: `internal/api/middleware/auth_test.go:36–43`

**Verify:** `go test ./internal/api/middleware -run 'TestAuthenticate_|TestPlatformScopes' -count=1 -v` — desaparece o erro de aridade em `auth_test.go`; RED residual da 4 até 12.

- [ ] Antes de `service.NewAuthService` inserir as linhas abaixo e mudar o fechamento do literal JWT de `})` para `}, tenants)`.

```go
tenants:=testutil.NewMockTenantRepository()
tenants.Tenants[user.TenantID]=&entity.Tenant{ID:user.TenantID,Status:"active"}
```

- [ ] Rodar Verify e confirmar que não mudou nenhum papel, claim ou expectativa.

### Task 10: Integração de A no construtor novo

**Depends on:** [5]

**Files:**
- Modify: `cmd/server/platform_integration_test.go:86,110–117,239–246`

**Verify:** `go test -tags integration ./cmd/server -run '^TestPlatformHTTP$' -count=1 -v` — antes da 18, RED restrito a `main.go`, ao campo novo de `tenantRouteDeps` e registro da 3. Executar com banco descartável conforme gate, nunca com banco compartilhado.

- [ ] Reusar `tenantRepo` já instanciado e acrescentar `tenantRepo: tenantRepo,` ao literal de `tenantRouteDeps` para o envio de grupo:

```go
auth:=service.NewAuthService(users,&config.JWTConfig{Secret:uuid.NewString(),Issuer:"track-a",AccessTokenTTL:15,RefreshTokenTTL:168},tenantRepo)
```

- [ ] Após `adminLogin := login("admin@test.org")` usar a fixture real já populada (inclusive logs) e `tenantRepo.Update`, sem API de gestão. Capturar apenas comparação, nunca logar payload ou hash. Acrescentar import `fmt`.

```go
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
        q:=fmt.Sprintf(`SELECT jsonb_agg(jsonb_build_array(x.xmin::text,x.ctid::text,to_jsonb(x)) ORDER BY x.id)::text FROM %s`,source)
        require.NoError(t,db.Pool.QueryRow(ctx,q,ids[0]).Scan(&rows))
        require.NotEmpty(t,rows)
        values=append(values,rows)
    }
    return values
}
before:=snapshot()
target,e:=tenantRepo.FindByID(ctx,ids[0]);require.NoError(t,e)
for _,status:=range []entity.TenantStatus{"suspended","active"} {
    target.Status=status
    require.NoError(t,tenantRepo.Update(ctx,target))
    current,e:=tenantRepo.FindByID(ctx,ids[0]);require.NoError(t,e)
    require.Equal(t,status,current.Status)
    if status=="suspended" {
        call("POST","/auth/login","",gin.H{"email":"admin@test.org","password":pass},403)
        call("POST","/auth/refresh","",gin.H{"refresh_token":adminLogin.RefreshToken},403)
        call("GET","/tenant",adminLogin.AccessToken,nil,200)
        call("GET","/admin/platform-probe",token,nil,204)
    }
    for i,rows:=range snapshot(){require.True(t,before[i]==rows,"status=%s coleção=%d",status,i)}
    t.Logf("status=%s: quatro conjuntos preservados",status)
}
call("POST","/auth/refresh","",gin.H{"refresh_token":adminLogin.RefreshToken},200)
```

- [ ] Rodar Verify, conservar guards de ambiente, login/refresh de plataforma e isolamento.

### Task 11: Contrato Send e SendDirect sem HTTP

**Depends on:** [5]

**Files:**
- Modify: `internal/application/service/message_test.go:16–325`

**Verify:** `go test ./internal/application/service -run '^TestTenantSend' -count=1 -v` — RED de aridade; depois RED de efeitos diretos até 17.

- [ ] Acrescentar `activeTenants("tenant1","t1")` às sete chamadas de `NewMessageService`. Importar `apperrors`. Adicionar:

```go
func TestTenantSend(t *testing.T){
    for _,mode:=range []string{"conversation","direct"}{
        t.Run(mode,func(t *testing.T){
            s:=setupMessageTest()
            tenants,pub:=activeTenants("tenant1"),testutil.NewMockProducer()
            s.access=TenantAccess{Repo:tenants};s.producer=pub
            ch:=s.channelRepo.(*testutil.MockChannelRepository).Channels["channel1"]
            ch.Enabled=true;ch.ConnectionStatus=entity.ConnectionStatusConnected
            ch.Environment=entity.ChannelEnvironmentProduction
            msgs:=s.messageRepo.(*testutil.MockMessageRepository)
            msgs.Messages["old"]=&entity.Message{ID:"old",Content:"preservar"}
            contacts:=s.contactRepo.(*testutil.MockContactRepository)
            convs:=s.conversationRepo.(*testutil.MockConversationRepository)
            attempt:=func()error{
                if mode=="direct"{
                    _,e:=s.SendDirect(t.Context(),&DirectSendInput{TenantID:"tenant1",ChannelID:ch.ID,To:"+5511888887777",Content:"oi"})
                    return e
                }
                _,e:=s.Send(t.Context(),&SendMessageInput{ConversationID:"conv1",Content:"oi",SenderType:"user",SenderID:"u"})
                return e
            }
            tenant:=tenants.Tenants["tenant1"]
            for _,st:=range []entity.TenantStatus{"suspended","cancelled"}{
                tenant.Status=st
                err:=attempt();require.Error(t,err)
                ae:=apperrors.GetAppError(err);require.NotNil(t,ae)
                require.Equal(t,403,ae.StatusCode);require.Equal(t,apperrors.ErrCodeForbidden,ae.Code)
                require.Equal(t,"Tenant is inactive",ae.Message)
            }
            tenants.ReturnError=apperrors.Internal("db")
            require.Equal(t,500,apperrors.GetAppError(attempt()).StatusCode)
            tenants.ReturnError=apperrors.New(apperrors.ErrCodeTenantNotFound,"missing")
            require.Equal(t,403,apperrors.GetAppError(attempt()).StatusCode)
            require.Len(t,msgs.Messages,1);require.Equal(t,"preservar",msgs.Messages["old"].Content)
            require.Empty(t,msgs.Attachments);require.Empty(t,msgs.OutboxEvents)
            require.Len(t,contacts.Contacts,1);require.Len(t,convs.Conversations,1)
            require.Empty(t,contacts.OutboxEvents);require.Empty(t,convs.OutboxEvents)
            require.Empty(t,pub.OutboundMessages);require.Empty(t,pub.Events)
            tenants.ReturnError=nil;tenant.Status="active"
            require.NoError(t,attempt());require.Len(t,msgs.Messages,2);require.Len(t,pub.OutboundMessages,1)
        })
    }
}
```

- [ ] Rodar Verify. O caso de conversa omite `input.TenantID` intencionalmente; o direto usa endereço inédito.

## Phase 4: Middleware e mensagens

> **Execution:** nível 4 não bloqueante; 4 tarefas, um subagente independente por tarefa ao liberar suas dependências e arquivo, sem barreira.

### Task 12: Guards de webhook e grupo

**Depends on:** [4, 9]

**Files:**
- Create: `internal/api/middleware/active_tenant.go`

**Verify:** `go test ./internal/api/middleware -run 'TestActiveTenant|TestAuthenticate_|TestPlatformScopes' -count=1 -v` — RED → PASS.

- [ ] Em `package middleware`, importar `gin`, `repository`, `service`, `apperrors`. Usar a política da 5, consumida via 9, sem ler corpo, validar segredo ou chamar dedup aqui:

```go
func AllowWebhookTenant(c *gin.Context, repo repository.TenantRepository,id string) bool {
    ok,err:=(service.TenantAccess{Repo:repo}).IsTenantActive(c.Request.Context(),id)
    if err!=nil { c.AbortWithStatusJSON(500,gin.H{"error":"tenant lookup failed"});return false }
    if !ok { c.AbortWithStatusJSON(403,gin.H{"error":"tenant inactive"});return false }
    return true
}
func RequireActiveTenant(channels repository.ChannelRepository, tenants repository.TenantRepository) gin.HandlerFunc {
    return func(c *gin.Context){
        id:=c.Param("channelId")
        if id=="" { c.Next();return }
        ch,err:=channels.FindByID(c.Request.Context(),id)
        if apperrors.IsNotFound(err) || (err==nil && ch==nil) { c.Next();return }
        if err!=nil { c.AbortWithStatusJSON(500,gin.H{"error":"channel lookup failed"});return }
        if AllowWebhookTenant(c,tenants,ch.TenantID){c.Next()}
    }
}
func RequireActiveSender(tenants repository.TenantRepository) gin.HandlerFunc {
    access:=service.TenantAccess{Repo:tenants}
    return func(c *gin.Context){
        if err:=access.Require(c.Request.Context(),GetTenantID(c));err!=nil{
            abortWithError(c,apperrors.GetAppError(err));return
        }
        c.Next()
    }
}
```

- [ ] Rodar Verify. `RequireActiveSender` só vai na rota autenticada de grupo que publica diretamente; não aplicar no grupo de leituras.

### Task 13: Fixture do envio por conversa

**Depends on:** [8]

**Files:**
- Modify: `internal/api/handlers/message_test.go:38`

**Verify:** `go test ./internal/api/handlers -run '^TestMessageSend_' -count=1 -v` — registrar migração de aridade (RED se 15 ainda não entrou); repetir no gate.

- [ ] Após a migração do pacote de handlers em 8, alterar `setupMessageHandler`:

```go
tenants:=testutil.NewMockTenantRepository()
tenants.Tenants["tenant-1"]=&entity.Tenant{ID:"tenant-1",Status:"active"}
svc:=service.NewMessageService(msgRepo,convRepo,channelRepo,contactRepo,producer,tenants)
```

- [ ] Rodar Verify; preservar sucesso 201 e isolamento cross-tenant.

### Task 14: API key e idempotência

**Depends on:** [8]

**Files:**
- Modify: `internal/api/handlers/message_direct_test.go:22–57,809–819`

**Verify:** `go test ./internal/api/handlers -run '^TestDirectTenant$' -count=1 -v` — RED de contrato antes de 15 ou `spy.calls > 0` antes de 17.

- [ ] Adicionar `tenants *testutil.MockTenantRepository` em `directSendDeps`, `tenants: tenants,` no retorno e usar no setup:

```go
tenants:=testutil.NewMockTenantRepository()
tenants.Tenants["tenant-1"]=&entity.Tenant{ID:"tenant-1",Status:"active"}
svc:=service.NewMessageService(msgRepo,convRepo,channelRepo,contactRepo,producer,tenants)
```

- [ ] Exercitar `postDirectSend` existente (`apikey:key-1`), inclusive replay de chave já satisfeita:

```go
func TestDirectTenant(t *testing.T){
    d:=setupDirectSend()
    seedConnectedChannel(d.channels,"ch","tenant-1",entity.ChannelTypeWhatsApp)
    spy:=&reserveSpy{MockMessageIdempotencyRepository:d.idempotency}
    d.handler.messageService.SetIdempotencyStore(spy)
    body:=map[string]interface{}{"channel_id":"ch","to":"+5511888887777","text":"oi",
        "metadata":map[string]string{"idempotency_key":"event"}}
    tenant:=d.tenants.Tenants["tenant-1"];tenant.Status="suspended"
    w,resp:=postDirectSend(d,body);require.Equal(t,403,w.Code);require.NotNil(t,resp.Error)
    require.Equal(t,"FORBIDDEN",resp.Error.Code);require.Zero(t,spy.calls)
    require.Empty(t,d.messages.Messages);require.Empty(t,d.producer.OutboundMessages)
    require.Empty(t,d.contacts.Contacts);require.Empty(t,d.contacts.Identities)
    require.Empty(t,d.convos.Conversations);require.Empty(t,d.idempotency.Reservations)
    tenant.Status="active";w,_=postDirectSend(d,body);require.Equal(t,202,w.Code)
    tenant.Status="suspended";w,_=postDirectSend(d,body);require.Equal(t,403,w.Code)
    require.Equal(t,1,spy.calls);require.Len(t,d.messages.Messages,1);require.Len(t,d.producer.OutboundMessages,1)
}
```

- [ ] Rodar Verify; comprovar RED comportamental na 17 mesmo se a aridade ainda impedir compilação.

### Task 15: Bloquear Send antes dos efeitos

**Depends on:** [7, 11]

**Files:**
- Modify: `internal/application/service/message.go:50–58,95–109,209–236`

**Verify:** `go test ./internal/application/service -run '^TestTenantSend$/^conversation$' -count=1 -v` e `go test ./internal/application/service -run '^TestMessageService_' -count=1 -v` — RED → PASS; caso direto fora desse filtro até 17.

- [ ] Acrescentar `access TenantAccess` ao struct, `tenants repository.TenantRepository,` após `producer nats.Publisher,` e `access: TenantAccess{Repo:tenants},` no retorno. Confirmar RED de criação indevida.
- [ ] Depois dos checks de pertencimento de conversa e canal, antes de validação de anexos, contato, persistência, publish e primeira resposta:

```go
if err:=s.access.Require(ctx,conversation.TenantID);err!=nil{return nil,err}
```

- [ ] Rodar Verify; manter `ErrCodeConversationNotFound` e `ErrCodeChannelNotFound` de outros tenants.

## Phase 5: Entrada direta e Teams

> **Execution:** nível 5 não bloqueante; 2 tarefas, um subagente independente por tarefa assim que dependências aprovadas e commitadas, arquivo livre e escopo autorizado.

### Task 16: Separar validação e processamento do Teams

**Depends on:** [3, 12]

**Files:**
- Modify: `internal/api/handlers/webhook.go:1299–1360`

**Verify:** `go test ./internal/api/handlers -run '^TestWebhook' -count=1 -v` — regressão verde com fixtures compatíveis; `go test -tags integration ./cmd/server -run '^TestTenantWebhookChain$' -count=1 -v` continua RED por falta do wiring em 18. Se fixtures 13/14/15 estiverem em transição, reservar leitura e executar `go build ./internal/api/handlers` para isolar o código; repetir testes após as três.

- [ ] Importar `internal/api/middleware`. Extrair o prefixo atual de `TeamsWebhookShared` até o fim de `h.teamsValidator.Validate` para `func (h *WebhookHandler) PrepareTeamsShared(tenants repository.TenantRepository) gin.HandlerFunc` que retorna `func(c *gin.Context)`. Manter comentários de segurança, `io.ReadAll`, JSON, `UnverifiedAudience` apenas para localizar, `FindAllByType`, `teams.MatchSharedChannel(candidates, appID, activity.AADTenant())`, validação JWKS contra `channel.Credentials[teams.CredAppID]`. Em **todos** os erros desse prefixo trocar `c.JSON` por `c.AbortWithStatusJSON` e manter `return`, códigos/mensagens 400/401/404/500. Retornar sem abortar não interrompe Gin.
- [ ] Usar estado por requisição, sem segunda resolução ou JWT, restaurando bytes originais para o hash:

```go
type sharedTeamsDelivery struct { channel *entity.Channel; activity teams.Activity }
const sharedTeamsKey = "linktor.teams.delivery"
```

```go
// Fim da função interna, logo após Validate:
if !middleware.AllowWebhookTenant(c,tenants,channel.TenantID){return}
c.Request.Body=io.NopCloser(bytes.NewReader(rawBody))
c.Set(sharedTeamsKey,sharedTeamsDelivery{channel:channel,activity:activity})
c.Next()
```

- [ ] Deixar o método terminal registrado somente após o preparador e o dedup. Preservar o bloco original de log/ack:

```go
func (h *WebhookHandler) TeamsWebhookShared(c *gin.Context){
    d:=c.MustGet(sharedTeamsKey).(sharedTeamsDelivery)
    if d.activity.Type=="message" {
        _=h.processTeamsActivity(c.Request.Context(),d.channel,&d.activity)
    }
    c.JSON(http.StatusOK,gin.H{"status":"ok"})
}
```

- [ ] Rodar Verify. Não alterar `TeamsWebhook` com `:channelId`, política de URL confiável nem assinatura dos demais provedores.

### Task 17: Impedir efeitos antecipados de SendDirect

**Depends on:** [13, 14, 15]

**Files:**
- Modify: `internal/application/service/message_direct.go:146–153` — somente com a autorização de escopo acima.

**Verify:** `go test ./internal/application/service ./internal/api/handlers -run 'TestTenantSend|TestDirectTenant|TestDirectSend_|TestMessageSend_' -count=1 -v` — RED contato/reserva mesmo retornando 403 → PASS.

- [ ] Rodar Verify com as duas fixtures de handler compilando. Confirmar reserva/contato antes de `s.Send`.
- [ ] Logo após o `if` que rejeita canal alheio e antes de `!channel.IsEnabled()`, sandbox, `Reserve`, replay e `sendDirectReserved`, inserir:

```go
if err:=s.access.Require(ctx,channel.TenantID);err!=nil{return nil,err}
```

- [ ] Rodar Verify. Conservar a segunda consulta em `Send` (pode haver suspensão entre etapas); não há promessa de transação distribuída ou cancelamento retroativo.

## Phase 6: Composição

> **Execution:** nível 6 não bloqueante; 1 tarefa, um subagente independente assim que liberada, sem barreira de fase.

### Task 18: Wiring e prova integrada

**Depends on:** [6, 10, 16, 17]

**Files:**
- Modify: `cmd/server/main.go:230,453,624,1273–1313,1319–1340,1483–1526,1617–1620`

**Verify:** `go test -tags integration ./cmd/server -run '^TestTenantWebhookChain$' -count=1 -v` e `go test ./internal/api/handlers ./internal/api/middleware -run 'TestWebhook|TestActiveTenant|TestInactiveCookies|TestMessageSend_|TestDirectTenant|TestPlatformScopes' -count=1 -v` — GREEN obrigatório.

- [ ] Importar `internal/domain/repository`. Ajustar wiring de serviço e, no ramo que cria o worker, antes do `Start`:

```go
authService := service.NewAuthService(userRepo,&cfg.JWT,tenantRepo)
outboundWorker.SetTenantChecker(service.TenantAccess{Repo:tenantRepo})
messageService := service.NewMessageService(messageRepo,conversationRepo,channelRepo,contactRepo,producer,tenantRepo)
```

- [ ] Acrescentar `tenantRepo repository.TenantRepository` em `tenantRouteDeps` e `tenantRepo: tenantRepo,` no literal de produção. Grupo não usa `MessageService`: em `protected.POST("/channels/:id/groups/:groupId/messages", ...)`, entre `RequireScope(middleware.ScopeMessagesSend)` e `deps.auditMw.Record()` inserir `middleware.RequireActiveSender(deps.tenantRepo),`. Manter `deps.groupHandler.SendMessage`. Não mudar `registerAccessGroups` ou proteger todas as rotas de tenant.
- [ ] Extrair sem alterar o comportamento inicialmente o bloco de `/webhooks` para a função abaixo, chamando-a no lugar original com `registerWebhookRoutes(api,rateLimiter,rateRedis,channelRepo,tenantRepo,webhookHandler,paymentsHandler,callingHandler,ctwaHandler)`. Para o RED comportamental de 3, manter temporariamente o dedup original antes de `PrepareTeamsShared(tenantRepo)` na rota compartilhada: replay inválido ou suspenso recebe `duplicate` 200. Registrar saída. Depois separar o ponto de montagem:

```go
func registerWebhookRoutes(api *gin.RouterGroup,rateLimiter *middleware.RateLimiter,rateRedis *redisv9.Client,
    channelRepo repository.ChannelRepository,tenantRepo repository.TenantRepository,
    webhookHandler *handlers.WebhookHandler,paymentsHandler *handlers.PaymentsHandler,
    callingHandler *handlers.CallingHandler,ctwaHandler *handlers.CTWAHandler){
    hooks:=api.Group("/webhooks")
    if rateLimiter!=nil {
        hooks.Use(rateLimiter.LimitByKey(func(c *gin.Context)string{return "webhook:"+c.ClientIP()}))
    }
    hooks.Use(middleware.RequireActiveTenant(channelRepo,tenantRepo))
    shared:=hooks.Group("",webhookHandler.PrepareTeamsShared(tenantRepo))
    webhooks:=hooks.Group("")
    if rateLimiter!=nil {
        dedup:=middleware.NewWebhookDedup(rateRedis,6*time.Hour).Middleware("global")
        shared.Use(dedup)
        webhooks.Use(dedup)
    }
    shared.POST("/teams",webhookHandler.TeamsWebhookShared)
    // Mover aqui, sem modificar, as 22 declarações com :channelId de main.go:1286–1312.
}
```

- [ ] Conservar log de ativação de Redis no ramo de dedup. Não duplicar `/teams` nem usar `webhooks.Use` global antes da separação. Sem Redis, manter ambos os guards e validação de token. Não invocar `Middleware` manualmente no fim do handler: `c.Next()` precisa envolver o processamento e a liberação da chave em 4xx/5xx.
- [ ] Conferir as rotas contra `git show 4808541:cmd/server/main.go | Select-String 'webhooks\.(Any|POST).*:channelId'` e rodar Verify com Redis descartável. Executar também `go test -tags integration ./cmd/server -run '^TestPlatformHTTP$' -count=1 -v` nas condições abaixo e registrar a prova E.

## Gate de saída — Task 20 do orquestrador

Somente o controlador, após todas as 18 tarefas aprovadas e commitadas. Não confundir o build tag de integração com `make test`. Do diretório raiz, prover Redis 7 descartável de uso exclusivo, bind loopback, e PostgreSQL de teste de A. Exemplo PowerShell para Redis:

```powershell
$redis = docker run -d --rm -p 127.0.0.1::6379 redis:7-alpine
try {
  $env:TRACK_C_REDIS_PORT = (docker port $redis 6379/tcp).Split(':')[-1]
  docker exec $redis redis-cli ping
  if ($LASTEXITCODE -ne 0) { throw 'Redis indisponível; exigir PONG' }
  go test -tags integration ./cmd/server -run '^TestTenantWebhookChain$' -count=1 -v
  if ($LASTEXITCODE -ne 0) { throw 'Falha na cadeia de webhooks' }
} finally { if ($redis) { docker stop $redis }; Remove-Item Env:TRACK_C_REDIS_PORT -ErrorAction SilentlyContinue }
```

Para `TestPlatformHTTP`, seguir o provisionamento PostgreSQL descartável da track A: `LINKTOR_DATABASE_HOST=127.0.0.1`, `LINKTOR_DATABASE_DATABASE=linktor_track_a_test`, `LINKTOR_DATABASE_PORT`, `LINKTOR_DATABASE_USER`, `LINKTOR_DATABASE_PASSWORD` do executor exclusivo. **Esse teste recria o schema public**; confirmar instância efêmera exclusiva antes de rodar. Não reutilizar dados reais. Não adicionar migrations.

### Prova E — não reescrita

Usar os dois registros `quatro conjuntos preservados` da Task 10 no `TestPlatformHTTP` executado pela Task 18. Exigir quatro conjuntos não vazios com conteúdo, `xmin` e `ctid` intactos após cada transição, em PostgreSQL descartável sem consumidores concorrentes. A track C usa o repositório real, não testa a API de gestão da B.

Não misturar as transições isoladas com o `failed` e novo log do worker, `LastLoginAt` de login bem-sucedido ou novas mensagens legítimas após reativação. Esses efeitos são obrigatórios, não regressões.

### Comandos e evidências obrigatórios

```sh
go vet ./...
go build ./...
make test
go test ./internal/application/service/... ./internal/outbound/... ./internal/api/handlers/... ./internal/api/middleware/...
```

- [ ] Todos verdes, sem omitir falhas, anexar SHA, comandos e evidência vermelho→verde. Sem Redis/PG ou sem execução de integração, gate pendente.
- [ ] **(a)** `suspended` bloqueia login e refresh (403); senha e token inválidos mantêm 401; cookies expirados.
- [ ] **(b)** Router de produção com Redis ativo: `POST /api/v1/webhooks/teams`, JWT válido e audiência/AAD correspondentes, A → 200 `fresh`, A → 200 `X-Webhook-Dedup: duplicate`, suspensão e A antes do TTL → 403 `{"error":"tenant inactive"}`, sem processamento adicional. Token inválido não recebe duplicata. Mesmo bloqueio em todos os webhooks, inclusive duplicatas com `:channelId`.
- [ ] **(c)** Serviço não persiste/publica; worker de mensagem já enfileirada registra `blocked_by=tenant_inactive`, publica `failed` com `BlockedReason`, ack nil e zero chamadas ao sender; erro de consulta → retry.
- [ ] **(d)** Reativação restaura login, refresh, envios e webhooks; B inédita recusada na suspensão entra `fresh` exatamente uma vez; A continua `duplicate`.
- [ ] **(e)** Anexar duas confirmações da prova E e testes de ausência de escrita em mensagens, canais, usuários e histórico de logs, ressalvados efeitos obrigatórios de (c)/(d).
- [ ] **(f)** `super_admin` sem tenant continua autenticando e renovando sem consultar tenant; plataforma e guardas de A intactas.
