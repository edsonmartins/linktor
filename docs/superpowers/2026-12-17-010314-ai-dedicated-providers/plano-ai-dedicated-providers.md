# AI Dedicated Providers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Adicionar três provedores de IA dedicados — `openrouter`, `opencode-go` e `opencode-zen` — com credenciais globais via env, catálogo dinâmico de modelos, sessão por conversa no Opencode Go e diagnósticos upstream sanitizados.

**Architecture:** Novos valores em `entity.AIProviderType` aceitos por `validateProvider`; `service.CompletionRequest` ganha `ConversationID` (preenchido nos call sites com conversa); `openai.ClientConfig` ganha `ExtraHeaders` (nil = no-op byte a byte, fixos vencem colisão) para os headers de atribuição do OpenRouter, que **reutiliza `openai.Client`**; o Opencode tem **client dedicado** em `internal/adapters/ai/opencode` (sessão `x-opencode-session` por request, UA `linktor/1.0`, envelope de erro próprio); um helper compartilhado `internal/adapters/ai/modelcatalog` faz o `GET /models` (cache + retry guard de 1 min) e um package folha `internal/adapters/ai/upstreamerr` constrói erros tipados com `SanitizedUpstreamDiagnostic() string`, propagados no `TestBot` via duck-typing (≈8 linhas, portado conceitualmente da branch `fix/custom-provider-headers` — **sem cherry-pick**). Registro condicional à key em `cmd/server/main.go`, allowlist em `internal/api/handlers/ai.go`, admin/MCP e docs alinhados.

**Tech Stack:** Go 1.26 + Gin + zap (`pkg/logger`) + `github.com/google/uuid` (backend); Next.js + TypeScript (`web/admin`); TypeScript (`mcp/linktor-mcp-server`); `github.com/stretchr/testify` nos testes.

**Spec:** `docs/superpowers/2026-12-17-010314-ai-dedicated-providers/spec-ai-dedicated-providers.md` (issue #8)

## Global Constraints

- Valores exatos dos novos providers: `openrouter`, `opencode-go`, `opencode-zen` (hífens seguem os nomes de produto/URL do gateway).
- Credenciais **globais via env** (sem `BotConfig` novo): `OPENROUTER_API_KEY` (+ `OPENROUTER_DEFAULT_MODEL`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`); `OPENCODE_API_KEY` registra os **dois** providers Opencode (mesma chave; `OPENCODE_GO_DEFAULT_MODEL`, `OPENCODE_ZEN_DEFAULT_MODEL`). Key ausente → warn no log, provider não registrado (padrão OpenAI).
- Base URLs: OpenRouter `https://openrouter.ai/api/v1`; Opencode Go `https://opencode.ai/zen/go/v1`; Opencode Zen `https://opencode.ai/zen/v1`. Overrides de base URL existem **apenas** como campo não exportado para testes in-package.
- Atribuição OpenRouter: `HTTP-Referer` ← `OPENROUTER_SITE_URL`; `X-Title` ← `OPENROUTER_APP_TITLE`; enviados somente quando configurados.
- `x-opencode-session` obrigatório em todo chat completion do Go: = `ConversationID` quando há conversa; senão UUID aleatório por request (godoc documenta: "sem conversa, cada chamada é sua própria sessão no gateway"). Zen: omite sem conversa, envia com conversa (cache affinity). Decisions/embeddings não precisam do header.
- User-Agent `linktor/1.0` em toda request do adapter Opencode (default `Go-http-client/1.1` é desencorajado pela doc do Go). Sem rate limiter client-side no Opencode (limites do gateway viram erro upstream).
- Envelope de erro Opencode: `{"type":"error","error":{"type":"<Tipo>","message":"..."}}` (fallback: corpo bruto). Casos documentados: 400 `MissingSessionID`, 401, 403 `EntitlementError`, limites de uso.
- Diagnóstico sanitizado: status HTTP + corpo truncado a ~512 runas (leitura best-effort) + ocorrências da API key substituídas por `[redacted]`; exposto via `SanitizedUpstreamDiagnostic() string`; visível no `TestBot` e no log.
- Catálogo: `GET {base}/models` público (sem auth); parse `{"data":[{"id":...}]}`, ids não vazios; fetch no registro (startup, timeout 5s, warn no log se falhar) + retry preguiçoso em `Models()` com guard de 1 min; cache **só de sucesso**; falha → lista vazia, `/ai/complete` rejeita modelos (fail-closed), dropdown do admin usa fallback estático. Bots continuam aceitando qualquer string de modelo (validação só por tamanho).
- `ExtraHeaders` nil = no-op **byte a byte** para os providers atuais; fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`) vencem colisão. Providers atuais (openai, anthropic, ollama, custom) inchangados; testes de regressão existentes passam **sem alteração de asserção**.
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

1. **Gateway fora do ar no startup** (os três): registro não pode falhar nem travar; `Models()` vazio; retry preguiçoso recupera sem restart. → pinado em `TestCatalog_Refresh_ErrorOnNonOK`, `TestCatalog_Models_LazyRetryGuard` (Task 4) e nos testes de construção com catálogo quebrado das Tasks 9/10.
2. **Chamada sem conversa no Opencode Go** (`TestBot`, ClassifyIntent/AnalyzeSentiment): header `x-opencode-session` sempre presente com UUID **aleatório por request** (ausência = 400 `MissingSessionID` do gateway). → pinado em `TestGoProvider_SessionPolicy` (Task 10).
3. **Corpo de erro upstream ecoando a API key** (401/402/403/429): a key nunca pode aparecer na mensagem do `TestBot`, no log nem em `EscalateReason`; status + corpo truncado devem aparecer. → pinado em `TestUpstreamError_New_RedactsAPIKey` (Task 2), testes de sanitização dos adapters (Tasks 9/10) e `TestBotService_TestBot_PropagatesSanitizedDiagnostic` (Task 7).
4. **Colisão/nil de `ExtraHeaders`**: fixos vencem colisão; nil = requests idênticas byte a byte para openai/anthropic/ollama/custom. → pinado nos três testes de regressão da Task 3.
5. **Fetch dinâmico do catálogo falhando/vazio/atrasado no admin**: fallback estático mantém o formulário utilizável; resposta obsoleta é descartada (request id). → sem teste automatizado (spec exclui testes de UI); pinado por typecheck + verificação manual na Task 5 e no critério 10 da spec.

## Decisões do plano

Decisões que a spec delegou ao plano (YAGNI — nada além do pedido):

1. **Construtores do Opencode**: `NewGoProvider`/`NewZenProvider` públicos sobre uma implementação interna compartilhada (`requireSession bool`). Justificativa: registro explícito e auto-documentado no `main.go`; a política de sessão é fixa por variante (sem opção em runtime — YAGNI); espelha o naming `openai.NewProvider`/`anthropic.NewProvider`. A spec abriu as duas opções (§4).
2. **Localização do erro sanitizado**: package folha novo `internal/adapters/ai/upstreamerr` com `New(statusCode, body, apiKey)` (para o client dedicado do Opencode, que tem status+corpo) e `Wrap(err, apiKey)` (para o OpenRouter, cujo `openai.Client` já embute status+corpo na mensagem). Justificativa: DRY (E1) entre os dois adapters; folha — não cria ciclo (`service` não importa); não polui o `modelcatalog` (responsabilidade única, E5); não altera o tipo de erro do `openai.Client` (critério 9 — providers atuais inchangados). A spec abriu "autocontido por adapter ou helper pequeno compartilhado" (§5).
3. **Default models internos do Opencode**: Go `deepseek-v4.1-flash`, Zen `deepseek-v4.1-flash-free` — modelos verificados no catálogo na pesquisa da spec; as envs `OPENCODE_GO_DEFAULT_MODEL`/`OPENCODE_ZEN_DEFAULT_MODEL` sobrepõem. A spec fixou o default interno só do OpenRouter (`openai/gpt-4o-mini`); este é o único ponto não fixado pela spec → **sinalizado ao revisor**.
4. **Override de base URL para testes**: campo **não exportado** `baseURL` no `ProviderConfig` dos dois adapters (preenchido só por testes in-package). A spec autorizou "override interno apenas para testes" para o Opencode (§4); o OpenRouter precisa do mesmo mecanismo para capturar headers via httptest (critério 5).
5. **GET do catálogo sem autenticação** (`/models` é público nos três gateways, pesquisa da spec). Efeito colateral aceito: o teste de registro em `cmd/server` executa um GET real contra endpoint público (nenhuma credencial é enviada; asserções não dependem do resultado; latência pior-caso ~15s se o endpoint black-holar). Alternativa rejeitada: env de override de URL (YAGNI). **Aceito pelo revisor.**
6. **O client Opencode não implementa `GET /models`**: a spec §4 cita o endpoint na descrição da superfície do gateway, mas também manda `Models()` via helper de catálogo; o `modelcatalog` compartilhado já faz o GET — implementar no client seria código morto (YAGNI).
7. **Teste do call site do usecase**: `GenerateAIResponseUseCase.Execute` exige mocks de 4 interfaces + fake provider para chegar ao `Complete`; custo aceito para pinar o caminho `/ai/generate-response` (critério 2) — sem ele, só o `processAIMessage` estaria coberto.
8. **Paridade MCP sem `custom`**: a union `AIProviderType` do SDK MCP hoje não inclui `custom` (gap pré-existente); a spec pede só os três novos → não adiciona `custom` (S3: reportar, não consertar). **Sinalizado ao revisor.**
9. **Docs sem `custom`**: as listas de providers em `bots-e-ia.md` também omitem `custom` hoje; a spec pede "+ os três novos" → adicionar só os três (S3). Gap **sinalizado ao revisor**.
10. **Helper de registro**: `registerDedicatedAIProviders(aiFactory)` extraído no `cmd/server/main.go` (a spec antecipou "helper de registro testável se o plano precisar extrair"). O registro existente de OpenAI/Anthropic/Ollama não é tocado.
11. **Embed do OpenRouter**: delega `req.Model` ao `openai.Client` sem default de embedding (RAG continua no OpenAI, decisão 8 da spec) — um default inventado seria requisito fora da spec.

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `internal/domain/entity/bot.go` | constantes `AIProviderOpenRouter/OpenCodeGo/OpenCodeZen` + comentário do campo `Provider` | 1 |
| `internal/application/service/bot.go` | `validateProvider` (+3); `processAIMessage` preenche `ConversationID`; `TestBot` duck-typing do diagnóstico | 1, 6, 7 |
| `internal/application/service/bot_test.go` | testes de validação, `ConversationID`, diagnóstico do `TestBot` | 1, 6, 7 |
| `internal/application/service/ai_provider.go` | `CompletionRequest.ConversationID` | 6 |
| `internal/application/usecase/generate_ai_response.go` | preenche `ConversationID` no `completionReq` | 6 |
| `internal/application/usecase/generate_ai_response_conversation_test.go` | teste do `Execute` (ConversationID propagado) | 6 |
| `internal/adapters/ai/upstreamerr/upstreamerr.go` + `_test.go` | erro tipado com diagnóstico sanitizado | 2 |
| `internal/adapters/ai/openai/client.go` + `client_test.go` | `ExtraHeaders` em `ClientConfig` + regressão | 3 |
| `internal/adapters/ai/modelcatalog/modelcatalog.go` + `_test.go` | fetch/cache/retry guard do catálogo | 4 |
| `web/admin/src/types/index.ts` | union `AIProvider` += 3 | 5 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | criação: `providerConfigs` + dropdown dinâmico | 5 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | detalhe: `providerConfigs` + dropdown dinâmico | 5 |
| `mcp/linktor-mcp-server/src/api/types.ts` | union `AIProviderType` += 3 | 5 |
| `internal/api/handlers/ai.go` + `ai_test.go` | `allowedProviders` += 3, godoc, testes | 8 |
| `internal/adapters/ai/openrouter/provider.go` + `provider_test.go` | adapter OpenRouter | 9 |
| `internal/adapters/ai/opencode/client.go` + `provider.go` + `_test.go`s | adapter Opencode (Go/Zen) | 10 |
| `cmd/server/main.go` | `registerDedicatedAIProviders` + chamada no `main()` | 11 |
| `cmd/server/dedicated_providers_test.go` | teste do registro por env | 11 |
| `.env.example` | novas vars documentadas | 11 |
| `web/docs/docs/api/bots-e-ia.md` | lista de providers aceita | 12 |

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
git add internal/domain/entity/bot.go internal/application/service/bot.go internal/application/service/bot_test.go
git commit -m "Task 1: Domínio - tipos de provider dedicados e validateProvider"
```

**Critério de pronto:** spec critério 1 (validateProvider) — os três providers são aceitos no create/update; rejects de valores inválidos inalterados.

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
func Wrap(err error, apiKey string) *UpstreamError // sanitiza err.Error() (o openai.Client já embute status+corpo na mensagem)
func (e *UpstreamError) Error() string // "API error (<status>): <body>" quando StatusCode != 0; senão Body
func (e *UpstreamError) SanitizedUpstreamDiagnostic() string // == Error()
```

Sanitização: `strings.ReplaceAll(text, apiKey, "[redacted]")` quando `apiKey != ""`; depois truncar a ~`MaxDiagnosticRunes` runas (não bytes).

- [ ] **Step 1: Escrever os testes que falham** (`upstreamerr_test.go`)

- `TestUpstreamError_New_RedactsAPIKey`: `New(401, `{"error":{"message":"invalid key sk-test-123"}}`, "sk-test-123")` → `SanitizedUpstreamDiagnostic()` contém `[redacted]` e **não** contém `sk-test-123`.
- `TestUpstreamError_New_TruncatesBody`: body de 1000 runas → `utf8.RuneCountInString(e.Body) == 512`.
- `TestUpstreamError_Error_IncludesStatus`: `New(402, "credits exhausted", "")` → `Error() == "API error (402): credits exhausted"` e `SanitizedUpstreamDiagnostic() == Error()`.
- `TestUpstreamError_Wrap_RedactsAndSanitizes`: `Wrap(fmt.Errorf("API error (401): invalid key %s", "sk-or-secret"), "sk-or-secret")` → diagnóstico contém `[redacted]`, não contém `sk-or-secret`; `StatusCode == 0` (Logo `Error() == Body`).
- `TestUpstreamError_Wrap_Truncates`: erro de 1000 runas → `RuneCountInString(e.Body) == 512`.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/upstreamerr/ -v`
Expected: FAIL — `undefined: upstreamerr` (package não existe).

- [ ] **Step 3: Implementar** `upstreamerr.go` conforme as assinaturas acima. `New`/`Wrap` chamam um `sanitize(text, apiKey string) string` não exportado (redige a key, depois trunca). `Wrap` só envolve erros não-nil (cenário de uso único: falhas do client HTTP).

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/upstreamerr/ -v`
Expected: PASS — 5 testes.

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/upstreamerr/
git commit -m "Task 2: Adapters - erro upstream tipado com diagnóstico sanitizado"
```

**Critério de pronto:** spec §5 (parte do erro tipado) — status + corpo ~512 runas + key `[redacted]`; `SanitizedUpstreamDiagnostic() string` exposta.

### Task 3: openai.ClientConfig.ExtraHeaders (+ regressão byte a byte)

**Goal:** `openai.ClientConfig` ganha `ExtraHeaders map[string]string`, aplicado em `setHeaders` **antes** dos fixos (fixos vencem colisão); `nil` = no-op byte a byte (spec §3, decisão 3; critério 9).

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` (`ClientConfig` ~linhas 36–45; struct `Client` ~linhas 25–33; `NewClient` ~linhas 48–80; `setHeaders` ~linhas 388–396)
- Test: `internal/adapters/ai/openai/client_test.go`

**Interfaces:**
- Consumes: nada.
- Produces: campo `ExtraHeaders map[string]string` em `openai.ClientConfig` — godoc: "extra headers applied before the fixed ones (fixed win collisions); nil is a no-op". Task 9 consome.

- [ ] **Step 1: Escrever os testes que falham** (em `client_test.go`, padrão httptest existente do arquivo — servidor captura `r.Header.Clone()`)

- `TestClient_CreateChatCompletion_ExtraHeadersApplied`: `ExtraHeaders: map[string]string{"HTTP-Referer": "https://app.example", "X-Title": "Linktor"}` → request capturada tem os dois headers com os valores.
- `TestClient_CreateChatCompletion_ExtraHeadersLoseToFixedHeaders`: `ExtraHeaders: {"Content-Type": "text/plain", "Authorization": "Bearer evil", "OpenAI-Organization": "evil-org"}` com `APIKey: "sk-test"`, `OrgID: "org-real"` → Content-Type `application/json`, Authorization `Bearer sk-test`, OpenAI-Organization `org-real`.
- `TestClient_CreateChatCompletion_NilExtraHeadersUnchanged` (regressão): `ExtraHeaders` nil → header set exatamente `{Content-Type, Authorization}` (+ `OpenAI-Organization` quando `OrgID` definido) — nenhuma key extra.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/openai/ -run ExtraHeaders -v`
Expected: FAIL — `unknown field ExtraHeaders in struct literal`.

- [ ] **Step 3: Implementar**

`ClientConfig` ganha:

```go
	// ExtraHeaders are applied before the fixed headers in setHeaders, so the
	// fixed ones (Content-Type, Authorization, OpenAI-Organization) win any
	// collision. nil is a no-op: requests stay byte-identical.
	ExtraHeaders map[string]string
```

`Client` ganha o campo `extraHeaders map[string]string`; `NewClient` armazena `config.ExtraHeaders`. `setHeaders` aplica os extras **primeiro**:

```go
func (c *Client) setHeaders(req *http.Request) {
	// Extras go first so the fixed headers below win any collision.
	for k, v := range c.extraHeaders {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	// ... restante inalterado ...
}
```

Nenhuma outra mudança no package (o caminho custom e os erros permanecem idênticos).

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/openai/ -v`
Expected: PASS — novos testes verdes e **todos** os existentes verdes sem alteração de asserção (critério 9).

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/openai/client.go internal/adapters/ai/openai/client_test.go
git commit -m "Task 3: OpenAI client - ExtraHeaders em ClientConfig com fixos vencendo colisão"
```

**Critério de pronto:** spec decisão 3 + critério 9 — nil = no-op; fixos vencem colisão; regressão intacta.

### Task 4: modelcatalog — fetch, cache e retry guard

**Goal:** helper compartilhado de catálogo dinâmico: `GET {modelsURL}` (público), parse `data[].id`, cache com mutex, fetch no registro (timeout 5s) + retry preguiçoso com guard de 1 min, cache só de sucesso (spec §5; critério 6).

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

// NewCatalog returns a catalog for modelsURL (public, unauthenticated). The
// fetch timeout is 5s; the lazy retry guard is 1 minute.
func NewCatalog(modelsURL string) *Catalog

// Refresh fetches modelsURL and caches the model ids on success only. Payload
// shape: {"data":[{"id":"..."},...]}; empty ids are skipped.
func (c *Catalog) Refresh(ctx context.Context) error

// Models returns the cached ids (empty slice when none). When empty and the
// retry guard elapsed, it retries Refresh lazily (silent).
func (c *Catalog) Models() []string
```

Estrutura interna: `modelsURL string`, `httpClient *http.Client` (timeout 5s), `mu sync.Mutex`, `models []string`, `lastAttempt time.Time`, `retryInterval time.Duration` (default `time.Minute`; **não exportado** — testes in-package encurtam). `Models()` devolve slice não-nil (vazio quando sem modelos). Fetch no registro é feito pelos construtores dos providers chamando `Refresh(context.Background())` + warn via `logger.Warn` quando falha (godoc do `NewCatalog` documenta o uso).

- [ ] **Step 1: Escrever os testes que falham** (`modelcatalog_test.go`, package `modelcatalog`, httptest)

- `TestCatalog_Refresh_ParsesDataIDs`: payload `{"data":[{"id":"a"},{"id":""},{"id":"b"}]}` → após `Refresh`, `Models() == []string{"a","b"}`.
- `TestCatalog_Refresh_ErrorOnNonOK`: servidor 500 → `Refresh` devolve erro; `Models()` vazio (slice não-nil).
- `TestCatalog_Refresh_CachesSuccessOnly`: 1ª chamada 500 (erro), 2ª 200 → ids em cache.
- `TestCatalog_Models_LazyRetryGuard`: servidor que falha; `Refresh` falha (hits=1); `Models()` → hits continua 1 (guard); então `c.retryInterval = 10 * time.Millisecond` (campo in-package), `time.Sleep(15ms)`, servidor passa a 200 → `Models()` → hits=2 e lista populada.
- `TestCatalog_Models_CachedNoRefetch`: após sucesso, 3 chamadas de `Models()` → hits continua 1.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/modelcatalog/ -v`
Expected: FAIL — package/símbolos indefinidos.

- [ ] **Step 3: Implementar** (~60 linhas)

`Refresh`: lock → `lastAttempt = time.Now()` → GET (ctx, cliente 5s) → não-200 ou erro de parse → return error (cache inalterado); parse `struct { Data []struct { ID string `json:"id"` } `json:"data"` }`, descartar ids vazios → gravar cache (slice não-nil) → return nil.
`Models`: lock; com modelos → devolver cópia; sem modelos e `time.Since(lastAttempt) < retryInterval` → devolver vazio; senão destravar, `Refresh(context.Background())` silencioso, recapturar lock e devolver (possivelmente vazio).
`NewCatalog`: `httpClient: &http.Client{Timeout: 5 * time.Second}`, `retryInterval: time.Minute`.
Warn do fetch no registro: responsabilidade do chamador (construtores dos providers — Tasks 9/10).

- [ ] **Step 4: Rodar e verificar**

Run: `go test ./internal/adapters/ai/modelcatalog/ -v`
Expected: PASS — 5 testes.

- [ ] **Step 5: Commit**

```bash
git add internal/adapters/ai/modelcatalog/
git commit -m "Task 4: Adapters - helper modelcatalog com cache e retry guard"
```

**Critério de pronto:** spec §5 (parte do catálogo) — cache + retry guard testados com httptest; falha → vazio, sem quebrar nada; recupera sem restart.

### Task 5: Admin UI + paridade MCP

**Goal:** os três providers aparecem nos formulários de bot (criação e detalhe) com dropdown dinâmico via `GET /ai/providers/:provider/models` + fallback estático; union MCP em paridade (spec §7; critério 10).

**Depends on:** [] (strings fixadas pela spec; não dependem do backend desta branch)

**Files:**
- Modify: `web/admin/src/types/index.ts` (linha 650)
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` (`providerConfigs` ~linhas 96–113; `availableModels` ~linha 371; `onValueChange` do provider ~linhas 429–437)
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (`providerConfigs` ~linha 73; `canSaveModel` ~linhas 314–316; fetch/estado ~linhas 250–261 e 482; `onValueChange` ~linhas 657–662; options do model select ~linha 686)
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

- Mesma const `DYNAMIC_MODEL_PROVIDERS` e mesmo estado (`customModels`/`modelsRequestRef`/`invalidateCustomModels` já existem nas linhas 250–261; reusar). Fetch próprio da página (não existe `formData` aqui): guarda por request id, `setCustomModels(models)` no sucesso, mantém `null` em erro/lista vazia (fallback estático).
- No `onValueChange` do provider (~linha 657): após `invalidateCustomModels()`, disparar o fetch quando o provider novo for dinâmico.
- Options do model select (~linha 686): trocar `providerConfigs[activeProvider]?.models.map(...)` por uma lista computada:

```ts
const dynamicModelOptions =
  DYNAMIC_MODEL_PROVIDERS.includes(activeProvider) && customModels?.length
    ? customModels
    : (providerConfigs[activeProvider]?.models ?? [])
```

- `canSaveModel` (~linhas 314–316), ramo não-custom: aceitar o modelo quando a consulta dinâmica o lista (ou quando ainda não houve consulta — `customModels === null`), mantendo `activeProvider === bot?.provider || ...`:

```ts
    : activeProvider === bot?.provider ||
      (customModels?.length
        ? customModels.includes(activeModel)
        : providerConfigs[activeProvider].models.includes(activeModel))
```

- `disabled={activeProvider === bot.provider}` do select e todo o resto da página inalterados.

- [ ] **Step 5: Verificar (typecheck)**

Run (raiz do repo): `npx tsc --noEmit -p web/admin`
Expected: exit 0, sem diagnósticos.
Run (raiz do repo): `npm run typecheck --prefix mcp/linktor-mcp-server`
Expected: exit 0 (`tsc --noEmit`).

- [ ] **Step 6: Commit**

```bash
git add web/admin/src/types/index.ts "web/admin/src/app/(dashboard)/bots/page.tsx" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx" mcp/linktor-mcp-server/src/api/types.ts
git commit -m "Task 5: Admin/MCP - providers dedicados, dropdown dinâmico e paridade de contrato"
```

**Critério de pronto:** spec critério 10 — os três aparecem nos dois formulários com dropdown dinâmico + fallback estático; seleção persiste (payload inalterado); typechecks limpos; sem testes de runtime (spec: fora de escopo).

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

Em `bot_test.go`: estender `mockAIProvider` com `lastReq *CompletionRequest` (preenchido em `Complete`). Novo teste:

```go
func TestProcessAIMessage_PopulatesConversationID(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	_, err := svc.processAIMessage(context.Background(),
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

(chamar `processAIMessage` diretamente é válido: teste no mesmo package. Se `BuildMessagesForAI` exigir contexto pré-existente no mock, semear antes com `svc.contextService.AddUserMessage(ctx, "conv-uuid-1", ...)`.)

- [ ] **Step 2: Teste que falha — usecase**

Criar `generate_ai_response_conversation_test.go` com `TestGenerateAIResponseUseCase_Execute_PopulatesConversationID`. Mocks necessários (bodies triviais — zero values/nil, sem panic):
- `fakeAIProvider` (implementa `service.AIProvider`, captura `lastReq`);
- mock de `repository.ChannelRepository` com `FindByID` retornando canal `{ID: "ch-1", TenantID: "tenant-1"}`;
- mock de `repository.ConversationRepository` com `FindByID` retornando `{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}`;
- mock de `repository.ConversationContextRepository` (8 métodos: Create, FindByID, FindByConversation, Update, UpdateIntent, UpdateSentiment, UpdateContextWindow, Delete);
- mock de `repository.AIResponseRepository` (7 métodos: Create, FindByID, FindByMessage, FindByBot, CountByBot, GetAverageLatency, GetTotalTokensUsed);
- `testutil.NewMockProducer()` (`pkg/testutil`, já implementa `nats.Publisher`).

Construir `NewGenerateAIResponseUseCase(factory, nil, aiRespMock, service.NewConversationContextService(ctxRepoMock, nil), nil, producer, channelMock, convMock)`; `input.Bot` com `TenantID: "tenant-1"`, `Status: entity.BotStatusActive`, `Channels: []string{"ch-1"}` (evita `botRepo`); `input.ConversationID = "conv-1"`. Executar e assertar `fake.lastReq.ConversationID == "conv-1"`.

- [ ] **Step 3: Rodar e verificar falha**

Run: `go test ./internal/application/service/ -run TestProcessAIMessage_PopulatesConversationID -v; go test ./internal/application/usecase/ -run PopulatesConversationID -v`
Expected: FAIL — `unknown field ConversationID in struct literal`.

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
`TestBot` e `IntentService` **não mudam** (sem conversa → política do adapter).

- [ ] **Step 5: Rodar e verificar**

Run: `go test ./internal/application/service/ ./internal/application/usecase/`
Expected: PASS — novos testes verdes; suítes existentes verdes sem alteração de asserção.

- [ ] **Step 6: Commit**

```bash
git add internal/application/service/ai_provider.go internal/application/service/bot.go internal/application/service/bot_test.go internal/application/usecase/generate_ai_response.go internal/application/usecase/generate_ai_response_conversation_test.go
git commit -m "Task 6: Service - ConversationID em CompletionRequest e call sites"
```

**Critério de pronto:** spec §2 + critério 2 — conversa preenche `ConversationID` nos dois call sites; sem conversa o campo fica vazio (omitempty).

### Task 7: TestBot — propagar diagnóstico upstream sanitizado

**Goal:** duck-typing de ≈8 linhas no `TestBot`: erro com `SanitizedUpstreamDiagnostic() string` → log + mensagem "AI generation failed: <diagnostic>"; ausente → mensagem genérica atual (spec §5, decisão 12; critério 7). Portado conceitualmente do padrão da branch `fix/custom-provider-headers` — **sem cherry-pick**.

**Depends on:** [6] (serialização: ambos tocam `internal/application/service/bot.go`)

**Files:**
- Modify: `internal/application/service/bot.go` (ramo de erro do `TestBot`, ~linhas 710–712; imports)
- Test: `internal/application/service/bot_test.go`

**Interfaces:**
- Consumes: nada em compile-time (duck-typing via `interface{ SanitizedUpstreamDiagnostic() string }`); o `*upstreamerr.UpstreamError` da Task 2 satisfaz a interface.
- Produces: `TestBot` devolve `errors.Wrap(err, ErrCodeInternal, "AI generation failed: "+diagnostic)` quando o erro upstream tem diagnóstico; comportamento idêntico hoje para os providers existentes (nenhum erro atual implementa a interface).

- [ ] **Step 1: Testes que falham** (em `bot_test.go`)

Tipo de teste:

```go
type sanitizedDiagnosticError struct{ diagnostic string }

func (e *sanitizedDiagnosticError) Error() string                       { return e.diagnostic }
func (e *sanitizedDiagnosticError) SanitizedUpstreamDiagnostic() string { return e.diagnostic }
```

Estender `mockAIProvider` com `err error` (quando não-nil, `Complete` devolve `nil, m.err`). Dois testes:
- `TestBotService_TestBot_PropagatesSanitizedDiagnostic`: `mock.err = &sanitizedDiagnosticError{diagnostic: "API error (402): credits exhausted"}` → `TestBot` devolve erro; `var appErr *apperrors.AppError; errors.As(err, &appErr)`; `appErr.Message` contém `"AI generation failed: API error (402): credits exhausted"`.
- `TestBotService_TestBot_GenericErrorUnchanged`: `mock.err = errors.New("raw internal details")` → `appErr.Message == "AI generation failed"` (mensagem genérica, sem o diagnóstico).

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/application/service/ -run TestBotService_TestBot -v`
Expected: FAIL — `TestBotService_TestBot_PropagatesSanitizedDiagnostic` falha (mensagem genérica hoje).

- [ ] **Step 3: Implementar** (ramo de erro do `TestBot`, ~linha 710)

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
git commit -m "Task 7: Service - TestBot propaga diagnóstico upstream sanitizado"
```

**Critério de pronto:** spec critério 7 (parte TestBot) + decisão 12 — diagnóstico sanitizado visível no teste de bot e no log; providers atuais com comportamento idêntico.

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
- `TestComplete_AllowsDedicatedProviderWithCatalogModel`: `fakeAIProvider{name: entity.AIProviderOpenCodeGo, models: []string{"deepseek-v4.1-flash"}}` registrado; `doComplete` com `{Provider: "opencode-go", Model: "deepseek-v4.1-flash", Messages: [...]}` → 200.
- `TestComplete_FailClosedWithEmptyCatalog`: `fakeAIProvider{name: entity.AIProviderOpenRouter, models: []string{}}`; `doComplete` com `{Provider: "openrouter", Model: "openai/gpt-4o-mini", ...}` → 400 (`Model not allowed`). Este teste é a especificação do comportamento novo de `modelAllowed` (hoje ele retorna `true` com lista vazia — escape hatch legado).
- `TestGetModels_RespondsForDedicatedProvider` (pin da seção Testes da spec — `GetModels` **não** muda de código): registra `fakeAIProvider{name: entity.AIProviderOpenRouter, models: []string{"openai/gpt-4o-mini"}}`; contexto gin com a param `provider` = `"openrouter"` (`gin.CreateTestContext` + `c.Params = gin.Params{{Key: "provider", Value: "openrouter"}}`); `h.GetModels(c)` → 200 e o corpo traz os `models` do fake.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/api/handlers/ -run "AllowedProviders|Complete_|GetModels" -v`
Expected: FAIL nos três testes de allowlist/complete — `Provider not allowed: openrouter` (e `TestComplete_FailClosedWithEmptyCatalog` falha pois `modelAllowed` ainda devolve `true` com lista vazia). `TestGetModels_RespondsForDedicatedProvider` já passa — é pin de comportamento existente (regressão), entra junto com os demais.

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
Expected: PASS — novos testes verdes; `TestComplete_CapsMaxTokens`, `TestComplete_RejectsDisallowedProvider`, `TestComplete_RejectsUnknownModel`, `TestComplete_AllowsValidRequest` inalterados.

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
- Consumes: `entity.AIProviderOpenRouter` (Task 1); `upstreamerr.Wrap` (Task 2); `openai.ClientConfig.ExtraHeaders` (Task 3); `modelcatalog.NewCatalog/Refresh/Models` (Task 4); `service.CompletionRequest` etc.; `openai.Provider` como espelho de Complete/Embed/ClassifyIntent/AnalyzeSentiment (`internal/adapters/ai/openai/provider.go:84-322`).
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
- `TestOpenRouterProvider_ModelsFromCatalog`: `/models` devolve `{"data":[{"id":"openai/gpt-4o-mini"},{"id":"deepseek/deepseek-v4.1-flash-1214"}]}` → `Models()` == os dois ids (fetch no registro bem-sucedido).
- `TestOpenRouterProvider_CatalogFailureKeepsProviderUsable`: `/models` → 500 → construção não panic; `Models()` vazio; `IsAvailable()` true.
- `TestOpenRouterProvider_Embed_Delegates`: `/embeddings` 200 → embedding mapeado; 401 com key no corpo → erro sanitizado (`errors.As`).
- `TestOpenRouterProvider_ClassifyIntent_AnalyzeSentiment`: respostas JSON parseadas (intent/confidence; sentiment/score); corpo inválido → fallbacks do adapter OpenAI (unknown/neutral).
- `var _ service.AIProvider = (*Provider)(nil)`.

- [ ] **Step 2: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/openrouter/ -v`
Expected: FAIL — package indefinido.

- [ ] **Step 3: Implementar** `provider.go` (~200 linhas)

- `NewProvider`: base = `config.baseURL` ou `defaultBaseURL`; `extraHeaders := map[string]string{}` com `HTTP-Referer`/`X-Title` só quando os campos vierem preenchidos (passar **nil** quando o mapa ficar vazio); `client := openai.NewClient(&openai.ClientConfig{APIKey, BaseURL, Timeout, ExtraHeaders})`; `catalog := modelcatalog.NewCatalog(base + "/models")` + `Refresh(context.Background())` best-effort com `logger.Warn` quando falhar; guardar `apiKey` (para redação no `Wrap`).
- `Name`/`Models` (catalog)/`DefaultModel`/`IsAvailable` (`client.IsConfigured()`).
- `Complete`: espelhar `openai.Provider.Complete` (`provider.go:84-153`) — mensagens, system prompt, defaults (max_tokens 1024, temperature 0.7, model fallback); erro do client → `fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(err, p.apiKey))`; sem choices → `fmt.Errorf("no choices in OpenRouter response")` (erro plain — cobre mid-generation HTTP 200 da spec).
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

**Critério de pronto:** critérios 5, 6, 7 da spec (recortes OpenRouter) — attribution headers presentes/ausentes conforme env; catálogo via httptest; erro upstream sanitizado (status + corpo + redação).

### Task 10: Adapter `internal/adapters/ai/opencode` (Go + Zen)

**Goal:** client dedicado (~150 linhas) com sessão por request (`x-opencode-session`), UA `linktor/1.0`, envelope de erro próprio e erro tipado sanitizado; dois providers (`opencode-go` sessão obrigatória/sintética, `opencode-zen` sessão opcional); `Embed` = erro explícito; catálogo dinâmico (spec §4; critérios 2, 3, 4, 6, 7).

**Depends on:** [1, 2, 4, 6]

**Files:**
- Create: `internal/adapters/ai/opencode/client.go`
- Create: `internal/adapters/ai/opencode/provider.go`
- Test: `internal/adapters/ai/opencode/client_test.go`
- Test: `internal/adapters/ai/opencode/provider_test.go`

**Interfaces:**
- Consumes: `entity.AIProviderOpenCodeGo/OpenCodeZen` (Task 1); `upstreamerr.New` (Task 2); `modelcatalog` (Task 4); `service.CompletionRequest.ConversationID` (Task 6); `github.com/google/uuid` (go.mod); `openai.Provider` como espelho de Complete/ClassifyIntent/AnalyzeSentiment.
- Produces (Task 11 consome):

```go
const (
	goBaseURL  = "https://opencode.ai/zen/go/v1"
	zenBaseURL = "https://opencode.ai/zen/v1"
	userAgent  = "linktor/1.0"

	goDefaultModel  = "deepseek-v4.1-flash"      // overridden by OPENCODE_GO_DEFAULT_MODEL
	zenDefaultModel = "deepseek-v4.1-flash-free" // overridden by OPENCODE_ZEN_DEFAULT_MODEL
)

// ProviderConfig holds configuration for an Opencode provider.
// baseURL is an unexported test override; production uses the variant constant.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string
	baseURL      string // test-only override (in-package)
}

// NewGoProvider builds the Opencode Go provider. The gateway requires
// x-opencode-session on every chat completion: without a conversation, each
// call is its own session at the gateway (a random UUID per request).
func NewGoProvider(config *ProviderConfig) *Provider

// NewZenProvider builds the Opencode Zen provider. The session header is
// optional: sent when a conversation exists (cache affinity), omitted otherwise.
func NewZenProvider(config *ProviderConfig) *Provider
```

`client.go` (não exportado): `client` com `httpClient` (timeout default 60s), `baseURL`, `apiKey`; tipos mínimos do subconjunto OpenAI-compatible usado (`chatMessage`, `chatRequest` com `response_format`, `chatResponse`/`chatChoice`/`chatUsage`); `newClient(baseURL, apiKey string, timeout time.Duration) *client`; `(*client).chat(ctx, req *chatRequest, sessionID string) (*chatResponse, error)` — `POST {base}/chat/completions`, headers `Content-Type`, `Authorization: Bearer <key>`, `User-Agent: linktor/1.0` e `x-opencode-session: <sessionID>` **somente quando não vazio**; não-200 → parse do envelope `{"type":"error","error":{"type","message"}}` (body do diagnóstico = `error.message` quando parseável, senão corpo bruto) → `upstreamerr.New(status, body, apiKey)`; sem rate limiter. **Sem** `GET /models` no client (decisão 6 — o catálogo é do `modelcatalog`).

`provider.go`: `Provider` com `client`, `providerType`, `requireSession`, `defaultModel`, `catalog`, `apiKey`; política de sessão:

```go
// sessionFor resolves the x-opencode-session value: the conversation id when
// present; for Go, a random UUID per request when there is no conversation
// (each call is its own session at the gateway); for Zen, empty (omit).
func (p *Provider) sessionFor(conversationID string) string
```

`Complete` espelha `openai.Provider.Complete` (defaults 1024/0.7, system prompt, mapeamento de resposta) e passa `p.sessionFor(req.ConversationID)`; erros → `fmt.Errorf("%s completion failed: %w", p.providerType, err)` (o `*upstreamerr.UpstreamError` já vem do client). `ClassifyIntent`/`AnalyzeSentiment` espelham o adapter OpenAI (mesmos prompts/JSON/fallbacks) passando `p.sessionFor("")`. `Embed` → `fmt.Errorf("%s: embeddings are not supported", p.providerType)`. `Models()`/`DefaultModel()`/`Name()`/`IsAvailable()` como nos adapters existentes; construção com `Refresh` best-effort do catálogo + warn.

- [ ] **Step 1: Testes que falham — client** (`client_test.go`, httptest)

- `TestClient_Chat_SendsAuthUAAndSession`: headers `Authorization: Bearer sk-oc-test`, `User-Agent: linktor/1.0`; com `sessionID: "conv-1"` → `x-opencode-session: conv-1`; com `""` → header ausente.
- `TestClient_Chat_ParsesErrorEnvelope`: 403 `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}` → erro satisfaz `errors.As` para `interface{ SanitizedUpstreamDiagnostic() string }`; diagnóstico contém `API error (403)` e a mensagem do envelope.
- `TestClient_Chat_RedactsKeyInErrorBody`: corpo com a key → diagnóstico contém `[redacted]`, não contém a key.
- `TestClient_Chat_FallsBackToRawBody`: 500 com corpo não-JSON → diagnóstico contém o corpo bruto (truncado).

- [ ] **Step 2: Testes que falham — provider** (`provider_test.go`, httptest via `baseURL`)

- `TestVariantBaseURLs`: `goBaseURL == "https://opencode.ai/zen/go/v1"` e `zenBaseURL == "https://opencode.ai/zen/v1"` (pinam os valores da spec).
- `TestGoProvider_SessionPolicy`: `ConversationID: "conv-1"` em duas chamadas → header `conv-1` nas duas; `ConversationID: ""` → header presente e parseável por `uuid.Parse`, **diferente** entre duas chamadas (UUID por request).
- `TestZenProvider_SessionPolicy`: `""` → header ausente (200 sem regressão, cenário da issue #8); `"conv-1"` → header presente.
- `TestGoProvider_ClassifyIntent_SentimentSessionPolicy`: classify/sentiment sem conversa → Go envia header sintético; Zen omite (captura de headers nas rotas).
- `TestOpencodeProvider_Complete_MapsResponseAndDefaults`: defaults/mapeamento como no OpenAI.
- `TestOpencodeProvider_ClassifyIntent_AnalyzeSentiment`: JSON parseado + fallbacks (espelho OpenAI).
- `TestOpencodeProvider_Embed_NotSupported`: erro contém `embeddings are not supported` (cada variante).
- `TestOpencodeProvider_ModelsFromCatalog` + `TestOpencodeProvider_CatalogFailureKeepsProviderUsable` (mesma mecânica da Task 9).
- `var _ service.AIProvider = (*Provider)(nil)` (mesmo tipo para as duas variantes) + teste de `Name()`: Go → `entity.AIProviderOpenCodeGo`, Zen → `entity.AIProviderOpenCodeZen`.

- [ ] **Step 3: Rodar e verificar falha**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: FAIL — package indefinido.

- [ ] **Step 4: Implementar** `client.go` (~150 linhas) + `provider.go` (~200 linhas) conforme as interfaces acima. Construtores: `NewGoProvider`/`NewZenProvider` chamam implementação interna compartilhada (`newProvider(config, providerType, requireSession, variantBaseURL, variantDefaultModel)`); godocs de sessão conforme os blocos acima (exigência da spec: sessão sintética do Go documentada no godoc).

- [ ] **Step 5: Rodar e verificar**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: PASS — todos os testes acima.

- [ ] **Step 6: Commit**

```bash
git add internal/adapters/ai/opencode/
git commit -m "Task 10: Adapters - provedores Opencode Go/Zen com sessão, UA próprio e envelope de erro"
```

**Critério de pronto:** critérios 2, 3, 4, 6, 7 da spec (recortes Opencode) — sessão estável por conversa; sintética por request no Go sem conversa; Zen omite/envia conforme; UA próprio; envelope + sanitização; catálogo dinâmico; Embed explícito.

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

- `TestRegisterDedicatedAIProviders_RegistersWhenKeysSet`: `t.Setenv` de `OPENROUTER_API_KEY=sk-or-test`, `OPENROUTER_DEFAULT_MODEL=or-model`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`, `OPENCODE_API_KEY=sk-oc-test`, `OPENCODE_GO_DEFAULT_MODEL=go-model`, `OPENCODE_ZEN_DEFAULT_MODEL=zen-model` → `registerDedicatedAIProviders(factory)` → `factory.Get` resolve os três tipos; `DefaultModel()` casa com as envs.
- `TestRegisterDedicatedAIProviders_SkipsWithoutKeys`: todas as envs `t.Setenv(name, "")` → `factory.Get` retorna erro `AI provider not found` para os três.

Nota aceita (decisão 5): a construção dos providers executa um GET real do catálogo contra endpoint público (sem credencial); as asserções não dependem do resultado. Latência pior-caso do teste ~15s (3 providers × timeout de 5s) se o endpoint black-holar.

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

`.env.example` (comentário em português, estilo do bloco existente):

```
# Provedores dedicados (globais por env). OPENCODE_API_KEY: a mesma chave vale
# para os dois provedores Opencode (Go e Zen).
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

**Critério de pronto:** spec critério 1 — factory resolve por tipo quando a key existe; sem key, `GetForBot`/`Get` devolvem erro claro (`AI provider not found`/`not available` — comportamento existente); `.env.example` documenta as vars.

---

## Fase 5 — Docs (Task 12)

### Task 12: Docs — lista de providers e verificação swagger

**Goal:** `web/docs/docs/api/bots-e-ia.md` lista os providers aceitos incluindo os três novos; confirmar que nenhum godoc de API mudou de forma a exigir regeneração do swagger (spec §6).

**Depends on:** [8, 11]

**Files:**
- Modify: `web/docs/docs/api/bots-e-ia.md` (linha ~98: tabela de campos do create; linha ~691: restrição de provider do `/ai/complete`)

**Interfaces:**
- Consumes: conjunto final de providers aceitos (`openai`, `anthropic`, `ollama`, `custom`, `openrouter`, `opencode-go`, `opencode-zen` — a doc hoje omite `custom`; decisão 9: adicionar só os três e reportar o gap).
- Produces: nada (docs).

- [ ] **Step 1: Atualizar a lista de providers**

Linha ~98: `| provider | sim | openai, anthropic, ollama |` → `| provider | sim | openai, anthropic, ollama, openrouter, opencode-go ou opencode-zen |`.
Linha ~691: "`provider` precisa ser `openai`, `anthropic` ou `ollama` e estar disponível" → incluir os três novos na enumeração.
Não mexer no resto da página (exemplos, `GET /ai/providers`, limites).

- [ ] **Step 2: Verificar swagger**

Run (raiz do repo): `Select-String -Path internal/api/handlers/ai.go -Pattern "@Router|@Summary"`
Expected: **nenhum** match — os handlers tocados nesta branch não têm anotações swag; `docs/docs.go`/`swagger.json`/`swagger.yaml` **não** mudam e não precisam de regeneração. Se algum arquivo Go tocado na branch tiver anotações (`git diff --name-only main...HEAD -- internal/api/handlers` + grep), rodar `swag init` manualmente e commitar `docs/` junto (a spec: ferramenta manual, sem automação).

- [ ] **Step 3: Commit**

```bash
git add web/docs/docs/api/bots-e-ia.md
git commit -m "Task 12: Docs - lista de providers em bots-e-ia.md"
```

**Critério de pronto:** spec §6 (docs) — lista atualizada; regeneração swagger só se godocs de API mudarem (verificado: não mudam).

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
```
Expected: allowlist, `.env.example` e `validateProvider` citam os três providers.

- [ ] **Step 5: Diff cirúrgico (critério 9)**

Run: `git diff main...HEAD --stat -- internal/adapters/ai/openai/ internal/adapters/ai/anthropic/ internal/adapters/ai/ollama/`
Expected: apenas `internal/adapters/ai/openai/client.go` (+`client_test.go`) modificado; anthropic/ollama intocados. Nenhum outro arquivo de comportamento existente fora do previsto em `File Structure`.

- [ ] **Sem commit** — correções eventuais pertencem à task dona do arquivo.

**Critério de pronto:** critérios 9 e 11 da spec; branch pronta para revisão (`revisor-senior` no PR).

---

## Observações para o revisor

> **Revisão de 2026-12-17 (revisor-senior): REJEITADO → corrigido.** B1 resolvido: fail-closed de catálogo vazio agora é implementado em `modelAllowed`, **escopado aos três providers dedicados** (Ollama/legado mantêm o escape hatch de lista vazia — critério 9); a premissa "guardas existentes cobrem fail-closed" era falsa (`ai.go:104-106` devolve `true` com lista vazia). M1: teste de pin `GetModels` adicionado à Task 8. M2: `go test` da Task 13 escopado aos pacotes afetados + baseline das 4 falhas pré-existentes registrada. M3: inserção no `.env.example` após a linha 161 (fim do bloco). M4: redação do estado `customModels` corrigida na Task 5.

1. **Defaults internos do Opencode** (decisão 3): `deepseek-v4.1-flash` (Go) e `deepseek-v4.1-flash-free` (Zen) não vêm da spec — escolhidos da pesquisa de catálogo dela; envs sobrepõem. → **Validados pelo revisor; manter.**
2. **Teste de registro em `cmd/server`** executa GET real contra endpoint público de catálogo (decisão 5; nenhuma credencial enviada, asserções independentes do resultado; latência pior-caso ~15s documentada). → **Aceito pelo revisor**; a alternativa sem rede (extrair só o mapeamento env→config como função pura) fica documentada como opção.
3. **Gaps pré-existentes não corrigidos** (fora do escopo da spec, S3): `custom` ausente da union MCP e das listas de docs; `custom` também não está em `allowedProviders` hoje. → **Confirmado: ficam de fora.**
4. **Spec §4 cita `GET {base}/models` na descrição do client Opencode**, mas também manda `Models()` via helper de catálogo — o plano implementa o fetch só no `modelcatalog` compartilhado (decisão 6; evita código morto). → **Confirmado pelo revisor.**
