# Plano de Implementação — P3 Anthropic: inferência multimodal (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** O adapter Anthropic envia imagem (blocos `image` base64) e PDF (bloco `document`) via `mediamap.Prepare` + `SupportsAnthropic`, degrada localmente os tipos sem slot com `unsupported_media`, adquire admissão de mídia antes do primeiro GET, faz retry texto-only único em rejeição 4xx, protege o POST contra redirect externo e devolve erros tipados sem texto/corpo upstream.

**Architecture:** `client.go` ganha os campos de wire `ContentBlock.Source`/`ContentSource`, o erro tipado `APIStatusError` (status HTTP + tipo documentado em allowlist fechada, nunca mensagem/corpo), `CheckRedirect = egress.SameOriginRedirect` e transporte sanitizado com `upstreamerr.Transport`. `provider.go` prepara os anexos da mensagem atual com `mediamap.Prepare(..., mediamap.SupportsAnthropic, anthropicBlock)` (um bloco por anexo enviado; notas de degradação no bloco de texto), envolve a preparação + retry com `mediamap.DefaultAdmission.Acquire`/`defer release()` e reconstrói as mensagens texto-only a partir do `mediamap.Prepared` já obtido (sem novo GET) quando `mediamap.RetryEligible` aceita o erro. Text-only (sem anexos) preserva o array de `ContentBlock` atual e o tratamento do system prompt.

**Tech Stack:** Go 1.27.4 no ambiente (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/json`, `encoding/base64`, `sync/atomic`, `os/exec` (child process para logs), `internal/adapters/ai/mediamap`, `internal/adapters/ai/upstreamerr`, `internal/egress`, `internal/application/service`, `pkg/logger`, `golangci-lint` (config `.golangci.yml`).

## Global Constraints

- Escopo: apenas `internal/adapters/ai/anthropic/**` — `client.go`, `client_test.go`, `provider.go`, `provider_multimodal_test.go` (novo), `provider_retry_test.go` (novo), mais este plano. **Não tocar** em `provider_test.go`, `mediamap/**`, `openai/**`, `cmd/server/main.go` (wiring/G), use case, `internal/media/**`, `internal/egress/**`. Nenhuma mudança no `.golangci.yml` nem no `go.mod`.
- Dependência F0 mergeada em `b437cd1` (branch `feat/issue-46-multimodal-all-providers`). Baseline verificado nesse commit: `go test ./internal/adapters/ai/anthropic/... -count=1` → 33 testes passando; `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/adapters/ai/anthropic/...` → sem achados.
- Contratos reais do `mediamap` (não o esboço pré-F0): `Prepare[T](ctx, req, atts, budget, policy, supports, build) (Prepared[T], error)` com `Prepared[T]{Parts, Notes, Sent, Remaining}`; `NewBudget() *Budget`; `SupportsAnthropic(kind, mime)`; `DefaultAdmission.Acquire(ctx) (release func(), err error)` + `defer release()` (`AdmissionLimit = 2`, `sync.Once`); `RetryEligible(err, sentAttachments) bool`; `LogRetryTextOnly(req, status, sentAttachments)`; `StatusError` (`HTTPStatus() int`); `RetryAttachmentNote(att)`; `AttachmentNote(att, reason)`; `CombineTextNotes(text, notes)`; `InputKind(att)`; `ReasonUnsupportedMedia`. `BuildChatAttachment` e os shims `openai` foram removidos na revisão pós-execução — não usar.
- Admissão: `Acquire(ctx)` antes do primeiro GET quando a mensagem atual tem anexos; mantida até o fim do retry; texto-only (sem anexos) nunca adquire; release via `defer`.
- Egress default restritivo: a política de fetch de mídia é `egress.Policy{AllowLocal: p.allowLocal}`, com `ProviderConfig.AllowLocalEndpoints` default `false` (o builder do `main.go` é da G).
- Erros: nenhum erro retornado carrega texto/corpo upstream; POST sem redirect para host diferente do endpoint configurado; escalonamento sem URL/credencial/mídia.
- Tetos de mídia (64 MiB por mídia/direção) e filename sanitizado vêm do `mediamap`/`media`; logs usam apenas `message_id` UUID canônico (feito pelos helpers do `mediamap`). Nenhum literal `unsupported_media` em código de produção do pacote.
- Texto-only preserva a representação atual: array de `ContentBlock` (bloco `{"type":"text",...}` mesmo com texto vazio) e system prompt de `provider.go:150–167` intactos.
- TDD: tasks de teste antes da implementação correspondente (vermelho registrado); cada task escreve **um único arquivo**; IDs de task globais; `Depends on:` sempre presente.
- Commits apenas pelo controller, um arquivo por task, atualizando o code graph antes de cada commit (`code-review-graph update`; `build` se o grafo for de outra branch). O implementador deixa alterações não commitadas; roda `gofmt -w` no arquivo da task e mantém imports em 3 grupos (stdlib; terceiros; local `github.com/msgfy/linktor/...`). Nomes de testes/subtestes em inglês; comentários podem ser em pt-BR.
- **Lint no ambiente (pré-existente):** o binário global `golangci-lint` v1.64.8 não typecheca com Go 1.27.4 (`export data version 5 is greater than maximum supported version 2`), problema já documentado nos planos E0–E3/V6/V7 e independente desta mudança. O gate final usa o procedimento já aprovado: binário isolado v2.16.0 + config v2 espelho de `.golangci.yml` + `--new-from-rev`; se indisponível, registrar explicitamente a exceção e rodar `go vet`, `staticcheck -checks=U1000` e `gofmt -l`. Nenhum finding real pode ser ignorado.

---

## Escopo

**Dentro:**
- `internal/adapters/ai/anthropic/client.go`: campos `ContentBlock.Source`/`ContentSource` (blocos `image` e `document` base64), erro tipado `APIStatusError` (sem texto/corpo upstream), `CheckRedirect` same-origin e transporte sanitizado.
- `internal/adapters/ai/anthropic/provider.go`: `AllowLocalEndpoints`/política de fetch, mapeamento da mensagem atual via `mediamap.Prepare` + `SupportsAnthropic` + `anthropicBlock`, notas de degradação no bloco de texto, admissão + retry texto-only único, representação texto-only e system prompt preservados.
- `internal/adapters/ai/anthropic/client_test.go`: atualização m4 (`TestClient_CreateMessage_Error`, `:170`) + testes de wire dos blocos, respostas hostis e redirects 307/308 externos.
- `internal/adapters/ai/anthropic/provider_multimodal_test.go` (novo): blocos por tipo, matriz de degradação (`unsupported_media` sem GET + log), regressão texto-only.
- `internal/adapters/ai/anthropic/provider_retry_test.go` (novo): matriz de retry (GETs não repetidos, retry falho sanitizado com release da admissão), admissão (limite, cancelamento, texto-only intocado, mantida até o fim do retry), log do retry.

**Fora:**
- `mediamap` (consumido como está), `openai/**`, `provider_test.go` existente, `cmd/server/main.go` (wiring de `AllowLocalEndpoints` é da G), use case, demais providers.
- Contagem local de limites externos do provider (quantidade de imagens, páginas de PDF) — excedente é rejeitado pelo provider e segue para o retry único.
- Features não pedidas: contagem de tokens de imagem, compressão/transcodificação, `cache_control`, `files` API.

---

## Decisões de design (esboço da spec × código real mergeado)

1. **`Prepare` em vez de `PrepareChatMessage`:** blocos Anthropic não são `mediamap.ChatPart`; o mapeamento usa `mediamap.Prepare(ctx, req, atts, mediamap.NewBudget(), policy, mediamap.SupportsAnthropic, anthropicBlock)` e consome `Prepared[ContentBlock]`. O predicado real chama-se `SupportsAnthropic` (o esboço citava `Supports`) e já implementa `image ∧ {image/jpeg,image/png,image/gif,image/webp}` ∨ `document ∧ application/pdf`.
2. **Admissão:** assinatura real é `Acquire(ctx) (release func(), err error)` (não `Acquire(ctx) error` + `Release()`). O provider adquire `mediamap.DefaultAdmission` quando `len(currentAttachments(req)) > 0` e faz `defer release()` no topo de `Complete` — a permissão cobre `Prepare` (primeiro GET) e o retry inteiro.
3. **MIME:** `Prepare` já resolve o MIME declarado normalizado (`media.NormalizeMIME`) antes do `SupportsAnthropic` e chama `anthropicBlock` com `ResolveInlineMIME(att, data)` (resolvedor permissivo de entrada do mediamap). O bloco `image` usa esse MIME normalizado; o bloco `document` usa `application/pdf` literal (já garantido pelo predicado). Consequência documentada: anexo com MIME declarado vazio cai em `unsupported_media` sem GET (decisão do contrato F0, fora do escopo alterar). `filename` aparece apenas nas notas de degradação/retirada via `AttachmentNote`/`RetryAttachmentNote` (sanitizado por `media.SafeFilename`); o bloco Anthropic não tem campo filename.
4. **Erro tipado:** `APIStatusError{StatusCode int, ErrorType string}` implementa `mediamap.StatusError` (`HTTPStatus() int`). "Tipo de erro" é publicado apenas quando é um dos tipos documentados da Anthropic (allowlist fechada: `invalid_request_error`, `authentication_error`, `permission_error`, `not_found_error`, `request_too_large`, `rate_limit_error`, `api_error`, `overloaded_error`), espelhando `upstreamerr.Envelope`; qualquer outro valor (inclusive hostil) é descartado. A mensagem e o corpo bruto nunca entram no erro; o corpo não-200 é lido no máximo 8 KiB (`upstreamerr.MaxErrorBodyBytes`) só para extrair o tipo.
5. **Redirect:** `http.Client.CheckRedirect = egress.SameOriginRedirect` (helper existente da F0, `internal/egress/redirect.go`) — bloqueia antes de reenviar o POST em 307/308 para outro esquema/host, inclusive com host diferente do endpoint configurado, e mantém redirects same-origin. Erros de `Do` são embrulhados com `upstreamerr.Transport(err)` (texto `transport error`), que não renderiza URL/host do `*url.Error`; `errors.Is/As` continuam alcançando a causa.
6. **Política de egress:** `ProviderConfig` ganha `AllowLocalEndpoints bool` (default `false`, restritivo) e `Provider` guarda `allowLocal`; `Complete` monta `egress.Policy{AllowLocal: p.allowLocal}` para o `Prepare`. `ClientConfig` não muda (o client da API não faz fetch de mídia); o builder da G (`cmd/server/main.go`) encaminhará `in.Env.AllowLocalEndpoints` para `ProviderConfig`.
7. **Somente a mensagem atual:** apenas `req.Messages[len-1].Attachments` é preparada — espelha `usecase/multimodal_input.go:135–136` (anexos vão para a última mensagem) e `openai/request_body.go:45` (histórico texto-only). Anexos em mensagens anteriores são ignorados (sem GET, sem nota).
8. **Composição do conteúdo:** mensagem sem anexos continua `[{Type:"text", Text: msg.Content}]` (idêntico a `NewTextMessage`, inclusive `{"type":"text"}` quando `Content` é vazio). Com anexos: bloco `text` primeiro carregando `CombineTextNotes(text, notes)` — presente só se o resultado for não vazio (mesma regra de `ChatContentParts`) — seguido dos blocos de mídia em ordem de anexo. Tudo degradado → só o bloco `text` com as notas. No retry texto-only: um único bloco `text` com texto + notas de degradação + `RetryAttachmentNote` de cada anexo enviado.
9. **Retry:** condicionado a `ctx.Err() == nil && mediamap.RetryEligible(err, len(prepared.Sent))` (o cheque de `ctx.Err()` espelha `openai/retry.go:32` e evita logar/reconstruir um retry que o ctx cancelado abortaria no rate limiter). O segundo POST reutiliza `prepared` (nenhum GET novo). Status fora de 400–499, erro sem status (`unmarshal`, transporte) e `sent == 0` não repetem.
10. **System prompt:** mantido como hoje (`provider.go:150–167`): mensagens `role=="system"` viram `systemPrompt` (última vence) e `req.SystemPrompt != ""` sobrescreve; no retry o `msgReq.System` já efetivo é preservado.
11. **Sem contagem local de limites externos:** nenhum limite de imagens/páginas é verificado no adapter; a rejeição do provider (4xx) torna o retry elegível quando há anexos enviados.

---

## Rastreabilidade requisitos → tasks

| Requisito da spec P3 | Tasks |
|---|---|
| 1. Blocos (`image`/`document` base64, `ContentBlock` estendido) | 2, 3, 4 |
| 2. Matriz de capacidade (M6 + m6): `SupportsAnthropic`, degradação `unsupported_media` sem GET, limites externos não contados | 3, 4 |
| 3. Admissão (`Acquire` antes do primeiro GET, até o fim do retry, texto-only não adquire) | 5, 6 |
| 4. Erros tipados (M4 + m4) sem texto/corpo upstream; `client_test.go:170` | 1, 2 |
| 5. Redirect de POST externo (307/308) | 1, 2 |
| 6. Representação texto-only preservada + system prompt intacto | 3, 4 |
| Testes: blocos por tipo (JPEG/PNG/GIF/WebP/PDF, MIME normalizado, base64 = bytes do GET) | 3 |
| Testes: matriz de degradação (`image/bmp`, outras imagens, áudio, vídeo, zip → nota + log `unsupported_media`, sem GET) | 3 |
| Testes: regressão texto-only (array de blocos + system prompt) | 3 |
| Testes: matriz de retry (4xx com anexos → 1 retry texto-only + log; retry falho com duas rejeições 4xx → dois POSTs, um GET, erro final sanitizado sem eco de mídia/URL/credencial e release da admissão; sem anexos/5xx/ambíguo/ctx cancelado → sem retry; GETs não repetidos) | 5, 6 |
| Testes: admissão (limite, cancelamento via ctx, texto-only intocado) | 5, 6 |
| Testes: respostas hostis ecoando mídia (4xx e 200 com JSON inválido/valor upstream/corpo acima de 8 MiB) e redirects 307/308 externos sem vazamento de host/corpo | 1, 2 |
| Testes: `client_test.go:170` atualizado (m4) | 1, 2 |
| Critérios de aceite (`go test`, lint, sem texto upstream, sem `unsupported_media` fora de log/nota) | Gate final |

---

## Arquivos tocados (lista completa e definitiva)

- Modificado: `internal/adapters/ai/anthropic/client_test.go` (Task 1)
- Modificado: `internal/adapters/ai/anthropic/client.go` (Task 2)
- Criado: `internal/adapters/ai/anthropic/provider_multimodal_test.go` (Task 3)
- Modificado: `internal/adapters/ai/anthropic/provider.go` (Tasks 4, 6)
- Criado: `internal/adapters/ai/anthropic/provider_retry_test.go` (Task 5)
- Criado: este plano (`docs/superpowers/2026-12-21-184923-ai-multimodal-all-p3-anthropic/plano-p3-anthropic.md`)

Não tocados: `provider_test.go` (regressão texto-only existente), `cmd/server/main.go`, `mediamap/**`, `openai/**`, use case, `internal/egress/**`, `internal/media/**`.

---

## Phase 1: Testes do client (m4, blocos, hostis, redirect)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 1: `client_test.go` — atualizar erro m4 e cobrir blocos, respostas hostis e redirects externos

**Depends on:** [] — global numeric task IDs; `[]` if this task waits for nothing

**Files:**
- Modify: `internal/adapters/ai/anthropic/client_test.go:3-12` (imports) e `:144-171` (`TestClient_CreateMessage_Error`), acrescentando testes ao final — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/anthropic/... -count=1` — expected to FAIL to build: `undefined: APIStatusError`, `undefined: ContentSource` (símbolos criados na Task 2). O teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tipos e funções existentes do pacote `anthropic` (`NewClient`, `ClientConfig`, `CreateMessage`, `MessageRequest`, `Message`, `NewTextMessage`, `GetTextContent`, `APIError`, `ErrorDetail`).
- Produces: contrato de teste de `ContentBlock`/`ContentSource` (wire JSON), `APIStatusError{StatusCode, ErrorType}` com `HTTPStatus()` e `Error()` sanitizado, bloqueio de redirect externo em 307/308, permissão de redirect same-origin e resposta 200 hostil (JSON inválido, campo com valor upstream, corpo acima de 8 MiB) sem eco no erro (`invalid response from gateway` / `gateway response exceeds size limit`).

- [ ] **Step 1: Atualizar o bloco de imports**

Substituir o bloco de imports (`client_test.go:3-12`) por:

```go
import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)
```

- [ ] **Step 2: Reescrever `TestClient_CreateMessage_Error` (m4)**

Substituir a função inteira (`client_test.go:144-171`) por:

```go
func TestClient_CreateMessage_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIError{
			Type: "error",
			Error: ErrorDetail{
				Type:    "invalid_request_error",
				Message: "model not found",
			},
		})
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "test-api-key",
		BaseURL: server.URL,
	})

	resp, err := client.CreateMessage(context.Background(), &MessageRequest{
		Model:     "invalid-model",
		Messages:  []Message{NewTextMessage("user", "Hello")},
		MaxTokens: 100,
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	var statusErr *APIStatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.StatusCode)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
	assert.Equal(t, "invalid_request_error", statusErr.ErrorType)
	assert.Equal(t, "API error (400): invalid_request_error", err.Error())
	assert.NotContains(t, err.Error(), "model not found", "upstream message must never travel with the error")
}
```

- [ ] **Step 3: Acrescentar os testes de wire, respostas hostis, 200 hostil e redirects ao final do arquivo**

```go
func TestContentBlock_WireShape(t *testing.T) {
	cases := []struct {
		name  string
		block ContentBlock
		want  string
	}{
		{"text", ContentBlock{Type: "text", Text: "oi"}, `{"type":"text","text":"oi"}`},
		{"text_empty", ContentBlock{Type: "text"}, `{"type":"text"}`},
		{
			"image",
			ContentBlock{Type: "image", Source: &ContentSource{Type: "base64", MediaType: "image/png", Data: "QQ=="}},
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QQ=="}}`,
		},
		{
			"document",
			ContentBlock{Type: "document", Source: &ContentSource{Type: "base64", MediaType: "application/pdf", Data: "QQ=="}},
			`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"QQ=="}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.block)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(raw))
		})
	}
}

func TestAPIStatusError_NoUpstreamContent(t *testing.T) {
	const (
		secretMessage = "upstream-free-text-anth-secret"
		secretType    = "sk-ant-echo-secret"
	)
	cases := []struct {
		name          string
		status        int
		body          string
		wantErrorType string
		wantError     string
	}{
		{
			name:      "unknown_type_with_echoed_message",
			status:    http.StatusBadRequest,
			body:      `{"type":"error","error":{"type":"` + secretType + `","message":"` + secretMessage + `"}}`,
			wantError: "API error (400)",
		},
		{
			name:          "known_type_keeps_only_the_type",
			status:        http.StatusTooManyRequests,
			body:          `{"type":"error","error":{"type":"rate_limit_error","message":"` + secretMessage + `"}}`,
			wantErrorType: "rate_limit_error",
			wantError:     "API error (429): rate_limit_error",
		},
		{
			name:      "non_json_body_is_not_echoed",
			status:    http.StatusUnauthorized,
			body:      `raw-body-` + secretMessage,
			wantError: "API error (401)",
		},
		{
			name:      "oversized_body_is_bounded_and_not_echoed",
			status:    http.StatusBadGateway,
			body:      strings.Repeat("a", 9000) + `{"type":"error","error":{"type":"api_error","message":"` + secretMessage + `"}}`,
			wantError: "API error (502)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client := NewClient(&ClientConfig{APIKey: "sk-ant-secret", BaseURL: server.URL})
			resp, err := client.CreateMessage(context.Background(), &MessageRequest{
				Model:     "claude-3-5-sonnet-20241022",
				Messages:  []Message{NewTextMessage("user", "hi")},
				MaxTokens: 8,
			})
			assert.Nil(t, resp)
			require.Error(t, err)
			var statusErr *APIStatusError
			require.ErrorAs(t, err, &statusErr)
			assert.Equal(t, tc.status, statusErr.StatusCode)
			assert.Equal(t, tc.status, statusErr.HTTPStatus())
			assert.Equal(t, tc.wantErrorType, statusErr.ErrorType)
			assert.Equal(t, tc.wantError, err.Error())
			for _, forbidden := range []string{secretMessage, secretType, "sk-ant-secret", "raw-body"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}

func TestClient_CreateMessage_ExternalRedirectBlocked(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var targetHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"msg_leak","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}]}`)
			}))
			defer target.Close()

			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/messages", status)
			}))
			defer origin.Close()

			client := NewClient(&ClientConfig{APIKey: "sk-ant-test", BaseURL: origin.URL})
			resp, err := client.CreateMessage(context.Background(), &MessageRequest{
				Model: "claude-3-5-sonnet-20241022",
				Messages: []Message{{
					Role: "user",
					Content: []ContentBlock{{
						Type: "image",
						Source: &ContentSource{
							Type:      "base64",
							MediaType: "image/png",
							Data:      base64.StdEncoding.EncodeToString([]byte("midia-hostil-anth-secret")),
						},
					}},
				}},
				MaxTokens: 8,
			})
			assert.Nil(t, resp)
			require.Error(t, err)
			assert.Zero(t, targetHits.Load(), "external redirect must not receive the multimodal POST")
			assert.Equal(t, "transport error", err.Error())
			targetHost := strings.TrimPrefix(target.URL, "http://")
			for _, forbidden := range []string{targetHost, "127.0.0.1", "http://", "midia-hostil-anth-secret", "Location"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}

func TestClient_CreateMessage_SameOriginRedirectAllowed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/messages" {
			http.Redirect(w, r, "/messages-final", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_ok","type":"message","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{APIKey: "sk-ant-test", BaseURL: server.URL})
	resp, err := client.CreateMessage(context.Background(), &MessageRequest{
		Model:     "claude-3-5-sonnet-20241022",
		Messages:  []Message{NewTextMessage("user", "hi")},
		MaxTokens: 8,
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", GetTextContent(resp))
}

func TestClient_CreateMessage_HostileSuccessResponse(t *testing.T) {
	const secretValue = "anth-success-echo-secret"
	oversized := strings.Repeat("x", 9<<20)

	cases := []struct {
		name      string
		body      string
		wantError string
	}{
		{
			name:      "truncated_json_with_echoed_secret",
			body:      `{"content":[{"type":"text","text":"` + secretValue + `"}`,
			wantError: "invalid response from gateway",
		},
		{
			name:      "wrong_field_type_with_upstream_value",
			body:      `{"content":"` + secretValue + `"}`,
			wantError: "invalid response from gateway",
		},
		{
			name:      "oversized_body",
			body:      oversized,
			wantError: "gateway response exceeds size limit",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			client := NewClient(&ClientConfig{APIKey: "sk-ant-secret", BaseURL: server.URL})
			resp, err := client.CreateMessage(context.Background(), &MessageRequest{
				Model:     "claude-3-5-sonnet-20241022",
				Messages:  []Message{NewTextMessage("user", "hi")},
				MaxTokens: 8,
			})
			assert.Nil(t, resp)
			require.Error(t, err)
			assert.Equal(t, tc.wantError, err.Error())
			for _, forbidden := range []string{secretValue, "sk-ant-secret", "xxxx"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}
```

- [ ] **Step 4: Formatar e registrar o baseline vermelho**

Run: `gofmt -w internal/adapters/ai/anthropic/client_test.go`

Run: `go test ./internal/adapters/ai/anthropic/... -count=1`
Expected: FAIL to build (`undefined: APIStatusError`, `undefined: ContentSource`). Registrar a saída no relatório da task.

## Phase 2: Client — blocos, erro tipado, redirect

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: `client.go` — `ContentBlock`/`ContentSource`, `APIStatusError` sanitizado e redirect same-origin

**Depends on:** [1]

**Files:**
- Modify: `internal/adapters/ai/anthropic/client.go:3-14` (imports), `:58-66` (`NewClient`), `:88-93` (`ContentBlock`), `:118-128` (`APIError`/`ErrorDetail`), `:149-174` (`CreateMessage`) — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/anthropic/... -count=1` — expected PASS (fecha o vermelho da Task 1; suíte existente + novos testes do client).
- `go vet ./internal/adapters/ai/anthropic/...` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato de teste da Task 1; `upstreamerr.MaxErrorBodyBytes`, `upstreamerr.Transport`, `upstreamerr.ReadSuccessBody` e `upstreamerr.InvalidResponse` (existentes); `egress.SameOriginRedirect` (existente).
- Produces:
  - `type ContentSource struct{ Type, MediaType, Data string }` com tags `json:"type"`, `json:"media_type"`, `json:"data"`;
  - `ContentBlock{Type, Text, Source *ContentSource}` com `source,omitempty` (texto inalterado);
  - `type APIStatusError struct{ StatusCode int; ErrorType string }` com `Error() string` (`"API error (<status>)"` ou `"API error (<status>): <tipo documentado>"`) e `HTTPStatus() int` (satisfaz `mediamap.StatusError`);
  - `newAPIStatusError(resp *http.Response) *APIStatusError`;
  - `Client.httpClient.CheckRedirect = egress.SameOriginRedirect`; erro de `Do` embrulhado em `upstreamerr.Transport`; non-200 não lê o corpo inteiro no erro; resposta 200 lida com `upstreamerr.ReadSuccessBody` (limite de 8 MiB, excesso → `gateway response exceeds size limit`) e falha de decodificação devolvida via `upstreamerr.InvalidResponse` (`invalid response from gateway`, sem valores upstream).

- [ ] **Step 1: Atualizar imports**

```go
import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/egress"
)
```

- [ ] **Step 2: Proteger o `http.Client` contra redirect externo em `NewClient`**

Substituir o literal de `httpClient` (`client.go:59-61`) por:

```go
		httpClient: &http.Client{
			Timeout: timeout,
			// A 307/308 replay of the POST (including media) must stay on the
			// configured origin; external hosts are rejected before sending.
			CheckRedirect: egress.SameOriginRedirect,
		},
```

- [ ] **Step 3: Estender `ContentBlock` com o source base64**

Substituir `ContentBlock` (`client.go:88-93`) por:

```go
// ContentBlock represents a content block in a message
type ContentBlock struct {
	Type   string         `json:"type"` // text, image, document
	Text   string         `json:"text,omitempty"`
	Source *ContentSource `json:"source,omitempty"`
}

// ContentSource is the inline base64 source of an image or document block.
type ContentSource struct {
	Type      string `json:"type"` // base64
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}
```

- [ ] **Step 4: Substituir o erro em texto livre por `APIStatusError` sanitizado**

Após `ErrorDetail` (`client.go:124-128`), acrescentar:

```go
// APIStatusError reports an Anthropic API failure by HTTP status and, only
// when the response carries one, a documented Anthropic error type: the
// upstream message and raw body never travel with it (m4/R9).
type APIStatusError struct {
	StatusCode int
	ErrorType  string
}

// knownErrorTypes is Anthropic's documented error-type vocabulary: only these
// fixed names may leave the client, so a hostile body cannot echo secrets or
// free text through the error type.
var knownErrorTypes = map[string]bool{
	"invalid_request_error": true,
	"authentication_error":  true,
	"permission_error":      true,
	"not_found_error":       true,
	"request_too_large":     true,
	"rate_limit_error":      true,
	"api_error":             true,
	"overloaded_error":      true,
}

// Error returns the sanitized status and, when known, the documented type.
func (e *APIStatusError) Error() string {
	if e.ErrorType != "" {
		return fmt.Sprintf("API error (%d): %s", e.StatusCode, e.ErrorType)
	}
	return fmt.Sprintf("API error (%d)", e.StatusCode)
}

// HTTPStatus implements mediamap.StatusError so RetryEligible classifies it.
func (e *APIStatusError) HTTPStatus() int { return e.StatusCode }

// newAPIStatusError builds the sanitized error of a non-200 response: the
// bounded read only extracts a documented error type, never the message or raw
// body; a truncated, oversized or non-JSON body yields the status-only error.
func newAPIStatusError(resp *http.Response) *APIStatusError {
	apiErr := &APIStatusError{StatusCode: resp.StatusCode}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, upstreamerr.MaxErrorBodyBytes))
	if err != nil {
		return apiErr
	}
	var envelope APIError
	if json.Unmarshal(raw, &envelope) == nil && knownErrorTypes[envelope.Error.Type] {
		apiErr.ErrorType = envelope.Error.Type
	}
	return apiErr
}
```

- [ ] **Step 5: Sanitizar transporte e status no `CreateMessage`**

Em `CreateMessage`, substituir o trecho de `client.go:149-174` (de `resp, err := c.httpClient.Do(httpReq)` até o `}` final da função) por:

```go
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		// Transport renders no URL/redirect Location (upstreamerr.Transport).
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, newAPIStatusError(resp)
	}

	respBody, err := upstreamerr.ReadSuccessBody(resp.Body)
	if err != nil {
		return nil, err
	}

	var result MessageResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, upstreamerr.InvalidResponse(err)
	}

	return &result, nil
}
```

O bloco antigo `if resp.StatusCode != http.StatusOK { var apiErr APIError ... string(respBody) }` é removido junto com a leitura antecipada do corpo. `APIError`/`ErrorDetail` permanecem como tipos de decodificação (a mensagem nunca é usada). A resposta 200 passa a ser lida com `upstreamerr.ReadSuccessBody` (limite `maxSuccessBodyBytes` = 8 MiB; excesso devolve `gateway response exceeds size limit` sem prefixo truncado) e uma falha de `json.Unmarshal` vira `upstreamerr.InvalidResponse(err)` (`invalid response from gateway`, causa preservada para `errors.Is/As` e nenhum valor upstream renderizado).

- [ ] **Step 6: Formatar e verificar**

Run: `gofmt -w internal/adapters/ai/anthropic/client.go`

Run: `go test ./internal/adapters/ai/anthropic/... -count=1`
Expected: PASS.

Run: `go vet ./internal/adapters/ai/anthropic/...`
Expected: PASS.

## Phase 3: Testes do provider — blocos, degradação, texto-only

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 3: `provider_multimodal_test.go` — blocos por tipo, degradação `unsupported_media` e regressão texto-only

**Depends on:** [2]

**Files:**
- Create: `internal/adapters/ai/anthropic/provider_multimodal_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/anthropic/... -count=1` — expected to FAIL to build: `unknown field AllowLocalEndpoints in struct literal of type ProviderConfig` (campo criado na Task 4) e, após compilar, os testes comportamentais falham porque o provider ainda ignora anexos. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `ProviderConfig`, `Provider.Complete`, `service.CompletionRequest/Message/MediaAttachment`, `mediamap.AttachmentNote`, `mediamap.CombineTextNotes`, `mediamap.ReasonUnsupportedMedia`, `pkg/logger`.
- Produces (helpers consumidos pela Task 5): constantes `anthMessageID`, `anthConvID`, `anthAttachID`, `anthOtherAttachID`, `anthOKBody`; payloads `anthJPEG`, `anthPNG`, `anthGIF`, `anthWebP`, `anthPDF`; `type anthServer`, `newAnthServer(t, media map[string][]byte, replies ...anthReply) *anthServer`, `newAnthProvider(serverURL string) *Provider`, `(s *anthServer) url/posts/downloads`, `type anthReply{status, body}`, `type anthWireRequest`, `anthDecodeRequest(t, body) anthWireRequest`, `anthContentBlocks(t, raw) []json.RawMessage`, `anthLogEvents(t, output, msg) []map[string]any`, `anthLogChildOutput(t, testName, env) string`.

- [ ] **Step 1: Escrever o arquivo de teste**

```go
package anthropic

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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	anthMessageID     = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	anthConvID        = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
	anthAttachID      = "6ba7b812-9dad-11d1-80b4-00c04fd430c8"
	anthOtherAttachID = "6ba7b813-9dad-11d1-80b4-00c04fd430c8"
	anthLogEnv        = "ANTH_P3_LOG_CHILD"

	anthOKBody = `{"id":"msg_ok","type":"message","role":"assistant","model":"claude-3-5-sonnet-20241022","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}}`
)

// Fixture payloads served on GET by the media side of anthServer; the block
// data must decode back to these exact bytes.
var (
	anthJPEG = []byte("\xff\xd8\xff\xe0anthropic-jpeg")
	anthPNG  = []byte("\x89PNG\r\n\x1a\nanthropic-png")
	anthGIF  = []byte("GIF89aanthropic-gif")
	anthWebP = []byte("RIFF\x00\x00\x00\x00WEBPanthropic-webp")
	anthPDF  = []byte("%PDF-1.4\nanthropic-pdf\n")
)

// anthCall is one POST captured by anthServer.
type anthCall struct {
	method string
	path   string
	body   string
}

// anthReply is a scripted POST reply.
type anthReply struct {
	status int
	body   string
}

// anthServer is the scripted API + media server shared by the provider tests
// of this package: POST /messages answers with the next scripted reply (the
// last repeats) and records the body; GET serves the media map and counts each
// download per path, so a test proves which attachments were fetched and how
// many times.
type anthServer struct {
	mu        sync.Mutex
	calls     []anthCall
	replies   []anthReply
	postCount int
	media     map[string][]byte
	gets      map[string]int
	srv       *httptest.Server
}

func newAnthServer(t *testing.T, media map[string][]byte, replies ...anthReply) *anthServer {
	t.Helper()
	s := &anthServer{replies: replies, media: media, gets: map[string]int{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			payload, ok := s.media[r.URL.Path]
			s.gets[r.URL.Path]++
			s.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(payload)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, anthCall{method: r.Method, path: r.URL.Path, body: string(body)})
		index := s.postCount
		s.postCount++
		s.mu.Unlock()
		reply := anthReply{}
		if len(s.replies) > 0 {
			reply = s.replies[len(s.replies)-1]
			if index < len(s.replies) {
				reply = s.replies[index]
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.status != 0 && reply.status != http.StatusOK {
			w.WriteHeader(reply.status)
		}
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func newAnthProvider(serverURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "anth-test-key",
		BaseURL:             serverURL,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
	})
}

func (s *anthServer) url(path string) string { return s.srv.URL + path }

func (s *anthServer) posts() []anthCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]anthCall(nil), s.calls...)
}

func (s *anthServer) downloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

// anthWireRequest decodes a captured POST body keeping each message content as
// raw JSON, so tests assert the exact block wire shape.
type anthWireRequest struct {
	System   string `json:"system"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

func anthDecodeRequest(t *testing.T, body string) anthWireRequest {
	t.Helper()
	var req anthWireRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req
}

func anthContentBlocks(t *testing.T, raw json.RawMessage) []json.RawMessage {
	t.Helper()
	var blocks []json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &blocks), string(raw))
	return blocks
}

// anthLogEvents returns the JSON log lines of the subprocess output whose msg
// field equals msg.
func anthLogEvents(t *testing.T, output, msg string) []map[string]any {
	t.Helper()
	events := make([]map[string]any, 0)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		if event["msg"] == msg {
			events = append(events, event)
		}
	}
	return events
}

// anthLogChildOutput re-runs the named test in a subprocess with the JSON
// logger enabled and returns the combined output, so the parent test can
// assert on emitted log events (logger.Init is process-global).
func anthLogChildOutput(t *testing.T, testName, env string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$")
	cmd.Env = append(os.Environ(), env+"=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	return string(out)
}

func TestProviderMultimodalBlocks(t *testing.T) {
	cases := []struct {
		name      string
		typ       string
		declared  string
		path      string
		payload   []byte
		blockType string
		wantMIME  string
	}{
		{"jpeg", "image", "image/jpeg", "/foto.jpg", anthJPEG, "image", "image/jpeg"},
		{"png", "image", "image/png", "/foto.png", anthPNG, "image", "image/png"},
		{"gif", "image", "image/gif", "/foto.gif", anthGIF, "image", "image/gif"},
		{"webp", "image", "image/webp", "/foto.webp", anthWebP, "image", "image/webp"},
		{"jpg_alias_normalized", "image", "IMAGE/JPG; charset=binary", "/foto.jpg", anthJPEG, "image", "image/jpeg"},
		{"pdf", "document", "application/pdf", "/doc.pdf", anthPDF, "document", "application/pdf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthServer(t, map[string][]byte{tc.path: tc.payload},
				anthReply{status: http.StatusOK, body: anthOKBody})
			p := newAnthProvider(srv.srv.URL)
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model: "claude-3-5-sonnet-20241022",
				Messages: []service.Message{{
					Role:    "user",
					Content: "olha",
					Attachments: []service.MediaAttachment{{
						Type:     tc.typ,
						MimeType: tc.declared,
						Filename: "arquivo",
						URL:      srv.url(tc.path),
					}},
				}},
				MaxTokens: 32,
			})
			require.NoError(t, err)
			calls := srv.posts()
			require.Len(t, calls, 1)
			wire := anthDecodeRequest(t, calls[0].body)
			require.Len(t, wire.Messages, 1)
			blocks := anthContentBlocks(t, wire.Messages[0].Content)
			require.Len(t, blocks, 2, "text block plus media block")
			assert.Equal(t, `{"type":"text","text":"olha"}`, string(blocks[0]))

			want := `{"type":"` + tc.blockType + `","source":{"type":"base64","media_type":"` + tc.wantMIME + `","data":"` + base64.StdEncoding.EncodeToString(tc.payload) + `"}}`
			assert.Equal(t, want, string(blocks[1]))

			var block struct {
				Type   string `json:"type"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			}
			require.NoError(t, json.Unmarshal(blocks[1], &block))
			assert.Equal(t, tc.blockType, block.Type)
			assert.Equal(t, "base64", block.Source.Type)
			assert.Equal(t, tc.wantMIME, block.Source.MediaType)
			decoded, err := base64.StdEncoding.DecodeString(block.Source.Data)
			require.NoError(t, err)
			assert.Equal(t, tc.payload, decoded, "source data must decode to the GET bytes")
			assert.Equal(t, 1, srv.downloads(), "one GET for the supported attachment")
		})
	}
}

func TestProviderMultimodalUnsupportedMedia(t *testing.T) {
	if os.Getenv(anthLogEnv) == "1" {
		require.NoError(t, logger.Init("warn", "json"))
		anthRunUnsupportedMedia(t)
		return
	}
	anthRunUnsupportedMedia(t)

	text := anthLogChildOutput(t, "TestProviderMultimodalUnsupportedMedia", anthLogEnv)
	events := anthLogEvents(t, text, "ai_attachment_degraded")
	require.Len(t, events, 5, "one event per unsupported attachment")
	for _, ev := range events {
		assert.Equal(t, "unsupported_media", ev["reason"])
		assert.Equal(t, anthMessageID, ev["message_id"])
		assert.NotContains(t, ev, "conversation_id")
		assert.NotContains(t, ev, "attachment_id")
	}
	for _, forbidden := range []string{
		anthConvID, anthAttachID, anthOtherAttachID,
		"127.0.0.1", "https://", "image/bmp", "audio/wav", "application/zip", "pasta/", "anth-test-key",
	} {
		assert.NotContains(t, text, forbidden, "log must not carry URL, host, raw MIME or non-canonical ids")
	}
}

func anthRunUnsupportedMedia(t *testing.T) {
	t.Helper()
	srv := newAnthServer(t, map[string][]byte{
		"/foto.bmp":   []byte("BM-bmp"),
		"/scan.tiff":  []byte("II-tiff"),
		"/audio.wav":  []byte("RIFF-wav"),
		"/clipe.mp4":  []byte("ftypmp42"),
		"/pacote.zip": []byte("PK-zip"),
	}, anthReply{status: http.StatusOK, body: anthOKBody})
	atts := []service.MediaAttachment{
		{ID: anthAttachID, Type: "image", MimeType: "image/bmp", Filename: "pasta/foto.bmp", URL: srv.url("/foto.bmp")},
		{Type: "image", MimeType: "image/tiff", Filename: "pasta/scan.tiff", URL: srv.url("/scan.tiff")},
		{Type: "audio", MimeType: "audio/wav", Filename: "pasta/audio.wav", URL: srv.url("/audio.wav")},
		{Type: "video", MimeType: "video/mp4", Filename: "pasta/clipe.mp4", URL: srv.url("/clipe.mp4")},
		{Type: "document", MimeType: "application/zip", Filename: "pasta/pacote.zip", URL: srv.url("/pacote.zip")},
	}
	p := newAnthProvider(srv.srv.URL)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:     "claude-3-5-sonnet-20241022",
		MessageID: anthMessageID,
		Messages:  []service.Message{{Role: "user", Content: "olha", Attachments: atts}},
	})
	require.NoError(t, err)
	assert.Zero(t, srv.downloads(), "unsupported kind or MIME never triggers a GET")

	calls := srv.posts()
	require.Len(t, calls, 1)
	wire := anthDecodeRequest(t, calls[0].body)
	require.Len(t, wire.Messages, 1)
	blocks := anthContentBlocks(t, wire.Messages[0].Content)
	require.Len(t, blocks, 1, "all attachments degraded: a single text block")
	var text struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(blocks[0], &text))
	assert.Equal(t, "text", text.Type)
	assert.True(t, strings.HasPrefix(text.Text, "olha\n"), "message text preserved before the notes")
	for _, name := range []string{"pasta_foto.bmp", "pasta_scan.tiff", "pasta_audio.wav", "pasta_clipe.mp4", "pasta_pacote.zip"} {
		assert.Contains(t, text.Text, name, "note uses the sanitized filename")
	}
	assert.NotContains(t, text.Text, "pasta/", "raw path separators never reach the note")
	assert.Equal(t, 5, strings.Count(text.Text, "tipo não suportado pelo provedor"), "one provider-unsupported note per attachment")
	assert.NotContains(t, text.Text, "127.0.0.1")
}

func TestProviderMultimodalPartialDegradation(t *testing.T) {
	srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusOK, body: anthOKBody})
	p := newAnthProvider(srv.srv.URL)
	image := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png")}
	audio := service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: srv.url("/audio.wav")}
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "claude-3-5-sonnet-20241022",
		Messages: []service.Message{{
			Role:        "user",
			Content:     "olha",
			Attachments: []service.MediaAttachment{audio, image},
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, srv.downloads(), "only the supported attachment is fetched")
	calls := srv.posts()
	require.Len(t, calls, 1)
	wire := anthDecodeRequest(t, calls[0].body)
	blocks := anthContentBlocks(t, wire.Messages[0].Content)
	require.Len(t, blocks, 2, "text with the note first, media block after it")
	var text struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(blocks[0], &text))
	assert.Equal(t, "text", text.Type)
	assert.Equal(t, mediamap.CombineTextNotes("olha", []string{
		mediamap.AttachmentNote(audio, mediamap.ReasonUnsupportedMedia),
	}), text.Text)
	assert.Equal(t, `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+
		base64.StdEncoding.EncodeToString(anthPNG)+`"}}`, string(blocks[1]))
}

func TestProviderTextOnlyRepresentation(t *testing.T) {
	cases := []struct {
		name         string
		systemPrompt string
		wantSystem   string
	}{
		{"system_from_message", "", "sistema da mensagem"},
		{"explicit_system_override", "sistema explicito", "sistema explicito"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthServer(t, nil, anthReply{status: http.StatusOK, body: anthOKBody})
			p := newAnthProvider(srv.srv.URL)
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model:        "claude-3-5-sonnet-20241022",
				SystemPrompt: tc.systemPrompt,
				Messages: []service.Message{
					{Role: "system", Content: "sistema da mensagem"},
					{Role: "user", Content: "pergunta"},
					{Role: "assistant", Content: "resposta"},
					{Role: "user", Content: ""},
				},
			})
			require.NoError(t, err)
			calls := srv.posts()
			require.Len(t, calls, 1)
			wire := anthDecodeRequest(t, calls[0].body)
			assert.Equal(t, tc.wantSystem, wire.System)
			require.Len(t, wire.Messages, 3)
			assert.Equal(t, "user", wire.Messages[0].Role)
			assert.Equal(t, `[{"type":"text","text":"pergunta"}]`, string(wire.Messages[0].Content))
			assert.Equal(t, `[{"type":"text","text":"resposta"}]`, string(wire.Messages[1].Content))
			assert.Equal(t, `[{"type":"text"}]`, string(wire.Messages[2].Content), "empty content keeps the current block representation")
			assert.Zero(t, srv.downloads())
		})
	}
}
```

- [ ] **Step 2: Formatar e registrar o baseline vermelho**

Run: `gofmt -w internal/adapters/ai/anthropic/provider_multimodal_test.go`

Run: `go test ./internal/adapters/ai/anthropic/... -count=1`
Expected: FAIL to build (`unknown field AllowLocalEndpoints in struct literal of type ProviderConfig`). Registrar a saída.

## Phase 4: Provider — mapeamento multimodal e texto-only

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 4: `provider.go` — `Prepare` + `SupportsAnthropic`, blocos, notas e representação texto-only

**Depends on:** [3]

**Files:**
- Modify: `internal/adapters/ai/anthropic/provider.go:3-18` (imports), `:24-57` (`Provider`/`ProviderConfig`/`NewProvider`), `:142-226` (`Complete`) — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/anthropic -run '^TestProviderMultimodal|^TestProviderTextOnly|^TestProvider_Complete' -count=1` — expected PASS (fecha o vermelho da Task 3; regressão texto-only existente preservada).
- `go test ./internal/adapters/ai/anthropic/... -count=1` — expected PASS.
- `go vet ./internal/adapters/ai/anthropic/...` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.Prepare`, `mediamap.NewBudget`, `mediamap.SupportsAnthropic`, `mediamap.Prepared[ContentBlock]`, `mediamap.InputKind`, `mediamap.CombineTextNotes`; `egress.Policy`; `ContentBlock`/`ContentSource` da Task 2; testes/helpers da Task 3.
- Produces: `ProviderConfig.AllowLocalEndpoints bool` (default `false`); `Provider.allowLocal`; `currentAttachments(req) []service.MediaAttachment`; `buildMessages(req, prepared)` (Task 6 acrescenta o parâmetro `retry`); `attachmentContent(text, prepared)` (Task 6 acrescenta `retry`); `anthropicBlock(att, data, mimeType) (ContentBlock, int, string)`.

- [ ] **Step 1: Atualizar imports e configuração do provider**

Imports (`provider.go:3-18`):

```go
import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
)
```

Em `Provider` (`provider.go:24-28`), acrescentar o campo e em `ProviderConfig` (`provider.go:30-37`) o campo público:

```go
// Provider implements the AIProvider interface for Anthropic Claude
type Provider struct {
	client       *Client
	defaultModel string
	allowLocal   bool
}

// ProviderConfig holds configuration for the Anthropic provider
type ProviderConfig struct {
	APIKey       string
	BaseURL      string
	DefaultModel string
	Timeout      time.Duration
	RateLimit    int
	// AllowLocalEndpoints permits loopback/private media fetch destinations;
	// false keeps the restrictive egress default (wired by the builder).
	AllowLocalEndpoints bool
}
```

Em `NewProvider` (`provider.go:53-56`), passar o campo:

```go
	return &Provider{
		client:       NewClient(clientConfig),
		defaultModel: defaultModel,
		allowLocal:   config.AllowLocalEndpoints,
	}
```

- [ ] **Step 2: Reescrever `Complete` para preparar anexos e montar as mensagens**

Substituir a função `Complete` inteira (`provider.go:142-226`) por:

```go
// Complete generates a completion from messages
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	// Prepare the attachments of the current (last) message: only images
	// jpeg/png/gif/webp and PDF documents have an Anthropic block; any other
	// kind or MIME degrades locally with the provider-unsupported reason and no GET.
	attachments := currentAttachments(req)
	var prepared mediamap.Prepared[ContentBlock]
	if len(attachments) > 0 {
		var err error
		prepared, err = mediamap.Prepare(ctx, req, attachments, mediamap.NewBudget(),
			egress.Policy{AllowLocal: p.allowLocal}, mediamap.SupportsAnthropic, anthropicBlock)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
	}

	messages, systemPrompt := buildMessages(req, prepared)
	// Override with explicit system prompt if provided
	if req.SystemPrompt != "" {
		systemPrompt = req.SystemPrompt
	}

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

	// Build request
	msgReq := &MessageRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
		System:      systemPrompt,
	}

	// Call Anthropic API
	resp, err := p.client.CreateMessage(ctx, msgReq)
	if err != nil {
		return nil, fmt.Errorf("Anthropic completion failed: %w", err)
	}

	// Extract text content
	content := GetTextContent(resp)
	if content == "" {
		return nil, fmt.Errorf("no text content in Anthropic response")
	}

	latencyMs := time.Since(startTime).Milliseconds()

	// Map stop reason to finish reason
	finishReason := "stop"
	if resp.StopReason == "max_tokens" {
		finishReason = "length"
	} else if resp.StopReason == "stop_sequence" {
		finishReason = "stop"
	}

	return &service.CompletionResponse{
		Content:      content,
		Model:        resp.Model,
		TokensUsed:   resp.Usage.InputTokens + resp.Usage.OutputTokens,
		PromptTokens: resp.Usage.InputTokens,
		CompTokens:   resp.Usage.OutputTokens,
		FinishReason: finishReason,
		LatencyMs:    latencyMs,
	}, nil
}
```

- [ ] **Step 3: Acrescentar os helpers de mapeamento após `Complete`**

```go
// currentAttachments returns the attachments of the current (last) message:
// attachments of history messages are never sent.
func currentAttachments(req *service.CompletionRequest) []service.MediaAttachment {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].Attachments
}

// buildMessages maps the service messages to Anthropic messages: system
// messages fold into the system prompt, roles outside user and assistant
// become user, and only the current (last) message carries the prepared media
// blocks. Every message without attachments keeps the single text block
// representation of NewTextMessage (text-only representation unchanged).
func buildMessages(req *service.CompletionRequest, prepared mediamap.Prepared[ContentBlock]) ([]Message, string) {
	messages := make([]Message, 0, len(req.Messages))
	var systemPrompt string
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		if msg.Role == "system" {
			systemPrompt = msg.Content
			continue
		}
		// Anthropic only accepts "user" and "assistant" roles
		role := msg.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		content := []ContentBlock{{Type: "text", Text: msg.Content}}
		if i == last && len(msg.Attachments) > 0 {
			content = attachmentContent(msg.Content, prepared)
		}
		messages = append(messages, Message{Role: role, Content: content})
	}
	return messages, systemPrompt
}

// attachmentContent builds the current message content from the prepared
// attachments: the text block carries CombineTextNotes(text, notes) and comes
// first, followed by the media blocks in attachment order. When every
// attachment degraded the content is the single text block.
func attachmentContent(text string, prepared mediamap.Prepared[ContentBlock]) []ContentBlock {
	combined := mediamap.CombineTextNotes(text, prepared.Notes)
	if len(prepared.Parts) == 0 {
		return []ContentBlock{{Type: "text", Text: combined}}
	}
	blocks := make([]ContentBlock, 0, len(prepared.Parts)+1)
	if combined != "" {
		blocks = append(blocks, ContentBlock{Type: "text", Text: combined})
	}
	return append(blocks, prepared.Parts...)
}

// anthropicBlock builds the Anthropic content block of one fetched attachment:
// jpeg/png/gif/webp images become image blocks and PDF documents become
// document blocks, both with an inline base64 source (pure standard base64,
// no data URL prefix). SupportsAnthropic already filtered kind and MIME; the
// image media type is the normalized MIME resolved by mediamap.
func anthropicBlock(att service.MediaAttachment, data []byte, mimeType string) (ContentBlock, int, string) {
	block := ContentBlock{
		Type: "image",
		Source: &ContentSource{
			Type:      "base64",
			MediaType: mimeType,
			Data:      base64.StdEncoding.EncodeToString(data),
		},
	}
	if mediamap.InputKind(att) == "document" {
		block.Type = "document"
		block.Source.MediaType = "application/pdf"
	}
	return block, len(data), ""
}
```

- [ ] **Step 4: Formatar e verificar**

Run: `gofmt -w internal/adapters/ai/anthropic/provider.go`

Run: `go test ./internal/adapters/ai/anthropic -run '^TestProviderMultimodal|^TestProviderTextOnly|^TestProvider_Complete' -count=1`
Expected: PASS.

Run: `go test ./internal/adapters/ai/anthropic/... -count=1`
Expected: PASS.

Run: `go vet ./internal/adapters/ai/anthropic/...`
Expected: PASS.

## Phase 5: Testes do provider — retry e admissão

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 5: `provider_retry_test.go` — matriz de retry, GETs não repetidos, admissão e log

**Depends on:** [4]

**Files:**
- Create: `internal/adapters/ai/anthropic/provider_retry_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/anthropic -run '^TestProviderRetry|^TestProviderAdmission' -count=1` — expected to FAIL (comportamental): `TestProviderRetryTextOnly` e `TestProviderRetryFailureSanitizedAndReleasesAdmission` obtêm 1 POST em vez de 2; `TestProviderAdmissionLimitAndCancellation` não bloqueia no limite (`media_blocks_until_release` deveria retornar `DeadlineExceeded`); `TestProviderAdmissionHeldUntilRetryEnds` retorna erro em vez de sucesso. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers e constantes da Task 3 (`anthServer`, `newAnthServer`, `anthReply`, `newAnthProvider`, `anthDecodeRequest`, `anthContentBlocks`, `anthLogEvents`, `anthLogChildOutput`, `anthOKBody`, `anthPNG`, `anthMessageID`, `anthConvID`, `anthAttachID`, `anthOtherAttachID`); `mediamap.DefaultAdmission`, `mediamap.NewAdmission`, `mediamap.AdmissionLimit`, `mediamap.AttachmentNote`, `mediamap.RetryAttachmentNote`, `mediamap.CombineTextNotes`, `mediamap.ReasonUnsupportedMedia`; `APIStatusError` (Task 2).
- Produces: contrato comportamental de retry único texto-only, sem GET novo, com log `ai_multimodal_retry_text_only` apenas com `status`, `attachment_count` e `message_id` canônico; retry falho (duas rejeições 4xx) com exatamente dois POSTs, um GET, erro final sanitizado sem eco de mídia/URL/credencial e permissão liberada; admissão adquirida antes do primeiro GET, mantida até o fim do retry, cancelável via ctx e ignorada por texto-only.

- [ ] **Step 1: Escrever o arquivo de teste**

```go
package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

const anthRetryLogEnv = "ANTH_P3_RETRY_LOG_CHILD"

type anthRoundTripFunc func(*http.Request) (*http.Response, error)

func (f anthRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestProviderRetryTextOnly(t *testing.T) {
	if os.Getenv(anthRetryLogEnv) == "1" {
		require.NoError(t, logger.Init("warn", "json"))
		anthRunRetrySuccess(t)
		anthRunNoRetryCases(t)
		return
	}
	anthRunRetrySuccess(t)
	anthRunNoRetryCases(t)

	text := anthLogChildOutput(t, "TestProviderRetryTextOnly", anthRetryLogEnv)
	events := anthLogEvents(t, text, "ai_multimodal_retry_text_only")
	require.Len(t, events, 1, "exactly one retry event: the successful retry scenario only")
	ev := events[0]
	assert.EqualValues(t, http.StatusBadRequest, ev["status"])
	assert.EqualValues(t, 1, ev["attachment_count"], "only the attachment actually sent")
	assert.Equal(t, anthMessageID, ev["message_id"])
	assert.NotContains(t, ev, "conversation_id")
	assert.NotContains(t, ev, "attachment_id")
	for _, forbidden := range []string{
		anthConvID, anthAttachID, anthOtherAttachID,
		"foto.png", "audio.wav", "audio/wav", "image/png",
		"127.0.0.1", "https://", "anth-test-key",
	} {
		assert.NotContains(t, text, forbidden, "retry log must not carry URL, credential, media or non-canonical ids")
	}
}

func anthRunRetrySuccess(t *testing.T) {
	t.Helper()
	srv := newAnthServer(t,
		map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"invalid_request_error","message":"too many images"}}`},
		anthReply{status: http.StatusOK, body: anthOKBody},
	)
	p := newAnthProvider(srv.srv.URL)
	image := service.MediaAttachment{
		ID: anthAttachID, Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png"),
	}
	audio := service.MediaAttachment{
		ID: anthOtherAttachID, Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: srv.url("/audio.wav"),
	}
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:          "claude-3-5-sonnet-20241022",
		MessageID:      anthMessageID,
		ConversationID: anthConvID,
		SystemPrompt:   "sistema",
		Messages: []service.Message{
			{Role: "user", Content: "antes"},
			{Role: "assistant", Content: "resposta antes"},
			{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{image, audio}},
		},
		MaxTokens: 32,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "ok", resp.Content)

	calls := srv.posts()
	require.Len(t, calls, 2, "4xx with sent attachments retries exactly once")
	assert.Equal(t, 1, srv.downloads(), "the retry never repeats the media GET")

	first := anthDecodeRequest(t, calls[0].body)
	assert.Equal(t, "sistema", first.System)
	require.Len(t, first.Messages, 3)
	assert.Equal(t, `[{"type":"text","text":"antes"}]`, string(first.Messages[0].Content))
	firstBlocks := anthContentBlocks(t, first.Messages[2].Content)
	require.Len(t, firstBlocks, 2, "text with the degradation note plus the image block")
	var firstText struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(firstBlocks[0], &firstText))
	assert.Equal(t, "text", firstText.Type)
	assert.Equal(t, mediamap.CombineTextNotes("olha", []string{
		mediamap.AttachmentNote(audio, mediamap.ReasonUnsupportedMedia),
	}), firstText.Text)
	assert.Equal(t, `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+
		base64.StdEncoding.EncodeToString(anthPNG)+`"}}`, string(firstBlocks[1]))

	second := anthDecodeRequest(t, calls[1].body)
	assert.Equal(t, "sistema", second.System)
	require.Len(t, second.Messages, 3)
	assert.Equal(t, `[{"type":"text","text":"antes"}]`, string(second.Messages[0].Content))
	assert.Equal(t, `[{"type":"text","text":"resposta antes"}]`, string(second.Messages[1].Content))
	secondBlocks := anthContentBlocks(t, second.Messages[2].Content)
	require.Len(t, secondBlocks, 1, "the retry is text-only")
	var retryText struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(secondBlocks[0], &retryText))
	assert.Equal(t, "text", retryText.Type)
	assert.Equal(t, mediamap.CombineTextNotes("olha", []string{
		mediamap.AttachmentNote(audio, mediamap.ReasonUnsupportedMedia),
		mediamap.RetryAttachmentNote(image),
	}), retryText.Text)
	assert.NotContains(t, calls[1].body, `"source"`, "retry body carries no media block")
	assert.NotContains(t, calls[1].body, base64.StdEncoding.EncodeToString(anthPNG))
}

func anthRunNoRetryCases(t *testing.T) {
	t.Helper()
	imageAtt := func(url string) service.MediaAttachment {
		return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: url}
	}
	okReply := anthReply{status: http.StatusOK, body: anthOKBody}

	t.Run("4xx_without_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, nil,
			anthReply{status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`})
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model:    "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "só texto"}},
		})
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusBadRequest, statusErr.StatusCode)
		assert.Len(t, srv.posts(), 1, "no sent attachments means no retry")
	})

	t.Run("5xx_with_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
			anthReply{status: http.StatusInternalServerError, body: `{"type":"error","error":{"type":"api_error","message":"boom"}}`},
			okReply)
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(srv.url("/foto.png"))}}},
		})
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusInternalServerError, statusErr.StatusCode)
		assert.Len(t, srv.posts(), 1, "5xx is not a media rejection")
		assert.Equal(t, 1, srv.downloads())
	})

	t.Run("ambiguous_status_with_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
			anthReply{status: 399, body: `{"type":"error","error":{"type":"invalid_request_error","message":"?"}}`},
			okReply)
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(srv.url("/foto.png"))}}},
		})
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, 399, statusErr.StatusCode)
		assert.Len(t, srv.posts(), 1, "status outside 4xx does not retry")
	})

	t.Run("malformed_success_with_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
			anthReply{status: http.StatusOK, body: `{"content":[`},
			okReply)
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(srv.url("/foto.png"))}}},
		})
		require.Error(t, err)
		assert.Len(t, srv.posts(), 1, "a failure without a status does not retry")
	})

	t.Run("canceled_ctx_after_4xx_does_not_retry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var mu sync.Mutex
		posts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write(anthPNG)
				return
			}
			mu.Lock()
			posts++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"reject"}}`)
		}))
		defer server.Close()

		p := newAnthProvider(server.URL)
		base := p.client.httpClient.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		p.client.httpClient.Transport = anthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(req)
			if err == nil && req.Method == http.MethodPost {
				cancel()
			}
			return resp, err
		})

		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(server.URL + "/foto.png")}}},
		})
		require.Error(t, err)
		mu.Lock()
		assert.Equal(t, 1, posts, "a ctx canceled after the 4xx does not retry")
		mu.Unlock()
	})
}

func TestProviderAdmissionLimitAndCancellation(t *testing.T) {
	held := make([]func(), 0, mediamap.AdmissionLimit)
	t.Cleanup(func() {
		for _, rel := range held {
			rel()
		}
	})
	for i := 0; i < mediamap.AdmissionLimit; i++ {
		acqCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
		cancel()
		require.NoError(t, err)
		held = append(held, rel)
	}

	srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusOK, body: anthOKBody})
	p := newAnthProvider(srv.srv.URL)
	req := func() *service.CompletionRequest {
		return &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{{
					Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png"),
				}}}},
		}
	}

	t.Run("media_blocks_until_release", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := p.Complete(ctx, req())
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Zero(t, srv.downloads(), "admission is acquired before the first GET")
		assert.Empty(t, srv.posts())
	})

	t.Run("canceled_ctx_fails_immediately", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := p.Complete(ctx, req())
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, srv.downloads())
		assert.Empty(t, srv.posts())
	})

	t.Run("text_only_never_acquires", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model:    "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "só texto"}},
		})
		require.NoError(t, err, "text-only completion never waits on admission")
		assert.Len(t, srv.posts(), 1)
	})

	for _, rel := range held {
		rel()
	}
	held = nil

	t.Run("media_succeeds_after_release", func(t *testing.T) {
		_, err := p.Complete(context.Background(), req())
		require.NoError(t, err)
		assert.Equal(t, 1, srv.downloads())
		assert.Len(t, srv.posts(), 2)
	})
}

func TestProviderAdmissionHeldUntilRetryEnds(t *testing.T) {
	old := mediamap.DefaultAdmission
	mediamap.DefaultAdmission = mediamap.NewAdmission(1)
	t.Cleanup(func() { mediamap.DefaultAdmission = old })

	var mu sync.Mutex
	gets, posts := 0, 0
	heldErr := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			mu.Lock()
			gets++
			mu.Unlock()
			_, _ = w.Write(anthPNG)
			return
		}
		mu.Lock()
		posts++
		attempt := posts
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"reject"}}`)
			return
		}
		acqCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
		cancel()
		if err == nil {
			rel()
		}
		heldErr <- err
		_, _ = io.WriteString(w, anthOKBody)
	}))
	defer server.Close()

	p := newAnthProvider(server.URL)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "claude-3-5-sonnet-20241022",
		Messages: []service.Message{{Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{{
				Type: "image", MimeType: "image/png", Filename: "foto.png", URL: server.URL + "/foto.png",
			}}}},
	})
	require.NoError(t, err)
	require.Error(t, <-heldErr, "the permit must stay held during the retry")

	mu.Lock()
	assert.Equal(t, 2, posts)
	assert.Equal(t, 1, gets)
	mu.Unlock()

	acqCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
	require.NoError(t, err, "the permit must be released after the retry ends")
	rel()
}

func TestProviderRetryFailureSanitizedAndReleasesAdmission(t *testing.T) {
	old := mediamap.DefaultAdmission
	mediamap.DefaultAdmission = mediamap.NewAdmission(1)
	t.Cleanup(func() { mediamap.DefaultAdmission = old })

	const (
		echoSecret = "anth-media-echo-secret"
		urlSecret  = "anth-url-sig"
	)
	mediaBase64 := base64.StdEncoding.EncodeToString(anthPNG)
	reject := `{"type":"error","error":{"type":"invalid_request_error","message":"` + echoSecret + ` ` + urlSecret + ` foto.png ` + mediaBase64 + `"}}`
	srv := newAnthServer(t,
		map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusBadRequest, body: reject},
		anthReply{status: http.StatusBadRequest, body: reject},
	)
	p := newAnthProvider(srv.srv.URL)
	att := service.MediaAttachment{
		ID: anthAttachID, Type: "image", MimeType: "image/png", Filename: "foto.png",
		URL: srv.url("/foto.png") + "?sig=" + urlSecret,
	}
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:     "claude-3-5-sonnet-20241022",
		MessageID: anthMessageID,
		Messages: []service.Message{{Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{att}}},
	})
	require.Error(t, err)
	assert.Equal(t, "Anthropic completion failed: API error (400): invalid_request_error", err.Error())
	calls := srv.posts()
	require.Len(t, calls, 2, "one retry only: exactly two POSTs")
	require.Contains(t, calls[0].body, mediaBase64, "the rejection echoes the original media")
	assert.Equal(t, 1, srv.downloads(), "the failed retry never repeats the media GET")
	assert.NotContains(t, calls[1].body, `"source"`, "the retry body is text-only")
	assert.NotContains(t, calls[1].body, `"type":"image"`, "the retry body carries no media block")
	for _, forbidden := range []string{
		echoSecret, urlSecret, mediaBase64,
		"foto.png", "127.0.0.1", "anth-test-key", "http://", "https://",
	} {
		assert.NotContains(t, err.Error(), forbidden, "final error must not echo media, URL or credential")
	}
	acqCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
	require.NoError(t, err, "the permit must be released after the failed retry")
	rel()
}
```

- [ ] **Step 2: Formatar e registrar o baseline vermelho**

Run: `gofmt -w internal/adapters/ai/anthropic/provider_retry_test.go`

Run: `go test ./internal/adapters/ai/anthropic -run '^TestProviderRetry|^TestProviderAdmission' -count=1`
Expected: FAIL (comportamental, compila): o retry não acontece (`2 POSTs` vira `1`), a admissão não bloqueia (`media_blocks_until_release` não retorna `DeadlineExceeded`) e o retry não segura a permissão. Registrar a saída.

## Phase 6: Provider — admissão e retry texto-only

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: `provider.go` — admissão de mídia e retry texto-only único

**Depends on:** [5]

**Files:**
- Modify: `internal/adapters/ai/anthropic/provider.go:3-18` (imports), `Complete` (trecho de preparação e chamada da API), `buildMessages`/`attachmentContent` — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/anthropic/... -count=1` — expected PASS (fecha o vermelho da Task 5; suíte completa do pacote).
- `go vet ./internal/adapters/ai/anthropic/...` — expected PASS.
- `gofmt -l internal/adapters/ai/anthropic` — expected sem saída.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.DefaultAdmission.Acquire`, `mediamap.RetryEligible`, `mediamap.LogRetryTextOnly`, `mediamap.StatusError`, `mediamap.RetryAttachmentNote`; testes da Task 5.
- Produces: `Complete` adquire a admissão antes do primeiro GET quando a mensagem atual tem anexos (release via `defer` no fim do retry), faz no máximo um retry texto-only em `ctx.Err() == nil && RetryEligible(err, len(prepared.Sent))`, loga `ai_multimodal_retry_text_only` via `LogRetryTextOnly` e reconstrói as mensagens sem novo GET; `buildMessages(req, prepared, retry bool)` e `attachmentContent(text, prepared, retry bool)`.

- [ ] **Step 1: Adicionar `"errors"` aos imports**

No bloco de imports do `provider.go`, inserir `"errors"` entre `"encoding/json"` e `"fmt"` (grupo stdlib, ordem alfabética):

```go
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
```

- [ ] **Step 2: Adquirir a admissão antes da preparação dos anexos**

Em `Complete`, substituir o trecho desde `attachments := currentAttachments(req)` até o fim do bloco `if len(attachments) > 0 { ... }` da preparação por:

```go
	attachments := currentAttachments(req)
	if len(attachments) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
		// Held across the preparation GETs and the whole text-only retry.
		defer release()
	}
	var prepared mediamap.Prepared[ContentBlock]
	if len(attachments) > 0 {
		var err error
		prepared, err = mediamap.Prepare(ctx, req, attachments, mediamap.NewBudget(),
			egress.Policy{AllowLocal: p.allowLocal}, mediamap.SupportsAnthropic, anthropicBlock)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
	}
```

- [ ] **Step 3: Adicionar o parâmetro `retry` a `buildMessages`/`attachmentContent`**

Substituir `buildMessages` e `attachmentContent` por:

```go
// buildMessages maps the service messages to Anthropic messages: system
// messages fold into the system prompt, roles outside user and assistant
// become user, and only the current (last) message carries the prepared media
// blocks. Every message without attachments keeps the single text block
// representation of NewTextMessage (text-only representation unchanged). On
// the text-only retry the current message becomes the single text block with
// the degradation notes plus the withdrawal note of each sent attachment.
func buildMessages(req *service.CompletionRequest, prepared mediamap.Prepared[ContentBlock], retry bool) ([]Message, string) {
	messages := make([]Message, 0, len(req.Messages))
	var systemPrompt string
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		if msg.Role == "system" {
			systemPrompt = msg.Content
			continue
		}
		// Anthropic only accepts "user" and "assistant" roles
		role := msg.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		content := []ContentBlock{{Type: "text", Text: msg.Content}}
		if i == last && len(msg.Attachments) > 0 {
			content = attachmentContent(msg.Content, prepared, retry)
		}
		messages = append(messages, Message{Role: role, Content: content})
	}
	return messages, systemPrompt
}

// attachmentContent builds the current message content from the prepared
// attachments: the text block carries CombineTextNotes(text, notes) and comes
// first, followed by the media blocks in attachment order. When every
// attachment degraded, or on the text-only retry, the content is the single
// text block.
func attachmentContent(text string, prepared mediamap.Prepared[ContentBlock], retry bool) []ContentBlock {
	notes := prepared.Notes
	if retry {
		notes = make([]string, 0, len(prepared.Notes)+len(prepared.Sent))
		notes = append(notes, prepared.Notes...)
		for _, att := range prepared.Sent {
			notes = append(notes, mediamap.RetryAttachmentNote(att))
		}
	}
	combined := mediamap.CombineTextNotes(text, notes)
	if retry || len(prepared.Parts) == 0 {
		return []ContentBlock{{Type: "text", Text: combined}}
	}
	blocks := make([]ContentBlock, 0, len(prepared.Parts)+1)
	if combined != "" {
		blocks = append(blocks, ContentBlock{Type: "text", Text: combined})
	}
	return append(blocks, prepared.Parts...)
}
```

- [ ] **Step 4: Ajustar a chamada na primeira tentativa e acrescentar o retry único em `Complete`**

Trocar `messages, systemPrompt := buildMessages(req, prepared)` por `messages, systemPrompt := buildMessages(req, prepared, false)`. Em seguida, substituir o bloco da chamada da API (`resp, err := p.client.CreateMessage(ctx, msgReq)` ... `if err != nil { return nil, fmt.Errorf("Anthropic completion failed: %w", err) }`) por:

```go
	// Call Anthropic API
	resp, err := p.client.CreateMessage(ctx, msgReq)
	if err != nil {
		// A rejection with attachments sent (4xx) retries exactly once as
		// text-only from the prepared pieces: no new GET and the text gains
		// the withdrawal note of each sent attachment (R5).
		if ctx.Err() != nil || !mediamap.RetryEligible(err, len(prepared.Sent)) {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
		var statusErr mediamap.StatusError
		if errors.As(err, &statusErr) {
			mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), len(prepared.Sent))
		}
		retryMessages, _ := buildMessages(req, prepared, true)
		msgReq.Messages = retryMessages
		resp, err = p.client.CreateMessage(ctx, msgReq)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
	}
```

- [ ] **Step 5: Formatar e verificar**

Run: `gofmt -w internal/adapters/ai/anthropic/provider.go`

Run: `go test ./internal/adapters/ai/anthropic/... -count=1`
Expected: PASS.

Run: `go vet ./internal/adapters/ai/anthropic/...`
Expected: PASS.

Run: `gofmt -l internal/adapters/ai/anthropic`
Expected: sem saída.

## Gate final (critérios de aceite da spec)

Executar só após a Task 6 aprovada e commitada, na branch da spec:

- [ ] **Testes:** `go test ./internal/adapters/ai/anthropic/... -count=1` — PASS (verde).
- [ ] **Compilação externa:** `go build ./...` — PASS (o campo novo de `ProviderConfig` não quebra o builder existente em `cmd/server/main.go`).
- [ ] **Lint:** `golangci-lint run ./internal/adapters/ai/anthropic/...` limpo nos arquivos da spec. No ambiente atual o binário global v1.64.8 falha no typecheck com Go 1.27.4 (pré-existente); aplicar o procedimento documentado nos planos E0–E3/V6/V7 (binário isolado v2.16.0 + config v2 espelho + `--new-from-rev`). Se indisponível, registrar a exceção no PR e rodar `go vet ./internal/adapters/ai/anthropic/...`, `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/adapters/ai/anthropic/...` e `gofmt -l internal/adapters/ai/anthropic` — todos limpos.
- [ ] **Sem texto/corpo upstream em erros:** `TestClient_CreateMessage_Error`, `TestAPIStatusError_NoUpstreamContent`, `TestClient_CreateMessage_HostileSuccessResponse`, `TestClient_CreateMessage_ExternalRedirectBlocked`, `TestProviderRetryFailureSanitizedAndReleasesAdmission` e `TestProviderRetryTextOnly` (log) verdes; revisão manual: nenhum `fmt.Errorf` do pacote interpola `apiErr.Error.Message`, corpo de resposta ou `Location`; decodificação de 200 via `upstreamerr.InvalidResponse` e leitura de 200 via `upstreamerr.ReadSuccessBody`.
- [ ] **Sem `unsupported_media` fora de log/nota:** `git grep -n "unsupported_media" -- internal/adapters/ai/anthropic` retorna apenas uma linha — `assert.Equal(t, "unsupported_media", ev["reason"])` em `provider_multimodal_test.go`; `client.go`, `provider.go` e os demais testes não contêm o literal.
- [ ] **Escopo:** `git diff --name-only <base-da-spec>..HEAD` mostra apenas os 5 arquivos da seção "Arquivos tocados" + este plano; `git diff --check` sem saída; nenhum arquivo não rastreado (`web/admin/AGENTS.md`, `web/admin/CLAUDE.md`, `.tmp-genhash/`) em commits (controller).
- [ ] **Aprovação:** PR da spec revisado e aprovado pelo `revisor-senior` (gate de merge, etapa 5 do orquestrador).

## Riscos e pontos de atenção

- **Lint global incompatível com Go 1.27.4:** já documentado como pré-existente nos planos E0–E3/V6/V7; não alterar `.golangci.yml` nem atualizar o binário global. O gate do PR deve registrar o procedimento/fallback usado.
- **Estado global em testes:** `mediamap.DefaultAdmission` é processo-wide e `logger.Init` é global. Os testes de admissão não usam `t.Parallel`; o teste que troca `DefaultAdmission` restaura via `t.Cleanup`; testes de log usam subprocesso (`os.Args[0]`) como nos testes F0/openai. Não adicionar `t.Parallel` nesses arquivos.
- **Mudança de mensagem de erro:** `client_test.go:170` foi o único teste que exigia texto upstream; `provider_test.go:211` asserta só o prefixo `"Anthropic completion failed"` e continua verde. `upstreamerr.Wrap` continua reconhecendo o prefixo `"API error (<status>)"` em `APIStatusError.Error()`. A resposta 200 agora é lida por `upstreamerr.ReadSuccessBody` (limite 8 MiB; excesso → `gateway response exceeds size limit`) e falha de decodificação vira `upstreamerr.InvalidResponse` (`invalid response from gateway`), sem valores upstream no erro.
- **`ErrorType` em allowlist:** tipos fora da lista documentada são omitidos; `Error()` vira `"API error (<status>)"`. Mensagem e corpo nunca são lidos no erro (corpo não-200 limitado a 8 KiB só para o tipo). Se a Anthropic adicionar novo tipo documentado, atualizar `knownErrorTypes` — `shortcut: lista fixa dos 8 tipos documentados; revisar se o provider publicar um tipo novo`.
- **MIME declarado vazio:** `Prepare` (F0) chama `SupportsAnthropic(InputKind(att), media.NormalizeMIME(att.MimeType))` antes do GET; anexo `image` sem `MimeType` declarado degrada `unsupported_media` sem GET mesmo que os bytes sejam PNG. É comportamento do contrato F0 (`mediamap` não é tocado pela P3); registrar no PR se o revisor questionar.
- **Sem contagem local de limites externos:** um excedente de imagens/páginas do provider retorna 4xx → retry texto-only único; nenhum teste local conta páginas/imagens (decisão da spec).
- **Redirect same-origin permitido:** `egress.SameOriginRedirect` bloqueia host/esquema diferente e cadeia > 5, mas permite 307/308 para o mesmo host configurado (o corpo é reenviado ao mesmo origin). A spec exige bloquear host diferente do endpoint configurado.
- **Admissão com anexos todos degradados:** a permissão é adquirida antes de saber se algum anexo vence o predicado (é preciso antes do primeiro GET); completions sem anexos nunca adquirem. Sem deadlock: `Acquire` é cancelável por ctx e o release é `defer`.
- **Ordem das tasks:** todas as tasks escrevem no mesmo pacote (`anthropic`), que compila `_test.go` em conjunto; a cadeia `Depends on:` é obrigatória para evitar dois subagentes no mesmo pacote/arquivo e janelas de compilação ambíguas.
- **Profundidade do retry:** `Complete` nunca repete o segundo POST; falha do retry é propagada embrulhada (sem URL/credencial/mídia) conforme a G exigirá no escalonamento.
