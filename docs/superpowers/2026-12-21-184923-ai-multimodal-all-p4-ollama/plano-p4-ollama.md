# Plano de Implementação — P4 Ollama: inferência multimodal (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** O adapter Ollama preenche `messages[i].images` (base64 por mensagem, sem prefixo `data:`) com as imagens dos anexos da mensagem atual, degrada localmente os tipos sem slot com `unsupported_media` (nota + log, sem GET), faz admissão de mídia antes do primeiro GET, retry texto-only único em 4xx e erros tipados sem corpo upstream, preservando o corpo texto-only byte-idêntico.

**Architecture:** `provider.go` delega a preparação ao contrato `mediamap` (`Prepare` + `SupportsOllama` + `NewBudget` + builder local `buildImagePart`) e monta `[]ChatMessage` sem alterar o wire texto-only (`ChatMessage.Images` já tem `omitempty`). `Complete` adquire `mediamap.DefaultAdmission` somente quando a mensagem atual tem anexos, mantém o release via `defer` até o fim do retry e executa no máximo uma reconstrução texto-only com `RetryEligible`/`LogRetryTextOnly`/`RetryAttachmentNote`. `client.go` tipifica o erro de status HTTP sem ler o corpo (`APIStatusError` com `HTTPStatus()`), troca o `http.Client` padrão por `egress.SameOriginRedirect` e sanitiza erros de transporte com `upstreamerr.Transport`.

**Tech Stack:** Go 1.26 (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/base64`, `encoding/json`, `internal/adapters/ai/mediamap` (F0 mergeada), `internal/egress`, `internal/adapters/ai/upstreamerr`, `internal/application/service`, `pkg/logger`, `golang.org/x/time/rate`, `golangci-lint` (`.golangci.yml`).

## Global Constraints

- Escopo **dentro:** `internal/adapters/ai/ollama/**` — `client.go` (erros tipados + redirect + wire), `provider.go` (mapeamento, admissão, retry), testes existentes atualizados e novos testes. **Fora:** `mediamap`/`openai` (consumidos, não alterados), use case/wiring, `cmd/server/main.go` (builders são da G), demais adapters, `web/admin/**` não rastreado.
- **Admissão:** `mediamap.DefaultAdmission.Acquire(ctx)` (limite 2, `Release` vinculado por `sync.Once`) antes do primeiro GET quando há anexos; mantida até o fim do retry; texto-only nunca adquire; `release` via `defer`.
- **Egress:** fetch de mídia consome `egress.Policy` com default restritivo (`AllowLocalEndpoints` default `false`); o switch de deployment `AllowLocalEndpoints` é encaminhado pelo builder da G (campo já existe em `service.ProviderEnvConfig.AllowLocalEndpoints`, `ai_credentials.go:53`).
- **Vazamento:** erros tipados sem texto/corpo upstream; POST sem redirect para host diferente do endpoint configurado; nenhum erro/log carrega URL, credencial, bytes ou ids não canônicos.
- **Limites preservados:** 64 MiB por mídia e agregado por direção (bytes brutos, `media.MaxMediaBytes` via `mediamap.Budget`); filename sempre sanitizado (`mediamap`/`media.SafeFilename`); logs só com `message_id` UUID canônico minúsculo (helpers do `mediamap`).
- **Texto-only preservado byte-idêntico:** sem anexos, `content` é string e `images` é omitido (`omitempty`).
- **Matriz m6 (P4):** `SupportsOllama` = apenas `kind == "image"`; áudio, vídeo, `document`, tipo desconhecido → degradação local + nota com motivo `unsupported_media` (prompt + log), sem GET. MIME de imagem fora dos suportados pelo modelo NÃO tem whitelist local: é enviado e a rejeição do provider segue o retry único.
- **Commits:** apenas pelo controller, um arquivo por task; atualizar o code graph (`code-review-graph update`, ou `build` se a branch divergir) antes de cada commit; implementador deixa alterações não commitadas.
- **Contratos reais pós-F0 (usar como fonte):** `mediamap.Prepare[T]`, `Budget`/`NewBudget`, `SupportsOllama`, `DefaultAdmission.Acquire(ctx) (func(), error)`, `RetryEligible(err, sentAttachments)`, `LogRetryTextOnly(req, status, sentAttachments)`, `RetryAttachmentNote`, `CombineTextNotes`, `FetchWithBudget`. `BuildChatAttachment` e shims `openai` foram removidos na revisão pós-execução da F0 — não usar.

---

## Estrutura de arquivos e responsabilidades

| Arquivo | Ação | Tasks | Responsabilidade |
|---|---|---|---|
| `internal/adapters/ai/ollama/client_test.go` | Modificar | 1 | Atualizar m4 (erro tipado sem corpo) + redirect policy (307/308 externos + mesma origem) + erro tipado de `CreateEmbedding` |
| `internal/adapters/ai/ollama/provider_test.go` | Modificar | 2 | Atualizar m4 no nível do provider (`Complete`/`Embed` sem corpo upstream e com status tipado) |
| `internal/adapters/ai/ollama/client.go` | Modificar | 3 | `APIStatusError` (`HTTPStatus()`), `CheckRedirect: egress.SameOriginRedirect`, erros de transporte via `upstreamerr.Transport`, não ler corpo em não-200 (`Chat` e `CreateEmbedding`) |
| `internal/adapters/ai/ollama/multimodal_test.go` | Criar | 4 | Novos testes: imagens no wire (1/várias, ordem, base64 sem `data:`, GET único, decodificação), texto-only byte-idêntico, matriz de degradação + log, egress restritivo, MIME de imagem sem whitelist, débito do tamanho real; helpers de servidor de mídia/chat usados pelas Tasks 6/7 |
| `internal/adapters/ai/ollama/provider.go` | Modificar | 5, 8 | Task 5: `AllowLocalEndpoints`/`policy`, `buildImagePart`, `buildMessages`, `Complete` com `Prepare` + `SupportsOllama`; Task 8: admissão (`DefaultAdmission`) + retry texto-only único (`RetryEligible`/`LogRetryTextOnly`/`RetryAttachmentNote`) |
| `internal/adapters/ai/ollama/provider_retry_test.go` | Criar | 6 | Matriz de retry (4xx com anexos → 1 retry texto-only com log; 4xx sem anexos/enviados, 5xx, ctx cancelado → sem retry; GETs não repetidos), resposta hostil sem vazamento (inclusive retry falho), log `ai_multimodal_retry_text_only` |
| `internal/adapters/ai/ollama/provider_admission_test.go` | Criar | 7 | Admissão: limite bloqueia antes do GET/POST com cancelamento via ctx, texto-only não adquire, release mantido através do retry e liberado ao final |

## Rastreabilidade requisitos → tasks

| Requisito/critério da spec P4 | Tasks |
|---|---|
| 1. Wire `/api/chat`: imagens em `messages[i].images` por mensagem, base64 sem `data:`, texto em `content` | 4, 5 |
| 2. Matriz de capacidade (m6): `SupportsOllama` só image; demais → `unsupported_media` em nota+log sem GET; MIME de imagem sem whitelist local | 4, 5 |
| 3. Admissão: `Acquire(ctx)` antes do primeiro GET, release `defer` até o fim do retry, texto-only não adquire | 7, 8 |
| 4. Erros tipados (M4 + m4): status HTTP sem corpo upstream; testes correspondentes atualizados | 1, 2, 3 |
| 5. Redirect de POST: bloquear redirect para host diferente do endpoint configurado | 1, 3 |
| 6. Representação texto-only preservada byte-idêntica (`images` omitido) | 4, 5 |
| Testes obrigatórios: imagens 1/várias/ordem/base64/GET único/débito real | 4, 5 |
| Testes obrigatórios: matriz de degradação áudio/vídeo/document/desconhecido + log sem GET | 4, 5 |
| Testes obrigatórios: regressão texto-only byte-idêntica | 4, 5 |
| Testes obrigatórios: matriz de retry + log + GETs não repetidos | 6, 8 |
| Testes obrigatórios: admissão (limite, cancelamento via ctx, texto-only intocado) | 7, 8 |
| Testes obrigatórios: respostas hostis ecoando mídia e redirects 307/308 externos sem vazamento de host/corpo | 1, 3, 6, 8 |
| Critérios de aceite: `go test ./internal/adapters/ai/ollama/... -count=1` verde; `golangci-lint run ./internal/adapters/ai/ollama/...` limpo; nenhum erro com corpo upstream | Gate final + Tasks 1–8 |

---

## Phase 1: Testes de regressão m4 e redirect (client/provider)

> **Execution:** non-blocking — level 1 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available; neither task writes a file the other writes, and both compile against the current code (as asserções falham por comportamento, não por símbolo inexistente).

### Task 1: Testes do client — erro tipado sem corpo, redirect policy e embedding

**Depends on:** [] — global numeric task IDs; `[]` if this task waits for nothing

**Files:**
- Modify: `internal/adapters/ai/ollama/client_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama -run 'TestClient_Chat_Error|TestClient_Chat_RedirectPolicy|TestClient_Chat_SanitizedErrors|TestClient_CreateEmbedding_ErrorTyped' -count=1` — expected to FAIL for the stated reasons: o erro atual de `Chat`/`CreateEmbedding` inclui o corpo bruto (não satisfaz `mediamap.StatusError` nem `"API error (404)"` exato), o `http.Client` padrão segue o redirect externo 307/308, e as rotas de criação/leitura/desserialização de `Chat` retornam texto cru (não `upstreamerr.Transport`/`upstreamerr.InvalidResponse`). O teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewClient`, `Client.Chat`, `Client.CreateEmbedding`, `mediamap.StatusError` (interface existente na F0), `httptest`.
- Produces: o contrato de comportamento do client exercitado pela Task 3 (`APIStatusError` com `HTTPStatus()` e texto `"API error (<status>)"` sem corpo; redirect externo bloqueado sem vazar host/credencial/corpo; redirect de mesma origem permitido; todas as rotas de erro de `Chat` — criação da requisição, `Do`, leitura e desserialização, inclusive HTTP 200 inválido — sanitizadas por `upstreamerr.Transport`/`upstreamerr.InvalidResponse`).

- [ ] **Step 1: Atualizar imports e `TestClient_Chat_Error`, e adicionar os novos testes em `client_test.go`**

Adicionar aos imports de `client_test.go`: `"strings"`, `"sync/atomic"` e `"github.com/msgfy/linktor/internal/adapters/ai/mediamap"`.

Substituir `TestClient_Chat_Error` por:

```go
func TestClient_Chat_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"model not found"}`))
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := client.Chat(context.Background(), &ChatRequest{
		Model:    "nonexistent",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, "API error (404)", err.Error())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.HTTPStatus())
	assert.NotContains(t, err.Error(), "model not found")
}
```

Adicionar ao final de `client_test.go`:

```go
func TestClient_Chat_RedirectPolicy(t *testing.T) {
	t.Run("rejeita_307_308_para_host_externo", func(t *testing.T) {
		var targetHits int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&targetHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()
		targetHost := strings.TrimPrefix(target.URL, "http://")

		for _, tc := range []struct {
			name   string
			status int
		}{
			{"307", http.StatusTemporaryRedirect},
			{"308", http.StatusPermanentRedirect},
		} {
			t.Run(tc.name, func(t *testing.T) {
				origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/tags" {
						w.Header().Set("Content-Type", "application/json")
						json.NewEncoder(w).Encode(TagsResponse{})
						return
					}
					w.Header().Set("Location", target.URL+"/stolen")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(`{"error":"redirect-hostile-body"}`))
				}))
				defer origin.Close()

				client := NewClient(&ClientConfig{BaseURL: origin.URL, APIKey: "sk-v6o4-secret"})
				time.Sleep(20 * time.Millisecond)

				resp, err := client.Chat(context.Background(), &ChatRequest{
					Model:    "llama3.1:8b",
					Messages: []ChatMessage{{Role: "user", Content: "hi"}},
				})
				assert.Nil(t, resp)
				require.Error(t, err)
				assert.Zero(t, atomic.LoadInt32(&targetHits), "redirect target must not receive the request")
				var diag interface{ SanitizedUpstreamDiagnostic() string }
				require.ErrorAs(t, err, &diag)
				assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
				for _, forbidden := range []string{
					targetHost, "sk-v6o4-secret", "redirect-hostile-body", "stolen",
				} {
					assert.NotContains(t, err.Error(), forbidden)
					assert.NotContains(t, diag.SanitizedUpstreamDiagnostic(), forbidden)
				}
			})
		}
	})

	t.Run("permite_redirect_de_mesma_origem", func(t *testing.T) {
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/tags":
				json.NewEncoder(w).Encode(TagsResponse{})
			case "/chat":
				http.Redirect(w, r, "/chat2", http.StatusTemporaryRedirect)
			case "/chat2":
				json.NewEncoder(w).Encode(ChatResponse{
					Model: "llama3.1:8b", Done: true,
					Message: ChatMessage{Role: "assistant", Content: "ok"},
				})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer origin.Close()

		client := NewClient(&ClientConfig{BaseURL: origin.URL})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "llama3.1:8b",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, "ok", resp.Message.Content)
	})
}

func TestClient_CreateEmbedding_ErrorTyped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"embedding upstream secret"}`))
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	resp, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{
		Model:  "nomic-embed-text",
		Prompt: "test text",
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, "API error (400)", err.Error())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
	assert.NotContains(t, err.Error(), "embedding upstream secret")
}

func TestClient_Chat_SanitizedErrors(t *testing.T) {
	t.Run("criacao_da_requisicao", func(t *testing.T) {
		client := NewClient(&ClientConfig{BaseURL: "http://v6o4-create-secret\x7fapi"})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "transport error", err.Error())
		var diag interface{ SanitizedUpstreamDiagnostic() string }
		require.ErrorAs(t, err, &diag)
		assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
		assert.NotContains(t, err.Error(), "v6o4-create-secret")
	})

	t.Run("leitura_da_resposta", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tags" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(TagsResponse{})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"model":"v6o4-read-secret"`))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, hijackErr := hj.Hijack()
				if hijackErr == nil {
					_ = conn.Close()
				}
			}
		}))
		defer server.Close()

		client := NewClient(&ClientConfig{BaseURL: server.URL})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "transport error", err.Error())
		var diag interface{ SanitizedUpstreamDiagnostic() string }
		require.ErrorAs(t, err, &diag)
		assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
		assert.NotContains(t, err.Error(), "v6o4-read-secret")
	})

	t.Run("desserializacao_com_200_e_payload_invalido", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tags" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(TagsResponse{})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"m","message":{"role":"assistant","content":"ok"},"done":true,"eval_count":9999999999999999999999999999}`))
		}))
		defer server.Close()

		client := NewClient(&ClientConfig{BaseURL: server.URL})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "invalid response from gateway", err.Error())
		var diag interface{ SanitizedUpstreamDiagnostic() string }
		require.ErrorAs(t, err, &diag)
		assert.Equal(t, "invalid response from gateway", diag.SanitizedUpstreamDiagnostic())
		for _, forbidden := range []string{"9999999999999999999999999999", "eval_count", "cannot unmarshal"} {
			assert.NotContains(t, err.Error(), forbidden)
		}
	})
}
```

- [ ] **Step 2: Rodar os testes e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/ollama -run 'TestClient_Chat_Error|TestClient_Chat_RedirectPolicy|TestClient_Chat_SanitizedErrors|TestClient_CreateEmbedding_ErrorTyped' -count=1`
Expected: FAIL — `TestClient_Chat_Error`/`TestClient_CreateEmbedding_ErrorTyped` falham porque o erro atual é `API error (404): {"error":"model not found"}` (não é `mediamap.StatusError` e contém o corpo); `TestClient_Chat_RedirectPolicy` falha porque o redirect externo 307/308 é seguido (o alvo é atingido e/ou o erro vaza o host); `TestClient_Chat_SanitizedErrors` falha porque criação/leitura/desserialização retornam `create request: parse ...`, `read response: ...` e `unmarshal response: json: cannot unmarshal number ...` crus (contendo o valor/baseURL upstream) em vez de `"transport error"`/`"invalid response from gateway"`.

### Task 2: Atualizar testes do provider (m4)

**Depends on:** [] — global numeric task IDs; `[]` if this task waits for nothing

**Files:**
- Modify: `internal/adapters/ai/ollama/provider_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama -run 'TestProvider_Complete_Error|TestProvider_Embed_Error' -count=1` — expected to FAIL: o corpo upstream ainda aparece no erro e o erro não satisfaz `mediamap.StatusError`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `Provider.Complete`, `Provider.Embed`, `mediamap.StatusError`.
- Produces: asserções m4 no nível do provider (status tipado; ausência de `"model not loaded"`/`"model not found"` no texto do erro).

- [ ] **Step 1: Editar `provider_test.go`**

Adicionar aos imports: `"github.com/msgfy/linktor/internal/adapters/ai/mediamap"`.

Em `TestProvider_Complete_Error`, substituir as asserções finais por:

```go
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ollama completion failed")
	assert.Contains(t, err.Error(), "API error (500)")
	assert.NotContains(t, err.Error(), "model not loaded")
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusInternalServerError, statusErr.HTTPStatus())
```

Em `TestProvider_Embed_Error`, substituir as asserções finais por:

```go
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ollama embedding failed")
	assert.Contains(t, err.Error(), "API error (400)")
	assert.NotContains(t, err.Error(), "model not found")
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
```

- [ ] **Step 2: Rodar os testes e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/ollama -run 'TestProvider_Complete_Error|TestProvider_Embed_Error' -count=1`
Expected: FAIL — os erros atuais contêm o corpo upstream e não implementam `mediamap.StatusError`.

## Phase 2: Implementação do client (erros tipados + redirect)

> **Execution:** non-blocking — level 2 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks (Tasks 1 e 2) are approved and committed and its file is free.

### Task 3: `APIStatusError`, redirect de mesma origem e transporte sanitizado

**Depends on:** [1, 2]

**Files:**
- Modify: `internal/adapters/ai/ollama/client.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama/... -count=1` — expected PASS (Tasks 1 e 2 verdes; demais testes do pacote continuam verdes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes das Tasks 1 e 2; `egress.SameOriginRedirect`, `upstreamerr.Transport`, `upstreamerr.InvalidResponse` (todos existentes; `upstreamerr` não é alterado).
- Produces: `APIStatusError{StatusCode int}` com `Error() string` (`API error (<status>)`) e `HTTPStatus() int`; `NewClient` com `CheckRedirect: egress.SameOriginRedirect`; `Chat` e `CreateEmbedding` com todas as rotas de erro sanitizadas — criação da requisição, `Do` e leitura retornam `upstreamerr.Transport(err)` (`"transport error"`, causa preservada via `Unwrap`), desserialização (inclusive HTTP 200 com payload inválido) retorna `upstreamerr.InvalidResponse(err)` (`"invalid response from gateway"`), e não-200 retorna `*APIStatusError` sem ler o corpo; rate limiter e `json.Marshal` do request permanecem inalterados.

- [ ] **Step 1: Adicionar `APIStatusError` e configurar o redirect**

Em `client.go`, após `ClientConfig` (antes de `NewClient`), adicionar:

```go
// APIStatusError reports an Ollama failure by HTTP status only: the response
// body is never read or included, so no upstream content travels with it.
// HTTPStatus implements mediamap.StatusError so RetryEligible classifies it.
type APIStatusError struct {
	StatusCode int
}

func (e *APIStatusError) Error() string {
	return fmt.Sprintf("API error (%d)", e.StatusCode)
}

func (e *APIStatusError) HTTPStatus() int { return e.StatusCode }
```

Em `NewClient`, substituir a construção de `client` por:

```go
	client := &Client{
		httpClient: &http.Client{
			Timeout:       timeout,
			CheckRedirect: egress.SameOriginRedirect,
		},
		baseURL:     baseURL,
		apiKey:      egress.NormalizeAPIKey(config.APIKey),
		rateLimiter: rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
	}
```

- [ ] **Step 2: Sanitizar todas as rotas de erro de `Chat` e tipificar o não-200**

Em `Client.Chat`, manter `rateLimiter.Wait`, `json.Marshal(req)` e `json.Marshal` de erro como estão (erros internos, não contêm payload upstream), e substituir do `http.NewRequestWithContext` até o `json.Unmarshal` por:

```go
	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/chat", bytes.NewReader(body))
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.setAuthHeader(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &APIStatusError{StatusCode: resp.StatusCode}
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}

	var result ChatResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, upstreamerr.InvalidResponse(err)
	}

	return &result, nil
```

- [ ] **Step 3: Aplicar a mesma sanitização em `CreateEmbedding`**

Em `Client.CreateEmbedding`, manter `rateLimiter.Wait` e `json.Marshal` do request/erro como estão, e substituir do `http.NewRequestWithContext` até o `json.Unmarshal` por:

```go
	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.setAuthHeader(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &APIStatusError{StatusCode: resp.StatusCode}
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}

	var result EmbeddingResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, upstreamerr.InvalidResponse(err)
	}

	return &result, nil
```

(O `API error (%d): %s` de `CreateEmbedding` também carrega corpo upstream hoje; a spec exige que nenhum erro resultante carregue corpo upstream. `ListModels` já usa `upstreamerr.Transport`/`InvalidResponse` e permanece intocado.)

- [ ] **Step 4: Rodar a suíte do pacote**

Run: `go test ./internal/adapters/ai/ollama/... -count=1`
Expected: PASS.

## Phase 3: Testes de mapeamento multimodal

> **Execution:** non-blocking — level 3 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency task is approved and committed and its file is free.

### Task 4: Testes de wire imagens, texto-only, degradação, egress e débito

**Depends on:** [3]

**Files:**
- Create: `internal/adapters/ai/ollama/multimodal_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama -run 'TestProvider_MultimodalImages|TestProvider_ImageMIMENotWhitelistedLocally|TestProvider_TextOnlyBodyUnchanged|TestProvider_UnsupportedMediaDegradesLocally|TestOllamaDegradedLog|TestProvider_MediaFetchRespectsEgressPolicy|TestOllamaImagePartBudgetDebitsRealSize' -count=1` — expected to FAIL to build (`undefined: AllowLocalEndpoints`, `undefined: buildImagePart`) até a Task 5; o teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `Provider.Complete`, `ProviderConfig{BaseURL, AllowLocalEndpoints}`, `buildImagePart(service.MediaAttachment, []byte, string) (string, int, string)` (criado na Task 5), `mediamap.Prepare`, `mediamap.SupportsOllama`, `mediamap.Budget`.
- Produces: testes e helpers de pacote usados pelas Tasks 6 e 7 (`newOllamaMediaServer`, `newOllamaChatServer`, `newTestOllamaProvider`, `ollamaImageAtt`, `decodeOllamaRequest`, `ollamaTestChatOK`).

- [ ] **Step 1: Criar `multimodal_test.go` com o conteúdo completo**

```go
package ollama

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/logger"
)

const ollamaTestChatOK = `{"model":"llama3.1:8b","message":{"role":"assistant","content":"ok"},"done":true,"prompt_eval_count":10,"eval_count":5}`

// ollamaMediaServer serves fixed media payloads and counts GETs per path.
type ollamaMediaServer struct {
	mu   sync.Mutex
	gets map[string]int
	srv  *httptest.Server
}

func newOllamaMediaServer(t *testing.T, payloads map[string][]byte) *ollamaMediaServer {
	t.Helper()
	m := &ollamaMediaServer{gets: map[string]int{}}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.gets[r.URL.Path]++
		m.mu.Unlock()
		body, ok := payloads[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *ollamaMediaServer) count(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gets[path]
}

func (m *ollamaMediaServer) total() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	total := 0
	for _, n := range m.gets {
		total += n
	}
	return total
}

// ollamaChatServer answers /tags for the background availability check and
// records every POST /chat body; statuses/replies are indexed by attempt with
// the last entry repeating.
type ollamaChatServer struct {
	mu       sync.Mutex
	bodies   []string
	statuses []int
	replies  []string
	srv      *httptest.Server
}

func newOllamaChatServer(t *testing.T, statuses []int, replies []string) *ollamaChatServer {
	t.Helper()
	s := &ollamaChatServer{statuses: statuses, replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tags":
			_ = json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
		case "/chat":
			raw, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			index := len(s.bodies)
			s.bodies = append(s.bodies, string(raw))
			status := http.StatusOK
			if len(s.statuses) > 0 {
				i := index
				if i >= len(s.statuses) {
					i = len(s.statuses) - 1
				}
				status = s.statuses[i]
			}
			reply := ollamaTestChatOK
			if len(s.replies) > 0 {
				i := index
				if i >= len(s.replies) {
					i = len(s.replies) - 1
				}
				reply = s.replies[i]
			}
			s.mu.Unlock()
			if status != http.StatusOK {
				w.WriteHeader(status)
			}
			_, _ = io.WriteString(w, reply)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ollamaChatServer) posts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bodies...)
}

func newTestOllamaProvider(baseURL string, allowLocal bool) *Provider {
	return NewProvider(&ProviderConfig{
		BaseURL:             baseURL,
		AllowLocalEndpoints: allowLocal,
		RateLimit:           100000,
	})
}

func ollamaImageAtt(url, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: name, URL: url}
}

func decodeOllamaRequest(t *testing.T, body string) ChatRequest {
	t.Helper()
	var req ChatRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	return req
}

func TestProvider_MultimodalImages(t *testing.T) {
	pngA := []byte("\x89PNG\r\n\x1a\nollama-a")
	pngB := []byte("\x89PNG\r\n\x1a\nollama-b")

	t.Run("uma_imagem", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": pngA})
		api := newOllamaChatServer(t, nil, nil)
		p := newTestOllamaProvider(api.srv.URL, true)

		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
			}},
		})
		require.NoError(t, err)
		posts := api.posts()
		require.Len(t, posts, 1)
		req := decodeOllamaRequest(t, posts[0])
		require.Len(t, req.Messages, 1)
		assert.Equal(t, "olha", req.Messages[0].Content)
		require.Len(t, req.Messages[0].Images, 1)
		assert.False(t, strings.HasPrefix(req.Messages[0].Images[0], "data:"), "sem prefixo data:")
		decoded, err := base64.StdEncoding.DecodeString(req.Messages[0].Images[0])
		require.NoError(t, err)
		assert.Equal(t, pngA, decoded)
		assert.Equal(t, 1, media.count("/a.png"))
		assert.Equal(t, 1, media.total())
	})

	t.Run("varias_imagens_ordem_preservada", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": pngA, "/b.png": pngB})
		api := newOllamaChatServer(t, nil, nil)
		p := newTestOllamaProvider(api.srv.URL, true)

		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			SystemPrompt: "seja breve",
			Messages: []service.Message{
				{Role: "assistant", Content: "historico"},
				{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{
					ollamaImageAtt(media.srv.URL+"/a.png", "a.png"),
					ollamaImageAtt(media.srv.URL+"/b.png", "b.png"),
				}},
			},
		})
		require.NoError(t, err)
		req := decodeOllamaRequest(t, api.posts()[0])
		require.Len(t, req.Messages, 3)
		assert.Equal(t, "system", req.Messages[0].Role)
		assert.Equal(t, "seja breve", req.Messages[0].Content)
		assert.Empty(t, req.Messages[0].Images)
		assert.Equal(t, "assistant", req.Messages[1].Role)
		assert.Equal(t, "historico", req.Messages[1].Content)
		assert.Empty(t, req.Messages[1].Images)
		assert.Equal(t, "user", req.Messages[2].Role)
		assert.Equal(t, "olha", req.Messages[2].Content)
		require.Len(t, req.Messages[2].Images, 2)
		assert.Equal(t, base64.StdEncoding.EncodeToString(pngA), req.Messages[2].Images[0])
		assert.Equal(t, base64.StdEncoding.EncodeToString(pngB), req.Messages[2].Images[1])
		for _, img := range req.Messages[2].Images {
			assert.False(t, strings.HasPrefix(img, "data:"), "sem prefixo data:")
		}
		assert.Equal(t, 1, media.count("/a.png"))
		assert.Equal(t, 1, media.count("/b.png"))
		assert.Equal(t, 2, media.total())
	})
}

func TestProvider_ImageMIMENotWhitelistedLocally(t *testing.T) {
	payload := []byte("BM-not-in-any-list")
	media := newOllamaMediaServer(t, map[string][]byte{"/x.bmp": payload})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, true)

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "oi",
			Attachments: []service.MediaAttachment{{
				Type: "image", MimeType: "image/bmp", Filename: "x.bmp",
				URL: media.srv.URL + "/x.bmp",
			}},
		}},
	})
	require.NoError(t, err)
	req := decodeOllamaRequest(t, api.posts()[0])
	require.Len(t, req.Messages, 1)
	assert.Equal(t, "oi", req.Messages[0].Content)
	require.Len(t, req.Messages[0].Images, 1)
	decoded, err := base64.StdEncoding.DecodeString(req.Messages[0].Images[0])
	require.NoError(t, err)
	assert.Equal(t, payload, decoded)
	assert.Equal(t, 1, media.total(), "imagem fora de whitelist local vai ao provider e ao GET")
}

func TestProvider_TextOnlyBodyUnchanged(t *testing.T) {
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, false)

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	posts := api.posts()
	require.Len(t, posts, 1)
	want := `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":false,"options":{"temperature":0.5,"num_predict":10}}`
	assert.Equal(t, want, posts[0], "corpo texto-only deve permanecer byte-idêntico")
	assert.NotContains(t, posts[0], `"images"`)
}

func TestProvider_UnsupportedMediaDegradesLocally(t *testing.T) {
	cases := []struct {
		name     string
		attType  string
		mime     string
		filename string
		kindNote string
	}{
		{"audio", "audio", "audio/wav", "a.wav", "audio"},
		{"video", "video", "video/mp4", "v.mp4", "video"},
		{"document", "document", "application/pdf", "d.pdf", "document"},
		{"desconhecido", "sticker", "image/png", "s.png", "desconhecido"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			media := newOllamaMediaServer(t, map[string][]byte{"/x": []byte("x")})
			api := newOllamaChatServer(t, nil, nil)
			p := newTestOllamaProvider(api.srv.URL, true)

			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model: "m", MaxTokens: 10, Temperature: 0.5,
				MessageID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8",
				Messages: []service.Message{{
					Role: "user", Content: "oi",
					Attachments: []service.MediaAttachment{{
						Type: tc.attType, MimeType: tc.mime, Filename: tc.filename,
						URL: media.srv.URL + "/x",
					}},
				}},
			})
			require.NoError(t, err)
			post := api.posts()[0]
			req := decodeOllamaRequest(t, post)
			require.Len(t, req.Messages, 1)
			wantNote := "oi\n[Anexo " + tc.kindNote + ` "` + tc.filename + `" não enviado ao modelo: tipo não suportado pelo provedor.]`
			assert.Equal(t, wantNote, req.Messages[0].Content)
			assert.Empty(t, req.Messages[0].Images)
			assert.NotContains(t, post, `"images"`)
			assert.Zero(t, media.total(), "tipo não suportado não pode fazer GET")
		})
	}
}

func TestOllamaDegradedLog(t *testing.T) {
	type logCase struct {
		name      string
		messageID string
		attType   string
		mime      string
		filename  string
		wantType  string // "" = campo type deve estar ausente no log
	}
	cases := []logCase{
		{"audio", "6ba7b810-9dad-11d1-80b4-00c04fd430c8", "audio", "audio/wav", "a.wav", "audio"},
		{"video", "6ba7b810-9dad-11d1-80b4-00c04fd430c9", "video", "video/mp4", "v.mp4", "video"},
		{"document", "6ba7b810-9dad-11d1-80b4-00c04fd430d0", "document", "application/pdf", "d.pdf", "document"},
		{"desconhecido", "6ba7b810-9dad-11d1-80b4-00c04fd430d1", "sticker", "image/png", "s.png", ""},
	}

	if os.Getenv("OLLAMA_DEGRADE_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOllamaDegradedLog$")
		cmd.Env = append(os.Environ(), "OLLAMA_DEGRADE_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		entries := map[string]map[string]any{}
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
			if entry["msg"] != "ai_attachment_degraded" {
				continue
			}
			msgID, _ := entry["message_id"].(string)
			entries[msgID] = entry
		}
		for _, tc := range cases {
			entry, ok := entries[tc.messageID]
			require.True(t, ok, "log ausente para %s: %s", tc.name, text)
			assert.Equal(t, "unsupported_media", entry["reason"], tc.name)
			if tc.wantType == "" {
				_, hasType := entry["type"]
				assert.False(t, hasType, "tipo desconhecido não pode emitir o campo type")
			} else {
				assert.Equal(t, tc.wantType, entry["type"], tc.name)
			}
			_, hasConversation := entry["conversation_id"]
			assert.False(t, hasConversation)
			_, hasAttachment := entry["attachment_id"]
			assert.False(t, hasAttachment)
		}
		for _, forbidden := range []string{
			"6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			"6ba7b812-9dad-11d1-80b4-00c04fd430c8",
			"v6o4_signed", "cdn.v6o4.example", "https://",
			"audio/wav", "video/mp4", "application/pdf", "image/png",
			"a.wav", "v.mp4", "d.pdf", "s.png",
			"attachment_id", "conversation_id",
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, false)
	for _, tc := range cases {
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			MessageID:      tc.messageID,
			ConversationID: "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			Messages: []service.Message{{
				Role: "user", Content: "oi",
				Attachments: []service.MediaAttachment{{
					ID:       "6ba7b812-9dad-11d1-80b4-00c04fd430c8",
					Type:     tc.attType,
					MimeType: tc.mime,
					Filename: tc.filename,
					URL:      "https://cdn.v6o4.example/" + tc.filename + "?sig=v6o4_signed",
				}},
			}},
		})
		require.NoError(t, err)
	}
}

func TestProvider_MediaFetchRespectsEgressPolicy(t *testing.T) {
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": []byte("\x89PNG\r\n\x1a\neg")})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, false) // default restritivo

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "oi",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
		}},
	})
	require.NoError(t, err)
	post := api.posts()[0]
	req := decodeOllamaRequest(t, post)
	require.Len(t, req.Messages, 1)
	assert.Contains(t, req.Messages[0].Content, "falha ao obter o arquivo")
	assert.Empty(t, req.Messages[0].Images)
	assert.NotContains(t, post, `"images"`)
	assert.Zero(t, media.total(), "default restritivo bloqueia loopback antes do GET")
}

func TestOllamaImagePartBudgetDebitsRealSize(t *testing.T) {
	payloadA := []byte("0123456789")
	payloadB := []byte("abcdefghij")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payloadA, "/b.png": payloadB})
	atts := []service.MediaAttachment{
		ollamaImageAtt(media.srv.URL+"/a.png", "a.png"),
		ollamaImageAtt(media.srv.URL+"/b.png", "b.png"),
	}

	part, cost, reason := buildImagePart(service.MediaAttachment{}, payloadA, "image/png")
	require.Empty(t, reason)
	assert.Equal(t, len(payloadA), cost, "débito é o tamanho real do anexo")
	assert.Equal(t, base64.StdEncoding.EncodeToString(payloadA), part)

	budget := &mediamap.Budget{Remaining: len(payloadA) + len(payloadB) - 1}
	prepared, err := mediamap.Prepare(context.Background(), &service.CompletionRequest{}, atts, budget,
		egress.Policy{AllowLocal: true}, mediamap.SupportsOllama, buildImagePart)
	require.NoError(t, err)
	require.Len(t, prepared.Parts, 1)
	assert.Equal(t, base64.StdEncoding.EncodeToString(payloadA), prepared.Parts[0])
	require.Len(t, prepared.Notes, 1)
	assert.Contains(t, prepared.Notes[0], "tamanho acima do limite")
	assert.Equal(t, len(payloadB)-1, budget.Remaining)
	assert.Equal(t, budget.Remaining, prepared.Remaining)
	assert.Equal(t, 1, media.count("/b.png"), "segundo anexo faz GET e excede o saldo restante")
}
```

- [ ] **Step 2: Rodar os testes e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/ollama -run 'TestProvider_MultimodalImages|TestProvider_ImageMIMENotWhitelistedLocally|TestProvider_TextOnlyBodyUnchanged|TestProvider_UnsupportedMediaDegradesLocally|TestOllamaDegradedLog|TestProvider_MediaFetchRespectsEgressPolicy|TestOllamaImagePartBudgetDebitsRealSize' -count=1`
Expected: FAIL to build — `ProviderConfig` não tem `AllowLocalEndpoints` e `buildImagePart` não existe.

## Phase 4: Implementação do mapeamento multimodal

> **Execution:** non-blocking — level 4 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency task is approved and committed and its file is free.

### Task 5: `ProviderConfig.AllowLocalEndpoints`, `buildImagePart`, `buildMessages` e `Complete` via `Prepare`

**Depends on:** [4]

**Files:**
- Modify: `internal/adapters/ai/ollama/provider.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama/... -count=1` — expected PASS (todos os testes das Tasks 1–4 verdes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 4; `mediamap.Prepare`, `mediamap.NewBudget`, `mediamap.SupportsOllama`, `mediamap.CombineTextNotes`, `egress.Policy`.
- Produces:
  - `ProviderConfig.AllowLocalEndpoints bool` (default `false` = restritivo);
  - `Provider.policy egress.Policy`;
  - `buildImagePart(att service.MediaAttachment, data []byte, mimeType string) (string, int, string)` — base64 padrão sem `data:`, custo `len(data)`, reason vazio;
  - `buildMessages(req *service.CompletionRequest, images, notes []string) []ChatMessage` — system primeiro, histórico intacto, só a última mensagem recebe imagens e `CombineTextNotes(conteúdo, notas)` quando há imagens ou notas;
  - `Complete` chama `mediamap.Prepare(ctx, req, atts, mediamap.NewBudget(), p.policy, mediamap.SupportsOllama, buildImagePart)` somente quando a última mensagem tem anexos.

- [ ] **Step 1: Ajustar imports, campos e `NewProvider`**

Imports de `provider.go` passam a incluir `"encoding/base64"`, `"github.com/msgfy/linktor/internal/adapters/ai/mediamap"` e `"github.com/msgfy/linktor/internal/egress"`.

Em `Provider`:

```go
type Provider struct {
	client         *Client
	defaultModel   string
	embeddingModel string
	policy         egress.Policy
}
```

Em `ProviderConfig`, adicionar:

```go
	AllowLocalEndpoints bool
```

Em `NewProvider`, no literal de retorno, adicionar:

```go
		policy:         egress.Policy{AllowLocal: config.AllowLocalEndpoints},
```

- [ ] **Step 2: Adicionar `buildImagePart` e `buildMessages`**

Adicionar em `provider.go` (antes de `Complete`):

```go
// buildImagePart encodes one fetched image for Ollama's wire: standard base64
// with no data: prefix. The budget debit is the raw byte length.
func buildImagePart(_ service.MediaAttachment, data []byte, _ string) (string, int, string) {
	return base64.StdEncoding.EncodeToString(data), len(data), ""
}

// buildMessages maps req onto Ollama messages: the system prompt comes first,
// history keeps role and content untouched, and only the current (last) message
// carries the images and the combined text + notes. With no images and no notes
// the result is byte-identical to the historical text-only mapping (a nil
// Images slice is omitted by omitempty).
func buildMessages(req *service.CompletionRequest, images, notes []string) []ChatMessage {
	msgs := make([]ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, ChatMessage{Role: "system", Content: req.SystemPrompt})
	}
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		cm := ChatMessage{Role: msg.Role, Content: msg.Content}
		if i == last && (len(images) > 0 || len(notes) > 0) {
			cm.Content = mediamap.CombineTextNotes(msg.Content, notes)
			cm.Images = images
		}
		msgs = append(msgs, cm)
	}
	return msgs
}
```

- [ ] **Step 3: Substituir `Complete` pela versão que delega ao `Prepare` (sem admissão/retry ainda)**

```go
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	// Determine model to use
	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	// Set defaults
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}

	temperature := req.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	// Only the current (last) message maps attachments; history keeps text.
	var atts []service.MediaAttachment
	if n := len(req.Messages); n > 0 {
		atts = req.Messages[n-1].Attachments
	}
	var images, notes []string
	if len(atts) > 0 {
		prepared, err := mediamap.Prepare(ctx, req, atts, mediamap.NewBudget(),
			p.policy, mediamap.SupportsOllama, buildImagePart)
		if err != nil {
			return nil, fmt.Errorf("Ollama completion failed: %w", err)
		}
		images = prepared.Parts
		notes = prepared.Notes
	}

	// Build request
	chatReq := &ChatRequest{
		Model:    model,
		Messages: buildMessages(req, images, notes),
		Options: &Options{
			Temperature: temperature,
			NumPredict:  maxTokens,
		},
	}

	// Call Ollama API
	resp, err := p.client.Chat(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("Ollama completion failed: %w", err)
	}

	latencyMs := time.Since(startTime).Milliseconds()

	// Determine finish reason
	finishReason := "stop"
	if resp.EvalCount >= maxTokens {
		finishReason = "length"
	}

	return &service.CompletionResponse{
		Content:      resp.Message.Content,
		Model:        resp.Model,
		TokensUsed:   resp.PromptEvalCount + resp.EvalCount,
		PromptTokens: resp.PromptEvalCount,
		CompTokens:   resp.EvalCount,
		FinishReason: finishReason,
		LatencyMs:    latencyMs,
	}, nil
}
```

- [ ] **Step 4: Rodar a suíte do pacote**

Run: `go test ./internal/adapters/ai/ollama/... -count=1`
Expected: PASS.

## Phase 5: Testes de retry e admissão

> **Execution:** non-blocking — level 5 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available; both depend only on Task 5 and write different files.

### Task 6: Testes da matriz de retry e respostas hostis

**Depends on:** [5]

**Files:**
- Create: `internal/adapters/ai/ollama/provider_retry_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama -run 'TestProvider_RetryTextOnly|TestProvider_RetryFailureDoesNotLeakUpstream|TestOllamaRetryLog' -count=1` — expected to FAIL: hoje 4xx com anexos não faz retry (`posts` fica em 1) e o log `ai_multimodal_retry_text_only` não é emitido.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers e `TestProvider` da Task 4 (`newOllamaMediaServer`, `newOllamaChatServer`, `newTestOllamaProvider`, `ollamaImageAtt`, `decodeOllamaRequest`), `ChatRequest`/`ChatMessage`, `mediamap.StatusError`, `Provider`/`Client` (campos `client.httpClient`, `client.baseURL`, `client.rateLimiter`, `policy`, `defaultModel`).
- Produces: matriz de retry texto-only e teste de log/segredo; `roundTripFunc` local ao arquivo.

- [ ] **Step 1: Criar `provider_retry_test.go` com o conteúdo completo**

```go
package ollama

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/logger"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProvider_RetryTextOnly(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nretry-image")
	b64 := base64.StdEncoding.EncodeToString(payload)

	t.Run("4xx_com_anexos_faz_um_retry_texto_only", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusOK}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)

		resp, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		posts := api.posts()
		require.Len(t, posts, 2, "4xx com anexo enviado faz exatamente um retry")

		first := decodeOllamaRequest(t, posts[0])
		require.Len(t, first.Messages, 1)
		assert.Equal(t, "ola", first.Messages[0].Content)
		require.Len(t, first.Messages[0].Images, 1)
		assert.Equal(t, b64, first.Messages[0].Images[0])

		second := decodeOllamaRequest(t, posts[1])
		require.Len(t, second.Messages, 1)
		assert.Equal(t, "ola\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]", second.Messages[0].Content)
		assert.Empty(t, second.Messages[0].Images)
		assert.NotContains(t, posts[1], `"images"`)
		assert.Equal(t, 1, media.total(), "GET não se repete no retry")
	})

	t.Run("4xx_preserva_nota_de_degradacao_no_retry", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusOK}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		audio := service.MediaAttachment{
			Type: "audio", MimeType: "audio/wav", Filename: "a.wav",
			URL: media.srv.URL + "/a.wav",
		}

		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{
					ollamaImageAtt(media.srv.URL+"/a.png", "foto.png"),
					audio,
				},
			}},
		})
		require.NoError(t, err)
		posts := api.posts()
		require.Len(t, posts, 2)
		first := decodeOllamaRequest(t, posts[0])
		assert.Equal(t, "ola\n[Anexo audio \"a.wav\" não enviado ao modelo: tipo não suportado pelo provedor.]", first.Messages[0].Content)
		require.Len(t, first.Messages[0].Images, 1)
		second := decodeOllamaRequest(t, posts[1])
		assert.Equal(t, "ola\n[Anexo audio \"a.wav\" não enviado ao modelo: tipo não suportado pelo provedor.]\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]", second.Messages[0].Content)
		assert.Empty(t, second.Messages[0].Images)
		assert.Equal(t, 1, media.total(), "só a imagem faz GET; retry não repete GET")
	})

	t.Run("4xx_sem_anexos_nao_repete", func(t *testing.T) {
		api := newOllamaChatServer(t, []int{http.StatusBadRequest}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.Error(t, err)
		assert.Len(t, api.posts(), 1)
	})

	t.Run("5xx_com_anexos_nao_repete", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		api := newOllamaChatServer(t, []int{http.StatusInternalServerError}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		require.Error(t, err)
		assert.Len(t, api.posts(), 1)
		assert.Equal(t, 1, media.total())
	})

	t.Run("4xx_sem_anexos_enviados_nao_repete", func(t *testing.T) {
		api := newOllamaChatServer(t, []int{http.StatusBadRequest}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{{
					Type: "audio", MimeType: "audio/wav", Filename: "a.wav",
					URL: "https://cdn.v6o4.example/a.wav",
				}},
			}},
		})
		require.Error(t, err)
		assert.Len(t, api.posts(), 1, "todos degradados: nenhum anexo enviado, sem retry")
	})

	t.Run("ctx_cancelado_nao_repete", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		p := &Provider{
			client: &Client{
				httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					cancel()
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"error":"rejected"}`)),
						Request:    r,
					}, nil
				})},
				baseURL:     "http://ollama.invalid",
				rateLimiter: rate.NewLimiter(rate.Inf, 1),
			},
			policy:       egress.Policy{AllowLocal: true},
			defaultModel: "m",
		}

		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		require.Error(t, err)
		assert.Equal(t, 1, calls, "ctx cancelado não pode tentar o retry")
		var statusErr mediamap.StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
		assert.Contains(t, err.Error(), "API error (400)")
	})
}

func TestProvider_RetryFailureDoesNotLeakUpstream(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nhostile-media")
	b64 := base64.StdEncoding.EncodeToString(payload)
	const secret = "sk-v6o4-upstream-secret"
	hostile := `{"error":"echo ` + secret + ` ` + b64 + ` data:image/png;base64,` + b64 + `"}`
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusBadGateway}, []string{hostile, hostile})
	p := newTestOllamaProvider(api.srv.URL, true)

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
		}},
	})
	require.Error(t, err)
	require.Len(t, api.posts(), 2, "o retry falho acontece uma vez e não repete de novo")
	for _, forbidden := range []string{secret, b64, "data:image", "echo"} {
		assert.NotContains(t, err.Error(), forbidden)
	}
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadGateway, statusErr.HTTPStatus())
}

func TestOllamaRetryLog(t *testing.T) {
	const messageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	if os.Getenv("OLLAMA_RETRY_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOllamaRetryLog$")
		cmd.Env = append(os.Environ(), "OLLAMA_RETRY_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		for _, field := range []string{
			`"msg":"ai_multimodal_retry_text_only"`,
			`"status":400`,
			`"attachment_count":1`,
			`"message_id":"` + messageID + `"`,
		} {
			assert.Contains(t, text, field)
		}
		for _, forbidden := range []string{
			"6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			"6ba7b812-9dad-11d1-80b4-00c04fd430c8",
			"v6o4_signed", "http://", "127.0.0.1", "foto.png",
			"v6o4_media_bytes", "djZvNF9tZWRpYV9ieXRlcw==",
			"conversation_id", "attachment_id",
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	payload := []byte("v6o4_media_bytes")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusOK}, nil)
	p := newTestOllamaProvider(api.srv.URL, true)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		MessageID:      messageID,
		ConversationID: "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{{
				ID:       "6ba7b812-9dad-11d1-80b4-00c04fd430c8",
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      media.srv.URL + "/a.png?sig=v6o4_signed",
			}},
		}},
	})
	require.NoError(t, err)
}
```

- [ ] **Step 2: Rodar os testes e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/ollama -run 'TestProvider_RetryTextOnly|TestProvider_RetryFailureDoesNotLeakUpstream|TestOllamaRetryLog' -count=1`
Expected: FAIL — sem retry implementado, os cenários 4xx com anexos enviam apenas 1 POST (`require.Len(posts, 2)` falha) e o log de retry não aparece.

### Task 7: Testes de admissão

**Depends on:** [5]

**Files:**
- Create: `internal/adapters/ai/ollama/provider_admission_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama -run 'TestProvider_Admission' -count=1` — expected to FAIL: sem admissão no `Complete`, o pedido com anexo prossegue com o limite cheio (não retorna `context.DeadlineExceeded`) e o cenário de retry propaga o erro 400 sem segundo POST.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers e testes da Task 4; `mediamap.DefaultAdmission.Acquire(ctx) (func(), error)`, `mediamap.DefaultAdmission` (capacidade 2 na F0).
- Produces: matriz de admissão do provider (limite bloqueando antes do GET/POST, cancelamento via ctx, texto-only não adquirindo, admissão mantida no retry e liberada ao final).

- [ ] **Step 1: Criar `provider_admission_test.go` com o conteúdo completo**

```go
package ollama

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

func TestProvider_AdmissionLimitBlocksBeforeGet(t *testing.T) {
	rel1, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	rel2, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() {
		rel1()
		rel2()
	})

	payload := []byte("\x89PNG\r\n\x1a\nadmission")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, true)

	// Limite cheio: Complete com anexo espera a admissão e cancela via ctx
	// antes de qualquer GET ou POST.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err = p.Complete(ctx, &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
		}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Zero(t, media.total(), "admissão é adquirida antes do primeiro GET")
	assert.Empty(t, api.posts(), "admissão é adquirida antes do POST")

	// Texto-only nunca adquire: completa mesmo com o limite cheio.
	textCtx, cancelText := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelText()
	resp, err := p.Complete(textCtx, &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{Role: "user", Content: "ola"}},
	})
	require.NoError(t, err, "texto-only não pode adquirir admissão")
	require.NotNil(t, resp)
	assert.Len(t, api.posts(), 1)
}

func TestProvider_AdmissionCanceledContext(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nadmission-cancel")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
		}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, media.total())
	assert.Empty(t, api.posts())
}

func TestProvider_AdmissionHeldThroughRetryAndReleased(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	held, err := mediamap.DefaultAdmission.Acquire(ctx)
	require.NoError(t, err)
	t.Cleanup(held)

	payload := []byte("\x89PNG\r\n\x1a\nadmission-retry")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})

	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var mu sync.Mutex
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/tags" {
			_, _ = w.Write([]byte(`{"models":[]}`))
			return
		}
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"rejected"}`))
			return
		}
		close(retryStarted)
		<-releaseRetry
		_, _ = w.Write([]byte(ollamaTestChatOK))
	}))
	defer srv.Close()
	var once sync.Once
	unblockRetry := func() { once.Do(func() { close(releaseRetry) }) }
	defer unblockRetry()

	p := newTestOllamaProvider(srv.URL, true)
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		done <- err
	}()

	select {
	case <-retryStarted:
	case err := <-done:
		t.Fatalf("Complete terminou antes do retry começar: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("retry não iniciou (segundo POST não chegou ao servidor)")
	}

	// Opção 1 do revisor: durante o retry (segundo POST retido), a admissão
	// continua ocupada — held ocupa 1 vaga e o Complete ocupa a outra; uma nova
	// aquisição precisa EXPIRAR. Se houvesse liberação antecipada, esta aquisição
	// teria sucesso e o teste falharia aqui.
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer probeCancel()
	probeRel, probeErr := mediamap.DefaultAdmission.Acquire(probeCtx)
	assert.ErrorIs(t, probeErr, context.DeadlineExceeded, "admissão deve permanecer ocupada durante o retry")
	if probeRel != nil {
		probeRel()
	}

	unblockRetry()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatalf("Complete não terminou após liberar o retry: %v", ctx.Err())
	}

	mu.Lock()
	assert.Equal(t, 2, attempts, "primeiro POST (400) + retry texto-only (200)")
	mu.Unlock()

	// Após o retry concluir, a vaga da completion é liberada: sobra 1 vaga (held).
	afterCtx, afterCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer afterCancel()
	relCheck, err := mediamap.DefaultAdmission.Acquire(afterCtx)
	require.NoError(t, err, "release da completion deve ocorrer ao final do retry")
	relCheck()
	held()

	// Capacidade total de volta (2 vagas).
	allCtx, allCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer allCancel()
	rel1, err := mediamap.DefaultAdmission.Acquire(allCtx)
	require.NoError(t, err)
	rel2, err := mediamap.DefaultAdmission.Acquire(allCtx)
	require.NoError(t, err)
	rel1()
	rel2()
}
```

- [ ] **Step 2: Rodar os testes e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/ollama -run 'TestProvider_Admission' -count=1`
Expected: FAIL — `TestProvider_AdmissionLimitBlocksBeforeGet` obtém sucesso no pedido com anexo (em vez de `context.DeadlineExceeded`) porque não adquire admissão; `TestProvider_AdmissionHeldThroughRetryAndReleased` recebe o erro 400 do primeiro POST (sem retry), então o segundo POST bloqueado nunca inicia e o teste falha antes de provar a retenção.

## Phase 6: Implementação da admissão e do retry texto-only

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks (Tasks 6 e 7) are approved and committed and its file is free.

### Task 8: Admissão no `Complete` e retry texto-only único

**Depends on:** [5, 6, 7]

**Files:**
- Modify: `internal/adapters/ai/ollama/provider.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/ollama/... -count=1` — expected PASS (todos os testes, incluindo Tasks 6 e 7).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes das Tasks 6 e 7; `mediamap.DefaultAdmission`, `mediamap.RetryEligible`, `mediamap.LogRetryTextOnly`, `mediamap.RetryAttachmentNote`, `mediamap.StatusError`.
- Produces: `Complete` que adquire `mediamap.DefaultAdmission.Acquire(ctx)` antes de `Prepare` somente quando há anexos na última mensagem, faz `defer release()`, mantém as imagens/notas preparadas e executa no máximo um retry texto-only (sem novo GET) quando `RetryEligible(err, sent)` e `ctx.Err() == nil`.

- [ ] **Step 1: Adicionar import `"errors"` em `provider.go`**

- [ ] **Step 2: Substituir o bloco de preparação e a chamada de `Chat` em `Complete`**

No lugar do trecho atual (preparação, `chatReq`, `resp, err := p.client.Chat(...)` e checagem de erro), usar:

```go
	// Only the current (last) message maps attachments; history keeps text.
	var atts []service.MediaAttachment
	if n := len(req.Messages); n > 0 {
		atts = req.Messages[n-1].Attachments
	}
	var images, notes, retryNotes []string
	sent := 0
	if len(atts) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, fmt.Errorf("Ollama completion failed: %w", err)
		}
		defer release()

		prepared, err := mediamap.Prepare(ctx, req, atts, mediamap.NewBudget(),
			p.policy, mediamap.SupportsOllama, buildImagePart)
		if err != nil {
			return nil, fmt.Errorf("Ollama completion failed: %w", err)
		}
		images = prepared.Parts
		notes = prepared.Notes
		sent = len(prepared.Sent)
		for _, att := range prepared.Sent {
			retryNotes = append(retryNotes, mediamap.RetryAttachmentNote(att))
		}
	}

	// Build request
	chatReq := &ChatRequest{
		Model:    model,
		Messages: buildMessages(req, images, notes),
		Options: &Options{
			Temperature: temperature,
			NumPredict:  maxTokens,
		},
	}

	// Call Ollama API
	resp, err := p.client.Chat(ctx, chatReq)
	var statusErr mediamap.StatusError
	if err != nil && errors.As(err, &statusErr) && mediamap.RetryEligible(err, sent) && ctx.Err() == nil {
		mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), sent)
		retryNotesAll := append(append([]string{}, notes...), retryNotes...)
		retryReq := &ChatRequest{
			Model:    model,
			Messages: buildMessages(req, nil, retryNotesAll),
			Options: &Options{
				Temperature: temperature,
				NumPredict:  maxTokens,
			},
		}
		resp, err = p.client.Chat(ctx, retryReq)
	}
	if err != nil {
		return nil, fmt.Errorf("Ollama completion failed: %w", err)
	}
```

O restante de `Complete` (cálculo de `latencyMs`, `finishReason` e retorno de `CompletionResponse`) permanece inalterado.

- [ ] **Step 3: Rodar a suíte do pacote**

Run: `go test ./internal/adapters/ai/ollama/... -count=1`
Expected: PASS.

---

## Gate final (critérios de aceite da spec P4)

Executar no worktree da branch `feat/issue-46-p4-ollama`, na raiz do repositório:

1. `go test ./internal/adapters/ai/ollama/... -count=1`
   - Esperado: **verde** (todos os testes das Tasks 1–8, incluindo atualizações m4 e os testes obrigatórios da spec).
2. `golangci-lint run ./internal/adapters/ai/ollama/...`
   - Esperado: **limpo** nos arquivos da spec (`client.go`, `provider.go`, `client_test.go`, `provider_test.go`, `multimodal_test.go`, `provider_retry_test.go`, `provider_admission_test.go`).
3. `git diff --name-only <base>..HEAD` (além de `docs/superpowers/2026-12-21-184923-ai-multimodal-all-p4-ollama/plano-p4-ollama.md`)
   - Esperado: apenas `internal/adapters/ai/ollama/client.go`, `provider.go`, `client_test.go`, `provider_test.go`, `multimodal_test.go`, `provider_retry_test.go`, `provider_admission_test.go` — nenhum arquivo fora de `ollama/**` (especialmente `mediamap/**`, `openai/**`, `cmd/server/**`, `web/admin/**`).
4. Revisão manual dos critérios da spec:
   - `messages[i].images` preenchido por mensagem com base64 sem `data:`; `content` texto preservado; `images` ausente em texto-only (`TestProvider_TextOnlyBodyUnchanged`).
   - Não-OH `unsupported_media` aparece somente em nota/log de degradação e nunca em resposta de sucesso; nenhum GET para áudio/vídeo/document/desconhecido; imagem fora de whitelist local é enviada (`TestProvider_ImageMIMENotWhitelistedLocally`).
   - Admissão adquirida antes do primeiro GET (`TestProvider_AdmissionLimitBlocksBeforeGet`), cancelável via ctx (`TestProvider_AdmissionCanceledContext`), texto-only não adquire; retenção comprovada durante o retry — com 1 vaga pré-ocupada (`AdmissionLimit = 2`) e o segundo POST bloqueado, uma nova aquisição expira por timeout, e após liberar o POST a vaga é liberada (`TestProvider_AdmissionHeldThroughRetryAndReleased`).
   - Nenhum erro resultante carrega corpo/valor upstream (`TestClient_Chat_Error`, `TestClient_Chat_SanitizedErrors` — criação, leitura e desserialização 200 inválida —, `TestClient_CreateEmbedding_ErrorTyped`, `TestProvider_Complete_Error`, `TestProvider_RetryFailureDoesNotLeakUpstream`); redirects 307/308 externos não atingem outro host nem vazam host/credencial/corpo (`TestClient_Chat_RedirectPolicy`).

## Riscos e decisões de design (divergências do esboço da spec vs. código real pós-F0)

- **`Prepare` genérico em vez de `PrepareChatMessage`:** a F0 deixou `mediamap.Prepare[T]` com `BuildPart[T]`; `PrepareChatMessage` produz `ChatPart` (formato Chat Completions), incompatível com o wire Ollama (`images: []string`). P4 usa `Prepare` com `buildImagePart` (base64 puro, custo `len(data)`), e `SupportsOllama` (apenas `kind == "image"`). `BuildChatAttachment` não existe mais (removido na revisão pós-execução da F0).
- **Erro tipado local:** `mediamap.StatusError` é a interface consumida por `RetryEligible`; `client.go` define `APIStatusError{StatusCode int}` (mesmo padrão do `openai`), `Error()` = `"API error (<status>)"` e `HTTPStatus()`. O corpo nunca é lido em não-200 (nem `Chat` nem `CreateEmbedding`, que tinha o mesmo `API error (%d): %s` cru). Todas as demais rotas de erro de `Chat` e `CreateEmbedding` são sanitizadas como em `ListModels`: criação da requisição, `Do` e leitura retornam `upstreamerr.Transport(err)` (`"transport error"` com causa preservada), e desserialização — inclusive HTTP 200 com payload inválido, como `eval_count` numérico fora de faixa — retorna `upstreamerr.InvalidResponse(err)` (`"invalid response from gateway"`), para que nenhum valor upstream chegue ao escalonamento (`generate_ai_response.go:244`). `ListModels` já usava `upstreamerr.ReadHTTPError` e permanece intocado.
- **Redirect + sanitização de transporte:** `NewClient` passa a usar `CheckRedirect: egress.SameOriginRedirect` (mesma origem scheme+host; bloqueia host externo, credentials e cadeia >5; mesma origem continua funcionando). Como `net/http` devolve `*url.Error` contendo o `Location` do redirect, `Do` passa a retornar `upstreamerr.Transport(err)` (sanitiza o texto para `"transport error"`, preservando a causa para `errors.Is/As`). O esboço da spec não citava `upstreamerr`, mas o pacote Ollama já o usa em `ListModels`; a Task 1 cobre a matriz negativa de sanitização (criação, leitura e desserialização 200 inválida).
- **Egress de mídia:** o esboço não nomeava o campo de configuração; P4 adiciona `ProviderConfig.AllowLocalEndpoints bool` (default `false`, restritivo) e `Provider.policy egress.Policy`. O wiring em `cmd/server/main.go` é da G (que encaminhará `ProviderEnvConfig.AllowLocalEndpoints`, já existente em `ai_credentials.go:53`). O `http.Client` do endpoint Ollama não muda de política de dial (o default `localhost:11434` continua acessível); apenas a política do fetch de mídia é aplicada via `mediamap.Prepare`.
- **Retry texto-only:** usa `RetryEligible(err, sent)` + guarda explícita `ctx.Err() == nil` + `LogRetryTextOnly(req, status, sent)`; a reconstrução reutiliza as imagens/notas já preparadas (sem novo `Prepare`/GET) e acrescenta `RetryAttachmentNote` para cada anexo efetivamente enviado, preservando notas de degradação — mesmo comportamento do caminho custom da F0. O `sent` é `len(prepared.Sent)`; se todos os anexos degradaram, `sent == 0` e não há retry.
- **Somente a mensagem atual recebe anexos:** como no caminho custom e no orquestrador ("anexos do histórico" fora de escopo), apenas `req.Messages[len-1].Attachments` é mapeada; mensagens de sistema/histórico mantêm `role`/`content` e `images` omitido. Sem anexos na última mensagem, `Complete` não chama `Prepare` nem adquire admissão, mantendo o caminho texto-only idêntico ao atual (inclusive `Stream:false` e defaults).
- **Acoplamento de compilação do pacote Go:** todos os arquivos estão em `package ollama`; qualquer `_test.go` novo é compilado junto. As Tasks 1–2 usam apenas símbolos existentes (asserções pelo comportamento/interface `mediamap.StatusError`) para não quebrar a compilação entre si; as Tasks 4–8 seguem uma cadeia linear de dependências (4→5→6/7→8) para que cada task seja red/green no estado commitado das dependências.
- **Testes com `RateLimit` alto:** o `rate.Limiter` default de `NewClient` é 30 req/min com burst 1; cenários de retry (2 POSTs) precisam de `RateLimit: 100000` no `ProviderConfig` de teste para não aguardar ~2 s.
- **Logs em teste:** a captura de log usa processo filho (`exec.Command(os.Args[0], "-test.run=^...$")` + `logger.Init("warn", "json")`), padrão já usado em `mediamap`/`openai`, porque o logger é global; os testes verificam campos fechados e ausência de URL/credencial/mídia/ids não canônicos.
- **Sem mudanças fora de `ollama/**`:** nenhum arquivo de `mediamap`, `openai`, `cmd/server`, use case ou `web/admin` é tocado; o código graph deve ser atualizado antes de cada commit pelo controller.
