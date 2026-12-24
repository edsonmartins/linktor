# Plano — PR 11: UI exibe "Organização" em vez de "Tenant"

Branch: `feat/ui-tenant-to-organization-upstream` (posição 10; empilhado sobre `feat/table-actions-upstream`) · Issue upstream: **#173** · Origem: pick do fork (ID histórico `d590db98`, merge do PR #58 do fork `LeonardoDiasRR/linktor`)

## Por quê
No domínio e na API "tenant" é o termo técnico correto, mas na UI do admin um tenant Linktor é uma
**empresa/organização** — exibir "Tenant" ao operador final é jargão de implementação. A UI
misturava os dois termos em sidebar, página de plataforma, VRE, sandbox e telas de falha de mensagem.
Issue: #173.

## O que muda
1. **Termos exibidos — 26 valores por locale** em `web/admin/src/i18n/locales/{pt-BR,en,es}.json`:
   "Tenant(s)" → **Organização/Organizações** (pt-BR), **Organization/Organizations** (en),
   **Organización/Organizaciones** (es), com concordância de gênero/número e frases naturais:
   - **Sidebar** (1): `nav.tenants`.
   - **Página de plataforma** (19): `tenants.title`, `subtitle`, `newTenant`, `editTenant`,
     `deactivateTitle`, `deactivateConfirm`, `reactivateTitle`, `reactivateConfirm`, `empty`,
     `emptyHint`, `loadError`, `accessDeniedDescription`, `toast.{created,updated,deactivated,reactivated}`,
     `form.errors.notFound`, `owner.noOwner`, `owner.errors.alreadyHasOwner`.
   - **VRE** (1): `vre.brandConfigDesc`.
   - **Sandbox** (4): `environment.sandboxTooltip`, `environment.formDefaultHint`,
     `sandboxAllowlist.subtitle`, `sandboxAllowlist.channelScopeAll`.
   - **Falha de mensagem** (1): `messageFailure.reasonAllowlist` (âncoras preservadas:
     `Adicione-o` / `Add it under` / `Agréguelo`).
2. **E2E — 19 asserções alinhadas aos textos en** nos três specs:
   - `web/admin/e2e/tenants.spec.ts` (9): heading `Organizations`, `Could not load organizations.`,
     `No organizations found`, botão/dialog `New organization`, dialog `Edit organization` (×2),
     `Deactivate organization`, `Reactivate organization` — 6 testes.
   - `web/admin/e2e/tenants-owner.spec.ts` (5): heading `Organizations`, dialog `Edit organization`,
     `This organization has no owner yet` (×2), `This organization already has an owner` — 5 testes.
   - `web/admin/e2e/tenants-gating.spec.ts` (5): heading `Organizations` (×3) e link de sidebar
     `Organizations` (×2) — 8 testes (o loop `admin`/`owner` gera 2).
   - `web/admin/e2e/message-failure-detail.spec.ts` (2 testes) não muda: continua validando
     `messageFailure.reasonAllowlist` via `/Adicione-o|Add it under|Agréguelo/i`.
3. **Inalterados (conforme #173):**
   - **Chaves i18n** (só valores mudam; lista de chaves idêntica à base em cada locale).
   - **Rotas** (`/tenants`, `/admin/tenants`), **endpoints** e **API**.
   - **Tipos/identificadores TS** (`Tenant`, `tenantsApi`, query keys), **ids de DOM**
     (`#tenant-name`, `#tenant-slug`, `#owner-*`), **fixtures** (`Tenant 01`, `Acme Corp`,
     `tenant_id`, slugs `tenant-01`) e títulos de `describe`/`test`.
   - **Exceção:** `channels.config.teamsTenantId`, `channels.config.teamsTenantIdPlaceholder` e
     `channels.config.teamsTenantIdDesc` (tenant do Azure AD/Teams) permanecem como estão — outro
     conceito.
   - **Fora de escopo:** `web/docs`, `web/landing`, backend, API. Nenhum `.tsx` muda (todo texto
     visível do admin vem dos locales; a sidebar usa `href="/tenants"` inalterado).

## Critérios de aceite da issue #173 (mapeamento explícito)
- [ ] **Nenhum valor visível de UI diz "Tenant" (exceto `teamsTenantId*`).** → 26 valores trocados
      em cada um dos 3 locales (sidebar, página plataforma, VRE, sandbox, falha de mensagem); probe
      de V3 mostra, por locale, exatamente 3 valores com `tenant` (as 3 chaves
      `channels.config.teamsTenantId*`) e `bad: 0`.
- [ ] **Chaves i18n, rotas e API inalteradas (troca só de valores exibidos).** → V4 compara a lista
      achatada de chaves antes/depois (idêntica nos 3 locales) e o diff da base: 6 arquivos de código
      (3 locales + 3 e2e) + artefatos de docs em `docs/superpowers/20261222-092219-ui-tenant-to-organization/`
      (`plan-`/`spec-` do fork + `plano-` novo) + print `docs/screenshots/organizations.png`;
      rotas/endpoints/tipos/ids/fixtures preservados.
- [ ] **`npx tsc --noEmit` limpo; e2e de tenants/tenants-owner/tenants-gating/messages passam.** →
      V1 (`npx tsc --noEmit` exit 0); V5 executa os 4 specs (`tenants`, `tenants-owner`,
      `tenants-gating`, `message-failure-detail`) localmente antes da F4 → 21 passed (6+5+8+2);
      o CI (job `admin`: `npx tsc --noEmit` + `npx playwright test`) confirma após a abertura do PR.
- [ ] **Mudança visual documentada com print no PR.** → print da sidebar + página `Organizações`
      a commitar em `docs/screenshots/organizations.png` na F3a (pendente no branch) e referenciado no
      body (`pr-bodies/pr-11.md`), substituindo o placeholder `[PRINT — sidebar/página com "Organização"]`.

## Adaptações e resoluções de conflito
Nenhuma — pick limpo (i18n auto-merge). Branch rebaseado sobre `feat/table-actions-upstream`
(PR 10; HEAD local pós-F0 `ad88ec9e`, ID histórico de evidência — não é referência estável);
sem revert de #146/#160/#161.

## Verificação (específica)
- **V1 — Typecheck (CA-3):** em `web/admin`: `npx tsc --noEmit` → exit 0, sem saída.
- **V2 — Lint (N/A, registrar o motivo):** `web/admin` não tem script `lint` nem config ESLint
  (`web/admin/package.json` só tem `dev`, `build`, `start`, `test:e2e:real`; confirmar com
  `Select-String -Path web/admin/package.json -Pattern 'lint'` → sem saída); o alvo `lint` do
  `Makefile` da raiz roda só `golangci-lint` (Go, fora de escopo). O gate do admin no CI
  (`.github/workflows/ci.yml`, job `admin`) é `npx tsc --noEmit` + `npx playwright test` — o CI
  **não** roda `npm run build`; o build local é exigido antes da F4 (ver V5).
- **V3 — Locales válidos, ausência de termos residuais e chaves intactas (CA-1/CA-4):** na raiz:
  ```powershell
  node -e "for(const l of ['pt-BR','en','es']) JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/'+l+'.json','utf8')); console.log('json ok')"
  Select-String -Path web/admin/src/i18n/locales/*.json -Pattern ':\s+".*tenant' -CaseSensitive:$false | Where-Object { $_.Line -notmatch 'teamsTenantId' }
  node -e "const {execSync}=require('child_process');const flat=(o,p='')=>Object.entries(o).flatMap(([k,v])=>v&&typeof v==='object'?flat(v,p+k+'.'):[p+k]);for(const l of ['pt-BR','en','es']){const p='web/admin/src/i18n/locales/'+l+'.json';const before=JSON.parse(execSync('git show feat/table-actions-upstream:'+p,{encoding:'utf8'}));const after=JSON.parse(execSync('git show feat/ui-tenant-to-organization-upstream:'+p,{encoding:'utf8'}));const a=flat(before),b=flat(after);const hits=[];const walk=(o,pr)=>Object.entries(o).forEach(([k,v])=>v&&typeof v==='object'?walk(v,pr+k+'.'):/[Tt]enant/.test(v)&&hits.push(pr+k));walk(after,'');const bad=hits.filter(h=>!/^channels\.config\.teamsTenantId/.test(h));console.log(l,'keys:',a.length,b.length,'same:',JSON.stringify(a)===JSON.stringify(b),'tenant-values:',hits.length,'bad:',bad.length);}"
  ```
  Expected: `json ok`; nenhuma linha no `Select-String` filtrado; e, por locale,
  `tenant-values: 3 | bad: 0`, chaves `same: true` (`pt-BR` 2313, `en` 2308, `es` 2308 — a
  divergência pt-BR vs en/es é pré-existente, fora de escopo).
- **V4 — Escopo do diff e preservação (CA-4):** na raiz (referências por branch, não por SHA):
  ```powershell
  git diff --numstat feat/table-actions-upstream..feat/ui-tenant-to-organization-upstream -- web/admin/src/i18n/locales/ web/admin/e2e/
  git diff --name-only feat/table-actions-upstream..feat/ui-tenant-to-organization-upstream
  ```
  Expected: locales `26	26` cada (`pt-BR.json`, `en.json`, `es.json`); e2e
  `9	9 tenants.spec.ts`, `5	5 tenants-owner.spec.ts`, `5	5 tenants-gating.spec.ts`.
  No `git diff --name-only`: os 6 arquivos acima + artefatos de docs em
  `docs/superpowers/20261222-092219-ui-tenant-to-organization/` (`plan-ui-tenant-to-organization.md`
  e `spec-ui-tenant-to-organization.md` do fork; após a F3a, também
  `plano-ui-tenant-to-organization.md`) + print `docs/screenshots/organizations.png` (após a F3a)
  (nada em `web/docs`, `web/landing`, backend ou API).
- **V5 — E2E (CA-3):**
  - Local (obrigatório antes da F4; a partir de `web/admin`, com servidor manual em
    `http://localhost:3100`):
    `npx playwright test -c playwright.local.config.ts e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts e2e/message-failure-detail.spec.ts`
    → Expected `21 passed` (6 + 5 + 8 + 2). No fork: `21 passed`; no branch do pai, **pendente**
    rodar localmente antes da F4.
  - Build local do admin (obrigatório antes da F4; o CI não roda `npm run build`): em `web/admin`,
    `npm run build` → exit 0. Pendente no branch do pai.
  - CI (`.github/workflows/ci.yml`, job `admin`): `npx tsc --noEmit` e `npx playwright test`
    (todos os specs, incluindo os 4 acima) com Chromium instalado. O CI dispara em `pull_request`
    para `main` — só roda **após a abertura do PR (F4)** e é conferido antes do merge; não é
    pré-condição da F4.
- **Go (sem arquivos Go alterados):** `go vet ./...` e `go build ./...` limpos; `go test ./...`
  local verde **com as 3 falhas pré-existentes de Windows** (`TestDescarteSaiNoLog`, `TestInferMimeType`,
  `TestLocalClient_Upload_InvalidDirectory` — confirmadas na baseline `upstream/main`). `make test` (= `go test -v ./...`, sem `-race`) é alvo local e **não** é executado pelo CI;
  a suíte integral equivalente é o job `backend` do CI (`go test -race -count=1 ./...`, Linux, sem as
  3 falhas de Windows) — roda **após a abertura do PR** (`pull_request` → `main`) e fica **pendente
  de confirmação** até lá.

## Dependências (alinhadas ao body `pr-11.md`)
**Depende de #174 (PR 10 — ícones e tooltips na coluna AÇÕES das data-tables) — dependência
IMEDIATA.** O branch `feat/ui-tenant-to-organization-upstream` está empilhado diretamente sobre o
branch do PR 10 `feat/table-actions-upstream` (HEAD local pós-F0 `ad88ec9e`; reflog do branch:
`rebase (finish) ... onto ad88ec9e` — SHA como ID histórico de evidência local), e o body
registra "Depende de: #174 (ícones/tooltips) — mergeado antes (stack da série; e2e de tenants)".
Cadeia completa: 1→2→3→4→6→7→8→9→10→11→12→13→14 (PR 5 no topo); o PR 10 precisa ser mergeado antes
do PR 11.

## Pendente
- **Print (F3a):** capturar via agent-browser em `http://127.0.0.1:3000` (build da branch; login
  `superadmin@demo.com`/`superadmin123`) a sidebar + página `Organizações`; commitar
  `docs/screenshots/organizations.png` no branch (ainda ausente no branch). O body `pr-bodies/pr-11.md` referencia
  `![Sidebar e página Organizações](https://raw.githubusercontent.com/LeonardoDiasRR/linktor/feat/ui-tenant-to-organization-upstream/docs/screenshots/organizations.png)` — o placeholder
  `[PRINT — sidebar/página com "Organização"]` foi substituído por essa referência; antes do PR (F4)
  confirmar que o arquivo existe no branch e que nenhum `[PRINT` resta no body.
- **Antes da F4 (local, obrigatório):** em `web/admin`, rodar `npm run build` (o CI não builda) e os
  4 specs e2e do V5 no branch do pai (`21 passed`). O CI (job `backend`: `go test -race -count=1 ./...`;
  job `admin`: `npx tsc --noEmit` + `npx playwright test`) só dispara após a abertura do PR e é
  conferido antes do merge — não é pré-condição da F4.
- Pass de docs (F3a — spec do fluxo §6): commitar este plano em
  `docs/superpowers/20261222-092219-ui-tenant-to-organization/plano-ui-tenant-to-organization.md`
  (pasta já trazida do fork), **preservando** os originais do fork
  `plan-ui-tenant-to-organization.md` e `spec-ui-tenant-to-organization.md` (nomes distintos, sem
  sobrescrita); e criação do PR (F4).

## PR
Body: `pr-bodies/pr-11.md` (checklist corrigido para registrar o resultado real dos testes) ·
Spec de origem: fork em `docs/superpowers/20261222-092219-ui-tenant-to-organization/` no branch
(`spec-ui-tenant-to-organization.md` + `plan-ui-tenant-to-organization.md`) · Plano do port (F3a):
`docs/superpowers/20261222-092219-ui-tenant-to-organization/plano-ui-tenant-to-organization.md` ·
Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia acessível).
