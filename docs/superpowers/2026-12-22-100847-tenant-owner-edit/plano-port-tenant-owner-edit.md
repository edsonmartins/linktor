# Plano — PR 12: Edição de nome e e-mail do owner do tenant

Branch: `feat/tenant-owner-edit-upstream` (posição 11 da cadeia; empilhado sobre `feat/ui-tenant-to-organization-upstream`, PR 11) · Issue upstream: **#172** · Origem: pick `8f1cf42d` (ID histórico do merge do PR #59 do fork)

## Por quê
O `super_admin` cria o `owner` do tenant (PR 4 — issue #164), mas depois de criado não há como corrigir nome ou e-mail; o e-mail é a identidade de login do owner — um erro de digitação trava o acesso do dono da empresa e o único caminho é SQL direto.

## O que muda
1. **API**: `PUT /api/v1/admin/tenants/:id/owner` com DTO `UpdatePlatformOwnerRequest` (`name`/`email` obrigatórios, e-mail `email`) e guardas herdadas das rotas de owner existentes (`Authenticate` + `RequireRole("super_admin")` + `RequirePlatformScope`, via `registerOwnerRoutes`; `cmd/server/main.go` não muda). Resposta `200` com `UserResponse` (sem hash); `400` validação/JSON malformado; `401`; `403`; `404 TENANT_NOT_FOUND`/`USER_NOT_FOUND`; `409 "Email already in use"`. Swagger regenerado (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`).
2. **Service/repo**: `UserService.UpdateOwnerForTenant` (reaproveita `GetOwnerForTenant`; nome com trim; e-mail `lower(trim(...))`); `UserRepository.UpdateProfileNameEmail` com unicidade global na mesma transação sob `lockEmail` (`SELECT EXISTS(SELECT 1 FROM users WHERE LOWER(email) = $1 AND id <> $2)` — cobre outros tenants, usuário de plataforma e duplicados legados) e `UPDATE users SET name=$3, email=$4, updated_at=now() WHERE id=$1 AND tenant_id=$2` estrito (nunca casa `tenant_id IS NULL`).
3. **Admin UI**: botão **Editar** (`Pencil`, `tCommon('edit')`) + dialog na seção Owner do modal "Editar tenant" (`owner-section.tsx`), campos pré-preenchidos, validação client-side (nome trim não vazio → `errors.nameRequired`; regex de e-mail → `errors.emailInvalid`), erros 400/403/404/409 mapeados por `ownerErrorMessage` (incl. `emailInUse`), `updateMutation` com `setQueryData(ownerKey, updated)` + toast `updated`, i18n pt-BR/en/es (`tenants.owner.editTitle`, `tenants.owner.updated`). Sem e2e/componente novo (spec do fork: "Frontend sem harness novo").

Sem adaptações de conflito: pick limpo (19 arquivos: backend + admin + Swagger + docs/superpowers). Só os 3 locales auto-mergeiam com o PR 11/PR 10; as chaves novas (`editTitle`, `updated`) são idênticas às do fork. Nenhum revert de #146/#160/#161.

## Critérios de aceite da issue #172 (mapeamento explícito)
- [ ] **`super_admin` altera nome e e-mail do owner de um tenant pela API e pela UI.**
  → API: rota PUT + DTO + `UpdateOwnerForTenant`; `TestPlatformOwner` (PUT 200 com nome/e-mail normalizados e `UserResponse`) e `TestOwnerService` (campos alterados, role/status/password_hash intocados). UI: botão Editar + dialog em `owner-section.tsx` (`tenantsApi.updateOwner` → `setQueryData(ownerKey, updated)`); `npx tsc --noEmit --incremental false`, `npm run build` e probes; verificação manual (fork; reexecutada no port em F3a junto ao print).
- [ ] **E-mail duplicado (global) → 409, sem persistência parcial.**
  → `UpdateProfileNameEmail` adquire `lockEmail` e checa `EXISTS(... LOWER(email) = key AND id <> $2)` na mesma transação, antes do UPDATE. Coberto em: `TestOwnerService` (e-mail de outro tenant `TAKEN@test.org` e duplicado legado → 409; manter o próprio e-mail → permitido); `TestPlatformOwner` (409 para e-mail de admin do tenant e do super_admin, case-insensitive); `TestOwnerRepository_UpdateProfileNameEmail` (outro tenant, usuário de plataforma, duplicado legado inserido por SQL → 409; `FindByID` após os conflitos confirma nome/e-mail anteriores — sem persistência parcial; corrida sob `lockEmail`: uma vence, a outra → 409, `count(*) WHERE LOWER(email)=key` = 1).
- [ ] **Usuário de tenant (não `super_admin`) → 403/404 conforme as guardas existentes.**
  → Rota montada no grupo já protegido (`PlatformOwnerHandler.Register` dentro de `registerOwnerRoutes`; `main.go` inalterado). `TestPlatformOwner` exercita a cadeia real de middleware com JWTs de logins reais: sem token → 401; token de admin do tenant → 403; tenant malformado/inexistente → 404 `TENANT_NOT_FOUND`; tenant sem owner → 404 `USER_NOT_FOUND` ("Owner not found").
- [ ] **Testes de service, repositório (integração) e handler; Swagger atualizado.**
  → comandos exatos e o que cobrem na seção "Verificação"; Swagger nos 3 artefatos com probes (`put`, `UpdatePlatformOwnerRequest`, respostas 200/400/401/403/404/409/500, `UserResponse`, `BearerAuth`) e regeneração em pasta temporária reproduzindo o delta do owner (único diff residual é o drift pré-existente de `upstream/main`; ver "Port — Swagger").
- [ ] **`go vet ./...`, `go build ./...`, `make test` e `npx tsc --noEmit` passam.**
  → `go vet ./...` e `go build ./...` limpos; `go test ./...` local verde **exceto** as 3 falhas pré-existentes de Windows (nomeadas em "Exceções"); `make test` (`go test -v ./...`, sem `-race`) é alvo local e **não** é o que o CI executa; a suíte integral equivalente é o job `backend` do CI (`go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS), pendente até a abertura do PR; `npx tsc --noEmit` limpo. Atenção: `make test` **não** roda os testes de integração (ver "make test × integração").
- [ ] **Mudança visual documentada com print no PR.**
  → PR visual (admin UI): print em `docs/screenshots/` capturado no port em F3a; placeholder do body substituído pela URL absoluta do arquivo no branch do fork; renderização conferida no PR em F4 (ver "Evidência visual").

## Verificação (específica)
> Distinguir sempre: (a) verificado no **port** (branch `feat/tenant-owner-edit-upstream`); (b) verificado só no **fork** (PR #59); (c) reexecutado no port no pass de prints (F3a) / verificação por branch (F3d). O body registra somente o que foi efetivamente rodado; se a F3d divergir, o body é corrigido.

**Port — backend (unit/handler):**
- `go vet ./...` e `go build ./...` — exit 0, sem saída.
- `go test -count=1 -v ./internal/application/service -run '^TestOwnerService$'` — service (`internal/application/service/owner_test.go`, `TestOwnerService`): `UpdateOwnerForTenant` com tenant inexistente (404 `TENANT_NOT_FOUND`), tenant sem owner (404 `USER_NOT_FOUND`), nome em branco (400 validação), e-mail de outro tenant case-insensitive com espaços (409), e-mail livre (nome trim, e-mail normalizado, role/status/password_hash intocados), manter o próprio e-mail (permitido), duplicado legado (`FindByEmail` devolve o owner, mas o `EXISTS id <> $2` acusa → 409), login com o novo e-mail funciona e com o antigo falha; `UpdateProfileNameEmail` em usuário de plataforma (`tenantID ""`) → 404 e registro intacto.
- `go test -count=1 -v ./internal/api/handlers -run '^TestPlatformOwner$'` — handler (`internal/api/handlers/platform_owner_test.go`, `TestPlatformOwner`): contrato HTTP do PUT pela cadeia real de middleware (`Authenticate` + `RequireRole("super_admin")` + `RequirePlatformScope`) com JWTs de logins reais sobre mocks: 401 sem token; 403 admin de tenant; 404 `TENANT_NOT_FOUND` (id malformado e UUID inexistente); 404 `USER_NOT_FOUND` ("Owner not found"); 400 JSON malformado (`{`), body sem `name`, body sem `email`, nome em branco, e-mail inválido; 409 e-mail de admin do tenant e de super_admin; 200 com `name` trim, `email` normalizado, `role: owner`, `status: active`, sem `password`/`password_hash`/hash na resposta; manter o próprio e-mail → 200; GET reflete o novo e-mail; login com novo e-mail funciona e antigo → `InvalidCredentials`.

**Port — integração com PostgreSQL (`-tags=integration`):**
- `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestOwnerRepository_UpdateProfileNameEmail$'` — `internal/infrastructure/database/owner_repo_integration_test.go` (build tag `integration`): unicidade global (outro tenant, usuário de plataforma, duplicado legado inserido por SQL) → 409 "Email already in use"; após os conflitos `FindByID` confirma nome/e-mail anteriores (**sem persistência parcial**); update válido altera name/email/updated_at e preserva password_hash/role/status; usuário de outro tenant intacto; guarda de `tenant_id` (tenant errado, id ausente, usuário de plataforma, `tenantID ""`) → `USER_NOT_FOUND` e nenhuma linha alterada; corrida sob `lockEmail` (duas atualizações para o mesmo e-mail esperam o advisory lock, verificado em `pg_locks`; após commit exatamente uma vence e a outra → 409; `count(*) WHERE LOWER(email)=key` = 1).
- Execução local **pendente** de registro (F3d). Requer Postgres local **descartável/dedicado** (`LINKTOR_DATABASE_*`; `platformDB(t, 24)` cria um banco próprio por execução e o derruba no cleanup, migrando até 00024, com `SSLMode: disable`). Rodar **somente** esse teste (não a suíte integration inteira); preparar container exclusivo com o snippet PowerShell do plano original do fork, Global Constraints (preservado na mesma pasta) e derrubá-lo ao final; nunca apontar para banco compartilhado.

**make test × integração (Makefile:30-31):** `make test` executa `go test -v ./...` **sem** `-tags=integration` — o teste de integração do repositório **não** roda no `make test`. Ele roda pelo comando acima e, no CI, no job `migrations` (`go test -tags=integration -count=1 ./internal/infrastructure/database/...`, `.github/workflows/ci.yml`) contra Postgres com pgvector, **após a abertura do PR**. O CI **não** roda `make test`: o equivalente integral da suíte unit é o job `backend` (`go test -race -count=1 ./...`, Linux). Não apresentar `make test` como prova do teste de integração.

**Exceções de Windows (baseline `upstream/main`):** `go test ./...`/`make test` não ficam 100% verdes neste ambiente Windows por 3 falhas pré-existentes, reproduzidas idênticas em `upstream/main`: `TestDescarteSaiNoLog` (hang), `TestInferMimeType` (portabilidade de `mime.TypeByExtension`), `TestLocalClient_Upload_InvalidDirectory` (panic). Registrar sempre "`go test ./...` local verde descontadas essas 3 falhas pré-existentes; suíte integral (job `backend`: `go test -race -count=1 ./...`; job `migrations`: `-tags=integration`) no CI, executada após a abertura do PR (gatilho `pull_request` para `main`) — pendente de confirmação, não é pré-condição da F4". Nunca declarar "`make test` passa" irrestrito; o CI não roda `make test`.

**Port — Swagger:**
Regerar em pasta temporária para comparação, sem sujar o worktree. No PowerShell, `|` dentro de `--outputTypes` é lido como pipeline — usar `--outputTypes go,json,yaml` (ou os três comandos separados `--outputTypes go`, `--outputTypes json` e `--outputTypes yaml` do plano do fork); o basename da pasta de saída deve ser `docs` (senão o `docs.go` sai com outro `package`):

```powershell
$tmp = Join-Path $env:TEMP ("linktor-swagger-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path "$tmp/docs" | Out-Null
swag init -g cmd/server/main.go -o "$tmp/docs" --parseInternal --templateDelims '[[,]]' --outputTypes go,json,yaml
foreach ($f in 'docs.go','swagger.json','swagger.yaml') { git --no-pager diff --no-index --ignore-cr-at-eol -- "docs/$f" "$tmp/docs/$f" }
```

Diff esperado: **somente** o drift pré-existente de `upstream/main` — `409 CHANNEL_DISCONNECTED` em `POST /conversations/{id}/messages` (`internal/api/handlers/message.go:141`, anotado no #160 sem regenerar Swagger); o delta do owner (`put`, `UpdatePlatformOwnerRequest`, `UserResponse`, `BearerAuth`, respostas 200/400/401/403/404/409/500) reproduz exatamente os artefatos commitados. Não commitar a cópia temporária nem corrigir o drift (fora do escopo); remover `$tmp` ao final. Probes Node confirmam `/admin/tenants/{id}/owner` com `put`, `UpdatePlatformOwnerRequest`, `UserResponse`, `BearerAuth` e respostas 200/400/401/403/404/409/500; `go test ./docs` compila (pacote sem testes). Nunca editar Swagger gerado manualmente.

**Port — admin UI:**
- `cd web/admin; npx tsc --noEmit --incremental false` — exit 0, sem saída (`tsconfig.json` tem `incremental: true`; `--incremental false` evita `.tsbuildinfo`). O `web/admin/package.json` não tem script/dependência de lint; o critério de build/lint da spec (linha 95) foi substituído por `tsc` + `npm run build` (aprovado pelo usuário via agente principal).
- `cd web/admin; npm run build` — build do admin ok. O job `admin` do CI (`.github/workflows/ci.yml:71-106`) roda `npx tsc --noEmit` + `npx playwright test` e **não** roda `npm run build`; o build é exigido localmente na branch antes da F4.
- Probes Node (sem escrita) em `owner-section.tsx`/locales: botão Editar (`Pencil`, `tCommon('edit')`), dialog `editTitle`, inputs `owner-edit-name`/`owner-edit-email` pré-preenchidos na abertura, validação client-side (nome trim → `errors.nameRequired`; regex de e-mail → `errors.emailInvalid`), Cancelar fecha sem mutar, salvar desabilitado durante `isPending`, `updateMutation` chama `tenantsApi.updateOwner`, `onSuccess` faz `setQueryData(ownerKey, updated)` + toast `updated`, `onError` via `ownerErrorMessage` (400/403/404/409, incl. `emailInUse`), `meta.skipGlobalError`; chaves `tenants.owner.editTitle`/`updated` em pt-BR/en/es.
- Sem teste de componente/e2e novo para o dialog (spec do fork: "Frontend sem harness novo"; o commit não toca `web/admin/e2e`). A verificação funcional da UI é manual.
- E2E local (antes da F4, na branch): `cd web/admin; npx playwright test e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts` — cobre os fluxos de tenants/owner com a UI alterada (o dialog novo é exercitado manualmente); **pendente** de execução. O CI só dispara após a abertura do PR (`pull_request` para `main`, `.github/workflows/ci.yml:7-8`) — não é pré-condição da F4; o job `admin` roda `npx tsc --noEmit` + `npx playwright test` (suíte completa) e é conferido depois da abertura, antes do merge/aprovação.

**Fork (PR #59) — não reexecutado no port:**
- Verificação manual da UI em stack isolada: edição reflete na seção; 409 exibido; cancelar não persiste; login do owner com o novo e-mail funciona (login busca por e-mail global).

**Port — F3a (pass de prints) — reexecutar no port:**
- Repetir a verificação manual da UI no port (stack isolada; login via `http://127.0.0.1:3000`; credenciais demo conforme spec do fluxo) e capturar o print do dialog de edição.

## Evidência visual (CONTRIBUTING.md:76)
PR visual (admin UI): exige print em `docs/screenshots/` referenciado no body.
1. Em F3a, capturar o dialog de edição do owner no port e commitar o arquivo em `docs/screenshots/` no branch (`docs/screenshots/tenant-owner-edit.png`).
2. Substituir no body `pr-bodies/pr-12.md` o placeholder `[PRINT — dialog de edição do owner]` pela imagem com **URL absoluta** para o branch do fork — o caminho relativo não identifica o arquivo no fork antes do merge: `![Dialog de edição do owner](https://raw.githubusercontent.com/LeonardoDiasRR/linktor/feat/tenant-owner-edit-upstream/docs/screenshots/tenant-owner-edit.png)`. O placeholder não pode sobrar no PR aberto.
3. Em F4, após `gh pr create`, abrir o PR e **conferir a renderização do body**: a imagem do print (URL absoluta para `LeonardoDiasRR/linktor`, branch `feat/tenant-owner-edit-upstream`, arquivo `docs/screenshots/tenant-owner-edit.png`) resolve/renderiza e o checklist aparece como esperado.

## Dependências (alinhadas ao body pr-12.md)
- **Depende de**: PR 11 — issue **#173** (UI exibe Organização em vez de Tenant; branch `feat/ui-tenant-to-organization-upstream`) — mergeado antes; este branch está empilhado diretamente sobre ele.
- Na cadeia (1→2→3→4→6→7→8→9→10→11→12→13→14): PRs 1–4 e 6–10 estão abaixo de PR 11 (destaque: PR 4 — issue **#164** — gestão de tenants/`super_admin`, que criou a seção Owner e as rotas). PR 5 fica no topo (não é dependência).
- #173 e #164 são **issues abertas** (nenhum PR da série está mergeado ainda); o PR 12 é o **11º da cadeia** (posição 11) e só é mergeado depois dos PRs 1–4 e 6–11.
- Spec/plano originais do fork no branch (preservados): `docs/superpowers/2026-12-22-100847-tenant-owner-edit/spec-tenant-owner-edit.md` e `plano-tenant-owner-edit.md`; plano de port (a commitar na F3a): `docs/superpowers/2026-12-22-100847-tenant-owner-edit/plano-port-tenant-owner-edit.md` (nome distinto; nunca sobrescrever o original).
- Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia temp; original no branch local `spec/port-workflow`).

## Pendente
- **Print**: placeholder no body → capturar, commitar `docs/screenshots/tenant-owner-edit.png` e substituir pela URL absoluta (F3a); conferir renderização no PR (F4).
- Verificações pendentes (registrar o resultado real no body): teste de integração `-tags=integration` em Postgres descartável local (F3d); E2E local dos specs de tenants antes da F4; confirmação no CI (jobs `backend`/`migrations`/`admin`) **após a abertura do PR** — o CI não é pré-condição da F4.
- Pass de docs: commitar este plano de port em `docs/superpowers/2026-12-22-100847-tenant-owner-edit/plano-port-tenant-owner-edit.md` (nome distinto; preservar `plano-tenant-owner-edit.md` e `spec-tenant-owner-edit.md` originais do fork) e criação do PR (F4).

## PR
Body: `pr-bodies/pr-12.md` (checklist honesto: checks locais feitos `[x]` vs CI/integração/E2E local/print pendentes `[ ]`; exceções de Windows; integração fora do `make test`) · Dependências: PR 11 (#173; `feat/ui-tenant-to-organization-upstream`) + PR 4 (#164) na stack · Evidência visual: print do dialog de edição em `docs/screenshots/tenant-owner-edit.png` (URL absoluta no body, F3a) · Plano de port: `docs/superpowers/2026-12-22-100847-tenant-owner-edit/plano-port-tenant-owner-edit.md`.
