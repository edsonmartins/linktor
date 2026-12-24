# Plano — PR 4: Perfil de super administrador e gestão de tenants

Branch: `feat/super-admin-tenants-upstream` (posição 4; empilhado sobre `feat/ai-inline-media-upstream`, PR 3; alvo `main` do pai) · Issue upstream: **#164** · Origem: 7 picks sequenciais do fork (`e57fc388, 4808541f, 7e8b2d05, cf6c57b2, 66eed04c, cab69100, a7b623ed` — PRs #25–#34 do fork, merged direto na main do fork; SHAs apenas como ID histórico, referências de alvo/dependência por branch)

## Por quê
No Linktor, tenant é uma empresa: cada empresa tem canais, bots, usuários, contatos e conversas
próprios. Não existia perfil, tela ou API para gerenciar tenants: o tenant nascia só pelo seed ou
por SQL direto, não era possível criar o `owner` dele, e rotas de plataforma estavam abertas a
`admin` e `owner` de tenant (`WS3-OBS-SCOPE`).

## O que muda
1. **Perfil `super_admin` e grupo de plataforma (spec 01)**: novo papel `super_admin` fora do escopo
   de tenant (`internal/domain/entity/user.go`, `role.go`); migration `00023_super_admin_platform_user.sql`
   (usuário de plataforma com `tenant_id` nulo); `middleware/tenant_scope.go` (`RequireTenantUser`/
   `RequirePlatformScope`); grupo `platform` em `cmd/server/main.go` com
   `RequireRole(super_admin)` + `RequirePlatformScope()`; `/observability` exige `super_admin`
   (tenant vazio agrega todos os tenants em `observability_repo.go`); `super_admin` recebe 403 em
   qualquer rota de tenant, `/me` continua funcionando; seed/bootstrap cria super admin somente com
   `SEED_SUPER_ADMIN_EMAIL`/`SEED_SUPER_ADMIN_PASSWORD` explícitos (variáveis novas; sem elas o
   bootstrap é pulado com aviso) e `resetDemoData` nunca apaga a conta de plataforma.
2. **Gestão de tenants (spec 02)**: `internal/api/handlers/admin_tenant.go` +
   `internal/application/service/tenant.go` + `internal/infrastructure/database/tenant_repo.go`:
   `POST/GET /admin/tenants`, `GET/PUT /admin/tenants/:id`. Criar com nome e slug único
   (`plan` no request → 400) gravando `plan = 'free'`; listar com paginação, filtro de status
   (`active`/`suspended`/`cancelled`) e busca por nome/slug; editar nome/status/settings (slug
   imutável, não enviado no PUT; `plan` não muda); inativar = `PUT {"status":"suspended"}`
   (exclusão lógica, dados preservados) e reativar = `{"status":"active"}`. `seed.go` passa a criar o
   tenant demo como `entity.PlanFree`.
3. **Bloqueio de tenant inativo (spec 03)**: `middleware/active_tenant.go`; `AuthService` bloqueia
   login (403 `Tenant is inactive`) e refresh 403 `Tenant is inactive` (401 `TOKEN_INVALID` apenas
   para refresh inválido/expirado — decisão registrada no plano do fork preservado no branch,
   `plano-tenant-inactive-enforcement.md:14`, sobrepõe o 401 da spec 03); webhooks 403 sem processar; `MessageService.Send`/
   `SendDirect` 403 sem persistir; worker marca `failed` com `blocked_by=tenant_inactive` e não chama
   o sender. Reativar restaura login, refresh, webhooks e envios sem restaurar dados.
4. **Owner do tenant e guardas de papéis (specs 04 e 05)**: `internal/api/handlers/platform_owner.go`
   (`GET/POST /admin/tenants/:id/owner`, `PUT /admin/tenants/:id/owner/password`,
   `PUT /admin/tenants/:id/owner/status`), `UserService.CreateOwnerForTenant`/
   `ResetOwnerPassword`/`SetOwnerStatus`, `UserRepository.FindOwnerByTenant`, migration
   `00024_users_one_owner_per_tenant.sql` (índice único parcial: um owner por tenant; o e-mail
   único global case-insensitive é aplicação (`FindByEmail` + `email_lock.go`), não a migration.
    **Sem fluxo de convite**: o `super_admin` define a senha inicial (mín. 8)
   — decisão aprovada na spec 05 (`spec-05-platform-owner-provisioning.md:12`) e exigida pelo handler
   (`internal/api/handlers/platform_owner.go:17`, `Password binding:"required,min=8"`). `owner` cria
   `admin`, `supervisor` e `agent` do seu tenant; `admin` não cria, edita, desativa nem altera o
   perfil do `owner`; ninguém cria/promove `owner`/`super_admin` via `/users` (spec 04).
5. **Admin UI (spec 06)**: página `/tenants` (`web/admin/src/app/(dashboard)/tenants/page.tsx`,
   `tenant-form-dialog.tsx`, `owner-section.tsx`): listar/paginar/filtrar/buscar, criar, editar,
   inativar/reativar e gerenciar o owner (criar com senha inicial, redefinir senha, desativar/reativar);
   gating de plataforma (`src/lib/rbac.ts`, `nav-config.ts`, `sidebar.tsx`, `role-guard.tsx`,
   `layout.tsx` sem WebSocket para `super_admin`, `channel-logs-viewer.tsx` sem `/channels` para
   `super_admin`); `/observability` só `super_admin`; i18n pt-BR/en/es; Swagger atualizado
   (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`); e2e `tenants.spec.ts`,
   `tenants-owner.spec.ts`, `tenants-gating.spec.ts`, `observability.spec.ts`, `helpers.ts` e
   `e2e-real/fullstack.spec.ts`/`e2e-real/helpers.ts` (e2e-real: observability negado ao admin de
   tenant com 403).
6. **Docs**: specs e planos do fork preservados em
   `docs/superpowers/2026-12-19-224547-super-admin-tenants/` (6 specs + 7 planos).

## Critérios de aceite da issue #164 (mapeamento explícito)
- [ ] **1. `super_admin` cria, edita e inativa tenant.** Atendido por
      `internal/api/handlers/admin_tenant.go` (rotas no grupo `platform` de `cmd/server/main.go`,
      `RequireRole(super_admin)` + `RequirePlatformScope()`), `TenantService.Create/List/
      UpdatePlatform` e `TenantRepository.List`; inativar = `PUT {"status":"suspended"}` (dados
      preservados) e reativar = `{"status":"active"}`. Cobertura: `TestAdminTenantHTTP`
      (`internal/api/handlers/admin_tenant_test.go`: 201, 409 slug, 400 `plan`/slug/status, 404,
      update parcial, 403); `TestTenantPlatform`/`TestTenantPlatformValidation`
      (`internal/application/service/tenant_test.go`); integração `TestAdminTenantDB`
      (`internal/infrastructure/database/admin_tenant_integration_test.go`); e2e
      `web/admin/e2e/tenants.spec.ts` (6 testes: listar com paginação/filtro/busca, criar, 409/400,
      editar sem slug, só campos alterados, inativar/reativar).
- [ ] **2. Todo tenant criado pelo `super_admin` ou pelo seed recebe `plan = 'free'`.** Atendido por
      `TenantService.Create` (força `entity.PlanFree`; `plan` no body → 400) e `seed.go`
      (`entity.NewTenant("Demo Company", "demo", entity.PlanFree)`). Cobertura: `TestAdminTenantHTTP`
      (400 com `plan` presente; criado com `plan=free`), `TestTenantPlatform`, integração
      `TestAdminTenantSeed` (demo seedado `free` + `GetPlanLimits(PlanFree)`).
- [ ] **3. Tenant inativo bloqueia login, webhooks e envios.** Atendido por
      `internal/api/middleware/active_tenant.go`, `internal/application/service/auth.go` (login 403
      `Tenant is inactive`, refresh 403 `Tenant is inactive` — `auth.go:178`, asserido em `auth_test.go:75-79`; 401 só para refresh inválido), `internal/api/handlers/webhook.go` (403 sem processar),
      `MessageService.Send`/`SendDirect` (403 sem persistir) e `internal/outbound/worker.go`
      (`blockPending`/`HandleDeadLetter`: `failed` com `blocked_by=tenant_inactive`, sender não
      chamado); reativar restaura. Cobertura: `TestTenantAuth`
      (`internal/application/service/auth_test.go`), `TestActiveTenant`
      (`internal/api/middleware/active_tenant_test.go`), `TestTenantWebhookChain` (integração,
      `cmd/server/tenant_webhooks_test.go`), `TestTenantSend`
      (`internal/application/service/message_test.go`), `TestTenantWorker*` (4 testes,
      `internal/outbound/tenant_worker_test.go`).
- [ ] **4. `super_admin` cria o `owner` de um tenant; o `owner` cria usuários `admin`, `supervisor` e
      `agent` do seu tenant.** A issue admite "convite ou senha inicial"; a decisão aprovada da spec
      05 (`spec-05-platform-owner-provisioning.md:12`) **exclui o convite**: o `super_admin` cria o
      owner com senha inicial definida por ele (mín. 8, exigida pelo binding em
      `internal/api/handlers/platform_owner.go:17`). Atendido por `platform_owner.go` (4 rotas),
      `UserService.CreateOwnerForTenant/ResetOwnerPassword/SetOwnerStatus`, `FindOwnerByTenant`,
      migration `00024`; `owner` tem wildcard `*` em `SystemRolePermissions` e cria
      `admin|supervisor|agent` (`internal/api/handlers/user.go` + `service/user.go`). Cobertura:
      `TestPlatformOwner` (handler), `TestOwnerService` (service: criação, e-mail normalizado, hash
      bcrypt, login, reset, status), `TestTenantUserCreate`/`TestTenantUsersHTTP` (owner cria os 3
      papéis), integração `TestOwnerRepository` (índice único parcial) e `TestMigration00024Owner`;
      e2e `web/admin/e2e/tenants-owner.spec.ts` (5 testes: criar owner, 409 e-mail em uso, 409 owner
      existente, redefinir senha, desativar/reativar).
- [ ] **5. `admin` não cria, edita, desativa nem altera o perfil do `owner`.** Atendido pelas guardas
      da spec 04 em `internal/api/handlers/user.go` e `internal/application/service/user.go` (e-mail
      único global case-insensitive via `FindByEmail` + `email_lock.go`). Cobertura:
      `TestTenantUserWrites` (`PUT/DELETE` em owner → 403; papel `owner`/`super_admin` via `/users` →
      400), `TestTenantUsersHTTP`, `TestUserService_Update_RejectedProfileLeavesStatusUnchanged`,
      `TestTenantLookup`.
- [ ] **6. Usuário de tenant recebe 403 nas rotas de `super_admin`; `admin` de um tenant recebe 404
      para recursos de outro tenant.** Atendido por `RequireRole(super_admin)` +
      `RequirePlatformScope()` no grupo `platform` e por `RequireTenantUser()` nas rotas de tenant;
      escopo por `tenant_id` da sessão preservado (cross-tenant 404). Cobertura: `TestPlatformScopes`
      (matriz de escopos em `internal/api/middleware/tenant_scope_test.go`), integração
      `TestPlatformHTTP` (`cmd/server/platform_integration_test.go`: tabela real de rotas, 403 do
      `super_admin` em rotas de tenant, WebSocket, observability), `TestUserHandler_Get_WrongTenant`,
      `TestUserService_GetByTenantAndID_CrossTenant`/`TestUserService_UpdateForTenant_CrossTenantDenied`/
      `TestUserService_DeleteForTenant_CrossTenantDenied`, `TestMessageList_OtherTenantConversation_ReturnsError`;
      e2e `web/admin/e2e/tenants-gating.spec.ts` (8 casos: tenant sem menu e negado em `/tenants` e
      `/observability` sem chamadas de API; `super_admin` redirecionado de rota de tenant para
      `/tenants`).
- [ ] **7. `/observability` exige `super_admin`.** Atendido pelo grupo `platform` de
      `cmd/server/main.go` + agregação com `TenantID == ""` em `observability_repo.go`; na UI,
      `/observability` passa a `PLATFORM_ONLY_ROUTES` (`rbac.ts`, `nav-config.ts`) e
      `channel-logs-viewer.tsx` não chama `/channels` para `super_admin`. Cobertura:
      `TestPlatformScopes`, `TestPlatformHTTP`, integração `TestPlatformObservability`; e2e
      `web/admin/e2e/observability.spec.ts` (3 testes como `super_admin`) +
      `tenants-gating.spec.ts` (`super_admin` em `/observability` sem chamadas de API de tenant;
      tenant negado sem chamar `/observability`).
- [ ] **8. Testes unitários e de integração cross-tenant passam; `go vet ./...`, `go build ./...`,
      `make test` e `npx tsc --noEmit` passam.** Ver "Verificação (específica)": comandos exatos e
      o que cada um cobre. No Windows local, `go test ./...` fica verde descontadas as **3 falhas
      pré-existentes** (`TestDescarteSaiNoLog`, `TestInferMimeType`,
      `TestLocalClient_Upload_InvalidDirectory` — baseline `upstream/main`). `make test`
      (`Makefile:31` = `go test -v ./...`, sem `-race`) é **local apenas** e **não** é o CI; o
      equivalente integral no CI é o job `backend` (`.github/workflows/ci.yml:31-32`:
      `go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS). Resultado efetivo de cada check é
      registrado na **F3d** (ver seção própria).

## Adaptações e resoluções de conflito (revisadas e aprovadas — código não alterado)
1. **main.go — rate limiter**: `registerAccessGroups` recebe `apiRateLimiter` (não `rateLimiter`),
   preservando o cap por tenant do upstream #146; `rateLimiter` geral segue em login/webhooks.
2. **main.go — wiring de IA**: `registerAIRoutes(protected, deps.authMiddleware, deps.aiHandler,
   deps.botHandler)` chamado dentro de `registerTenantRoutes` (igual ao fork `a7b623ed`), no lugar
   do bloco inline de rotas de IA.
3. **message.go — ordem dos checks em `Send()`**: tenant inativo (#34 `s.access.Require`, 403) →
   canal desconectado (#160, 409) → `validateOutboundAttachments` (#9).
4. **worker.go**: `blockPending` (#34/#32) e `HandleDeadLetter` (#160, com `return
   w.recordFailure(...)` no ramo de campanha) coexistem como funções independentes.

Revisão final das adaptações pelo `revisor-pleno` (itens 1–8): **APROVADO** (o único REJECTED da
revisão foi o PR 6). Upstream #146/#160/#161 verificados vivos no topo da cadeia. Nenhum revert.

## Verificação (específica)
Comandos e o que cada um cobre (specs 01–06 do fork, em
`docs/superpowers/2026-12-19-224547-super-admin-tenants/` no branch):

- **Build/vet**: `go vet ./...` e `go build ./...` — limpos.
- **Go unitário (por área tocada)**:
  - `go test ./internal/domain/entity -run 'TestPlatformRole' -count=1` — `super_admin` fora de
    `SystemRoleNames`/`SystemRolePermissions`, serialização `role`/`tenant_id:""`.
  - `go test ./internal/api/middleware -run 'TestPlatformScopes|TestActiveTenant' -count=1` — matriz
    403/204 de escopo (tenant × plataforma) e bloqueio de tenant inativo.
  - `go test ./internal/api/handlers -run 'TestAdminTenantHTTP|TestPlatformOwner|TestTenantUsersHTTP|TestUserHandler|TestTenantHandler' -count=1`
    — CRUD de tenants, owner (4 rotas), guardas de papéis de `/users`, isolamento do handler de tenant.
  - `go test ./internal/application/service -run 'TestOwnerService|TestTenantPlatform|TestTenantPlatformValidation|TestTenantAuth|TestTenantSend|TestUserService_|TestTenantUserCreate|TestTenantUserWrites|TestTenantLookup' -count=1`
    — regras de owner, `plan=free`, bloqueio de tenant inativo (auth/send), papéis e e-mail único global.
  - `go test ./internal/outbound -run 'TestTenantWorker' -count=1` — worker com tenant inativo
    (`blocked_by=tenant_inactive`), isolamento de canal e progresso da entrega.
- **Suíte Go completa no Windows local**:
  - `go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...`
    — verde; os 3 testes excluídos são as falhas **pré-existentes** de Windows confirmadas na
    baseline `upstream/main` .
  - `go test ./...` sem filtro reproduz exatamente essas 3 falhas (nenhuma nova).
  - `make test` (`Makefile:31` = `go test -v ./...`, sem `-race`) é **local apenas**; no Windows
    carrega as mesmas 3 falhas de ambiente. O CI **não** roda `make test`: o equivalente integral
    é o job `backend` (`.github/workflows/ci.yml:31-32`: `go test -race -count=1 ./...`, Linux,
    suíte completa sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS), confirmado no PR após a abertura (não é pré-requisito da F4).
- **Integração (Postgres, tag `integration`) — job `migrations` do CI**:
  - `go test -tags=integration -count=1 ./internal/infrastructure/database/...` — cobre
    `TestAdminTenantSeed`, `TestAdminTenantDB`, `TestOwnerRepository`, `TestPlatformUserRepository*`
    (5), `TestPlatformSeed*` (5), `TestMigration00023Platform`, `TestMigration00024Owner` e
    `TestPlatformObservability` (observability em escopo de plataforma).
  - **`cmd/server` (tag `integration`) — fora do CI** (o job `migrations`, `ci.yml:38-69`, roda só
    `./internal/infrastructure/database/...`): executar localmente na branch
    `go test -tags=integration -count=1 ./cmd/server -run '^(TestPlatformHTTP|TestTenantWebhookChain)$'`
    e registrar o resultado na F3d.
    - `TestPlatformHTTP` (`cmd/server/platform_integration_test.go`) exige Postgres **descartável**
      em `127.0.0.1` com banco `linktor_track_a_test` via env `LINKTOR_DATABASE_HOST=127.0.0.1`,
      `LINKTOR_DATABASE_PORT`, `LINKTOR_DATABASE_DATABASE=linktor_track_a_test`,
      `LINKTOR_DATABASE_USER`, `LINKTOR_DATABASE_PASSWORD`: a linha 62 executa
      `DROP SCHEMA public CASCADE; CREATE SCHEMA public` — **jamais** apontar para banco
      compartilhado, de desenvolvimento ou produção.
    - `TestTenantWebhookChain` (`cmd/server/tenant_webhooks_test.go`) exige Redis em
      `127.0.0.1:$TRACK_C_REDIS_PORT` (env `TRACK_C_REDIS_PORT`).
- **Admin**:
  - `cd web/admin; npx tsc --noEmit` — limpo (inclui `e2e/**/*.ts`).
  - `cd web/admin; npm run build` **local** com `NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'` e
    `NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'` — limpo; **exigido na branch** porque o
    CI **não** roda `npm run build` (o job `admin`, `.github/workflows/ci.yml:71-106`, roda
    `npx tsc --noEmit` + `npx playwright test`). **Atenção (F3a/prints)**: o build usado para a captura dos prints deve apontar para `http://127.0.0.1:8081/api/v1` (página em `http://127.0.0.1:3000` + API no mesmo site) — com `localhost` o cookie `SameSite=Lax` não é enviado (cross-site) e o login falha.
  - `cd web/admin; npx playwright test e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts e2e/observability.spec.ts --reporter=list`
    — 22 testes (6 + 5 + 8 + 3), cobrindo os critérios 1, 4, 6 e 7 na UI; **gate local antes da F4**.
  - `cd web/admin; npx playwright test` — suíte completa no CI (job `admin`); o CI dispara em
    `pull_request` para `main` (`.github/workflows/ci.yml:7-8`), ou seja, só **após** a abertura do
    PR — o CI não é pré-condição da F4; conferência no PR antes de aprovação/merge.
  - Lint: dispensado — `web/admin` não tem config/script de lint (waiver da spec 06, registrado em
    `plano-admin-ui-tenants.md`); `tsc`/`build` não executam lint.
- **Swagger**: `docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml` regenerados com as rotas de
  tenants/owner.
- **Docs de env novas (`SEED_SUPER_ADMIN_EMAIL`, `SEED_SUPER_ADMIN_PASSWORD`)**: `git grep` na
  branch mostra as variáveis fora de `seed.go`/testes apenas nos docs do fork rastreados em
  `docs/superpowers/2026-12-19-224547-super-admin-tenants/` (`spec-01-platform-super-admin.md:43`,
  `plano-platform-super-admin.md`, `plano-tenant-management-api.md`); o override local
  `docker-compose.override.yml:33-34` (não rastreado pelo git — não aparece em `git grep`) já repassa
  ao container — `.env.example`, README (instalação)
  e `web/docs/docs/implantar/configuracao.md` **não** foram atualizados no port. Pendência
  obrigatória da F3a (`CONTRIBUTING.md:77`), verificada por `git grep -n "SEED_SUPER_ADMIN_EMAIL"
  .env.example README.md web/docs/docs/implantar/configuracao.md` (3 arquivos com ocorrência).

### Resultado efetivo dos checks (F3d — a registrar)
A F3d (verificação final por branch do fluxo) executa os comandos acima **nesta branch** e registra
o resultado real de cada um (exit/contagem/`PASS`/`FAIL`), com comparação explícita das 3 falhas de
Windows contra a baseline `upstream/main`, incluindo a integração local de `cmd/server`
(`go test -tags=integration -count=1 ./cmd/server -run '^(TestPlatformHTTP|TestTenantWebhookChain)$'`)
em Postgres **descartável** (a linha 62 de `platform_integration_test.go` faz
`DROP SCHEMA public CASCADE`) e Redis em `TRACK_C_REDIS_PORT`. O `pr-04.md` só mantém itens `[x]`
cujo resultado efetivo confirme o declarado; qualquer divergência é corrigida antes da abertura do
PR (F4) e o body é ajustado. Não declarar “`make test` passa” localmente: no Windows vale a ressalva
dos 3 skips; `make test` (`go test -v ./...`) é local e **não** é o CI — o equivalente integral é o
job `backend` do CI (`go test -race -count=1 ./...`, Linux).

## Evidência visual (obrigatória — CONTRIBUTING.md:76)
- **Regra**: `CONTRIBUTING.md:76` — "Mudança visual no admin: inclua print ou gif." O PR 4 é
  **visual**: cria a tela `/tenants` (listar/criar/editar/inativar + seção do owner) e altera
  navegação/RBAC do admin. A omissão do PR 4 na enumeração da spec do fluxo §7 (Entregáveis), item 5 (prints
  dos PRs 5, 10, 11, 12, 13, 14) **não isenta** a regra — o print do PR 4 é obrigatório.
- **F3a (captura + commit)**: com o branch `feat/super-admin-tenants-upstream` buildado, subir o
  admin com a API em `127.0.0.1:8081` e logar via `http://127.0.0.1:3000` (spec do fluxo §2 —
  `localhost:3000` é cross-site e bloqueia o cookie `SameSite=Lax`) com as credenciais de plataforma
  do ambiente de prints (`SEED_SUPER_ADMIN_EMAIL`/`SEED_SUPER_ADMIN_PASSWORD`, demo
  `superadmin@demo.com`/`superadmin123`). Capturar:
  - `docs/screenshots/tenants-list.png` (**obrigatório**): tela `/tenants` com a listagem paginada
    (colunas nome/slug/plano/status/criado em/ações, filtro, busca e "Novo tenant");
  - `docs/screenshots/tenants-owner.png`: diálogo de edição do tenant com a seção **Owner**
    (owner existente com ações redefinir senha/desativar, ou formulário de criação do owner).
  Commitar os arquivos em `docs/screenshots/` na branch (pass de prints bottom-up da F3a).
- **F4 (referência no body)**: `pr-04.md` referencia os prints na seção `## Print` com **URL
  absoluta do fork** (cross-repo; link relativo não renderizaria até o merge):
  `https://raw.githubusercontent.com/LeonardoDiasRR/linktor/feat/super-admin-tenants-upstream/docs/screenshots/tenants-list.png`
  e `.../tenants-owner.png`; conferir a renderização no PR aberto, antes da aprovação/merge.

## Dependências (alinhadas ao body `pr-04.md`)
- **Depende de**: PR 1 (#163 — múltiplos anexos; `feat/multi-attachments-upstream`), PR 2 (#165 —
  inferência multimodal custom; `feat/ai-multimodal-custom-upstream`) e PR 3 (#162 — envio inline de
  mídia; `feat/ai-inline-media-upstream`) — **mergeados antes** (cadeia empilhada
  `1→2→3→4→6→7→8→9→10→11→12→13→14`, PR 5 no topo; merge por squash em ordem, base `main`). O PR 4
  adapta o wiring em `cmd/server/main.go` (rate limiter por tenant do #146 e `registerAIRoutes`) e a
  ordem de checks em `message.go`/`worker.go` (#160/#34); independente por arquivo dos PRs 1–3 além
  desse wiring.
- **Dependência de saída**: o PR 6 (`feat/bot-output-defaults-upstream`, issue #168) é empilhado
  sobre este branch; os PRs 10–14 (UI de tenants/owner) também descendem dele.

## Pendente
- **F3a**: commit deste plano em
  `docs/superpowers/2026-12-19-224547-super-admin-tenants/plano-port-super-admin-tenants.md`
  (nome distinto; preserva os `plano-*.md`/`spec-*.md` originais do fork já no branch);
  **emendar a mensagem do commit `729fd37b`** (`git commit --amend -s`, mantendo DCO) para trocar
  "owner do tenant (convite/senha inicial)" por "senha inicial" (sem "convite" — spec 05 + body
  excluem convite);
  captura + commit dos prints (`docs/screenshots/tenants-list.png`, `docs/screenshots/tenants-owner.png`);
  documentar as variáveis novas `SEED_SUPER_ADMIN_EMAIL`/`SEED_SUPER_ADMIN_PASSWORD` em
  `.env.example`, na seção de instalação do README e em `web/docs/docs/implantar/configuracao.md`
  (`CONTRIBUTING.md:77`; hoje ausentes na branch) no mesmo commit de docs da F3a; rebase dos branches
  acima e force-push (inclui o amend).
- **F3d**: rodar os checks da seção Verificação nesta branch e registrar o resultado efetivo
  (build/vet/test com os 3 skips comparados à baseline `upstream/main`, `make test` local ×
  `go test -race -count=1 ./...` no CI, tsc, `npm run build` local, e2e local, integração DB do job
  `migrations` e integração `cmd/server` local
  `go test -tags=integration -count=1 ./cmd/server -run '^(TestPlatformHTTP|TestTenantWebhookChain)$'`
  com Postgres **descartável** — `platform_integration_test.go:62` faz `DROP SCHEMA public CASCADE` —
  e Redis em `TRACK_C_REDIS_PORT`); atualizar `pr-04.md` se algum resultado divergir (itens do
  checklist só ficam `[x]` após confirmação efetiva).
- **F4**: criação do PR com body `pr-04.md` (referência aos prints e à issue #164) **após** os checks
  locais (incluindo E2E e `npm run build`); o CI (`pull_request` → `main`, `ci.yml:7-8`) só roda
  depois da abertura do PR — conferir os jobs `backend`, `migrations`, `admin` e `docs` verdes no PR
  antes de aprovação/merge (o CI não é pré-condição da F4).

## PR
Body: `pr-bodies/pr-04.md` (checklist honesto — itens de F3d/CI/prints desmarcados até verificação
efetiva; 3 skips autorizados + baseline `upstream/main`; sem "convite"; prints referenciados) · Specs
e planos originais do fork (no branch):
`docs/superpowers/2026-12-19-224547-super-admin-tenants/{spec-01..06}-*.md` e
`plano-*.md` · Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`
(cópia acessível).
