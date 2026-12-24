# Plano — PR 6: Defaults de saída da IA (64.000 tokens + Chat Completions)

Branch: `feat/bot-output-defaults-upstream` (posição 5 da cadeia) · Issue upstream: **#168** · Origem: fork PR #44 (issue fork #43)

## O que muda
1. **Saída padrão 64.000 tokens**: constante compartilhada `entity.DefaultMaxOutputTokens = 64000`
   em `internal/domain/entity/bot.go`; `NewBot` usa a constante (`MaxTokens: 1024` → constante);
   fallback em runtime do `GenerateAIResponse`
   (`internal/application/usecase/generate_ai_response.go`) alinhado; fallbacks dos 5 adapters
   (openai/custom, anthropic, ollama, openrouter, opencode) e fallback de exibição do admin
   (`bots/[id]/page.tsx`, `effectiveSavedMaxTokens`: zero/ausente → 64000, positivo preservado)
   alinhados. Override positivo por bot preservado; `CompletionRequest.MaxTokens == 0` = usar o
   padrão.
2. **Padrão da API custom → Chat Completions na criação**: constante
   `DEFAULT_CUSTOM_API_STYLE = 'chat_completions'` em `bots/page.tsx` (L81) aplicada nos **quatro**
   pontos de criação: `handleValidate` (`body.api_style`, L312), `buildCreatePayload`
   (`custom_api_style`, L378), reset ao trocar o provedor para `custom` (L465) e
   `CustomApiStyleField value=` (L484). Backend `EffectiveCustomAPIStyle` **inalterado** (vazio já
   resolve para `chat_completions`).
3. **Docs**: `web/docs/docs/api/bots-e-ia.md` (`max_tokens` padrão 64000) e
   `web/docs/docs/painel/bots.md` (Máx. Tokens padrão 64000); seção do endpoint direto
   `/ai/complete` (padrão 1024 / teto 4096) preservada.
4. **E2E** `web/admin/e2e/bots-custom.spec.ts`: criação invertida para Chat Completions (default
   pré-selecionado, discovery `api_style: 'chat_completions'`, payload `custom_api_style:
   'chat_completions'`, troca explícita para Responses) e 4 testes de `max_tokens` (3 exibição
   zero/ausente/positivo + limpar/digitar/salvar PUT `{max_tokens: 512}`).

## Decisão documentada — cap do `/ai/complete` (correção da issue)
A issue #168 pede decisão sobre o cap de `/ai/generate-response`, mas o cap
`maxCompletionTokens = 4096` (e o default `1024` do endpoint direto) pertencem a **`/ai/complete`**
(`AIHandler.Complete`, `internal/api/handlers/ai.go:19-22`; nota de correção na spec do fork,
linha 71). `/ai/generate-response` usa a configuração do bot (`GenerateAIResponse.Execute`) e
**não** passa por esse cap. Decisão: **manter** o cap de 4096 e o default de 1024 em `/ai/complete`
(protegem as API keys globais do servidor contra custo ilimitado) — não há conflito com o padrão
de 64.000 dos bots. Documentada no body (`pr-06.md`) e na spec do fork.

## Critérios de aceite da issue #168 (mapeamento explícito)
- [ ] **Bot criado (qualquer provedor) passa com `config.max_tokens = 64000` por default.**
      `entity.DefaultMaxOutputTokens = 64000`; `NewBot` usa a constante (qualquer provedor);
      `Create` preserva override positivo. Cobertura: `TestBotCreate_DefaultMaxTokens`
      (`internal/application/service/bot_test.go`),
      `TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride`
      (`internal/application/usecase/generate_ai_response_default_max_tokens_test.go`),
      `TestProvider_Complete_MaxTokensDefaultAndOverride` (anthropic/ollama), fallbacks openai e
      custom (`custom_responses_test.go`/`custom_wire_test.go`/`provider_test.go`),
      `TestOpencodeProvider_Complete_KeepsExplicitMaxTokens`,
      `TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens`.
- [ ] **Bot custom novo criado pela UI tem Chat Completions pré-selecionado e enviado como
      `custom_api_style: "chat_completions"`.** Constante `DEFAULT_CUSTOM_API_STYLE` aplicada nos
      quatro pontos de criação (acima); E2E de criação em `bots-custom.spec.ts` cobre o default
      pré-selecionado, o payload `custom_api_style: 'chat_completions'`, a discovery
      `api_style: 'chat_completions'` e a troca explícita para Responses.
- [ ] **Decisão sobre o cap documentada no PR.** Cap `4096` pertence a `/ai/complete` (não a
      `/ai/generate-response`), mantido; ver seção "Decisão documentada" e `pr-06.md`.
- [ ] **Testes atualizados verdes (Go + admin e2e); `go vet ./...`, `go build ./...`, `go test ./...`
      e `npx tsc --noEmit` passam; `make test` (`go test -v ./...`, sem `-race`) passa na suíte
      integral.** Ver "Verificação" (skips pré-existentes de Windows distinguidos; F0 com `tsc`
      limpo e os 4 E2E de `max_tokens` aprovados localmente). O CI **não** roda `make test`: seu
      equivalente integral é o job `backend` (`go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS),
      executado após a abertura do PR. **Pendente até execução integral** (`make test` local e job
      `backend` do CI) — não comprovado.

## Adaptações e resoluções de conflito
- `web/admin/src/app/(dashboard)/bots/page.tsx`: estrutura upstream mantida
  (`clearDiscovery`/`handleValidate`/auto-load); aplicada só a intenção do fork #43 (constante
  `DEFAULT_CUSTOM_API_STYLE` + inversão nos **quatro** pontos de criação, incluindo
  `buildCreatePayload` em L378). O refator de unificação dos campos de IA do #42 do fork **não**
  entra aqui: foi reativado como PR 5, no **topo** da cadeia, independente deste PR (consome os
  defaults daqui depois).
- `web/admin/e2e/bots-custom.spec.ts`: alteradas apenas expectativas de criação/default e o
  fallback de exibição/edição de `max_tokens`; os demais `'responses'` (edição/compatibilidade)
  preservados; fixture `baseConfig.max_tokens: 1024` mantida (representa bot existente).
- `web/docs`: seção do endpoint direto `/ai/complete` (padrão 1024 / teto 4096) preservada.

## Verificação (específica)
- **Go (unidade)**: `go test ./internal/domain/entity/... ./internal/application/service/...
  ./internal/application/usecase/... ./internal/adapters/ai/... -count=1` — cobre default de
  `NewBot`/criação (`TestBotCreate_DefaultMaxTokens`), override positivo preservado
  (`bot_test.go`), fallback do `GenerateAIResponse`
  (`TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride`) e fallbacks/overrides dos
  provedores (openai/custom, anthropic, ollama, openrouter, opencode:
  `TestProvider_Complete_MaxTokensDefaultAndOverride`,
  `TestOpencodeProvider_Complete_KeepsExplicitMaxTokens`,
  `TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens`).
- `go vet ./...` e `go build ./...` limpos; `go test ./...` local verde com os **3 skips
  pré-existentes de Windows** (`TestDescarteSaiNoLog`, `TestInferMimeType`,
  `TestLocalClient_Upload_InvalidDirectory`, confirmados na baseline `upstream/main`). `make test` (`Makefile`: `go test -v ./...`, sem `-race`) é alvo **local** e está
  **pendente** de execução integral; o equivalente integral no CI é o job `backend`
  (`go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS), que roda **após** a abertura do PR — o CI
  **não** roda `make test`.
- **Admin types**: `cd web/admin; npx tsc --noEmit` — limpo (verificado na F0).
- **Admin build (local, antes da F4)**: `cd web/admin; npm run build` — exigido localmente no
  branch (o job `admin` do CI roda `npx tsc --noEmit` + `npx playwright test`, **não** `npm run
  build`); execução pendente.
- **E2E**: `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "max_tokens"
  --reporter=list` — 4 testes aprovados na F0: `displays 64000 for zero max_tokens`,
  `displays 64000 for absent max_tokens`, `displays 512 for positive max_tokens` e
  `clearing and typing a new max_tokens keeps editing and saves the override` (PUT
  `{ max_tokens: 512 }`). E2E de criação (`-g "create dialog"`) atualizado no spec; a execução
  **integral** (`npx playwright test`) deve rodar **localmente antes da F4** — o CI só roda depois
  da abertura do PR (gatilho `pull_request` para `main`), não é pré-condição da F4.
- **Docs**: conferir `web/docs/docs/api/bots-e-ia.md` (`max_tokens` padrão 64000; `/ai/complete`
  segue 1024/4096) e `web/docs/docs/painel/bots.md` (Máx. Tokens padrão 64000).

## Evidência visual (obrigatória — CONTRIBUTING.md:76)
Mudança visual no admin (formulário de bots) **exige print/gif**. Tarefa (F3a, **antes da abertura
do PR**): capturar print/GIF demonstrando os novos defaults — modal de criação de bot custom com
**Chat Completions** pré-selecionado e página de edição exibindo `max_tokens` `64000` no fallback
(zero/ausente) —, commitar em `docs/screenshots/` neste branch e referenciar em `## Print` do
`pr-06.md`. Não é decisão em aberto; é requisito de merge.

## Estado da F0 (concluída na branch; ID histórico do commit: `5cccc393`)
- A F0 **já foi concluída**: os 4 testes E2E de `max_tokens` (3 casos de exibição
  zero/ausente/positivo + `clearing and typing a new max_tokens keeps editing and saves the
  override`, PUT `{max_tokens: 512}`) e o fallback `effectiveSavedMaxTokens` em
  `bots/[id]/page.tsx` (zero/ausente → 64000; positivo preservado; rascunho `NaN` continua
  editável) estão no commit `5cccc393` (amend com DCO preservado, `Signed-off-by` presente).
- Verificações da F0: `npx tsc --noEmit` limpo; `npx playwright test e2e/bots-custom.spec.ts -g
  "max_tokens"` aprovado (4 testes); re-submissão ao `revisor-pleno` com **re-review em
  andamento**.
- **Não repetir** amend/rebase/force-push.

## Dependências (alinhadas ao body `pr-06.md`)
**Depende de**: PRs 1–4 — #163 (PR 1), #165 (PR 2), #162 (PR 3) e #164 (PR 4) — mergeados antes
(stack da cadeia). O PR 5 (#166 — refator reativado) fica no **topo** da cadeia, depois deste PR,
e consome os defaults daqui; este PR **não** depende dele.

## Pendente
- Print/GIF em `docs/screenshots/` + referência no `pr-06.md` (F3a) — ver "Evidência visual".
- Pass de docs (F3a): commitar **este plano de port** com nome **distinto** —
  `docs/superpowers/2026-12-21-161856-bot-output-defaults/plano-port-bot-output-defaults.md` —
  preservando o `plano-bot-output-defaults.md` original do fork (já existe no branch) e a
  `spec-bot-output-defaults.md`; nunca sobrescrever o original.
- Verificações pendentes até execução: `make test` local (`go test -v ./...`), `npm run build` e
  `npx playwright test` integrais locais em `web/admin` antes da F4, e job `backend` do CI
  (`go test -race -count=1 ./...`, após a abertura do PR; não é `make test`).
- Criação do PR (F4).

## PR
Body: `pr-bodies/pr-06.md` · Spec do fork (no branch):
`docs/superpowers/2026-12-21-161856-bot-output-defaults/spec-bot-output-defaults.md` · Plano
original do fork (no branch):
`docs/superpowers/2026-12-21-161856-bot-output-defaults/plano-bot-output-defaults.md` · Plano de
port (a commitar na F3a):
`docs/superpowers/2026-12-21-161856-bot-output-defaults/plano-port-bot-output-defaults.md` · Spec
do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`.
