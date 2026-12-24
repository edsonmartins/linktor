# PR 5 — Campos de IA unificados e [Ver modelos] sobre `tokenDraft`: Plano de Implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Portar ao repositório pai o comportamento do fork PR #42 — `BotModelFields` + `useBotModelDiscovery`, botão **[Ver modelos]** como única ação de validação/listagem com toast de erro e descarte de respostas obsoletas, remoção do switch "Endpoint sem autenticação" e `tokenless` derivado — **refatorando a região de campos de IA sobre o modelo `tokenDraft` do #159** (já presente na cadeia), com e2e combinado (#159 + PR 6 + #42) e sem reintroduzir o default `responses`.

**Architecture:** Tudo em `web/admin/**`. Um hook (`src/hooks/use-bot-model-discovery.ts`) centraliza `POST /ai/providers/{provider}/validate`, a guarda de geração contra respostas obsoletas, loading, bloqueio de duplo clique, invalidação de ciclo de vida e o toast de erro. Um componente (`src/components/bot-model-fields.tsx`) renderiza os cinco campos (provedor, padrão da API, URL base, token, modelo + [Ver modelos] na mesma linha) e escolhe o label do token por `credential_policy`. `ProviderTokenField` passa a renderizar [Validar] só quando `onValidate` é fornecido e perde a badge `opcional` e props órfãs. Na edição, `tokenDraft` (`{provider, destination, value}`) continua sendo o único modelo do token digitado; os clears pendentes ganham o mesmo vínculo (`clearDraft`), `customTokenless` passa a ser derivado e um `useLayoutEffect` limpa descoberta/seleção/probe quando um refetch muda provedor ou URL salva do custom. As telas só mantêm o contexto de persistência (bot_id, snapshots/revisão, gating de probe). O backend Go não muda.

**Tech Stack:** Next.js 16.3.0 (App Router), React 19, TypeScript 5.7, next-intl 4, TanStack Query 5, Radix/shadcn (`src/components/ui/*`), Tailwind; Playwright 1.58 (e2e); Node 24 / npm 11.

## Global Constraints

- **Escopo:** apenas `web/admin/**`; nenhum arquivo do backend Go, specs, docs ou migrações. Arquivos tocados pelas tasks: `web/admin/e2e/bots-custom.spec.ts`, `web/admin/e2e/ai-providers-settings.spec.ts` (novo), `web/admin/src/i18n/locales/{pt-BR,en,es}.json`, `web/admin/src/components/provider-token-field.tsx`, `web/admin/src/hooks/use-bot-model-discovery.ts` (novo), `web/admin/src/components/bot-model-fields.tsx` (novo), `web/admin/src/app/(dashboard)/bots/page.tsx` e `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`. `web/admin/e2e/settings.spec.ts` NÃO é editado. A spec e este plano já estão commitados em `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/` no branch `feat/bot-view-models-upstream` (topo da cadeia, sobre `feat/owner-chip-name-row-upstream` = `626b27ac`).
- **Ambiente:** Node 24 / npm 11. Se `web/admin/node_modules` não existir, em `web/admin` rodar `npm ci --no-audit --no-fund` (o `package-lock.json` está versionado; `node_modules` é gitignored). Se os navegadores do Playwright não estiverem instalados, rodar `npx playwright install chromium`. Nenhum arquivo versionado é criado por esses comandos.
- **Sem dependências novas:** usar somente `web/admin/package.json` e os componentes `src/components/ui/*` existentes.
- **i18n obrigatório:** todo texto novo/alterado existe em `src/i18n/locales/pt-BR.json`, `en.json` e `es.json`; nenhuma string hardcoded na UI. Os e2e fixam `locale=en` via `setupAuth`, então os seletores dos testes usam os valores de `en.json`.
- **Default do estilo custom (PR 6 do pai):** `DEFAULT_CUSTOM_API_STYLE = 'chat_completions'` em `bots/page.tsx`; NUNCA reintroduzir `'responses'` como default de criação nem de conversão sem estilo salvo. Estilo salvo/dormente é respeitado; a nota de legado só vale para `bot.provider === 'custom' && !hasSavedCustomApiStyle`. O fallback de `apiStyle` no hook é `'chat_completions'`.
- **Modelo do token (R2):** manter `tokenDraft` do #159 em `bots/[id]/page.tsx` (não portar `token`/`lastDestination` do fork para o token). O clear pendente usa `clearDraft: { provider, destination, kind: 'provider' | 'custom' }` com o mesmo vínculo `activeProvider`/`tokenDestination`; `customTokenless` é derivado; `__redacted__` é credencial vazia em qualquer provedor. O `lastDestination` do fork só sobrevive para resetar (em `useLayoutEffect`) descoberta/seleção/probe quando um refetch muda provedor ou URL salva do custom.
- **Contratos preservados:** request de validação `POST /ai/providers/{provider}/validate` com body `{ api_key?, bot_id?, base_url?, api_style?, tokenless? }` (precedência `api_key` > override do bot via `bot_id` > credencial global > env; `api_key` e `tokenless` mutuamente exclusivos; `bot_id` em custom é sempre aceito; no não-custom, `bot_id` é omitido quando há token digitado ou limpeza pendente sem token). Save da edição continua com `PUT /bots/:id` (provider/model/custom_base_url/custom_api_style/token/revisão/snapshots) e `PUT /bots/:id/config` (demais campos). Criação continua com `POST /bots` e `custom_api_key` vazio = endpoint sem autenticação.
- **TDD:** a Task 1 reescreve `e2e/bots-custom.spec.ts` e registra o baseline vermelho contra a implementação atual; NENHUMA outra task é despachada antes dela (Tasks 2, 3, 4 e 7 dependem de [1]; todas as demais dependem transitivamente). A Task 2 cria `e2e/ai-providers-settings.spec.ts` com baseline verde antes da Task 6. Tokens de preservação: `validate`, `validating`, `tokenAccepted`, `tokenRejected` continuam nos locales (usados por `ProviderTokenField`/`AIProvidersSettings`); as telas de bot não os usam mais.
- **Verificação de tipos por task:** rode a partir da raiz do worktree, em PowerShell, a função abaixo (precisa de `web/admin/node_modules`). Ela tolera diagnósticos em OUTROS arquivos (tasks intermediárias quebram temporariamente os callers antigos) e falha se o arquivo da task tiver diagnóstico ou se o `tsc` não executar.

```powershell
function Test-TaskTypes([string]$file) {
@'
const {spawnSync}=require("node:child_process");
const file=process.argv[2];
const r=spawnSync(process.execPath,["node_modules/typescript/bin/tsc","--noEmit","--incremental","false","--pretty","false"],{cwd:"web/admin",encoding:"utf8"});
const out=(r.stdout||"").trim();
const diag=out.split(/\r?\n/).filter(l=>l.trim()&&!/^\s/.test(l));
const safe=diag.length>0&&diag.every(l=>{
  const m=/^(.+)\(\d+,\d+\): error TS\d+:/.exec(l);
  return m&&m[1].replace(/\\/g,"/")!==file;
});
if(r.error||r.signal||r.stderr||!(r.status===0&&!out||[1,2].includes(r.status)&&safe)){
  console.error(r.error||r.signal||r.stderr||out||"tsc failed without diagnostics");
  process.exit(1);
}
console.log("TSC "+file+" OK");
}
'@ | node - $file
}
```

- **Build:** `npm run build` exige `NEXT_PUBLIC_API_URL` e `NEXT_PUBLIC_WS_URL` (ver `web/admin/next.config.ts:assertBuildTimeEnv`). Em PowerShell, a partir da raiz: `$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'; $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'` antes de `cd web/admin; npm run build`.
- **Playwright:** a porta 3000 está ocupada por Docker neste host. Em `web/admin` (no worktree isolado), o controller sobe **uma vez** o dev server manual e o mantém rodando até o gate final: `npx next dev -p 3100` (conferir `http://localhost:3100` → `200`). Todos os comandos rodam com `npx playwright test -c playwright.local.config.ts <arquivos/opções>` — o `playwright.local.config.ts` versionado usa `baseURL: 'http://localhost:3100'` e `webServer: undefined` (não sobe servidor; roda headed com `headless: false` e `slowMo: 700`), então o Playwright reutiliza o servidor manual.
- **Commits (controller only):** o implementador deixa as mudanças sem commit; o agente principal commita somente o arquivo de `Files:` de cada task aprovada. Antes de cada `git commit`, o agente principal roda `code-review-graph update` no root — isso NÃO é passo do implementador e não aparece nas tasks de código. Commits em PT + DCO (`git commit -s`).
- **Idioma:** plano e relatórios em pt-BR; código, comentários e chaves i18n seguem o estilo do repositório.

## Contexto

- A cadeia (`feat/owner-chip-name-row-upstream`, tip `626b27ac`) já tem o #159 (`939d0493`: estilo da API custom e `tokenDraft`), o PR 6 (`5cccc393`: 64.000 tokens e default Chat Completions) e o PR 7 (`4aaea0ea`: modal de teste exibindo a resposta). O fork PR #42 (`25d6efd2`) foi escrito sobre a base do fork (sem `tokenDraft`, com default `responses`) e por isso não aplica limpo em `bots/[id]/page.tsx`; o comportamento R1–R4 da spec `spec-bot-view-models-tokendraft.md` é a fonte da verdade.
- `bots/[id]/page.tsx` atual (cadeia): `tokenDraft` com `token`/`setToken`/efeito de descarte; `customTokenless` em estado com `<Switch>`; `clearProviderToken` booleano sem vínculo com provedor/destino; `models`/`modelsLoading`/`validating`/`modelsRequestRef`/`clearDiscovery` locais; `useEffect` de auto-load (custom via `/ai/custom-models`); `handleValidate` com toasts `tokenAccepted`/`tokenRejected`; JSX inline de provedor/estilo/URL/token/switch/modelo; `canSaveModel = validModel && !missingCredential && customUrlValid`; `customApiStyleLegacyNote` ainda não existe e o JSX passa `legacyNote={!hasSavedCustomApiStyle}`.
- `bots/page.tsx` atual (cadeia): `CreateBotDialog` com `DEFAULT_CUSTOM_API_STYLE = 'chat_completions'`, auto-load, `handleValidate`, estado local de modelos e JSX inline; `ProviderTokenField` com `onValidate`/`validating` obrigatórios, `optionalLabel`/`optional` (badge) e `disabled`/`validateDisabled` usados só pelo switch da edição; `AIProvidersSettings` passa `onValidate`/`validating` e não usa as props removidas.
- `web/admin/e2e/bots-custom.spec.ts` atual (cadeia): 30 testes do #159/PR 6/PR 7 com `[Validate]` e expectativas de auto-load. O arquivo do fork #42 (`git show 25d6efd2:web/admin/e2e/bots-custom.spec.ts`, 50 blocos `test(...)` + os 8 casos parametrizados de normalização) já usa `View models`, `type to set/update`, toasts novos e cobre tokenless derivado/clear/refetch; é a base do e2e combinado (Task 1).

## Decisões

1. **Base do e2e combinado (Task 1):** partir do arquivo do fork #42 (`25d6efd2`) e aplicar as adaptações explícitas da Task 1: (a) `backendWouldReject` rejeita esquema não-http(s) (como no arquivo da cadeia); (b) default de criação/conversão passa a Chat Completions (PR 6) nos testes de criação, conversão e stale; (c) adiciona as regressões exclusivas da cadeia (max_tokens, refetch equivalente, refetch de provedor, URLs inválidas bloqueando salvar). O resto do arquivo do fork permanece (testes de View models, toast/fallback, stale, clear/tokenless, snapshots/409, revisão, normalização).
2. **`tokenDraft` + `clearDraft` (R2):** o clear pendente é um draft vinculado a `{ provider, destination, kind }`; `clearProviderToken`/`clearCustomToken` são derivados e só valem quando o vínculo casa com o render atual. O efeito existente de descarte passa a limpar `tokenDraft` e `clearDraft` em `[activeProvider, tokenDestination]`.
3. **Reset síncrono no refetch (R2):** `lastDestination` (`{ provider, baseUrlKey }`) + `destinationRefetched` + `useLayoutEffect` limpa `tokenDraft`, `clearDraft` e `discovery.clearDiscovery()` quando um refetch muda o provedor (com `selectedProvider === null`) ou a URL salva do custom (sem `config.custom_base_url` preenchido). Isso preserva o baseline do probe quando o usuário editou URL/estilo explicitamente e atende o clique imediato em [Ver modelos] logo após o refetch.
4. **`__redacted__` universal (R2):** `typedToken` (`token.trim() === '__redacted__' ? '' : token.trim()`) substitui `customToken` e `token.trim()` em probe, gating, save e cancelamento de clear; `handleTokenChange` só cancela clear com `typedToken` não vazio. Na criação (`CreateBotDialog`), o mesmo `typedToken` derivado é usado em `handleViewModels`, `buildCreatePayload` e `missingCredential`; no hook, `input.token` também é normalizado (`__redacted__` ⇒ vazio) antes de montar `api_key`. `__redacted__` nunca viaja como `api_key`/`custom_api_key`/`provider_api_key`.
5. **Sem toast de sucesso (R3):** sucesso do [Ver modelos] não emite toast; `tokenAccepted`/`tokenRejected` ficam restritos a `AIProvidersSettings`. Os testes que antes esperavam `tokenAccepted` passam a assertar a lista/ausência de toast.
6. **Erro público ou fallback (R4):** `backendErrorMessage` lê `error.message`/`message` de `ApiError.data`; nunca usa `ApiError.message` sintetizado; fallback `bots.modelsFetchErrorHint`.
7. **Ciclo de vida da descoberta:** `clearDiscovery()` invalida geração, limpa modelos e chama `onClear`; `invalidateDiscovery()` invalida geração/libera in-flight/desliga loading sem limpar lista nem chamar `onClear`; cleanup de unmount invalida sem setState; `CreateBotDialog` chama `clearDiscovery()` quando `open` vira `false`; `resetModelDraft` chama `invalidateDiscovery()` ao salvar.
8. **Placeholder único do token:** `settings.aiProviders.tokenPlaceholderSet` ("type to set/update") nas duas telas via `BotModelFields`; chaves `bots.providerTokenOptional`, `bots.detail.customBaseUrl`, `bots.detail.customApiKeyKeepPlaceholder`, `bots.detail.customTokenless`, `bots.detail.aiProvider`, `bots.detail.model` removidas das três locales.
9. **ProviderTokenField:** `onValidate?`/`validating?` opcionais; label string única; remove `optional`, `optionalLabel`, `disabled`, `validateDisabled` e a badge; `AIProvidersSettings` inalterada e coberta por `e2e/ai-providers-settings.spec.ts` (novo, baseline verde).
10. **Gating do Test Bot × URL inválida:** o teste herdado do fork `editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save` digita `https://api.exemplo.com/v1?trace=1` e espera `Test Bot` habilitado. O gating da cadeia coloca `customUrlValid` em `canSaveModel` (`Test Bot` usa `disabled={!canSaveModel}`); na Task 10 `customUrlValid` passa para `canSave` (`canSaveModel = validModel && !missingCredential`; `canSave = canSaveModel && customUrlValid && !styleNeedsValidation`): o Save continua bloqueado com URL inválida e `Test Bot` testa o bot persistido e permanece habilitado. O teste da Task 1 é mantido sem alterar as duas asserções de `Test Bot`.

## Estrutura de arquivos

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `web/admin/e2e/bots-custom.spec.ts` | e2e combinado: criação/edição custom e não-custom, paridade dos campos, [Ver models], tokenless/clear, toast/fallback, stale/fechamento/salvamento, refetch, snapshots/409, max_tokens, normalização | 1 |
| `web/admin/e2e/ai-providers-settings.spec.ts` | e2e da regressão do [Validate] em `/settings` → AI Providers (request e toasts) | 2 |
| `web/admin/src/i18n/locales/pt-BR.json` | novas chaves `bots.*`, remoção das órfãs | 3 |
| `web/admin/src/i18n/locales/en.json` | idem (valores em inglês usados pelos e2e) | 4 |
| `web/admin/src/i18n/locales/es.json` | idem + paridade com pt-BR/en | 5 |
| `web/admin/src/components/provider-token-field.tsx` | validação opcional, label único, sem badge/props órfãs | 6 |
| `web/admin/src/hooks/use-bot-model-discovery.ts` | hook de descoberta: request, body, stale guard, ciclo de vida, loading, toast de erro | 7 |
| `web/admin/src/components/bot-model-fields.tsx` | bloco compartilhado dos 5 campos de IA + [Ver modelos] | 8 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | `CreateBotDialog` com hook + componente; sem auto-load/[Validar]; invalida ao fechar; default Chat Completions | 9 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | edição sobre `tokenDraft` + `clearDraft`; `customTokenless` derivado; hook + componente; reset síncrono no refetch; sem switch/auto-load/[Validar] | 10 |

## Rastreabilidade (spec → tasks → verificação)

| Requisito da spec | Tasks | Verificação |
|---|---|---|
| **R1** — componentes compartilhados, paridade, ProviderTokenField opcional e label único, default Chat Completions | 2, 4, 5, 6, 7, 8, 9, 10 | Task 2/6: `ai-providers-settings.spec.ts` verde; Task 8: `Test-TaskTypes` + probe; Tasks 9/10: blocos `create dialog` e `edit detail` verdes (labels, posição, defaults, conversão sem nota de legado); Gate: `npx tsc --noEmit` + `npm run build` |
| **R2** — `tokenDraft` + `clearDraft`, switch removido, semântica do token vazio, token digitado vence só se efetivo, não-custom `clear_provider_api_key`, refetch descarta drafts/descoberta | 1, 9, 10 | Task 1: e2e de tokenless/clear/`__redacted__`/refetch/URL nova/token digitado/omissão de `bot_id`/ausência do switch; Tasks 9/10: blocos `create dialog`/`edit detail` verdes |
| **R3** — [Ver modelos] única ação, request, sucesso/edição/snapshots, limpeza, stale, ciclo de vida | 1, 7, 8, 9, 10 | Task 7: `Test-TaskTypes` + probe; Tasks 9/10: e2e de listagem só após clique, loading/duplo clique, seleção, snapshots/gating, fechamento/salvar; Gate: suíte completa |
| **R4** — erros em toast, fallback, stale sem toast, i18n e remoção de órfãs | 1, 3, 4, 5, 7 | Tasks 3/4/5: probes das chaves/remoção/paridade; Task 7: toast/título/descrição; Task 1/9/10: toast com mensagem do backend e fallback |
| **Testes** — `bots-custom.spec.ts` combinado, `ai-providers-settings.spec.ts`, `settings.spec.ts` inalterado, build, suíte completa | 1, 2, 6, 9, 10, Gate | TDD (`Test-TaskTypes`, Playwright por task com `-c playwright.local.config.ts` contra o dev server manual em :3100); Gate: `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts e2e/ai-providers-settings.spec.ts e2e/settings.spec.ts`, `git diff --exit-code 626b27ac -- web/admin/e2e/settings.spec.ts`, `npm run build`, suíte completa, paridade dos locales |

---

## Phase 1: Baseline vermelho (Task 1)

> **Execution:** non-blocking — level 1 of the dependency graph. 1 task, one subagent, dispatched immediately. Nenhuma outra task é despachada antes desta ser aprovada e commitada: o vermelho tem de ser registrado contra a implementação atual (ainda com [Validar], auto-load e switch).

### Task 1: Reescrever `e2e/bots-custom.spec.ts` (e2e combinado, baseline vermelho)

**Depends on:** []

**Files:**
- Modify: `web/admin/e2e/bots-custom.spec.ts`

**Verify:** na raiz do worktree, `Test-TaskTypes 'e2e/bots-custom.spec.ts'` — esperado `TSC e2e/bots-custom.spec.ts OK`. Em `web/admin` (servidor manual em `http://localhost:3100` ativo), `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts --max-failures=1` — **esperado FALHAR (vermelho)**: o botão `View models` ainda não existe, o switch ainda está na edição, há auto-load e o default de criação ainda é Chat Completions (o teste de conversão espera sem nota de legado).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/e2e/bots-custom.spec.ts` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: nada (teste de UI contra o app real; o arquivo do fork #42 em `25d6efd2` é copiado do git).
- Produces: suíte combinada com `create dialog`, `edit detail` e `normalization parity with egress.NormalizeBaseURL`, usada como verificação das Tasks 9 e 10. Seletores fixados: botão `View models`; placeholder do token `type to set/update`; labels `Provider token` / `Provider token (optional)`; botão `Remove bot token`; toasts `Could not list models` / `Check the token and the endpoint and try again.`; default de criação `Chat Completions`.

- [ ] **Step 1: Copiar o arquivo do fork #42 como base**

Na raiz do worktree:

```powershell
cmd /c "git show 25d6efd2:web/admin/e2e/bots-custom.spec.ts > web/admin/e2e/bots-custom.spec.ts"
```

O arquivo resultante tem 50 blocos `test(...)` + os 8 casos parametrizados de normalização (criação + edição + normalização) já no vocabulário [View models] e com os helpers `mockValidate`, `mockBotDetail(page, bot, caps)`, `openBotDetail(page)`, `detailUrlInput`, `detailTokenInput`, `viewModelsButton`, `saveChangesButton`, `settle`, `selectModel`, `mockBotsList`.

O teste herdado `editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save` (URL inválida `https://api.exemplo.com/v1?trace=1`, espera `Test Bot` habilitado) é mantido **sem alterar as duas asserções de `Test Bot`**: a Task 10 move `customUrlValid` de `canSaveModel` para `canSave` (Decisão 10), de modo que o Save permanece bloqueado com URL inválida e `Test Bot` (que testa o bot persistido) continua habilitado (`disabled={!canSaveModel}`).

- [ ] **Step 2: Fazer `backendWouldReject` rejeitar esquema não-http(s)**

No helper `backendWouldReject(raw: string)`, substituir:

```ts
function backendWouldReject(raw: string): boolean {
  if (raw.includes('?') || raw.includes('#')) return true
```

por:

```ts
function backendWouldReject(raw: string): boolean {
  if (!/^https?:\/\//i.test(raw)) return true
  if (raw.includes('?') || raw.includes('#')) return true
```

- [ ] **Step 3: Substituir o teste de padrão da API da criação**

Trocar o teste `shows the API style only for custom, resets to Responses and navigates by keyboard` (inteiro, dentro de `create dialog`) por:

```ts
    test('shows the API style only for custom, defaults to Chat Completions and navigates by keyboard', async ({ page }) => {
      const dialog = await openCreateDialog(page)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(apiStyleGroup(dialog)).toBeVisible()
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')

      // Click changes the selection (visible label of the Radix radio item).
      await dialog.getByText('Responses', { exact: true }).click()
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')

      await pickProvider(page, dialog, 'Custom', 'OpenAI')
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      // Switching back to custom resets the style to Chat Completions (parent PR 6 default).
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      // Radix RadioGroup: Tab from the provider trigger focuses the checked
      // radio (visible focus ring on the label) and ArrowRight selects Responses.
      await dialog.getByRole('combobox').filter({ hasText: /^Custom$/ }).focus()
      await page.keyboard.press('Tab')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toBeFocused()
      const chatLabel = dialog.locator('label').filter({ hasText: 'Chat Completions' })
      await expect(chatLabel).toHaveClass(/focus-within:ring-2/)
      await page.keyboard.press('ArrowRight')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
    })
```

- [ ] **Step 4: Trocar `responses` por `chat_completions` nos testes de criação que usavam o default antigo**

Dentro de `create dialog`, aplicar estas substituições exatas (somente nos testes indicados):

1. `test('View models lists models and posts the custom create payload', ...)`:
   - `{ base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'responses' }` → `{ base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'chat_completions' }`
   - `custom_api_style: 'responses',` (payload de `created`) → `custom_api_style: 'chat_completions',`
2. `test('creates a custom bot without a token as an endpoint without authentication', ...)`:
   - `{ base_url: 'https://api.exemplo.com/v1', api_style: 'responses' }` → `{ base_url: 'https://api.exemplo.com/v1', api_style: 'chat_completions' }`
   - `custom_api_style: 'responses',` → `custom_api_style: 'chat_completions',`
3. `test('rejects invalid URLs, shows the backend error toast and never creates the bot', ...)`:
   - `backendRejected.map((base_url) => ({ base_url, api_style: 'responses' }))` → `backendRejected.map((base_url) => ({ base_url, api_style: 'chat_completions' }))`
4. `test('ignores a stale View models response after the inputs change', ...)`:
   - `expect(bodies[1]).toEqual({ base_url: 'https://api.exemplo.com/v2', api_style: 'responses' })` → `expect(bodies[1]).toEqual({ base_url: 'https://api.exemplo.com/v2', api_style: 'chat_completions' })`

- [ ] **Step 5: Substituir o teste `changing the API style clears models and lists the chosen style`**

Trocar o teste inteiro (dentro de `create dialog`) por:

```ts
    test('changing the API style clears models and lists the chosen style', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-5')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      await dialog.getByText('Responses', { exact: true }).click()
      // Changing the style clears both the listed models and the selection.
      await expect(dialog.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await modelTrigger(dialog).click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')

      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'responses',
      })
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-1',
        custom_api_style: 'responses',
      })
    })
```

- [ ] **Step 6: Substituir o teste `converts an openai bot to custom`**

Trocar o teste inteiro (dentro de `edit detail`) por:

```ts
    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      // No automatic request on conversion; a bot without a saved custom
      // style starts on the parent default (Chat Completions) and is not a
      // legacy custom bot, so the normal help line is shown.
      await expect(page.getByRole('radiogroup', { name: 'API style' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText('Calls POST /chat/completions')).toBeVisible()
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
      await settle(page)
      expect(discovery).toEqual([])

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-3', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'chat_completions',
          original_custom_base_url: '',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-3',
        },
      ])
    })
```

- [ ] **Step 7: Inserir as regressões exclusivas da cadeia no bloco `edit detail`**

Logo após o teste `partial save sends style with URL/token in the first PUT and retry does not resend them` (antes do `})` que fecha `test.describe('edit detail', ...)`), inserir:

```ts
    const maxTokensCases: { name: string; maxTokens?: number; expected: string }[] = [
      { name: 'zero', maxTokens: 0, expected: '64000' },
      { name: 'absent', expected: '64000' },
      { name: 'positive', maxTokens: 512, expected: '512' },
    ]
    for (const tc of maxTokensCases) {
      test(`displays ${tc.expected} for ${tc.name} max_tokens`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const bot = customBot('https://api.exemplo.com/v1')
        if (tc.maxTokens === undefined) {
          delete (bot.config as Partial<Bot['config']>).max_tokens
        } else {
          bot.config.max_tokens = tc.maxTokens
        }
        await mockBotDetail(page, bot, caps)
        await openBotDetail(page)

        await expect(page.locator('input[type="number"]').first()).toHaveValue(tc.expected)
      })
    }

    test('clearing and typing a new max_tokens keeps editing and saves the override', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await openBotDetail(page)

      const maxTokens = page.locator('input[type="number"]').first()
      await expect(maxTokens).toHaveValue('1024')
      await maxTokens.fill('')
      await expect(maxTokens).toHaveValue('')
      await maxTokens.pressSequentially('512')
      await expect(maxTokens).toHaveValue('512')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 512 }])
    })

    test('a refetch preserves the typed custom token only for an equivalent destination', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      const newUrl = 'https://novo.exemplo.com/v1'
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await page.clock.install()
      await openBotDetail(page)
      await detailTokenInput(page).fill('nk-token-9')

      // Change only the row returned by the mock, leaving the URL input untouched.
      const refetchUrl = async (url: string) => {
        bot.config.custom_base_url = url
        await page.clock.fastForward('01:30')
        await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))
        await expect(detailUrlInput(page)).toHaveValue(url)
      }
      await refetchUrl('https://api.exemplo.com/v1/')
      await expect(detailTokenInput(page)).toHaveValue('nk-token-9')
      await refetchUrl(newUrl)
      await expect(detailTokenInput(page)).toHaveValue('')

      await viewModelsButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { base_url: newUrl, bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: newUrl,
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch switching the provider discards the token typed for custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent: Bot = { ...openaiBot }
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: concurrent })
      })
      await page.clock.install()
      await openBotDetail(page)
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()

      // Another session converts the bot to OpenAI; a focus refetch brings
      // that row in. The token typed while the page showed custom must not
      // become an OpenAI credential on [View models] or Save.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect(page.getByRole('combobox').filter({ hasText: 'OpenAI' })).toBeVisible()
      await settle(page)
      expect(discovery).toEqual([])
      await expect(detailTokenInput(page)).toHaveValue('')
      await expect(saveChangesButton(page)).toBeEnabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ bot_id: 'bot-1' })

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('invalid URLs are rejected with an error toast and list no models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      const rejected = [
        'https://api.exemplo.com/v1?trace=1',
        'https://api.exemplo.com/v1/../v2',
        'https://api.exemplo.com/%2E%2E/v1',
        'ftp://api.exemplo.com/v1',
      ]
      for (const [i, bad] of rejected.entries()) {
        await detailUrlInput(page).fill(bad)
        await viewModelsButton(page).click()
        await expect.poll(() => discovery).toHaveLength(i + 1)
        await expect(page.getByText('Could not list models').first()).toBeVisible()
        await expect(page.getByText('invalid base_url').first()).toBeVisible()
        await expect(page.getByText('Token not accepted by the provider')).toHaveCount(0)
        await page.getByRole('button', { name: 'modelo-1' }).click()
        await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
        await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
        await page.keyboard.press('Escape')
      }
      expect(discovery).toEqual(
        rejected.map((base_url) => ({
          base_url,
          bot_id: 'bot-1',
          api_style: 'chat_completions',
          tokenless: true,
        })),
      )
    })

    test('invalid URLs block saving instead of being dropped', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, [])
      await openBotDetail(page)

      // Positive control: the pending change alone enables saving.
      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()

      for (const bad of ['ftp://api.exemplo.com/v1', 'https://api.exemplo.com/v1?trace=1', '']) {
        await detailUrlInput(page).fill(bad)
        await expect(saveChangesButton(page)).toBeDisabled()
      }

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await expect(saveChangesButton(page)).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })
```

- [ ] **Step 8: Adicionar as regressões de `__redacted__` na criação (R2)**

No bloco `describe('create dialog', ...)`, logo após o teste `creates a custom bot without a token as an endpoint without authentication`, inserir:

```ts
    test('treats the redaction marker as an empty credential on create', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Redacted')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('__redacted__')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_style: 'chat_completions',
      })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        custom_api_key: '',
        custom_api_style: 'chat_completions',
      })
    })

    test('treats the redaction marker as an empty credential on non-custom create', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot OpenAI Redacted')
      await dialog.getByPlaceholder('type to set/update').fill('__redacted__')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({})
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toEqual({
        name: 'Bot OpenAI Redacted',
        type: 'customer_service',
        provider: 'openai',
        model: 'modelo-1',
      })
    })

    test('non-custom redaction marker does not satisfy the required-credential gating on create', async ({ page }) => {
      const discovery: Body[] = []
      await mockValidate(page, discovery)
      await page.route('**/api/v1/ai/providers', (route) =>
        fulfillJson(route, {
          success: true,
          data: {
            providers: PROVIDERS.map((provider) =>
              provider.name === 'openai' ? { ...provider, configured: false, source: 'none' } : provider,
            ),
          },
        }),
      )

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot OpenAI Redacted')
      const tokenInput = dialog.getByPlaceholder('type to set/update')
      await tokenInput.fill('__redacted__')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({})
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()

      await tokenInput.fill('sk-real')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({ api_key: 'sk-real' })
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeEnabled()
    })
```

- [ ] **Step 9: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'e2e/bots-custom.spec.ts'`
Expected: `TSC e2e/bots-custom.spec.ts OK`.

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts --max-failures=1`
Expected: FALHAR (vermelho) — o botão `View models` ainda não existe na implementação atual (e há auto-load/switch/[Validar]).

---

## Phase 2: Locales, regressão de Settings e hook de descoberta

> **Execution:** non-blocking — level 2 of the dependency graph. 4 tasks, one subagent each, dispatched as they become available (após a Task 1 aprovada e commitada e com o arquivo de cada uma livre).

### Task 2: `e2e/ai-providers-settings.spec.ts` — regressão do [Validate] da configuração de provedores

**Depends on:** [1]

**Files:**
- Create: `web/admin/e2e/ai-providers-settings.spec.ts`

**Verify:** na raiz, `Test-TaskTypes 'e2e/ai-providers-settings.spec.ts'` — esperado `TSC e2e/ai-providers-settings.spec.ts OK`; em `web/admin` (com o dev server manual em `http://localhost:3100` ativo), `npx playwright test -c playwright.local.config.ts e2e/ai-providers-settings.spec.ts` — esperado PASS (baseline verde: o [Validar] de `AIProvidersSettings` já funciona com o `ProviderTokenField` atual).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/e2e/ai-providers-settings.spec.ts` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: `setupAuth` (`./helpers`), rota real `/settings` → "AI Providers" (`AIProvidersSettings`), `ProviderTokenField` (label `Provider token`, botão `Validate`, toasts `Token accepted by the provider`/`Token not accepted by the provider`).
- Produces: spec de regressão executada pela Task 6 (prova que o [Validar] de Settings permanece após a validação opcional no `ProviderTokenField`) e no gate final.

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```ts
import { test, expect } from '@playwright/test'
import { setupAuth } from './helpers'

const SETTINGS_PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

test.describe('AI providers settings — Validate action', () => {
  test('renders Validate and sends the typed token with success and failure toasts', async ({ page }) => {
    await setupAuth(page)
    for (const endpoint of ['conversations', 'channels', 'contacts', 'bots', 'flows', 'knowledge-bases']) {
      await page.route(`**/api/v1/${endpoint}**`, (route) =>
        route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ success: true, data: [] }),
        }),
      )
    }
    await page.route('**/api/v1/settings/ai-providers', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: { providers: SETTINGS_PROVIDERS } }),
      }),
    )
    const validates: Record<string, unknown>[] = []
    let fail = false
    await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
      validates.push(JSON.parse(route.request().postData() ?? '{}') as Record<string, unknown>)
      if (fail) {
        // 400 (not 401) keeps the api client from triggering its refresh/retry.
        await route.fulfill({
          status: 400,
          contentType: 'application/json',
          body: JSON.stringify({ success: false, error: { code: '400', message: 'invalid token' } }),
        })
        return
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: { provider: 'openai', models: ['gpt-4'] } }),
      })
    })

    await page.goto('/settings')
    await page.getByRole('button', { name: 'AI Providers' }).click()
    await expect(page.getByRole('heading', { name: 'AI Providers' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByLabel('Provider token', { exact: true })).toBeVisible()
    const input = page.getByPlaceholder('type to set/update')
    const validate = page.getByRole('button', { name: 'Validate' })
    await expect(validate).toBeVisible()

    await input.fill('sk-settings-key')
    await validate.click()
    await expect.poll(() => validates.length).toBe(1)
    expect(validates[0]).toEqual({ api_key: 'sk-settings-key' })
    await expect(page.getByText('Token accepted by the provider').first()).toBeVisible()

    fail = true
    await input.fill('sk-bad-key')
    await validate.click()
    await expect.poll(() => validates.length).toBe(2)
    expect(validates[1]).toEqual({ api_key: 'sk-bad-key' })
    await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
  })
})
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'e2e/ai-providers-settings.spec.ts'`
Expected: `TSC e2e/ai-providers-settings.spec.ts OK`.

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/ai-providers-settings.spec.ts`
Expected: PASS (1 teste).

---

### Task 3: i18n pt-BR — chaves `bots.*` novas e remoção das órfãs

**Depends on:** [1]

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json`

**Verify:** na raiz, `node -e "const b=require('./web/admin/src/i18n/locales/pt-BR.json').bots;for(const k of ['providerTokenOptionalLabel','viewModels','modelsFetchFailed','modelsFetchErrorHint'])if(!b[k])throw Error('missing '+k);if('providerTokenOptional' in b)throw Error('orphan providerTokenOptional');for(const k of ['customBaseUrl','customApiKeyKeepPlaceholder','customTokenless','aiProvider','model'])if(k in b.detail)throw Error('orphan detail.'+k);console.log('LOCALE_PT_OK')"` — esperado `LOCALE_PT_OK`. Antes da edição o mesmo comando falha por `missing providerTokenOptionalLabel`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/pt-BR.json` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: bloco `"bots"` existente (as chaves `aiProvider`, `model`, `customBaseUrl`, `customApiStyle*` já existem em `bots`).
- Produces: chaves `bots.providerTokenOptionalLabel`, `bots.viewModels`, `bots.modelsFetchFailed`, `bots.modelsFetchErrorHint`; remove `bots.providerTokenOptional` e `bots.detail.{customBaseUrl,customApiKeyKeepPlaceholder,customTokenless,aiProvider,model}`. Mantém `bots.validate`, `bots.validating`, `bots.tokenAccepted`, `bots.tokenRejected`.

- [ ] **Step 1: Substituir a chave da badge pelo label único**

Trocar:

```json
    "providerTokenOptional": "opcional",
```

por:

```json
    "providerTokenOptionalLabel": "Token do provedor (opcional)",
```

- [ ] **Step 2: Adicionar as chaves de [Ver modelos] e do toast de erro**

Trocar:

```json
    "clearModel": "Limpar modelo",
```

por:

```json
    "clearModel": "Limpar modelo",
    "viewModels": "Ver modelos",
    "modelsFetchFailed": "Não foi possível listar os modelos",
    "modelsFetchErrorHint": "Verifique o token e o endpoint e tente novamente.",
```

- [ ] **Step 3: Remover as chaves órfãs de `bots.detail`**

Trocar:

```json
      "customBaseUrl": "URL base",
      "customApiKeyKeepPlaceholder": "Deixe em branco para manter o token atual",
      "customTokenless": "Endpoint sem autenticação",
      "partialSave": "Configuração do modelo salva. Tente salvar as demais alterações novamente.",
      "aiProvider": "Provedor de IA",
      "model": "Modelo",
      "temperature": "Temperatura",
```

por:

```json
      "partialSave": "Configuração do modelo salva. Tente salvar as demais alterações novamente.",
      "temperature": "Temperatura",
```

- [ ] **Step 4: Rodar a verificação**

Run (na raiz): o probe `node -e ...` do **Verify**.
Expected: `LOCALE_PT_OK`.

---

### Task 4: i18n en — chaves `bots.*` novas e remoção das órfãs

**Depends on:** [1]

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json`

**Verify:** na raiz, `node -e "const b=require('./web/admin/src/i18n/locales/en.json').bots;const exp={providerTokenOptionalLabel:'Provider token (optional)',viewModels:'View models',modelsFetchFailed:'Could not list models',modelsFetchErrorHint:'Check the token and the endpoint and try again.'};for(const [k,v] of Object.entries(exp))if(b[k]!==v)throw Error('bad '+k);if('providerTokenOptional' in b)throw Error('orphan providerTokenOptional');for(const k of ['customBaseUrl','customApiKeyKeepPlaceholder','customTokenless','aiProvider','model'])if(k in b.detail)throw Error('orphan detail.'+k);console.log('LOCALE_EN_OK')"` — esperado `LOCALE_EN_OK`. Os valores em inglês são os seletores usados pelo e2e (`setupAuth` fixa `locale=en`).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/en.json` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes/Produces: as mesmas chaves da Task 3, com os valores em inglês exigidos pela spec (R4) e pelos e2e das Tasks 9/10.

- [ ] **Step 1: Substituir a chave da badge pelo label único**

Trocar:

```json
    "providerTokenOptional": "optional",
```

por:

```json
    "providerTokenOptionalLabel": "Provider token (optional)",
```

- [ ] **Step 2: Adicionar as chaves de [Ver modelos] e do toast de erro**

Trocar:

```json
    "clearModel": "Clear model",
```

por:

```json
    "clearModel": "Clear model",
    "viewModels": "View models",
    "modelsFetchFailed": "Could not list models",
    "modelsFetchErrorHint": "Check the token and the endpoint and try again.",
```

- [ ] **Step 3: Remover as chaves órfãs de `bots.detail`**

Trocar:

```json
      "customBaseUrl": "Base URL",
      "customApiKeyKeepPlaceholder": "Leave blank to keep the current token",
      "customTokenless": "Endpoint without authentication",
      "partialSave": "Model settings saved. Retry saving the remaining settings.",
      "aiProvider": "AI Provider",
      "model": "Model",
      "temperature": "Temperature",
```

por:

```json
      "partialSave": "Model settings saved. Retry saving the remaining settings.",
      "temperature": "Temperature",
```

- [ ] **Step 4: Rodar a verificação**

Run (na raiz): o probe `node -e ...` do **Verify**.
Expected: `LOCALE_EN_OK`.

---

### Task 5: i18n es — chaves `bots.*` novas, remoção das órfãs e paridade

**Depends on:** [1, 3, 4]

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json`

**Verify:** na raiz, `node -e "const f=n=>require('./web/admin/src/i18n/locales/'+n+'.json').bots;const flat=(o,p='')=>Object.keys(o).flatMap(k=>typeof o[k]==='object'&&o[k]&&!Array.isArray(o[k])?flat(o[k],p+k+'.'):[p+k]).sort();const es=f('es'),pt=f('pt-BR'),en=f('en');const exp={providerTokenOptionalLabel:'Token del proveedor (opcional)',viewModels:'Ver modelos',modelsFetchFailed:'No se pudieron listar los modelos',modelsFetchErrorHint:'Verifique el token y el endpoint e inténtelo de nuevo.'};for(const [k,v] of Object.entries(exp))if(es[k]!==v)throw Error('bad '+k);if('providerTokenOptional' in es)throw Error('orphan providerTokenOptional');for(const k of ['customBaseUrl','customApiKeyKeepPlaceholder','customTokenless','aiProvider','model'])if(k in es.detail)throw Error('orphan detail.'+k);if(JSON.stringify(flat(es))!==JSON.stringify(flat(en))||JSON.stringify(flat(es))!==JSON.stringify(flat(pt)))throw Error('bots key parity mismatch');console.log('LOCALE_ES_OK')"` — esperado `LOCALE_ES_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/es.json` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: chaves/valores de pt-BR (Task 3) e en (Task 4) para paridade.
- Produces: `bots` em es com o mesmo conjunto de chaves de pt-BR/en e os valores da spec R4.

- [ ] **Step 1: Substituir a chave da badge pelo label único**

Trocar:

```json
    "providerTokenOptional": "opcional",
```

por:

```json
    "providerTokenOptionalLabel": "Token del proveedor (opcional)",
```

- [ ] **Step 2: Adicionar as chaves de [Ver modelos] e do toast de erro**

Trocar:

```json
    "clearModel": "Borrar modelo",
```

por:

```json
    "clearModel": "Borrar modelo",
    "viewModels": "Ver modelos",
    "modelsFetchFailed": "No se pudieron listar los modelos",
    "modelsFetchErrorHint": "Verifique el token y el endpoint e inténtelo de nuevo.",
```

- [ ] **Step 3: Remover as chaves órfãs de `bots.detail`**

Trocar:

```json
      "customBaseUrl": "URL base",
      "customApiKeyKeepPlaceholder": "Deja en blanco para mantener el token actual",
      "customTokenless": "Endpoint sin autenticación",
      "partialSave": "Configuración del modelo guardada. Vuelve a guardar los demás cambios.",
      "aiProvider": "Proveedor de IA",
      "model": "Modelo",
      "temperature": "Temperatura",
```

por:

```json
      "partialSave": "Configuración del modelo guardada. Vuelve a guardar los demás cambios.",
      "temperature": "Temperatura",
```

- [ ] **Step 4: Rodar a verificação**

Run (na raiz): o probe `node -e ...` do **Verify**.
Expected: `LOCALE_ES_OK`.

---

### Task 7: `use-bot-model-discovery.ts` — hook compartilhado de descoberta

**Depends on:** [1]

**Files:**
- Create: `web/admin/src/hooks/use-bot-model-discovery.ts`

**Verify:** na raiz, `Test-TaskTypes 'src/hooks/use-bot-model-discovery.ts'` — esperado `TSC src/hooks/use-bot-model-discovery.ts OK`; em `web/admin` (PowerShell; here-string para não depender do quoting de aspas duplas no `node -e`), rodar:

```powershell
@'
const s=require('fs').readFileSync('src/hooks/use-bot-model-discovery.ts','utf8')
for(const n of ['useBotModelDiscovery','discoverModels','clearDiscovery','invalidateDiscovery','useEffect','modelsFetchFailed','modelsFetchErrorHint','tokenless','chat_completions','inFlightRef','__redacted__'])if(!s.includes(n)){console.error('missing '+n);process.exit(1)}
if(!/trimmedToken\s*===\s*'__redacted__'\s*\?\s*''\s*:\s*trimmedToken/.test(s)){console.error('missing redaction normalization');process.exit(1)}
if(s.includes("'responses'")){console.error('old responses fallback');process.exit(1)}
console.log('DISCOVERY_HOOK_OK')
'@ | node -
```

— esperado `DISCOVERY_HOOK_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/hooks/use-bot-model-discovery.ts` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: `api.post`, `ApiError` (`@/lib/api`), `useToast` (`@/hooks/use-toast`), `useTranslations('bots')` (chaves das Tasks 3–5), tipos `AIProvider`, `AIProviderValidateResponse`, `CustomAPIStyle` (`@/types`).
- Produces: `useBotModelDiscovery(options?)` retornando `{ models: string[], loading: boolean, discoverModels(input: BotModelDiscoveryInput): Promise<void>, clearDiscovery(): void, invalidateDiscovery(): void }`; `BotModelDiscoveryInput = { provider; token; botId?; baseUrl?; apiStyle?; tokenless? }`; `BotModelDiscoveryOptions = { onSuccess?(models); onError?(); onClear?() }`. Body: `api_key` quando o token efetivo (trim; `__redacted__` ⇒ vazio) não for vazio; custom sempre `base_url` (trim) e `api_style` (fallback `'chat_completions'`), `bot_id` quando presente, `tokenless: true` quando `tokenless && !api_key`; não-custom envia `bot_id` somente quando presente e sem token digitado. Sucesso sem toast; falha limpa modelos, chama `onError` e emite toast `variant: 'error'` com título `modelsFetchFailed` e descrição = `error.message`/`message` do envelope (`err.data`) ou `modelsFetchErrorHint`. Respostas de geração antiga não alteram estado/loading nem emitem toast. `invalidateDiscovery` incrementa a geração, libera o in-flight e zera o loading sem limpar a lista nem chamar `onClear`; `clearDiscovery` delega a `invalidateDiscovery` e também limpa modelos e chama `onClear`; o `useEffect` de cleanup no unmount incrementa a geração e libera o in-flight (sem setState).

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```ts
'use client'

import { useEffect, useRef, useState } from 'react'
import { useTranslations } from 'next-intl'
import { useToast } from '@/hooks/use-toast'
import { api, ApiError } from '@/lib/api'
import type { AIProvider, AIProviderValidateResponse, CustomAPIStyle } from '@/types'

export interface BotModelDiscoveryInput {
  provider: AIProvider
  /** Raw typed token; trimmed here and the redaction marker treated as empty. Empty means stored/global credential. */
  token: string
  /** Edit only: bot being edited. Custom always sends it; others only without a typed token. */
  botId?: string
  /** Custom only: current base URL input (trimmed here; the backend normalizes it). */
  baseUrl?: string
  /** Custom only: current API style. */
  apiStyle?: CustomAPIStyle
  /** Custom edit: endpoint runs without authentication. A typed token wins. */
  tokenless?: boolean
}

export interface BotModelDiscoveryOptions {
  /** Latest-generation success: the listed models. */
  onSuccess?: (models: string[]) => void
  /** Latest-generation failure (after models are cleared; the toast is emitted here). */
  onError?: () => void
  /** Inputs changed: models/selection were invalidated. */
  onClear?: () => void
}

export interface BotModelDiscovery {
  models: string[]
  loading: boolean
  discoverModels: (input: BotModelDiscoveryInput) => Promise<void>
  clearDiscovery: () => void
  invalidateDiscovery: () => void
}

// Public message from the backend envelope; the client-synthesized
// "API Error: <status> ..." fallback is never shown to the user.
function backendErrorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return ''
  const data = error.data as { error?: { message?: string }; message?: string } | null | undefined
  const message = data?.error?.message ?? data?.message ?? ''
  return typeof message === 'string' ? message.trim() : ''
}

/**
 * Shared [View models] controller for the bot create dialog and the edit page:
 * builds POST /ai/providers/{provider}/validate, guards against stale
 * responses, owns loading state, blocks double clicks and shows the error
 * toast. Success/failure/clear callbacks let each screen update its own
 * selection and probe context.
 */
export function useBotModelDiscovery(options: BotModelDiscoveryOptions = {}): BotModelDiscovery {
  const t = useTranslations('bots')
  const { toast } = useToast()
  const optionsRef = useRef(options)
  optionsRef.current = options
  const [models, setModels] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const requestRef = useRef(0)
  const inFlightRef = useRef(false)

  // Unmounting invalidates any in-flight request so a late answer cannot call
  // screen callbacks, update state or show the global error toast.
  useEffect(() => {
    return () => {
      requestRef.current += 1
      inFlightRef.current = false
    }
  }, [])

  // Invalidate pending responses and end loading without touching the listed
  // models or the screen selection (used when saving the edit page).
  const invalidateDiscovery = () => {
    requestRef.current += 1
    inFlightRef.current = false
    setLoading(false)
  }

  const clearDiscovery = () => {
    invalidateDiscovery()
    setModels([])
    optionsRef.current.onClear?.()
  }

  const discoverModels = async (input: BotModelDiscoveryInput) => {
    if (inFlightRef.current) return
    const requestId = ++requestRef.current
    inFlightRef.current = true
    setLoading(true)
    // Capture the callbacks at click time so a refetch while the request is in
    // flight cannot rebase the probe snapshots on newer persisted values.
    const { onSuccess, onError } = optionsRef.current
    const body: Record<string, string | boolean> = {}
    const trimmedToken = input.token.trim()
    // The backend PUT treats the reserved redaction marker as "keep the
    // stored token"; never send it as a literal credential (any provider).
    const typedToken = trimmedToken === '__redacted__' ? '' : trimmedToken
    if (typedToken) body.api_key = typedToken
    if (input.provider === 'custom') {
      body.base_url = (input.baseUrl ?? '').trim()
      body.api_style = input.apiStyle ?? 'chat_completions'
      if (input.botId) body.bot_id = input.botId
      if (input.tokenless && !typedToken) body.tokenless = true
    } else if (input.botId && !typedToken) {
      body.bot_id = input.botId
    }
    try {
      const data = await api.post<AIProviderValidateResponse>(
        `/ai/providers/${input.provider}/validate`,
        body,
      )
      if (requestId !== requestRef.current) return
      const list = data.models ?? []
      setModels(list)
      onSuccess?.(list)
    } catch (error) {
      if (requestId !== requestRef.current) return
      setModels([])
      onError?.()
      toast({
        title: t('modelsFetchFailed'),
        description: backendErrorMessage(error) || t('modelsFetchErrorHint'),
        variant: 'error',
      })
    } finally {
      if (requestId === requestRef.current) {
        inFlightRef.current = false
        setLoading(false)
      }
    }
  }

  return { models, loading, discoverModels, clearDiscovery, invalidateDiscovery }
}
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/hooks/use-bot-model-discovery.ts'`
Expected: `TSC src/hooks/use-bot-model-discovery.ts OK`.

Run (em `web/admin`): o probe (here-string PowerShell) do **Verify**.
Expected: `DISCOVERY_HOOK_OK`.

---

## Phase 3: Locale es e ProviderTokenField

> **Execution:** non-blocking — level 3 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available.

### Task 6: `ProviderTokenField` — validação opcional, label único e remoção de props órfãs

**Depends on:** [1, 2]

**Files:**
- Modify: `web/admin/src/components/provider-token-field.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/components/provider-token-field.tsx'` — esperado `TSC src/components/provider-token-field.tsx OK`; em `web/admin`, `node -e "const s=require('fs').readFileSync('src/components/provider-token-field.tsx','utf8');for(const bad of ['optionalLabel','Badge','validateDisabled','disabled']){if(s.includes(bad)){console.error('leftover '+bad);process.exit(1)}}if(!s.includes('onValidate?')){console.error('onValidate not optional');process.exit(1)}if(!s.includes('validating?')){console.error('validating not optional');process.exit(1)}console.log('TOKEN_FIELD_OK')"` — esperado `TOKEN_FIELD_OK`; em `web/admin` (com o dev server manual em `http://localhost:3100` ativo), `npx playwright test -c playwright.local.config.ts e2e/ai-providers-settings.spec.ts` — esperado PASS (o [Validate] da configuração de provedores continua funcionando após a mudança).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/provider-token-field.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: `Button` (com `loading`), `Input`, `Label`, `useTranslations('bots')`.
- Produces: `ProviderTokenFieldProps` sem `optional`, `optionalLabel`, `validateDisabled` e `disabled`; `onValidate?: () => void`, `validating?: boolean`; o botão [Validar] só é renderizado quando `onValidate` é fornecido. `AIProvidersSettings` continua passando `onValidate`/`validating` e mantém o botão exatamente como hoje.

- [ ] **Step 1: Substituir o arquivo completo** por:

```tsx
'use client'

import { useId } from 'react'
import { useTranslations } from 'next-intl'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export interface ProviderTokenFieldProps {
  label: string
  value: string
  onValueChange: (value: string) => void
  // Optional validation action: the [Validate] button renders only when
  // `onValidate` is provided (AI providers settings). Bot forms validate
  // through [View models] instead.
  onValidate?: () => void
  validating?: boolean
  placeholder: string
  statusText?: string
  savedTokenLabel?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
}

/**
 * Write-only provider token field, shared by the bot create/edit forms and the
 * AI providers settings section. The value is never prefilled with a saved
 * token (the API only ever returns it redacted), so an empty input means
 * "keep the stored credential". Any text change calls `onValueChange` so the
 * parent can invalidate the model list/selection for the new credential.
 */
export function ProviderTokenField({
  label,
  value,
  onValueChange,
  onValidate,
  validating,
  placeholder,
  statusText,
  savedTokenLabel,
  onClearSavedToken,
  clearSavedTokenLabel,
}: ProviderTokenFieldProps) {
  const t = useTranslations('bots')
  const inputId = useId()

  return (
    <div className="grid gap-2">
      <Label htmlFor={inputId}>{label}</Label>
      <div className="flex gap-2">
        <Input
          id={inputId}
          type="password"
          className="flex-1"
          value={value}
          placeholder={placeholder}
          onChange={(e) => onValueChange(e.target.value)}
        />
        {onValidate && (
          <Button
            type="button"
            onClick={onValidate}
            loading={validating}
          >
            {validating ? t('validating') : t('validate')}
          </Button>
        )}
      </div>
      {(statusText || savedTokenLabel || onClearSavedToken) && (
        <div className="flex items-center gap-2">
          {statusText && <p className="text-xs text-muted-foreground">{statusText}</p>}
          {savedTokenLabel && (
            <span className="text-xs text-muted-foreground">{savedTokenLabel}</span>
          )}
          {onClearSavedToken && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onClearSavedToken}
            >
              {clearSavedTokenLabel}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/components/provider-token-field.tsx'`
Expected: `TSC src/components/provider-token-field.tsx OK`.

Run (em `web/admin`): o probe `node -e ...` do **Verify**.
Expected: `TOKEN_FIELD_OK`.

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/ai-providers-settings.spec.ts`
Expected: PASS (a Task 2 já está commitada; o botão `Validate` da tela de configurações permanece funcional).

---

## Phase 4: Componente compartilhado dos campos

> **Execution:** non-blocking — level 4 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency is approved and committed.

### Task 8: `bot-model-fields.tsx` — bloco compartilhado dos campos de IA

**Depends on:** [6]

**Files:**
- Create: `web/admin/src/components/bot-model-fields.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/components/bot-model-fields.tsx'` — esperado `TSC src/components/bot-model-fields.tsx OK`; em `web/admin`, `node -e "const s=require('fs').readFileSync('src/components/bot-model-fields.tsx','utf8');for(const n of ['BotModelFields','providerTokenOptionalLabel','viewModels','onViewModels','https://api.exemplo.com/v1','ProviderTokenField','CustomApiStyleField','ModelCombobox'])if(!s.includes(n)){console.error('missing '+n);process.exit(1)}if(s.includes('onValidate')){console.error('bot fields must not pass onValidate');process.exit(1)}console.log('BOT_MODEL_FIELDS_OK')"` — esperado `BOT_MODEL_FIELDS_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/bot-model-fields.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: `ProviderTokenField` (Task 6, sem `onValidate`/`optionalLabel`), `CustomApiStyleField` (`value`, `legacyNote`, `onChange`), `ModelCombobox`, `Select`, `Button` (`loading`), `Input`, `Label`; chaves `bots.providerToken`, `bots.providerTokenOptionalLabel`, `bots.viewModels` (Tasks 3–5) e `settings.aiProviders.tokenPlaceholderSet`.
- Produces: `BotModelFieldsProps` e `BotModelFields`, renderizando, nesta ordem e iguais nas duas telas: Provedor de IA (select), Padrão da API (somente custom, com `legacyNote` opcional), URL base (somente custom, `id="custom-base-url"`, placeholder `https://api.exemplo.com/v1`), Token do provedor (label único conforme `credential_policy`; repassa `statusText`/`onClearSavedToken`/`clearSavedTokenLabel`; placeholder `type to set/update`), Modelo (combobox) com botão outline [Ver modelos] à direita na mesma linha (`flex items-start gap-2`, botão `shrink-0`, `loading` e `disabled` enquanto `modelsLoading`).

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```tsx
'use client'

import { useTranslations } from 'next-intl'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { CustomApiStyleField } from '@/components/custom-api-style-field'
import { ModelCombobox } from '@/components/model-combobox'
import { ProviderTokenField } from '@/components/provider-token-field'
import type { AIProvider, AIProviderInfo, CustomAPIStyle } from '@/types'

export interface BotModelFieldsProps {
  providers: AIProviderInfo[]
  provider: AIProvider
  onProviderChange: (provider: AIProvider) => void
  customBaseUrl: string
  onCustomBaseUrlChange: (value: string) => void
  customApiStyle: CustomAPIStyle
  onCustomApiStyleChange: (style: CustomAPIStyle) => void
  customApiStyleLegacyNote?: boolean
  token: string
  onTokenChange: (value: string) => void
  tokenStatusText?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
  models: string[]
  model: string
  onModelChange: (model: string) => void
  modelsLoading?: boolean
  onViewModels: () => void
}

/**
 * Shared AI fields for the bot create dialog and the bot edit page: provider,
 * custom endpoint (API style + base URL), provider token and model with the
 * [View models] action on the same row. The screens own the persistence
 * context and side effects; the markup and labels are identical on both.
 */
export function BotModelFields({
  providers,
  provider,
  onProviderChange,
  customBaseUrl,
  onCustomBaseUrlChange,
  customApiStyle,
  onCustomApiStyleChange,
  customApiStyleLegacyNote,
  token,
  onTokenChange,
  tokenStatusText,
  onClearSavedToken,
  clearSavedTokenLabel,
  models,
  model,
  onModelChange,
  modelsLoading,
  onViewModels,
}: BotModelFieldsProps) {
  const t = useTranslations('bots')
  const tSettingsAi = useTranslations('settings.aiProviders')
  const providerInfo = providers.find((info) => info.name === provider)
  const tokenLabel =
    providerInfo?.credential_policy === 'optional'
      ? t('providerTokenOptionalLabel')
      : t('providerToken')

  return (
    <>
      <div className="grid gap-2">
        <Label>{t('aiProvider')}</Label>
        <Select value={provider} onValueChange={(value: AIProvider) => onProviderChange(value)}>
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {providers.map((info) => (
              <SelectItem key={info.name} value={info.name}>
                {info.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {provider === 'custom' && (
        <CustomApiStyleField
          value={customApiStyle}
          legacyNote={customApiStyleLegacyNote}
          onChange={onCustomApiStyleChange}
        />
      )}

      <div className="grid gap-4">
        {provider === 'custom' && (
          <div className="grid gap-2">
            <Label htmlFor="custom-base-url">{t('customBaseUrl')}</Label>
            <Input
              id="custom-base-url"
              type="url"
              placeholder="https://api.exemplo.com/v1"
              value={customBaseUrl}
              onChange={(e) => onCustomBaseUrlChange(e.target.value)}
              required
            />
          </div>
        )}
        <ProviderTokenField
          label={tokenLabel}
          value={token}
          onValueChange={onTokenChange}
          placeholder={tSettingsAi('tokenPlaceholderSet')}
          statusText={tokenStatusText}
          onClearSavedToken={onClearSavedToken}
          clearSavedTokenLabel={clearSavedTokenLabel}
        />
      </div>

      <div className="grid gap-2">
        <Label>{t('model')}</Label>
        <div className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <ModelCombobox
              models={models}
              value={model}
              onChange={onModelChange}
              placeholder={t('modelPlaceholder')}
              emptyText={t('noModelsFound')}
              clearLabel={t('clearModel')}
              loading={modelsLoading}
            />
          </div>
          <Button
            type="button"
            variant="outline"
            className="shrink-0"
            loading={modelsLoading}
            disabled={modelsLoading}
            onClick={onViewModels}
          >
            {t('viewModels')}
          </Button>
        </div>
      </div>
    </>
  )
}
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/components/bot-model-fields.tsx'`
Expected: `TSC src/components/bot-model-fields.tsx OK`.

Run (em `web/admin`): o probe `node -e ...` do **Verify**.
Expected: `BOT_MODEL_FIELDS_OK`.

---

## Phase 5: Telas de criação e edição

> **Execution:** non-blocking — level 5 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available. As duas telas escrevem arquivos distintos; nenhuma depende da outra.

### Task 9: `bots/page.tsx` — `CreateBotDialog` com hook e campos compartilhados

**Depends on:** [4, 7, 8]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/app/(dashboard)/bots/page.tsx'` — esperado `TSC src/app/(dashboard)/bots/page.tsx OK`; em `web/admin` (com o dev server manual em `http://localhost:3100` ativo), `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts -g "create dialog"` — esperado PASS (todos os testes de `create dialog`).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/bots/page.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: `useBotModelDiscovery` e `BotModelFields` (Tasks 7 e 8); locale en (Task 4); `DEFAULT_CUSTOM_API_STYLE` existente (`'chat_completions'`).
- Produces: `CreateBotDialog` sem auto-load, sem `handleValidate`/[Validar], sem toast de sucesso; token vazio no custom mantém o payload atual (`custom_api_key: ''` = endpoint sem autenticação); `typedToken` derivado (`token.trim() === '__redacted__' ? '' : token.trim()`) usado em `handleViewModels` (probe), `buildCreatePayload` e `missingCredential` — `__redacted__` nunca viaja como `api_key`/`custom_api_key`/`provider_api_key` (R2/R3); `canSubmit` usa `discovery.models`; `useEffect` de fechamento (`!open`) chama `discovery.clearDiscovery()`, invalidando requisição pendente e limpando a lista (o componente não desmonta ao fechar); default do estilo continua `DEFAULT_CUSTOM_API_STYLE`.

- [ ] **Step 1: Baseline**

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts -g "create dialog" --max-failures=1`
Expected: FALHAR (o modal ainda tem [Validar] e auto-load).

- [ ] **Step 2: Ajustar imports**

- Trocar `import { useState, useRef, useEffect } from 'react'` por `import { useState, useEffect } from 'react'`.
- Remover `import { ProviderTokenField } from '@/components/provider-token-field'`, `import { ModelCombobox } from '@/components/model-combobox'` e `import { CustomApiStyleField } from '@/components/custom-api-style-field'`.
- Adicionar `import { BotModelFields } from '@/components/bot-model-fields'` (no lugar deles) e `import { useBotModelDiscovery } from '@/hooks/use-bot-model-discovery'` (junto a `useToast`).
- Remover `  AIProviderValidateResponse,` da lista de imports de `@/types` (manter `AIProvider` e `CustomAPIStyle`).

- [ ] **Step 3: Substituir o estado/descoberta do `CreateBotDialog`**

Dentro de `CreateBotDialog`, substituir todo o bloco entre `const tSettingsAi = useTranslations('settings.aiProviders')` e o fechamento de `handleValidate` (inclusive) por:

```tsx
  const [formData, setFormData] = useState<CreateBotInput>({
    name: '',
    type: 'customer_service',
    provider: 'openai',
    model: '',
  })

  const queryClient = useQueryClient()

  // Write-only per-bot token: never prefilled; empty means "no override"
  // (non-custom) or "endpoint without authentication" (custom).
  const [token, setToken] = useState('')
  // The backend PUT treats the reserved redaction marker as "keep the stored
  // token"; never probe, gate or save it as a literal credential.
  const typedToken = token.trim() === '__redacted__' ? '' : token.trim()

  const discovery = useBotModelDiscovery({
    onSuccess: (list) => {
      // Keep the selection only while it still belongs to the listed models.
      setFormData((prev) => (list.includes(prev.model) ? prev : { ...prev, model: '' }))
    },
    onError: () => {
      setFormData((prev) => (prev.model ? { ...prev, model: '' } : prev))
    },
    onClear: () => {
      setFormData((prev) => (prev.model ? { ...prev, model: '' } : prev))
    },
  })

  // Closing the dialog does not unmount CreateBotDialog: invalidate any
  // in-flight View models request and clear the listed models so a late
  // answer cannot restore them or emit a toast.
  useEffect(() => {
    if (!open) discovery.clearDiscovery()
  }, [open])

  const selectedProvider = providers.find((provider) => provider.name === formData.provider)

  const handleProviderChange = (value: AIProvider) => {
    discovery.clearDiscovery()
    setToken('')
    setFormData((prev) => ({
      ...prev,
      provider: value,
      ...(value === 'custom' ? { custom_api_style: DEFAULT_CUSTOM_API_STYLE } : {}),
    }))
  }

  const handleCustomApiStyleChange = (style: CustomAPIStyle) => {
    discovery.clearDiscovery()
    setFormData((prev) => ({ ...prev, custom_api_style: style }))
  }

  const handleCustomBaseUrlChange = (value: string) => {
    discovery.clearDiscovery()
    setFormData((prev) => ({ ...prev, custom_base_url: value }))
  }

  const handleTokenChange = (value: string) => {
    setToken(value)
    discovery.clearDiscovery()
  }

  const handleViewModels = () => {
    void discovery.discoverModels({
      provider: formData.provider,
      token: typedToken,
      baseUrl: formData.custom_base_url,
      apiStyle: formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE,
    })
  }
```

- [ ] **Step 4: Ajustar `createMutation`, `buildCreatePayload`, `missingCredential`, `canSubmit` e o JSX**

No `onSuccess` de `createMutation`, substituir:

```tsx
      modelsRequestRef.current += 1
      setModels([])
      setModelsLoading(false)
      setValidating(false)
      setToken('')
```

por:

```tsx
      discovery.clearDiscovery()
      setToken('')
```

Em `buildCreatePayload`, trocar (remove a linha local e passa a usar o `typedToken` derivado no componente, com `__redacted__` ⇒ vazio):

```tsx
  const buildCreatePayload = (): CreateBotInput => {
    const typedToken = token.trim()
    const payload: CreateBotInput = {
```

por:

```tsx
  const buildCreatePayload = (): CreateBotInput => {
    const payload: CreateBotInput = {
```

Em `missingCredential`, trocar:

```tsx
  const missingCredential =
    selectedProvider?.credential_policy === 'required' &&
    !selectedProvider?.configured &&
    !token.trim()
```

por:

```tsx
  const missingCredential =
    selectedProvider?.credential_policy === 'required' &&
    !selectedProvider?.configured &&
    !typedToken
```

Em `canSubmit`, trocar:

```tsx
    (models.length === 0 || models.includes(formData.model)) &&
```

por:

```tsx
    (discovery.models.length === 0 || discovery.models.includes(formData.model)) &&
```

No JSX (dentro de `<div className="grid gap-4 py-4">` do `<DialogContent>`), substituir o bloco que vai do `<div className="grid gap-2">` do Provedor de IA (logo após o campo Bot Type) até o fechamento do `<div className="grid gap-2">` do Modelo (antes do fechamento do `<div className="grid gap-4 py-4">`) por:

```tsx
            <BotModelFields
              providers={providers}
              provider={formData.provider}
              onProviderChange={handleProviderChange}
              customBaseUrl={formData.custom_base_url ?? ''}
              onCustomBaseUrlChange={handleCustomBaseUrlChange}
              customApiStyle={formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE}
              onCustomApiStyleChange={handleCustomApiStyleChange}
              token={token}
              onTokenChange={handleTokenChange}
              models={discovery.models}
              model={formData.model}
              onModelChange={(model) => setFormData((prev) => ({ ...prev, model }))}
              modelsLoading={discovery.loading}
              onViewModels={handleViewModels}
            />
```

- [ ] **Step 5: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/app/(dashboard)/bots/page.tsx'`
Expected: `TSC src/app/(dashboard)/bots/page.tsx OK`.

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts -g "create dialog"`
Expected: PASS.

---

### Task 10: `bots/[id]/page.tsx` — edição sobre `tokenDraft` + `clearDraft`, hook e campos compartilhados

**Depends on:** [4, 7, 8]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/app/(dashboard)/bots/[id]/page.tsx'` — esperado `TSC src/app/(dashboard)/bots/[id]/page.tsx OK`; em `web/admin` (com o dev server manual em `http://localhost:3100` ativo), `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts -g "edit detail|normalization parity"` — esperado PASS.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`. Commit em PT + DCO (`git commit -s`).

**Interfaces:**
- Consumes: `useBotModelDiscovery` (incluindo `invalidateDiscovery`), `BotModelFields` (Tasks 7 e 8), `tokenDraft` do #159, `CustomApiStyleField`/`ProviderTokenField` via `BotModelFields`, locale en (Task 4).
- Produces: página sem `useEffect` de auto-load, sem `handleValidate`/[Validar] e sem switch "Endpoint sem autenticação"; `tokenDraft` preservado (`{provider, destination, value}`); `clearDraft` (`{provider, destination, kind: 'provider' | 'custom'}`) com `clearProviderToken`/`clearCustomToken` derivados; `typedToken` (`__redacted__` → vazio em qualquer provedor); `customTokenless` derivado `activeProvider === 'custom' && !typedToken && (clearCustomToken || customDestinationChanged)`; `lastDestination` + `useLayoutEffect` limpando drafts/descoberta quando um refetch muda provedor ou URL salva do custom; botão "Limpar token do bot" só quando aplicável (`savedCustomToken && !customTokenless && !customDestinationChanged`); `handleViewModels` envia `botId` (sempre no custom; não-custom só sem token digitado e sem clear pendente), `base_url`/`api_style`/`tokenless` no custom; save inalterado em estrutura (usa `typedToken`, `customTokenless` derivado e snapshots/revisão); `onSuccess` do hook atualiza `selectedModel` e, no custom, `pendingStyleValidation`/`validatedProbeKey`/`probeSnapshots` com os valores do clique; `resetModelDraft` chama `discovery.invalidateDiscovery()` e zera os drafts; `customApiStyleLegacyNote` só para bot originalmente `custom` sem estilo persistido; `customUrlValid` move de `canSaveModel` para `canSave` (`canSaveModel = validModel && !missingCredential`; `canSave = canSaveModel && customUrlValid && !styleNeedsValidation`) — Save continua bloqueado com URL inválida e `Test Bot` (`disabled={!canSaveModel}`) permanece habilitado (teste herdado do fork na Task 1); default de estilo preserva `chat_completions` do pai.

- [ ] **Step 1: Baseline**

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts -g "edit detail|normalization parity" --max-failures=1`
Expected: FALHAR (ainda há [Validar], switch e auto-load).

- [ ] **Step 2: Ajustar imports**

- Trocar `import { useState, useRef, useEffect, type ReactNode } from 'react'` por `import { useEffect, useLayoutEffect, useState, type ReactNode } from 'react'`.
- Remover `import { CustomApiStyleField } from '@/components/custom-api-style-field'`, `import { ProviderTokenField } from '@/components/provider-token-field'`, `import { ModelCombobox } from '@/components/model-combobox'` e `import { Switch } from '@/components/ui/switch'`.
- Remover `  AIProviderValidateResponse,` da lista de imports de `@/types`. MANTER o import `{ Select, SelectContent, SelectItem, SelectTrigger, SelectValue }` de `@/components/ui/select` — ele continua usado no select de tipo de regra da aba Escalação.
- Adicionar `import { BotModelFields } from '@/components/bot-model-fields'` e `import { useBotModelDiscovery } from '@/hooks/use-bot-model-discovery'` (junto a `useToast`).

- [ ] **Step 3: Substituir o estado de token/clear/discovery**

Substituir o bloco de `selectedProvider`/`tokenDraft`/`customTokenless`/`clearProviderToken`/`models`/`modelsLoading`/`validating`/`selectedModel`/`modelsRequestRef` por:

```tsx
  const [selectedProvider, setSelectedProvider] = useState<AIProvider | null>(null)
  // Write-only token: never prefilled with a saved token (the API only ever
  // returns it redacted); empty means "keep the stored credential". Bound to
  // the provider and custom destination it was typed for, so a refetch cannot
  // send it to another one.
  const [tokenDraft, setTokenDraft] = useState<{
    provider: AIProvider
    destination: string
    value: string
  } | null>(null)
  // Pending "remove bot token": non-custom sends clear_provider_api_key;
  // custom switches the endpoint to tokenless. Bound like the token draft so
  // a refetch that moves the provider or destination drops it.
  const [clearDraft, setClearDraft] = useState<{
    provider: AIProvider
    destination: string
    kind: 'provider' | 'custom'
  } | null>(null)
  // null = untouched (the bot's saved model is selected); '' = user cleared
  // it; anything else = a model picked from the list.
  const [selectedModel, setSelectedModel] = useState<string | null>(null)
```

E remover a função local `clearDiscovery` (bloco `// Any change to the inputs discovery depends on invalidates ...` até o fechamento de `clearDiscovery`).

- [ ] **Step 4: Substituir o bloco derivado de destino/token/probe e criar o hook + reset de refetch**

Substituir todo o bloco entre `const savedCustomApiStyle: CustomAPIStyle =` e `validatedProbeKey !== currentProbeKey` (inclusive) por:

```tsx
  const savedCustomApiStyle: CustomAPIStyle =
    bot?.config?.custom_api_style === 'responses' ? 'responses' : 'chat_completions'
  const savedCustomApiStyleRaw = bot?.config?.custom_api_style ?? ''
  const hasSavedCustomApiStyle = Boolean(bot?.config?.custom_api_style)
  // Legacy compatibility note only applies to bots originally saved as custom
  // without an API style; a converted non-custom bot must show the normal help.
  const customApiStyleLegacyNote = bot?.provider === 'custom' && !hasSavedCustomApiStyle
  // Non-secret counter of the stored credential, loaded with the bot. Echoed
  // on save (Task 45) and bound into the probe key below so a cross-session
  // token replacement cannot ride an old probe success.
  const savedCustomApiKeyRevision = bot?.config?.custom_api_key_revision ?? 0
  const activeCustomApiStyle: CustomAPIStyle = config.custom_api_style ?? savedCustomApiStyle
  const savedCustomBaseUrlRaw = bot?.config?.custom_base_url ?? ''
  const savedCustomBaseUrl = normalizeBaseUrl(savedCustomBaseUrlRaw)
  // The probe's captured snapshots stay the Save baseline; a background
  // refetch must not rebase the write onto another session's endpoint.
  const saveBaseline: EndpointSnapshot = probeSnapshots ?? {
    baseUrlRaw: savedCustomBaseUrlRaw,
    apiStyleRaw: savedCustomApiStyleRaw,
    apiKeyRevision: savedCustomApiKeyRevision,
  }
  const currentCustomBaseUrlRaw = (config.custom_base_url ?? savedCustomBaseUrlRaw).trim()
  const currentCustomBaseUrl = normalizeBaseUrl(currentCustomBaseUrlRaw)
  const customDestination = currentCustomBaseUrl || currentCustomBaseUrlRaw
  const savedCustomBaseUrlKey = savedCustomBaseUrl || savedCustomBaseUrlRaw.trim()
  const customDestinationChanged = customDestination !== savedCustomBaseUrlKey
  const tokenDestination = activeProvider === 'custom' ? customDestination : ''
  // Guard the refetch render itself, then discard the drafts so switching
  // back cannot revive them.
  const token = tokenDraft?.provider === activeProvider && tokenDraft.destination === tokenDestination
    ? tokenDraft.value
    : ''
  const setToken = (value: string) =>
    setTokenDraft(value ? { provider: activeProvider, destination: tokenDestination, value } : null)
  const clearKind =
    clearDraft?.provider === activeProvider && clearDraft.destination === tokenDestination
      ? clearDraft.kind
      : null
  const clearProviderToken = activeProvider !== 'custom' && clearKind === 'provider'
  const clearCustomToken = activeProvider === 'custom' && clearKind === 'custom'
  const setPendingClear = (kind: 'provider' | 'custom') =>
    setClearDraft({ provider: activeProvider, destination: tokenDestination, kind })
  useEffect(() => {
    setTokenDraft(null)
    setClearDraft(null)
  }, [activeProvider, tokenDestination])
  // The backend PUT treats the reserved redaction marker as "keep the stored
  // token"; never probe, gate or save it as a literal credential (any provider).
  const typedToken = token.trim() === '__redacted__' ? '' : token.trim()
  // Custom empty token: the stored token is preserved only for the same
  // destination. A new destination or "Remove bot token" runs tokenless; a
  // typed token always wins and cancels the tokenless mode.
  const customTokenless =
    activeProvider === 'custom' &&
    !typedToken &&
    (clearCustomToken || customDestinationChanged)
  // An unprobed draft may keep the persisted model and credential, but not
  // silently move them to a different destination. In keep-stored mode the
  // key also carries the loaded credential revision; a typed token or
  // tokenless is its own credential and needs no revision binding.
  const savedProbeKey = JSON.stringify([
    savedCustomBaseUrlKey, '', false, savedCustomApiStyle,
    savedCustomApiKeyRevision,
  ])
  const currentProbeKey = JSON.stringify([
    customDestination,
    typedToken,
    customTokenless,
    activeCustomApiStyle,
    typedToken === '' && !customTokenless ? savedCustomApiKeyRevision : 0,
  ])
  const styleNeedsValidation =
    activeProvider === 'custom' &&
    (pendingStyleValidation || currentProbeKey !== savedProbeKey) &&
    validatedProbeKey !== currentProbeKey

  const discovery = useBotModelDiscovery({
    onSuccess: (list) => {
      // A picked model not served by the current list is dropped; the
      // untouched state (null) keeps the bot's saved model selected and the
      // saved model stays offered through modelOptions.
      setSelectedModel((prev) => (prev !== null && !list.includes(prev) ? null : prev))
      if (activeProvider === 'custom') {
        setPendingStyleValidation(true)
        setValidatedProbeKey(currentProbeKey)
        setProbeSnapshots({
          baseUrlRaw: savedCustomBaseUrlRaw,
          apiStyleRaw: savedCustomApiStyleRaw,
          apiKeyRevision: savedCustomApiKeyRevision,
        })
      }
    },
    onError: () => {
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
    },
    onClear: () => {
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
    },
  })

  // Last persisted provider/destination seen; a background refetch that moves
  // either (and no explicit user draft pins it) resets the listed models,
  // the pending pick and the probe state before any click can use them.
  const [lastDestination, setLastDestination] = useState<{
    provider: AIProvider
    baseUrlKey: string
  } | null>(null)
  const destinationRefetched = lastDestination !== null && (
    (selectedProvider === null && lastDestination.provider !== activeProvider) ||
    (activeProvider === 'custom' &&
      !config.custom_base_url?.trim() &&
      lastDestination.baseUrlKey !== savedCustomBaseUrlKey)
  )
  useLayoutEffect(() => {
    if (!bot || (lastDestination?.provider === activeProvider &&
      lastDestination.baseUrlKey === savedCustomBaseUrlKey)) return
    setLastDestination({ provider: activeProvider, baseUrlKey: savedCustomBaseUrlKey })
    if (!destinationRefetched) return
    setTokenDraft(null)
    setClearDraft(null)
    discovery.clearDiscovery()
  }, [bot, lastDestination, activeProvider, savedCustomBaseUrlKey, destinationRefetched])
```

- [ ] **Step 5: Atualizar `modelOptions`, `validModel`, `canClearSavedToken`, `missingCredential`, `canSaveModel`/`canSave` e remover o auto-load/reset**

1. Em `modelOptions` e `validModel`, trocar `models` por `discovery.models` (em `!discovery.models.includes(...)`, `[bot.model, ...discovery.models]`, `: discovery.models` e `discovery.models.includes(activeModel)`).
2. Em `canClearSavedToken`, trocar:

```tsx
  const canClearSavedToken =
    activeProvider === 'custom' ? savedCustomToken && !customTokenless : hasOwnToken
```

por:

```tsx
  const canClearSavedToken =
    activeProvider === 'custom'
      ? savedCustomToken && !customTokenless && !customDestinationChanged
      : hasOwnToken
```

3. Em `missingCredential`, trocar `!token.trim() &&` por `!typedToken &&`.
4. Remover o bloco `useEffect` de auto-load (do comentário `// Silent auto-load when the bot opens or the provider changes:` até `}, [loadedBotId, activeProvider])`, incluindo `const loadedBotId = bot?.id`).
5. Substituir `resetModelDraft` por:

```tsx
  const resetModelDraft = () => {
    // Invalidate in-flight discovery so a late answer cannot restore models,
    // snapshots or emit a toast after the reset; the listed models stay and
    // are refreshed on demand by [View models].
    discovery.invalidateDiscovery()
    setSelectedProvider(null)
    setSelectedModel(null)
    setToken('')
    setClearDraft(null)
    setPendingStyleValidation(false)
    setValidatedProbeKey(null)
    setProbeSnapshots(null)
  }
```

6. Em `canSaveModel`/`canSave`, mover `customUrlValid` para `canSave` — mantém o Save bloqueado com URL inválida em rascunho e o `Test Bot` habilitado (ele testa o bot persistido; o teste herdado do fork na Task 1 espera `Test Bot` habilitado com `https://api.exemplo.com/v1?trace=1`). Trocar:

```tsx
  const customUrlValid = activeProvider !== 'custom' || currentCustomBaseUrl !== ''
  const canSaveModel = validModel && !missingCredential && customUrlValid
  // Validation gating blocks saving only; Test Bot tests the persisted bot.
  const canSave = canSaveModel && !styleNeedsValidation
```

por:

```tsx
  const customUrlValid = activeProvider !== 'custom' || currentCustomBaseUrl !== ''
  const canSaveModel = validModel && !missingCredential
  // Validation gating blocks saving only; Test Bot tests the persisted bot.
  const canSave = canSaveModel && customUrlValid && !styleNeedsValidation
```

- [ ] **Step 6: Atualizar `handleSave` para `typedToken`**

No `handleSave` (bloco do provider `custom` e do não-custom), trocar:

```tsx
      if (urlEdited || styleEdited || customToken || customTokenless || probeSnapshots) {
```

por:

```tsx
      if (urlEdited || styleEdited || typedToken || customTokenless || probeSnapshots) {
```

e:

```tsx
      } else if (customToken) {
        botPayload.custom_api_key = customToken
```

por:

```tsx
      } else if (typedToken) {
        botPayload.custom_api_key = typedToken
```

e:

```tsx
    } else if (token.trim()) {
      botPayload.provider_api_key = token.trim()
```

por:

```tsx
    } else if (typedToken) {
      botPayload.provider_api_key = typedToken
```

- [ ] **Step 7: Substituir `handleValidate`/`handleClearSavedToken` pelos handlers compartilhados**

Remover o bloco de `handleValidate` (comentário `// [Validar] sends the typed token ...` até o fechamento da função) e a `handleClearSavedToken` atual, e inserir no lugar:

```tsx
  // [View models] is the single validation/listing action: the shared hook
  // builds the request, guards stale responses and shows the error toast.
  const handleViewModels = () => {
    if (!bot) return
    // A pending non-custom removal has no effective typed token: omit bot_id
    // so validation uses the global/env credential the save will leave active
    // instead of the stored override that is about to be cleared.
    const omitBotId = activeProvider !== 'custom' && clearProviderToken && !typedToken
    void discovery.discoverModels({
      provider: activeProvider,
      token: typedToken,
      botId: omitBotId ? undefined : botId,
      baseUrl: currentCustomBaseUrlRaw,
      apiStyle: activeCustomApiStyle,
      tokenless: customTokenless,
    })
  }

  const handleProviderChange = (value: AIProvider) => {
    if (value === 'custom' || activeProvider === 'custom') {
      setPendingStyleValidation(true)
      setValidatedProbeKey(null)
    }
    if (value === 'custom') {
      // Returning to custom restores the saved style instead of keeping an
      // abandoned unsaved draft; a bot without a saved style uses the parent
      // default (Chat Completions).
      setConfig((prev) => {
        if (prev.custom_api_style === undefined) return prev
        const next = { ...prev }
        delete next.custom_api_style
        return next
      })
    }
    setSelectedProvider(value)
    // Switching provider clears the typed token, pending clear flags, the
    // listed models and the selection; the previous provider's stored token
    // is not inherited (the backend clears it on save).
    setToken('')
    setClearDraft(null)
    discovery.clearDiscovery()
    setHasChanges(true)
  }

  const handleCustomApiStyleChange = (style: CustomAPIStyle) => {
    discovery.clearDiscovery()
    setConfig({ ...config, custom_api_style: style })
    setPendingStyleValidation(true)
    setValidatedProbeKey(null)
    setHasChanges(true)
  }

  const handleCustomBaseUrlChange = (value: string) => {
    discovery.clearDiscovery()
    setConfig({ ...config, custom_base_url: value })
    setHasChanges(true)
  }

  const handleTokenChange = (value: string) => {
    setToken(value)
    // Only an effective credential replaces a pending clear/tokenless mode:
    // whitespace and the redaction marker (any provider) keep the clear.
    const effective = value.trim() === '__redacted__' ? '' : value.trim()
    if (effective) {
      setClearDraft(null)
    }
    discovery.clearDiscovery()
    setHasChanges(true)
  }

  // Clearing a stored token: non-custom sends clear_provider_api_key on the
  // update; custom has no such flag, so clearing switches the endpoint to
  // tokenless, the existing contract.
  const handleClearSavedToken = () => {
    if (activeProvider === 'custom') {
      setPendingClear('custom')
    } else {
      setPendingClear('provider')
    }
    setToken('')
    discovery.clearDiscovery()
    setHasChanges(true)
  }
```

- [ ] **Step 8: Substituir o JSX dos campos de IA pelo componente compartilhado**

Em `TabsContent value="general"`, substituir o bloco JSX que vai do `<div className="space-y-2">` do Provedor de IA (logo após `<CardContent className="space-y-6">`) até o fechamento do `<div className="space-y-2">` do Modelo (antes do bloco de Temperatura) por:

```tsx
                <BotModelFields
                  providers={providers}
                  provider={activeProvider}
                  onProviderChange={handleProviderChange}
                  customBaseUrl={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                  onCustomBaseUrlChange={handleCustomBaseUrlChange}
                  customApiStyle={activeCustomApiStyle}
                  onCustomApiStyleChange={handleCustomApiStyleChange}
                  customApiStyleLegacyNote={customApiStyleLegacyNote}
                  token={token}
                  onTokenChange={handleTokenChange}
                  tokenStatusText={tokenStatusText}
                  onClearSavedToken={canClearSavedToken ? handleClearSavedToken : undefined}
                  clearSavedTokenLabel={tBots('clearBotToken')}
                  models={modelOptions}
                  model={activeModel}
                  onModelChange={(model) => {
                    setSelectedModel(model)
                    setHasChanges(true)
                  }}
                  modelsLoading={discovery.loading}
                  onViewModels={handleViewModels}
                />
```

(O bloco de Temperatura, `maxTokens`, `confidenceThreshold` e as demais abas ficam inalterados. Conferir que não sobrou nenhuma referência a `customToken`, `setCustomTokenless`, `modelsLoading`, `validating`, `modelsRequestRef`, `handleValidate`, `clearDiscovery` local ou `t('customApiKeyKeepPlaceholder')`.)

- [ ] **Step 9: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/app/(dashboard)/bots/[id]/page.tsx'`
Expected: `TSC src/app/(dashboard)/bots/[id]/page.tsx OK`.

Run (em `web/admin`, com o dev server manual em `http://localhost:3100` ativo): `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts -g "edit detail|normalization parity"`
Expected: PASS.

---

## Critérios de aceite da spec

- [ ] **R1** — `CreateBotDialog` e a página de edição usam os mesmos componentes (`BotModelFields`, `useBotModelDiscovery`); nenhuma das telas duplica markup/labels/hints do bloco de IA, montagem do request, guarda de resposta obsoleta, loading ou toast de erro.
- [ ] **R1** — Ordem e conteúdo dos campos idênticos nas duas telas: Provedor de IA; Padrão da API (somente custom; default `chat_completions` do pai em custom novo/sem estilo salvo; estilo salvo/dormente respeitado; nota de legado só para bot originalmente `custom` sem estilo persistido — bot convertido mostra a ajuda normal); URL base (custom, placeholder `https://api.exemplo.com/v1`); Token do provedor (label único "Token do provedor (opcional)" para `credential_policy === 'optional'` e "Token do provedor" para obrigatórios; placeholder `type to set/update`); Modelo com [Ver modelos] à direita na mesma linha.
- [ ] **R1** — `ProviderTokenField`: botão [Validar] só renderiza com `onValidate`; `AIProvidersSettings` inalterada e com [Validar] funcional comprovado por `e2e/ai-providers-settings.spec.ts`; sem badge `opcional`; props órfãs removidas (`optional`, `optionalLabel`, `validateDisabled`, `disabled`).
- [ ] **R1** — Troca de provedor limpa token digitado, modelos/seleção, drafts de clear/sem-auth e invalida requisições em voo; entrar/sair de custom invalida o probe da edição.
- [ ] **R2** — `tokenDraft` preservado; `clearDraft` vinculado a provedor+destino; switch "Endpoint sem autenticação" removido; "Limpar token do bot" permanece quando aplicável; criação sem token = endpoint sem auth (`custom_api_key: ''`); edição mesma URL + token vazio = preserva token (`bot_id` na validação, `custom_api_key_revision` no save); edição URL alterada + token vazio = `tokenless: true` na validação e no save; "Limpar token do bot" (custom) = `tokenless: true`; token digitado sempre vence (`api_key`, cancela clear/tokenless) somente quando é credencial efetiva (espaços e `__redacted__` mantêm a limpeza/tokenless em qualquer provedor); não-custom mantém `bot_id` na validação sem token (omitido com limpeza pendente), `clear_provider_api_key: true` ao salvar após limpar e cancelamento da limpeza por token efetivo; refetch que muda provedor/URL salva limpa drafts/lista/seleção/probe de forma síncrona.
- [ ] **R3** — [Validar] e auto-load removidos das duas telas; lista começa vazia até o clique em [Ver modelos]; botão outline à direita do Modelo, loading/desabilitado e sem dupla requisição; request via `api.post` conforme R3; sucesso sem toast; criação mantém seleção só se ainda listada; edição derruba só escolha pendente que saiu da lista e preserva `modelOptions` (modelo salvo sempre ofertado); edição custom marca `pendingStyleValidation`/`validatedProbeKey` e captura `probeSnapshots`; mudanças limpam lista/seleção e incrementam geração; gating de save preservado; fechar o modal, desmontar a tela ou salvar (`resetModelDraft`) invalida requisições pendentes sem restaurar modelos/snapshots nem emitir toast.
- [ ] **R4** — Falha do [Ver modelos] limpa lista/seleção, encerra loading e mostra toast `variant: 'error'` com título `bots.modelsFetchFailed` e descrição = mensagem pública do backend ou `bots.modelsFetchErrorHint`; respostas obsoletas nunca emitem toast nem alteram estado/loading; todas as chaves novas nos três locales; órfãs removidas; `validate`/`validating`/`tokenAccepted`/`tokenRejected` mantidas para `ProviderTokenField`/`AIProvidersSettings`.
- [ ] Backend Go, `e2e/settings.spec.ts`, `e2e/bots.spec.ts` e demais campos dos formulários de bot fora do escopo ficam inalterados; defaults do pai (Chat Completions na criação, 64.000 tokens) preservados.

## Testes

- `web/admin/e2e/bots-custom.spec.ts` (Task 1, baseline vermelho contra o código atual): base do fork #42 adaptada — criação (labels obrigatório/opcional, ausência de badge/Validate, [Ver models] ao lado do Modelo, sem auto-load, payload custom com/sem token, `__redacted__` na criação tratado como credencial vazia (custom: sem `api_key` no probe e `custom_api_key: ''` no create; não-custom: probe sem `api_key`, create sem `provider_api_key` e create bloqueado no gating de credencial obrigatória quando o provedor não está configurado), default Chat Completions, troca de estilo limpa lista, seleção mantida só se listada, loading/duplo clique, toast com `invalid base_url`/fallback, resposta obsoleta ignorada, fechamento do modal invalidando requisição pendente) e edição (sem auto-load nem `/ai/custom-models`, `bot_id`/`api_key`/`tokenless`/`base_url`/`api_style`, URL nova + token vazio → `tokenless`, URL igual + token vazio → `bot_id` + revisão, "Remove bot token" → `tokenless`, espaços/`__redacted__` mantêm clear e token efetivo cancela, não-custom com `bot_id`/`clear_provider_api_key`/cancelamento/omissão com clear, marcador nunca vira `api_key`, ausência do switch, modelo salvo ofertado, falha limpa lista/seleção, toast com mensagem do backend, salvar invalida requisição pendente, snapshots/409, refetch que limpa token/clear/descoberta, reconversão, conversão com default Chat Completions sem nota de legado, lista vazia, re-bloqueio de save, parcial, revisão obsoleta, normalização) + regressões da cadeia (max_tokens zero/ausente/positivo e limpar/digitar/salvar, refetch equivalente preservando token, refetch de provedor descartando token, URLs inválidas com toast e bloqueando salvar — o teste herdado `editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save` mantém `Test Bot` habilitado com URL inválida, pois a Task 10 move `customUrlValid` para `canSave`).
- `web/admin/e2e/ai-providers-settings.spec.ts` (Task 2): baseline verde antes da Task 6; reexecutado na Task 6 e no gate.
- `web/admin/e2e/settings.spec.ts` inalterado e passando; `web/admin/e2e/bots.spec.ts` não editado.
- Gate final (controller, após as Tasks 1–10 aprovadas e commitadas, com `code-review-graph update` antes de cada commit):
  - `cd web/admin; npx tsc --noEmit` — exit 0;
  - `$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'; $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'; cd web/admin; npm run build` — exit 0;
  - `cd web/admin; npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts e2e/ai-providers-settings.spec.ts e2e/settings.spec.ts` (dev server manual em :3100 ativo) — todos verdes;
  - `git diff --exit-code 626b27ac -- web/admin/e2e/settings.spec.ts` (na raiz) — exit 0 (arquivo inalterado);
  - `cd web/admin; npx playwright test -c playwright.local.config.ts` (dev server manual em :3100 ativo) — suíte completa verde;
  - paridade recursiva das chaves de `bots` em pt-BR/en/es (mesmo probe da Task 5) e presença das 4 chaves novas nos três locales;
  - checks Go inalterados (sem mudança em Go): `go vet ./...`, `go build ./...`, `go test ./...` (skips de Windows pré-existentes documentados).

## Riscos

- **`tokenDraft` × `lastDestination`:** o token digitado continua vinculado a provedor+destino pelo `tokenDraft`; o `lastDestination`/`destinationRefetched`/`useLayoutEffect` serve só para limpar descoberta/seleção/probe em refetch de provedor/URL salva (incluindo o clique imediato em [Ver models] antes dos efeitos passivos). Sem ele, o teste `an immediate View models click on refetch drops the old token and discovery` falharia ao manter o pick antigo; com ele, os testes de baseline de probe com rascunho explícito de URL (`a refetch between validation and Save keeps the probed snapshot baseline`) seguem passando porque `config.custom_base_url` preenchido desliga o gatilho.
- **Clear pendente vinculado (`clearDraft`):** refetch que muda provedor ou URL salva cancela a remoção pendente e não deixa o save remover o token do destino/provedor novo; um token efetivo cancela o draft; espaços e `__redacted__` o mantêm. Coberto pelos testes de `Remove bot token`, `whitespace or the redaction marker...`, `non-custom redaction marker...` e `a provider refetch cancels the pending removal of the previous bot token`.
- **Default de estilo (PR 6):** a spec do fork #42 previa `responses` em criação/conversão; no pai vale `chat_completions` (`DEFAULT_CUSTOM_API_STYLE`) e a Task 1/9/10 ajusta os testes de criação/conversão para isso. Bots com `custom_api_style` salvo/dormente continuam respeitados.
- **Token vazio em URL nova:** na edição, mudar a URL com token vazio agora envia `tokenless: true` (antes o backend respondia 400 "base_url differs..."); o backend já aceita `tokenless` no validate e no PUT. Coberto por `changed destination with an empty token runs tokenless on View models and save` e `invalid URLs are rejected...`.
- **Placeholder do token unificado:** a edição passa a exibir `type to set/update` (via `settings.aiProviders.tokenPlaceholderSet`) em vez de "Leave blank to keep the current token"; os e2e usam o novo placeholder e a chave antiga é removida.
- **Erro sem mensagem do backend:** o hook não usa o texto sintetizado `API Error: <status>` do `ApiError` e cai no fallback traduzido (`modelsFetchErrorHint`), cobrindo rede/timeout e envelopes sem `error.message`.
- **Ordem dos commits:** a Task 6 deixa temporariamente erros de tipo em `bots/page.tsx`/`bots/[id]/page.tsx` (props removidas) e as Tasks 9/10 só ficam verdes quando a respectiva tela muda; por isso `Test-TaskTypes` tolera diagnósticos em outros arquivos e o `npx tsc --noEmit` global só é exigido no gate final. As Tasks 9 e 10 podem ser executadas em qualquer ordem (arquivos distintos), mas cada uma exige as Tasks 4, 7 e 8 aprovadas/commitadas.
- **Testes e2e com espera negativa:** as asserções de "nenhuma requisição/toast" usam `settle` (`waitForTimeout(250)`) após a UI estabilizar; são pequenas e determinísticas com os mocks locais, mas podem precisar de ajuste se o dev server estiver lento.
- **Sem runner unitário no `web/admin`:** a cobertura de UI é Playwright; o hook e o componente são exercitados via e2e + `Test-TaskTypes`/probes estáticos, e `npm run build` cobre o TypeScript estrito.

## Handoff

**Plan complete and saved to `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/plano-bot-view-models-tokendraft.md` (spec no mesmo diretório). Execution will be Subagent-Driven: one fresh subagent per task, each dispatched the moment its `Depends on:` tasks are approved and committed and its files are free — no phase barriers, maximum parallelism, review after every task.**

- **REQUIRED SUB-SKILL:** Use superpowers:subagent-driven-development
- Ordem de despacho (grafo de dependências): Task 1 imediatamente (única da Fase 1; baseline vermelho contra o código original). Após a Task 1 aprovada e commitada, Tasks 2, 3, 4 e 7 (Fase 2). Com as dependências de cada uma: Tasks 5 e 6 (Fase 3); depois Task 8 (Fase 4); por fim Tasks 9 e 10 (Fase 5), em qualquer ordem entre si. Nenhuma fase é barreira: cada task sai assim que seus `Depends on:` estão aprovados/commitados e seus arquivos livres.
- O controlador commita apenas o arquivo de cada task após aprovação, rodando `code-review-graph update` antes de cada commit e usando `git commit -s` (PT + DCO).
