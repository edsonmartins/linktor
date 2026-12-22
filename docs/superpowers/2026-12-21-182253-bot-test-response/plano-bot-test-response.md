# Teste de bot exibe a resposta da inferência e limpa o card no reenvio — Plano de Implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fazer o modal **Testar Bot** exibir o texto da inferência (`content` de `POST /bots/:id/test`) sem os blocos **Confiança**/**Intenção**/**Escalar?**, limpar o card da resposta anterior ao submeter um novo teste e bloquear reenvio concorrente enquanto há teste pendente — com a regressão e2e verde.

**Architecture:** Frontend-only. `BotTestResult` passa a espelhar o contrato real do endpoint (`{ content: string }`), o modal renderiza `testResult.content` e perde os blocos mortos, `testMutation.onMutate` limpa `testResult` antes da requisição e `handleTest` vira no-op enquanto `testMutation.isPending`. Os 3 e2e já commitados vermelhos (`2b5e5d6`) mais um 4º teste de reenvio concorrente dirigem a mudança; por último saem as chaves i18n órfãs e a menção antiga na doc do painel.

**Tech Stack:** Next.js 16 / React 19 / TypeScript, TanStack Query v5 (`useMutation`), next-intl, Playwright E2E, Docusaurus Markdown.

## Global Constraints

- Somente frontend: nenhum arquivo Go, Swagger ou MCP é tocado; o contrato de `POST /bots/:id/test` (`BotResponse` com `content`, `confidence`, `should_escalate`, `tokens_used`, `latency_ms`) não muda.
- `BotTestResult` carrega apenas `{ content: string }` (YAGNI; consumidor único é `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`). `BotTestInput` (`web/admin/src/types/index.ts:837-840`) fica intocado.
- O card mantém o rótulo `bots.detail.response` ("Resposta"/"Response") e exibe `testResult.content`; os blocos **Confiança**, **Intenção** e **Escalar?** não são mais renderizados.
- `testMutation` limpa o card anterior em `onMutate` (`() => setTestResult(null)`); `handleTest` é no-op enquanto `testMutation.isPending` (fecha a entrada por Enter; o botão Enviar já fica desabilitado na pendência).
- Sem tratamento de erro novo na `testMutation`; `BotTestInput.conversation_context` continua fora de escopo.
- i18n: remover apenas `bots.detail.confidence`, `bots.detail.intent` e `bots.detail.shouldEscalate` dos três locales (`pt-BR`, `en`, `es`). Manter `bots.detail.response`, `testBotTitle` e `typeMessage`. Não tocar em `intent` de outros namespaces (`flows`, `escalationTypes`) nem em `common.yes`/`common.no`.
- `web/docs/docs/api/bots-e-ia.md` intocado (documenta o contrato real da API); só `web/docs/docs/painel/bots.md:133` muda.
- E2E: o novo teste usa o contrato real (`content`) e os helpers existentes (`openTestModal`, `botResponse`, `fulfillJson`, `setupAuth`). Do teste 3 existente (`clears the previous response while a new test is pending`) só muda o padrão de callback nullable para atribuição definida (`let releaseSecond!: () => void` / `let allowSecondResponse!: () => void`, chamadas diretas) — asserções preservadas; os testes 1 e 2 ficam intocados. Callbacks `(() => void) | null` não compilam em `strict` (`TS2349: Type 'never' has no call signatures`, `web/admin/e2e/bots-test-modal.spec.ts:147`) e `web/admin/tsconfig.json` inclui `**/*.ts`, logo `e2e/` entra no `tsc --noEmit`.
- Cada task escreve exatamente um arquivo; somente o controller comita, e só o arquivo listado em `Files:`, executando `code-review-graph update` (ou `build`, se o índice estiver de outra branch) antes de cada commit (AGENTS.md).
- Playwright: só as Tasks 1 e 4 executam Playwright; a Task 4 depende da Task 1, então as duas execuções ficam serializadas no único `webServer` (`web/admin/playwright.config.ts:20-29`, `npm run dev` na porta 3000). Neste ambiente o dev server não pode ocupar a porta 3000 (Docker Desktop a segura): ver a nota de ambiente no gate final para rodar contra uma porta livre (ex.: `npm run dev -- -p 3100` com `baseURL` correspondente), sem alterar o app. Subir `next dev` pode reescrever `web/admin/next-env.d.ts` e gerar `web/admin/test-results/`/`.next/` — o controller commita apenas o arquivo de `Files:` e descarta esses artefatos.
- Não rastreados que ficam fora de qualquer commit: `.tmp-genhash/` e `docs/superpowers/2026-12-18-183546-bot-custom-api-style/achados-rejeicao-13.md`.

---

## Pré-requisito de execução (uma vez, pelo controller)

O worktree não tem `web/admin/node_modules`. Antes de despachar as Tasks 1 e 2 (que rodam Playwright e `tsc`) — e, na sequência, as Tasks 4 a 7 — o controller instala uma única vez as versões exatas do lockfile (`web/admin/package-lock.json`):

Run: `cd web/admin; npm ci`
Expected: exit 0; `web/admin/node_modules/` criado com `node_modules/.bin/playwright` e `node_modules/.bin/tsc` (ignorado pelo git — `.gitignore:55`).

Esse passo não é uma task (não escreve arquivo rastreado) e não é commitado; nenhuma task roda Playwright/`tsc` antes dele.

---

## Phase 1: Teste e2e do reenvio concorrente e doc do painel

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 1: E2E do bloqueio de reenvio concorrente

**Depends on:** []

**Files:**
- Modify: `web/admin/e2e/bots-test-modal.spec.ts` (corrigir o padrão de callback nullable do teste 3 existente e adicionar um 4º teste ao final do `test.describe('Bot test modal')`)

**Verify:** `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts -g "blocks a second submission while a test is pending" --reporter=list` — expected FAIL: em `expect(dialog.getByText('Resposta única')).toBeVisible()` (o card atual lê `testResult.response`, campo que o endpoint não envia, então o conteúdo não renderiza). `cd web/admin; npx tsc --noEmit --incremental false` — expected exit 0 (o padrão nullable do teste 3 causava `TS2349: Type 'never' has no call signatures` em `web/admin/e2e/bots-test-modal.spec.ts:147`; a correção desta task zera esse erro e deixa o baseline da Task 2 limpo). Os testes 1, 2 e 3 existentes continuam vermelhos (o teste 3 só teve o padrão de callback ajustado, asserções preservadas; baseline do commit `2b5e5d6`). Se a porta 3000 estiver ocupada pelo Docker, ver a nota de ambiente no gate final (porta 3100).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `openTestModal`, `botResponse`, `fulfillJson` (já definidos no arquivo) e `setupAuth` (`./helpers`).
- Produces: teste 3 existente com callbacks `let ...!: () => void` e chamadas diretas (asserções preservadas); teste `blocks a second submission while a test is pending` (4º do describe), que a Task 4 precisa deixar verde; `tsc --noEmit` limpo (baseline da Task 2).

- [ ] **Step 1: Fix the nullable callbacks in test 3 (assertions preserved)**

No teste `clears the previous response while a new test is pending` (`web/admin/e2e/bots-test-modal.spec.ts:111-150`), trocar os callbacks `(() => void) | null` + `?.()` por atribuição definida (`!`) + chamada direta. Resultado do teste (todas as asserções preservadas):

```ts
  test('clears the previous response while a new test is pending', async ({ page }) => {
    let requests = 0
    let releaseSecond!: () => void
    const secondRequestReceived = new Promise<void>((resolve) => {
      releaseSecond = resolve
    })
    let allowSecondResponse!: () => void
    const waitForSecondResponse = new Promise<void>((resolve) => {
      allowSecondResponse = resolve
    })

    const dialog = await openTestModal(page)
    await page.route('**/api/v1/bots/bot-1/test', async (route) => {
      requests += 1
      if (requests === 1) {
        await fulfillJson(route, botResponse('Primeira resposta'))
        return
      }
      releaseSecond()
      await waitForSecondResponse
      await fulfillJson(route, botResponse('Segunda resposta'))
    })
    const input = dialog.getByPlaceholder('Type a message...')
    const send = dialog.locator('button:has(svg.lucide-send)')

    await input.fill('primeira pergunta')
    await send.click()
    await expect(dialog.getByText('Response', { exact: true })).toBeVisible()

    await input.fill('segunda pergunta')
    await send.click()
    await secondRequestReceived
    // The previous response card must not stay on screen while the new test
    // is in flight.
    await expect(dialog.getByText('Response', { exact: true })).toHaveCount(0)

    allowSecondResponse()
    await expect(dialog.getByText('Segunda resposta')).toBeVisible()
    await expect(dialog.getByText('Primeira resposta')).toHaveCount(0)
  })
```

- [ ] **Step 2: Add the failing 4th test**

Inserir antes do `})` que fecha o `test.describe('Bot test modal')` (após o teste 3):

```ts
  test('blocks a second submission while a test is pending', async ({ page }) => {
    let requests = 0
    let releaseFirst!: () => void
    const firstRequestReceived = new Promise<void>((resolve) => {
      releaseFirst = resolve
    })
    let allowFirstResponse!: () => void
    const waitForFirstResponse = new Promise<void>((resolve) => {
      allowFirstResponse = resolve
    })

    const dialog = await openTestModal(page)
    await page.route('**/api/v1/bots/bot-1/test', async (route) => {
      requests += 1
      releaseFirst()
      await waitForFirstResponse
      await fulfillJson(route, botResponse('Resposta única'))
    })
    const input = dialog.getByPlaceholder('Type a message...')
    const send = dialog.locator('button:has(svg.lucide-send)')

    await input.fill('primeira pergunta')
    await send.click()
    await firstRequestReceived

    // Pending: the send button is disabled and the card is clear.
    await expect(send).toBeDisabled()
    await expect(dialog.getByText('Response', { exact: true })).toHaveCount(0)
    expect(requests).toBe(1)

    // Enter in the input (not disabled) must not fire a concurrent request.
    await input.fill('segunda pergunta')
    await input.press('Enter')

    // Deterministic sync: release the first request and wait for its card.
    // A second request fired by Enter was dispatched before this point, so it
    // would already have reached the route handler and bumped `requests`.
    allowFirstResponse()
    await expect(dialog.getByText('Resposta única')).toBeVisible()
    await expect(dialog.getByText('Response', { exact: true })).toBeVisible()
    expect(requests).toBe(1)

    // Still exactly one request after the response completes.
    await expect(send).toBeEnabled()
    expect(requests).toBe(1)
  })
```

- [ ] **Step 3: Run the two checks and record the result**

Run: `cd web/admin; npx tsc --noEmit --incremental false`
Expected: exit 0 (sem o `TS2349` que existia na linha 147 do teste 3).

Run: `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts -g "blocks a second submission while a test is pending" --reporter=list`
Expected: FAIL em `expect(dialog.getByText('Resposta única')).toBeVisible()` (o card atual renderiza `testResult.response`, ausente na resposta real → conteúdo não aparece). Com o conteúdo já renderizado e sem o guard de `isPending` em `handleTest`, a mesma asserção final falha em `expect(requests).toBe(1)` com `Expected: 1, Received: 2` (verificado).

### Task 3: Doc do painel descreve o resultado do teste só como Resposta

**Depends on:** []

**Files:**
- Modify: `web/docs/docs/painel/bots.md:133`

**Verify:** `rg -n 'O resultado mostra a \*\*Resposta\*\*\.' web/docs/docs/painel/bots.md` — expected: linha 133 `3. O resultado mostra a **Resposta**.`; `rg -n '\*\*Resposta\*\*.*\*\*(Confiança|Intenção|Escalar\?)\*\*' web/docs/docs/painel/bots.md` — vazio.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: texto da seção **Testar** do doc do painel.
- Produces: passo 3 da seção **Testar** mencionando apenas o rótulo **Resposta**.

- [ ] **Step 1: Update the Testar step**

Em `web/docs/docs/painel/bots.md:133`, trocar:

```markdown
3. O resultado mostra a **Resposta**, a **Confiança**, a **Intenção** detectada e **Escalar?**.
```

por:

```markdown
3. O resultado mostra a **Resposta**.
```

Não alterar as demais linhas do arquivo (p.ex. linha 66 e 102-105 tratam de outros campos/regras; `web/docs/docs/api/bots-e-ia.md` fica intocado).

- [ ] **Step 2: Verify the two expected lines**

Run: `rg -n 'O resultado mostra a \*\*Resposta\*\*\.' web/docs/docs/painel/bots.md`
Expected: linha 133 com `3. O resultado mostra a **Resposta**.`.

Run: `rg -n '\*\*Resposta\*\*.*\*\*(Confiança|Intenção|Escalar\?)\*\*' web/docs/docs/painel/bots.md`
Expected: vazio.

---

## Phase 2: Alinhamento do tipo `BotTestResult`

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: Alinhar `BotTestResult` ao contrato real do endpoint

**Depends on:** [1]

**Files:**
- Modify: `web/admin/src/types/index.ts:842-850`

**Verify:** `cd web/admin; npx tsc --noEmit --incremental false` — expected FAIL somente em `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`, com erros de propriedade inexistente em `BotTestResult` (`response`, `confidence`, `intent`, `should_escalate`); nenhum outro arquivo com erro (em especial `e2e/bots-test-modal.spec.ts` já compila limpo após a Task 1). (Baseline antes da edição: `tsc` limpo, exit 0.)

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `tsc --noEmit` limpo da Task 1 (`web/admin/e2e/bots-test-modal.spec.ts` compilando sob `strict`).
- Produces: `export interface BotTestResult { content: string }`; a Task 4 passa a consumir `testResult.content`.

**Ordem:** `tsc --noEmit` lê todo o projeto incluindo `web/admin/e2e/**/*.ts` (`web/admin/tsconfig.json:31-37`); sem a Task 1 o baseline do `tsc` falha com `TS2349` no teste 3 da e2e (`e2e/bots-test-modal.spec.ts(147,5)`), alheio a esta task — por isso `Depends on: [1]`.

- [ ] **Step 1: Run the typecheck and record the passing baseline**

Run: `cd web/admin; npx tsc --noEmit --incremental false`
Expected: exit 0 (limpo). Antes da Task 1 (commit `6a6b998`), o único erro era `e2e/bots-test-modal.spec.ts(147,5): error TS2349: This expression is not callable. Type 'never' has no call signatures.`, eliminado pela Task 1.

- [ ] **Step 2: Reduce the interface**

Em `web/admin/src/types/index.ts:842-850`, trocar:

```ts
export interface BotTestResult {
  response: string
  confidence: number
  intent?: string
  entities?: Record<string, string>
  knowledge_used?: KnowledgeItem[]
  should_escalate: boolean
  escalation_reason?: string
}
```

por:

```ts
export interface BotTestResult {
  content: string
}
```

Não alterar `BotTestInput` (linhas 837-840) nem `KnowledgeItem` (usado por outros tipos, p.ex. `knowledge-base`).

- [ ] **Step 3: Run the typecheck and record the expected failure**

Run: `cd web/admin; npx tsc --noEmit --incremental false`
Expected: FAIL apenas em `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` com propriedades inexistentes (`response`, `confidence`, `intent`, `should_escalate`); nenhum erro em outro arquivo — confirma o tipo novo e o consumidor único (a Task 4 torna o typecheck limpo de novo).

---

## Phase 3: Página de detalhe do bot

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 4: Modal Testar Bot — `content`, limpeza no `onMutate` e guard de pendência

**Depends on:** [1, 2]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`

**Verify:** `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts --reporter=list` — expected PASS nos 4 testes (os 3 do commit `2b5e5d6` e o 4º da Task 1); `cd web/admin; npx tsc --noEmit --incremental false` — exit 0; `rg -n "t\('(confidence|intent|shouldEscalate)'\)" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` — vazio. Se a porta 3000 estiver ocupada pelo Docker, ver a nota de ambiente no gate final (porta 3100).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotTestResult { content: string }` (Task 2); 4º teste e2e (Task 1).
- Produces: card "Resposta" exibindo `testResult.content`; `testMutation` com `onMutate: () => setTestResult(null)`; `handleTest` no-op enquanto `testMutation.isPending`.

**Serialização Playwright:** esta task usa o mesmo `webServer` da Task 1 (`web/admin/playwright.config.ts:20-29`); `Depends on: [1, 2]` garante que a execução da Task 1 terminou antes desta.

- [ ] **Step 1: Run the e2e and record the failing baseline**

Run: `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts --reporter=list`
Expected: FAIL nos 4 testes (os 3 primeiros pelos motivos já conhecidos; o 4º falha em `expect(dialog.getByText('Resposta única')).toBeVisible()` porque o card ainda lê `testResult.response`; com o conteúdo já renderizado mas sem o guard de `isPending`, falharia em `expect(requests).toBe(1)` com `Expected: 1, Received: 2`).

- [ ] **Step 2: Clear the stale card in `onMutate`**

Em `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:572-578`, trocar:

```tsx
  // Test bot mutation
  const testMutation = useMutation({
    mutationFn: (input: BotTestInput) => api.post<BotTestResult>(`/bots/${botId}/test`, input),
    onSuccess: (result) => {
      setTestResult(result)
    },
  })
```

por:

```tsx
  // Test bot mutation
  const testMutation = useMutation({
    mutationFn: (input: BotTestInput) => api.post<BotTestResult>(`/bots/${botId}/test`, input),
    onMutate: () => setTestResult(null),
    onSuccess: (result) => {
      setTestResult(result)
    },
  })
```

- [ ] **Step 3: Block `handleTest` while a test is pending**

Em `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:731-735`, trocar:

```tsx
  const handleTest = () => {
    if (testMessage.trim()) {
      testMutation.mutate({ message: testMessage })
    }
  }
```

por:

```tsx
  const handleTest = () => {
    if (testMutation.isPending) return
    if (testMessage.trim()) {
      testMutation.mutate({ message: testMessage })
    }
  }
```

- [ ] **Step 4: Render `content` and remove the Confidence/Intent/Escalate block**

Em `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:1280-1305`, trocar o bloco do card por:

```tsx
            {testResult && (
              <Card>
                <CardContent className="pt-4 space-y-3">
                  <div>
                    <Label className="text-xs text-muted-foreground">{t('response')}</Label>
                    <p className="mt-1">{testResult.content}</p>
                  </div>
                </CardContent>
              </Card>
            )}
```

Não alterar o `<Input>`/`<Button>` (linhas 1270-1278): `onKeyDown={(e) => e.key === 'Enter' && handleTest()}` continua e o botão continua `disabled={testMutation.isPending || !testMessage.trim()}`. `tCommon('yes')`/`tCommon('no')` saem junto com o bloco; `tCommon` segue usado em `error`, `remove` e `close`, e `Label`/`Send` continuam usados no arquivo (nenhum import órfão).

- [ ] **Step 5: Run the e2e, the typecheck and the i18n grep and watch them pass**

Run: `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts --reporter=list`
Expected: PASS (4 testes).

Run: `cd web/admin; npx tsc --noEmit --incremental false`
Expected: exit 0 (as referências aos campos removidos de `BotTestResult` sumiram).

Run: `rg -n "t\('(confidence|intent|shouldEscalate)'\)" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"`
Expected: vazio.

---

## Phase 4: Limpeza das chaves i18n órfãs

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 5: Remover chaves órfãs do locale pt-BR

**Depends on:** [4]

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json:1346-1348`

**Verify:** `cd web/admin; node -e "const d=require('./src/i18n/locales/pt-BR.json').bots.detail; if(!d.response||!d.testBotTitle||!d.typeMessage||'confidence' in d||'intent' in d||'shouldEscalate' in d||!d.escalationTypes.intent) process.exit(1); console.log('ok')"` — expected `ok`; `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales/pt-BR.json` — vazio; `rg -n '"intent"' web/admin/src/i18n/locales/pt-BR.json` — 4 linhas, todas fora de `bots.detail` (`escalationTypes` e demais namespaces).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 4 — a página já não referencia `t('confidence')`, `t('intent')` nem `t('shouldEscalate')`; até lá as chaves não estão órfãs.
- Produces: `bots.detail` em pt-BR sem `confidence`, `intent` e `shouldEscalate`; `response`, `testBotTitle`, `typeMessage` e `escalationTypes.intent` preservados.

- [ ] **Step 1: Remove the three orphan keys**

Em `web/admin/src/i18n/locales/pt-BR.json:1345-1349`, trocar:

```json
      "response": "Resposta",
      "confidence": "Confiança",
      "intent": "Intenção",
      "shouldEscalate": "Escalar?",
      "items": "itens",
```

por:

```json
      "response": "Resposta",
      "items": "itens",
```

Não tocar em `escalationTypes.intent` (linha 1357) nem nas demais chaves `intent` de outros namespaces (`flows` etc.).

- [ ] **Step 2: Verify the JSON probe and the greps**

Run: `cd web/admin; node -e "const d=require('./src/i18n/locales/pt-BR.json').bots.detail; if(!d.response||!d.testBotTitle||!d.typeMessage||'confidence' in d||'intent' in d||'shouldEscalate' in d||!d.escalationTypes.intent) process.exit(1); console.log('ok')"`
Expected: `ok`.

Run: `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales/pt-BR.json`
Expected: vazio.

Run: `rg -n '"intent"' web/admin/src/i18n/locales/pt-BR.json`
Expected: 4 linhas restantes, nenhuma em `bots.detail`.

### Task 6: Remover chaves órfãs do locale en

**Depends on:** [4]

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json:1341-1343`

**Verify:** `cd web/admin; node -e "const d=require('./src/i18n/locales/en.json').bots.detail; if(!d.response||!d.testBotTitle||!d.typeMessage||'confidence' in d||'intent' in d||'shouldEscalate' in d||!d.escalationTypes.intent) process.exit(1); console.log('ok')"` — expected `ok`; `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales/en.json` — vazio; `rg -n '"intent"' web/admin/src/i18n/locales/en.json` — 4 linhas, todas fora de `bots.detail`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 4 — a página já não referencia `t('confidence')`, `t('intent')` nem `t('shouldEscalate')`.
- Produces: `bots.detail` em en sem `confidence`, `intent` e `shouldEscalate`; `response` ("Response"), `testBotTitle`, `typeMessage` e `escalationTypes.intent` preservados.

- [ ] **Step 1: Remove the three orphan keys**

Em `web/admin/src/i18n/locales/en.json:1340-1344`, trocar:

```json
      "response": "Response",
      "confidence": "Confidence",
      "intent": "Intent",
      "shouldEscalate": "Escalate?",
      "items": "items",
```

por:

```json
      "response": "Response",
      "items": "items",
```

Não tocar em `escalationTypes.intent` (linha 1352) nem nas demais chaves `intent` de outros namespaces.

- [ ] **Step 2: Verify the JSON probe and the greps**

Run: `cd web/admin; node -e "const d=require('./src/i18n/locales/en.json').bots.detail; if(!d.response||!d.testBotTitle||!d.typeMessage||'confidence' in d||'intent' in d||'shouldEscalate' in d||!d.escalationTypes.intent) process.exit(1); console.log('ok')"`
Expected: `ok`.

Run: `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales/en.json`
Expected: vazio.

Run: `rg -n '"intent"' web/admin/src/i18n/locales/en.json`
Expected: 4 linhas restantes, nenhuma em `bots.detail`.

### Task 7: Remover chaves órfãs do locale es

**Depends on:** [4]

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json:1341-1343`

**Verify:** `cd web/admin; node -e "const d=require('./src/i18n/locales/es.json').bots.detail; if(!d.response||!d.testBotTitle||!d.typeMessage||'confidence' in d||'intent' in d||'shouldEscalate' in d||!d.escalationTypes.intent) process.exit(1); console.log('ok')"` — expected `ok`; `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales/es.json` — vazio; `rg -n '"intent"' web/admin/src/i18n/locales/es.json` — 4 linhas, todas fora de `bots.detail`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 4 — a página já não referencia `t('confidence')`, `t('intent')` nem `t('shouldEscalate')`.
- Produces: `bots.detail` em es sem `confidence`, `intent` e `shouldEscalate`; `response` ("Respuesta"), `testBotTitle`, `typeMessage` e `escalationTypes.intent` preservados.

- [ ] **Step 1: Remove the three orphan keys**

Em `web/admin/src/i18n/locales/es.json:1340-1344`, trocar:

```json
      "response": "Respuesta",
      "confidence": "Confianza",
      "intent": "Intención",
      "shouldEscalate": "¿Escalar?",
      "items": "elementos",
```

por:

```json
      "response": "Respuesta",
      "items": "elementos",
```

Não tocar em `escalationTypes.intent` (linha 1352) nem nas demais chaves `intent` de outros namespaces.

- [ ] **Step 2: Verify the JSON probe and the greps**

Run: `cd web/admin; node -e "const d=require('./src/i18n/locales/es.json').bots.detail; if(!d.response||!d.testBotTitle||!d.typeMessage||'confidence' in d||'intent' in d||'shouldEscalate' in d||!d.escalationTypes.intent) process.exit(1); console.log('ok')"`
Expected: `ok`.

Run: `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales/es.json`
Expected: vazio.

Run: `rg -n '"intent"' web/admin/src/i18n/locales/es.json`
Expected: 4 linhas restantes, nenhuma em `bots.detail`.

---

## Verificação final (controller, após todas as tasks)

- Pré-requisito já executado uma vez: `cd web/admin; npm ci` (seção "Pré-requisito de execução"; `node_modules/` não é commitado).
- `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts --reporter=list` — 4 testes verdes (resposta da inferência, ausência de Confiança/Escalar, limpeza do card na pendência e bloqueio de reenvio concorrente). Se a porta 3000 não puder ser usada, aplicar a nota de ambiente abaixo.
- `cd web/admin; npx playwright test e2e/bots.spec.ts e2e/bots-custom.spec.ts --reporter=list` — verdes, sem regressão (mesma nota de porta, se necessário).
- `cd web/admin; npx tsc --noEmit --incremental false` — limpo (inclui `web/admin/e2e/**/*.ts`, sem `TS2349`).
- `cd web/admin; npm run build` — limpo.
- `rg -n "shouldEscalate" web/admin/src` — vazio; `rg -n '"confidence"|"shouldEscalate"' web/admin/src/i18n/locales` — vazio.
- `rg -n "t\('(confidence|intent|shouldEscalate)'\)" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` — vazio.
- `intent` preservado fora de `bots.detail`: `web/admin/src/app/(dashboard)/flows/page.tsx:151` e `escalationTypes.intent` nos três locales.
- `git diff --stat origin/main...HEAD` — apenas `web/admin/src/types/index.ts`, `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`, `web/admin/src/i18n/locales/{pt-BR,en,es}.json`, `web/docs/docs/painel/bots.md` e `web/admin/e2e/bots-test-modal.spec.ts` (mais os docs de spec/plano/orquestrador já commitados). Nenhum arquivo Go, Swagger, MCP ou em `web/docs/docs/api/`.

**Nota de ambiente (Playwright):** neste ambiente o dev server não consegue ocupar a porta 3000 (o Docker Desktop está escutando nela), então o `webServer` do `playwright.config.ts` falha com `EADDRINUSE :::3000`. Rode o Playwright contra um dev server em porta livre, **sem alterar o app**: use um config temporário **fora do worktree** com `testDir` absoluto em `web/admin/e2e`, `baseURL` `http://localhost:3100` e `webServer.command` `npm run dev -- -p 3100` com `cwd` em `web/admin` e `reuseExistingServer: false` (ou omita o `webServer` e suba `cd web/admin; npm run dev -- -p 3100` manualmente). O `setupAuth` é port-agnostic (cookies por domínio `localhost`, `web/admin/e2e/helpers.ts:30-44`). O mesmo config serve para as Tasks 1 e 4 e para `bots.spec.ts`/`bots-custom.spec.ts`. Não commitar esse config.

**Commits:** somente o controller comita, por task, apenas o arquivo em `Files:`, após `code-review-graph update` (ou `build` se o índice estiver de outra branch). A execução do Playwright sobe `next dev`, que pode reescrever `web/admin/next-env.d.ts` e gerar `web/admin/test-results/`/`.next/` — descartar/ignorar esses artefatos. `code-review-graph update` antes de cada commit (AGENTS.md).
