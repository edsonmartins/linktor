# AI Dedicated Providers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Adicionar três provedores de IA dedicados — `openrouter`, `opencode-go` e `opencode-zen` — com credenciais globais via env, catálogo dinâmico de modelos, sessão por conversa no Opencode Go e diagnósticos upstream sanitizados.

**Architecture:** Novos valores em `entity.AIProviderType` aceitos por `validateProvider`; `service.CompletionRequest` ganha `ConversationID` (preenchido nos call sites com conversa); `openai.ClientConfig` ganha `ExtraHeaders` (nil = no-op byte a byte, fixos vencem colisão mesmo quando omitidos) para os headers de atribuição do OpenRouter, que **reutiliza `openai.Client`** (cuja leitura do corpo em respostas não-200 passa a ser best-effort, preservando status e corpo parcial); o Opencode tem **client dedicado** em `internal/adapters/ai/opencode` (sessão `x-opencode-session` por request, timeout configurável com default 60s, UA `linktor/1.0` no chat e no GET público do catálogo, envelope de erro próprio com tipo retido); um helper compartilhado `internal/adapters/ai/modelcatalog` faz o `GET /models` (cache + retry guard atômico de 1 min, UA opcional) e um package folha `internal/adapters/ai/upstreamerr` constrói erros tipados com `SanitizedUpstreamDiagnostic() string`, propagados no `TestBot` via duck-typing (≈8 linhas, portado conceitualmente da branch `fix/custom-provider-headers` — **sem cherry-pick**). Registro condicional à key em `cmd/server/main.go`, allowlist em `internal/api/handlers/ai.go`, admin/MCP e docs alinhados.

**Tech Stack:** Go 1.26 + Gin + zap (`pkg/logger`) + `github.com/google/uuid` (backend); Next.js + TypeScript (`web/admin`); TypeScript (`mcp/linktor-mcp-server`); `github.com/stretchr/testify` nos testes.

**Spec:** `docs/superpowers/2026-12-17-010314-ai-dedicated-providers/spec-ai-dedicated-providers.md` (issue #8)

## Global Constraints

- Valores exatos dos novos providers: `openrouter`, `opencode-go`, `opencode-zen` (hífens seguem os nomes de produto/URL do gateway).
- Credenciais **globais via env** (sem `BotConfig` novo): `OPENROUTER_API_KEY` (+ `OPENROUTER_DEFAULT_MODEL`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`); `OPENCODE_API_KEY` registra os **dois** providers Opencode (mesma chave; `OPENCODE_GO_DEFAULT_MODEL`, `OPENCODE_ZEN_DEFAULT_MODEL`). Key ausente → warn no log, provider não registrado (padrão OpenAI).
- Base URLs: OpenRouter `https://openrouter.ai/api/v1`; Opencode Go `https://opencode.ai/zen/go/v1`; Opencode Zen `https://opencode.ai/zen/v1`. Overrides de base URL existem **apenas** como campo não exportado para testes in-package.
- Atribuição OpenRouter: `HTTP-Referer` ← `OPENROUTER_SITE_URL`; `X-Title` ← `OPENROUTER_APP_TITLE`; enviados somente quando configurados.
- `x-opencode-session` obrigatório em todo chat completion do Go: = `ConversationID` quando há conversa; senão UUID aleatório por request (godoc documenta: "sem conversa, cada chamada é sua própria sessão no gateway"). Zen: omite sem conversa, envia com conversa (cache affinity). Decisions/embeddings não precisam do header.
- User-Agent `linktor/1.0` em toda request do adapter Opencode — tanto o chat quanto o `GET {base}/models` público (default `Go-http-client/1.1` é desencorajado pela doc do Go). Sem rate limiter client-side no Opencode (limites do gateway viram erro upstream).
- Envelope de erro Opencode: `{"type":"error","error":{"type":"<Tipo>","message":"..."}}` (fallback: corpo bruto); o diagnóstico retém o tipo (`MissingSessionID`, `EntitlementError`). Casos documentados: 400 `MissingSessionID`, 401, 403 `EntitlementError`, limites de uso.
- Diagnóstico sanitizado: status HTTP + corpo truncado a ~512 runas (leitura best-effort, inclusive quando a leitura do corpo é interrompida) + ocorrências da API key substituídas por `[redacted]`; exposto via `SanitizedUpstreamDiagnostic() string`; visível no `TestBot` e no log.
- Catálogo: `GET {base}/models` público (sem auth; UA `linktor/1.0` no Opencode via `NewCatalog(..., userAgent)`); parse `{"data":[{"id":...}]}`, ids não vazios; fetch no registro (startup, timeout 5s, warn no log se falhar) + retry preguiçoso em `Models()` com guard de 1 min (reserva atômica da tentativa; GET fora do mutex); cache **só de sucesso**; falha → lista vazia, `/ai/complete` rejeita modelos (fail-closed), dropdown do admin usa fallback estático. Bots continuam aceitando qualquer string de modelo (validação só por tamanho).
- `ExtraHeaders` nil = no-op **byte a byte** para os providers atuais; nomes fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`) vencem colisão e ficam reservados mesmo quando o fixo é omitido (ex.: `OpenAI-Organization` sem `OrgID`). Providers atuais (openai, anthropic, ollama, custom) inchangados; testes de regressão existentes passam **sem alteração de asserção**.
- `allowedProviders` (`POST /ai/complete`): + os três novos; guardas existentes mantidos (modelo ∈ `provider.Models()`, teto `max_tokens` 4096).
- Embed no Opencode: erro explícito "não suportado" (upgrade path: implementar quando o caminho `/openai/v1/embeddings` for validado). RAG continua no provider default OpenAI.
- Embed no OpenRouter: delega ao `openai.Client` (endpoint `/embeddings` existe).
- `service.CompletionRequest.ConversationID string` com `json:"conversation_id,omitempty"` — providers atuais ignoram (nenhum wire change).
- `internal/application/service` **não importa** `internal/adapters/ai/*` (ciclo: adapters importam service). `upstreamerr` e `modelcatalog` são packages folha importados apenas pelos adapters.
- Duplicação aceita nos métodos de provider (Complete/ClassifyIntent/AnalyzeSentiment espelham o adapter OpenAI com prompts próprios) em vez de refatorar o adapter OpenAI (decisão 11 da spec; extração futura se um terceiro provider OpenAI-dialect aparecer).
- Fora de escopo (spec): streaming; retry/backoff automático (429/`Retry-After`); parâmetros de routing OpenRouter (`provider`, `models[]`, `route`, plugins); `/usage` e decisions do Opencode; embeddings do Opencode; dialectos Anthropic/Google do Zen; `custom_headers` (PR #7 descartado); cadeia de fallback do resumo de escalonamento; testes de UI (repo sem infra de componentes); criptografia/redação de novas credenciais além do padrão existente (env only).
- AGENTS.md: TDD obrigatório (teste falha primeiro, verificado); DRY/KISS/YAGNI; mudanças cirúrgicas; arquivos ≤150–300 linhas; godoc/código em **inglês** (código existente é inglês); commits seguem o padrão do repo `Task N: <descrição>` (histórico da branch em português); cada task commita **apenas** os arquivos listados em `Files:`.
- Nada é cherry-picked da branch `fix/custom-provider-headers` — apenas o padrão conceitual (duck-typing ≈8 linhas do `TestBot`) é portado.
- Frontend/MCP sem testes de runtime: verificação = typecheck (`tsc --noEmit` / `npm run typecheck`).

## Review Focus

As cinco classes de entrada/falha mais prováveis de morder um usuário, e onde cada uma fica pinada:

1. **Gateway fora do ar no startup** (os três): registro não pode falhar nem travar; `Models()` vazio; retry preguiçoso recupera sem restart e dispara **um único GET** sob concorrência. → pinado em `TestCatalog_Refresh_ErrorOnNonOK`, `TestCatalog_Models_LazyRetryGuard`, `TestCatalog_Models_ConcurrentRetrySingleFetch` (Task 4) e nos testes de construção com catálogo quebrado das Tasks 9/10.
2. **Chamada sem conversa no Opencode Go** (`TestBot`, ClassifyIntent/AnalyzeSentiment): header `x-opencode-session` sempre presente com UUID **aleatório por request** (ausência = 400 `MissingSessionID` do gateway). → pinado em `TestGoProvider_SessionPolicy` (Task 10).
3. **Corpo de erro upstream ecoando a API key** (401/402/403/429): a key nunca pode aparecer na mensagem do `TestBot`, no log nem em `EscalateReason`; status + corpo truncado devem aparecer, inclusive quando a leitura do corpo é interrompida. → pinado em `TestUpstreamError_New_RedactsAPIKey` e `TestUpstreamError_Wrap_RecoversStatus` (Task 2), testes de sanitização/corpo interrompido (Tasks 3, 9, 10) e `TestBotService_TestBot_PropagatesSanitizedDiagnostic` (Task 7).
4. **Colisão/nil de `ExtraHeaders`**: fixos vencem colisão — nomes fixos reservados mesmo quando omitidos; nil = requests idênticas ao baseline equivalente (`nil` vs `{}`) para openai/anthropic/ollama/custom. → pinado nos testes da Task 3.
5. **Fetch dinâmico do catálogo falhando/vazio/atrasado no admin**: fallback estático mantém o formulário utilizável; o modelo salvo é preservado e editável sem trocar de provider; resposta obsoleta é descartada (request id). → sem teste automatizado (spec exclui testes de UI); pinado por typecheck + verificação manual na Task 5 (reabrir bot salvo e salvar modelo fora do fallback; erro/lista vazia; troca de provider com resposta pendente) e no critério 10 da spec.

## Decisões do plano

Decisões que a spec delegou ao plano (YAGNI — nada além do pedido):

1. **Construtores do Opencode**: `NewGoProvider`/`NewZenProvider` públicos sobre uma implementação interna compartilhada (`requireSession bool`). Justificativa: registro explícito e auto-documentado no `main.go`; a política de sessão é fixa por variante (sem opção em runtime — YAGNI); espelha o naming `openai.NewProvider`/`anthropic.NewProvider`. A spec abriu as duas opções (§4).
2. **Localização do erro sanitizado**: package folha novo `internal/adapters/ai/upstreamerr` com `New(statusCode, body, apiKey)` (para o client dedicado do Opencode, que tem status+corpo) e `Wrap(err, apiKey)` (para o OpenRouter, cujo `openai.Client` embute status+corpo na mensagem `API error (<status>): <corpo>`; `Wrap` extrai o status desse prefixo quando presente). Justificativa: DRY (E1) entre os dois adapters; folha — não cria ciclo (`service` não importa); não polui o `modelcatalog` (responsabilidade única, E5); não altera o tipo de erro do `openai.Client` (critério 9 — providers atuais inchangados). A spec abriu "autocontido por adapter ou helper pequeno compartilhado" (§5).
3. **Default models internos do Opencode**: Go `deepseek-v4.1-flash`, Zen `deepseek-v4.1-flash-free` — modelos verificados no catálogo na pesquisa da spec; as envs `OPENCODE_GO_DEFAULT_MODEL`/`OPENCODE_ZEN_DEFAULT_MODEL` sobrepõem. A spec fixou o default interno só do OpenRouter (`openai/gpt-4o-mini`); este é o único ponto não fixado pela spec → **sinalizado ao revisor**.
4. **Override de base URL para testes**: campo **não exportado** `baseURL` no `ProviderConfig` dos dois adapters (preenchido só por testes in-package). A spec autorizou "override interno apenas para testes" para o Opencode (§4); o OpenRouter precisa do mesmo mecanismo para capturar headers via httptest (critério 5).
5. **GET do catálogo sem autenticação** (`/models` é público nos três gateways, pesquisa da spec). Efeito colateral aceito: o teste de registro em `cmd/server` executa um GET real contra endpoint público (nenhuma credencial é enviada; asserções não dependem do resultado; latência pior-caso ~15s se o endpoint black-holar). Alternativa rejeitada: env de override de URL (YAGNI). **Aceito pelo revisor.**
6. **O client Opencode não implementa `GET /models`**: a spec §4 cita o endpoint na descrição da superfície do gateway, mas também manda `Models()` via helper de catálogo; o `modelcatalog` compartilhado já faz o GET — implementar no client seria código morto (YAGNI).
7. **Teste do call site do usecase**: `GenerateAIResponseUseCase.Execute` exige mocks de 4 interfaces + fake provider para chegar ao `Complete`; custo aceito para pinar o caminho `/ai/generate-response` (critério 2) — sem ele, só o `processAIMessage` estaria coberto.
8. **Paridade MCP sem `custom`**: a union `AIProviderType` do SDK MCP hoje não inclui `custom` (gap pré-existente); a spec pede só os três novos → não adiciona `custom` (S3: reportar, não consertar). **Sinalizado ao revisor.**
9. **Docs sem `custom`**: as listas de providers em `bots-e-ia.md` também omitem `custom` hoje; a spec pede "+ os três novos" → adicionar só os três (S3). Gap **sinalizado ao revisor**.
10. **Helper de registro**: `registerDedicatedAIProviders(aiFactory)` extraído no `cmd/server/main.go` (a spec antecipou "helper de registro testável se o plano precisar extrair"). O registro existente de OpenAI/Anthropic/Ollama não é tocado.
11. **Embed do OpenRouter**: delega `req.Model` ao `openai.Client` sem default de embedding (RAG continua no OpenAI, decisão 8 da spec) — um default inventado seria requisito fora da spec.
12. **Leitura best-effort no `openai.Client` (além de `ExtraHeaders`)**: a decisão 3 da spec limita a alteração do cliente OpenAI a `ExtraHeaders`, mas §5 e o critério 7 exigem diagnóstico com status + corpo truncado (leitura best-effort) e o OpenRouter reutiliza esse cliente (decisão 3). A extensão fica restrita ao caminho **não-200 com leitura de corpo interrompida**: o erro mantém o status e os bytes parciais em `API error (<status>): <corpo>`; o caminho 200 (`read response: %w`), o caminho `postCustom` e as requests permanecem idênticos (critério 9, nenhuma asserção legada muda). → **Sinalizado ao revisor** (spec read-only; se o revisor exigir registro na spec, ele precisará ser atualizado).
13. **UA no catálogo compartilhado**: `modelcatalog.NewCatalog(modelsURL, userAgent)` envia `User-Agent` apenas quando `userAgent != ""`, nunca credenciais; o Opencode passa `linktor/1.0` (decisão 10 exige UA em toda request do adapter, inclusive o `GET /models` público) e o OpenRouter passa `""` (sem exigência de UA próprio).

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `internal/domain/entity/bot.go` | constantes `AIProviderOpenRouter/OpenCodeGo/OpenCodeZen` + comentário do campo `Provider` | 1 |
| `internal/api/handlers/bot.go` | comentário do campo `Provider` de `CreateBotRequest` (somente comentário) | 1 |
| `internal/application/service/bot.go` | `validateProvider` (+3); `processAIMessage` preenche `ConversationID`; `TestBot` duck-typing do diagnóstico e causa pública de provider dedicado ausente | 1, 6, 7 |
| `internal/application/service/bot_test.go` | testes de validação, `ConversationID`, diagnóstico do `TestBot` | 1, 6, 7 |
| `internal/application/service/ai_provider.go` | `CompletionRequest.ConversationID` | 6 |
| `internal/application/usecase/generate_ai_response.go` | preenche `ConversationID` no `completionReq` | 6 |
| `internal/application/usecase/generate_ai_response_conversation_test.go` | teste do `Execute` (ConversationID propagado, fixtures completos) | 6 |
| `internal/adapters/ai/upstreamerr/upstreamerr.go` + `_test.go` | erro tipado com diagnóstico sanitizado (`Wrap` recupera status) | 2 |
| `internal/adapters/ai/openai/client.go` + `client_test.go` | `ExtraHeaders` (fixos reservados) + leitura best-effort de corpo não-200 + regressão | 3 |
| `internal/adapters/ai/modelcatalog/modelcatalog.go` + `_test.go` | fetch/cache/retry guard atômico do catálogo (UA opcional) | 4 |
| `web/admin/src/types/index.ts` | union `AIProvider` += 3 | 5 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | criação: `providerConfigs` + dropdown dinâmico | 5 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | detalhe: `providerConfigs`, catálogo do provider dedicado na abertura, preserva modelo salvo e permite editar sem trocar provider | 5 |
| `mcp/linktor-mcp-server/src/api/types.ts` | union `AIProviderType` += 3 | 5 |
| `internal/api/handlers/ai.go` + `ai_test.go` | `allowedProviders` += 3, godoc, matriz de testes dos três dedicados + regressão Ollama | 8 |
| `internal/adapters/ai/openrouter/provider.go` + `provider_test.go` | adapter OpenRouter | 9 |
| `internal/adapters/ai/opencode/client.go` + `provider.go` + `_test.go`s | adapter Opencode (Go/Zen): sessão, UA (chat + catálogo), timeout configurável, envelope com tipo | 10 |
| `cmd/server/main.go` | `registerDedicatedAIProviders` + chamada no `main()` | 11 |
| `cmd/server/dedicated_providers_test.go` | teste do registro por env (inclui `GetForBot` com/sem key) | 11 |
| `.env.example` | novas vars documentadas + nota do repasse no Compose de produção | 11 |
| `web/docs/docs/api/bots-e-ia.md` | lista de providers aceita | 12 |
| `web/docs/docs/implantar/producao.md` | tabela de variáveis não repassadas pelo Compose: novos provedores | 12 |
| `docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml` | artefatos Swagger regenerados (`entity.Bot`, `CreateBotRequest`, `entity.AIProviderType`) | 12 |

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] Instalar dependências do admin a partir do lockfile, sem alterá-lo.

Run (raiz do repo): `npm ci --prefix web/admin --no-audit --no-fund`
Expected: PASS. Verificar lockfile intacto: `git status --short -- web/admin/package-lock.json` não imprime nada.

- [ ] Instalar dependências do SDK MCP a partir do lockfile, sem alterá-lo.

Run (raiz do repo): `npm ci --prefix mcp/linktor-mcp-server --no-audit --no-fund`
Expected: PASS. `git status --short -- mcp/linktor-mcp-server/package-lock.json` não imprime nada.

- [ ] Confirmar toolchain.

Run: `go version; golangci-lint --version`
Expected: ambos imprimem versão (golangci-lint com a config `.golangci.yml` da raiz).

---

## Fase 1 — Fundações e frontend (Tasks 1–5; paralelas, arquivos disjuntos)

### Task 1: Domínio — tipos de provider dedicados e validateProvider

**Goal:** `validateProvider` aceitar `openrouter`, `opencode-go` e `opencode-zen` no create/update de bot (critério 1 da spec).

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/bot.go` (bloco de constantes `AIProviderType` ~linhas 23–28; comentário do campo `Provider` na struct `Bot`)
- Modify: `internal/application/service/bot.go` (`validateProvider`, ~linha 973)
- Modify: `internal/api/handlers/bot.go` (comentário do campo `Provider` de `CreateBotRequest`, linha 48 — somente comentário)
- Test: `internal/application/service/bot_test.go`

**Interfaces:**
- Consumes: nada.
- Produces: `entity.AIProviderOpenRouter AIProviderType` (`"openrouter"`), `entity.AIProviderOpenCodeGo AIProviderType` (`"opencode-go"`), `entity.AIProviderOpenCodeZen AIProviderType` (`"opencode-zen"`), cada um com godoc no estilo das existentes. Tasks 8, 9, 10, 11 dependem destes nomes.

- [ ] **Step 1: Escrever os testes que falham** (em `bot_test.go`, junto dos testes de provider existentes)

```go
func TestBotService_Create_AcceptsDedicatedProviders(t *testing.T) {
	ctx := context.Background()
	for _, provider := range []entity.AIProviderType{
		entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen,
	} {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
			Provider: provider, Model: "modelo-1",
		})
		if err != nil {
			t.Fatalf("provider %q: expected no error, got %v", provider, err)
		}
		if botRepo.Bots[bot.ID].Provider != provider {
			t.Fatalf("provider %q: not persisted with the right provider", provider)
		}
	}
}
```

E o análogo `TestBotService_Update_AcceptsDedicatedProviders`: bot openai existente em `MockBotRepository`; para cada um dos três providers, `svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &p})` deve persistir sem erro (mesmo padrão do existente `TestBotService_Update_UnsupportedProviderRejected`, que deve continuar verde).

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/application/service/ -run "AcceptsDedicatedProviders" -v`
Expected: FAIL — `"unsupported provider: openrouter"` (e demais).

- [ ] **Step 3: Implementar**

Em `internal/domain/entity/bot.go`, o bloco de constantes vira (gofmt alinha):

```go
const (
	AIProviderOpenAI      AIProviderType = "openai"
	AIProviderAnthropic   AIProviderType = "anthropic"
	AIProviderOllama      AIProviderType = "ollama"
	AIProviderCustom      AIProviderType = "custom"      // OpenAI-compatible endpoint configured per bot
	AIProviderOpenRouter  AIProviderType = "openrouter"  // OpenRouter gateway (OpenAI-compatible, global key)
	AIProviderOpenCodeGo  AIProviderType = "opencode-go" // Opencode Go gateway (x-opencode-session required)
	AIProviderOpenCodeZen AIProviderType = "opencode-zen" // Opencode Zen gateway (session optional)
)
```

Atualizar o comentário do campo `Provider` na struct `Bot`: `// openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`.

No mesmo passo, atualizar o comentário do campo `Provider` de `CreateBotRequest` em `internal/api/handlers/bot.go:48` para a mesma lista (`// openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`). Esses comentários alimentam os schemas `entity.Bot` e `handlers.CreateBotRequest` do Swagger, cuja regeneração é feita na Task 12.

Em `validateProvider` (`internal/application/service/bot.go`), ampliar o `case`:

```go
case entity.AIProviderOpenAI, entity.AIProviderAnthropic, entity.AIProviderOllama, entity.AIProviderCustom,
	entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
```

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/application/service/ ./internal/domain/entity/`
Expected: PASS — os novos testes verdes e `TestBotService_Create_RejectsUnsupportedProvider`/`TestBotService_Update_UnsupportedProviderRejected` ("" e "garbage") inalterados.

- [ ] **Step 5: Commit**

```bash
git add internal/domain/entity/bot.go internal/application/service/bot.go internal/application/service/bot_test.go internal/api/handlers/bot.go
git commit -m "Task 1: Domínio - tipos de provider dedicados e validateProvider"
```

**Critério de pronto:** spec critério 1 (validateProvider) — os três providers são aceitos no create/update; rejects de valores inválidos inalterados; comentários de provider (entity.Bot e CreateBotRequest) atualizados para os comentários do Swagger regenerado na Task 12.

### Task 2: upstreamerr — erro tipado com diagnóstico sanitizado

**Goal:** erro tipado compartilhado (`status + corpo ~512 runas + key redigida`) com `SanitizedUpstreamDiagnostic() string` (spec §5, critério 7).

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/upstreamerr/upstreamerr.go`
- Test: `internal/adapters/ai/upstreamerr/upstreamerr_test.go`

**Interfaces:**
- Consumes: biblioteca padrão (`fmt`, `strings`, `unicode/utf8`).
- Produces (Tasks 9, 10 dependem; o duck-typing da Task 7 depende da forma da interface):

```go
// Package upstreamerr builds sanitized error diagnostics for dedicated AI
// gateways (OpenRouter, Opencode Go/Zen): upstream bodies never expose the API
// key and are truncated before reaching logs or responses.
package upstreamerr

const MaxDiagnosticRunes = 512

type UpstreamError struct {
	StatusCode int // HTTP status of the failure; 0 when it carries none
	Body       string // sanitized: API key redacted, truncated to MaxDiagnosticRunes runes
}

func New(statusCode int, body, apiKey string) *UpstreamError
// Wrap extracts the status from the "API error (<status>): " prefix produced by
// openai.Client when present; the remaining text (or the whole err.Error()
// when there is no prefix) becomes the sanitized Body. StatusCode is 0 when no
// prefix is present.
func Wrap(err error, apiKey string) *UpstreamError
func (e *UpstreamError) Error() string // "API error (<status>): <body>" quando StatusCode != 0; senão Body
func (e *UpstreamError) SanitizedUpstreamDiagnostic() string // == Error()
```

Sanitização: `strings.ReplaceAll(text, apiKey, "[redacted]")` quando `apiKey != ""`; depois truncar a ~`MaxDiagnosticRunes` runas (não bytes).

- [ ] **Step 1: Escrever os testes que falham** (`upstreamerr_test.go`)

- `TestUpstreamError_New_RedactsAPIKey`: `New(401, `{"error":{"message":"invalid key sk-test-123"}}`, "sk-test-123")` → `SanitizedUpstreamDiagnostic()` contém `[redacted]` e **não** contém `sk-test-123`.
- `TestUpstreamError_New_TruncatesBody`: body de 1000 runas → `utf8.RuneCountInString(e.Body) == 512`.
- `TestUpstreamError_Error_IncludesStatus`: `New(402, "credits exhausted", "")` → `Error() == "API error (402): credits exhausted"` e `SanitizedUpstreamDiagnostic() == Error()`.
- `TestUpstreamError_Wrap_RedactsAndSanitizes`: `Wrap(fmt.Errorf("API error (401): invalid key %s", "sk-or-secret"), "sk-or-secret")` → `StatusCode == 401`; `Body` contém `invalid key [redacted]` e não contém `sk-or-secret`; `Error()`/`SanitizedUpstreamDiagnostic()` == `"API error (401): invalid key [redacted]"`.
- `TestUpstreamError_Wrap_WithoutStatusPrefix`: `Wrap(errors.New("connection reset by peer"), "sk-or-secret")` → `StatusCode == 0` e `Error() == Body == "connection reset by peer"`.
- `TestUpstreamError_Wrap_Truncates`: erro de 1000 runas (sem prefixo de status) → `RuneCountInString(e.Body) == 512`.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/upstreamerr/ -v`
Expected: FAIL — `undefined: upstreamerr` (package não existe).

- [ ] **Step 3: Implementar** `upstreamerr.go` conforme as assinaturas acima. `New`/`Wrap` chamam um `sanitize(text, apiKey string) string` não exportado (redige a key, depois trunca). `Wrap` só envolve erros não-nil (cenário de uso único: falhas do client HTTP): se `err.Error()` começa com `"API error (<status>): "` (formato do `openai.Client`), extrai o inteiro de status para `StatusCode` e sanitiza o restante como `Body`; sem o prefixo, `StatusCode` fica 0 e `Body` é o texto sanitizado inteiro.

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/upstreamerr/ -v`
Expected: PASS — 6 testes.

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/upstreamerr/
git commit -m "Task 2: Adapters - erro upstream tipado com diagnóstico sanitizado"
```

**Critério de pronto:** spec §5 (parte do erro tipado) — status + corpo ~512 runas + key `[redacted]`; `SanitizedUpstreamDiagnostic() string` exposta.

### Task 3: openai.ClientConfig.ExtraHeaders (+ regressão byte a byte)

**Goal:** `openai.ClientConfig` ganha `ExtraHeaders map[string]string`, aplicado em `setHeaders` **antes** dos fixos (fixos vencem colisão e seus nomes ficam reservados mesmo quando o fixo é omitido); `nil` = no-op byte a byte (spec §3, decisão 3; critérios 7, 9). A leitura do corpo em respostas **não-200** de `CreateChatCompletion` e `CreateEmbedding` passa a ser best-effort (preserva status e bytes parciais quando a leitura é interrompida) — alinhado à spec §5/critério 7 e sem alterar requests, o caminho `postCustom`, o caminho 200 nem as asserções legadas.

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` (`ClientConfig` ~linhas 36–45; struct `Client` ~linhas 25–33; `NewClient` ~linhas 48–80; leitura do corpo em `CreateChatCompletion` ~linhas 200–211 e `CreateEmbedding` ~linhas 254–265; `setHeaders` ~linhas 388–396)
- Test: `internal/adapters/ai/openai/client_test.go`

**Interfaces:**
- Consumes: nada.
- Produces: campo `ExtraHeaders map[string]string` em `openai.ClientConfig` — godoc: "extra headers applied before the fixed ones (fixed names are reserved and win collisions); nil is a no-op"; erros de resposta não-200 preservam `API error (<status>): <body>` com status e bytes parciais mesmo quando a leitura do corpo falha. Task 9 consome ambos.

- [ ] **Step 1: Escrever os testes que falham** (em `client_test.go`, padrão httptest existente do arquivo — servidor captura `r.Header.Clone()`)

- `TestClient_CreateChatCompletion_ExtraHeadersApplied`: `ExtraHeaders: map[string]string{"HTTP-Referer": "https://app.example", "X-Title": "Linktor"}` → request capturada tem os dois headers com os valores.
- `TestClient_CreateChatCompletion_ExtraHeadersLoseToFixedHeaders`: `ExtraHeaders: {"Content-Type": "text/plain", "Authorization": "Bearer evil", "OpenAI-Organization": "evil-org"}` com `APIKey: "sk-test"`, `OrgID: "org-real"` → Content-Type `application/json`, Authorization `Bearer sk-test`, OpenAI-Organization `org-real`.
- `TestClient_CreateChatCompletion_ExtraHeadersCannotSetReservedHeaders`: mesmos extras com `APIKey: "sk-test"` e `OrgID: ""` → `OpenAI-Organization` **ausente** (nome fixo reservado mesmo quando o valor fixo é omitido), Content-Type `application/json`, Authorization `Bearer sk-test`.
- `TestClient_CreateChatCompletion_NilExtraHeadersUnchanged` (regressão): capturar `r.Header.Clone()` de duas requests equivalentes — uma com `ExtraHeaders: nil` e outra (baseline) com `ExtraHeaders: map[string]string{}` — e comparar os mapas inteiros por igualdade (o transporte adiciona os mesmos headers nas duas; **não** comparar o `r.Header` inteiro apenas com os headers da aplicação); além disso conferir `Content-Type == application/json`, `Authorization == Bearer sk-test` e `OpenAI-Organization` ausente com `OrgID: ""`.
- `TestClient_ErrorPreservesStatusOnInterruptedBody` (subcasos chat e embedding): servidor httptest responde não-200 (ex.: 502) anunciando `Content-Length` maior que o corpo parcial escrito (a conexão fecha e `io.ReadAll` devolve erro com bytes parciais) → `CreateChatCompletion`/`CreateEmbedding` devolve erro contendo `API error (502)` e o texto parcial lido (leitura best-effort).
- `TestClient_OK_InterruptedBodyStillReturnsReadError` (regressão do caminho 200): status 200 com corpo interrompido → erro contém `read response` (comportamento legado preservado).

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/openai/ -run "ExtraHeaders|InterruptedBody" -v`
Expected: FAIL — `unknown field ExtraHeaders in struct literal` e falhas nos testes de leitura interrompida (`read response` sem status/corpo parcial).

- [ ] **Step 3: Implementar**

`ClientConfig` ganha:

```go
	// ExtraHeaders are applied before the fixed headers in setHeaders; the
	// fixed header names (Content-Type, Authorization, OpenAI-Organization)
	// are reserved and win any collision even when their fixed value is
	// omitted. nil is a no-op: requests stay byte-identical.
	ExtraHeaders map[string]string
```

`Client` ganha o campo `extraHeaders map[string]string`; `NewClient` armazena `config.ExtraHeaders`. `setHeaders` aplica os extras **primeiro**, pulando os nomes fixos reservados (comparação por `http.CanonicalHeaderKey`):

```go
func (c *Client) setHeaders(req *http.Request) {
	// Extras go first; the fixed header names stay reserved even when the
	// fixed value itself is omitted (e.g. OpenAI-Organization without OrgID).
	for k, v := range c.extraHeaders {
		switch http.CanonicalHeaderKey(k) {
		case "Content-Type", "Authorization", "OpenAI-Organization":
			continue
		}
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	// ... restante inalterado ...
}
```

Leitura best-effort do corpo em `CreateChatCompletion` (~200–210) e `CreateEmbedding` (~254–264) — mesmo trecho nos dois:

```go
	respBody, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		// Best-effort: keep the status and any partial body when the read is
		// interrupted so upstream diagnostics keep both.
		var apiErr APIError
		if err := json.Unmarshal(respBody, &apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, apiErr.Error.Message)
		}
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(respBody))
	}
	if readErr != nil {
		return nil, fmt.Errorf("read response: %w", readErr)
	}
```

O caminho `postCustom` (provider custom) e o caminho 200 permanecem idênticos (`read response: %w` no 200 interrompido); requests com `ExtraHeaders` nil continuam byte a byte iguais.

**Alinhamento com a spec:** a decisão 3 da spec limita a alteração do cliente OpenAI a `ExtraHeaders`, mas a §5 exige diagnóstico com status + corpo truncado (leitura best-effort) e o critério 7 exige o status visível no `TestBot`; como o OpenRouter reutiliza `openai.Client` (decisão 3), a leitura interrompida de respostas não-200 precisa preservar status/corpo parcial. A extensão fica restrita a esse caminho de erro (caminho 200, `postCustom` e requests inalterados — critério 9) e está registrada na Decisão 12 e nas Observações para o revisor.

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/openai/ -v`
Expected: PASS — novos testes verdes e **todos** os existentes verdes sem alteração de asserção (critério 9).

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/openai/client.go internal/adapters/ai/openai/client_test.go
git commit -m "Task 3: OpenAI client - ExtraHeaders (fixos reservados) e leitura best-effort em erro"
```

**Critério de pronto:** spec decisão 3 + critério 9 — nil = no-op; nomes fixos reservados/vencendo colisão mesmo quando omitidos; status e corpo parcial preservados em não-200 interrompido; regressão intacta.

### Task 4: modelcatalog — fetch, cache e retry guard

**Goal:** helper compartilhado de catálogo dinâmico: `GET {modelsURL}` (público, UA opcional, sem credenciais), parse `data[].id`, cache com mutex, fetch no registro (timeout 5s) + retry preguiçoso com guard de 1 min e reserva atômica da tentativa (GET fora do mutex), cache só de sucesso (spec §5; critério 6).

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/modelcatalog/modelcatalog.go`
- Test: `internal/adapters/ai/modelcatalog/modelcatalog_test.go`

**Interfaces:**
- Consumes: biblioteca padrão (`net/http`, `encoding/json`, `sync`, `time`, `context`). O package não loga — o warn do fetch no registro é responsabilidade dos construtores dos providers (Tasks 9/10, via `pkg/logger`, padrão já usado em `internal/adapters/whatsapp_official`).
- Produces (Tasks 9, 10 dependem):

```go
// Package modelcatalog fetches and caches the public model catalog of an
// OpenAI-compatible gateway (GET /models), with a startup fetch and a guarded
// lazy retry so a gateway outage degrades to an empty list instead of
// hammering the endpoint.
package modelcatalog

// NewCatalog returns a catalog for modelsURL (public, unauthenticated).
// userAgent, when non-empty, is sent as User-Agent on every GET; no
// credentials or Authorization header are ever sent. The fetch timeout is 5s;
// the lazy retry guard is 1 minute.
func NewCatalog(modelsURL, userAgent string) *Catalog

// Refresh fetches modelsURL and caches the model ids on success only. Payload
// shape: {"data":[{"id":"..."},...]}; empty ids are skipped.
func (c *Catalog) Refresh(ctx context.Context) error

// Models returns the cached ids (empty slice when none). When empty and the
// retry guard elapsed, it reserves the attempt under the mutex, fetches
// outside the lock and stores on success; concurrent callers during an
// attempt return the empty list without issuing another GET.
func (c *Catalog) Models() []string
```

Estrutura interna: `modelsURL string`, `userAgent string`, `httpClient *http.Client` (timeout 5s), `mu sync.Mutex`, `models []string`, `lastAttempt time.Time`, `retryInterval time.Duration` (default `time.Minute`; **não exportado** — testes in-package encurtam). `Models()` devolve slice não-nil (vazio quando sem modelos). Fetch no registro é feito pelos construtores dos providers chamando `Refresh(context.Background())` + warn via `logger.Warn` quando falha (godoc do `NewCatalog` documenta o uso). O Opencode passa `userAgent = "linktor/1.0"` (decisão 10); o OpenRouter passa `""`.

- [ ] **Step 1: Escrever os testes que falham** (`modelcatalog_test.go`, package `modelcatalog`, httptest)

- `TestCatalog_Refresh_ParsesDataIDs`: payload `{"data":[{"id":"a"},{"id":""},{"id":"b"}]}` → após `Refresh`, `Models() == []string{"a","b"}`.
- `TestCatalog_Refresh_ErrorOnNonOK`: servidor 500 → `Refresh` devolve erro; `Models()` vazio (slice não-nil).
- `TestCatalog_Refresh_CachesSuccessOnly`: 1ª chamada 500 (erro), 2ª 200 → ids em cache.
- `TestCatalog_Models_LazyRetryGuard`: servidor que falha; `Refresh` falha (hits=1); `Models()` → hits continua 1 (guard); então `c.retryInterval = 10 * time.Millisecond` (campo in-package), `time.Sleep(15ms)`, servidor passa a 200 → `Models()` → hits=2 e lista populada.
- `TestCatalog_Models_CachedNoRefetch`: após sucesso, 3 chamadas de `Models()` → hits continua 1.
- `TestCatalog_Models_ConcurrentRetrySingleFetch`: `Refresh` inicial falha (hits=1); `c.retryInterval = 10 * time.Millisecond`; o servidor atrasa a resposta do retry (ex.: `time.Sleep(50 * time.Millisecond)`) e responde 200; após `time.Sleep(15ms)`, disparar N=10 goroutines (largada sincronizada com canal + `sync.WaitGroup`) chamando `Models()`; aguardar todas → `hits == 2` (uma falha inicial + **um único** retry) e o cache fica populado. Sem a reserva atômica sob mutex, várias goroutines passariam pelo guard e `hits > 2`.
- `TestCatalog_Refresh_SendsUserAgentWithoutAuth`: `NewCatalog(srv.URL, "linktor/1.0")` → request do GET tem `User-Agent: linktor/1.0` e nenhum header `Authorization`; `NewCatalog(srv.URL, "")` → também sem `Authorization` (UA default do transporte não é asserido).

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/modelcatalog/ -v`
Expected: FAIL — package/símbolos indefinidos.

- [ ] **Step 3: Implementar** (~70 linhas)

`fetch(ctx)` (não exportado): GET em `modelsURL` com o cliente 5s; define `User-Agent` apenas quando `c.userAgent != ""`; nunca envia `Authorization`; não-200 ou erro de parse → erro (cache inalterado); parse `struct { Data []struct { ID string `json:"id"` } `json:"data"` }`, descartar ids vazios.
`Refresh`: lock → `lastAttempt = time.Now()` → unlock → `fetch(ctx)` **fora do mutex** → em sucesso, lock → grava `models` (slice não-nil) → unlock; devolve o erro do fetch.
`Models`: lock; com modelos → devolver cópia e unlock; sem modelos e `time.Since(lastAttempt) < retryInterval` → devolver slice vazio não-nil e unlock; senão **reservar** `lastAttempt = time.Now()` sob o mutex, unlock, `fetch(context.Background())` silencioso fora do mutex, em sucesso lock → gravar cache → unlock, então lock → devolver cópia → unlock. Nenhum I/O com `mu` preso; a reserva da tentativa sob o mutex garante que chamadas concorrentes disparem um único GET.
`NewCatalog`: `httpClient: &http.Client{Timeout: 5 * time.Second}`, `retryInterval: time.Minute`, `userAgent: userAgent`.
Warn do fetch no registro: responsabilidade do chamador (construtores dos providers — Tasks 9/10).

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/modelcatalog/ -v`
Expected: PASS — 7 testes.

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/modelcatalog/
git commit -m "Task 4: Adapters - helper modelcatalog com cache, retry guard atômico e User-Agent"
```

**Critério de pronto:** spec §5 (parte do catálogo) — cache + retry guard testados com httptest, com retry único sob concorrência; GET público sem credenciais e UA opcional; falha → vazio, sem quebrar nada; recupera sem restart.

### Task 5: Admin UI + paridade MCP

**Goal:** os três providers aparecem nos formulários de bot (criação e detalhe) com dropdown dinâmico via `GET /ai/providers/:provider/models` + fallback estático; no detalhe o catálogo do provider dedicado ativo é carregado na abertura, o modelo salvo é preservado (mesmo fora do fallback) e pode ser editado sem trocar de provider; union MCP em paridade (spec §7; critério 10).

**Depends on:** [] (strings fixadas pela spec; não dependem do backend desta branch)

**Files:**
- Modify: `web/admin/src/types/index.ts` (linha 650)
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` (`providerConfigs` ~linhas 96–113; `availableModels` ~linha 371; `onValueChange` do provider ~linhas 429–437)
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (`providerConfigs` ~linha 73; `canSaveModel` ~linhas 314–316; fetch/estado ~linhas 250–261 e 482; `useEffect` de carga na abertura + `onValueChange` ~linhas 657–662; `disabled` e options do model select ~linhas 677–690)
- Modify: `mcp/linktor-mcp-server/src/api/types.ts` (linha 238)

**Interfaces:**
- Consumes: endpoint existente `GET /api/v1/ai/providers/:provider/models` (handler `AIHandler.GetModels`; responde `{success, data: {provider, models: string[]}}` — `api.get` já desembrulha `data`).
- Produces: `AIProvider`/`AIProviderType` com os três novos valores (consumidos apenas pelos arquivos desta task).

- [ ] **Step 1: Tipos (admin + MCP)**

`web/admin/src/types/index.ts`:

```ts
export type AIProvider = 'openai' | 'anthropic' | 'ollama' | 'custom' | 'openrouter' | 'opencode-go' | 'opencode-zen'
```

`mcp/linktor-mcp-server/src/api/types.ts` (NÃO adiciona `custom` — gap pré-existente fora de escopo, decisão 8):

```ts
export type AIProviderType = 'openai' | 'anthropic' | 'ollama' | 'openrouter' | 'opencode-go' | 'opencode-zen'
```

- [ ] **Step 2: `providerConfigs` nas duas páginas** (entries novas; modelos = sugestões fallback validadas na pesquisa da spec, 2–3 cada)

```ts
  openrouter: {
    label: 'OpenRouter',
    models: ['openai/gpt-4o-mini', 'openai/gpt-6.3-astra', 'deepseek/deepseek-v4.1-flash-1214'],
  },
  'opencode-go': {
    label: 'Opencode Go',
    models: ['deepseek-v4.1-flash', 'deepseek-v4-pro', 'glm-5.3'],
  },
  'opencode-zen': {
    label: 'Opencode Zen',
    models: ['deepseek-v4.1-flash-free', 'claude-sonnet-4-6'],
  },
```

(chaves com hífen entre aspas; o restante de `providerConfigs` inalterado.)

- [ ] **Step 3: Dropdown dinâmico — página de criação (`bots/page.tsx`)**

- Const de módulo: `const DYNAMIC_MODEL_PROVIDERS: AIProvider[] = ['openrouter', 'opencode-go', 'opencode-zen']`.
- Reusar o estado e a mecânica do fluxo custom existente (`customModels`, `modelsRequestRef`, `invalidateCustomModels`) para os providers dinâmicos (atualizar o comentário do estado: "modelos descobertos: endpoint custom ou catálogo do provider dinâmico").
- Fetch (guard de request id existente; erro ou lista vazia → manter o fallback estático: `customModels` permanece vazio — `[]` em `bots/page.tsx`, `null` em `bots/[id]/page.tsx`; a lógica `customModels?.length ? ... : ...` cobre os dois):

```ts
const fetchDynamicModels = async (provider: AIProvider) => {
  const requestId = ++modelsRequestRef.current
  try {
    const data = await api.get<{ models: string[] }>(`/ai/providers/${provider}/models`)
    if (requestId !== modelsRequestRef.current) return
    const models = data.models ?? []
    if (models.length === 0) return // static fallback stays in place
    setCustomModels(models)
    setFormData((prev) => (models.includes(prev.model) ? prev : { ...prev, model: models[0] }))
  } catch {
    // keep the static fallback
  }
}
```

- No `onValueChange` do provider (~linha 429): após `invalidateCustomModels()` e o `setFormData` existente, disparar `fetchDynamicModels(value)` quando `DYNAMIC_MODEL_PROVIDERS.includes(value)`.
- `availableModels` (~linha 371): `const availableModels = customModels?.length ? customModels : (providerConfigs[formData.provider]?.models || [])` — o dropdown de modelo (renderizado só para provider !== 'custom') passa a listar o catálogo dinâmico quando presente.
- Fluxo custom (campos URL/token, "Ver modelos") **inalterado**.

- [ ] **Step 4: Dropdown dinâmico — página de detalhe (`bots/[id]/page.tsx`)**

- Mesma const `DYNAMIC_MODEL_PROVIDERS` e mesmo estado (`customModels`/`modelsRequestRef`/`invalidateCustomModels` já existem nas linhas 250–261; reusar). Fetch próprio da página (não existe `formData` aqui), com guarda por request id; em erro ou lista vazia mantém `null` (fallback estático):

```ts
const fetchDynamicModels = async (provider: AIProvider) => {
  if (!DYNAMIC_MODEL_PROVIDERS.includes(provider)) return
  const requestId = ++modelsRequestRef.current
  try {
    const data = await api.get<{ models: string[] }>(`/ai/providers/${provider}/models`)
    if (requestId !== modelsRequestRef.current) return
    const models = data.models ?? []
    if (models.length === 0) {
      setCustomModels(null) // static fallback stays in place
      return
    }
    setCustomModels(models)
  } catch {
    if (requestId !== modelsRequestRef.current) return
    setCustomModels(null) // static fallback stays in place
  }
}
```

- **Carregar o catálogo do provider dedicado ativo na abertura** (e a cada atualização do bot/troca de provider): importar `useEffect` de `react` e registrar, no topo do componente (junto dos demais hooks), `useEffect(() => { if (bot && DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)) void fetchDynamicModels(activeProvider) }, [bot, activeProvider])`. O fetch em segundo plano não altera `selectedModel`; com `selectedModel` nulo, `activeModel` continua sendo `bot.model` (modelo salvo preservado). No `onValueChange` do provider (~linha 657), manter `setSelectedProvider`, `setSelectedModel(null)`, `invalidateCustomModels()` e `setHasChanges(true)`; a troca de provider dispara o efeito (`activeProvider` muda), e `invalidateCustomModels()` incrementa o request id, descartando respostas pendentes do provider anterior. Não duplicar a chamada de fetch dentro do `onValueChange`.
- Options do model select (~linha 686): trocar `providerConfigs[activeProvider]?.models.map(...)` por uma lista computada que usa o catálogo dinâmico quando houver e **inclui o modelo salvo** quando ele não estiver na lista (preserva o ID na reabertura mesmo com catálogo fora do fallback, falha ou lista vazia):

```ts
const fallbackModelOptions = providerConfigs[activeProvider]?.models ?? []
const dynamicModelOptions =
  DYNAMIC_MODEL_PROVIDERS.includes(activeProvider) && customModels?.length
    ? customModels
    : fallbackModelOptions
const modelOptions =
  activeProvider === bot.provider && bot.model && !dynamicModelOptions.includes(bot.model)
    ? [bot.model, ...dynamicModelOptions]
    : dynamicModelOptions
```

- `canSaveModel` (~linhas 314–316), ramo não-custom: aceitar o modelo quando é o do provider persistido (`activeProvider === bot?.provider`, inclusive ao editar o modelo sem trocar de provider) ou quando a consulta dinâmica o lista (ou o fallback estático, quando `customModels === null`):

```ts
    : activeProvider === bot?.provider ||
      (customModels?.length
        ? customModels.includes(activeModel)
        : providerConfigs[activeProvider].models.includes(activeModel))
```

- Model select (~linhas 677–690): trocar `disabled={activeProvider === bot.provider}` por `disabled={activeProvider === bot.provider && !DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)}` — nos três dedicados o modelo pode ser editado sem trocar de provider; os providers legados mantêm o comportamento atual. O restante da página permanece inalterado.

- [ ] **Step 5: Verificação manual (Review Focus 5; repo sem infra de testes de UI)**

1. **Reabrir e salvar modelo fora do fallback:** com o backend configurado (ex.: `OPENCODE_API_KEY`), criar um bot `opencode-go` escolhendo no dropdown um modelo do catálogo que **não** está no fallback estático (`kimi-k3`, vindo de `GET /ai/providers/opencode-go/models`); salvar. Reabrir `/bots/[id]` → o seletor de provider está em Opencode Go, o GET do catálogo é refeito na abertura, o seletor de modelo está **habilitado**, lista o catálogo e exibe o modelo salvo; escolher outro modelo do catálogo e salvar **sem trocar de provider** → 200 e o novo modelo persiste após recarregar. Expected: modelo salvo visível, editável e persistido.
2. **Erro/lista vazia:** reabrir o detalhe com o catálogo falhando (requisição bloqueada no DevTools) ou respondendo `models: []` → o dropdown cai no fallback estático do `providerConfigs`, o modelo salvo continua exibido (incluído nas opções) e o salvar continua habilitado. Expected: formulário utilizável; nenhuma opção some/limpa o modelo salvo.
3. **Troca de provider com resposta pendente:** com a requisição do catálogo pendente (throttling no DevTools), trocar o provider (ex.: `opencode-go` → `openrouter`) antes da resposta chegar → a resposta antiga é descartada pelo request id e o dropdown passa a mostrar as opções/catálogo do novo provider. Expected: nenhuma opção do provider antigo sobrescreve o novo dropdown.

- [ ] **Step 6: Verificar (typecheck)**

Run (raiz do repo): `npx tsc --noEmit -p web/admin`
Expected: exit 0, sem diagnósticos.
Run (raiz do repo): `npm run typecheck --prefix mcp/linktor-mcp-server`
Expected: exit 0 (`tsc --noEmit`).

- [ ] **Step 7: Commit**

```bash
git add web/admin/src/types/index.ts "web/admin/src/app/(dashboard)/bots/page.tsx" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx" mcp/linktor-mcp-server/src/api/types.ts
git commit -m "Task 5: Admin/MCP - providers dedicados, dropdown dinâmico e paridade de contrato"
```

**Critério de pronto:** spec critério 10 — os três aparecem nos dois formulários com dropdown dinâmico + fallback estático; no detalhe o catálogo do provider dedicado ativo é carregado na abertura, o modelo salvo é preservado e editável sem trocar de provider; seleção persiste (payload inalterado); typechecks limpos; verificações manuais do Step 5 sem defeito; sem testes de runtime (spec: fora de escopo).

---

## Fase 2 — Fluxo de conversa e handlers (Tasks 6–8; serializadas em `service/bot.go`)

### Task 6: ConversationID em CompletionRequest + call sites

**Goal:** `service.CompletionRequest` ganha `ConversationID string` (`json:"conversation_id,omitempty"`), preenchido em `processAIMessage` (`conversation.ID`) e `GenerateAIResponseUseCase.Execute` (`input.ConversationID`) (spec §2; critério 2).

**Depends on:** [1] (serialização: ambos tocam `internal/application/service/bot.go`)

**Files:**
- Modify: `internal/application/service/ai_provider.go` (struct `CompletionRequest`, ~linhas 18–26)
- Modify: `internal/application/service/bot.go` (`processAIMessage`, literal de `CompletionRequest` ~linhas 431–438)
- Modify: `internal/application/usecase/generate_ai_response.go` (`completionReq` ~linhas 158–163)
- Test: `internal/application/service/bot_test.go`
- Test: `internal/application/usecase/generate_ai_response_conversation_test.go` (novo)

**Interfaces:**
- Consumes: `entity.Conversation.ID` (UUID da conversa); `GenerateAIResponseInput.ConversationID` (existente).
- Produces: campo `ConversationID string` em `service.CompletionRequest` — Task 10 (adapter Opencode) consome. Providers atuais ignoram (omitempty; nenhum wire change).

- [ ] **Step 1: Testes que falham — service**

Em `bot_test.go`: estender `mockAIProvider` com `lastReq *CompletionRequest` (preenchido em `Complete`). Corrigir o helper `newTestBotService` (bot_test.go:304–310) para não passar `contextService=nil`: construir um `ConversationContextService` real sobre o mock `newMockConversationContextRepository()` (definido em `conversation_context_test.go`, que responde `AppError` NotFound e implementa `Create`/`Update`/`FindByConversation` — o `MockConversationContextRepository` de `bot_test.go` devolve erro comum e não é reconhecido por `errors.IsNotFound`):

```go
func newTestBotService(botRepo *MockBotRepository, channelRepo *testutil.MockChannelRepository, aiFactory *AIProviderFactory) *BotServiceImpl {
	if channelRepo == nil {
		channelRepo = testutil.NewMockChannelRepository()
	}
	contextRepo := newMockConversationContextRepository()
	return NewBotService(botRepo, channelRepo, contextRepo, NewConversationContextService(contextRepo, nil), aiFactory, nil)
}
```

Novo teste com fixture válido (`AddUserMessage` cria e persiste o contexto; `processAIMessage` usa o contexto antes da inferência):

```go
func TestProcessAIMessage_PopulatesConversationID(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)

	if err := svc.contextService.AddUserMessage(ctx, "conv-uuid-1", "hi", "msg-1"); err != nil {
		t.Fatalf("seed context: %v", err)
	}
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	_, err := svc.processAIMessage(ctx,
		&entity.Message{Content: "hi"},
		&entity.Conversation{ID: "conv-uuid-1"},
		bot, &entity.ConversationContext{})
	if err != nil {
		t.Fatalf("processAIMessage: %v", err)
	}
	if mock.lastReq == nil || mock.lastReq.ConversationID != "conv-uuid-1" {
		t.Fatalf("expected ConversationID conv-uuid-1, got %+v", mock.lastReq)
	}
}
```

- [ ] **Step 2: Teste que falha — usecase**

Criar `generate_ai_response_conversation_test.go` (package `usecase_test`, padrão de embed de `generate_ai_response_scope_test.go`) com `TestGenerateAIResponseUseCase_Execute_PopulatesConversationID`. O `Execute` percorre: `channelRepo.FindByID` → `conversationRepo.FindByID` → `aiFactory.GetForBot` → `contextService.BuildMessagesForAI` (`ctxRepo.FindByConversation`) → `fake.Complete` → `contextService.AddAssistantMessage` (`ctxRepo.FindByConversation` + `ctxRepo.Update`) → `aiResponseRepo.Create` → `producer.PublishEvent`. Mocks (embed da interface `repository.*` + override só dos métodos chamados no caminho; não implementar métodos não exercitados):
- `fakeAIProvider`: implementa `service.AIProvider`; `Name() entity.AIProviderOpenAI`, `IsAvailable() true`, `Complete` grava `lastReq` e devolve `&service.CompletionResponse{Content: "ok", Model: req.Model}`; **registrar** em `factory := service.NewAIProviderFactory(); factory.Register(fake)` (sem registro o `GetForBot` falha antes do `Complete`);
- channel fake: `FindByID` → `&entity.Channel{ID: "ch-1", TenantID: "tenant-1"}`;
- conversation fake: `FindByID` → `&entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}`;
- context repo fake: `FindByConversation` → fixture válido `&entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1", ContextWindow: []entity.ContextMessage{}}` (**nunca** `(nil, nil)` — `conversation_context.go:100–107,233–242` faz `convContext.GetContextMessages()` sem nil-check e entraria em pânico) e `Update` → `nil`;
- AI response repo fake: `Create` → `nil`;
- `testutil.NewMockProducer()` (`pkg/testutil`, já implementa `nats.Publisher`).

Construir `uc := usecase.NewGenerateAIResponseUseCase(factory, nil, aiRespFake, service.NewConversationContextService(ctxRepoFake, nil), nil, testutil.NewMockProducer(), channelFake, conversationFake)`. Input **completo** (`generate_ai_response.go:83–118` exige TenantID/ChannelID/ConversationID e provider resolvível): `&usecase.GenerateAIResponseInput{MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", Content: "hi", Bot: bot}` com `bot := &entity.Bot{ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderOpenAI, Model: "gpt-4", Channels: []string{"ch-1"}}` (`input.Bot` preenchido dispensa `botRepo`, que fica `nil`). Executar e assertar `err == nil`, `out.Response == "ok"`, `fake.lastReq != nil && fake.lastReq.ConversationID == "conv-1"`.

- [ ] **Step 3: Rodar e verificar falha**

Run: `go test ./internal/application/service/ -run TestProcessAIMessage_PopulatesConversationID -v; go test ./internal/application/usecase/ -run PopulatesConversationID -v`
Expected: FAIL — `unknown field ConversationID` (campo ainda não existe em `CompletionRequest`).

- [ ] **Step 4: Implementar**

`internal/application/service/ai_provider.go`, ao final de `CompletionRequest`:

```go
	// ConversationID is the stable id of the conversation driving this
	// completion (empty for conversation-less calls: bot test, intent/sentiment
	// analysis). Gateways that route by session (Opencode Go) consume it.
	ConversationID string `json:"conversation_id,omitempty"`
```

`processAIMessage`: adicionar `ConversationID: conversation.ID,` ao literal de `CompletionRequest` (~linha 431).
`GenerateAIResponseUseCase.Execute`: adicionar `ConversationID: input.ConversationID,` ao `completionReq` (~linha 158).
`TestBot` e `IntentService` **não preenchem `ConversationID`** (sem conversa → política do adapter; a Task 7 altera o `TestBot` apenas no tratamento de erro).

- [ ] **Step 5: Rodar e verificar**

Run: `go test ./internal/application/service/ ./internal/application/usecase/`
Expected: PASS — novos testes verdes; suítes existentes verdes sem alteração de asserção.

- [ ] **Step 6: Commit**

```bash
git add internal/application/service/ai_provider.go internal/application/service/bot.go internal/application/service/bot_test.go internal/application/usecase/generate_ai_response.go internal/application/usecase/generate_ai_response_conversation_test.go
git commit -m "Task 6: Service - ConversationID em CompletionRequest e call sites"
```

**Critério de pronto:** spec §2 + critério 2 — conversa preenche `ConversationID` nos dois call sites; sem conversa o campo fica vazio (omitempty); os testes usam contexto real com fixture válido, inputs completos e provider fake registrado, chegando de fato ao `Complete` ambos os call sites.

### Task 7: TestBot — propagar diagnóstico upstream sanitizado

**Goal:** duck-typing de ≈8 linhas no `TestBot`: erro com `SanitizedUpstreamDiagnostic() string` → log + mensagem "AI generation failed: <diagnostic>"; ausente → mensagem genérica atual (spec §5, decisão 12; critério 7). Para os três providers dedicados, a mensagem pública do `TestBot` quando `GetForBot` falha inclui a causa clara (spec §1: `AI provider not found/not available: <provider>`), sem mudar os legados (`AI generation failed`/`failed to get AI provider` atuais). Portado conceitualmente do padrão da branch `fix/custom-provider-headers` — **sem cherry-pick**.

**Depends on:** [6] (serialização: ambos tocam `internal/application/service/bot.go`)

**Files:**
- Modify: `internal/application/service/bot.go` (ramo de erro do `GetForBot` no `TestBot`, ~linhas 690–694; ramo de erro do `Complete`, ~linhas 710–712; imports)
- Test: `internal/application/service/bot_test.go`

**Interfaces:**
- Consumes: nada em compile-time (duck-typing via `interface{ SanitizedUpstreamDiagnostic() string }`); o `*upstreamerr.UpstreamError` da Task 2 satisfaz a interface.
- Produces: `TestBot` devolve `errors.Wrap(err, ErrCodeInternal, "AI generation failed: "+diagnostic)` quando o erro upstream tem diagnóstico; para bot dos três dedicados cujo `GetForBot` falha, devolve `errors.Wrap(err, ErrCodeInternal, "failed to get AI provider: "+err.Error())` (causa visível em `RespondError`); providers atuais mantêm comportamento idêntico (nenhum erro atual implementa a interface e a mensagem legada de `GetForBot` não muda).

- [ ] **Step 1: Testes que falham** (em `bot_test.go`)

Tipo de teste:

```go
type sanitizedDiagnosticError struct{ diagnostic string }

func (e *sanitizedDiagnosticError) Error() string                       { return e.diagnostic }
func (e *sanitizedDiagnosticError) SanitizedUpstreamDiagnostic() string { return e.diagnostic }
```

Estender `mockAIProvider` com `err error` (quando não-nil, `Complete` devolve `nil, m.err`). Quatro testes:
- `TestBotService_TestBot_PropagatesSanitizedDiagnostic`: `mock.err = &sanitizedDiagnosticError{diagnostic: "API error (402): credits exhausted"}` → `TestBot` devolve erro; `var appErr *apperrors.AppError; errors.As(err, &appErr)`; `appErr.Message` contém `"AI generation failed: API error (402): credits exhausted"`.
- `TestBotService_TestBot_GenericErrorUnchanged`: `mock.err = errors.New("raw internal details")` → `appErr.Message == "AI generation failed"` (mensagem genérica, sem o diagnóstico).
- `TestBotService_TestBot_DedicatedProviderUnavailableMessage`: bot `opencode-go` no `botRepo` com `factory` sem o provider registrado → `appErr.Message == "failed to get AI provider: AI provider not found: opencode-go"`; variante com `mockAIProvider{name: entity.AIProviderOpenCodeGo, available: false}` registrado → contém `AI provider not available: opencode-go` (spec §1; `response.go:79–89` devolve `appErr.Message`).
- `TestBotService_TestBot_LegacyProviderUnavailableMessageUnchanged`: bot `openai` + `factory` vazio → `appErr.Message == "failed to get AI provider"` (legado idêntico).

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/application/service/ -run TestBotService_TestBot -v`
Expected: FAIL — `TestBotService_TestBot_PropagatesSanitizedDiagnostic` falha (mensagem genérica hoje) e o teste de provider dedicado ausente falha (causa oculta).

- [ ] **Step 3: Implementar**

Ramo de erro do `GetForBot` no `TestBot` (~linhas 690–694) — trocar o bloco existente por:

```go
	provider, err := s.aiFactory.GetForBot(bot)
	if err != nil {
		// Dedicated providers surface the clear GetForBot cause (spec §1);
		// legacy providers keep the historical public message.
		message := "failed to get AI provider"
		switch bot.Provider {
		case entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
			message += ": " + err.Error()
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, message)
	}
```

Ramo de erro do `Complete` no `TestBot` (~linhas 710–712):

```go
	if err != nil {
		// Dedicated providers (openrouter, opencode-go, opencode-zen) expose a
		// sanitized upstream diagnostic (credential redacted, truncated); generic
		// provider errors keep the generic message so internals stay hidden.
		var upstream interface{ SanitizedUpstreamDiagnostic() string }
		if stderrors.As(err, &upstream) {
			diagnostic := upstream.SanitizedUpstreamDiagnostic()
			logger.Error("AI provider request failed",
				zap.String("bot_id", bot.ID), zap.String("diagnostic", diagnostic))
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed: "+diagnostic)
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed")
	}
```

Imports novos no arquivo: `stderrors "errors"`, `"go.uber.org/zap"`, `"github.com/msgfy/linktor/pkg/logger"`. Nada mais muda (`processAIMessage`/`GenerateAIResponseUseCase` já repassam `err.Error()`, que para os adapters novos já é sanitizado).

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/application/service/`
Expected: PASS — novos testes verdes; suíte inteira verde.

- [ ] **Step 5: Commit**

```bash
git add internal/application/service/bot.go internal/application/service/bot_test.go
git commit -m "Task 7: Service - TestBot propaga diagnóstico upstream e causa de provider dedicado ausente"
```

**Critério de pronto:** spec critério 7 (parte TestBot) + spec §1 (mensagem clara de provider ausente nos três dedicados) + decisão 12 — diagnóstico sanitizado visível no teste de bot e no log; providers atuais com comportamento idêntico.

### Task 8: Handlers — allowlist `POST /ai/complete`

**Goal:** `allowedProviders` += os três novos; fail-closed de catálogo vazio **escopado aos três dedicados** em `modelAllowed` (Ollama mantém o escape hatch de lista vazia — critério 9); guardas existentes (modelo ∈ `Models()`, teto 4096) mantidos (spec §6; critério 8).

**Depends on:** [1]

**Files:**
- Modify: `internal/api/handlers/ai.go` (`allowedProviders` ~linhas 19–23; godoc do campo `Provider` em `CompletionRequest` ~linha 53; `modelAllowed` ~linhas 98–113)
- Test: `internal/api/handlers/ai_test.go`

**Interfaces:**
- Consumes: `entity.AIProviderOpenRouter/OpenCodeGo/OpenCodeZen` (Task 1); `modelAllowed`/`fakeAIProvider`/`doComplete` existentes no `ai_test.go`.
- Produces: allowlist ampliada + fail-closed de `modelAllowed` para os três dedicados com catálogo vazio (comportamento novo; Ollama/legado inalterados).

- [ ] **Step 1: Testes que falham** (em `ai_test.go`, padrão `fakeAIProvider`/`doComplete` existente)

- `TestAllowedProviders_IncludesDedicatedProviders`: `allowedProviders["openrouter"]`, `["opencode-go"]`, `["opencode-zen"]` todos verdadeiros.
- `TestComplete_DedicatedProviders_ModelMatrix`: tabela sobre os **três** dedicados (`openrouter`, `opencode-go`, `opencode-zen`), cada um com os três cenários:
  - modelo válido: `fakeAIProvider{name: p, models: []string{"m-1"}}`; `doComplete` com `{Provider: string(p), Model: "m-1", Messages: [...]}` → 200 e `lastReq.Model == "m-1"`;
  - modelo desconhecido: mesmo catálogo, `Model: "m-desconhecido"` → 400 com `Model not allowed`;
  - catálogo vazio: `fakeAIProvider{name: p, models: []string{}}`, `Model: "m-1"` → 400 com `Model not allowed` (fail-closed para os três; hoje `modelAllowed` devolve `true` com lista vazia — escape hatch legado).
- `TestComplete_OllamaEmptyCatalogStillAllowed` (regressão, critério 9): `fakeAIProvider{name: entity.AIProviderOllama, models: []string{}}`, `doComplete` com `{Provider: "ollama", Model: "llama3", ...}` → 200 e `lastReq.Model == "llama3"` (escape hatch de lista vazia preservado para o provider legado).
- `TestGetModels_RespondsForDedicatedProvider` (pin da seção Testes da spec — `GetModels` **não** muda de código): tabela sobre os três dedicados; registra `fakeAIProvider{name: p, models: []string{"m-1"}}`; contexto gin com a param `provider` (`gin.CreateTestContext` + `c.Params = gin.Params{{Key: "provider", Value: string(p)}}`); `h.GetModels(c)` → 200 e o corpo traz os `models` do fake.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/api/handlers/ -run "AllowedProviders|Complete_|GetModels" -v`
Expected: FAIL — allowlist rejeita os novos (`Provider not allowed: ...`); os cenários de catálogo vazio falham (`modelAllowed` ainda devolve `true` com lista vazia) e os de modelo válido/desconhecido falham na allowlist. `TestComplete_OllamaEmptyCatalogStillAllowed` e `TestGetModels_RespondsForDedicatedProvider` já passam — são pins de comportamento existente (regressão), entram junto com os demais.

- [ ] **Step 3: Implementar**

`allowedProviders` += `string(entity.AIProviderOpenRouter): true,` `string(entity.AIProviderOpenCodeGo): true,` `string(entity.AIProviderOpenCodeZen): true,` (gofmt alinha). Godoc do campo `Provider` em `CompletionRequest`: `// openai, anthropic, ollama, openrouter, opencode-go, opencode-zen`.

`modelAllowed` (~linhas 102–113): quando `len(models) == 0`, devolver `false` **apenas para os três dedicados** — ramo novo antes do `return true` atual:

```go
	// Dedicated providers with a dedicated gateway catalog fail closed: an
	// empty catalog means the fetch failed, and every model must be rejected
	// rather than forwarded unvalidated.
	switch provider.Name() {
	case entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
		return false
	}
```

Manter `return true` para os demais providers: o escape hatch de lista vazia é deliberado para Ollama com modelos dinâmicos (`internal/adapters/ai/ollama/provider.go:61-77`) — **não inverter a semântica globalmente**, pois mudaria comportamento de provider existente e violaria o critério 9 da spec. Atualizar o godoc de `modelAllowed` para documentar o recorte (dedicados: catálogo vazio = fail-closed; legado: skip do check). `maxCompletionTokens` inalterado.

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/api/handlers/`
Expected: PASS — matriz dos três dedicados (válido/desconhecido/catálogo vazio) e regressão Ollama verdes; `TestComplete_CapsMaxTokens`, `TestComplete_RejectsDisallowedProvider`, `TestComplete_RejectsUnknownModel`, `TestComplete_AllowsValidRequest` inalterados.

- [ ] **Step 5: Commit**

```bash
git add internal/api/handlers/ai.go internal/api/handlers/ai_test.go
git commit -m "Task 8: Handlers - allowlist /ai/complete com os três provedores dedicados"
```

**Critério de pronto:** spec critério 8 — `/ai/complete` aceita os três com modelo válido, rejeita fora do catálogo **e com catálogo vazio (fail-closed escopado aos três dedicados)**; `GetModels` responde para os novos (teste de pin, sem mudança de código); Ollama/legado com lista vazia seguem aceitando modelos (regressão inalterada, critério 9).

---

## Fase 3 — Adapters (Tasks 9–10; paralelas entre si)

### Task 9: Adapter `internal/adapters/ai/openrouter`

**Goal:** provider OpenRouter reutilizando `openai.Client`, com headers de atribuição via `ExtraHeaders`, catálogo dinâmico, Complete/Embed/ClassifyIntent/AnalyzeSentiment espelhando o adapter OpenAI e erros embrulhados em erro sanitizado (spec §3; critérios 5, 6, 7).

**Depends on:** [1, 2, 3, 4]

**Files:**
- Create: `internal/adapters/ai/openrouter/provider.go`
- Test: `internal/adapters/ai/openrouter/provider_test.go`

**Interfaces:**
- Consumes: `entity.AIProviderOpenRouter` (Task 1); `upstreamerr.Wrap` (Task 2); `openai.ClientConfig.ExtraHeaders` + leitura best-effort de corpo não-200 (Task 3); `modelcatalog.NewCatalog(modelsURL, userAgent)` (Task 4 — aqui `userAgent` vazio: sem exigência de UA próprio no OpenRouter); `service.CompletionRequest` etc.; `openai.Provider` como espelho de Complete/Embed/ClassifyIntent/AnalyzeSentiment (`internal/adapters/ai/openai/provider.go:84-322`).
- Produces (Task 11 consome):

```go
// ProviderConfig holds configuration for the OpenRouter provider.
// baseURL is an unexported test override; production uses defaultBaseURL.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string        // OPENROUTER_DEFAULT_MODEL; falls back to defaultModelFallback
	SiteURL      string        // → HTTP-Referer (OpenRouter attribution ranking header)
	AppTitle     string        // → X-Title (OpenRouter attribution ranking header)
	Timeout      time.Duration
	baseURL      string        // test-only override (in-package)
}

const defaultBaseURL = "https://openrouter.ai/api/v1"
const defaultModelFallback = "openai/gpt-4o-mini"

func NewProvider(config *ProviderConfig) *Provider // Name() == entity.AIProviderOpenRouter
```

- [ ] **Step 1: Testes que falham** (`provider_test.go`, httptest com `baseURL: srv.URL`; servidor captura headers e corpo; rotas `/chat/completions`, `/embeddings`, `/models`)

- `TestNewProvider_Defaults`: sem `DefaultModel` → `DefaultModel() == "openai/gpt-4o-mini"`; `Name() == entity.AIProviderOpenRouter`; `IsAvailable()` true com key, false sem.
- `TestOpenRouterProvider_AttributionHeadersWhenConfigured`: `SiteURL`/`AppTitle` preenchidos → request de Complete carrega `HTTP-Referer`/`X-Title`.
- `TestOpenRouterProvider_AttributionHeadersAbsentWhenNotSet`: ambos vazios → headers ausentes (e `ExtraHeaders` nil no client).
- `TestOpenRouterProvider_Complete_MapsResponseAndDefaults`: `req` sem model/max_tokens/temperature → corpo enviado tem model=default, `max_tokens: 1024`, `temperature: 0.7`, system prompt como primeira mensagem; resposta mapeada (content/model/usage/finish_reason).
- `TestOpenRouterProvider_Complete_SanitizesUpstreamError`: servidor 402 com corpo `{"error":{"code":402,"message":"credits exhausted for key sk-or-secret"}}` → erro de `Complete` satisfaz `errors.As` para `interface{ SanitizedUpstreamDiagnostic() string }`; diagnóstico contém `API error (402)` e `[redacted]`, não contém `sk-or-secret`.
- `TestOpenRouterProvider_InterruptedBodyKeepsStatusAndRedacts` (subcasos chat e embedding): servidor responde não-200 (402 no chat, 401 no embedding) anunciando `Content-Length` maior que o corpo parcial escrito (conexão encerrada no meio), com a key no trecho parcial → erro satisfaz `errors.As` para o diagnóstico; contém `API error (<status>)`, `[redacted]` e o trecho parcial sanitizado, e **não** contém a key (prova a leitura best-effort da Task 3 + `Wrap` recuperando status/corpo parcial).
- `TestOpenRouterProvider_ModelsFromCatalog`: `/models` devolve `{"data":[{"id":"openai/gpt-4o-mini"},{"id":"deepseek/deepseek-v4.1-flash-1214"}]}` → `Models()` == os dois ids (fetch no registro bem-sucedido).
- `TestOpenRouterProvider_CatalogFailureKeepsProviderUsable`: `/models` → 500 → construção não panic; `Models()` vazio; `IsAvailable()` true.
- `TestOpenRouterProvider_Embed_Delegates`: `/embeddings` 200 → embedding mapeado; 401 com key no corpo → erro sanitizado (`errors.As`).
- `TestOpenRouterProvider_ClassifyIntent_AnalyzeSentiment`: respostas JSON parseadas (intent/confidence; sentiment/score); corpo inválido → fallbacks do adapter OpenAI (unknown/neutral).
- `var _ service.AIProvider = (*Provider)(nil)`.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/openrouter/ -v`
Expected: FAIL — package indefinido.

- [ ] **Step 3: Implementar** `provider.go` (~200 linhas)

- `NewProvider`: base = `config.baseURL` ou `defaultBaseURL`; `extraHeaders := map[string]string{}` com `HTTP-Referer`/`X-Title` só quando os campos vierem preenchidos (passar **nil** quando o mapa ficar vazio); `client := openai.NewClient(&openai.ClientConfig{APIKey, BaseURL, Timeout, ExtraHeaders})`; `catalog := modelcatalog.NewCatalog(base + "/models", "")` + `Refresh(context.Background())` best-effort com `logger.Warn` quando falhar; guardar `apiKey` (para redação no `Wrap`).
- `Name`/`Models` (catalog)/`DefaultModel`/`IsAvailable` (`client.IsConfigured()`).
- `Complete`: espelhar `openai.Provider.Complete` (`provider.go:84-153`) — mensagens, system prompt, defaults (max_tokens 1024, temperature 0.7, model fallback); erro do client → `fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(err, p.apiKey))` (o `Wrap` extrai o status do prefixo `API error (<status>):` e o cliente da Task 3 preserva status + corpo parcial mesmo com leitura interrompida); sem choices → `fmt.Errorf("no choices in OpenRouter response")` (erro plain — cobre mid-generation HTTP 200 da spec).
- `Embed`: espelhar `openai.Provider.Embed` delegando `req.Model` **sem default** (decisão 11); erros → `upstreamerr.Wrap`.
- `ClassifyIntent`/`AnalyzeSentiment`: espelhar `openai.Provider` (`provider.go:184-322`) — mesmos prompts, `response_format: json_object`, max_tokens 256/128, temperature 0.3, fallbacks de parsing; erros → `upstreamerr.Wrap`. (Duplicação aceita — decisão 11 da spec.)

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/openrouter/ -v`
Expected: PASS — todos os testes acima.

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/openrouter/
git commit -m "Task 9: Adapters - provedor OpenRouter com atribuição, catálogo e diagnóstico sanitizado"
```

**Critério de pronto:** critérios 5, 6, 7 da spec (recortes OpenRouter) — attribution headers presentes/ausentes conforme env; catálogo via httptest; erro upstream sanitizado (status + corpo, inclusive parcial/interrompido, + redação).

### Task 10: Adapter `internal/adapters/ai/opencode` (Go + Zen)

**Goal:** client dedicado (~180 linhas) com sessão por request (`x-opencode-session`), UA `linktor/1.0` (chat e GET público do catálogo), timeout de chat configurável com default 60s, envelope de erro próprio com tipo retido e erro tipado sanitizado (leitura best-effort); dois providers (`opencode-go` sessão obrigatória/sintética, `opencode-zen` sessão opcional); `Embed` = erro explícito; catálogo dinâmico (spec §4; critérios 2, 3, 4, 6, 7).

**Depends on:** [1, 2, 4, 6]

**Files:**
- Create: `internal/adapters/ai/opencode/client.go`
- Create: `internal/adapters/ai/opencode/provider.go`
- Test: `internal/adapters/ai/opencode/client_test.go`
- Test: `internal/adapters/ai/opencode/provider_test.go`

**Interfaces:**
- Consumes: `entity.AIProviderOpenCodeGo/OpenCodeZen` (Task 1); `upstreamerr.New` (Task 2); `modelcatalog.NewCatalog(modelsURL, userAgent)` (Task 4 — aqui `userAgent = userAgent`); `service.CompletionRequest.ConversationID` (Task 6); `github.com/google/uuid` (go.mod); `openai.Provider` como espelho de Complete/ClassifyIntent/AnalyzeSentiment.
- Produces (Task 11 consome):

```go
const (
	goBaseURL  = "https://opencode.ai/zen/go/v1"
	zenBaseURL = "https://opencode.ai/zen/v1"
	userAgent  = "linktor/1.0"

	defaultTimeout = 60 * time.Second

	goDefaultModel  = "deepseek-v4.1-flash"      // overridden by OPENCODE_GO_DEFAULT_MODEL
	zenDefaultModel = "deepseek-v4.1-flash-free" // overridden by OPENCODE_ZEN_DEFAULT_MODEL
)

// ProviderConfig holds configuration for an Opencode provider.
// Timeout is the chat request timeout; 0 uses defaultTimeout (60s).
// baseURL is an unexported test override; production uses the variant constant.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string
	Timeout      time.Duration // chat timeout; 0 → 60s default
	baseURL      string        // test-only override (in-package)
}

// NewGoProvider builds the Opencode Go provider. The gateway requires
// x-opencode-session on every chat completion: without a conversation, each
// call is its own session at the gateway (a random UUID per request).
func NewGoProvider(config *ProviderConfig) *Provider

// NewZenProvider builds the Opencode Zen provider. The session header is
// optional: sent when a conversation exists (cache affinity), omitted otherwise.
func NewZenProvider(config *ProviderConfig) *Provider
```

`client.go` (não exportado): `client` com `httpClient` (timeout de `config.Timeout`; `0` → `defaultTimeout` 60s), `baseURL`, `apiKey`; tipos mínimos do subconjunto OpenAI-compatible usado (`chatMessage`, `chatRequest` com `response_format`, `chatResponse`/`chatChoice`/`chatUsage`); `newClient(baseURL, apiKey string, timeout time.Duration) *client` (aplica `defaultTimeout` quando `timeout == 0`); `(*client).chat(ctx, req *chatRequest, sessionID string) (*chatResponse, error)` — `POST {base}/chat/completions`, headers `Content-Type`, `Authorization: Bearer <key>`, `User-Agent: linktor/1.0` e `x-opencode-session: <sessionID>` **somente quando não vazio**. Resposta: `respBody, readErr := io.ReadAll(resp.Body)` (leitura best-effort); com status != 200, parse do envelope `{"type":"error","error":{"type":"<Tipo>","message":"..."}}` sobre os bytes lidos: corpo do diagnóstico = `"<Tipo>: <mensagem>"` quando `error.type` não vazio (retém `MissingSessionID`, `EntitlementError`), só `error.message` quando o tipo vem vazio, senão o corpo bruto (parcial quando a leitura foi interrompida) → `upstreamerr.New(status, body, apiKey)` **sempre** (inclusive com `readErr != nil`); no 200, `readErr != nil` → `fmt.Errorf("read response: %w", readErr)` (legado), senão parse JSON. Sem rate limiter. **Sem** `GET /models` no client (decisão 6 — o catálogo é do `modelcatalog`).

`provider.go`: `Provider` com `client`, `providerType`, `requireSession`, `defaultModel`, `catalog`, `apiKey`; política de sessão:

```go
// sessionFor resolves the x-opencode-session value: the conversation id when
// present; for Go, a random UUID per request when there is no conversation
// (each call is its own session at the gateway); for Zen, empty (omit).
func (p *Provider) sessionFor(conversationID string) string
```

`Complete` espelha `openai.Provider.Complete` (defaults 1024/0.7, system prompt, mapeamento de resposta) e passa `p.sessionFor(req.ConversationID)`; erros → `fmt.Errorf("%s completion failed: %w", p.providerType, err)` (o `*upstreamerr.UpstreamError` já vem do client). `ClassifyIntent`/`AnalyzeSentiment` espelham o adapter OpenAI (mesmos prompts/JSON/fallbacks) passando `p.sessionFor("")`. `Embed` → `fmt.Errorf("%s: embeddings are not supported", p.providerType)`. `Models()`/`DefaultModel()`/`Name()`/`IsAvailable()` como nos adapters existentes; construção: `newClient(base, config.APIKey, config.Timeout)`, `catalog := modelcatalog.NewCatalog(base+"/models", userAgent)` (GET público com `User-Agent: linktor/1.0` e **sem** credenciais) + `Refresh` best-effort do catálogo + warn.

- [ ] **Step 1: Testes que falham — client** (`client_test.go`, httptest)

- `TestClient_Chat_SendsAuthUAAndSession`: headers `Authorization: Bearer sk-oc-test`, `User-Agent: linktor/1.0`; com `sessionID: "conv-1"` → `x-opencode-session: conv-1`; com `""` → header ausente.
- `TestClient_Chat_ParsesErrorEnvelope`: tabela 403 `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}` e 400 `{"type":"error","error":{"type":"MissingSessionID","message":"Request is missing x-opencode-session and cannot be routed efficiently."}}` → erro satisfaz `errors.As` para `interface{ SanitizedUpstreamDiagnostic() string }`; diagnóstico contém `API error (403)`/`API error (400)`, o **tipo** (`EntitlementError`/`MissingSessionID`) e a mensagem do envelope.
- `TestClient_Chat_RedactsKeyInErrorBody`: corpo/mensagem do envelope com a key → diagnóstico contém `[redacted]`, não contém a key.
- `TestClient_Chat_FallsBackToRawBody`: 500 com corpo não-JSON → diagnóstico contém o corpo bruto (truncado).
- `TestClient_Chat_InterruptedBodyKeepsStatusAndRedacts`: servidor responde 403 anunciando `Content-Length` maior que o corpo parcial escrito (conexão encerrada no meio), com a key no trecho parcial → diagnóstico contém `API error (403)`, `[redacted]` e o trecho parcial, e não contém a key (leitura best-effort).
- `TestClient_TimeoutDefaultAndConfigurable`: `newClient(srv.URL, "sk", 0).httpClient.Timeout == 60*time.Second`; `newClient(srv.URL, "sk", 20*time.Millisecond)` contra httptest cujo handler de `/chat/completions` dorme (ex.: 100ms) → `chat` devolve erro de timeout.

- [ ] **Step 2: Testes que falham — provider** (`provider_test.go`, httptest via `baseURL`)

- `TestVariantBaseURLs`: `goBaseURL == "https://opencode.ai/zen/go/v1"` e `zenBaseURL == "https://opencode.ai/zen/v1"` (pinam os valores da spec).
- `TestGoProvider_SessionPolicy`: `ConversationID: "conv-1"` em duas chamadas → header `conv-1` nas duas; `ConversationID: ""` → header presente e parseável por `uuid.Parse`, **diferente** entre duas chamadas (UUID por request).
- `TestZenProvider_SessionPolicy`: `""` → header ausente (200 sem regressão, cenário da issue #8); `"conv-1"` → header presente.
- `TestGoProvider_ClassifyIntent_SentimentSessionPolicy`: classify/sentiment sem conversa → Go envia header sintético; Zen omite (captura de headers nas rotas).
- `TestOpencodeProvider_Complete_MapsResponseAndDefaults`: defaults/mapeamento como no OpenAI.
- `TestOpencodeProvider_ClassifyIntent_AnalyzeSentiment`: JSON parseado + fallbacks (espelho OpenAI).
- `TestOpencodeProvider_Embed_NotSupported`: erro contém `embeddings are not supported` (cada variante).
- `TestOpencodeProvider_ModelsFromCatalog` + `TestOpencodeProvider_CatalogFailureKeepsProviderUsable` (mesma mecânica da Task 9).
- `TestProvider_CatalogFetchSendsUAWithoutAuth` (Go e Zen): o GET `/models` disparado na construção chega com `User-Agent: linktor/1.0` e **sem** header `Authorization` (catálogo público, nenhuma credencial enviada).
- `TestProvider_ChatTimeoutConfigurable`: `ProviderConfig{APIKey: "sk", baseURL: srv.URL, Timeout: 20 * time.Millisecond}` contra servidor `/chat/completions` lento → `Complete` devolve erro de timeout.
- `var _ service.AIProvider = (*Provider)(nil)` (mesmo tipo para as duas variantes) + teste de `Name()`: Go → `entity.AIProviderOpenCodeGo`, Zen → `entity.AIProviderOpenCodeZen`.

- [ ] **Step 3: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: FAIL — package indefinido.

- [ ] **Step 4: Implementar** `client.go` (~180 linhas) + `provider.go` (~200 linhas) conforme as interfaces acima. Construtores: `NewGoProvider`/`NewZenProvider` chamam implementação interna compartilhada (`newProvider(config, providerType, requireSession, variantBaseURL, variantDefaultModel)`), que usa `config.Timeout` no client e passa `userAgent` ao `modelcatalog`; godocs de sessão conforme os blocos acima (exigência da spec: sessão sintética do Go documentada no godoc).

- [ ] **Step 5: Rodar e verificar**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: PASS — todos os testes acima.

- [ ] **Step 6: Commit**

```bash
git add internal/adapters/ai/opencode/
git commit -m "Task 10: Adapters - provedores Opencode Go/Zen com sessão, UA, timeout configurável e envelope de erro"
```

**Critério de pronto:** critérios 2, 3, 4, 6, 7 da spec (recortes Opencode) — sessão estável por conversa; sintética por request no Go sem conversa; Zen omite/envia conforme; UA próprio no chat e no catálogo público (sem credenciais); timeout configurável com default 60s; envelope com tipo retido + leitura best-effort + sanitização; catálogo dinâmico; Embed explícito.

---

## Fase 4 — Registro e env (Task 11)

### Task 11: Registro em `cmd/server/main.go` + `.env.example`

**Goal:** registro condicional à key — `OPENROUTER_API_KEY` → openrouter; `OPENCODE_API_KEY` → os dois providers Opencode; defaults por env; warn quando ausente (padrão OpenAI) (spec §6; critério 1).

**Depends on:** [9, 10]

**Files:**
- Modify: `cmd/server/main.go` (nova função `registerDedicatedAIProviders` ao lado de `buildCustomAIProvider` ~linha 2336; chamada no `main()` após o registro do Ollama ~linha 289; imports dos adapters)
- Create: `cmd/server/dedicated_providers_test.go`
- Modify: `.env.example` (fim do bloco "Provedores de IA", após `#LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS=false` linha 161 — não dividir o bloco: as linhas 158–161 ainda pertencem a ele)

**Interfaces:**
- Consumes: `openrouter.NewProvider`, `opencode.NewGoProvider`, `opencode.NewZenProvider` (Tasks 9, 10); `service.AIProviderFactory`.
- Produces: `registerDedicatedAIProviders(aiFactory *service.AIProviderFactory)` (usada só pelo `main()`); envs documentadas.

- [ ] **Step 1: Teste que falha** (`dedicated_providers_test.go`)

- `TestRegisterDedicatedAIProviders_RegistersWhenKeysSet`: `t.Setenv` de `OPENROUTER_API_KEY=sk-or-test`, `OPENROUTER_DEFAULT_MODEL=or-model`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`, `OPENCODE_API_KEY=sk-oc-test`, `OPENCODE_GO_DEFAULT_MODEL=go-model`, `OPENCODE_ZEN_DEFAULT_MODEL=zen-model` → `registerDedicatedAIProviders(factory)` → `factory.Get` resolve os três tipos; `factory.GetForBot(&entity.Bot{Provider: p})` resolve o mesmo provider para cada um dos três (`openrouter`, `opencode-go`, `opencode-zen`); `DefaultModel()` casa com as envs.
- `TestRegisterDedicatedAIProviders_SkipsWithoutKeys`: todas as envs `t.Setenv(name, "")` → `factory.Get` e `factory.GetForBot(&entity.Bot{Provider: p})` retornam erro contendo `AI provider not found: <provider>` para os três (critério 1: `GetForBot` com erro claro quando não registrada).

Nota aceita (decisão 5): a construção dos providers executa um GET real do catálogo contra endpoint público (sem credencial); as asserções não dependem do resultado. Latência pior-caso do teste ~15s (3 providers × timeout de 5s do `modelcatalog`) se o endpoint black-holar.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./cmd/server/ -run TestRegisterDedicatedAIProviders -v`
Expected: FAIL — `undefined: registerDedicatedAIProviders`.

- [ ] **Step 3: Implementar**

Helper no `cmd/server/main.go`:

```go
// registerDedicatedAIProviders registers the OpenRouter and Opencode Go/Zen
// providers from env. OPENCODE_API_KEY registers both Opencode variants (the
// same key serves Go and Zen). Missing keys only warn (OpenAI pattern).
func registerDedicatedAIProviders(aiFactory *service.AIProviderFactory) {
	if key := os.Getenv("OPENROUTER_API_KEY"); key != "" {
		aiFactory.Register(openrouter.NewProvider(&openrouter.ProviderConfig{
			APIKey:       key,
			DefaultModel: os.Getenv("OPENROUTER_DEFAULT_MODEL"),
			SiteURL:      os.Getenv("OPENROUTER_SITE_URL"),
			AppTitle:     os.Getenv("OPENROUTER_APP_TITLE"),
		}))
		logger.Info("OpenRouter provider registered")
	} else {
		logger.Warn("OpenRouter API key not configured - provider unavailable")
	}
	if key := os.Getenv("OPENCODE_API_KEY"); key != "" {
		aiFactory.Register(opencode.NewGoProvider(&opencode.ProviderConfig{
			APIKey:       key,
			DefaultModel: os.Getenv("OPENCODE_GO_DEFAULT_MODEL"),
		}))
		aiFactory.Register(opencode.NewZenProvider(&opencode.ProviderConfig{
			APIKey:       key,
			DefaultModel: os.Getenv("OPENCODE_ZEN_DEFAULT_MODEL"),
		}))
		logger.Info("Opencode Go and Zen providers registered")
	} else {
		logger.Warn("OpenCode API key not configured - Opencode providers unavailable")
	}
}
```

Chamada no `main()` após o bloco do Ollama (~linha 289):

```go
	// Register dedicated global-credential providers (openrouter, opencode-go,
	// opencode-zen) when their API keys are configured.
	registerDedicatedAIProviders(aiFactory)
```

`.env.example` (comentário em português, estilo do bloco existente; a nota final documenta o repasse no Compose de produção — `producao.md:275–290`):

```
# Provedores dedicados (globais por env). OPENCODE_API_KEY: a mesma chave vale
# para os dois provedores Opencode (Go e Zen).
# No Compose de produção, além do .env, acrescente estas variáveis ao bloco
# `environment` do backend em deploy/docker-compose.prod.yml (ver
# web/docs/docs/implantar/producao.md).
OPENROUTER_API_KEY=
#OPENROUTER_DEFAULT_MODEL=openai/gpt-4o-mini
#OPENROUTER_SITE_URL=
#OPENROUTER_APP_TITLE=
OPENCODE_API_KEY=
#OPENCODE_GO_DEFAULT_MODEL=deepseek-v4.1-flash
#OPENCODE_ZEN_DEFAULT_MODEL=deepseek-v4.1-flash-free
```

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./cmd/server/ -run TestRegisterDedicatedAIProviders -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/server/main.go cmd/server/dedicated_providers_test.go .env.example
git commit -m "Task 11: Server - registro dos provedores dedicados por env e .env.example"
```

**Critério de pronto:** spec critério 1 — factory resolve por tipo quando a key existe; sem key, `GetForBot`/`Get` devolvem erro claro (`AI provider not found`/`not available` — comportamento existente, coberto por teste via `GetForBot`); `.env.example` documenta as vars e o repasse no Compose de produção.

---

## Fase 5 — Docs (Task 12)

### Task 12: Docs — lista de providers, guia de produção e regeneração do swagger

**Goal:** `web/docs/docs/api/bots-e-ia.md` lista os providers aceitos incluindo os três novos; `web/docs/docs/implantar/producao.md` cita as novas envs na tabela de variáveis não repassadas pelo Compose; regenerar os artefatos Swagger (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`), pois a Task 1 alterou os comentários de `entity.Bot.Provider` e `handlers.CreateBotRequest.Provider`, que já aparecem nos schemas (spec §6).

**Depends on:** [8, 11]

**Files:**
- Modify: `web/docs/docs/api/bots-e-ia.md` (linha ~98: tabela de campos do create; linha ~691: restrição de provider do `/ai/complete`)
- Modify: `web/docs/docs/implantar/producao.md` (linha ~284: linha "Bots com IA" da tabela "Variáveis que o Compose de produção não repassa")
- Modify: `docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml` (regenerados pelo `swag`)

**Interfaces:**
- Consumes: conjunto final de providers aceitos (`openai`, `anthropic`, `ollama`, `custom`, `openrouter`, `opencode-go`, `opencode-zen` — a doc hoje omite `custom`; decisão 9: adicionar só os três e reportar o gap); comentários de provider atualizados nas Tasks 1 e 8.
- Produces: docs atualizadas + artefatos Swagger em sincronia com os schemas Go.

- [ ] **Step 1: Atualizar a lista de providers**

Linha ~98: `| provider | sim | openai, anthropic, ollama |` → `| provider | sim | openai, anthropic, ollama, openrouter, opencode-go ou opencode-zen |`.
Linha ~691: "`provider` precisa ser `openai`, `anthropic` ou `ollama` e estar disponível" → incluir os três novos na enumeração.
Não mexer no resto da página (exemplos, `GET /ai/providers`, limites).

- [ ] **Step 2: Atualizar o guia de produção (repasse no Compose)**

Em `web/docs/docs/implantar/producao.md` (~linha 284), na tabela "Variáveis que o Compose de produção não repassa", atualizar a linha "Bots com IA" para incluir os novos provedores:

```markdown
| Bots com IA | `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OLLAMA_BASE_URL`, `OPENROUTER_API_KEY` ou `OPENCODE_API_KEY` |
```

Não alterar o restante da página (a instrução de aplicar com `docker compose` já está logo abaixo, ~linha 290).

- [ ] **Step 3: Regenerar o Swagger e verificar o diff dos schemas**

A ausência de `@Router` em `internal/api/handlers/ai.go` **não** dispensa a regeneração: a Task 1 alterou o comentário de `entity.Bot.Provider` (schema publicado e referenciado pelo `POST /bots`, junto com `handlers.CreateBotRequest`) e o de `handlers.CreateBotRequest.Provider`.

Run (raiz do repo): `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]'`
(comando documentado em `VERIFICACAO_FINAL.md:91`; overrides de tipo em `.swaggo`: `json.RawMessage`, `time.Duration`)
Expected: `docs/docs.go`, `docs/swagger.json` e `docs/swagger.yaml` atualizados. Conferir no diff:
- `entity.Bot.provider.description` e `handlers.CreateBotRequest.provider.description` = `openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`;
- `entity.AIProviderType.enum` / `x-enum-varnames` incluem `openrouter`, `opencode-go`, `opencode-zen` (e `custom`, cuja ausência no artefato era staleness pré-existente corrigida pela regeneração);
- nenhuma outra definição, operação ou path mudou.

Run: `git diff --stat docs/`
Expected: apenas `docs/docs.go`, `docs/swagger.json` e `docs/swagger.yaml` com mudanças.

- [ ] **Step 4: Commit**

```bash
git add web/docs/docs/api/bots-e-ia.md web/docs/docs/implantar/producao.md docs/docs.go docs/swagger.json docs/swagger.yaml
git commit -m "Task 12: Docs - lista de providers, repasse no Compose e regeneração do Swagger"
```

**Critério de pronto:** spec §6 (docs) — lista atualizada; guia de produção cita as novas envs no repasse do Compose; artefatos Swagger regenerados com o comando documentado e diff limitado aos schemas afetados (`entity.Bot`, `CreateBotRequest`, `AIProviderType`).

---

## Fase 6 — Verificação global (Task 13)

### Task 13: Verificação global da branch

**Goal:** confirmar os critérios de aceite globais (9, 11) e a integridade de toda a branch antes do PR.

**Depends on:** [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]

**Files:** nenhum (somente verificação; correções voltam ao arquivo da task dona com commit `Task N: ...`).

- [ ] **Step 1: Build e testes Go (pacotes afetados)**

Run: `go build ./...`
Expected: PASS.

Run: `go test ./internal/domain/entity/ ./internal/application/service/ ./internal/application/usecase/ ./internal/adapters/ai/... ./internal/api/handlers/ ./cmd/server/`
Expected: PASS — os pacotes tocados pela branch (a própria spec "Verificação" lista só estes). Testes de regressão do `openai` passam **sem alteração de asserção** (critério 9).

**Baseline conhecida fora de escopo:** a base limpa já tem 4 falhas pré-existentes em `webchat`, `whatsapp`, `whatsapp_official` e `storage` (confirmadas pelo revisor). O executor **não** conserta pacote alheio; `go test ./...` completo não é critério de pronto.

- [ ] **Step 2: Lint**

Run: `golangci-lint run`
Expected: limpo (critério 11; config `.golangci.yml`).

- [ ] **Step 3: Typecheck frontend/MCP**

Run: `npx tsc --noEmit -p web/admin`
Expected: exit 0.
Run: `npm run typecheck --prefix mcp/linktor-mcp-server`
Expected: exit 0.

- [ ] **Step 4: Sanity greps (critérios 1, 8, 9)**

Run (raiz do repo):
```powershell
Select-String -Path internal/api/handlers/ai.go -Pattern "AIProviderOpenRouter|AIProviderOpenCodeGo|AIProviderOpenCodeZen"
Select-String -Path .env.example -Pattern "OPENROUTER_API_KEY|OPENCODE_API_KEY"
Select-String -Path internal/application/service/bot.go -Pattern "AIProviderOpenRouter"
Select-String -Path docs/swagger.json -Pattern "opencode-go"
```
Expected: allowlist, `.env.example`, `validateProvider` e o schema Swagger citam os três providers.

- [ ] **Step 5: Diff cirúrgico (critério 9)**

Run: `git diff main...HEAD --stat -- internal/adapters/ai/openai/ internal/adapters/ai/anthropic/ internal/adapters/ai/ollama/`
Expected: apenas `internal/adapters/ai/openai/client.go` (+`client_test.go`) modificado; anthropic/ollama intocados. Nenhum outro arquivo de comportamento existente fora do previsto em `File Structure`.

- [ ] **Sem commit** — correções eventuais pertencem à task dona do arquivo.

**Critério de pronto:** critérios 9 e 11 da spec; branch pronta para revisão (`revisor-senior` no PR).

---

## Observações para o revisor

> **Revisão r2/r3 de 2026-12-17 (revisor-senior): REJEITADO → corrigido (8 bloqueios).**
> B1: retry guard do `modelcatalog` agora reserva a tentativa sob mutex, faz o GET fora do lock e inclui `TestCatalog_Models_ConcurrentRetrySingleFetch` provando um único retry sob concorrência (Task 4).
> B2: leitura best-effort com preservação de status/corpo parcial em respostas não-200 no `openai.Client` (Task 3, alinhada à spec §5/critério 7 — decisão 12), `upstreamerr.Wrap` recupera o status do prefixo `API error (<status>):` (Task 2), envelope Opencode retém `error.type` (`MissingSessionID`/`EntitlementError`) e lê o corpo best-effort (Task 10); testes de corpo interrompido e redação nas Tasks 2/3/9/10 (cliente legado preservado no caminho 200 e `postCustom`).
> B3: detalhe do bot carrega o catálogo do provider dedicado ativo na abertura (`useEffect`), preserva o modelo salvo (inclusive fora do fallback/catálogo), habilita a edição do modelo sem trocar de provider e inclui roteiro de verificação manual (Task 5).
> B4: Task 6 usa `ConversationContextService` real sobre `mockConversationContextRepository` (fixture válido), inputs completos (`TenantID`/`ChannelID`/`ConversationID`), fake registrado e fakes que respondem aos métodos exercitados no caminho do `Execute` — os testes chegam ao `Complete`.
> B5: `modelcatalog.NewCatalog(modelsURL, userAgent)` envia UA apenas quando configurado (Opencode passa `linktor/1.0`, sem credenciais; OpenRouter passa vazio); `opencode.ProviderConfig.Timeout` configurável com default de 60s para chat; ambos verificados com httptest (Tasks 4/10).
> B6: nomes fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`) ficam reservados mesmo quando omitidos (ex.: sem `OrgID`); teste nil compara com baseline equivalente (`nil` vs `{}`) e não com o `r.Header` inteiro (Task 3).
> B7: matriz dos três dedicados (modelo válido/desconhecido/catálogo vazio) + regressão Ollama com catálogo vazio (Task 8); `GetForBot` com e sem chave (Task 11); `TestBot` expõe a causa do `GetForBot` para os três dedicados e mantém a mensagem dos legados (Task 7).
> B8: Task 12 atualiza a lista de providers e o guia de produção, regenera `docs/docs.go`/`swagger.json`/`swagger.yaml` com o comando de `VERIFICACAO_FINAL.md:91` e verifica descrições/enum (`entity.Bot`, `CreateBotRequest`, `AIProviderType`); comentário de `CreateBotRequest.Provider` incluído na Task 1.
> Compose (sugestão aceita): nota no `.env.example` (Task 11) e linha "Bots com IA" da tabela de `producao.md` atualizada na Task 12.

> **Revisão de 2026-12-17 (revisor-senior): REJEITADO → corrigido.** B1 resolvido: fail-closed de catálogo vazio agora é implementado em `modelAllowed`, **escopado aos três providers dedicados** (Ollama/legado mantêm o escape hatch de lista vazia — critério 9); a premissa "guardas existentes cobrem fail-closed" era falsa (`ai.go:104-106` devolve `true` com lista vazia). M1: teste de pin `GetModels` adicionado à Task 8. M2: `go test` da Task 13 escopado aos pacotes afetados + baseline das 4 falhas pré-existentes registrada. M3: inserção no `.env.example` após a linha 161 (fim do bloco). M4: redação do estado `customModels` corrigida na Task 5.

1. **Defaults internos do Opencode** (decisão 3): `deepseek-v4.1-flash` (Go) e `deepseek-v4.1-flash-free` (Zen) não vêm da spec — escolhidos da pesquisa de catálogo dela; envs sobrepõem. → **Validados pelo revisor; manter.**
2. **Teste de registro em `cmd/server`** executa GET real contra endpoint público de catálogo (decisão 5; nenhuma credencial enviada, asserções independentes do resultado; latência pior-caso ~15s documentada). → **Aceito pelo revisor**; a alternativa sem rede (extrair só o mapeamento env→config como função pura) fica documentada como opção.
3. **Gaps pré-existentes não corrigidos** (fora do escopo da spec, S3): `custom` ausente da union MCP e das listas de docs; `custom` também não está em `allowedProviders` hoje. → **Confirmado: ficam de fora.**
4. **Spec §4 cita `GET {base}/models` na descrição do client Opencode**, mas também manda `Models()` via helper de catálogo — o plano implementa o fetch só no `modelcatalog` compartilhado (decisão 6; evita código morto). → **Confirmado pelo revisor.**
5. **Leitura best-effort no `openai.Client` além de `ExtraHeaders`** (decisão 12): a spec §3 limita a alteração do cliente OpenAI a `ExtraHeaders`, mas §5/critério 7 exigem status + corpo truncado (leitura best-effort) e o OpenRouter reutiliza o cliente. A extensão fica restrita ao caminho não-200 com leitura interrompida (caminho 200, `postCustom` e requests inalterados — critério 9). → **Sinalizado ao revisor**; a spec é read-only, então se o revisor exigir que a decisão 3 da spec registre essa extensão, será necessário atualizá-la antes da execução.
