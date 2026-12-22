# UI: "Tenant" → "Organização" — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Exibir "Organização" (pt-BR), "Organization" (en) e "Organización" (es) em toda a UI do admin (`web/admin`) onde hoje se lê "Tenant" referindo-se a um tenant Linktor, sem mudar rotas, API, chaves i18n nem identificadores.

**Architecture:** Mudança de valores em 26 chaves de cada um dos três locales (`web/admin/src/i18n/locales/{pt-BR,en,es}.json`) e alinhamento das asserções de texto em três specs e2e (que rodam em `en`). Nenhum `.tsx` muda: toda a UI do admin lê os textos dos locales via `useTranslations`/next-intl. A exceção `channels.config.teamsTenantId*` (Azure AD/Teams) fica intacta. A Task 2 (`en.json`) é a única dependência das tasks de e2e; `pt-BR.json` e `es.json` são independentes.

**Tech Stack:** Next.js 16 + React 19 + TypeScript + next-intl (`web/admin`); Playwright (`@playwright/test`); JSON UTF-8 sem BOM, CRLF.

## Global Constraints

- **Só texto exibido muda:** chaves i18n, rotas (`/tenants`, `/admin/tenants`), endpoints, tipos/identificadores TS (`Tenant`, `tenantsApi`, query keys) e ids de DOM (`#tenant-name`, `#tenant-slug`) NÃO mudam.
- **Exceção Azure AD/Teams:** `channels.config.teamsTenantId`, `channels.config.teamsTenantIdPlaceholder` e `channels.config.teamsTenantIdDesc` NÃO são renomeados (referem-se a tenant do Azure AD).
- **Traduções:** pt-BR "Organização", en "Organization", es "Organización", com gênero/número/plural corretos e frases naturais. As tabelas das Tasks 1–3 são a fonte da verdade dos valores.
- **Âncoras dos e2e preservadas:** `messageFailure.reasonAllowlist` mantém `Adicione-o` (pt-BR), `Add it under` (en) e `Agréguelo` (es) — `e2e/message-failure-detail.spec.ts` asserta `/Adicione-o|Add it under|Agréguelo/i`.
- **e2e:** mudar apenas strings que casam com texto de UI nos 3 specs (`tenants.spec.ts`, `tenants-owner.spec.ts`, `tenants-gating.spec.ts`). Não mudar fixtures (`Tenant 01`, slug `tenant-01`), payloads `tenant_id`, ids `#tenant-*`, rotas, regex de API nem títulos de `describe`/`test`.
- **Fora de escopo:** `web/docs`, `web/landing`, backend, API.
- **Formato dos locales:** UTF-8 sem BOM, CRLF. Aplicar as edições com a ferramenta `edit` usando a linha exata da tabela (cada linha antiga ocorre exatamente 1 vez no arquivo); nunca reescrever o arquivo inteiro.
- **Sem lint de frontend:** `web/admin` não tem script `lint` nem config ESLint (`web/admin/package.json` só tem `dev`, `build`, `start`, `test:e2e:real`); o `make lint` da raiz roda só `golangci-lint` (Go). O gate do admin é `npx tsc --noEmit` (igual ao job `admin` em `.github/workflows/ci.yml`).
- **Playwright:** comandos a partir de `web/admin`, sempre com `-c playwright.local.config.ts` (`baseURL: 'http://localhost:3100'`, `webServer: undefined`; roda headed com `headless: false` e `slowMo: 700`). Subir manualmente **uma vez** no worktree isolado, a partir de `web/admin`: `npx next dev -p 3100`; é o único servidor, compartilhado por Setup, Tasks 4–6 e V5. `e2e/helpers.ts` fixa o cookie `locale=en`.
- **Commits:** só o controller commita, e apenas o arquivo da task, após o report do implementador e antes da revisão. Antes de cada commit, rodar `code-review-graph update` na raiz; se a ferramenta disser que o grafo foi construído em outra branch, rodar `code-review-graph build` (AGENTS.md).
- **Branch:** `feat/ui-tenant-to-organization` (já checked out; todo o trabalho nela).

## Inventário confirmado no código

Grep case-insensitive por `tenant` nos valores dos três locales retorna **29 valores por locale** (não 30): 26 a alterar + 3 excluídos. A spec citava `settings.brandConfigDesc` e `channels.teams.teamsTenantId*`; os caminhos reais no código são `vre.brandConfigDesc` e `channels.config.teamsTenantId*` (mesmos conceitos).

| Grupo | Chaves (caminho real) | Ação |
|---|---|---|
| VRE | `vre.brandConfigDesc` | alterar |
| Sidebar | `nav.tenants` | alterar |
| Sandbox (ambiente) | `environment.sandboxTooltip`, `environment.formDefaultHint` | alterar |
| Sandbox (allowlist) | `sandboxAllowlist.subtitle`, `sandboxAllowlist.channelScopeAll` | alterar |
| Página plataforma | `tenants.title`, `tenants.subtitle`, `tenants.newTenant`, `tenants.editTenant`, `tenants.deactivateTitle`, `tenants.deactivateConfirm`, `tenants.reactivateTitle`, `tenants.reactivateConfirm`, `tenants.empty`, `tenants.emptyHint`, `tenants.loadError`, `tenants.accessDeniedDescription`, `tenants.toast.created`, `tenants.toast.updated`, `tenants.toast.deactivated`, `tenants.toast.reactivated`, `tenants.form.errors.notFound`, `tenants.owner.noOwner`, `tenants.owner.errors.alreadyHasOwner` (19) | alterar |
| Falha de mensagem | `messageFailure.reasonAllowlist` | alterar |
| Teams / Azure AD | `channels.config.teamsTenantId`, `channels.config.teamsTenantIdPlaceholder`, `channels.config.teamsTenantIdDesc` | **não tocar** |

- Nenhum texto de UI hardcoded em `.tsx`: grep em `web/admin/src` por `Tenant` só acha comentários, tipos, ids e caminhos de API; todo texto visível vem dos locales.
- Sidebar: `web/admin/src/components/layout/sidebar.tsx` usa `href="/tenants"` (inalterado) e o rótulo de `nav.tenants`.
- Os três locales têm os mesmos 26 pares chave/valor alvo (verificado). Contagem total de chaves: `pt-BR.json` 2311, `en.json` 2306, `es.json` 2306 — divergência pré-existente, fora de escopo.
- Nenhum outro spec e2e asserta texto dessas chaves; única exceção é `e2e/message-failure-detail.spec.ts` (`Adicione-o|Add it under|Agréguelo`), preservada pelas traduções acima.
- As linhas `"tenants": {` (namespace) e `"tenants": "Organizações"` (chave da sidebar) contêm `tenant` no **nome da chave**, não no valor; o grep de regressão abaixo olha só valores (`:\s+".*tenant`), por isso não as acusa.

## File Structure

| Arquivo | Task | Responsabilidade |
|---|---|---|
| `web/admin/src/i18n/locales/pt-BR.json` | Task 1 | 26 valores pt-BR |
| `web/admin/src/i18n/locales/en.json` | Task 2 | 26 valores en (consumidos pelos e2e) |
| `web/admin/src/i18n/locales/es.json` | Task 3 | 26 valores es |
| `web/admin/e2e/tenants.spec.ts` | Task 4 | asserções en da página plataforma |
| `web/admin/e2e/tenants-owner.spec.ts` | Task 5 | asserções en do bloco owner |
| `web/admin/e2e/tenants-gating.spec.ts` | Task 6 | asserções en de heading e link da sidebar |

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] **S1: Confirmar branch e árvore limpa** (a partir da raiz)

Run: `git branch --show-current; git status --short`
Expected: `feat/ui-tenant-to-organization`; nenhuma modificação em arquivo rastreado (itens não rastreados pré-existentes `.tmp-genhash/` e `docs/superpowers/2026-12-18-183546-bot-custom-api-style/achados-rejeicao-13.md` não interferem).

- [ ] **S2: Registrar o base do diff** — SHA do commit que adiciona este plano (rodar logo após o commit do plano, antes da Task 1)

Run: `$env:BASE = git rev-parse --short HEAD; $env:BASE`
Expected: um SHA. Se a sessão do controller for nova depois, recupere com `git log --oneline -1 -- docs/superpowers/20261222-092219-ui-tenant-to-organization/plan-ui-tenant-to-organization.md` e redefina `$env:BASE`.

- [ ] **S3: Subir o dev server manual na porta 3100** (a partir de `web/admin`, no worktree isolado; manter rodando até o fim da execução)

Run (em background, a partir de `web/admin`): `npx next dev -p 3100`
Expected: `http://localhost:3100` responde (`Invoke-WebRequest http://localhost:3100 -UseBasicParsing | Select-Object -ExpandProperty StatusCode` → `200`). `playwright.local.config.ts` tem `webServer: undefined` e `baseURL: 'http://localhost:3100'`: o Playwright não sobe servidor; este servidor é compartilhado por Setup, Tasks 4–6 e V5.

- [ ] **S4: Baseline verde** (a partir de `web/admin`; servidor da S3 ativo em `http://localhost:3100`)

Run: `npx tsc --noEmit`
Expected: exit 0, sem saída.

Run: `npx playwright test -c playwright.local.config.ts e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts e2e/message-failure-detail.spec.ts`
Expected: `21 passed` (6 + 5 + 8 + 2). Se algo já falhar, registrar antes de despachar a Fase 1.

---

## Phase 1: Locales

> **Execution:** non-blocking — level 1 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 3 tasks, um subagente cada, despachadas conforme ficam disponíveis.

### Task 1: pt-BR — 26 valores de "tenant" para "organização"

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json:28,170,2290,2299,2312,2319,2340-2343,2370-2376,2379,2381-2384,2406,2413,2440,2452`

**Verify:** a partir da raiz: `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/pt-BR.json','utf8')); console.log('json ok')"` → `json ok`; `Select-String -Path web/admin/src/i18n/locales/pt-BR.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }` → sem saída; `(Select-String -Path web/admin/src/i18n/locales/pt-BR.json -Pattern 'teamsTenantId' -CaseSensitive:$false).Count` → `3`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão — rodando `code-review-graph update` na raiz antes do commit (AGENTS.md).

**Interfaces:**
- Consumes: nada.
- Produces: os 26 valores pt-BR da tabela abaixo em `web/admin/src/i18n/locales/pt-BR.json`, com todas as chaves preservadas.

- [ ] **Step 1: Baseline do probe**

Run (raiz): `(Select-String -Path web/admin/src/i18n/locales/pt-BR.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }).Count`
Expected: `26`.

- [ ] **Step 2: Aplicar as 26 edições**

Use a ferramenta `edit`: oldString = texto da coluna "Linha antiga" (sem as crases), newString = texto da coluna "Linha nova" (sem as crases). Cada linha antiga ocorre exatamente 1 vez no arquivo. Não tocar nas 3 linhas `teamsTenantId*` nem em qualquer outra linha.

| Chave | Linha antiga | Linha nova |
|---|---|---|
| `vre.brandConfigDesc` | `"brandConfigDesc": "Edite a identidade visual do tenant usada pelos templates da VRE."` | `"brandConfigDesc": "Edite a identidade visual da organização usada pelos templates da VRE."` |
| `nav.tenants` | `"tenants": "Tenants"` | `"tenants": "Organizações"` |
| `environment.sandboxTooltip` | `"sandboxTooltip": "Canal de teste: mensagens sintéticas de homologação. Entrega restrita à allowlist do tenant."` | `"sandboxTooltip": "Canal de teste: mensagens sintéticas de homologação. Entrega restrita à allowlist da organização."` |
| `environment.formDefaultHint` | `"formDefaultHint": "Imutável após a criação. Sandbox só entrega a destinatários na allowlist do tenant."` | `"formDefaultHint": "Imutável após a criação. Sandbox só entrega a destinatários na allowlist da organização."` |
| `sandboxAllowlist.subtitle` | `"subtitle": "Números autorizados a receber mensagens dos canais sandbox deste tenant. Só administradores editam."` | `"subtitle": "Números autorizados a receber mensagens dos canais sandbox desta organização. Só administradores editam."` |
| `sandboxAllowlist.channelScopeAll` | `"channelScopeAll": "Todos os canais sandbox do tenant"` | `"channelScopeAll": "Todos os canais sandbox da organização"` |
| `tenants.title` | `"title": "Tenants"` | `"title": "Organizações"` |
| `tenants.subtitle` | `"subtitle": "Gerencie os tenants da plataforma e seus owners."` | `"subtitle": "Gerencie as organizações da plataforma e seus owners."` |
| `tenants.newTenant` | `"newTenant": "Novo tenant"` | `"newTenant": "Nova organização"` |
| `tenants.editTenant` | `"editTenant": "Editar tenant"` | `"editTenant": "Editar organização"` |
| `tenants.deactivateTitle` | `"deactivateTitle": "Inativar tenant"` | `"deactivateTitle": "Inativar organização"` |
| `tenants.deactivateConfirm` | `"deactivateConfirm": "Inativar o tenant \"{name}\"? Os usuários perderão o acesso; nenhum dado é apagado."` | `"deactivateConfirm": "Inativar a organização \"{name}\"? Os usuários perderão o acesso; nenhum dado é apagado."` |
| `tenants.reactivateTitle` | `"reactivateTitle": "Reativar tenant"` | `"reactivateTitle": "Reativar organização"` |
| `tenants.reactivateConfirm` | `"reactivateConfirm": "Reativar o tenant \"{name}\"?"` | `"reactivateConfirm": "Reativar a organização \"{name}\"?"` |
| `tenants.empty` | `"empty": "Nenhum tenant encontrado"` | `"empty": "Nenhuma organização encontrada"` |
| `tenants.emptyHint` | `"emptyHint": "Crie o primeiro tenant para começar."` | `"emptyHint": "Crie a primeira organização para começar."` |
| `tenants.loadError` | `"loadError": "Não foi possível carregar os tenants."` | `"loadError": "Não foi possível carregar as organizações."` |
| `tenants.accessDeniedDescription` | `"accessDeniedDescription": "Você não tem permissão para gerenciar tenants."` | `"accessDeniedDescription": "Você não tem permissão para gerenciar organizações."` |
| `tenants.toast.created` | `"created": "Tenant criado"` | `"created": "Organização criada"` |
| `tenants.toast.updated` | `"updated": "Tenant atualizado"` | `"updated": "Organização atualizada"` |
| `tenants.toast.deactivated` | `"deactivated": "Tenant inativado"` | `"deactivated": "Organização inativada"` |
| `tenants.toast.reactivated` | `"reactivated": "Tenant reativado"` | `"reactivated": "Organização reativada"` |
| `tenants.form.errors.notFound` | `"notFound": "Tenant não encontrado"` | `"notFound": "Organização não encontrada"` |
| `tenants.owner.noOwner` | `"noOwner": "Este tenant ainda não tem owner"` | `"noOwner": "Esta organização ainda não tem owner"` |
| `tenants.owner.errors.alreadyHasOwner` | `"alreadyHasOwner": "Este tenant já tem um owner"` | `"alreadyHasOwner": "Esta organização já tem um owner"` |
| `messageFailure.reasonAllowlist` | `"reasonAllowlist": "O destinatário não está na allowlist de sandbox deste tenant. Adicione-o na Allowlist de Teste para permitir o envio."` | `"reasonAllowlist": "O destinatário não está na allowlist de sandbox desta organização. Adicione-o na Allowlist de Teste para permitir o envio."` |

- [ ] **Step 3: Verificar**

Run (raiz):
```powershell
node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/pt-BR.json','utf8')); console.log('json ok')"
Select-String -Path web/admin/src/i18n/locales/pt-BR.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }
(Select-String -Path web/admin/src/i18n/locales/pt-BR.json -Pattern 'teamsTenantId' -CaseSensitive:$false).Count
node -e "const j=JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/pt-BR.json','utf8')); console.log([j.nav.tenants,j.tenants.title,j.tenants.newTenant,j.tenants.empty,j.tenants.owner.noOwner,j.tenants.owner.errors.alreadyHasOwner,j.messageFailure.reasonAllowlist].join(' | '))"
```
Expected: `json ok`; nenhuma linha do `Select-String` filtrado; `3`; e a última linha `Organizações | Organizações | Nova organização | Nenhuma organização encontrada | Esta organização ainda não tem owner | Esta organização já tem um owner | O destinatário não está na allowlist de sandbox desta organização. Adicione-o na Allowlist de Teste para permitir o envio.`

### Task 2: en — 26 valores de "tenant" para "organization"

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json:28,170,2285,2294,2307,2314,2335-2338,2365-2371,2374,2376-2379,2401,2408,2435,2447`

**Verify:** a partir da raiz: `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/en.json','utf8')); console.log('json ok')"` → `json ok`; `Select-String -Path web/admin/src/i18n/locales/en.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }` → sem saída; `(Select-String -Path web/admin/src/i18n/locales/en.json -Pattern 'teamsTenantId' -CaseSensitive:$false).Count` → `3`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão — rodando `code-review-graph update` na raiz antes do commit (AGENTS.md).

**Interfaces:**
- Consumes: nada.
- Produces: os 26 valores en da tabela abaixo em `web/admin/src/i18n/locales/en.json`, com todas as chaves preservadas. As tasks 4–6 consomem estes valores como texto de UI: `tenants.title` = `Organizations`, `nav.tenants` = `Organizations`, `tenants.loadError` = `Could not load organizations.`, `tenants.empty` = `No organizations found`, `tenants.newTenant` = `New organization`, `tenants.editTenant` = `Edit organization`, `tenants.deactivateTitle` = `Deactivate organization`, `tenants.reactivateTitle` = `Reactivate organization`, `tenants.owner.noOwner` = `This organization has no owner yet`, `tenants.owner.errors.alreadyHasOwner` = `This organization already has an owner`.

- [ ] **Step 1: Baseline do probe**

Run (raiz): `(Select-String -Path web/admin/src/i18n/locales/en.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }).Count`
Expected: `26`.

- [ ] **Step 2: Aplicar as 26 edições**

Use a ferramenta `edit`: oldString = texto da coluna "Linha antiga" (sem as crases), newString = texto da coluna "Linha nova" (sem as crases). Cada linha antiga ocorre exatamente 1 vez no arquivo. Não tocar nas 3 linhas `teamsTenantId*` nem em qualquer outra linha.

| Chave | Linha antiga | Linha nova |
|---|---|---|
| `vre.brandConfigDesc` | `"brandConfigDesc": "Edit the tenant branding used by VRE templates."` | `"brandConfigDesc": "Edit the organization branding used by VRE templates."` |
| `nav.tenants` | `"tenants": "Tenants"` | `"tenants": "Organizations"` |
| `environment.sandboxTooltip` | `"sandboxTooltip": "Test channel: synthetic homologation messages. Delivery restricted to the tenant allowlist."` | `"sandboxTooltip": "Test channel: synthetic homologation messages. Delivery restricted to the organization allowlist."` |
| `environment.formDefaultHint` | `"formDefaultHint": "Immutable after creation. Sandbox only delivers to recipients on the tenant allowlist."` | `"formDefaultHint": "Immutable after creation. Sandbox only delivers to recipients on the organization allowlist."` |
| `sandboxAllowlist.subtitle` | `"subtitle": "Numbers allowed to receive messages from this tenant's sandbox channels. Admin-only."` | `"subtitle": "Numbers allowed to receive messages from this organization's sandbox channels. Admin-only."` |
| `sandboxAllowlist.channelScopeAll` | `"channelScopeAll": "All of the tenant's sandbox channels"` | `"channelScopeAll": "All of the organization's sandbox channels"` |
| `tenants.title` | `"title": "Tenants"` | `"title": "Organizations"` |
| `tenants.subtitle` | `"subtitle": "Manage platform tenants and their owners."` | `"subtitle": "Manage platform organizations and their owners."` |
| `tenants.newTenant` | `"newTenant": "New tenant"` | `"newTenant": "New organization"` |
| `tenants.editTenant` | `"editTenant": "Edit tenant"` | `"editTenant": "Edit organization"` |
| `tenants.deactivateTitle` | `"deactivateTitle": "Deactivate tenant"` | `"deactivateTitle": "Deactivate organization"` |
| `tenants.deactivateConfirm` | `"deactivateConfirm": "Deactivate tenant \"{name}\"? Its users will lose access; no data is deleted."` | `"deactivateConfirm": "Deactivate organization \"{name}\"? Its users will lose access; no data is deleted."` |
| `tenants.reactivateTitle` | `"reactivateTitle": "Reactivate tenant"` | `"reactivateTitle": "Reactivate organization"` |
| `tenants.reactivateConfirm` | `"reactivateConfirm": "Reactivate tenant \"{name}\"?"` | `"reactivateConfirm": "Reactivate organization \"{name}\"?"` |
| `tenants.empty` | `"empty": "No tenants found"` | `"empty": "No organizations found"` |
| `tenants.emptyHint` | `"emptyHint": "Create the first tenant to get started."` | `"emptyHint": "Create the first organization to get started."` |
| `tenants.loadError` | `"loadError": "Could not load tenants."` | `"loadError": "Could not load organizations."` |
| `tenants.accessDeniedDescription` | `"accessDeniedDescription": "You do not have permission to manage tenants."` | `"accessDeniedDescription": "You do not have permission to manage organizations."` |
| `tenants.toast.created` | `"created": "Tenant created"` | `"created": "Organization created"` |
| `tenants.toast.updated` | `"updated": "Tenant updated"` | `"updated": "Organization updated"` |
| `tenants.toast.deactivated` | `"deactivated": "Tenant deactivated"` | `"deactivated": "Organization deactivated"` |
| `tenants.toast.reactivated` | `"reactivated": "Tenant reactivated"` | `"reactivated": "Organization reactivated"` |
| `tenants.form.errors.notFound` | `"notFound": "Tenant not found"` | `"notFound": "Organization not found"` |
| `tenants.owner.noOwner` | `"noOwner": "This tenant has no owner yet"` | `"noOwner": "This organization has no owner yet"` |
| `tenants.owner.errors.alreadyHasOwner` | `"alreadyHasOwner": "This tenant already has an owner"` | `"alreadyHasOwner": "This organization already has an owner"` |
| `messageFailure.reasonAllowlist` | `"reasonAllowlist": "The recipient is not in this tenant's sandbox allowlist. Add it under Test Allowlist to allow the send."` | `"reasonAllowlist": "The recipient is not in this organization's sandbox allowlist. Add it under Test Allowlist to allow the send."` |

- [ ] **Step 3: Verificar**

Run (raiz):
```powershell
node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/en.json','utf8')); console.log('json ok')"
Select-String -Path web/admin/src/i18n/locales/en.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }
(Select-String -Path web/admin/src/i18n/locales/en.json -Pattern 'teamsTenantId' -CaseSensitive:$false).Count
node -e "const j=JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/en.json','utf8')); console.log([j.nav.tenants,j.tenants.title,j.tenants.newTenant,j.tenants.empty,j.tenants.owner.noOwner,j.tenants.owner.errors.alreadyHasOwner,j.messageFailure.reasonAllowlist].join(' | '))"
```
Expected: `json ok`; nenhuma linha do `Select-String` filtrado; `3`; e a última linha `Organizations | Organizations | New organization | No organizations found | This organization has no owner yet | This organization already has an owner | The recipient is not in this organization's sandbox allowlist. Add it under Test Allowlist to allow the send.`

### Task 3: es — 26 valores de "tenant" para "organización"

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json:28,169,2285,2294,2307,2314,2335-2338,2365-2371,2374,2376-2379,2401,2408,2435,2447`

**Verify:** a partir da raiz: `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/es.json','utf8')); console.log('json ok')"` → `json ok`; `Select-String -Path web/admin/src/i18n/locales/es.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }` → sem saída; `(Select-String -Path web/admin/src/i18n/locales/es.json -Pattern 'teamsTenantId' -CaseSensitive:$false).Count` → `3`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão — rodando `code-review-graph update` na raiz antes do commit (AGENTS.md).

**Interfaces:**
- Consumes: nada.
- Produces: os 26 valores es da tabela abaixo em `web/admin/src/i18n/locales/es.json`, com todas as chaves preservadas.

- [ ] **Step 1: Baseline do probe**

Run (raiz): `(Select-String -Path web/admin/src/i18n/locales/es.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }).Count`
Expected: `26`.

- [ ] **Step 2: Aplicar as 26 edições**

Use a ferramenta `edit`: oldString = texto da coluna "Linha antiga" (sem as crases), newString = texto da coluna "Linha nova" (sem as crases). Cada linha antiga ocorre exatamente 1 vez no arquivo. Não tocar nas 3 linhas `teamsTenantId*` nem em qualquer outra linha.

| Chave | Linha antiga | Linha nova |
|---|---|---|
| `vre.brandConfigDesc` | `"brandConfigDesc": "Edita la identidad de marca del tenant usada por las plantillas de VRE."` | `"brandConfigDesc": "Edita la identidad de marca de la organización usada por las plantillas de VRE."` |
| `nav.tenants` | `"tenants": "Tenants"` | `"tenants": "Organizaciones"` |
| `environment.sandboxTooltip` | `"sandboxTooltip": "Canal de prueba: mensajes sintéticos de homologación. Entrega restringida a la allowlist del tenant."` | `"sandboxTooltip": "Canal de prueba: mensajes sintéticos de homologación. Entrega restringida a la allowlist de la organización."` |
| `environment.formDefaultHint` | `"formDefaultHint": "Inmutable tras la creación. Sandbox solo entrega a destinatarios en la allowlist del tenant."` | `"formDefaultHint": "Inmutable tras la creación. Sandbox solo entrega a destinatarios en la allowlist de la organización."` |
| `sandboxAllowlist.subtitle` | `"subtitle": "Números autorizados a recibir mensajes de los canales sandbox de este tenant. Solo administradores."` | `"subtitle": "Números autorizados a recibir mensajes de los canales sandbox de esta organización. Solo administradores."` |
| `sandboxAllowlist.channelScopeAll` | `"channelScopeAll": "Todos los canales sandbox del tenant"` | `"channelScopeAll": "Todos los canales sandbox de la organización"` |
| `tenants.title` | `"title": "Tenants"` | `"title": "Organizaciones"` |
| `tenants.subtitle` | `"subtitle": "Gestiona los tenants de la plataforma y sus owners."` | `"subtitle": "Gestiona las organizaciones de la plataforma y sus owners."` |
| `tenants.newTenant` | `"newTenant": "Nuevo tenant"` | `"newTenant": "Nueva organización"` |
| `tenants.editTenant` | `"editTenant": "Editar tenant"` | `"editTenant": "Editar organización"` |
| `tenants.deactivateTitle` | `"deactivateTitle": "Desactivar tenant"` | `"deactivateTitle": "Desactivar organización"` |
| `tenants.deactivateConfirm` | `"deactivateConfirm": "¿Desactivar el tenant \"{name}\"? Los usuarios perderán el acceso; no se elimina ningún dato."` | `"deactivateConfirm": "¿Desactivar la organización \"{name}\"? Los usuarios perderán el acceso; no se elimina ningún dato."` |
| `tenants.reactivateTitle` | `"reactivateTitle": "Reactivar tenant"` | `"reactivateTitle": "Reactivar organización"` |
| `tenants.reactivateConfirm` | `"reactivateConfirm": "¿Reactivar el tenant \"{name}\"?"` | `"reactivateConfirm": "¿Reactivar la organización \"{name}\"?"` |
| `tenants.empty` | `"empty": "No se encontraron tenants"` | `"empty": "No se encontraron organizaciones"` |
| `tenants.emptyHint` | `"emptyHint": "Crea el primer tenant para comenzar."` | `"emptyHint": "Crea la primera organización para comenzar."` |
| `tenants.loadError` | `"loadError": "No se pudieron cargar los tenants."` | `"loadError": "No se pudieron cargar las organizaciones."` |
| `tenants.accessDeniedDescription` | `"accessDeniedDescription": "No tienes permiso para gestionar tenants."` | `"accessDeniedDescription": "No tienes permiso para gestionar organizaciones."` |
| `tenants.toast.created` | `"created": "Tenant creado"` | `"created": "Organización creada"` |
| `tenants.toast.updated` | `"updated": "Tenant actualizado"` | `"updated": "Organización actualizada"` |
| `tenants.toast.deactivated` | `"deactivated": "Tenant desactivado"` | `"deactivated": "Organización desactivada"` |
| `tenants.toast.reactivated` | `"reactivated": "Tenant reactivado"` | `"reactivated": "Organización reactivada"` |
| `tenants.form.errors.notFound` | `"notFound": "Tenant no encontrado"` | `"notFound": "Organización no encontrada"` |
| `tenants.owner.noOwner` | `"noOwner": "Este tenant aún no tiene owner"` | `"noOwner": "Esta organización aún no tiene owner"` |
| `tenants.owner.errors.alreadyHasOwner` | `"alreadyHasOwner": "Este tenant ya tiene un owner"` | `"alreadyHasOwner": "Esta organización ya tiene un owner"` |
| `messageFailure.reasonAllowlist` | `"reasonAllowlist": "El destinatario no está en la allowlist de sandbox de este tenant. Agréguelo en Allowlist de Prueba para permitir el envío."` | `"reasonAllowlist": "El destinatario no está en la allowlist de sandbox de esta organización. Agréguelo en Allowlist de Prueba para permitir el envío."` |

- [ ] **Step 3: Verificar**

Run (raiz):
```powershell
node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/es.json','utf8')); console.log('json ok')"
Select-String -Path web/admin/src/i18n/locales/es.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }
(Select-String -Path web/admin/src/i18n/locales/es.json -Pattern 'teamsTenantId' -CaseSensitive:$false).Count
node -e "const j=JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/es.json','utf8')); console.log([j.nav.tenants,j.tenants.title,j.tenants.newTenant,j.tenants.empty,j.tenants.owner.noOwner,j.tenants.owner.errors.alreadyHasOwner,j.messageFailure.reasonAllowlist].join(' | '))"
```
Expected: `json ok`; nenhuma linha do `Select-String` filtrado; `3`; e a última linha `Organizaciones | Organizaciones | Nueva organización | No se encontraron organizaciones | Esta organización aún no tiene owner | Esta organización ya tiene un owner | El destinatario no está en la allowlist de sandbox de esta organización. Agréguelo en Allowlist de Prueba para permitir el envío.`

---

## Phase 2: e2e (asserções en)

> **Execution:** non-blocking — level 2 of the dependency graph. Cada task aqui começa assim que a Task 2 estiver aprovada e commitada e seu arquivo estiver livre; não espera a Fase 1 "terminar" nem as colegas de fase. 3 tasks, um subagente cada, despachadas conforme ficam disponíveis.
> **Nota operacional:** todas as verificações Playwright usam `-c playwright.local.config.ts` (`baseURL: 'http://localhost:3100'`, `webServer: undefined`) contra o servidor manual da S3 (`npx next dev -p 3100`), compartilhado entre os specs; não subir outro servidor. `pt-BR.json`/`es.json` em edição concorrente não afetam estas verificações (os specs fixam `locale=en`).

### Task 4: e2e — tenants.spec.ts

**Depends on:** [2]

**Files:**
- Modify: `web/admin/e2e/tenants.spec.ts:23,78,82,96,97,142,175,194,204`

**Verify:** a partir de `web/admin`: `npx playwright test -c playwright.local.config.ts e2e/tenants.spec.ts` → `6 passed`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão — rodando `code-review-graph update` na raiz antes do commit (AGENTS.md).

**Interfaces:**
- Consumes: valores en de Task 2 — `tenants.title` = `Organizations`, `tenants.loadError` = `Could not load organizations.`, `tenants.empty` = `No organizations found`, `tenants.newTenant` = `New organization`, `tenants.editTenant` = `Edit organization`, `tenants.deactivateTitle` = `Deactivate organization`, `tenants.reactivateTitle` = `Reactivate organization`.
- Produces: `tenants.spec.ts` com as asserções nos textos novos en.

- [ ] **Step 1: Baseline vermelho**

Run (a partir de `web/admin`): `npx playwright test -c playwright.local.config.ts e2e/tenants.spec.ts`
Expected: FAIL — os testes ficam presos em `getByRole('heading', { name: 'Tenants' })` / `getByRole('button', { name: 'New tenant' })` etc. porque `en.json` já renderiza `Organizations`/`New organization`. Registrar o vermelho.

- [ ] **Step 2: Aplicar as substituições**

Use a ferramenta `edit` (oldString/newString exatos; `replaceAll` conforme a coluna):

| Substituir | Por | `replaceAll` |
|---|---|---|
| `getByRole('heading', { name: 'Tenants' })` | `getByRole('heading', { name: 'Organizations' })` | não (linha 23) |
| `getByText('Could not load tenants.')` | `getByText('Could not load organizations.')` | não (linha 78) |
| `getByText('No tenants found')` | `getByText('No organizations found')` | não (linha 82) |
| `getByRole('button', { name: 'New tenant' })` | `getByRole('button', { name: 'New organization' })` | não (linha 96) |
| `getByRole('dialog', { name: 'New tenant' })` | `getByRole('dialog', { name: 'New organization' })` | não (linha 97) |
| `getByRole('dialog', { name: 'Edit tenant' })` | `getByRole('dialog', { name: 'Edit organization' })` | **sim** (2 ocorrências: linhas 142 e 175) |
| `getByText('Deactivate tenant', { exact: true })` | `getByText('Deactivate organization', { exact: true })` | não (linha 194) |
| `getByText('Reactivate tenant', { exact: true })` | `getByText('Reactivate organization', { exact: true })` | não (linha 204) |

Não mudar: `Tenant ${String(i + 1).padStart(2, '0')}` e slug `tenant-…` (linhas 13–14), `'Tenant 01'` (linhas 24, 58, 65, 71), `#tenant-name`/`#tenant-slug`, rotas `/tenants` e `/admin/tenants`, títulos de `describe`/`test`.

- [ ] **Step 3: Verificar**

Run (a partir de `web/admin`): `npx playwright test -c playwright.local.config.ts e2e/tenants.spec.ts`
Expected: `6 passed`.

### Task 5: e2e — tenants-owner.spec.ts

**Depends on:** [2]

**Files:**
- Modify: `web/admin/e2e/tenants-owner.spec.ts:6,12,29,88,100`

**Verify:** a partir de `web/admin`: `npx playwright test -c playwright.local.config.ts e2e/tenants-owner.spec.ts` → `5 passed`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão — rodando `code-review-graph update` na raiz antes do commit (AGENTS.md).

**Interfaces:**
- Consumes: valores en de Task 2 — `tenants.title` = `Organizations`, `tenants.editTenant` = `Edit organization`, `tenants.owner.noOwner` = `This organization has no owner yet`, `tenants.owner.errors.alreadyHasOwner` = `This organization already has an owner`.
- Produces: `tenants-owner.spec.ts` com as asserções nos textos novos en.

- [ ] **Step 1: Baseline vermelho**

Run (a partir de `web/admin`): `npx playwright test -c playwright.local.config.ts e2e/tenants-owner.spec.ts`
Expected: FAIL — `openEditDialog` para em `getByRole('heading', { name: 'Tenants' })` porque `en.json` já renderiza `Organizations`. Registrar o vermelho.

- [ ] **Step 2: Aplicar as substituições**

Use a ferramenta `edit` (oldString/newString exatos; `replaceAll` conforme a coluna):

| Substituir | Por | `replaceAll` |
|---|---|---|
| `getByRole('heading', { name: 'Tenants' })` | `getByRole('heading', { name: 'Organizations' })` | não (linha 6) |
| `getByRole('dialog', { name: 'Edit tenant' })` | `getByRole('dialog', { name: 'Edit organization' })` | não (linha 12) |
| `getByText('This tenant has no owner yet')` | `getByText('This organization has no owner yet')` | **sim** (2 ocorrências: linhas 29 e 88) |
| `getByText('This tenant already has an owner')` | `getByText('This organization already has an owner')` | não (linha 100) |

Não mudar: `describe('Tenant owner management')`, fixtures `Acme Corp`/`Beta LLC`, `tenant_id` nos objetos `makeOwner`, rotas `/tenants` e `/admin/tenants/...`, ids `#owner-*`, textos de owner (`Deactivate owner`, `Reactivate owner`, `Create owner`, etc. — chaves inalteradas).

- [ ] **Step 3: Verificar**

Run (a partir de `web/admin`): `npx playwright test -c playwright.local.config.ts e2e/tenants-owner.spec.ts`
Expected: `5 passed`.

### Task 6: e2e — tenants-gating.spec.ts

**Depends on:** [2]

**Files:**
- Modify: `web/admin/e2e/tenants-gating.spec.ts:39,42,60,99,112`

**Verify:** a partir de `web/admin`: `npx playwright test -c playwright.local.config.ts e2e/tenants-gating.spec.ts` → `8 passed`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão — rodando `code-review-graph update` na raiz antes do commit (AGENTS.md).

**Interfaces:**
- Consumes: valores en de Task 2 — `tenants.title` = `Organizations`, `nav.tenants` = `Organizations`.
- Produces: `tenants-gating.spec.ts` com as asserções nos textos novos en (heading da página e link da sidebar).

- [ ] **Step 1: Baseline vermelho**

Run (a partir de `web/admin`): `npx playwright test -c playwright.local.config.ts e2e/tenants-gating.spec.ts`
Expected: FAIL — os testes que esperam heading/link `Tenants` não encontram nada (a UI já renderiza `Organizations`). Registrar o vermelho.

- [ ] **Step 2: Aplicar as substituições**

Use a ferramenta `edit` (oldString/newString exatos; `replaceAll` conforme a coluna):

| Substituir | Por | `replaceAll` |
|---|---|---|
| `getByRole('heading', { name: 'Tenants' })` | `getByRole('heading', { name: 'Organizations' })` | **sim** (3 ocorrências: linhas 39, 60, 99) |
| `getByRole('link', { name: 'Tenants' })` | `getByRole('link', { name: 'Organizations' })` | **sim** (2 ocorrências: linhas 42, 112) |

Não mudar: títulos de `describe`/`test`, `TENANT_API_RE`, `PLATFORM_API_RE`, URLs `/tenants` e `/admin/tenants`, payload `tenant_id: ''`, demais labels de navegação/roles.

- [ ] **Step 3: Verificar**

Run (a partir de `web/admin`): `npx playwright test -c playwright.local.config.ts e2e/tenants-gating.spec.ts`
Expected: `8 passed`.

---

## Verificação final (controller — não escreve arquivo)

Executar após as Tasks 1–6 aprovadas e commitadas. Comandos a partir da raiz, salvo indicação; `$env:BASE` = SHA registrado no Setup (commit do plano).

- [ ] **V1: Typecheck (CA-3)**

Run (a partir de `web/admin`): `npx tsc --noEmit`
Expected: exit 0, sem saída.

- [ ] **V2: Lint (N/A — registrar por que)**

`web/admin` não tem lint configurado: não há script `lint` em `web/admin/package.json` nem config ESLint em `web/admin`; o alvo `lint` do `Makefile` da raiz roda só `golangci-lint` (Go, fora de escopo). Confirmar:

Run: `Select-String -Path web/admin/package.json -Pattern 'lint'`
Expected: sem saída. Nada a rodar.

- [ ] **V3: JSON válido + regressão de "tenant" nos valores dos locales (CA-1)**

Run (raiz):
```powershell
node -e "for(const l of ['pt-BR','en','es']) JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/'+l+'.json','utf8')); console.log('json ok')"
Select-String -Path web/admin/src/i18n/locales/*.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }
node -e "const fs=require('fs');for(const l of ['pt-BR','en','es']){const j=JSON.parse(fs.readFileSync('web/admin/src/i18n/locales/'+l+'.json','utf8'));const hits=[];const walk=(o,p)=>Object.entries(o).forEach(([k,v])=>v&&typeof v==='object'?walk(v,p+k+'.'):/[Tt]enant/.test(v)&&hits.push(p+k));walk(j,'');const bad=hits.filter(h=>!/^channels\.config\.teamsTenantId/.test(h));console.log(l,'tenant-values:',hits.length,'| bad:',bad.length,bad.join(','));if(bad.length)process.exit(1)}"
```
Expected:
- `json ok`;
- nenhuma linha do `Select-String` filtrado (os únicos valores restantes com `tenant` são as 3 linhas `teamsTenantId*`, excluídas pelo filtro);
- probe:
  ```
  pt-BR tenant-values: 3 | bad: 0 
  en tenant-values: 3 | bad: 0 
  es tenant-values: 3 | bad: 0 
  ```

- [ ] **V4: Chaves i18n intactas e escopo (CA-4)**

Run (raiz):
```powershell
git diff --numstat "${env:BASE}..HEAD" -- web/admin/src/i18n/locales/
git diff --numstat "${env:BASE}..HEAD" -- web/admin/e2e/
git diff --name-only "${env:BASE}..HEAD"
node -e "const {execSync}=require('child_process');const fs=require('fs');const flat=(o,p='')=>Object.entries(o).flatMap(([k,v])=>v&&typeof v==='object'?flat(v,p+k+'.'):[p+k]);for(const l of ['pt-BR','en','es']){const p='web/admin/src/i18n/locales/'+l+'.json';const before=JSON.parse(execSync('git show '+process.env.BASE+':'+p,{encoding:'utf8'}));const after=JSON.parse(fs.readFileSync(p,'utf8'));const a=flat(before),b=flat(after);if(JSON.stringify(a)!==JSON.stringify(b))throw new Error('keys changed: '+l);console.log(l,'keys intact',a.length)}"
```
Expected:
- locales: `26	26` para cada um de `en.json`, `es.json`, `pt-BR.json`;
- e2e:
  ```
  5	5	web/admin/e2e/tenants-gating.spec.ts
  5	5	web/admin/e2e/tenants-owner.spec.ts
  9	9	web/admin/e2e/tenants.spec.ts
  ```
- `git diff --name-only`: exatamente os 6 arquivos das Tasks 1–6 (nada em `web/docs`, `web/landing`, backend, API);
- probe de chaves: `pt-BR keys intact 2311`, `en keys intact 2306`, `es keys intact 2306`.

- [ ] **V5: Playwright (CA-3)**

Run (a partir de `web/admin`; servidor da S3 ativo em `http://localhost:3100`): `npx playwright test -c playwright.local.config.ts e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts e2e/message-failure-detail.spec.ts`
Expected: `21 passed` (6 + 5 + 8 + 2). `message-failure-detail.spec.ts` entra porque `messageFailure.reasonAllowlist` mudou e o spec asserta `Adicione-o|Add it under|Agréguelo`.

- [ ] **V6: Commit final**

Confirmar `git status --short` sem alterações rastreadas penduradas e rodar `code-review-graph update` na raiz antes de qualquer commit (AGENTS.md); se o grafo estiver em outra branch, `code-review-graph build`.

---

Plan complete and saved to `docs/superpowers/20261222-092219-ui-tenant-to-organization/plan-ui-tenant-to-organization.md`. Execution will be Subagent-Driven: one fresh subagent per task, each dispatched the moment its `Depends on:` tasks are approved and committed and its files are free — no phase barriers, maximum parallelism, review after every task.
