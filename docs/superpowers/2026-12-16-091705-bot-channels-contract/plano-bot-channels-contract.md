# Bot Channels Contract Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Alinhar o tipo `Bot` e os consumidores do admin ao contrato real do backend (`channels`: array de ids de canais), fazendo a lista de bots exibir a contagem real de canais e o detalhe do bot marcar os canais já atribuídos.

**Architecture:** Mudança de contrato somente no frontend admin (`web/admin`). O tipo `Bot` em `src/types/index.ts` passa a declarar `channels?: string[]` (ids; o backend serializa slice nil como `null`), os três pontos que liam `channel_ids` (`bots/page.tsx` e `bots/[id]/page.tsx`) passam a ler `bot.channels`, e dois fixtures e2e que ainda usavam `channel_ids` são alinhados (um deles tipado como `Bot`, que quebraria o type-check). Nenhuma mudança de backend.

**Tech Stack:** Next.js 16 + React 19 + TypeScript 5.7 (`web/admin`); Playwright (`web/admin/e2e`); backend Go apenas como referência do contrato (`internal/domain/entity/bot.go`, `internal/api/handlers/bot.go`).

## Global Constraints

- Escopo apenas `web/admin` (mais docs). Nenhuma mudança em `internal/`, `cmd/`, `web/admin/package*.json` ou qualquer outro arquivo de backend.
- Contrato do backend: `entity.Bot.Channels []string` com tag `json:"channels"` (`internal/domain/entity/bot.go:133`), sem `omitempty` (slice nil serializa como `null`); `BotHandler.List`/`Get` respondem `entity.Bot` diretamente; as queries de leitura usam `COALESCE(channels::text[], ARRAY[]::text[])` (caso normal: array, vazio quando não há canal). Não existe `channel_ids` no backend.
- Tipo no admin: `Bot.channels?: string[]` (ids). Consumidores usam optional chaining/fallback (`bot.channels?.length || 0`, `bot.channels?.includes(...)`, `bot.channels || []`) para tolerar `undefined` e `null` em runtime.
- Nenhum código trata `Bot.channels` como `Channel[]` (objeto expandido). `channel_ids` desaparece de `web/admin/src` e `web/admin/e2e`.
- Sem testes unitários em `web/admin/src`: a mudança é de contrato de tipo; a verificação principal é type-check (`tsc --noEmit`) mais greps. E2E existentes: `e2e/bots-custom.spec.ts` (fixture tipada `Bot`) e `e2e/dashboard.spec.ts` (mock JSON) são alinhados; `e2e/bots.spec.ts` é estendido pela Task 6 para verificar a contagem na lista e **Remove**/**Assign** no detalhe (cobre a Verificação 2 manual dispensada por decisão do operador — desvio registrado).
- O type-check compila o projeto inteiro (`web/admin/tsconfig.json` inclui `**/*.ts` e `**/*.tsx`, inclusive `e2e/`). As tasks do grafo com `tsc` são serializadas (uma por fase, ver `Depends on:`), cada executor roda seus próprios comandos na sua sessão (não há helper compartilhado) e a verificação funcional manual (fora do grafo) foi dispensada por decisão do operador (desvio registrado; substituída pela Task 6, sem stack).
- Preparo de dados descartáveis via API só é permitido com os três nomes exatos registrados em local recuperável antes do primeiro `POST` de criação, e limpeza obrigatória por ID/nome, inclusive em falha; nunca excluir bots ou canais preexistentes.
- Cada task do grafo (Tasks 1–6) escreve exatamente um arquivo; só o controller commita esses arquivos, um a um, após o implementador reportar. O implementador deixa as mudanças não commitadas. A verificação estática obrigatória é etapa do controller fora do grafo de tasks — nenhum arquivo artificial é criado para satisfazê-lo.
- `web/admin/package-lock.json` pode aparecer modificado pelo `npm install` em background; não faz parte da mudança e não deve ser commitado (controller restaura antes do PR com `git checkout -- web/admin/package-lock.json`).
- Não refatorar código adjacente (inclusive o `useState(() => ...)` existente do detalhe): trocar somente os campos/expressões indicados.

## Setup (controller — obrigatório antes de despachar a Fase 1)

- [ ] Confirmar que o `node_modules` do admin está instalado (o `npm install` em background roda no worktree; nenhuma task executa `npm install`).

Run (raiz do repo): `Test-Path web/admin/node_modules/typescript/bin/tsc -PathType Leaf`
Expected: `True`.

- [ ] **Confirmação autenticada do contrato na stack local (com o operador).** Executar com a stack de pé (`http://localhost:8081`), usando o login normal `POST /auth/login` com as credenciais do operador (`Get-Credential`), antes de despachar qualquer task. Se o operador não puder autenticar ou o login falhar (ex.: HTTP 401), **marcar a execução como BLOQUEADA** e não despachar nenhuma task. Não ativar tracing/transcrição, não exportar sessão e não registrar credenciais, tokens, cabeçalhos ou corpos de login.

Carregar as funções abaixo na sessão PowerShell do controller e rodar o bloco final; ele apenas lê lista e detalhe, sem alterar dados:

```powershell
function Invoke-StackApi([string]$method, [string]$path, $headers, $body) {
  $req = @{ Uri = "http://localhost:8081/api/v1$path"; Method = $method; UseBasicParsing = $true; ErrorAction = 'Stop' }
  if ($headers) { $req.Headers = $headers }
  if ($null -ne $body) { $req.ContentType = 'application/json'; $req.Body = $body | ConvertTo-Json -Depth 5 -Compress }
  try { $r = Invoke-WebRequest @req } catch { throw "$method $path falhou (HTTP $([int]$_.Exception.Response.StatusCode); 0 = sem resposta)." }
  $parsed = if ($r.Content) { $r.Content | ConvertFrom-Json } else { $null }
  [pscustomobject]@{ Status = [int]$r.StatusCode; Body = $parsed }
}

function Get-StackAuth {
  $cred = Get-Credential -Message 'Credenciais do admin da stack local (operador)'
  if (-not $cred) { throw 'Login cancelado: execução bloqueada.' }
  $login = Invoke-StackApi POST '/auth/login' $null @{
    email = $cred.UserName; password = $cred.GetNetworkCredential().Password
  }
  if ($login.Status -ne 200 -or -not $login.Body.data.access_token) { throw 'Login falhou: execução bloqueada.' }
  @{ Authorization = "Bearer $($login.Body.data.access_token)" }
}

# Valida o JSON original decodificado, sem empacotar/converter/aplicar fallback.
function Assert-BotChannels($origin, $bot) {
  if (-not $bot -or $bot -is [array] -or
      'channels' -cnotin $bot.PSObject.Properties.Name -or
      $bot.channels -isnot [array] -or
      'channel_ids' -cin $bot.PSObject.Properties.Name) {
    throw "$origin (id=$($bot.id)): esperado channels array presente e channel_ids ausente."
  }
  foreach ($c in $bot.channels) {
    if ($c -isnot [string]) { throw "$origin (id=$($bot.id)): channels contém elemento não string." }
  }
}

& {
  $auth = Get-StackAuth
  $list = Invoke-StackApi GET '/bots' $auth
  if ($list.Status -ne 200) { throw "GET /bots: esperado HTTP 200, obtido $($list.Status)." }
  $bots = $list.Body.data
  if ($bots -isnot [array] -or $bots.Count -eq 0) { throw 'GET /bots: esperado array não vazio em data.' }
  foreach ($bot in $bots) { Assert-BotChannels 'GET /bots' $bot }
  $detail = Invoke-StackApi GET "/bots/$($bots[0].id)" $auth
  if ($detail.Status -ne 200) { throw "GET /bots/$($bots[0].id): esperado HTTP 200, obtido $($detail.Status)." }
  Assert-BotChannels "GET /bots/$($bots[0].id)" $detail.Body.data
  Write-Host 'GET /bots: HTTP 200'
  foreach ($bot in $bots) { Write-Host "bot id=$($bot.id) channels=$(ConvertTo-Json -InputObject @($bot.channels) -Compress)" }
  Write-Host "GET /bots/$($detail.Body.data.id): HTTP 200"
  Write-Host "detail id=$($detail.Body.data.id) channels=$(ConvertTo-Json -InputObject @($detail.Body.data.channels) -Compress)"
}
```

Expected: registrar somente `GET /bots: HTTP 200`, `GET /bots/<id>: HTTP 200` e os payloads sanitizados (`id` e array `channels` de cada bot da lista e do detalhe); todos os `channels` devem ser array JSON de strings, com `channel_ids` ausente. Em caso de falha/cancelamento do login, execução bloqueada.

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `web/admin/src/types/index.ts` | `Bot`: remove `channel_ids` e `channels?: Channel[]`; declara `channels?: string[]` (ids) | 1 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | contagem de canais no card via `bot.channels?.length \|\| 0` | 2 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | remove referência legada em `setSelectedChannels` (estado não lido) e detecta canal atribuído via `bot.channels?.includes(channel.id)` | 3 |
| `web/admin/e2e/bots-custom.spec.ts` | fixture `customBot` (tipada `Bot`): `channel_ids: []` → `channels: []` | 4 |
| `web/admin/e2e/dashboard.spec.ts` | mock JSON da lista de bots alinhado a `channels: []` | 5 |
| `web/admin/e2e/bots.spec.ts` | estende a suíte: contagem `1`/`0` na lista e **Remove**/**Assign** no detalhe | 6 |

---

## Phase 1: Tipo `Bot`

> **Execution:** non-blocking — level 1 of the dependency graph. 1 task, one subagent each, dispatched immediately after the Setup.

### Task 1: Tipo `Bot` — `channels?: string[]`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts` (linhas 655-670)

**Verify:** Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — Expected: exit 1 com diagnósticos de `channel_ids` apenas em `src/app/(dashboard)/bots/page.tsx`, `src/app/(dashboard)/bots/[id]/page.tsx` e `e2e/bots-custom.spec.ts`; **nenhum** diagnóstico em `src/types/index.ts` e nenhum erro de sintaxe/execução.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato do backend (`entity.Bot.Channels []string` / `json:"channels"`) e confirmação autenticada de HTTP 200 + payloads sanitizados de lista/detalhe registrada no Setup.
- Produces: `Bot.channels?: string[]` (ids dos canais atribuídos); remove `Bot.channel_ids` e `Bot.channels?: Channel[]`. Tasks 2, 3 e 4 consomem; Task 5 não consome o tipo, mas é serializada após as tasks de `tsc`.

- [ ] **Step 1: Baseline**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem saída.

- [ ] **Step 2: Editar o tipo**

Substituir o bloco:

```ts
export interface Bot {
  id: string
  tenant_id: string
  name: string
  type: BotType
  provider: AIProvider
  model: string
  config: BotConfig
  status: BotStatus
  channel_ids: string[]
  created_at: string
  updated_at: string
  // Expanded relations
  channels?: Channel[]
  knowledge_bases?: KnowledgeBase[]
}
```

por:

```ts
export interface Bot {
  id: string
  tenant_id: string
  name: string
  type: BotType
  provider: AIProvider
  model: string
  config: BotConfig
  status: BotStatus
  // Assigned channel IDs. Backend contract: `channels` (a nil Go slice
  // serializes as null), so consumers guard with optional chaining / `|| []`.
  channels?: string[]
  created_at: string
  updated_at: string
  // Expanded relations
  knowledge_bases?: KnowledgeBase[]
}
```

- [ ] **Step 3: Verificar**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 1 com diagnósticos de `channel_ids` apenas em `src/app/(dashboard)/bots/page.tsx`, `src/app/(dashboard)/bots/[id]/page.tsx` e `e2e/bots-custom.spec.ts`; nenhum diagnóstico em `src/types/index.ts`.

---

## Phase 2: Lista de bots

> **Execution:** non-blocking — level 2 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed.

### Task 2: Lista de bots — contagem por `bot.channels`

**Depends on:** [1] — consome `Bot.channels` da Task 1 e é ordenada após o `tsc` full-project da Task 1, que lê `bots/page.tsx`.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` (linha 214)

**Verify:** Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — Expected: exit 1 com diagnósticos de `channel_ids` apenas em `src/app/(dashboard)/bots/[id]/page.tsx` e `e2e/bots-custom.spec.ts`; nenhum diagnóstico em `src/app/(dashboard)/bots/page.tsx`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Bot.channels?: string[]` (Task 1).
- Produces: badge do card exibe `bot.channels?.length || 0` canais; nenhuma outra task consome.

- [ ] **Step 1: Baseline (vermelho)**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 1 com diagnóstico no próprio arquivo (linha 214: `Property 'channel_ids' does not exist on type 'Bot'`), além dos diagnósticos pendentes em `bots/[id]/page.tsx` e `e2e/bots-custom.spec.ts`.

- [ ] **Step 2: Editar a contagem**

Na badge do card do bot, substituir:

```tsx
            <Badge variant="outline" className="font-mono text-xs">
              {bot.channel_ids?.length || 0} {t('channels')}
            </Badge>
```

por:

```tsx
            <Badge variant="outline" className="font-mono text-xs">
              {bot.channels?.length || 0} {t('channels')}
            </Badge>
```

- [ ] **Step 3: Verificar**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 1 apenas com os diagnósticos pendentes em `src/app/(dashboard)/bots/[id]/page.tsx` e `e2e/bots-custom.spec.ts`; nenhum diagnóstico em `src/app/(dashboard)/bots/page.tsx`.

---

## Phase 3: Detalhe do bot

> **Execution:** non-blocking — level 3 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed.

### Task 3: Detalhe do bot — remoção da referência legada e canal atribuído por `bot.channels`

**Depends on:** [1, 2] — consome `Bot.channels` (Task 1); serializada após a Task 2 porque o `tsc` da Task 2 lê `bots/[id]/page.tsx` e o `tsc` desta task lê `bots/page.tsx` já commitado.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (linhas 321 e 900)

**Verify:** Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — Expected: exit 1 com diagnóstico de `channel_ids` apenas em `e2e/bots-custom.spec.ts`; nenhum diagnóstico em `src/app/(dashboard)/bots/[id]/page.tsx`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Bot.channels?: string[]` (Task 1).
- Produces: `isAssigned` passa a ler `bot.channels?.includes(channel.id)` — é esse ramo que controla o destaque (borda primary) e o botão remover vs atribuir na aba Channels. A linha `setSelectedChannels(bot.channels || [])` é apenas a remoção da referência legada a `channel_ids` exigida pela spec; `selectedChannels` não é lido em nenhum lugar (`useState` roda o inicializador na montagem, não quando a query do bot resolve), e sincronizar esse estado está fora do escopo. Nenhuma outra task consome.

- [ ] **Step 1: Baseline (vermelho)**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 1 com diagnósticos no próprio arquivo nas linhas 321 e 900 (`Property 'channel_ids' does not exist on type 'Bot'`), além do diagnóstico pendente em `e2e/bots-custom.spec.ts`.

- [ ] **Step 2: Editar as duas referências legadas**

Substituir a linha de inicialização do estado não lido (somente troca do campo legado, sem mudar o padrão do `useState` nem adicionar efeito de sincronização):

```tsx
  // Initialize state when bot loads
  useState(() => {
    if (bot) {
      setSelectedChannels(bot.channel_ids || [])
    }
  })
```

por:

```tsx
  // Initialize state when bot loads
  useState(() => {
    if (bot) {
      setSelectedChannels(bot.channels || [])
    }
  })
```

E, na aba de canais, substituir:

```tsx
                    const isAssigned = bot.channel_ids?.includes(channel.id)
```

por:

```tsx
                    const isAssigned = bot.channels?.includes(channel.id)
```

- [ ] **Step 3: Verificar**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 1 apenas com o diagnóstico pendente em `e2e/bots-custom.spec.ts`; nenhum diagnóstico em `src/app/(dashboard)/bots/[id]/page.tsx`.

---

## Phase 4: Fixture e2e tipada

> **Execution:** non-blocking — level 4 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed.

### Task 4: Fixture e2e `bots-custom.spec.ts` — `channels: []`

**Depends on:** [1, 3] — a fixture `customBot` é tipada como `Bot` (Task 1) e a task é serializada após a Task 3 porque o `tsc` da Task 3 lê `e2e/bots-custom.spec.ts`, enquanto o `tsc` desta task lê `bots/[id]/page.tsx` já commitado.

**Files:**
- Modify: `web/admin/e2e/bots-custom.spec.ts` (linha 47)

**Verify:** Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — Expected: exit 0, sem saída.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tipo `Bot` da Task 1 (a fixture `customBot` é anotada `(): Bot`).
- Produces: fixture `customBot` com `channels: []`; nenhum outro arquivo afetado.

- [ ] **Step 1: Baseline (vermelho)**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 1 com diagnóstico no próprio arquivo (linha 47: `Object literal may only specify known properties, and 'channel_ids' does not exist in type 'Bot'`).

- [ ] **Step 2: Editar a fixture**

Em `customBot`, substituir `channel_ids: [],` por `channels: [],`, ficando:

```ts
  status: 'active',
  channels: [],
  config: { ...baseConfig, custom_base_url: customBaseUrl, custom_api_key: '__redacted__' },
```

- [ ] **Step 3: Verificar**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem saída.

---

## Phase 5: Fixture e2e não tipada

> **Execution:** non-blocking — level 5 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` task is approved and committed.

### Task 5: Fixture e2e `dashboard.spec.ts` — `channels: []`

**Depends on:** [4] — a fixture é um mock JSON não tipado (sem dependência de tipo); é serializada por último porque o `tsc` full-project da Task 4 lê `e2e/dashboard.spec.ts` (incluído pelo `tsconfig`), que esta task escreve.

**Files:**
- Modify: `web/admin/e2e/dashboard.spec.ts` (linha 161)

**Verify:** Run (raiz): `git diff -- web/admin/e2e/dashboard.spec.ts` — Expected: diff mostra apenas `- channel_ids: []` / `+ channels: []`; e Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — Expected: exit 0, sem saída.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato do backend (`channels` como array de ids); o mock é JSON não tipado, sem dependência de tipo.
- Produces: nenhum (fixture alinhada ao contrato; nenhuma task depende desta).

- [ ] **Step 1: Editar o mock**

Trocar o campo do bot mockado:

```ts
                status: 'inactive',
                channels: [],
```

(no lugar de `channel_ids: [],`). Não há passo vermelho: esse mock não reproduz os bugs de contagem/atribuição; a regressão real de comportamento é verificada na verificação funcional manual do controller e a ausência global do campo legado no grep da verificação estática do controller.

- [ ] **Step 2: Verificar**

Run (raiz): `git diff -- web/admin/e2e/dashboard.spec.ts`
Expected: somente a troca de `channel_ids: [],` por `channels: [],` no formulário de resposta mockada.

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem saída.

---

## Phase 6: Regressão e2e dos canais

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` task is approved and committed.

### Task 6: Regressão e2e em `bots.spec.ts` — contagem na lista e Remove/Assign no detalhe

**Depends on:** [5] — consome o código commitado das Tasks 1–5; o teste lê `bot.channels` refletido na lista (`bots/page.tsx`) e no detalhe (`bots/[id]/page.tsx`).

**Files:**
- Modify: `web/admin/e2e/bots.spec.ts`

**Verify:** Run (de `web/admin`): `npx playwright test e2e/bots.spec.ts` — Expected: PASS (5 testes: 3 existentes + 2 novos). Se a porta 3000 estiver ocupada pelo admin da stack, rodar com o dev server do worktree em porta livre e config temporária apontando para ela (sem alterar `playwright.config.ts`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `Bot.channels?: string[]` e os consumidores das Tasks 1–5.
- Produces: cobertura automatizada da regressão comportamental; nenhuma task depende desta.

**Desvio registrado:** a Verificação 2 (funcional manual com dados descartáveis na stack) foi dispensada por decisão explícita do operador na execução do PR #4; esta task cobre o critério comportamental via route mocks, sem exigir a stack docker.

- [ ] **Step 1: Estender fixtures e rotas do spec**

Em `web/admin/e2e/bots.spec.ts`, manter os dois bots mockados (`channels: ['ch-1']` e `channels: []`) e mockar `/channels` com dois canais (`ch-1` e `ch-2`), além de `/bots/bot-1` e `/knowledge-bases` para o detalhe.

- [ ] **Step 2: Adicionar os testes**

Teste da lista: assertir `1 channels` e `0 channels` visíveis em `/bots`. Teste do detalhe de `/bots/bot-1`: na aba **Channels**, o canal presente em `bot.channels` (`ch-1`) oferece o botão **Remove** (e não **Assign**), e o canal não atribuído (`ch-2`) oferece **Assign** (e não **Remove**).

- [ ] **Step 3: Rodar a regressão**

Run (de `web/admin`): `npx playwright test e2e/bots.spec.ts`
Expected: PASS em 5 testes. Registrar o resultado na entrega/report.

---

## Verificações obrigatórias do controller (fora do grafo de tasks)

Executar depois da Task 6 aprovada e commitada: (1) verificação estática global; (2) verificação funcional manual — dispensada por decisão do operador (desvio registrado no PR #4), coberta pela regressão automatizada da Task 6. Não são tasks do grafo e não criam arquivos no repositório; o controller registra as saídas.

### Verificação 1: Estática global (grep, type-check e escopo)

- [ ] **Step 1: Campo legado e tipo expandido ausentes**

Run (raiz): `git grep -n "channel_ids" -- web/admin`
Expected: sem saída (exit 1).

Run (raiz): `git grep -n "channels?: Channel\[\]" -- web/admin/src`
Expected: sem saída.

Run (raiz): `git grep -n "bot\.channels" -- web/admin/src`
Expected: somente `bot.channels?.length || 0`, `setSelectedChannels(bot.channels || [])` e `bot.channels?.includes(channel.id)`.

- [ ] **Step 2: Type-check global**

Run (de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem saída (equivalente ao critério `npx tsc --noEmit`).

- [ ] **Step 3: Escopo e lockfile**

Run (raiz): `git status --short -- web/admin/package-lock.json`
Expected: sem saída (restaurado se modificado pelo `npm install` em background).

Run (raiz): `git diff --stat main...HEAD` (ou `git status --short` se ainda não commitado)
Expected: somente os 6 arquivos das Tasks 1–6 e docs do plano; nenhum arquivo em `internal/` ou `cmd/`.

### Verificação 2: Funcional manual com dados descartáveis via API (controller com o operador)

**Desvio registrado:** não executada por decisão explícita do operador na execução do PR #4; a regressão correspondente passa a ser automatizada pela Task 6 (`web/admin/e2e/bots.spec.ts`, sem exigir a stack). Mantida abaixo apenas como referência.

Pré-requisito: Verificação 1 aprovada. Requer login interativo do operador e navegador; registrar apenas IDs, arrays de `channels` e o resultado visual.

- [ ] **Step 1: Subir o admin do worktree e autenticar**

Run (de `web/admin`): `npm run dev -- -p 3100` (default do projeto já é `http://localhost:8081/api/v1`; se necessário, `NEXT_PUBLIC_API_URL=http://localhost:8081/api/v1`). O admin da stack ocupa a porta 3000.

Abrir `http://localhost:3100/login` e entrar normalmente com a mesma conta autorizada do operador. Não registrar credenciais, tokens nem exportar a sessão. Se o operador não puder autenticar, marcar a execução como bloqueada.

- [ ] **Step 2: Rodar o script de dados descartáveis, checklist e limpeza**

Na sessão PowerShell do controller, definir as funções abaixo (mesmo login normal e validação do JSON original do Setup, sem helpers compartilhados) e executar o bloco final.

```powershell
function Invoke-StackApi([string]$method, [string]$path, $headers, $body) {
  $req = @{ Uri = "http://localhost:8081/api/v1$path"; Method = $method; UseBasicParsing = $true; ErrorAction = 'Stop' }
  if ($headers) { $req.Headers = $headers }
  if ($null -ne $body) { $req.ContentType = 'application/json'; $req.Body = $body | ConvertTo-Json -Depth 5 -Compress }
  try { $r = Invoke-WebRequest @req } catch { throw "$method $path falhou (HTTP $([int]$_.Exception.Response.StatusCode); 0 = sem resposta)." }
  $parsed = if ($r.Content) { $r.Content | ConvertFrom-Json } else { $null }
  [pscustomobject]@{ Status = [int]$r.StatusCode; Body = $parsed }
}

function Get-StackAuth {
  $cred = Get-Credential -Message 'Credenciais do admin da stack local (operador)'
  if (-not $cred) { throw 'Login cancelado: execução bloqueada.' }
  $login = Invoke-StackApi POST '/auth/login' $null @{
    email = $cred.UserName; password = $cred.GetNetworkCredential().Password
  }
  if ($login.Status -ne 200 -or -not $login.Body.data.access_token) { throw 'Login falhou: execução bloqueada.' }
  @{ Authorization = "Bearer $($login.Body.data.access_token)" }
}

function Assert-BotChannels($origin, $bot) {
  if (-not $bot -or $bot -is [array] -or
      'channels' -cnotin $bot.PSObject.Properties.Name -or
      $bot.channels -isnot [array] -or
      'channel_ids' -cin $bot.PSObject.Properties.Name) {
    throw "$origin (id=$($bot.id)): esperado channels array presente e channel_ids ausente."
  }
  foreach ($c in $bot.channels) {
    if ($c -isnot [string]) { throw "$origin (id=$($bot.id)): channels contém elemento não string." }
  }
}

function Get-AllBots($auth) {
  $all = @()
  $page = 1
  while ($true) {
    $res = Invoke-StackApi GET "/bots?page=$page&page_size=100" $auth
    if ($res.Status -ne 200 -or $res.Body.data -isnot [array]) { throw "GET /bots página $page falhou." }
    $all += $res.Body.data
    $pages = [int]$res.Body.pagination.pages
    if ($page -ge $pages) { break }
    if ($res.Body.data.Count -eq 0) { throw "GET /bots página $page vazia antes do fim ($pages páginas)." }
    $page++
  }
  Write-Output -NoEnumerate -InputObject $all
}

& {
  $run = "bot-channels-check-$([guid]::NewGuid().ToString('N'))"
  # Nomes descartáveis exatos registrados em local recuperável ANTES do primeiro POST de criação.
  $channelName = "$run-channel"
  $botNames = @("$run-assigned", "$run-control")
  $registry = Join-Path $env:TEMP "linktor-bot-channels-check-$run.names.txt"
  @(
    "channel=$channelName"
    "assigned=$($botNames[0])"
    "control=$($botNames[1])"
  ) | Set-Content -LiteralPath $registry -Encoding UTF8 -ErrorAction Stop
  Write-Host "Nomes descartáveis registrados (sem segredos) em $registry : $channelName, $($botNames -join ', ')"

  $auth = Get-StackAuth
  $ids = @{ channel = $null; bots = @{} }
  $failed = @()

  function Sync-Tracked {
    $chs = (Invoke-StackApi GET '/channels' $auth).Body.data
    $bs = Get-AllBots $auth
    if ($chs -isnot [array] -or $bs -isnot [array]) { throw 'Listagens de canais/bots não retornaram array.' }
    foreach ($n in $botNames) {
      $matches = @($bs | Where-Object { $_.name -ceq $n })
      if ($matches.Count -gt 1) { throw "Mais de um bot com o nome descartável registrado: $n" }
      if ($matches.Count -eq 1) { $ids.bots[$n] = $matches[0].id }
    }
    $chanMatches = @($chs | Where-Object { $_.name -ceq $channelName })
    if ($chanMatches.Count -gt 1) { throw "Mais de um canal com o nome descartável registrado: $channelName" }
    if ($chanMatches.Count -eq 1) { $ids.channel = $chanMatches[0].id }
  }

  try {
    try {
      $res = Invoke-StackApi POST '/channels' $auth @{
        name = $channelName; type = 'webchat'
        config = @{
          primary_color = '#6366f1'; text_color = '#ffffff'; position = 'bottom-right'
          welcome_message = 'Contract check'; auto_open = 'false'; auto_open_delay = '3'
          show_typing_indicator = 'true'; allowed_domains = ''
        }
      }
      if ($res.Status -ne 201 -or -not $res.Body.data.id) { throw 'Criação do canal sem ID.' }
      $ids.channel = $res.Body.data.id
    } catch { Write-Host "Canal: resposta não confirmada; recuperação por nome registrará o ID. $($_.Exception.Message)" }

    foreach ($case in @('assigned', 'control')) {
      $name = "$run-$case"
      try {
        $res = Invoke-StackApi POST '/bots' $auth @{ name = $name; type = 'customer_service'; provider = 'ollama'; model = 'llama2' }
        if ($res.Status -ne 201 -or -not $res.Body.data.id) { throw 'Criação do bot sem ID.' }
        $ids.bots[$name] = $res.Body.data.id
      } catch { Write-Host "Bot $name`: resposta não confirmada; recuperação por nome registrará o ID. $($_.Exception.Message)" }
    }

    # Cobre resposta perdida: percorre todas as páginas, localiza pelos nomes exatos no mesmo tenant e confirma os IDs.
    Sync-Tracked
    $assignedId = $ids.bots["$run-assigned"]
    $controlId = $ids.bots["$run-control"]
    if (-not $ids.channel -or -not $assignedId -or -not $controlId) { throw 'Recursos descartáveis incompletos após recuperação por nome.' }

    $assign = Invoke-StackApi POST "/bots/$assignedId/channels" $auth @{ channel_id = $ids.channel }
    if ($assign.Status -ne 200) { throw 'Atribuição do canal ao bot descartável falhou.' }

    $list = Get-AllBots $auth
    $detailAssigned = (Invoke-StackApi GET "/bots/$assignedId" $auth).Body.data
    $detailControl = (Invoke-StackApi GET "/bots/$controlId" $auth).Body.data
    $listedAssigned = @($list | Where-Object { $_.id -eq $assignedId })[0]
    $listedControl = @($list | Where-Object { $_.id -eq $controlId })[0]
    foreach ($bot in @($listedAssigned, $listedControl, $detailAssigned, $detailControl)) { Assert-BotChannels 'GET /bots' $bot }
    foreach ($bot in @($listedAssigned, $detailAssigned)) {
      if ($bot.channels.Length -ne 1 -or $bot.channels[0] -ne $ids.channel) { throw 'Bot assigned deveria ter exatamente o canal descartável.' }
    }
    foreach ($bot in @($listedControl, $detailControl)) {
      if ($bot.channels.Length -ne 0) { throw 'Bot control deveria estar sem canais.' }
    }

    Write-Host "Canal descartável: $channelName id=$($ids.channel)"
    Write-Host "Bot assigned: $($botNames[0]) id=$assignedId channels=$(ConvertTo-Json -InputObject @($detailAssigned.channels) -Compress)"
    Write-Host "Bot control: $($botNames[1]) id=$controlId channels=$(ConvertTo-Json -InputObject @($detailControl.channels) -Compress)"
    if ((Read-Host 'Aplique o checklist de UI abaixo e digite OK se passou; qualquer outra resposta registra falha') -cne 'OK') {
      throw 'Verificação visual não aprovada.'
    }
  } finally {
    try { Sync-Tracked } catch { $failed += 'sync' }
    foreach ($n in $botNames) {
      $id = $ids.bots[$n]
      if ($id) {
        try { Invoke-StackApi DELETE "/bots/$id" $auth | Out-Null }
        catch { if ($_.Exception.Message -notmatch 'HTTP 404') { $failed += "bot $n ($id)" } }
      }
    }
    if ($ids.channel) {
      try { Invoke-StackApi DELETE "/channels/$($ids.channel)" $auth | Out-Null }
      catch { if ($_.Exception.Message -notmatch 'HTTP 404') { $failed += "channel $channelName ($($ids.channel))" } }
    }
    try {
      $bs = Get-AllBots $auth
      $chs = (Invoke-StackApi GET '/channels' $auth).Body.data
      foreach ($n in $botNames) { if (@($bs | Where-Object { $_.name -ceq $n }).Count) { $failed += "bot $n" } }
      if (@($chs | Where-Object { $_.name -ceq $channelName }).Count) { $failed += "channel $channelName" }
    } catch { $failed += 'confirmação' }
    if ($failed.Count) {
      throw "Limpeza pendente: $($failed -join ', '). Nomes registrados em $registry. Refaça o login com Get-StackAuth e repita a exclusão/confirmação apenas dos recursos registrados: bots $($botNames -join ', ') antes do canal $channelName."
    }
    Remove-Item -LiteralPath $registry -ErrorAction SilentlyContinue
  }
}
```

- [ ] **Step 3: Checklist visual durante a pausa do script**

Com o admin do worktree aberto (`http://localhost:3100`), comparar sempre com os arrays impressos:

1. Em `/bots`: o bot `assigned` deve mostrar `1` canal e o bot `control` deve mostrar `0` canais (labels conforme locale); antes do fix ambos mostravam 0.
2. Em `/bots/<assignedId>` → aba **Channels**: o canal descartável deve estar no ramo `isAssigned === true` (borda primary e botão remover); os demais canais mostram botão atribuir.
3. Em `/bots/<controlId>` → aba **Channels**: nenhum canal destacado; o canal descartável mostra botão atribuir.
4. Responder `OK` ao script somente se os três pontos passarem. Não modificar dados durante a inspeção.

- [ ] **Step 4: Confirmar limpeza e registrar**

Expected: o script termina sem `Limpeza pendente`, depois de excluir os dois bots antes do canal, e a verificação final via todas as páginas de `GET /bots` e `GET /channels` não encontra mais os nomes exatos registrados (o arquivo de registro em `$env:TEMP\linktor-bot-channels-check-*.names.txt` é removido). Se a sessão cair, o login falhar ou alguma exclusão/confirmação falhar, ler os três nomes exatos no arquivo de registro (contém apenas os nomes, sem segredos), refazer o login normal com o operador (`Get-StackAuth`) e repetir a limpeza percorrendo todas as páginas de `/bots` antes de declarar qualquer nome ausente; confirmar os IDs antes de excluir somente esses recursos e nunca excluir bots ou canais preexistentes. Registrar apenas o resultado visual, IDs e arrays de `channels`.
