# Plano de Implementação — P5 OpenCode Go/Zen: inferência multimodal (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **Revisão (pós-P2, commit `faa3e643`):** a premissa original da decisão #3 ("`*upstreamerr.UpstreamError` sem `HTTPStatus()`") ficou obsoleta: a P2 adicionou `HTTPStatus()` a `*UpstreamError` (`upstreamerr.go:219–230`), tornando-o `mediamap.StatusError`. Foram corrigidos a decisão #3, o baseline esperado da Task 1 e o Step 3 da Task 2 (portador local de diagnóstico sem `HTTPStatus` em timeout/cancelamento). As asserções da Task 1 não mudaram. Seções tocadas estão marcadas com **Revisão (pós-P2)**.

**Goal:** O adapter OpenCode (gateways Go/Zen, wire OpenAI-compatible) passa a enviar anexos inline na completion com admissão de mídia, retry texto-only único, degradação local pelo `mediamap` e separação entre o tipo de mensagem de entrada (`Content any`) e o de resposta (`Content string`).

**Architecture:** `internal/adapters/ai/opencode/client.go` mantém o wire HTTP do gateway e separa `chatMessage` (entrada, `Content any`: string ou `[]mediamap.ChatPart`) de `chatResponseMessage` (resposta, `Content string`), além de tipificar localmente o status HTTP dos erros não-200 sem texto upstream. `internal/adapters/ai/opencode/provider.go` adiciona `AllowLocalEndpoints` (egress default restritivo consumido no fetch de mídia), mapeia apenas a mensagem atual via `mediamap.PrepareChatMessage` + `SupportsAll` + `ChatContentParts`, adquire `mediamap.DefaultAdmission` antes do primeiro GET quando há anexos (release via defer até o fim do retry) e, em 4xx com anexos efetivamente enviados, reconstrói uma vez o corpo texto-only a partir das notas (sem novo download) com `mediamap.RetryEligible`/`LogRetryTextOnly`. Sessão (`x-opencode-session`) e redirect (`egress.SameOriginRedirect`) existentes ficam inalterados.

**Tech Stack:** Go 1.26 (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/json`, `encoding/base64`, `github.com/google/uuid`, `internal/adapters/ai/mediamap` (F0), `internal/adapters/ai/upstreamerr`, `internal/egress`, `internal/application/service`, `internal/media`, `pkg/logger`, `go.uber.org/zap`, `golangci-lint` (`.golangci.yml`).

## Global Constraints

- Admissão: `mediamap.DefaultAdmission.Acquire(ctx)` antes do primeiro GET e mantida até o fim do retry; texto-only nunca adquire; release via `defer`.
- Egress default restritivo (`egress.Policy{AllowLocal: false}`); o campo `AllowLocalEndpoints` é implementado e consumido pela P5; o wiring dos builders em `cmd/server/main.go` é da G.
- Erros tipados sem texto upstream; POST sem redirect externo (`egress.SameOriginRedirect`); escalonamento sem URL, credencial ou mídia (inclusive no retry falho).
- Tetos de 64 MiB por mídia e agregado (`media.MaxMediaBytes` / `mediamap.NewBudget`); filename sempre sanitizado (`media.SafeFilename` via `mediamap`); logs só com `message_id` UUID canônico, nunca URL, credencial, bytes, MIME cru ou ids não canônicos.
- Texto-only preserva a representação original byte-idêntica (content string; resposta `Content string`).
- Degradação apenas com os motivos fechados do `mediamap` (`invalid_url`/`too_large`/`empty_download`/`fetch_failed`); sem `unsupported_media` (m6 — todos os tipos são enviados).
- Sessão OpenCode (`x-opencode-session`): header e comportamento existentes inalterados.
- Escopo de arquivos: apenas `internal/adapters/ai/opencode/**`; não tocar `mediamap/**`, `openai/**`, `upstreamerr/**`, `cmd/server/main.go`, use case nem os testes/fixtures existentes `client_test.go`/`provider_test.go`.
- Commits apenas pelo controller, um arquivo por task, com code graph atualizado antes de cada commit.
- Critérios de aceite: `go test ./internal/adapters/ai/opencode/... -count=1` verde; `golangci-lint run ./internal/adapters/ai/opencode/...` limpo nos arquivos da spec; sessão OpenCode intocada.

## Escopo

**Dentro:**
- `internal/adapters/ai/opencode/client.go` — split de tipos de entrada/resposta (m2) e tipagem local do status HTTP dos erros não-200 (sem texto upstream).
- `internal/adapters/ai/opencode/provider.go` — `AllowLocalEndpoints` no `ProviderConfig`, mapeamento multimodal, admissão e retry texto-only único.
- Testes novos em `internal/adapters/ai/opencode/`: `chat_contract_test.go`, `multimodal_test.go`, `multimodal_retry_test.go`.

**Fora:**
- `internal/adapters/ai/mediamap/**`, `internal/adapters/ai/openai/**`, `internal/adapters/ai/upstreamerr/**` (consumidos; `upstreamerr` é propriedade da P2);
- use case, wiring (`cmd/server/main.go` — builder de egress é da G), demais adapters;
- alterações em `client_test.go` e `provider_test.go` (fixtures de resposta e testes de sessão existentes ficam intocados).

## Decisões de design (código real pós-F0 vs. esboço da spec)

1. **Contrato real do `mediamap` (F0 pós-revisão):** `mediamap.PrepareChatMessage(ctx, req, atts, budget, policy, supports)` devolve `Prepared[ChatPart]{Parts, Notes, Sent, Remaining}`; `ChatContentParts(text, notes, media)` monta o array com a parte `text` primeiro; `SupportsAll` é o predicado da família OpenAI (sempre `true` — todos os tipos são enviados, sem `unsupported_media`); `RenewBudget` não existe — usa-se `mediamap.NewBudget()` (64 MiB); `RetryAttachmentNote(att)` gera a nota de retirada do retry. `mediamap.BuildChatAttachment` foi removida na revisão pós-execução — não é usada.
2. **Admissão real:** `mediamap.DefaultAdmission.Acquire(ctx)` devolve `(release func(), err error)` com `release` vinculado à aquisição (`sync.Once`); `AdmissionLimit = 2`. O provider adquire antes de `PrepareChatMessage` (primeiro GET) quando a mensagem atual (última) tem anexos, libera via `defer release()` (mantida até o fim do retry) e nunca adquire em texto-only.
3. **Erro tipado sem texto upstream (revisão pós-P2):** a P2 adicionou `HTTPStatus()` a `*upstreamerr.UpstreamError` (`upstreamerr.go:219–230`), então ele já implementa `mediamap.StatusError` em toda resposta não-200. O wrapper local `statusError{status int, err error}` expõe o status confirmado pelos headers (inclusive com corpo truncado) e é aplicado a toda falha não-200, exceto timeout/cancelamento da leitura. `bodyReadRecorder` captura a causa descartada por `upstreamerr.ReadHTTPError`; `bodyReadFailure{diag string, cause error}` renderiza só o diagnóstico sanitizado (`SanitizedUpstreamDiagnostic()`/`Error()`) e expõe a causa via `Unwrap() error`, sem envolver o `*UpstreamError` e sem implementar `HTTPStatus()`. Apenas timeout/cancelamento da leitura retornam `bodyReadFailure` sem `statusError`, impedindo retry; corpo truncado retorna `statusError{status, bodyReadFailure}`.
4. **Redirect de POST:** o client já usa `CheckRedirect: egress.SameOriginRedirect` (`client.go:38`), e `TestClient_Chat_BlocksCrossOriginRedirect` já cobre 307 texto-only. Nenhuma mudança de produção é necessária; a P5 adiciona testes 307/308 com POST multimodal garantindo que o host externo não recebe a requisição.
5. **Sessão (`x-opencode-session`):** comportamento existente intocado. A P5 calcula `p.sessionFor(req.ConversationID)` uma vez por `Complete` e reutiliza o mesmo valor no POST de retry (uma completion = uma sessão); requisições únicas Go/Zen mantêm exatamente o comportamento atual (testes existentes não mudam).
6. **Mensagem atual apenas:** apenas a última mensagem de `req.Messages` mapeia `Attachments` (mesma convenção do use case e do F0/P1; anexos de histórico estão fora de escopo). A condição de admissão é a mesma: a última mensagem tem `len(Attachments) > 0`.
7. **Texto-only byte-idêntico:** `chatMessage.Content` é `any`; string sem anexos serializa exatamente como o tipo `string` anterior; com nenhum anexo efetivamente enviado (todos degradados) o content continua string (texto original + notas de degradação); com partes enviadas vira `[]mediamap.ChatPart`. Resposta (fixtures `okChatBody`/`chatCompletionJSON` de `client_test.go`/`provider_test.go`) permanece decodificada em `chatResponseMessage.Content string`, sem alteração de fixture.
8. **Egress da mídia:** novo campo `ProviderConfig.AllowLocalEndpoints bool` (default `false`, restritivo) armazenado em `Provider.allowLocal` e consumido como `egress.Policy{AllowLocal: p.allowLocal}` no `PrepareChatMessage`. A G encaminha o snapshot em `cmd/server/main.go:2628–2638`; a P5 não toca esse arquivo.
9. **Reconstrução do retry:** `Prepare` roda uma única vez; para o retry, `chatMessages` devolve já a mensagem substituta texto-only da última mensagem (texto original + notas de degradação + notas de retirada via `RetryAttachmentNote`), sem novo GET, sem novo log de degradação e sem novo débito. O retry só existe quando `sent > 0` (`retryLast != nil`), `errors.As` encontra `mediamap.StatusError`, `mediamap.RetryEligible(err, sent)` é verdadeiro e `ctx.Err() == nil`. Se o contexto terminou após a leitura, propagar `ctx.Err()` antes do log e do retry. A segunda falha propaga sem segundo retry.

## Arquivos da P5 (lista completa e definitiva)

- Modificar: `internal/adapters/ai/opencode/client.go` (Task 2)
- Modificar: `internal/adapters/ai/opencode/provider.go` (Tasks 4 e 6)
- Criar: `internal/adapters/ai/opencode/chat_contract_test.go` (Task 1)
- Criar: `internal/adapters/ai/opencode/multimodal_test.go` (Task 3)
- Criar: `internal/adapters/ai/opencode/multimodal_retry_test.go` (Task 5)

Não alterar: `client_test.go`, `provider_test.go` (fixtures de resposta e testes de sessão existentes), `mediamap/**`, `openai/**`, `upstreamerr/**`, `cmd/server/main.go`, use case.

## Rastreabilidade requisitos → tasks

| Requisito da spec P5 | Tasks |
|---|---|
| 1. Split de tipos (m2) — entrada `Content any` / resposta `Content string`; fixtures intactas | 1 (contrato), 2 |
| 2. Mapeamento — `PrepareChatMessage` + `SupportsAll`; imagem → `image_url`, áudio → `input_audio`, demais → `file`; sem anexos content string byte-idêntico | 3 (testes), 4 |
| 3. Admissão — `Acquire` antes do primeiro GET, release defer até o fim do retry, texto-only não adquire | 3 (testes de bloqueio/cancelamento/texto-only/concorrência), 4 (implementação), 5 (teste de retenção no retry), 6 (retry) |
| 4. Retry — 4xx com anexos enviados → 1 reconstrução texto-only (sem re-download) + log; 4xx sem anexos/5xx/timeout/cancelamento propagam; status HTTP disponível sem texto upstream | 1 (contrato de status e corpo ilegível), 2 (tipagem + `bodyReadFailure`), 5 (matriz de retry/log/hostil/sessão/corpo 4xx ilegível após headers), 6 |
| Testes: timeout/cancelamento após headers 4xx preservam a causa e não são retryable | 1 (`TestChatContractBodyReadFailure`), 5 (`TestOpencodeMultimodalRetryNoRetryBodyReadFailure`) |
| Testes: 4xx truncado mantém o status e permite um retry; cancelamento após leitura completa impede retry e log | 1 (`TestChatContractBodyReadFailure`), 5 (`TestOpencodeMultimodalRetryTruncated`, `TestOpencodeMultimodalRetryCanceledAfterRead`) |
| 5. Degradação — motivos fechados, nota no prompt, sem `unsupported_media` | 3, 4 |
| 6. Redirect de POST — verificar proteção e cobrir 307/308 externos | 2 (verificação: já protegido em `client.go:38`), 5 (testes 307/308) |
| Testes: payload por tipo + GET único + débito real | 3, 5 (`TestOpencodeMultimodalDebitReal`) |
| Testes: regressão texto-only byte-idêntica; resposta `Content string` | 1, 2, 3 |
| Testes: admissão (limite, cancelamento, texto-only, duas conversas) | 3, 5 |
| Critérios de aceite: `go test` verde, `golangci-lint` limpo, sessão intocada | Gate final |

---

## Phase 1: Contratos e testes de base

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched immediately.

### Task 1: `chat_contract_test.go` — contrato do split de tipos e do erro com status

**Depends on:** [] — global numeric task IDs; `[]` if this task waits for nothing

**Files:**
- Create: `internal/adapters/ai/opencode/chat_contract_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/opencode -run '^TestChatContract' -count=1` — expected FAIL: `TestChatContractInputContent` (`chatMessage.Content` ainda é `string`), `TestChatContractResponseStrictText` (`chatChoice.Message` ainda é `chatMessage`) e `TestChatContractBodyReadFailure` (`upstreamerr.ReadHTTPError` descarta a causa da leitura; timeout/cancelamento após headers 4xx não preservam a causa para `errors.Is`/`Timeout()` e ainda expõem o status do `*UpstreamError`). **Revisão (pós-P2):** `TestChatContractStatusError` já PASSA antes da Task 2 porque a P2 deu `HTTPStatus()` a `*upstreamerr.UpstreamError`; o contrato continua pinando status + diagnóstico sanitizado. Os testes vermelhos são o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `chatMessage`, `chatRequest`, `chatResponse`, `chatChoice`, `newClient`, `newChatRequest`, `okChatBody` (existentes no pacote), `mediamap.StatusError`, `mediamap.RetryEligible`.
- Produces: contrato executável do split (entrada `Content any` com string byte-idêntica e array de partes; resposta `chatResponseMessage` com `Content string` estrito), do status HTTP tipado no erro do gateway e da falha de leitura de corpo não-200 após headers (timeout/cancelamento preservados sem retry; `io.ErrUnexpectedEOF` preservado com status 400 elegível). A Task 5 reutiliza `readGateTransport` e `writeTruncatedBadRequest(w http.ResponseWriter)`.

- [ ] **Step 1: Write the test file**

```go
package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
)

// TestChatContractInputContent pins the input contract: chatMessage.Content is
// any so text-only stays a JSON string (byte-identical) and attachments
// serialize as a []mediamap.ChatPart array.
func TestChatContractInputContent(t *testing.T) {
	content, ok := reflect.TypeOf(chatMessage{}).FieldByName("Content")
	require.True(t, ok)
	require.Equal(t, reflect.Interface, content.Type.Kind(),
		"chatMessage.Content (entrada) deve ser any: string sem anexos, []mediamap.ChatPart com anexos")

	msg := chatMessage{Role: "user"}
	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf("oi"))
	raw, err := json.Marshal(chatRequest{Model: "m", Messages: []chatMessage{msg}})
	require.NoError(t, err)
	assert.Equal(t, `{"model":"m","messages":[{"role":"user","content":"oi"}]}`, string(raw))

	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf([]mediamap.ChatPart{{Type: "text", Text: "oi"}}))
	raw, err = json.Marshal(chatRequest{Model: "m", Messages: []chatMessage{msg}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"oi"}]}]}`, string(raw))
}

// TestChatContractResponseStrictText pins the response contract: chatChoice
// decodes its message with the response type (Content string), numeric content
// is rejected and the existing response fixture still decodes.
func TestChatContractResponseStrictText(t *testing.T) {
	message, ok := reflect.TypeOf(chatChoice{}).FieldByName("Message")
	require.True(t, ok)
	assert.Equal(t, "chatResponseMessage", message.Type.Name(),
		"chatChoice.Message deve usar o tipo de resposta separado da entrada")
	content, ok := message.Type.FieldByName("Content")
	require.True(t, ok)
	assert.Equal(t, reflect.String, content.Type.Kind(),
		"resposta decodifica content estritamente como string")

	var resp chatResponse
	require.NoError(t, json.Unmarshal([]byte(okChatBody), &resp), "fixture de resposta inalterada continua decodificável")
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "pong", resp.Choices[0].Message.Content)

	require.Error(t, json.Unmarshal([]byte(`{"choices":[{"message":{"role":"assistant","content":42}}]}`), &resp),
		"content numérico na resposta não pode ser aceito")
}

// TestChatContractStatusError pins that a gateway non-200 error carries the
// HTTP status for mediamap.RetryEligible while keeping the sanitized
// diagnostic free of upstream free text.
func TestChatContractStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"RateLimitError","message":"quota exceeded for sk-oc-contract"}}`)
	}))
	defer srv.Close()

	c := newClient(srv.URL, "sk-oc-contract", 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")
	require.Error(t, err)
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr, "erro do gateway carrega o status HTTP para RetryEligible")
	assert.Equal(t, http.StatusTooManyRequests, statusErr.HTTPStatus())

	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	assert.Equal(t, "API error (429): RateLimitError: message withheld: free text not redactable", diag.SanitizedUpstreamDiagnostic())
	assert.NotContains(t, err.Error(), "sk-oc-contract")
	assert.NotContains(t, err.Error(), "quota exceeded")
}

// newHangingErrorServer answers 400 headers immediately and leaves the body
// open until the request context ends, so the client enters the body read of
// the non-200 branch and only then hits timeout or cancellation.
func newHangingErrorServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// readGateTransport signals when the first Read of the response body starts,
// so cancellation tests act strictly after the 4xx headers were processed.
type readGateTransport struct {
	base   http.RoundTripper
	once   sync.Once
	readCh chan struct{}
}

func (t *readGateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &readGateBody{ReadCloser: resp.Body, once: &t.once, readCh: t.readCh}
	return resp, nil
}

type readGateBody struct {
	io.ReadCloser
	once   *sync.Once
	readCh chan struct{}
}

func (b *readGateBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.readCh) })
	return b.ReadCloser.Read(p)
}

func assertSanitizedBodyReadFailure(t *testing.T, err error) {
	t.Helper()
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	assert.Equal(t, "API error (400): body unavailable: redaction not guaranteed", diag.SanitizedUpstreamDiagnostic())
	assert.Contains(t, err.Error(), "API error (400)")
	assert.NotContains(t, err.Error(), "sk-oc-contract")
}

func writeTruncatedBadRequest(w http.ResponseWriter) {
	w.Header().Set("Content-Length", "100")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte("private-upstream-text"))
}

// Truncation preserves the confirmed status; timeout and cancellation veto retry.
func TestChatContractBodyReadFailure(t *testing.T) {
	t.Run("4xx truncado preserva status e causa", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeTruncatedBadRequest(w)
		}))
		t.Cleanup(srv.Close)
		c := newClient(srv.URL, "sk-oc-contract", 0)
		_, err := c.chat(context.Background(), newChatRequest(), "")
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		assertSanitizedBodyReadFailure(t, err)
		assert.NotContains(t, err.Error(), "private-upstream-text")
		var statusErr mediamap.StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
		assert.True(t, mediamap.RetryEligible(err, 1))
	})

	t.Run("timeout apos headers 4xx", func(t *testing.T) {
		srv := newHangingErrorServer(t)
		c := newClient(srv.URL, "sk-oc-contract", 100*time.Millisecond)
		_, err := c.chat(context.Background(), newChatRequest(), "")
		require.Error(t, err)
		assertSanitizedBodyReadFailure(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded, "timeout da leitura preservado")
		var timeoutErr interface{ Timeout() bool }
		require.ErrorAs(t, err, &timeoutErr)
		assert.True(t, timeoutErr.Timeout())
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr), "timeout não expõe status para retry")
		assert.False(t, mediamap.RetryEligible(err, 1))
	})

	t.Run("cancelamento apos headers 4xx", func(t *testing.T) {
		srv := newHangingErrorServer(t)
		c := newClient(srv.URL, "sk-oc-contract", 0)
		gate := &readGateTransport{base: http.DefaultTransport, readCh: make(chan struct{})}
		c.httpClient.Transport = gate
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := c.chat(ctx, newChatRequest(), "")
			done <- err
		}()
		select {
		case <-gate.readCh:
		case <-time.After(2 * time.Second):
			t.Fatal("leitura do corpo 4xx não iniciou")
		}
		cancel()
		err := <-done
		require.Error(t, err)
		assertSanitizedBodyReadFailure(t, err)
		assert.ErrorIs(t, err, context.Canceled, "cancelamento da leitura preservado")
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr))
		assert.False(t, mediamap.RetryEligible(err, 1))
	})
}
```

- [ ] **Step 2: Run the contract and record the failing baseline**

Run: `go test ./internal/adapters/ai/opencode -run '^TestChatContract' -count=1`

Expected: FAIL em `TestChatContractInputContent`, `TestChatContractResponseStrictText` e `TestChatContractBodyReadFailure` (Content ainda string; resposta ainda usa `chatMessage`; causa da leitura do corpo 4xx descartada e status ainda exposto em cancelamento). **Revisão (pós-P2):** `TestChatContractStatusError` PASSA (a P2 já dá `HTTPStatus()` a `*upstreamerr.UpstreamError`).

## Phase 2: Split de tipos e erro tipado no client

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: `client.go` — split `chatMessage`/`chatResponseMessage` e `statusError`

> **Revisão (pós-P2):** Step 3 corrigido — `bodyReadFailure` carrega o diagnóstico como texto, sem envolver `*upstreamerr.UpstreamError` (que desde a P2 implementa `HTTPStatus()`); ver decisão #3.

**Depends on:** [1]

**Files:**
- Modify: `internal/adapters/ai/opencode/client.go:3-127` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/opencode -run '^TestChatContract' -count=1` expected PASS; `go test ./internal/adapters/ai/opencode -run '^TestClient_' -count=1` expected PASS (suíte existente de client sem edição, incluindo redirects 307 e diagnóstico sanitizado).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato da Task 1.
- Produces: `chatMessage{Role, Content any}` (entrada de `chatRequest.Messages`), `chatResponseMessage{Role, Content string}` (resposta de `chatChoice.Message`), `statusError{status, err}` com `Error() string`, `Unwrap() error`, `HTTPStatus() int` (implementa `mediamap.StatusError` mesmo com corpo truncado), `bodyReadRecorder` (guarda o primeiro erro de leitura da resposta não-200 diferente de `io.EOF`) e `bodyReadFailure{diag string, cause error}` com `Error() string`, `SanitizedUpstreamDiagnostic() string` e `Unwrap() error` — sem `HTTPStatus()` e sem envolver `*upstreamerr.UpstreamError`; retornado sem `statusError` apenas em timeout/cancelamento da leitura. **Revisão (pós-P2):** `bodyReadFailure` deixou de guardar `*upstreamerr.UpstreamError` porque a P2 o tornou `mediamap.StatusError`. `CheckRedirect: egress.SameOriginRedirect` permanece como está (nenhuma mudança necessária).

- [ ] **Step 1: Substituir o tipo de mensagem e criar o tipo de resposta**

Trocar `client.go:44–48` por:

```go
// chatMessage is one input message of chatRequest.Messages. Content is a
// string on text-only requests (wire byte-identical to the previous typed
// string) or a []mediamap.ChatPart array when attachments are sent. Responses
// decode into chatResponseMessage; this input type is never used to decode a
// response.
type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// chatResponseMessage is one assistant message of chatResponse: response
// content is always text.
type chatResponseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
```

- [ ] **Step 2: Apontar `chatChoice.Message` para o tipo de resposta**

Trocar `chatChoice` (`client.go:73–78`) por:

```go
// chatChoice is one completion choice.
type chatChoice struct {
	Index        int                 `json:"index"`
	Message      chatResponseMessage `json:"message"`
	FinishReason string              `json:"finish_reason"`
}
```

- [ ] **Step 3: Adicionar `statusError`, `bodyReadRecorder`/`bodyReadFailure` e classificar o erro não-200 de `chat`**

No bloco de imports de `client.go`, acrescentar `"errors"` e `"io"`.

Acrescentar logo após a struct `client` (`client.go:23–27`):

```go
// statusError adds the HTTP status of a gateway failure to the sanitized
// upstream diagnostic without changing its rendered text or unwrap targets, so
// mediamap.RetryEligible can classify 4xx failures.
type statusError struct {
	status int
	err    error
}

func (e statusError) Error() string   { return e.err.Error() }
func (e statusError) Unwrap() error   { return e.err }
func (e statusError) HTTPStatus() int { return e.status }

// bodyReadRecorder wraps a non-200 response body to keep the read error that
// upstreamerr.ReadHTTPError discards (its io.ReadAll error is lost and the
// diagnostic reports only "body unavailable"). Normal EOF is not a failure;
// any other read error (timeout, cancellation, interrupted body) means the
// response was not read completely.
type bodyReadRecorder struct {
	io.ReadCloser
	err error
}

func (b *bodyReadRecorder) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF && b.err == nil {
		b.err = err
	}
	return n, err
}

// bodyReadFailure exposes the sanitized diagnostic and the read cause of an
// incomplete non-200 body. It keeps the diagnostic as text and unwraps only
// the cause: *upstreamerr.UpstreamError implements HTTPStatus since P2, so
// wrapping it here would expose a retryable status on timeout or cancellation.
// The status is attached separately by statusError for non-context failures.
type bodyReadFailure struct {
	diag  string
	cause error
}

func (e bodyReadFailure) Error() string                       { return e.diag }
func (e bodyReadFailure) SanitizedUpstreamDiagnostic() string { return e.diag }
func (e bodyReadFailure) Unwrap() error                       { return e.cause }
```

Trocar o bloco não-200 de `chat` (`client.go:114–116`) por:

```go
	if resp.StatusCode != http.StatusOK {
		body := &bodyReadRecorder{ReadCloser: resp.Body}
		resp.Body = body
		diag := upstreamerr.ReadHTTPError(resp, upstreamerr.MaxErrorBodyBytes, true)
		if body.err == nil {
			return nil, statusError{status: resp.StatusCode, err: diag}
		}
		failure := bodyReadFailure{diag: diag.Error(), cause: body.err}
		var timeout interface{ Timeout() bool }
		if errors.Is(body.err, context.Canceled) || errors.Is(body.err, context.DeadlineExceeded) ||
			(errors.As(body.err, &timeout) && timeout.Timeout()) {
			return nil, failure
		}
		return nil, statusError{status: resp.StatusCode, err: failure}
	}
```

Racional: `upstreamerr.ReadHTTPError` (`upstreamerr.go:150–172`) descarta o erro de `io.ReadAll` e devolve `body unavailable: redaction not guaranteed`. `bodyReadRecorder` preserva a causa para `errors.Is`/`errors.As`. **Revisão (pós-P2):** `*upstreamerr.UpstreamError` ganhou `HTTPStatus()` (`upstreamerr.go:219–230`, commit `faa3e643`) e passou a implementar `mediamap.StatusError`; por isso `bodyReadFailure` guarda o texto do diagnóstico (`diag.Error()`) e a causa, sem envolver o `*UpstreamError` — assim timeout/cancelamento não são alcançáveis por `errors.As(..., &mediamap.StatusError)` nem por `RetryEligible`. `mediamap.RetryEligible` exclui os erros de contexto, mas não consulta `Timeout()`; por isso timeout e cancelamento retornam só `bodyReadFailure`, sem `statusError`. Nas demais falhas de leitura, inclusive `io.ErrUnexpectedEOF`, `statusError` envolve `bodyReadFailure`: o status dos headers continua válido e elegível a retry em 4xx. Com corpo completo (`body.err == nil`), `statusError` envolve o próprio diagnóstico. O diagnóstico sanitizado e o fechamento do corpo (`defer resp.Body.Close()`) continuam os mesmos.

Não alterar `newClient` (inclui `CheckRedirect: egress.SameOriginRedirect` em `client.go:38`) nem `ListModels`.

- [ ] **Step 4: Rodar os gates do client**

Run: `go test ./internal/adapters/ai/opencode -run '^TestChatContract' -count=1`
Expected: PASS.

Run: `go test ./internal/adapters/ai/opencode -run '^TestClient_' -count=1`
Expected: PASS (todos os testes existentes de client/redirect/diagnóstico).

## Phase 3: Testes de mapeamento, degradação e admissão

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 3: `multimodal_test.go` — mapeamento, degradação, egress, texto-only, sessão e admissão

**Depends on:** [2] — same package: a Task 2 precisa concluir antes deste arquivo de teste vermelho por compilação (que quebra o build do pacote até a Task 4).

**Files:**
- Create: `internal/adapters/ai/opencode/multimodal_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/opencode -run '^TestOpencode(Multimodal|Admission)' -count=1` — expected FAIL to build: `ProviderConfig.AllowLocalEndpoints` ainda não existe (Task 4) e o mapeamento/admissão ainda não foram implementados. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewGoProvider`/`NewZenProvider`, `Provider.Complete`, `ProviderConfig`, `service.CompletionRequest`/`Message`/`MediaAttachment`, `mediamap.DefaultAdmission`/`NewAdmission`/`Admission`, `media.MaxMediaBytes`, `logger.Init`.
- Produces: helpers de teste reutilizados pela Task 5 (`newMultimodalFixture`, `multimodalFixture`, `mediaURL`, `provider`, `providerWithTimeout`, `getCount`, `getAuthCount`, `postCount`, `postBodies`, `postHeaders`, `decodeWireMessages`, `contentString`, `contentParts`, `requestWithAttachments`, `imageAttachment`, `captureWarnLogs`, `withAdmission`) e a matriz de mapeamento/degradação/egress/texto-only/sessão/admissão.

- [ ] **Step 1: Write the test file**

```go
package opencode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

var (
	testPNG = []byte("\x89PNG\r\n\x1a\nopencode-png")
	testWAV = []byte("RIFF\x18\x00\x00\x00WAVEopencode-audio")
	testPDF = []byte("%PDF-1.4\nopencode-pdf\n")
	testMP4 = []byte("\x00\x00\x00\x18ftypmp42opencode-video")
)

type capturedChatPost struct {
	body   string
	header http.Header
}

type multimodalFixture struct {
	t        *testing.T
	mu       sync.Mutex
	gets     int
	getsAuth int
	posts    []capturedChatPost
	mediaSrv *httptest.Server
	apiSrv   *httptest.Server
}

// newMultimodalFixture starts a media server serving mediaPayloads by path and
// an API server whose /models answers an empty catalog; every other request is
// captured (body + headers) and delegated to api when non-nil, otherwise the
// server answers okChatBody.
func newMultimodalFixture(t *testing.T, mediaPayloads map[string][]byte, api func(http.ResponseWriter, *http.Request, int, string)) *multimodalFixture {
	t.Helper()
	f := &multimodalFixture{t: t}
	f.mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.gets++
		if r.Header.Get("Authorization") != "" {
			f.getsAuth++
		}
		f.mu.Unlock()
		body, ok := mediaPayloads[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(f.mediaSrv.Close)
	f.apiSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.posts = append(f.posts, capturedChatPost{body: string(raw), header: r.Header.Clone()})
		attempt := len(f.posts)
		f.mu.Unlock()
		if api != nil {
			api(w, r, attempt, string(raw))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	}))
	t.Cleanup(f.apiSrv.Close)
	return f
}

func (f *multimodalFixture) mediaURL(path string) string { return f.mediaSrv.URL + path }

func (f *multimodalFixture) provider(allowLocal bool) *Provider {
	f.t.Helper()
	return NewGoProvider(&ProviderConfig{
		APIKey:              "sk-oc-test",
		baseURL:             f.apiSrv.URL,
		AllowLocalEndpoints: allowLocal,
	})
}

func (f *multimodalFixture) providerWithTimeout(allowLocal bool, timeout time.Duration) *Provider {
	f.t.Helper()
	return NewGoProvider(&ProviderConfig{
		APIKey:              "sk-oc-test",
		baseURL:             f.apiSrv.URL,
		AllowLocalEndpoints: allowLocal,
		Timeout:             timeout,
	})
}

func (f *multimodalFixture) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func (f *multimodalFixture) getAuthCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.getsAuth
}

func (f *multimodalFixture) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *multimodalFixture) postBodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.posts))
	for i, p := range f.posts {
		out[i] = p.body
	}
	return out
}

func (f *multimodalFixture) postHeaders() []http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]http.Header, len(f.posts))
	for i, p := range f.posts {
		out[i] = p.header
	}
	return out
}

type wireChatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func decodeWireMessages(t *testing.T, body string) []wireChatMessage {
	t.Helper()
	var req struct {
		Messages []wireChatMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req.Messages
}

func contentString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	require.NoError(t, json.Unmarshal(raw, &s), "content deve ser string: %s", raw)
	return s
}

func contentParts(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(raw, &parts), "content deve ser array de partes: %s", raw)
	return parts
}

func requestWithAttachments(content string, atts ...service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:          "m",
		MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		ConversationID: "conv-1",
		Messages:       []service.Message{{Role: "user", Content: content, Attachments: atts}},
		MaxTokens:      64,
		Temperature:    0.5,
	}
}

func imageAttachment(url, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: name, URL: url}
}

// captureWarnLogs swaps the package logger for a JSON warn logger writing to a
// pipe and returns a stop function that restores the logger and returns the
// captured text. Tests in this package are sequential; do not mark tests that
// use it as parallel.
func captureWarnLogs(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	oldStderr := os.Stderr
	os.Stderr = w
	require.NoError(t, logger.Init("warn", "json"))
	stopped := false
	t.Cleanup(func() {
		if stopped {
			return
		}
		os.Stderr = oldStderr
		_ = w.Close()
		_ = r.Close()
		_ = logger.Init("error", "json")
	})
	return func() string {
		if stopped {
			return ""
		}
		stopped = true
		os.Stderr = oldStderr
		require.NoError(t, w.Close())
		_ = logger.Init("error", "json")
		out, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		return string(out)
	}
}

// withAdmission swaps the process-wide admission for the duration of one test
// (tests in this package are sequential) so limit and retry-hold checks are
// deterministic and independent from other media completions.
func withAdmission(t *testing.T, a *mediamap.Admission) {
	t.Helper()
	old := mediamap.DefaultAdmission
	mediamap.DefaultAdmission = a
	t.Cleanup(func() { mediamap.DefaultAdmission = old })
}

func TestOpencodeMultimodalPayloadByType(t *testing.T) {
	payloads := map[string][]byte{
		"/foto.png":  testPNG,
		"/audio.wav": testWAV,
		"/doc.pdf":   testPDF,
		"/video.mp4": testMP4,
		"/note.txt":  []byte("nota"),
	}
	f := newMultimodalFixture(t, payloads, nil)
	req := requestWithAttachments("olha os anexos",
		imageAttachment(f.mediaURL("/foto.png"), "foto.png"),
		service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: f.mediaURL("/audio.wav")},
		service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "doc.pdf", URL: f.mediaURL("/doc.pdf")},
		service.MediaAttachment{Type: "video", MimeType: "video/mp4", Filename: "video.mp4", URL: f.mediaURL("/video.mp4")},
		service.MediaAttachment{Type: "sticker", MimeType: "text/plain", Filename: "a/b.txt", URL: f.mediaURL("/note.txt")},
	)
	req.SystemPrompt = "Seja útil"
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	assert.Equal(t, 5, f.getCount(), "um GET único por anexo")
	assert.Zero(t, f.getAuthCount(), "download de mídia não envia credencial")
	require.Equal(t, 1, f.postCount())

	messages := decodeWireMessages(t, f.postBodies()[0])
	require.Len(t, messages, 2)
	assert.Equal(t, "system", messages[0].Role)
	assert.Equal(t, "Seja útil", contentString(t, messages[0].Content))
	assert.Equal(t, "user", messages[1].Role)
	want := []map[string]any{
		{"type": "text", "text": "olha os anexos"},
		{"type": "image_url", "image_url": map[string]any{
			"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG),
		}},
		{"type": "input_audio", "input_audio": map[string]any{
			"data":   base64.StdEncoding.EncodeToString(testWAV),
			"format": "wav",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(testPDF),
			"filename":  "doc.pdf",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(testMP4),
			"filename":  "video.mp4",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("nota")),
			"filename":  "a_b.txt",
		}},
	}
	assert.Equal(t, want, contentParts(t, messages[1].Content))
}

func TestOpencodeMultimodalMediaOnlyOmitsTextPart(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), requestWithAttachments("", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	require.Equal(t, 1, f.getCount())
	messages := decodeWireMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := contentParts(t, messages[0].Content)
	require.Len(t, parts, 1)
	assert.Equal(t, "image_url", parts[0]["type"])
}

func TestOpencodeMultimodalTextOnlyByteIdentical(t *testing.T) {
	f := newMultimodalFixture(t, nil, nil)
	req := &service.CompletionRequest{
		Model:          "m",
		MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		ConversationID: "conv-1",
		SystemPrompt:   "Seja útil",
		Messages: []service.Message{
			{Role: "user", Content: `olá "mundo" <tag> &`},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "final\nlinha2"},
		},
		MaxTokens:   512,
		Temperature: 0.25,
	}
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	require.Equal(t, 1, f.postCount())
	want := `{"model":"m","messages":[{"role":"system","content":"Seja útil"},{"role":"user","content":"olá \"mundo\" \u003ctag\u003e \u0026"},{"role":"assistant","content":"ok"},{"role":"user","content":"final\nlinha2"}],"max_tokens":512,"temperature":0.25}`
	assert.Equal(t, want, f.postBodies()[0], "texto-only preserva a representação original byte a byte")
	assert.Zero(t, f.getCount())
}

func TestOpencodeMultimodalSessionHeaders(t *testing.T) {
	buildProvider := func(f *multimodalFixture, goVariant bool) *Provider {
		cfg := &ProviderConfig{APIKey: "sk-oc-test", baseURL: f.apiSrv.URL, AllowLocalEndpoints: true}
		if goVariant {
			return NewGoProvider(cfg)
		}
		return NewZenProvider(cfg)
	}

	t.Run("Go com conversa reutiliza a sessão", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		assert.Equal(t, []string{"conv-1"}, headers[0].Values(sessionHeader))
	})

	t.Run("Zen com conversa envia a sessão", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, false)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		assert.Equal(t, []string{"conv-1"}, headers[0].Values(sessionHeader))
	})

	t.Run("Go sem conversa gera UUID por completion", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, true)
		req := requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png"))
		req.ConversationID = ""
		_, err := p.Complete(context.Background(), req)
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		vals := headers[0].Values(sessionHeader)
		require.Len(t, vals, 1, "Go envia sessão em toda completion")
		_, err = uuid.Parse(vals[0])
		require.NoError(t, err, "sessão %q deve ser UUID", vals[0])
	})

	t.Run("Zen sem conversa omite a sessão", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, false)
		req := requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png"))
		req.ConversationID = ""
		_, err := p.Complete(context.Background(), req)
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		assert.Empty(t, headers[0].Values(sessionHeader))
	})
}

func TestOpencodeMultimodalDegradation(t *testing.T) {
	t.Run("motivos fechados, nota no prompt e log sem vazamento", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{
			"/ok.png":    testPNG,
			"/empty.wav": []byte{},
			"/doc.pdf":   testPDF,
		}, nil)
		atts := []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"},
			{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: f.mediaURL("/doc.pdf"), SizeBytes: media.MaxMediaBytes + 1},
			{Type: "audio", MimeType: "audio/wav", Filename: "vazio.wav", URL: f.mediaURL("/empty.wav")},
			{Type: "document", MimeType: "application/pdf", Filename: "sumido.pdf", URL: f.mediaURL("/sumido.pdf")},
			imageAttachment(f.mediaURL("/ok.png"), "ok.png"),
		}
		logs := captureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", atts...))
		require.NoError(t, err)
		logged := logs()

		assert.Equal(t, 3, f.getCount(), "URL inválida e SizeBytes acima do teto não fazem GET")
		require.Equal(t, 1, f.postCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		parts := contentParts(t, messages[0].Content)
		require.Len(t, parts, 2)
		wantText := "olha\n" +
			`[Anexo image "invalido.png" não enviado ao modelo: URL inválida.]` + "\n" +
			`[Anexo document "grande.pdf" não enviado ao modelo: tamanho acima do limite.]` + "\n" +
			`[Anexo audio "vazio.wav" não enviado ao modelo: arquivo vazio.]` + "\n" +
			`[Anexo document "sumido.pdf" não enviado ao modelo: falha ao obter o arquivo.]`
		assert.Equal(t, map[string]any{"type": "text", "text": wantText}, parts[0])
		assert.Equal(t, "image_url", parts[1]["type"])

		assert.Equal(t, 4, strings.Count(logged, `"msg":"ai_attachment_degraded"`))
		for _, want := range []string{
			`"reason":"invalid_url"`,
			`"reason":"too_large"`,
			`"reason":"empty_download"`,
			`"reason":"fetch_failed"`,
			`"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`,
		} {
			assert.Contains(t, logged, want)
		}
		for _, forbidden := range []string{
			"unsupported_media", "sk-oc-test", "ftp://", f.mediaSrv.URL,
			"invalido.png", "grande.pdf", "vazio.wav", "sumido.pdf", "ok.png",
			base64.StdEncoding.EncodeToString(testPNG), "data:",
		} {
			assert.NotContains(t, logged, forbidden)
		}
	})

	t.Run("todos degradados preservam content string", func(t *testing.T) {
		f := newMultimodalFixture(t, nil, nil)
		p := f.provider(true)
		invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"}
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", invalid))
		require.NoError(t, err)
		assert.Zero(t, f.getCount())
		require.Equal(t, 1, f.postCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		assert.Equal(t, "olha\n[Anexo image \"invalido.png\" não enviado ao modelo: URL inválida.]", contentString(t, messages[0].Content))
	})

	t.Run("tipo desconhecido é enviado como file sem unsupported_media", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/fig.png": testPNG}, nil)
		logs := captureWarnLogs(t)
		p := f.provider(true)
		att := service.MediaAttachment{Type: "sticker", MimeType: "image/png", Filename: "fig.png", URL: f.mediaURL("/fig.png")}
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", att))
		require.NoError(t, err)
		logged := logs()
		assert.Equal(t, 1, f.getCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		parts := contentParts(t, messages[0].Content)
		require.Len(t, parts, 2)
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{
				"file_data": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG),
				"filename":  "fig.png",
			},
		}, parts[1])
		assert.NotContains(t, logged, "unsupported_media")
		assert.NotContains(t, logged, `"msg":"ai_attachment_degraded"`)
	})
}

func TestOpencodeMultimodalEgressPolicy(t *testing.T) {
	t.Run("default restritivo bloqueia mídia local sem GET", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		logs := captureWarnLogs(t)
		p := f.provider(false)
		resp, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		assert.Equal(t, "pong", resp.Content)
		assert.Zero(t, f.getCount(), "AllowLocalEndpoints false bloqueia o dial antes do GET")
		require.Equal(t, 1, f.postCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		assert.Equal(t, "olha\n[Anexo image \"foto.png\" não enviado ao modelo: falha ao obter o arquivo.]", contentString(t, messages[0].Content))
		assert.Contains(t, logs(), `"reason":"fetch_failed"`)
	})

	t.Run("AllowLocalEndpoints habilita o GET de mídia local", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		assert.Equal(t, 1, f.getCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		parts := contentParts(t, messages[0].Content)
		require.Len(t, parts, 2)
		assert.Equal(t, "image_url", parts[1]["type"])
	})
}

func TestOpencodeAdmissionBlocksBeyondLimitAndCancelsViaContext(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	f := newMultimodalFixture(t, map[string][]byte{"/a.png": testPNG}, nil)
	release, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	defer release()

	p := f.provider(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/a.png"), "a.png")))
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("Complete não podia prosseguir com a admissão cheia: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	err = <-done
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, f.getCount(), "nenhum GET antes da admissão")
	assert.Zero(t, f.postCount(), "nenhum POST antes da admissão")
}

func TestOpencodeAdmissionTextOnlyNeverAcquires(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	f := newMultimodalFixture(t, nil, nil)
	release, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	defer release()

	p := f.provider(true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := p.Complete(ctx, requestWithAttachments("oi"))
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	assert.Equal(t, 1, f.postCount())
	assert.Zero(t, f.getCount(), "texto-only não faz GET nem adquire admissão")
}

func TestOpencodeAdmissionTwoConversationsMediaConcurrent(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(2))
	arrived := make(chan struct{}, 2)
	unblock := make(chan struct{})
	f := newMultimodalFixture(t, map[string][]byte{"/a.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		arrived <- struct{}{}
		<-unblock
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	})
	var once sync.Once
	releaseResponses := func() { once.Do(func() { close(unblock) }) }
	t.Cleanup(releaseResponses)

	p := f.provider(true)
	errs := make(chan error, 2)
	for _, conv := range []string{"conv-1", "conv-2"} {
		req := requestWithAttachments("olha", imageAttachment(f.mediaURL("/a.png"), "a.png"))
		req.ConversationID = conv
		go func(r *service.CompletionRequest) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := p.Complete(ctx, r)
			errs <- err
		}(req)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("as duas conversas com mídia não foram admitidas em paralelo")
		}
	}
	releaseResponses()
	for i := 0; i < 2; i++ {
		require.NoError(t, <-errs)
	}
	assert.Equal(t, 2, f.getCount())
	assert.Equal(t, 2, f.postCount())
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/opencode -run '^TestOpencode(Multimodal|Admission)' -count=1`

Expected: FAIL to build — `ProviderConfig.AllowLocalEndpoints` undefined (implementado na Task 4).

## Phase 4: Mapeamento multimodal e admissão no provider

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 4: `provider.go` — `AllowLocalEndpoints`, mapeamento via mediamap e admissão

**Depends on:** [2, 3]

**Files:**
- Modify: `internal/adapters/ai/opencode/provider.go:3-20,30-49,69-97,184-227` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/opencode/... -count=1` — expected PASS (fecha o vermelho da Task 3; mantém a Task 1 (contrato) e a suíte existente verdes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.PrepareChatMessage`, `mediamap.NewBudget`, `mediamap.SupportsAll`, `mediamap.ChatContentParts`, `mediamap.RetryAttachmentNote`, `mediamap.DefaultAdmission.Acquire(ctx) (func(), error)`, `chatMessage{Content any}` (Task 2).
- Produces: `ProviderConfig.AllowLocalEndpoints bool`; `Provider.allowLocal bool`; `(*Provider).chatMessages(ctx, req, budget) (messages []chatMessage, retryLast *chatMessage, sent int, err error)`; `hasCurrentAttachments(req) bool`; `Complete` com admissão antes do primeiro GET e release via defer. `retryLast` e `sent` ainda são ignorados nesta task (Task 6 os consome).

- [ ] **Step 1: Adicionar import do mediamap**

No bloco de imports de `provider.go`, acrescentar:

```go
	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
```

- [ ] **Step 2: Adicionar `AllowLocalEndpoints` ao config e ao Provider**

Trocar `ProviderConfig` (`provider.go:30–38`) por:

```go
// ProviderConfig holds configuration for an Opencode provider.
// Timeout is the chat request timeout; 0 uses defaultTimeout (60s).
// AllowLocalEndpoints mirrors the endpoint egress policy for media fetches
// (default false: loopback/private blocked); the server wiring forwards the
// deployment snapshot.
// baseURL is an unexported test override; production uses the variant constant.
type ProviderConfig struct {
	APIKey              string
	DefaultModel        string
	Timeout             time.Duration // chat timeout; 0 → 60s default
	AllowLocalEndpoints bool          // media fetch egress; false keeps local/private blocked
	baseURL             string        // test-only override (in-package)
}
```

Em `Provider` (`provider.go:42–49`), acrescentar o campo:

```go
	allowLocal     bool
```

Em `newProvider` (`provider.go:89–96`), acrescentar no literal retornado:

```go
		allowLocal:     config.AllowLocalEndpoints,
```

- [ ] **Step 3: Substituir o início de `Complete` e adicionar `hasCurrentAttachments`/`chatMessages`**

Substituir o bloco inicial de `Complete` (`provider.go:184–227`, de `func (p *Provider) Complete` até o `if err != nil { return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err) }` após `p.client.chat`) por:

```go
// Complete generates a completion from messages. When the current (last)
// message carries attachments, media admission is acquired before the first
// GET and released via defer only when Complete returns; text-only completions
// never acquire. Attachments are mapped through mediamap and the retry policy
// is applied around the chat call.
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	if hasCurrentAttachments(req) {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err)
		}
		defer release()
	}

	messages, _, _, err := p.chatMessages(ctx, req, mediamap.NewBudget())
	if err != nil {
		return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err)
	}

	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}

	temperature := req.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	chatReq := &chatRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}

	resp, err := p.client.chat(ctx, chatReq, p.sessionFor(req.ConversationID))
	if err != nil {
		return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err)
	}
```

Manter o restante de `Complete` (`if len(resp.Choices) == 0`, `choice`, `responseEchoesKey`, retorno) intacto.

Acrescentar entre o fim de `Complete` e `responseEchoesKey` (`provider.go:248–250`):

```go
// hasCurrentAttachments reports whether the current (last) message carries
// input attachments; only that message is mapped, matching the use case and
// the OpenAI family contract.
func hasCurrentAttachments(req *service.CompletionRequest) bool {
	return len(req.Messages) > 0 && len(req.Messages[len(req.Messages)-1].Attachments) > 0
}

// chatMessages maps the request onto the OpenAI-compatible wire messages.
// System prompt and history keep the original string content byte-identical;
// only the current (last) message maps its attachments through
// mediamap.PrepareChatMessage (SupportsAll: every kind is sent, no
// unsupported_media). With no attachment actually sent the content stays a
// string (original text plus any degradation notes); with sent parts it becomes
// the []mediamap.ChatPart array (text/notes part first, then media in order).
// When at least one attachment was sent it also returns the text-only
// replacement for the last message (original text plus degradation notes plus
// RetryAttachmentNote per sent attachment) and the sent count for the single
// retry; no new download, log or debit happens on the retry.
func (p *Provider) chatMessages(ctx context.Context, req *service.CompletionRequest, budget *mediamap.Budget) ([]chatMessage, *chatMessage, int, error) {
	messages := make([]chatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		messages = append(messages, chatMessage{Role: "system", Content: req.SystemPrompt})
	}
	last := len(req.Messages) - 1
	var (
		retryLast *chatMessage
		sent      int
	)
	policy := egress.Policy{AllowLocal: p.allowLocal}
	for i, msg := range req.Messages {
		out := chatMessage{Role: msg.Role, Content: msg.Content}
		if i == last && len(msg.Attachments) > 0 {
			prepared, err := mediamap.PrepareChatMessage(ctx, req, msg.Attachments, budget, policy, mediamap.SupportsAll)
			if err != nil {
				return nil, nil, 0, err
			}
			if len(prepared.Sent) == 0 {
				out.Content = mediamap.CombineTextNotes(msg.Content, prepared.Notes)
			} else {
				out.Content = mediamap.ChatContentParts(msg.Content, prepared.Notes, prepared.Parts)
				notes := make([]string, 0, len(prepared.Notes)+len(prepared.Sent))
				notes = append(notes, prepared.Notes...)
				for _, att := range prepared.Sent {
					notes = append(notes, mediamap.RetryAttachmentNote(att))
				}
				retry := chatMessage{Role: msg.Role, Content: mediamap.CombineTextNotes(msg.Content, notes)}
				retryLast = &retry
				sent = len(prepared.Sent)
			}
		}
		messages = append(messages, out)
	}
	return messages, retryLast, sent, nil
}
```

- [ ] **Step 4: Rodar a suíte do pacote**

Run: `go test ./internal/adapters/ai/opencode/... -count=1`
Expected: PASS (Task 1 contrato + Task 3 mapeamento/degradação/egress/texto-only/sessão/admissão + suíte existente).

## Phase 5: Testes de retry, redirect e admissão no retry

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 5: `multimodal_retry_test.go` — matriz de retry, retenção da admissão, hostil, redirect 307/308 e débito real

**Depends on:** [4]

**Files:**
- Create: `internal/adapters/ai/opencode/multimodal_retry_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/opencode -run '^TestOpencode(MultimodalRetry|MultimodalAdmissionHeld|MultimodalHostile|MultimodalRedirect|MultimodalDebit)' -count=1` — expected FAIL comportamental nos testes de retry (inclusive 4xx truncado: falta o segundo POST; `TestOpencodeMultimodalAdmissionHeldThroughRetry` não vê o segundo POST) e em `TestOpencodeMultimodalRetryCanceledAfterRead` (retorna o 400 em vez de `context.Canceled`); `TestOpencodeMultimodalDebitReal`, `TestOpencodeMultimodalRetryNoRetryBodyReadFailure` e os demais casos sem retry passam contra a Task 4 (com a Task 2). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `chatMessages` (Task 4), `newMultimodalFixture`/helpers e `withAdmission` (Task 3), `readGateTransport` e `writeTruncatedBadRequest` (Task 1), `mediamap.StatusError`/`RetryEligible`/`LogRetryTextOnly`/`Budget`/`DefaultAdmission`.
- Produces: matriz de retry (4xx com anexos enviados, inclusive corpo truncado → 1 retry + log; 4xx sem anexos/5xx/timeout/cancelamento durante ou após a leitura/todos degradados → sem retry nem log de retry; GETs não repetidos), retenção da admissão até o fim do retry (cleanup LIFO seguro e aquisição final com timeout), hostil sem vazamento, redirects 307/308 externos bloqueados, sessão reutilizada no retry e débito do tamanho real via `chatMessages`.

- [ ] **Step 1: Write the test file**

```go
package opencode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

func TestOpencodeMultimodalRetryTextOnlyOnce(t *testing.T) {
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "quebrado.png", URL: "ftp://example.invalid/quebrado.png"}
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"no session"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	})
	logs := captureWarnLogs(t)
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), requestWithAttachments("olha",
		imageAttachment(f.mediaURL("/foto.png"), "foto.png"), invalid))
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "um retry texto-only")
	assert.Equal(t, 1, f.getCount(), "GET não se repete no retry")

	bodies := f.postBodies()
	first := decodeWireMessages(t, bodies[0])
	require.Len(t, first, 1)
	firstParts := contentParts(t, first[0].Content)
	require.Len(t, firstParts, 2)
	assert.Equal(t, map[string]any{
		"type": "text",
		"text": "olha\n[Anexo image \"quebrado.png\" não enviado ao modelo: URL inválida.]",
	}, firstParts[0])
	assert.Equal(t, map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG)},
	}, firstParts[1])

	second := decodeWireMessages(t, bodies[1])
	require.Len(t, second, 1)
	wantRetry := "olha\n[Anexo image \"quebrado.png\" não enviado ao modelo: URL inválida.]\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]"
	assert.Equal(t, wantRetry, contentString(t, second[0].Content))
	assert.NotContains(t, bodies[1], "data:", "retry texto-only não carrega mídia")
	assert.NotContains(t, bodies[1], base64.StdEncoding.EncodeToString(testPNG))

	headers := f.postHeaders()
	assert.Equal(t, []string{"conv-1"}, headers[0].Values(sessionHeader), "sessão preservada na primeira tentativa")
	assert.Equal(t, []string{"conv-1"}, headers[1].Values(sessionHeader), "sessão preservada no retry")

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"status":400`)
	assert.Contains(t, logged, `"attachment_count":1`)
	assert.Contains(t, logged, `"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`)
	for _, forbidden := range []string{
		"sk-oc-test", "data:", base64.StdEncoding.EncodeToString(testPNG),
		"foto.png", "quebrado.png", f.mediaSrv.URL, "conv-1",
	} {
		assert.NotContains(t, logged, forbidden)
	}
}

func TestOpencodeMultimodalRetrySecondFailurePropagates(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"still rejected"}}`))
	})
	logs := captureWarnLogs(t)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.Error(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "exatamente um retry")
	assert.Equal(t, 1, f.getCount())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus(), "status final continua tipado")
	assert.Contains(t, err.Error(), "API error (400)")
	assert.NotContains(t, err.Error(), "still rejected")
	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
}

func TestOpencodeMultimodalRetryMatrixWithoutRetry(t *testing.T) {
	t.Run("4xx sem anexos propaga sem retry", func(t *testing.T) {
		f := newMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"rejected"}}`))
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("oi"))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 0, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("4xx com anexos todos degradados propaga sem retry", func(t *testing.T) {
		f := newMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"rejected"}}`))
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"}
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", invalid))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 0, f.getCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		assert.Equal(t, "olha\n[Anexo image \"invalido.png\" não enviado ao modelo: URL inválida.]", contentString(t, messages[0].Content))
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("5xx com anexos propaga sem retry e sem texto upstream", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"type":"AuthError","message":"upstream exploded"}}`))
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, err.Error(), "upstream exploded")
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("timeout com anexos propaga sem retry", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(_ http.ResponseWriter, r *http.Request, _ int, _ string) {
			<-r.Context().Done()
		})
		logs := captureWarnLogs(t)
		p := f.providerWithTimeout(true, 20*time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount(), "mídia baixada uma única vez")
		var urlErr *url.Error
		require.ErrorAs(t, err, &urlErr)
		assert.True(t, urlErr.Timeout())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("cancelamento com anexos propaga sem retry", func(t *testing.T) {
		received := make(chan struct{}, 1)
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(_ http.ResponseWriter, r *http.Request, _ int, _ string) {
			select {
			case received <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			done <- err
		}()
		select {
		case <-received:
		case <-time.After(2 * time.Second):
			t.Fatal("POST multimodal não chegou ao servidor")
		}
		cancel()
		err := <-done
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})
}

func TestOpencodeMultimodalRetryTruncated(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			writeTruncatedBadRequest(w)
			return
		}
		_, _ = w.Write([]byte(okChatBody))
	})
	logs := captureWarnLogs(t)
	_, err := f.provider(true).Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	require.Equal(t, 2, f.postCount())
	assert.Equal(t, 1, f.getCount())
	bodies := f.postBodies()
	assert.Contains(t, bodies[0], "data:image/png;base64,")
	retry := decodeWireMessages(t, bodies[1])
	require.Len(t, retry, 1)
	assert.Equal(t, "olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]", contentString(t, retry[0].Content))
	logged := logs()
	assert.Equal(t, 1, strings.Count(logged, "ai_multimodal_retry_text_only"))
	assert.Contains(t, logged, `"status":400`)
	assert.NotContains(t, logged, "private-upstream-text")
}

// chat defers Close until after ReadHTTPError has returned.
type cancelOnCloseTransport struct{ cancel context.CancelFunc }

func (tr cancelOnCloseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusBadRequest {
		resp.Body = cancelOnCloseBody{resp.Body, tr.cancel}
	}
	return resp, err
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnCloseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func TestOpencodeMultimodalRetryCanceledAfterRead(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error"}}`))
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := f.provider(true)
	p.client.httpClient.Transport = cancelOnCloseTransport{cancel}
	logs := captureWarnLogs(t)
	_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, f.postCount())
	assert.Equal(t, 1, f.getCount())
	assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
}

func TestOpencodeMultimodalRetryNoRetryBodyReadFailure(t *testing.T) {
	newHangingFixture := func(t *testing.T) *multimodalFixture {
		t.Helper()
		return newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, r *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		})
	}

	t.Run("timeout apos headers 4xx propaga sem retry", func(t *testing.T) {
		f := newHangingFixture(t)
		logs := captureWarnLogs(t)
		p := f.providerWithTimeout(true, 100*time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		logged := logs()
		assert.Equal(t, 1, f.postCount(), "timeout na leitura impede retry")
		assert.Equal(t, 1, f.getCount())
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		var timeoutErr interface{ Timeout() bool }
		require.ErrorAs(t, err, &timeoutErr)
		assert.True(t, timeoutErr.Timeout())
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr), "sem status 4xx retryable")
		assert.False(t, mediamap.RetryEligible(err, 1))
		assert.Contains(t, err.Error(), "API error (400)")
		assert.Contains(t, err.Error(), "body unavailable")
		assert.NotContains(t, err.Error(), "sk-oc-test")
		assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
	})

	t.Run("cancelamento apos headers 4xx propaga sem retry", func(t *testing.T) {
		f := newHangingFixture(t)
		logs := captureWarnLogs(t)
		p := f.provider(true)
		gate := &readGateTransport{base: http.DefaultTransport, readCh: make(chan struct{})}
		p.client.httpClient.Transport = gate
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			done <- err
		}()
		select {
		case <-gate.readCh:
		case <-time.After(2 * time.Second):
			t.Fatal("leitura do corpo 4xx não iniciou")
		}
		cancel()
		err := <-done
		require.Error(t, err)
		logged := logs()
		assert.Equal(t, 1, f.postCount(), "cancelamento na leitura impede retry")
		assert.Equal(t, 1, f.getCount())
		assert.ErrorIs(t, err, context.Canceled)
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr))
		assert.False(t, mediamap.RetryEligible(err, 1))
		assert.Contains(t, err.Error(), "API error (400)")
		assert.Contains(t, err.Error(), "body unavailable")
		assert.NotContains(t, err.Error(), "sk-oc-test")
		assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
	})
}

func TestOpencodeMultimodalAdmissionHeldThroughRetry(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblockRetry := func() { releaseOnce.Do(func() { close(releaseRetry) }) }
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"retry please"}}`))
			return
		}
		startOnce.Do(func() { close(retryStarted) })
		<-releaseRetry
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	})
	// Registered after the fixture so LIFO cleanup unblocks the handler before
	// httptest.Server.Close waits for it, and frees any permit an unexpected
	// grant could have left held.
	var permits []func()
	t.Cleanup(func() {
		unblockRetry()
		for _, release := range permits {
			if release != nil {
				release()
			}
		}
	})
	p := f.provider(true)
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		done <- err
	}()
	select {
	case <-retryStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("retry texto-only não iniciou")
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	extraRelease, err := mediamap.DefaultAdmission.Acquire(waitCtx)
	if extraRelease != nil {
		permits = append(permits, extraRelease)
	}
	assert.ErrorIs(t, err, context.DeadlineExceeded, "permissão permanece retida durante o retry")
	require.Nil(t, extraRelease, "permissão concedida durante o retry")
	unblockRetry()
	require.NoError(t, <-done)
	afterCtx, afterCancel := context.WithTimeout(context.Background(), time.Second)
	defer afterCancel()
	afterRelease, err := mediamap.DefaultAdmission.Acquire(afterCtx)
	require.NoError(t, err, "permissão liberada ao fim do retry")
	permits = append(permits, afterRelease)
	afterRelease()
}

func TestOpencodeMultimodalHostileEchoDoesNotLeak(t *testing.T) {
	mediaB64 := base64.StdEncoding.EncodeToString(testPNG)
	const echoedURL = "https://cdn.example/echo?sig=HOSTILE"
	echoBody := fmt.Sprintf(`{"type":"error","error":{"type":"AuthError","message":"secret sk-oc-secret echo %s %s UPSTREAM-MEDIA-ECHO"}}`, mediaB64, echoedURL)
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(echoBody))
	})
	cfg := &ProviderConfig{APIKey: "sk-oc-secret", baseURL: f.apiSrv.URL, AllowLocalEndpoints: true}
	p := NewGoProvider(cfg)
	logs := captureWarnLogs(t)
	_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.Error(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "4xx com anexos enviados tenta um retry")
	assert.Equal(t, 1, f.getCount())
	bodies := f.postBodies()
	require.Len(t, bodies, 2)
	assert.NotContains(t, bodies[1], "data:", "retry texto-only não reenvia mídia")
	assert.NotContains(t, bodies[1], mediaB64)

	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	for _, text := range []string{err.Error(), diag.SanitizedUpstreamDiagnostic()} {
		assert.Contains(t, text, "API error (400)")
		for _, forbidden := range []string{
			"sk-oc-secret", mediaB64, "UPSTREAM-MEDIA-ECHO", echoedURL, "HOSTILE", f.mediaSrv.URL, "data:image", "foto.png",
		} {
			assert.NotContains(t, text, forbidden)
		}
	}
	for _, forbidden := range []string{
		"sk-oc-secret", mediaB64, "UPSTREAM-MEDIA-ECHO", echoedURL, "HOSTILE", f.mediaSrv.URL, "data:", "foto.png", "conv-1",
	} {
		assert.NotContains(t, logged, forbidden)
	}
	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`)
}

func TestOpencodeMultimodalRedirectBlocksExternalHost(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var targetHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				targetHits.Add(1)
				_, _ = w.Write([]byte(okChatBody))
			}))
			defer target.Close()
			f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, r *http.Request, _ int, _ string) {
				http.Redirect(w, r, target.URL+"/chat/completions", status)
			})
			p := f.provider(true)
			_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			require.Error(t, err)
			assert.Zero(t, targetHits.Load(), "redirect externo não pode receber o POST")
			assert.Equal(t, 1, f.postCount())
			assert.Equal(t, 1, f.getCount(), "mídia baixada uma única vez antes do POST")
			assert.Contains(t, err.Error(), "transport error")
			var diag interface{ SanitizedUpstreamDiagnostic() string }
			require.ErrorAs(t, err, &diag)
			for _, text := range []string{err.Error(), diag.SanitizedUpstreamDiagnostic()} {
				for _, forbidden := range []string{target.URL, "sk-oc-test", base64.StdEncoding.EncodeToString(testPNG), "data:image"} {
					assert.NotContains(t, text, forbidden)
				}
			}
		})
	}
}

func TestOpencodeMultimodalDebitReal(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/a.png": testPNG, "/b.png": testPNG}, nil)
	p := f.provider(true)
	budget := &mediamap.Budget{Remaining: len(testPNG)}
	first := imageAttachment(f.mediaURL("/a.png"), "a.png")
	first.SizeBytes = 1 // menor que o real: o débito usa len(data)
	second := imageAttachment(f.mediaURL("/b.png"), "b.png")
	messages, retryLast, sent, err := p.chatMessages(context.Background(),
		requestWithAttachments("olha", first, second), budget)
	require.NoError(t, err)
	assert.Equal(t, 2, f.getCount(), "o segundo anexo é baixado antes da checagem do saldo real")
	assert.Zero(t, budget.Remaining, "débito do tamanho real, não do declarado")
	assert.Equal(t, 1, sent)
	require.NotNil(t, retryLast)
	require.Len(t, messages, 1)
	raw, err := json.Marshal(messages[0].Content)
	require.NoError(t, err)
	parts := contentParts(t, raw)
	require.Len(t, parts, 2, "parte text com a nota do segundo + imagem do primeiro")
	assert.Equal(t, map[string]any{
		"type": "text",
		"text": "olha\n[Anexo image \"b.png\" não enviado ao modelo: tamanho acima do limite.]",
	}, parts[0])
	assert.Equal(t, map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG)},
	}, parts[1])
}
```

- [ ] **Step 2: Run the retry suite and record the failing baseline**

Run: `go test ./internal/adapters/ai/opencode -run '^TestOpencode(MultimodalRetry|MultimodalAdmissionHeld|MultimodalHostile|MultimodalRedirect|MultimodalDebit)' -count=1`

Expected: FAIL nos testes de retry/hostil/admissão-no-retry (`posts` = 1 em vez de 2; `TestOpencodeMultimodalAdmissionHeldThroughRetry` falha em "retry texto-only não iniciou") e em `TestOpencodeMultimodalRetryCanceledAfterRead` (falta propagar `context.Canceled`); `TestOpencodeMultimodalDebitReal` e o subtest "4xx sem anexos propaga sem retry" passam.

## Phase 6: Retry texto-only único no provider

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: `provider.go` — retry texto-only único em 4xx com anexos enviados

**Depends on:** [5]

**Files:**
- Modify: `internal/adapters/ai/opencode/provider.go:3-20,184-248` — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/opencode/... -count=1` — expected PASS (fecha o vermelho da Task 5; toda a suíte do pacote verde).
- `go test ./internal/adapters/ai/opencode -run '^TestChatContract|^TestClient_|^TestOpencodeProvider_|^TestGoProvider_|^TestZenProvider_' -count=1` — expected PASS (fixtures e sessão intocadas).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `(*Provider).chatMessages` e `retryLast`/`sent` (Task 4), `mediamap.RetryEligible`, `mediamap.StatusError`, `mediamap.LogRetryTextOnly`, `statusError` (Task 2).
- Produces: `Complete` com no máximo um retry texto-only reconstruído a partir de `retryLast` quando `RetryEligible(err, sent)` é verdadeiro e `ctx.Err() == nil`; se o contexto terminou após o 4xx, propagar `ctx.Err()` sem retry nem log. No retry, log `ai_multimodal_retry_text_only` com status/contagem/message_id canônico; mesmo `sessionID` nas duas tentativas; segunda falha propaga sem novo retry.

- [ ] **Step 1: Adicionar o import `errors`**

No bloco de imports de `provider.go`, acrescentar:

```go
	"errors"
```

- [ ] **Step 2: Aplicar o retry em `Complete`**

Substituir o trecho de `Complete` que vai de `messages, _, _, err := p.chatMessages(...)` até o `if err != nil { return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err) }` após `p.client.chat` por:

```go
	messages, retryLast, sent, err := p.chatMessages(ctx, req, mediamap.NewBudget())
	if err != nil {
		return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err)
	}

	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}

	temperature := req.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	chatReq := &chatRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}

	sessionID := p.sessionFor(req.ConversationID)
	resp, err := p.client.chat(ctx, chatReq, sessionID)
	var statusErr mediamap.StatusError
	if retryLast != nil && errors.As(err, &statusErr) && mediamap.RetryEligible(err, sent) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("%s completion failed: %w", p.providerType, ctxErr)
		}
		mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), sent)
		retryMessages := append([]chatMessage(nil), messages...)
		retryMessages[len(retryMessages)-1] = *retryLast
		retryReq := *chatReq
		retryReq.Messages = retryMessages
		resp, err = p.client.chat(ctx, &retryReq, sessionID)
	}
	if err != nil {
		return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err)
	}
```

Manter intactos o restante de `Complete` (checagem de `Choices`, `responseEchoesKey`, retorno), `hasCurrentAttachments`, `chatMessages` e os demais métodos.

- [ ] **Step 3: Rodar a suíte do pacote**

Run: `go test ./internal/adapters/ai/opencode/... -count=1`
Expected: PASS.

---

## Gate final (critérios de aceite da spec)

Na branch da P5, após a Task 6 (controller):

1. `go test ./internal/adapters/ai/opencode/... -count=1` → PASS (inclui `TestChatContract*`, `TestOpencodeMultimodal*`, `TestOpencodeAdmission*`, e a suíte existente intocada).
2. `golangci-lint run ./internal/adapters/ai/opencode/...` → limpo nos arquivos da spec (`client.go`, `provider.go`, `chat_contract_test.go`, `multimodal_test.go`, `multimodal_retry_test.go`).
3. `go vet ./internal/adapters/ai/opencode/...` e `go build ./...` → PASS (o campo novo do `ProviderConfig` é opcional; `cmd/server/main.go` compila sem alteração).
4. Sessão OpenCode intocada: `go test ./internal/adapters/ai/opencode -run 'SessionPolicy|SendsAuthUAAndSession' -count=1` → PASS sem edição de `client_test.go`/`provider_test.go`; `git diff --name-only <base>..HEAD` (base = commit do plano aprovado) contém somente os 5 arquivos da seção **Arquivos da P5** (mais o próprio plano no commit do plano). Nenhuma alteração em `client_test.go`, `provider_test.go`, `mediamap/**`, `upstreamerr/**`, `cmd/server/main.go`.
5. Conferir que as fixtures de resposta (`okChatBody` em `client_test.go`, `chatCompletionJSON*` em `provider_test.go`) não foram alteradas e que `TestChatContractResponseStrictText` passa com elas.
6. Conferir que o log de retry e os logs de degradação não carregam URL, credencial, bytes/mídia nem ids não canônicos (asserções das Tasks 2 e 5).

## Riscos e pontos de atenção

- **`upstreamerr` é da P2 (revisão pós-P2):** `*upstreamerr.UpstreamError` já implementa `HTTPStatus()`/`mediamap.StatusError` (`upstreamerr.go:219–230`, commit `faa3e643`); não editar `upstreamerr/**`. Na Task 2, `bodyReadRecorder`/`bodyReadFailure` preservam a causa e o diagnóstico sanitizado (`Error()`/`SanitizedUpstreamDiagnostic()`) sem envolver o `*UpstreamError`; só timeout/cancelamento da leitura retornam `bodyReadFailure` sem `statusError` (nada na cadeia implementa `HTTPStatus`), enquanto corpo truncado mantém o status dos headers via `statusError`. As Tasks 1 e 5 cobrem essa distinção; a Task 5 também verifica o cancelamento após a leitura completa, antes do log e do retry da Task 6.
- **`Content any` zero-value:** `any(nil)` serializaria `"content":null`. Todos os produtores desta P5 atribuem string ou `[]mediamap.ChatPart`; o teste `TestOpencodeMultimodalTextOnlyByteIdentical` fixa a string byte a byte (incluindo escape HTML do `encoding/json`).
- **Estado global em testes:** `withAdmission` troca `mediamap.DefaultAdmission` e `captureWarnLogs` troca `os.Stderr`/logger global; os testes do pacote são sequenciais (não usar `t.Parallel()` neles) e ambos restauram no `t.Cleanup`/stop. A Task 4 implementa o release via `defer`, então cada teste que adquire permissão libera ao terminar mesmo em erro. No teste de retenção da admissão, o cleanup que desbloqueia o handler é registrado depois da fixture (LIFO: roda antes de `httptest.Server.Close`), libera permissões eventualmente concedidas e a aquisição final usa `context.WithTimeout`.
- **Memória:** a P5 não adiciona buffers além do caminho `PrepareChatMessage` já medido na F0 (pico 512,2 MiB ≤ 640 MiB; `AdmissionLimit = 2`); o retry reutiliza as notas (strings pequenas) e descarta as partes de mídia após a primeira serialização, mantendo a admissão até o fim do retry conforme a restrição global.
- **Egress:** `AllowLocalEndpoints` default `false` mantém o comportamento restritivo; a G (spec G, item 3) encaminha o snapshot em `cmd/server/main.go:2628–2638`. Sem a G, produção permanece restritiva (não quebra) e testes locais precisam do campo `true`.
- **Retry e sessão:** `sessionID` é calculado uma vez por `Complete` e reutilizado no retry; requisições únicas (Go/Zen, com/sem conversa) mantêm exatamente o comportamento existente. O retry não refaz `Prepare`, não baixa mídia de novo e não emite novo `ai_attachment_degraded`.
- **Redirect:** já protegido por `egress.SameOriginRedirect` (`client.go:38`); os testes 307/308 externos com mídia da Task 5 falham se essa proteção for removida ou afrouxada. Se um dia o client deixar de usar `CheckRedirect`, a Task 5 aponta a regressão imediatamente.
- **Anexos em mensagens de histórico:** apenas a última mensagem mapeia `Attachments` (convenção do use case/F0/P1); anexos de histórico estão fora de escopo. A condição de admissão usa a mesma regra (última mensagem), então nunca se adquire permissão para anexos ignorados.
