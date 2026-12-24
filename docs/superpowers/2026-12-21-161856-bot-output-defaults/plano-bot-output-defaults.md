# Padronizar saída em 64.000 tokens e padrão Chat Completions nos bots — Plano de Implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fazer todo bot criado usar `64000` tokens de saída por padrão (constante única compartilhada), preservando overrides positivos, e pré-selecionar/enviar `chat_completions` como estilo padrão do provedor custom na criação pela UI.

**Architecture:** `entity.DefaultMaxOutputTokens = 64000` vira o único ponto de verdade no domínio Go (`NewBot`, fallback do usecase e os cinco adapters). A UI usa uma única constante TypeScript para o estilo custom e exibe o valor efetivo de tokens com checagem explícita de zero/ausente. Testes de fallback/override entram antes das mudanças de produção; docs e Swagger só mudam onde o contrato visível muda.

**Tech Stack:** Go (testify, httptest), Next.js/React/TypeScript, Playwright E2E, Docusaurus Markdown.

## Global Constraints

- Constante Go compartilhada: `entity.DefaultMaxOutputTokens = 64000` em `internal/domain/entity/bot.go`; nenhum literal `1024` de default de bot deve sobrar nos sete pontos Go.
- Semântica: `max_tokens` explícito e positivo é preservado, inclusive `< 64000`; o default só se aplica a `0`/ausente. Contrato registrado em `service.CompletionRequest.MaxTokens`: `0` = usar `entity.DefaultMaxOutputTokens`.
- Bots existentes sem migração: valores salvos explícitos permanecem; ausente/zero passa a valer `64000` em runtime e na exibição.
- UI: uma única constante TypeScript para o estilo padrão custom (`chat_completions`) usada nos quatro pontos de criação; exibição de tokens usa `64000` com checagem explícita de zero/ausente (`??` não substitui `0`), preservando positivos salvos.
- Backend de `custom_api_style` não muda: `EffectiveCustomAPIStyle` já trata vazio como `chat_completions`.
- E2E: atualizar apenas o fluxo de criação/default e o fallback de exibição; não substituir indiscriminadamente os demais `'responses'` (edições/compatibilidade com bots existentes). A fixture `baseConfig.max_tokens: 1024` pode permanecer.
- Docs: alterar `web/docs/docs/api/bots-e-ia.md:102` e `web/docs/docs/painel/bots.md:65`; preservar `web/docs/docs/api/bots-e-ia.md:694` (`/ai/complete`, padrão 1024 / teto 4096).
- Swagger: não regenerar `docs/docs.go`; as anotações de request não declaram default de `max_tokens` e `docs/docs.go` não contém `1024` (verificado). Se alguma anotação for alterada por engano, regenerar conforme o fluxo do repo.
- Valores preservados (não alterar): `/ai/complete` default 1024 / cap 4096 (`internal/api/handlers/ai.go:19-22,201-209`); escalonamento 200 (`internal/application/usecase/escalate_conversation.go:483`); intenção 256 e sentimento 128 nos adapters; sonda custom 1/16 (`internal/api/handlers/bot.go:1020-1050`); clamp mínimo 16 do Responses (`internal/adapters/ai/openai/request_body.go:90-93`); SDK PHP 1024 (`sdks/php/src/Types/AI.php:42,51`).
- Cada task escreve exatamente um arquivo; somente o controller comita, e só o arquivo listado em `Files:`.

---

## Phase 1: Testes primeiro (red) e documentação independente

> **Execution:** non-blocking — level 1 of the dependency graph. 12 tasks, one subagent each, dispatched immediately as they become available.

### Task 1: Bot creation default test

**Depends on:** []

**Files:**
- Modify: `internal/application/service/bot_test.go` (adicionar `TestBotCreate_DefaultMaxTokens` após `TestBotCreate_Success`)

**Verify:** `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1 -v` — expected FAIL: `expected default max tokens 64000, got 1024`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotServiceImpl.Create`, `envCredFactory`, `mockAIProvider`, `newTestBotService` (já existentes no pacote `service`).
- Produces: cobertura de criação sem override; `TestBotCreate_Success` existente continua fixando override 512.

- [ ] **Step 1: Add the failing test**

Inserir após `TestBotCreate_Success` em `internal/application/service/bot_test.go`:

```go
func TestBotCreate_DefaultMaxTokens(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := envCredFactory()
	factory.Register(&mockAIProvider{name: entity.AIProviderOpenAI, available: true})

	svc := newTestBotService(botRepo, nil, factory)

	bot, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1",
		Name:     "Default Tokens Bot",
		Type:     entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI,
		Model:    "gpt-4",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if bot.Config.MaxTokens != 64000 {
		t.Errorf("expected default max tokens 64000, got %d", bot.Config.MaxTokens)
	}
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1 -v`
Expected: FAIL with `expected default max tokens 64000, got 1024`.

### Task 2: GenerateAIResponse max_tokens test

**Depends on:** []

**Files:**
- Create: `internal/application/usecase/generate_ai_response_default_max_tokens_test.go`

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride$' -count=1 -v` — expected FAIL no subteste `zero uses shared default` (`expected 64000, got 1024`); `positive override preserved` passa.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `fakeAIProvider`, `conversationAIChannels`, `conversationAIConversations`, `conversationAIContexts`, `conversationAIResponses` (definidos em `generate_ai_response_conversation_test.go`, mesmo pacote `usecase_test`).
- Produces: cobertura do fallback runtime `bot.Config.MaxTokens == 0` → `64000` e da preservação de `512`.

- [ ] **Step 1: Create the failing test file**

```go
package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride(t *testing.T) {
	cases := []struct {
		name      string
		maxTokens int
		want      int
	}{
		{name: "zero uses shared default", maxTokens: 0, want: 64000},
		{name: "positive override preserved", maxTokens: 512, want: 512},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAIProvider{}
			factory := service.NewAIProviderFactory()
			factory.Register(fake)

			bot := &entity.Bot{
				ID:       "bot-1",
				TenantID: "tenant-1",
				Status:   entity.BotStatusActive,
				Provider: entity.AIProviderOpenAI,
				Model:    "gpt-4",
				Channels: []string{"ch-1"},
				Config:   entity.BotConfig{MaxTokens: tc.maxTokens},
			}
			uc := usecase.NewGenerateAIResponseUseCase(
				factory,
				nil,
				conversationAIResponses{},
				service.NewConversationContextService(conversationAIContexts{}, nil),
				nil,
				testutil.NewMockProducer(),
				conversationAIChannels{},
				conversationAIConversations{},
			)

			out, err := uc.Execute(context.Background(), &usecase.GenerateAIResponseInput{
				MessageID:      "msg-1",
				ConversationID: "conv-1",
				TenantID:       "tenant-1",
				ChannelID:      "ch-1",
				Content:        "hi",
				Bot:            bot,
			})

			require.NoError(t, err)
			require.NotNil(t, out)
			require.NotNil(t, fake.lastReq)
			assert.Equal(t, tc.want, fake.lastReq.MaxTokens)
		})
	}
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: subtest `zero uses shared default` FAIL (`expected: 64000, actual: 1024`); `positive override preserved` PASS.

### Task 3: OpenAI custom Responses zero fallback expectation

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/custom_responses_test.go:64-70`

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestProvider_Complete_CustomResponsesClampsMinOutputTokens$' -count=1 -v` — expected FAIL at `MaxTokens=0` (`expected 64000, actual 1024`); casos `8/16/64` continuam passando.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `CustomAPIStyleResponses` existentes.
- Produces: expectativa de default `64000` no caminho custom Responses; clamp mínimo 16 preservado.

- [ ] **Step 1: Update the zero case**

Em `TestProvider_Complete_CustomResponsesClampsMinOutputTokens`, trocar apenas o caso zero:

```go
	cases := []struct{ maxTokens, wantMaxOutput int }{
		{8, 16},
		{16, 16},
		{64, 64},
		{0, 64000},
	}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^TestProvider_Complete_CustomResponsesClampsMinOutputTokens$' -count=1 -v`
Expected: FAIL no caso `MaxTokens=0` com `expected: 64000, actual: 1024, MaxTokens=0`; os demais casos passam.

### Task 4: OpenAI custom wire default expectations

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/custom_wire_test.go`

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6Wire$' -count=1 -v` — expected FAIL nos casos `texto_vazio`, `texto_escapado`, `sem_mensagens`, `defaults`, `responses/defaults_64000` e `nativo_estilo_responses_com_anexo_mantem_chat_textual` por esperar 64000 e receber 1024.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `TestV6Wire`, helpers `v6wComplete`/`v6wMustMarshal` existentes.
- Produces: bytes congelados atualizados para o default `64000`; override 3 e clamp mínimo 16 intactos.

- [ ] **Step 1: Update only the default expectations in the test file**

Trocar os valores abaixo (os únicos `1024` que representam default neste arquivo; não tocar em `64 * 1024 * 1024`):

- Linha 251, no `want` do caso `texto_vazio`: `MaxTokens: 1024,` → `MaxTokens: 64000,`.
- Linha 264, no `want` do caso `texto_escapado`: `MaxTokens: 1024,` → `MaxTokens: 64000,`.
- Linha 274, no `want` do caso `sem_mensagens`: `MaxTokens: 1024,` → `MaxTokens: 64000,`.
- Linha 287, no `want` do caso `defaults`: `MaxTokens: 1024,` → `MaxTokens: 64000,`.

Exemplo do struct resultante para `texto_vazio` (os demais mantêm suas próprias `Messages` e `Temperature`):

```go
				want: &ChatCompletionRequest{
					Model:       "modelo-1",
					Messages:    []ChatMessage{{Role: "user", Content: ""}},
					MaxTokens:   64000,
					Temperature: 0.7,
				},
```

- Linhas 329-338 (caso Responses): renomear o subteste de `defaults_1024` para `defaults_64000` e trocar `MaxOutputTokens: 1024,` por `MaxOutputTokens: 64000,`:

```go
			{
				name: "defaults_64000",
				req: &service.CompletionRequest{
					Model:    "modelo-1",
					Messages: []service.Message{{Role: "user", Content: "oi"}},
				},
				want: &ResponsesRequest{
					Model:           "modelo-1",
					Input:           []ChatMessage{{Role: "user", Content: "oi"}},
					MaxOutputTokens: 64000,
				},
			},
```

- Linha 405 (nativo com anexo e estilo Responses, que permanece no Chat):

```go
		assert.Equal(t, v6wMustMarshal(t, &ChatCompletionRequest{
			Model:       "modelo-1",
			Messages:    []ChatMessage{{Role: "user", Content: "olha"}},
			MaxTokens:   64000,
			Temperature: 0.7,
		}), got.body, "nativo nunca mapeia anexos (R1)")
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6Wire$' -count=1 -v`
Expected: FAIL nos casos default com diferença `1024` vs `64000`; o caso `system_historico_max3_temperatura_custom` (`MaxTokens: 3`) e `minimo_16` seguem passando.

### Task 5: OpenAI native default/override test

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/provider_test.go`

**Verify:** `go test ./internal/adapters/ai/openai -run '^(TestProvider_Complete|TestProvider_Complete_WithSystemPrompt)$' -count=1 -v` — expected FAIL em `TestProvider_Complete_WithSystemPrompt` (`expected 64000, got 1024`); `TestProvider_Complete` com `MaxTokens: 100` passa.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Provider.Complete` nativo, `ChatCompletionRequest`.
- Produces: cobertura do fallback zero no caminho nativo OpenAI e da preservação de override positivo `100`.

- [ ] **Step 1: Add request assertions to the two existing tests**

Em `TestProvider_Complete`, capturar o request em um canal e validar na goroutine do teste (nunca chamar `require` dentro do handler HTTP):

```go
	captured := make(chan ChatCompletionRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/chat/completions", r.URL.Path)

		var req ChatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			assert.NoError(t, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		captured <- req

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()
```

Após `require.NotNil(t, resp)` (e demais asserções existentes), adicionar na goroutine principal:

```go
	assert.Equal(t, 100, (<-captured).MaxTokens, "explicit max_tokens must be preserved")
```

Em `TestProvider_Complete_WithSystemPrompt`, usar o mesmo padrão de canal; substituir o handler existente por:

```go
	captured := make(chan ChatCompletionRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ChatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			assert.NoError(t, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		captured <- req

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-sys",
			Object:  "chat.completion",
			Model:   "gpt-4-turbo-preview",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "Sure!"}, FinishReason: "stop"}},
			Usage:   Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7},
		})
	}))
	defer server.Close()
```

Após `assert.Equal(t, "Sure!", resp.Content)`, validar o request capturado na goroutine do teste:

```go
	got := <-captured
	require.NotEmpty(t, got.Messages)
	assert.Equal(t, "system", got.Messages[0].Role)
	assert.Equal(t, "You are helpful.", got.Messages[0].Content)
	assert.Equal(t, 64000, got.MaxTokens, "zero max_tokens must use the shared default")
```

Nenhum `require.*` deve ficar dentro de handlers `httptest`.

- [ ] **Step 2: Run and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^(TestProvider_Complete|TestProvider_Complete_WithSystemPrompt)$' -count=1 -v`
Expected: `TestProvider_Complete` PASS; `TestProvider_Complete_WithSystemPrompt` FAIL com `expected: 64000, actual: 1024`.

### Task 6: Anthropic default/override test

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/anthropic/provider_test.go` (adicionar teste após `TestProvider_Complete`)

**Verify:** `go test ./internal/adapters/ai/anthropic -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v` — expected FAIL no subteste zero (`expected 64000, got 1024`); override 512 passa.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `MessageRequest` existentes.
- Produces: cobertura do fallback zero e da preservação de `512` no Anthropic.

- [ ] **Step 1: Add the failing test**

Inserir após `TestProvider_Complete`:

```go
func TestProvider_Complete_MaxTokensDefaultAndOverride(t *testing.T) {
	cases := []struct {
		name      string
		maxTokens int
		want      int
	}{
		{name: "zero uses shared default", maxTokens: 0, want: 64000},
		{name: "positive override preserved", maxTokens: 512, want: 512},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captured := make(chan MessageRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req MessageRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				captured <- req
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(MessageResponse{
					ID:         "msg_tokens",
					Type:       "message",
					Role:       "assistant",
					Model:      "claude-3-5-sonnet-20241022",
					StopReason: "end_turn",
					Content:    []ContentBlock{{Type: "text", Text: "ok"}},
				})
			}))
			defer server.Close()

			p := NewProvider(&ProviderConfig{APIKey: "test-key", BaseURL: server.URL})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:  []service.Message{{Role: "user", Content: "Hi"}},
				MaxTokens: tc.maxTokens,
			})
			require.NoError(t, err)

			got := <-captured
			assert.Equal(t, tc.want, got.MaxTokens)
		})
	}
}
```

- [ ] **Step 2: Run and record the failing baseline**

Run: `go test ./internal/adapters/ai/anthropic -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: `zero uses shared default` FAIL (`expected: 64000, actual: 1024`); `positive override preserved` PASS.

### Task 7: OpenRouter default/override tests

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openrouter/provider_test.go`

**Verify:** `go test ./internal/adapters/ai/openrouter -run '^(TestOpenRouterProvider_Complete_MapsResponseAndDefaults|TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v` — expected FAIL em `MapsResponseAndDefaults` (`expected 64000, got 1024`); `KeepsExplicitMaxTokens` passa.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `newOpenRouterServer`, `emptyCatalogHandler`, `chatCompletionJSON`, `chatRequestBody` existentes.
- Produces: expectativa default `64000` e teste de override `512`.

- [ ] **Step 1: Update the default assertion and add the explicit override test**

Em `TestOpenRouterProvider_Complete_MapsResponseAndDefaults` (linha 221), trocar:

```go
		assert.Equal(t, 64000, got.MaxTokens)
```

Adicionar após `TestOpenRouterProvider_Complete_MapsResponseAndDefaults`:

```go
func TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens(t *testing.T) {
	captured := make(chan chatRequestBody, 1)
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		var got chatRequestBody
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		captured <- got
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON("OK", "openai/gpt-4o-mini"))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages:  []service.Message{{Role: "user", Content: "Hi"}},
		MaxTokens: 512,
	})
	require.NoError(t, err)

	assert.Equal(t, 512, (<-captured).MaxTokens)
}
```

- [ ] **Step 2: Run and record the failing baseline**

Run: `go test ./internal/adapters/ai/openrouter -run '^(TestOpenRouterProvider_Complete_MapsResponseAndDefaults|TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v`
Expected: `MapsResponseAndDefaults` FAIL (`expected: 64000, actual: 1024`); `KeepsExplicitMaxTokens` PASS.

### Task 8: Ollama default/override test

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/ollama/provider_test.go` (adicionar teste após `TestProvider_Complete`)

**Verify:** `go test ./internal/adapters/ai/ollama -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v` — expected FAIL no subteste zero (`expected 64000, got 1024`); override 512 passa.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `ChatRequest`, `ChatResponse`, `TagsResponse` existentes.
- Produces: cobertura de `Options.NumPredict` para default `64000` e override `512`.

- [ ] **Step 1: Add the failing test**

Inserir após `TestProvider_Complete`:

```go
func TestProvider_Complete_MaxTokensDefaultAndOverride(t *testing.T) {
	cases := []struct {
		name      string
		maxTokens int
		want      int
	}{
		{name: "zero uses shared default", maxTokens: 0, want: 64000},
		{name: "positive override preserved", maxTokens: 512, want: 512},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captured := make(chan ChatRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/tags" {
					_ = json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
					return
				}
				var req ChatRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				captured <- req
				_ = json.NewEncoder(w).Encode(ChatResponse{
					Model:   req.Model,
					Message: ChatMessage{Role: "assistant", Content: "ok"},
					Done:    true,
				})
			}))
			defer server.Close()

			p := NewProvider(&ProviderConfig{BaseURL: server.URL})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:  []service.Message{{Role: "user", Content: "Hi"}},
				MaxTokens: tc.maxTokens,
			})
			require.NoError(t, err)

			got := <-captured
			require.NotNil(t, got.Options)
			assert.Equal(t, tc.want, got.Options.NumPredict)
		})
	}
}
```

- [ ] **Step 2: Run and record the failing baseline**

Run: `go test ./internal/adapters/ai/ollama -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: `zero uses shared default` FAIL (`expected: 64000, actual: 1024`); `positive override preserved` PASS.

### Task 9: Opencode default/override tests

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/opencode/provider_test.go`

**Verify:** `go test ./internal/adapters/ai/opencode -run '^(TestOpencodeProvider_Complete_MapsResponseAndDefaults|TestOpencodeProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v` — expected FAIL em `MapsResponseAndDefaults` (`expected 64000, got 1024`); `KeepsExplicitMaxTokens` passa.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `newOpencodeServer`, `goProvider`, `zenProvider`, `emptyCatalogHandler`, `chatCompletionJSON`, `chatRequestBody` existentes.
- Produces: default `64000` nas duas variantes Go/Zen e teste de override `512`.

- [ ] **Step 1: Update the default assertion and add the explicit override test**

Em `TestOpencodeProvider_Complete_MapsResponseAndDefaults` (linha 272), trocar:

```go
				assert.Equal(t, 64000, got.MaxTokens)
```

Adicionar após `TestOpencodeProvider_Complete_MapsResponseAndDefaults`:

```go
func TestOpencodeProvider_Complete_KeepsExplicitMaxTokens(t *testing.T) {
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: goProvider},
		{name: "Zen", build: zenProvider},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := make(chan chatRequestBody, 1)
			srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				var got chatRequestBody
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
				captured <- got
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(chatCompletionJSON("pong"))
			})

			p := tt.build(srv.URL)
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:  []service.Message{{Role: "user", Content: "Hi"}},
				MaxTokens: 512,
			})
			require.NoError(t, err)

			assert.Equal(t, 512, (<-captured).MaxTokens)
		})
	}
}
```

- [ ] **Step 2: Run and record the failing baseline**

Run: `go test ./internal/adapters/ai/opencode -run '^(TestOpencodeProvider_Complete_MapsResponseAndDefaults|TestOpencodeProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v`
Expected: `MapsResponseAndDefaults/Go` e `MapsResponseAndDefaults/Zen` FAIL (`expected: 64000, actual: 1024`); `KeepsExplicitMaxTokens` PASS.

### Task 10: Admin E2E custom defaults and token display

**Depends on:** []

**Files:**
- Modify: `web/admin/e2e/bots-custom.spec.ts`

**Verify:** `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "create dialog|max_tokens" --reporter=list` — expected FAIL nos testes de criação (default ainda `Responses`) e nos casos `zero`/`absent` de exibição (valores `0`/`1024` em vez de `64000`); o caso `positive` e o novo teste de edição (`clearing and typing...`) passam como baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers `customBot`, `baseConfig`, `openCreateDialog`, `pickProvider`, `apiStyleGroup`, `mockBotDetail`, `openBotDetail` existentes.
- Produces: expectativas E2E do novo default de criação, do fallback de exibição zero/ausente/positivo e da edição transitória do campo `max_tokens` com PUT `512`.

- [ ] **Step 1: Update the create-dialog default expectations**

No teste da linha 183, trocar o título, o default inicial, a troca explícita e a navegação por teclado para:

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

      // Switching back to custom resets the style to Chat Completions.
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

No teste `discovers models and posts the custom create payload`, trocar as expectativas para `chat_completions`:

```ts
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'chat_completions' },
      ])
```

```ts
      await expect(created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1/',
          custom_api_key: 'nk-token-4',
          custom_api_style: 'chat_completions',
        },
      ])
```

No teste `changing the API style clears models and validates the chosen style`, inverter a troca explícita para Responses:

- na rota de POST (linha 265), usar:

```ts
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1', 'responses') }, 201)
```

- na troca de estilo (linha 284), trocar `await dialog.getByText('Chat Completions', { exact: true }).click()` por:

```ts
      await dialog.getByText('Responses', { exact: true }).click()
```

- na asserção `discovery[1]` (linhas 293-297), usar:

```ts
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'responses',
      })
```

- na asserção `created[0]` (linhas 301-305), usar:

```ts
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-1',
        custom_api_style: 'responses',
      })
```

No teste `rejects invalid URLs and never creates the bot`, trocar a expectativa da sonda (linha 334) para:

```ts
      expect(discovery).toEqual(
        backendRejected.map((base_url) => ({ base_url, api_style: 'chat_completions' })),
      )
```

**Não alterar** os demais `'responses'` do arquivo (fixtures `openaiBotWithDormantResponses`, testes de edição, compatibilidade, conversão e token; fixture `baseConfig.max_tokens: 1024`).

- [ ] **Step 2: Add the token display fallback tests**

Dentro de `test.describe('edit detail', () => { ... })`, antes de `test('legacy custom bot loads Chat Completions...')`, inserir:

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
```

- [ ] **Step 3: Add the clear/type/save max_tokens E2E test**

Ainda em `test.describe('edit detail', () => { ... })`, antes de `test('legacy custom bot loads Chat Completions...')`, inserir:

```ts
    test('clearing and typing a new max_tokens keeps editing and saves the override', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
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
```

- [ ] **Step 4: Run and record the failing baseline**

Run: `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "create dialog|max_tokens" --reporter=list`
Expected: FAIL nos fluxos de criação (o rádio selecionado ainda é `Responses` e os payloads enviam `responses`) e nos casos `displays 64000 for zero max_tokens` (valor `0`) e `displays 64000 for absent max_tokens` (valor `1024`); `displays 512 for positive max_tokens` e `clearing and typing a new max_tokens...` PASS (este último trava o estado transitório para não ser sobrescrito pelo fallback).

### Task 11: API docs default max_tokens

**Depends on:** []

**Files:**
- Modify: `web/docs/docs/api/bots-e-ia.md:102`

**Verify:** `rg -n 'Padrão .64000.|padrão .1024. e teto .4096.' web/docs/docs/api/bots-e-ia.md` — expected: linha 102 contém `64000` e linha 694 preservada contém `1024` e `4096`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato de criação de bot no doc.
- Produces: documentação de `POST /bots` com default 64000; endpoint direto `/ai/complete` intacto.

- [ ] **Step 1: Update the create-bot field row**

Trocar a linha 102:

```markdown
| `max_tokens` | não | Padrão `64000` |
```

Não alterar a linha 694 (`/ai/complete`: padrão `1024`, teto `4096`).

- [ ] **Step 2: Verify the two expected lines**

Run: `rg -n 'Padrão .64000.|padrão .1024. e teto .4096.' web/docs/docs/api/bots-e-ia.md`
Expected: duas linhas — 102 contendo `64000` e 694 contendo `1024` e `4096`.

### Task 12: Admin panel docs default max_tokens

**Depends on:** []

**Files:**
- Modify: `web/docs/docs/painel/bots.md:65`

**Verify:** `rg -n 'Padrão 64000' web/docs/docs/painel/bots.md` — expected: linha 65 com `Tamanho máximo de cada resposta. Padrão 64000`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: texto do campo **Máx. Tokens** no painel.
- Produces: documentação do painel alinhada ao default 64000.

- [ ] **Step 1: Update the field description**

Trocar a linha 65:

```markdown
| **Máx. Tokens** | Tamanho máximo de cada resposta. Padrão 64000 |
```

- [ ] **Step 2: Verify the line**

Run: `rg -n 'Padrão 64000' web/docs/docs/painel/bots.md`
Expected: linha 65 com `Tamanho máximo de cada resposta. Padrão 64000`.

---

## Phase 2: Constante compartilhada e criação custom na UI

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 13: Shared entity default constant

**Depends on:** [1]

**Files:**
- Modify: `internal/domain/entity/bot.go` (adicionar `DefaultMaxOutputTokens` junto a `MaxBotModelLength` e usar em `NewBot`)

**Verify:** `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1 -v` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `TestBotCreate_DefaultMaxTokens` (Task 1).
- Produces: `const entity.DefaultMaxOutputTokens = 64000`; `NewBot` passa a preencher `Config.MaxTokens` com essa constante.

- [ ] **Step 1: Run the task test and record the failing baseline**

Run: `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1 -v`
Expected: FAIL (`expected default max tokens 64000, got 1024`).

- [ ] **Step 2: Implement the constant and use it in NewBot**

Adicionar após `MaxBotModelLength` (linhas 17-18):

```go
// DefaultMaxOutputTokens is the default output token budget for bots when
// max_tokens is unset (zero). Explicit positive overrides are preserved.
const DefaultMaxOutputTokens = 64000
```

Trocar a linha 243 em `NewBot`:

```go
			MaxTokens:           DefaultMaxOutputTokens,
```

- [ ] **Step 3: Run the task test and watch it pass**

Run: `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1 -v`
Expected: PASS; `TestBotCreate_Success` (override 512) continua passando se rodado em conjunto.

### Task 14: Admin create custom default constant

**Depends on:** [10]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx`

**Verify:** `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "create dialog" --reporter=list` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: expectativas E2E de criação atualizadas na Task 10.
- Produces: constante local `DEFAULT_CUSTOM_API_STYLE: CustomAPIStyle = 'chat_completions'` usada nos quatro pontos de criação.

**Serialização Playwright:** a Task 15 declara `Depends on: [10, 14]`, então a verificação E2E desta task termina antes de qualquer execução da Task 15; ambas usam o mesmo servidor Next.js na porta 3000 (`web/admin/playwright.config.ts:20-24`).

- [ ] **Step 1: Run the targeted E2E and record the failing baseline**

Run: `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "create dialog" --reporter=list`
Expected: FAIL (default selecionado e payload ainda são `responses`).

- [ ] **Step 2: Add the constant and replace the four literals**

Adicionar após os imports (antes de `botTypeIcons`):

```ts
// Custom endpoints default to Chat Completions on creation (matches the
// backend legacy default).
const DEFAULT_CUSTOM_API_STYLE: CustomAPIStyle = 'chat_completions'
```

Substituir os quatro pontos:

```ts
      body.api_style = formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE
```

```ts
        custom_api_style: formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE,
```

```ts
                    ...(value === 'custom' ? { custom_api_style: DEFAULT_CUSTOM_API_STYLE } : {}),
```

```tsx
                value={formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE}
```

- [ ] **Step 3: Run the creation E2E and watch it pass**

Run: `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "create dialog" --reporter=list`
Expected: PASS (todos os testes de criação custom, incluindo teclado, payload e invalidação de modelos).

---

## Phase 3: Fallbacks Go, exibição de tokens e contrato do request

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 8 tasks, one subagent each, dispatched as they become available.

### Task 15: Admin detail max_tokens display fallback

**Depends on:** [10, 14]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`

**Verify:** `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "max_tokens" --reporter=list` — expected PASS nos três casos de exibição (`zero`, `absent`, `positive`) e no teste de edição `clearing and typing a new max_tokens...` (PUT `{ max_tokens: 512 }`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: expectativas E2E de exibição/edição adicionadas na Task 10; Task 14 concluída para serializar o uso do servidor Next.js na porta 3000 (`web/admin/playwright.config.ts:20-24`).
- Produces: fallback aplicado somente ao valor salvo (`saved > 0`, senão `64000`); rascunho de edição (incluindo vazio/`NaN`) permanece intacto para digitação.

- [ ] **Step 1: Run the targeted E2E and record the failing baseline**

Run: `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "max_tokens" --reporter=list`
Expected: FAIL em `displays 64000 for zero max_tokens` (valor `0`) e `displays 64000 for absent max_tokens` (valor `1024`); `positive` e `clearing and typing a new max_tokens...` PASS.

- [ ] **Step 2: Add the saved-value fallback helper and use it in the input**

Adicionar junto a `SaveBotInput`/tipos de topo do arquivo:

```ts
const DEFAULT_MAX_OUTPUT_TOKENS = 64000

// Runtime treats zero/absent saved max_tokens as the shared default. Apply
// the fallback only to the saved value: a draft NaN from clearing the field
// must stay editable instead of jumping to 64000.
function effectiveSavedMaxTokens(saved: number | undefined): number {
  return saved && saved > 0 ? saved : DEFAULT_MAX_OUTPUT_TOKENS
}
```

Na linha 1008, substituir:

```tsx
                      value={config.max_tokens ?? effectiveSavedMaxTokens(bot.config?.max_tokens)}
```

Manter o `onChange` existente (`parseInt(e.target.value)`); o payload continua usando `generalConfig` (linhas 617-624), portanto o rascunho digitado (ex.: `512`) é enviado sem passar pelo fallback de exibição.

- [ ] **Step 3: Run the display/edit E2E and watch it pass**

Run: `cd web/admin; npx playwright test e2e/bots-custom.spec.ts -g "max_tokens" --reporter=list`
Expected: PASS nos três casos de exibição e no teste de edição com PUT `512`.

### Task 16: GenerateAIResponse fallback to shared constant

**Depends on:** [2, 13]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go:214-218`

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride$' -count=1 -v` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13); teste da Task 2.
- Produces: fallback runtime `maxTokens == 0` → `entity.DefaultMaxOutputTokens`; override positivo inalterado.

- [ ] **Step 1: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: FAIL em `zero uses shared default` (`expected: 64000, actual: 1024`).

- [ ] **Step 2: Replace the fallback literal**

Em `internal/application/usecase/generate_ai_response.go:214-218`, trocar:

```go
	// Prepare completion request
	maxTokens := bot.Config.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}
```

- [ ] **Step 3: Run the test and watch it pass**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: PASS nos dois subtestes.

### Task 17: OpenAI provider fallback to shared constant

**Depends on:** [3, 4, 5, 13]

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go:151-155`

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (inclui custom Responses, wire congelado, nativo default/override).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13); testes das Tasks 3, 4 e 5.
- Produces: fallback zero do caminho nativo e custom → `entity.DefaultMaxOutputTokens`; clamp mínimo 16 de Responses permanece.

- [ ] **Step 1: Run targeted tests and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^(TestProvider_Complete_CustomResponsesClampsMinOutputTokens|TestV6Wire|TestProvider_Complete_WithSystemPrompt)$' -count=1 -v`
Expected: FAIL por esperar `64000` e receber `1024`.

- [ ] **Step 2: Replace the fallback literal**

Em `internal/adapters/ai/openai/provider.go:151-155`, trocar:

```go
	// Set defaults
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}
```

- [ ] **Step 3: Run the package tests and watch them pass**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS; `TestProvider_Complete` (override 100) e `TestProvider_Complete_CustomChatKeepsSmallMaxTokens` (8) continuam verdes.

### Task 18: Anthropic provider fallback to shared constant

**Depends on:** [6, 13]

**Files:**
- Modify: `internal/adapters/ai/anthropic/provider.go:175-179`

**Verify:** `go test ./internal/adapters/ai/anthropic -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13); teste da Task 6.
- Produces: fallback zero do Anthropic → `entity.DefaultMaxOutputTokens`; override positivo preservado.

- [ ] **Step 1: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/anthropic -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: FAIL em `zero uses shared default` (`expected: 64000, actual: 1024`).

- [ ] **Step 2: Replace the fallback literal**

Em `internal/adapters/ai/anthropic/provider.go:175-179`, trocar:

```go
	// Set defaults
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}
```

- [ ] **Step 3: Run the test and watch it pass**

Run: `go test ./internal/adapters/ai/anthropic -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: PASS nos dois subtestes.

### Task 19: OpenRouter provider fallback to shared constant

**Depends on:** [7, 13]

**Files:**
- Modify: `internal/adapters/ai/openrouter/provider.go:198-201`

**Verify:** `go test ./internal/adapters/ai/openrouter -run '^(TestOpenRouterProvider_Complete_MapsResponseAndDefaults|TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13); testes da Task 7.
- Produces: fallback zero do OpenRouter → `entity.DefaultMaxOutputTokens`; override positivo preservado.

- [ ] **Step 1: Run targeted tests and record the failing baseline**

Run: `go test ./internal/adapters/ai/openrouter -run '^(TestOpenRouterProvider_Complete_MapsResponseAndDefaults|TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v`
Expected: FAIL em `MapsResponseAndDefaults` (`expected: 64000, actual: 1024`).

- [ ] **Step 2: Replace the fallback literal**

Em `internal/adapters/ai/openrouter/provider.go:198-201`, trocar:

```go
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}
```

- [ ] **Step 3: Run targeted tests and watch them pass**

Run: `go test ./internal/adapters/ai/openrouter -run '^(TestOpenRouterProvider_Complete_MapsResponseAndDefaults|TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v`
Expected: PASS nos dois testes.

### Task 20: Ollama provider fallback to shared constant

**Depends on:** [8, 13]

**Files:**
- Modify: `internal/adapters/ai/ollama/provider.go:146-150`

**Verify:** `go test ./internal/adapters/ai/ollama -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13); teste da Task 8.
- Produces: fallback zero do Ollama (`Options.NumPredict`) → `entity.DefaultMaxOutputTokens`; override positivo preservado.

- [ ] **Step 1: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/ollama -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: FAIL em `zero uses shared default` (`expected: 64000, actual: 1024`).

- [ ] **Step 2: Replace the fallback literal**

Em `internal/adapters/ai/ollama/provider.go:146-150`, trocar:

```go
	// Set defaults
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}
```

- [ ] **Step 3: Run the test and watch it pass**

Run: `go test ./internal/adapters/ai/ollama -run '^TestProvider_Complete_MaxTokensDefaultAndOverride$' -count=1 -v`
Expected: PASS nos dois subtestes.

### Task 21: Opencode provider fallback to shared constant

**Depends on:** [9, 13]

**Files:**
- Modify: `internal/adapters/ai/opencode/provider.go:207-210`

**Verify:** `go test ./internal/adapters/ai/opencode -run '^(TestOpencodeProvider_Complete_MapsResponseAndDefaults|TestOpencodeProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13); testes da Task 9.
- Produces: fallback zero das variantes Go e Zen → `entity.DefaultMaxOutputTokens`; override positivo preservado.

- [ ] **Step 1: Run targeted tests and record the failing baseline**

Run: `go test ./internal/adapters/ai/opencode -run '^(TestOpencodeProvider_Complete_MapsResponseAndDefaults|TestOpencodeProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v`
Expected: FAIL em `MapsResponseAndDefaults/Go` e `MapsResponseAndDefaults/Zen` (`expected: 64000, actual: 1024`).

- [ ] **Step 2: Replace the fallback literal**

Em `internal/adapters/ai/opencode/provider.go:207-210`, trocar:

```go
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}
```

- [ ] **Step 3: Run targeted tests and watch them pass**

Run: `go test ./internal/adapters/ai/opencode -run '^(TestOpencodeProvider_Complete_MapsResponseAndDefaults|TestOpencodeProvider_Complete_KeepsExplicitMaxTokens)$' -count=1 -v`
Expected: PASS nos dois testes (Go e Zen).

### Task 22: Document CompletionRequest max_tokens contract

**Depends on:** [13]

**Files:**
- Modify: `internal/application/service/ai_provider.go:46`

**Verify:** `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1` — expected PASS (compila o pacote e mantém a regra de criação).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.DefaultMaxOutputTokens` (Task 13) referenciado no contrato.
- Produces: contrato documentado no campo `CompletionRequest.MaxTokens`.

- [ ] **Step 1: Document the zero contract on the field**

Em `internal/application/service/ai_provider.go:46`, adicionar o comentário inline:

```go
	MaxTokens    int            `json:"max_tokens"` // zero = use entity.DefaultMaxOutputTokens
```

- [ ] **Step 2: Run the compile/test probe**

Run: `go test ./internal/application/service -run '^TestBotCreate_DefaultMaxTokens$' -count=1`
Expected: PASS.

---

## Verificação final (controller, após todas as tasks)

- `go test ./... -count=1`
- `cd web/admin; npx tsc --noEmit --incremental false`
- `cd web/admin; npx playwright test e2e/bots-custom.spec.ts --reporter=list`
- `rg -n 'Padrão .64000.|padrão .1024. e teto .4096.' web/docs/docs/api/bots-e-ia.md`
- `rg -n 'Padrão 64000' web/docs/docs/painel/bots.md`
- Confirmar que os valores preservados continuam intactos (`/ai/complete` 1024/4096, escalonamento 200, intenção 256, sentimento 128, sonda 1/16, clamp 16, SDK PHP 1024) e que `docs/docs.go` não foi alterado.
