# Plano de Implementação — P2 OpenRouter: inferência multimodal (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** O adapter OpenRouter (reusa `openai.Client`/`ChatMessage`) passa a enviar anexos inline no wire Chat Completions, com admissão de mídia, retry texto-only único e **classificação estruturada** dos códigos de erro (inclusive embutidos em HTTP 200) antes da conversão para `UpstreamError`.

**Architecture:** `internal/adapters/ai/upstreamerr` ganha o campo estruturado `UpstreamError.Code` (preservado por `Envelope`, nunca renderizado) e `(*UpstreamError).HTTPStatus() int`, que classifica o retry (4xx/5xx) lendo apenas o código estruturado documentado — nunca texto livre. `internal/adapters/ai/openrouter/provider.go` adiciona `ProviderConfig.AllowLocalEndpoints` (egress restritivo por default), mapeia apenas os anexos da mensagem atual via `mediamap.PrepareChatMessage` + `SupportsAll` + `ChatContentParts`, adquire `mediamap.DefaultAdmission` antes do primeiro GET quando há anexos (release via `defer` até o fim do retry) e, em 4xx real ou em código 4xx reconhecido embutido em HTTP 200 com anexos efetivamente enviados, reconstrói uma única vez o corpo texto-only a partir das notas (sem novo download) com `mediamap.RetryEligible`/`LogRetryTextOnly`. O client `openai` e o `mediamap` são apenas consumidos.

**Tech Stack:** Go 1.26 (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/json`, `encoding/base64`, `github.com/msgfy/linktor/internal/adapters/ai/mediamap` (F0), `github.com/msgfy/linktor/internal/adapters/ai/upstreamerr`, `github.com/msgfy/linktor/internal/egress`, `github.com/msgfy/linktor/internal/application/service`, `github.com/msgfy/linktor/internal/media`, `pkg/logger`, `go.uber.org/zap`, `golangci-lint` (`.golangci.yml`).

## Global Constraints

- Admissão: `Acquire` antes do primeiro GET, mantida até o fim do retry; texto-only nunca adquire; release via `defer` (`mediamap.DefaultAdmission`, `AdmissionLimit = 2`, pico medido 512,2 MiB ≤ teto 640 MiB).
- Egress: fetch de mídia nativo consome política com default restritivo (`AllowLocalEndpoints = false`); o wiring dos builders em `cmd/server/main.go` é da G.
- Erros tipados sem texto upstream; POST sem redirect externo (já garantido por `RestrictRedirects: true` no client OpenRouter e por `egress.NewHTTPClient` no download); escalonamento sem URL/credencial/mídia (inclusive retry falho).
- Tetos de 64 MiB por mídia e agregado por direção (`media.MaxMediaBytes`); filename sempre sanitizado (`media.SafeFilename`); logs só com `message_id` UUID canônico minúsculo, sem URL, credencial, bytes, MIME cru ou ids não canônicos.
- Texto-only byte-idêntico: `content` string sem anexos; resposta `Content string` intacta (split `ChatMessage` entrada / `ChatResponseMessage` resposta da F0).
- Commits apenas pelo controller, um arquivo por task, code graph atualizado antes de cada commit. Implementador deixa os arquivos não commitados.
- Escopo da P2: `internal/adapters/ai/openrouter/**` e `internal/adapters/ai/upstreamerr/**` (propriedade da P2 nesta onda); pacote `openai` e `mediamap` são consumidos, não alterados.

---

## Escopo

**Dentro:**
- `internal/adapters/ai/openrouter/provider.go` (+ testes novos e atualização do teste de regressão texto-only);
- `internal/adapters/ai/upstreamerr/upstreamerr.go` + `upstreamerr_test.go`, apenas para preservar o código original estruturado e classificar o retry a partir dele (`upstreamerr.go:60–86` hoje perde o código).

**Fora:**
- `internal/adapters/ai/openai/**` (consumido: contrato de entrada `ChatMessage.Content any`, resposta `ChatResponseMessage.Content string`, erro tipado do Chat vêm da F0);
- `internal/adapters/ai/mediamap/**` (consumido; `PrepareChatMessage`, `SupportsAll`, `NewBudget`, `Admission`, `RetryEligible`, `LogRetryTextOnly`, `RetryAttachmentNote`, `ChatContentParts`);
- `cmd/server/main.go` (wiring do `AllowLocalEndpoints` e dos builders) e use case, que são da G;
- demais adapters (`anthropic`, `ollama`, `opencode`).

## Decisões de design (código real pós-F0 vs. esboço da spec)

1. **Contrato real do `mediamap` (F0 pós-revisão):** `mediamap.PrepareChatMessage(ctx, req, atts, budget, policy, supports) (Prepared[ChatPart], error)` devolve `Parts`, `Notes`, `Sent` e `Remaining`; `ChatContentParts(text, notes, media)` monta o array com a parte `text` primeiro (quando há texto ou notas) e as partes de mídia em ordem; `SupportsAll` é o predicado da família OpenAI (sempre `true` — todos os tipos são enviados, sem `unsupported_media`); o orçamento é `mediamap.NewBudget()` (64 MiB, débito pelo tamanho real baixado); `RetryAttachmentNote(att)` gera a nota de retirada no retry. `BuildChatAttachment` foi removida na revisão pós-execução da F0 e não é usada. A decisão string vs array é `len(Prepared.Sent) == 0` (string = texto original + notas de degradação; array = `ChatContentParts`).
2. **Admissão real:** `mediamap.DefaultAdmission.Acquire(ctx)` devolve `(release func(), err error)` com release vinculado à aquisição (`sync.Once`). O provider adquire antes de `PrepareChatMessage` (primeiro GET) quando a mensagem atual (última) tem `len(Attachments) > 0`, libera via `defer release()` no `Complete` (mantida durante o retry) e nunca adquire em texto-only (inclusive quando todos os anexos degradam antes de qualquer GET, a admissão é adquirida porque há anexos na mensagem).
3. **Classificação estruturada (M5) — extensão do `UpstreamError`:** `UpstreamError` ganha `Code any` com `json:"-"` (excluído da serialização JSON; o valor original decodificado do JSON — número ou string — é preenchido por `Envelope(statusCode, errType, code)` e nunca renderizado em `Body` nem logado) e o campo não exportado `statusFromText bool`. `(*UpstreamError).HTTPStatus() int` classifica o retry sem ler texto: (a) se `StatusCode` veio de texto legado inferido por `Wrap` (`statusFromText`) → `0`; (b) se o `StatusCode` real não é 200 nem 0 (4xx, 5xx, 201, 302 etc.) → esse `StatusCode` (o código embutido não classifica); (c) só com `StatusCode` 200 ou 0 (erro embutido em HTTP 200 ou choice sem status) → status de um **código numérico documentado** (`knownEnvelopeNumericCodes`: 400,401,402,403,408,429 → 4xx; 502,503,504 → 5xx); (d) senão, o `StatusCode` original (200/0). Assim `*upstreamerr.UpstreamError` implementa estruturalmente `mediamap.StatusError` e `RetryEligible` distingue 4xx de 5xx para HTTP real (400–499) e para erro embutido em 200 (`inlineError`/`choiceError`), enquanto 201/302 e status inferido de texto não habilitam retry. `Wrap` continua extraindo o prefixo `API error (<status>)` do texto legado apenas para compor o diagnóstico (`Error()`/`StatusCode`), marcando `statusFromText` para que `HTTPStatus()` devolva `0`. A classificação lê o `Code` original preservado (o código é capturado de `resp.Error.Code`/`choice.Error.Code` e entregue ao `Envelope` antes de qualquer renderização; a conversão deixa de perdê-lo) — nunca `Body` ou a mensagem. Código ausente, não numérico, fracionário, desconhecido ou string (`"invalid_key"` é rótulo documentado sem classe de status) não classifica como 4xx → propaga sem retry (fail-closed). As demais construções (`New`, `Wrap` sem envelope, `Transport`, `InvalidResponse`) não têm código porque o provider não o forneceu. Nenhuma leitura/parsing de texto livre é usada na classificação de retry; o único parsing de texto legado é o do prefixo `API error (<status>)` em `Wrap`, mantido apenas para o diagnóstico.
4. **Status real governa; embutido só em 200/0:** o client encaminha todo status diferente de 200 a `upstreamerr.ReadHTTPError` (`openai/client.go:289–295`, `ErrorBodyReadLimit > 0`), então o caminho HTTP do OpenRouter só entrega `Envelope(statusCode, ...)` com o status real. `HTTPStatus()` só classifica o `Code` embutido quando `StatusCode` é 200 (erro in-band em HTTP 200) ou 0 (choice sem status); para qualquer outro status (201, 302, 4xx, 5xx) o status HTTP real governa e o código embutido não cria classe de retry. Assim 400 real com corpo `code: 503` continua retry, 503 real com corpo `code: 400` não repete, e 201/302 com `code: 402` não repete. O `StatusCode` real (200/0 para embutidos) permanece no diagnóstico (`API error (200): ...`), preservando todos os testes existentes.
5. **Client `openai` consumido, não alterado:** o OpenRouter já usa `ErrorBodyReadLimit: upstreamerr.MaxErrorBodyBytes`, `RestrictRedirects: true`, `DecodeChoiceErrors: true`; o split `ChatMessage.Content any` / `ChatResponseMessage.Content string` da F0 permite montar a entrada multipart e ler `choice.Message.Content` string sem mudanças.
6. **Somente a mensagem atual:** apenas a última mensagem de `req.Messages` mapeia `Attachments` (mesma convenção do use case, do caminho custom e das demais verticais); anexos de histórico estão fora de escopo e permanecem content string. A condição de admissão usa a mesma regra (`currentAttachments`).
7. **Egress da mídia:** novo campo `ProviderConfig.AllowLocalEndpoints bool` (default `false`, restritivo), armazenado em `Provider.allowLocal` e consumido como `egress.Policy{AllowLocal: p.allowLocal}` no `PrepareChatMessage`. A G encaminha o snapshot em `cmd/server/main.go:2619–2626`; a P2 não toca esse arquivo. Sem o campo, produção permanece restritiva; os testes positivos de mídia usam fixture loopback com `AllowLocalEndpoints: true` e existe teste negativo com o default restritivo.
8. **Retry texto-only único:** `Complete` prepara uma única vez (`PrepareChatMessage`, com admissão retida) e, quando `requests.retry != nil`, `mediamap.RetryEligible(err, requests.sent)` é verdadeiro, `errors.As` encontra `mediamap.StatusError` e `ctx.Err() == nil`, registra `mediamap.LogRetryTextOnly(req, status, sent)` e envia **uma** segunda requisição texto-only (mesmo modelo/parâmetros/system/histórico; apenas a mensagem atual vira string = texto original + notas de degradação + `RetryAttachmentNote` de cada anexo enviado). Sem novo `Prepare`, sem novo GET, sem novo log de degradação, sem novo débito; a segunda falha propaga sem segundo retry. O gate explícito `ctx.Err() != nil` espelha `postWithRetry` do caminho custom (cancelamento não repete). 5xx, código ausente/desconhecido, `finish_reason=error` sem código e texto-only (ou todos os anexos degradados, `sent == 0`) propagam sem retry.
9. **Mensagens de erro preservadas:** `completeChat` mantém exatamente os textos atuais (`"OpenRouter completion failed: %w"` nos erros do client/inline/choice/eco de chave; `"no choices in OpenRouter response"` sem prefixo), então os testes existentes de diagnóstico sanitizado continuam verdes sem edição. O corpo upstream continua sem atravessar (`ReadHTTPError`/`Envelope` com free-text retido; `Wrap` idem, mantendo o prefixo legado `API error (<status>)` só no diagnóstico, sem habilitar retry).
10. **Regressão texto-only atualizada:** `provider_payload_regression_test.go` passa a montar uma requisição **sem** anexos (a fixture antiga tinha anexo e fixava o comportamento de ignorá-los, que a P2 muda) e fixa o corpo byte-idêntico com `content` string e a resposta `Content string` intacta.

## Arquivos da P2 (lista completa e definitiva)

- Modificar: `internal/adapters/ai/upstreamerr/upstreamerr_test.go` (Task 1)
- Modificar: `internal/adapters/ai/upstreamerr/upstreamerr.go` (Task 2)
- Modificar: `internal/adapters/ai/openrouter/provider_payload_regression_test.go` (Task 3)
- Criar: `internal/adapters/ai/openrouter/provider_multimodal_test.go` (Task 4)
- Modificar: `internal/adapters/ai/openrouter/provider.go` (Tasks 5 e 7)
- Criar: `internal/adapters/ai/openrouter/provider_retry_test.go` (Task 6)

Não alterar: `internal/adapters/ai/openrouter/provider_test.go` (fixtures/diagnósticos existentes), `internal/adapters/ai/openai/**`, `internal/adapters/ai/mediamap/**`, `cmd/server/main.go`, use case, demais adapters.

## Rastreabilidade requisitos → tasks

| Requisito da spec P2 | Tasks |
|---|---|
| 1. Entrada — `Content any`, string sem anexos byte-idêntica, mapeamento via mediamap (`SupportsAll`) | 3 (regressão), 4 (payload/degradação), 5 (implementação), 7 (reconstrução do retry) |
| 2. Admissão — `Acquire` antes do primeiro GET, release defer até o fim do retry, texto-only não adquire | 4 (testes de limite/cancelamento/texto-only), 5 (implementação), 6 (retenção no retry), 7 (retry dentro do defer) |
| 3. Classificação estruturada (M5) — `inlineError`/`choiceError` preservam/classificam o código antes da conversão, sem texto livre; `Code` fora do JSON; `Wrap` não habilita retry | 1 (testes do `UpstreamError`), 2 (extensão `Code` com `json:"-"` + `statusFromText` + `HTTPStatus`), 6 (matrizes top-level/choice + status 201/302 + `Wrap`), 7 (fluxo do retry e documentação de `inlineError`/`choiceError`) |
| 4. Retry — 4xx real ou embutido em 200 reconhecido como 4xx com anexos enviados → 1 retry texto-only + log; 5xx/ausente/desconhecido/`finish_reason=error` sem código/texto-only sem retry | 6 (matrizes, log, sem re-download), 7 (implementação) |
| 5. Erros — corpo upstream com mídia não atravessa para o escalonamento | 6 (respostas hostis e retry falho), 7 (mantém composição sanitizada) |
| Testes: matriz de códigos estruturados (com e sem anexos) | 1, 6 |
| Testes: payload por tipo + GET único + débito real | 4 |
| Testes: regressão texto-only (corpo byte-idêntico; resposta `Content string`) | 3, 4 |
| Testes: admissão (limite, cancelamento via ctx, texto-only intocado) | 4, 6 |
| Testes: degradação (`invalid_url`/`too_large`/`empty_download`/`fetch_failed`, sem `unsupported_media`) | 4, 5 |
| Testes: respostas hostis ecoando mídia sem corpo upstream | 6 |
| Critérios de aceite (`go test`, `golangci-lint`, nenhum `UpstreamError` sem código original) | Gate final |

---

## Phase 1: Contratos e testes de base

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 1: `upstreamerr_test.go` — código estruturado preservado e classificação 4xx/5xx

**Depends on:** [] — global numeric task IDs; `[]` if this task waits for nothing

**Files:**
- Modify: `internal/adapters/ai/upstreamerr/upstreamerr_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/upstreamerr/... -count=1` — expected FAIL to build: `e.Code undefined` e `e.HTTPStatus undefined` (`UpstreamError` ainda não preserva/classifica o código). O teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Envelope`, `New`, `Wrap`, `Transport`, `ReadHTTPError`, `MaxErrorBodyBytes`, `UpstreamError` (existentes) e `mediamap.RetryEligible` (F0).
- Produces: contrato executável de `UpstreamError.Code any` (código original preservado, fora da serialização JSON) e `(*UpstreamError).HTTPStatus() int` (ignora status inferido de texto pelo `Wrap`; status real ≠ 200/0 governa; só com 200/0 classifica código numérico documentado; senão o status original; nunca lê texto livre) para a Task 2.

- [ ] **Step 1: Acrescentar o import do `mediamap` e os três testes ao final do arquivo**

No bloco de imports de `upstreamerr_test.go`, acrescentar o grupo local após `testify`:

```go
	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
```

Acrescentar ao final do arquivo:

```go
func TestUpstreamError_StructuredCodeAndClassification(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		code       any
		wantCode   any
		wantStatus int
	}{
		{"inline_documented_4xx", http.StatusOK, float64(402), float64(402), 402},
		{"inline_documented_429_int", http.StatusOK, 429, 429, 429},
		{"inline_documented_5xx", http.StatusOK, float64(502), float64(502), 502},
		{"inline_documented_string", http.StatusOK, "invalid_key", "invalid_key", http.StatusOK},
		{"inline_absent_code", http.StatusOK, nil, nil, http.StatusOK},
		{"inline_unknown_numeric", http.StatusOK, float64(999), float64(999), http.StatusOK},
		{"inline_unknown_string", http.StatusOK, "sk-or-secret-code", "sk-or-secret-code", http.StatusOK},
		{"inline_fractional_numeric", http.StatusOK, 402.5, 402.5, http.StatusOK},
		{"statusless_documented_4xx", 0, float64(402), float64(402), 402},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := Envelope(tt.status, "", tt.code)

			assert.Equal(t, tt.wantCode, e.Code, "código original preservado em campo estruturado")
			assert.Equal(t, tt.wantStatus, e.HTTPStatus(), "classificação lê só o código estruturado documentado")
			assert.NotContains(t, e.Error(), "sk-or-secret-code")
		})
	}
}

func TestUpstreamError_HTTPStatusRealStatusWins(t *testing.T) {
	t.Run("real 4xx wins over 5xx code", func(t *testing.T) {
		e := Envelope(http.StatusBadRequest, "", float64(503))
		assert.Equal(t, http.StatusBadRequest, e.HTTPStatus())
		assert.Equal(t, float64(503), e.Code)
		assert.True(t, mediamap.RetryEligible(e, 1))
	})
	t.Run("real 5xx wins over 4xx code", func(t *testing.T) {
		e := Envelope(http.StatusServiceUnavailable, "", float64(400))
		assert.Equal(t, http.StatusServiceUnavailable, e.HTTPStatus())
		assert.Equal(t, float64(400), e.Code)
		assert.False(t, mediamap.RetryEligible(e, 1))
	})
	t.Run("embedded classification only for status 200 or 0", func(t *testing.T) {
		ok200 := Envelope(http.StatusOK, "", float64(402))
		assert.Equal(t, 402, ok200.HTTPStatus())
		assert.True(t, mediamap.RetryEligible(ok200, 1), "erro embutido em HTTP 200 reconhecido como 4xx habilita retry")

		statusless := Envelope(0, "", float64(402))
		assert.Equal(t, 402, statusless.HTTPStatus())
		assert.True(t, mediamap.RetryEligible(statusless, 1), "choice sem status com 4xx reconhecido habilita retry")

		for _, status := range []int{http.StatusCreated, http.StatusFound, http.StatusNoContent, http.StatusNotModified} {
			e := Envelope(status, "", float64(402))
			assert.Equal(t, status, e.HTTPStatus(), "status real %d governa; código embutido não classifica", status)
			assert.Equal(t, float64(402), e.Code)
			assert.False(t, mediamap.RetryEligible(e, 1), "status real %d com código embutido não habilita retry", status)
		}
	})
	t.Run("new and transport carry no structured code", func(t *testing.T) {
		choiceErr := New(0, "OpenRouter choice reported an error", "")
		assert.Nil(t, choiceErr.Code)
		assert.Zero(t, choiceErr.HTTPStatus())
		transportErr := Transport(errors.New("dial tcp"))
		assert.Nil(t, transportErr.Code)
		assert.Zero(t, transportErr.HTTPStatus())
	})
	t.Run("wrap text status keeps the legacy diagnostic but never enables retry", func(t *testing.T) {
		e := Wrap(errors.New("API error (401): HOSTILE_FREE_TEXT"))
		assert.Equal(t, http.StatusUnauthorized, e.StatusCode, "diagnóstico legado preservado")
		assert.Equal(t, "API error (401): message withheld: free text not redactable", e.Error())
		assert.Nil(t, e.Code)
		assert.Zero(t, e.HTTPStatus(), "status inferido de texto livre não classifica retry")
		assert.False(t, mediamap.RetryEligible(e, 1), "status inferido de texto livre não habilita retry")
		assert.NotContains(t, e.Error(), "HOSTILE_FREE_TEXT")
	})
	t.Run("read http error preserves the envelope code", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusPaymentRequired,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"code":402,"message":"credits sk-secret"}}`)),
		}
		e := ReadHTTPError(resp, MaxErrorBodyBytes, false)
		assert.Equal(t, float64(402), e.Code)
		assert.Equal(t, http.StatusPaymentRequired, e.HTTPStatus())
		assert.NotContains(t, e.Error(), "credits")
	})
	t.Run("read http error keeps unknown code without classification", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"weird_code","message":"secret"}}`)),
		}
		e := ReadHTTPError(resp, MaxErrorBodyBytes, false)
		assert.Equal(t, "weird_code", e.Code)
		assert.Equal(t, http.StatusBadRequest, e.HTTPStatus())
		assert.NotContains(t, e.Error(), "weird_code")
	})
}

func TestUpstreamError_StructuredCodeNotSerialized(t *testing.T) {
	hostileCodes := []any{
		"https://cdn.example/a.png?sig=HOSTILE_URL sk-or-secret HOSTILE_MEDIA",
		map[string]any{
			"url":   "https://cdn.example/b.png?sig=HOSTILE_URL",
			"key":   "sk-or-secret",
			"media": "HOSTILE_MEDIA",
		},
	}
	for _, code := range hostileCodes {
		e := Envelope(http.StatusOK, "", code)

		raw, err := json.Marshal(e)
		require.NoError(t, err)
		serialized := string(raw)
		for _, forbidden := range []string{"HOSTILE_URL", "HOSTILE_MEDIA", "cdn.example", "sk-or-secret", `"Code"`} {
			assert.NotContains(t, serialized, forbidden, "Code não pode ser serializado em JSON")
		}
		assert.Equal(t, code, e.Code, "valor estruturado continua legível internamente")
		assert.NotContains(t, e.Error(), "HOSTILE")
	}
}
```

- [ ] **Step 2: Rodar o pacote e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/upstreamerr/... -count=1`
Expected: FAIL to build — `e.Code undefined (type *UpstreamError has no field or method Code)` e `e.HTTPStatus undefined`.

## Phase 2: Implementação de `upstreamerr`

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` task is approved and committed and its file is free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: `upstreamerr.go` — preservar `Code` e classificar via `HTTPStatus()`

**Depends on:** [1]

**Files:**
- Modify: `internal/adapters/ai/upstreamerr/upstreamerr.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/upstreamerr/... -count=1` — expected PASS (fecha o vermelho da Task 1; os testes existentes de rótulos sanitizados continuam verdes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 1.
- Produces: `UpstreamError.Code any` com `json:"-"` (preenchido por `Envelope`, nunca renderizado nem serializado), `UpstreamError.statusFromText bool` (status legado inferido por `Wrap`, só diagnóstico) e `(*UpstreamError).HTTPStatus() int` (ignora `statusFromText`; status real ≠ 200/0 governa; só 200/0 classifica código numérico documentado) + `documentedCodeStatus(code any) int`. O método satisfaz estruturalmente `mediamap.StatusError`; `New`/`Wrap`/`Transport`/`InvalidResponse`/`ReadSuccessBody`/`ReadHTTPError` (fallback) mantêm `Code == nil`; `Wrap` mantém o diagnóstico legado (`StatusCode`/`Error()`) sem habilitar retry.

- [ ] **Step 1: Estender `UpstreamError` com o código estruturado e a marca de status de texto**

Substituir o tipo `UpstreamError` (linhas ~60–67) por:

```go
// UpstreamError is a local upstream failure diagnostic: the HTTP status when
// known, the provider's structured error code when supplied (preserved for
// classification, never rendered or serialized) and local diagnostic text
// (never upstream free text).
type UpstreamError struct {
	StatusCode int    // HTTP status of the failure; 0 when it carries none
	Body       string // local diagnostic text; upstream free text is withheld

	// Code is the provider's structured error code exactly as supplied in the
	// response envelope (JSON-decoded number or string); nil when the provider
	// gave none. It is excluded from JSON serialization and never rendered or
	// logged: only documented labels appear in Body.
	Code any `json:"-"`

	// statusFromText marks StatusCode as inferred from legacy error text by
	// Wrap; it feeds only the diagnostic prefix and never retry classification.
	statusFromText bool

	cause error
}
```

- [ ] **Step 2: Fazer `Envelope` preservar o código original**

Substituir `Envelope` (linhas ~80–86) por:

```go
// Envelope builds a local diagnostic for a parsed upstream error envelope: the
// status is preserved, a documented error type or code is named, the free-text
// message is always withheld, and the original structured code is preserved in
// Code (never rendered or serialized) so retry classification never reads
// diagnostic text.
func Envelope(statusCode int, errType string, code any) *UpstreamError {
	body := withheldFreeText
	if label := envelopeLabel(errType, code); label != "" {
		body = label + ": " + withheldFreeText
	}
	return &UpstreamError{StatusCode: statusCode, Body: body, Code: code}
}
```

- [ ] **Step 3: Marcar em `Wrap` o status inferido do texto legado**

Substituir `Wrap` (linhas ~163–177) por (o prefixo `API error (<status>)` continua no diagnóstico; a marca impede que esse status habilite retry):

```go
// Wrap passes through a sanitized error or converts any other error into a
// local diagnostic: the "API error (<status>): " prefix is preserved when
// present, free text is withheld, and the cause stays reachable via Unwrap.
// A status parsed from the legacy text is marked statusFromText: it shapes the
// diagnostic only and never enables retry classification.
func Wrap(err error) *UpstreamError {
	if upstream, ok := err.(*UpstreamError); ok {
		return upstream
	}
	statusCode := 0
	statusFromText := false
	text := err.Error()
	if rest, ok := strings.CutPrefix(text, "API error ("); ok {
		if end := strings.Index(rest, "): "); end >= 0 {
			if code, parseErr := strconv.Atoi(rest[:end]); parseErr == nil {
				statusCode = code
				statusFromText = true
			}
		}
	}
	return &UpstreamError{StatusCode: statusCode, Body: withheldFreeText, cause: err, statusFromText: statusFromText}
}
```

- [ ] **Step 4: Acrescentar `HTTPStatus` e a classificação fechada, após `Unwrap`**

```go
// HTTPStatus returns the HTTP status used by retry classification. A status
// inferred from legacy error text by Wrap never applies: only a real HTTP
// status or a documented numeric structured code is classified. The real
// status governs whenever it is not HTTP 200 nor absent (0), including other
// non-200 statuses such as 201 or 302; embedded codes are classified only for
// HTTP 200 (or a statusless in-band diagnostic, 0). Absent, non-numeric or
// unknown codes keep the original status and never classify as 4xx. Only
// structured fields are read — never Body or any free text. It structurally
// implements mediamap.StatusError.
func (e *UpstreamError) HTTPStatus() int {
	if e.statusFromText {
		return 0
	}
	if e.StatusCode != http.StatusOK && e.StatusCode != 0 {
		return e.StatusCode
	}
	if status := documentedCodeStatus(e.Code); status != 0 {
		return status
	}
	return e.StatusCode
}

// documentedCodeStatus maps a documented numeric error code to its HTTP
// status; any other value (absent, string, non-integral, unknown) is 0.
func documentedCodeStatus(code any) int {
	switch c := code.(type) {
	case float64:
		if n := int(c); float64(n) == c && knownEnvelopeNumericCodes[n] {
			return n
		}
	case int:
		if knownEnvelopeNumericCodes[c] {
			return c
		}
	}
	return 0
}
```

- [ ] **Step 5: Rodar o pacote**

Run: `go test ./internal/adapters/ai/upstreamerr/... -count=1`
Expected: PASS (todos os testes existentes + Task 1). Os testes existentes de `Wrap` que fixam `StatusCode == 401` e `API error (401): ...` continuam verdes porque o diagnóstico legado foi preservado.

## Phase 3: Regressão texto-only byte-idêntica

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` task is approved and committed and its file is free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 3: `provider_payload_regression_test.go` — regressão texto-only byte-idêntica

**Depends on:** [2]

**Files:**
- Modify: `internal/adapters/ai/openrouter/provider_payload_regression_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openrouter -run '^TestOpenRouterProvider_TextOnlyPayloadByteIdentical$' -count=1` — expected PASS (o código atual já é texto-only; o teste passa a fixar a requisição sem anexos antes da implementação e a asserção de `resp.Content` string).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `Provider.Complete` (existentes). Depende da Task 2 porque a verificação `go test ./internal/adapters/ai/openrouter` compila o pacote `upstreamerr` que ela altera (leitura reservada); `openrouter` ainda não consome nenhum símbolo novo do `upstreamerr`.
- Produces: fixture de regressão texto-only sem anexos (corpo HTTP completo esperado byte a byte + resposta `Content string`), que a Task 5 não pode quebrar.

- [ ] **Step 1: Substituir o conteúdo do arquivo por**

```go
package openrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/stretchr/testify/require"
)

// TestOpenRouterProvider_TextOnlyPayloadByteIdentical pins the text-only
// request wire: without attachments the body is byte-identical to the
// historical payload (content string) and the response Content string is
// returned intact, with no media GET.
func TestOpenRouterProvider_TextOnlyPayloadByteIdentical(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read chat completion body: %v", err)
			}
			mu.Lock()
			bodies = append(bodies, string(body))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	var req service.CompletionRequest
	require.NoError(t, json.Unmarshal([]byte(`{
		"model":"modelo-1","max_tokens":10,"temperature":0.2,"system_prompt":"sys",
		"messages":[{"role":"user","content":"hi"}]
	}`), &req))

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: srv.URL, DefaultModel: "modelo-1"})
	resp, err := p.Complete(context.Background(), &req)
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Content, "resposta Content string intacta")

	mu.Lock()
	got := append([]string(nil), bodies...)
	mu.Unlock()
	require.Len(t, got, 1, "expected exactly one POST /chat/completions call")
	require.Equal(t,
		`{"model":"modelo-1","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`,
		got[0])
}
```

- [ ] **Step 2: Rodar o teste**

Run: `go test ./internal/adapters/ai/openrouter -run '^TestOpenRouterProvider_TextOnlyPayloadByteIdentical$' -count=1`
Expected: PASS.

## Phase 4: Testes de mapeamento multimodal

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 4: `provider_multimodal_test.go` — mapeamento, degradação, egress, débito e admissão

**Depends on:** [2, 3]

**Files:**
- Create: `internal/adapters/ai/openrouter/provider_multimodal_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openrouter -run '^TestOpenRouterMultimodal' -count=1` — expected FAIL to build: `ProviderConfig.AllowLocalEndpoints` ainda não existe e o mapeamento/admissão ainda não foram implementados (Task 5). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`/`ProviderConfig`, `Provider.Complete`, `service.CompletionRequest`/`Message`/`MediaAttachment`, `mediamap.DefaultAdmission`/`NewAdmission`, `media.MaxMediaBytes`, `logger.Init`. Depende da Task 3 porque `go test` compila o pacote `openrouter` inteiro (inclusive o `provider_payload_regression_test.go` já commitado) e da Task 2 porque a mesma verificação compila o pacote `upstreamerr` alterado por ela (leituras reservadas).
- Produces: helpers de teste reutilizados pela Task 6 (`newORMultimodalFixture`, `orMultimodalFixture.mediaURL/provider/getCount/getCountFor/getAuthCount/postCount/postBodies`, `orDecodeMessages`, `orContentString`, `orContentParts`, `orRequestWithAttachments`, `orImageAttachment`, `orCaptureWarnLogs`, `withAdmission`, `orTestPNG`, `orChatOK`) e a matriz de payload/degradacão/egress/texto-only/débito/admissão.

- [ ] **Step 1: Escrever o arquivo de testes**

```go
package openrouter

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
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

var (
	orTestPNG = []byte("\x89PNG\r\n\x1a\nopenrouter-png")
	orTestWAV = []byte("RIFF\x18\x00\x00\x00WAVEopenrouter-audio")
	orTestPDF = []byte("%PDF-1.4\nopenrouter-openrouter-pdf\n")
	orTestMP4 = []byte("\x00\x00\x00\x18ftypmp42openrouter-video")
	orChatOK  = chatCompletionJSON("ok", "openai/gpt-4o-mini")
)

type orMultimodalFixture struct {
	t        *testing.T
	mu       sync.Mutex
	gets     map[string]int
	totalGet int
	getsAuth int
	posts    []string
	mediaSrv *httptest.Server
	apiSrv   *httptest.Server
}

// newORMultimodalFixture starts a media server serving mediaPayloads by path
// and an API server whose /models answers an empty catalog; every POST is
// captured and delegated to api when non-nil, otherwise the server answers
// orChatOK.
func newORMultimodalFixture(t *testing.T, mediaPayloads map[string][]byte, api func(w http.ResponseWriter, r *http.Request, attempt int, body string)) *orMultimodalFixture {
	t.Helper()
	f := &orMultimodalFixture{t: t, gets: map[string]int{}}
	f.mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.totalGet++
		f.gets[r.URL.Path]++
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
		if r.Method == http.MethodGet && r.URL.Path == "/models" {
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
		f.posts = append(f.posts, string(raw))
		attempt := len(f.posts)
		f.mu.Unlock()
		if api != nil {
			api(w, r, attempt, string(raw))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	}))
	t.Cleanup(f.apiSrv.Close)
	return f
}

func (f *orMultimodalFixture) mediaURL(path string) string { return f.mediaSrv.URL + path }

func (f *orMultimodalFixture) provider(allowLocal bool) *Provider {
	f.t.Helper()
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-or-test",
		baseURL:             f.apiSrv.URL,
		AllowLocalEndpoints: allowLocal,
	})
}

func (f *orMultimodalFixture) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.totalGet
}

func (f *orMultimodalFixture) getCountFor(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[path]
}

func (f *orMultimodalFixture) getAuthCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.getsAuth
}

func (f *orMultimodalFixture) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *orMultimodalFixture) postBodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.posts))
	copy(out, f.posts)
	return out
}

type orWireMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func orDecodeMessages(t *testing.T, body string) []orWireMessage {
	t.Helper()
	var req struct {
		Messages []orWireMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req.Messages
}

func orContentString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	require.NoError(t, json.Unmarshal(raw, &s), "content deve ser string: %s", raw)
	return s
}

func orContentParts(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(raw, &parts), "content deve ser array de partes: %s", raw)
	return parts
}

func orRequestWithAttachments(content string, atts ...service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:       "openai/gpt-4o-mini",
		MessageID:   "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		Messages:    []service.Message{{Role: "user", Content: content, Attachments: atts}},
		MaxTokens:   64,
		Temperature: 0.5,
	}
}

func orImageAttachment(url, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: name, URL: url}
}

// orCaptureWarnLogs swaps the package logger for a JSON warn logger writing to
// a pipe and returns a stop function that restores the logger and returns the
// captured text. Tests in this package are sequential; do not mark tests that
// use it as parallel.
func orCaptureWarnLogs(t *testing.T) func() string {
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

func TestOpenRouterMultimodalPayloadByType(t *testing.T) {
	payloads := map[string][]byte{
		"/foto.png":  orTestPNG,
		"/audio.wav": orTestWAV,
		"/doc.pdf":   orTestPDF,
		"/video.mp4": orTestMP4,
		"/note.txt":  []byte("nota"),
	}
	f := newORMultimodalFixture(t, payloads, nil)
	req := orRequestWithAttachments("olha os anexos",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png"),
		service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: f.mediaURL("/audio.wav")},
		service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "pasta/doc.pdf", URL: f.mediaURL("/doc.pdf")},
		service.MediaAttachment{Type: "video", MimeType: "video/mp4", Filename: "video.mp4", URL: f.mediaURL("/video.mp4")},
		service.MediaAttachment{Type: "sticker", MimeType: "text/plain", Filename: "a/b.txt", URL: f.mediaURL("/note.txt")},
	)
	req.SystemPrompt = "Seja útil"
	req.Messages = append([]service.Message{{Role: "assistant", Content: "histórico"}}, req.Messages...)
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content, "resposta Content string intacta")
	assert.Equal(t, 5, f.getCount(), "um GET único por anexo")
	assert.Zero(t, f.getAuthCount(), "download de mídia não envia credencial")
	require.Equal(t, 1, f.postCount())

	body := f.postBodies()[0]
	messages := orDecodeMessages(t, body)
	require.Len(t, messages, 3)
	assert.Equal(t, "system", messages[0].Role)
	assert.Equal(t, "Seja útil", orContentString(t, messages[0].Content))
	assert.Equal(t, "assistant", messages[1].Role)
	assert.Equal(t, "histórico", orContentString(t, messages[1].Content), "histórico permanece string")
	assert.Equal(t, "user", messages[2].Role)
	want := []map[string]any{
		{"type": "text", "text": "olha os anexos"},
		{"type": "image_url", "image_url": map[string]any{
			"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(orTestPNG),
		}},
		{"type": "input_audio", "input_audio": map[string]any{
			"data":   base64.StdEncoding.EncodeToString(orTestWAV),
			"format": "wav",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(orTestPDF),
			"filename":  "pasta_doc.pdf",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(orTestMP4),
			"filename":  "video.mp4",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("nota")),
			"filename":  "a_b.txt",
		}},
	}
	assert.Equal(t, want, orContentParts(t, messages[2].Content))
	assert.NotContains(t, body, f.mediaURL("/"))
	assert.NotContains(t, body, "pasta/doc.pdf")
	assert.NotContains(t, body, "a/b.txt")
}

func TestOpenRouterMultimodalMediaOnlyOmitsTextPart(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), orRequestWithAttachments("", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	require.Equal(t, 1, f.getCount())
	messages := orDecodeMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := orContentParts(t, messages[0].Content)
	require.Len(t, parts, 1)
	assert.Equal(t, "image_url", parts[0]["type"])
	_, hasText := parts[0]["text"]
	assert.False(t, hasText, "parte de mídia não carrega a chave text")
}

func TestOpenRouterMultimodalRealDebit(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nopenrouter-debit")
	f := newORMultimodalFixture(t, map[string][]byte{
		"/a.png": png,
		"/b.png": png,
		"/c.png": png,
	}, nil)
	first := orImageAttachment(f.mediaURL("/a.png"), "a.png")
	second := orImageAttachment(f.mediaURL("/b.png"), "b.png")
	second.SizeBytes = media.MaxMediaBytes - 5
	third := orImageAttachment(f.mediaURL("/c.png"), "c.png")
	p := f.provider(true)
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", first, second, third))
	require.NoError(t, err)

	assert.Equal(t, 2, f.getCount(), "o anexo acima do saldo restante (débito real) não faz GET")
	assert.Equal(t, 1, f.getCountFor("/a.png"))
	assert.Zero(t, f.getCountFor("/b.png"))
	assert.Equal(t, 1, f.getCountFor("/c.png"))
	require.Equal(t, 1, f.postCount())
	messages := orDecodeMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := orContentParts(t, messages[0].Content)
	require.Len(t, parts, 3, "texto com a nota do b.png + partes a.png e c.png")
	assert.Equal(t, "text", parts[0]["type"])
	text, _ := parts[0]["text"].(string)
	assert.Contains(t, text, "olha")
	assert.Contains(t, text, `[Anexo image "b.png" não enviado ao modelo: tamanho acima do limite.]`)
	assert.NotContains(t, text, "a.png")
	assert.Contains(t, f.postBodies()[0], base64.StdEncoding.EncodeToString(png))
}

func TestOpenRouterMultimodalDegradationReasons(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{
		"/vazio.bin": {},
		"/foto.png":  orTestPNG,
	}, nil)
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://cdn.invalid.example/invalido.png?sig=SEGREDO"}
	tooLarge := orImageAttachment(f.mediaURL("/foto.png"), "grande.png")
	tooLarge.SizeBytes = media.MaxMediaBytes + 1
	empty := orImageAttachment(f.mediaURL("/vazio.bin"), "vazio.bin")
	missing := orImageAttachment(f.mediaURL("/sumiu.png"), "sumiu.png")
	ok := orImageAttachment(f.mediaURL("/foto.png"), "foto.png")

	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", invalid, tooLarge, empty, missing, ok))
	require.NoError(t, err)
	logged := logs()

	assert.Equal(t, 1, f.postCount())
	assert.Equal(t, 1, f.getCountFor("/vazio.bin"))
	assert.Equal(t, 1, f.getCountFor("/sumiu.png"))
	assert.Equal(t, 1, f.getCountFor("/foto.png"), "só o anexo válido baixa a foto; too_large não faz GET")
	assert.Zero(t, f.getCountFor("/invalido.png"))

	messages := orDecodeMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := orContentParts(t, messages[0].Content)
	require.Len(t, parts, 2, "parte text com notas + imagem enviada")
	assert.Equal(t, "text", parts[0]["type"])
	wantText := "olha\n" +
		`[Anexo image "invalido.png" não enviado ao modelo: URL inválida.]` + "\n" +
		`[Anexo image "grande.png" não enviado ao modelo: tamanho acima do limite.]` + "\n" +
		`[Anexo image "vazio.bin" não enviado ao modelo: arquivo vazio.]` + "\n" +
		`[Anexo image "sumiu.png" não enviado ao modelo: falha ao obter o arquivo.]`
	assert.Equal(t, wantText, parts[0]["text"])
	assert.Equal(t, "image_url", parts[1]["type"])

	body := f.postBodies()[0]
	for _, forbidden := range []string{"unsupported_media", "tipo não suportado", "SEGREDO", "ftp://", "cdn.invalid.example", "sk-or-test"} {
		assert.NotContains(t, body, forbidden)
	}
	for _, forbidden := range []string{"unsupported_media", "tipo não suportado", "SEGREDO", "ftp://", "cdn.invalid.example", "sk-or-test"} {
		assert.NotContains(t, logged, forbidden)
	}
	for _, reason := range []string{"invalid_url", "too_large", "empty_download", "fetch_failed"} {
		assert.Contains(t, logged, `"reason":"`+reason+`"`)
	}
	assert.Contains(t, logged, `"msg":"ai_attachment_degraded"`)
	assert.NotContains(t, logged, `"unsupported_media"`)
}

func TestOpenRouterMultimodalEgressDefaultRestrictive(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
	p := f.provider(false) // default restritivo: AllowLocalEndpoints false
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	assert.Zero(t, f.getCount(), "loopback bloqueado pelo egress default")
	assert.Equal(t, 1, f.postCount())
	body := f.postBodies()[0]
	messages := orDecodeMessages(t, body)
	require.Len(t, messages, 1)
	assert.Equal(t, "olha\n[Anexo image \"foto.png\" não enviado ao modelo: falha ao obter o arquivo.]",
		orContentString(t, messages[0].Content))
	assert.NotContains(t, body, "data:")
	assert.NotContains(t, body, "unsupported_media")
}

func TestOpenRouterMultimodalAdmission(t *testing.T) {
	t.Run("texto_only_nao_adquire", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		defer rel()
		f := newORMultimodalFixture(t, nil, nil)
		p := f.provider(true)
		resp, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model:    "openai/gpt-4o-mini",
			Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err, "texto-only não pode esperar a admissão")
		require.Equal(t, "ok", resp.Content)
		assert.Equal(t, 1, f.postCount())
		assert.Zero(t, f.getCount())
	})

	t.Run("limite_bloqueia_antes_do_get", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		defer rel()
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
		p := f.provider(true)
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err = p.Complete(ctx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded, "admissão bloqueia além do limite")
		assert.Zero(t, f.getCount(), "nenhum GET antes da admissão")
		assert.Zero(t, f.postCount(), "nenhum POST antes da admissão")
	})

	t.Run("cancelamento_na_espera", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		defer rel()
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
		p := f.provider(true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		started := make(chan struct{})
		go func() {
			close(started)
			_, err := p.Complete(ctx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			done <- err
		}()
		<-started
		cancel()
		select {
		case err := <-done:
			require.Error(t, err)
			assert.ErrorIs(t, err, context.Canceled, "cancelamento via ctx falha a admissão")
		case <-time.After(2 * time.Second):
			t.Fatal("Complete não retornou após cancelar o ctx")
		}
		assert.Zero(t, f.getCount())
		assert.Zero(t, f.postCount())
	})

	t.Run("release_libera", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
		p := f.provider(true)
		waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		_, err = p.Complete(waitCtx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		cancel()
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Zero(t, f.getCount())
		rel()
		resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 1, f.getCount())
		assert.Equal(t, 1, f.postCount())
	})
}
```

- [ ] **Step 2: Rodar o pacote e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/openrouter -run '^TestOpenRouterMultimodal' -count=1`
Expected: FAIL to build — `unknown field AllowLocalEndpoints in struct literal of type ProviderConfig`.

## Phase 5: Mapeamento multimodal e admissão no `provider.go`

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 5: `provider.go` — `AllowLocalEndpoints`, mapeamento via mediamap e admissão

**Depends on:** [2, 3, 4]

**Files:**
- Modify: `internal/adapters/ai/openrouter/provider.go` — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/openrouter/... -count=1` — expected PASS (fecha o vermelho da Task 4 e mantém a regressão da Task 3 e a suíte existente verdes).
- `go test ./internal/adapters/ai/upstreamerr/... -count=1` — expected PASS (Task 2 no mesmo tree).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.PrepareChatMessage`, `NewBudget`, `SupportsAll`, `ChatContentParts`, `CombineTextNotes`, `DefaultAdmission.Acquire` (F0), `ProviderConfig`/`Complete` existentes, a fixture de regressão atualizada da Task 3 (deliverable) e os testes vermelhos da Task 4 (deliverable). Depende da Task 2 porque a verificação `go test ./internal/adapters/ai/openrouter/...` compila o pacote `upstreamerr` que ela altera (leitura reservada); `openrouter` não consome nenhum símbolo novo do `upstreamerr` até a Task 7.
- Produces: `ProviderConfig.AllowLocalEndpoints bool`, `Provider.allowLocal bool`, helper `currentAttachments(req) []service.MediaAttachment`, `(*Provider).chatRequest(ctx, req) (*openai.ChatCompletionRequest, error)` e o `Complete` com admissão adquirida (defer release) antes do primeiro GET; a Task 7 consome `chatRequest`/`currentAttachments` e transforma `chatRequest` em `chatRequests` com o retry.

- [ ] **Step 1: Acrescentar o import do `mediamap`**

No bloco de imports de `provider.go`, acrescentar na ordem alfabética do grupo local:

```go
	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
```

- [ ] **Step 2: Adicionar o campo de egress restritivo no `Provider` e no `ProviderConfig`**

Substituir o tipo `Provider` e o tipo `ProviderConfig` por:

```go
// Provider implements the AIProvider interface for OpenRouter.
type Provider struct {
	client             *openai.Client
	catalog            *modelcatalog.Catalog
	defaultModel       string
	apiKey             string
	baseURL            string            // effective base URL (test override in tests)
	keyClient          *http.Client      // GET /key credential validation
	attributionHeaders map[string]string // HTTP-Referer/X-Title; nil when unset
	allowLocal         bool              // media download egress policy (default restrictive)
}

// ProviderConfig holds configuration for the OpenRouter provider.
// baseURL is an unexported test override; production uses defaultBaseURL.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string // OPENROUTER_DEFAULT_MODEL; falls back to defaultModelFallback
	SiteURL      string // → HTTP-Referer (OpenRouter attribution ranking header)
	AppTitle     string // → X-Title (OpenRouter attribution ranking header)
	Timeout      time.Duration
	// AllowLocalEndpoints lets media downloads reach loopback/private
	// destinations (deployment opt-in); false keeps the restrictive default.
	AllowLocalEndpoints bool
	baseURL             string // test-only override (in-package)
}
```

No retorno de `NewProvider`, acrescentar o campo:

```go
	return &Provider{
		client:             client,
		catalog:            catalog,
		defaultModel:       defaultModel,
		apiKey:             apiKey,
		baseURL:            baseURL,
		keyClient:          &http.Client{Timeout: timeout, CheckRedirect: egress.SameOriginRedirect},
		attributionHeaders: extraHeaders,
		allowLocal:         config.AllowLocalEndpoints,
	}
```

- [ ] **Step 3: Substituir `Complete` e acrescentar `currentAttachments` + `chatRequest`**

Substituir o corpo de `Complete` (linhas ~176–246) por:

```go
// Complete generates a completion from messages. The current (last) message
// attachments are sent inline through mediamap; when the message carries
// attachments, admission is acquired before the first GET and held through the
// call (released by defer).
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	if len(currentAttachments(req)) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}

	chatReq, err := p.chatRequest(ctx, req)
	if err != nil {
		return nil, err
	}

	resp, err := p.client.CreateChatCompletion(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(err))
	}
	if inlineErr := p.inlineError(resp); inlineErr != nil {
		return nil, fmt.Errorf("OpenRouter completion failed: %w", inlineErr)
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in OpenRouter response")
	}
	for _, choice := range resp.Choices {
		if choiceErr := p.choiceError(choice); choiceErr != nil {
			return nil, fmt.Errorf("OpenRouter completion failed: %w", choiceErr)
		}
	}
	choice := resp.Choices[0]
	if p.responseEchoesKey(choice.Message.Content, resp.Model, choice.FinishReason) {
		return nil, fmt.Errorf("OpenRouter completion failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}

	return &service.CompletionResponse{
		Content:      choice.Message.Content,
		Model:        resp.Model,
		TokensUsed:   resp.Usage.TotalTokens,
		PromptTokens: resp.Usage.PromptTokens,
		CompTokens:   resp.Usage.CompletionTokens,
		FinishReason: choice.FinishReason,
		LatencyMs:    time.Since(startTime).Milliseconds(),
	}, nil
}

// currentAttachments returns the attachments of the current (last) message;
// only that message is mapped (history attachments are out of scope, as in the
// custom path).
func currentAttachments(req *service.CompletionRequest) []service.MediaAttachment {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].Attachments
}

// chatRequest maps the service request onto the Chat Completions wire. System
// prompt and history keep the original string content byte-identical; only the
// current (last) message maps its attachments through
// mediamap.PrepareChatMessage with the endpoint egress policy (SupportsAll:
// every kind is sent, no unsupported_media). With no attachment actually sent
// the content stays a string (original text plus any degradation notes); with
// sent parts it becomes the []mediamap.ChatPart array (text/notes part first,
// then media in attachment order).
func (p *Provider) chatRequest(ctx context.Context, req *service.CompletionRequest) (*openai.ChatCompletionRequest, error) {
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

	messages := make([]openai.ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		messages = append(messages, openai.ChatMessage{
			Role:    "system",
			Content: req.SystemPrompt,
		})
	}
	for _, msg := range req.Messages {
		messages = append(messages, openai.ChatMessage{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	if atts := currentAttachments(req); len(atts) > 0 {
		prepared, err := mediamap.PrepareChatMessage(ctx, req, atts, mediamap.NewBudget(),
			egress.Policy{AllowLocal: p.allowLocal}, mediamap.SupportsAll)
		if err != nil {
			return nil, err
		}
		idx := len(messages) - 1
		text := req.Messages[len(req.Messages)-1].Content
		if len(prepared.Sent) == 0 {
			messages[idx].Content = mediamap.CombineTextNotes(text, prepared.Notes)
		} else {
			messages[idx].Content = mediamap.ChatContentParts(text, prepared.Notes, prepared.Parts)
		}
	}

	return &openai.ChatCompletionRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}, nil
}
```

Manter intactos `NewProvider` (demais campos), `ListModels`, `DefaultModel`, `IsAvailable`, `inlineError`, `choiceError`, `responseEchoesKey`, `Embed`, `ClassifyIntent`, `AnalyzeSentiment` e as asserções de interface.

- [ ] **Step 4: Rodar a suíte do pacote**

Run: `go test ./internal/adapters/ai/openrouter/... -count=1`
Expected: PASS (suíte existente + Task 3 + Task 4).

## Phase 6: Testes de retry, classificação estruturada, logs e hostis

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` task is approved and committed and its file is free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: `provider_retry_test.go` — matriz de retry/códigos estruturados, log, admissão no retry e hostis

**Depends on:** [5]

**Files:**
- Create: `internal/adapters/ai/openrouter/provider_retry_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openrouter -run '^TestOpenRouterMultimodal(Retry|AdmissionHeld|Hostile)' -count=1` — expected FAIL comportamental nos testes dependentes de retry (`f.postCount()` fica em 1 em vez de 2; `TestOpenRouterMultimodalAdmissionHeldThroughRetry` não vê o retry iniciar; a matriz negativa e o cancelamento já passam contra a Task 5). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers da Task 4 (`newORMultimodalFixture`, `orCaptureWarnLogs`, `withAdmission`, `orRequestWithAttachments`, `orImageAttachment`, `orDecodeMessages`, `orContentString`, `orContentParts`, `orTestPNG`, `orChatOK`), `ProviderConfig.AllowLocalEndpoints` e `Complete` da Task 5, `UpstreamError.Code`/`HTTPStatus()` da Task 2, `mediamap.RetryEligible`/`LogRetryTextOnly`/`StatusError`/`NewAdmission`/`DefaultAdmission`.
- Produces: matriz executável de retry e classificação estruturada (4xx real e embutido em 200/0, 5xx, código ausente, desconhecido, string sem classe, `finish_reason=error` sem código; com e sem anexos), negativos de status HTTP 201/302 com código embutido (status real governa, sem retry) e de status inferido de texto pelo `Wrap` (diagnóstico legado preservado, sem retry), notas preservadas sem novo GET, admissão retida até o fim do retry, log `ai_multimodal_retry_text_only` só com campos fechados, cancelamento sem retry e respostas hostis sem corpo upstream.

- [ ] **Step 1: Escrever o arquivo de testes**

```go
package openrouter

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

const orRetryCanonicalMessageID = "3f2504e0-4f89-11d3-9a0c-0305e82c3828"

func TestOpenRouterMultimodalRetryReal4xxTextOnlyOnce(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"model does not accept image sk-or-test"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "um retry texto-only")
	assert.Equal(t, 1, f.getCount(), "GET não se repete no retry")

	bodies := f.postBodies()
	require.Len(t, bodies, 2)
	first := orDecodeMessages(t, bodies[0])
	require.Len(t, first, 1)
	firstParts := orContentParts(t, first[0].Content)
	require.Len(t, firstParts, 2)
	assert.Equal(t, "text", firstParts[0]["type"])
	assert.Equal(t, "olha", firstParts[0]["text"])
	assert.Equal(t, "image_url", firstParts[1]["type"])

	second := orDecodeMessages(t, bodies[1])
	require.Len(t, second, 1)
	assert.Equal(t, "olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]",
		orContentString(t, second[0].Content))
	assert.NotContains(t, bodies[1], "data:")
	assert.NotContains(t, bodies[1], base64.StdEncoding.EncodeToString(orTestPNG))

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"status":400`)
	assert.Contains(t, logged, `"attachment_count":1`)
	assert.Contains(t, logged, `"message_id":"`+orRetryCanonicalMessageID+`"`)
	for _, forbidden := range []string{
		"sk-or-test", "data:", base64.StdEncoding.EncodeToString(orTestPNG),
		"foto.png", f.mediaSrv.URL, "model does not accept image",
	} {
		assert.NotContains(t, logged, forbidden)
	}
}

func TestOpenRouterMultimodalRetrySecondFailurePropagates(t *testing.T) {
	mediaB64 := base64.StdEncoding.EncodeToString(orTestPNG)
	hostile := `{"error":{"code":400,"message":"still rejected ` + mediaB64 + ` sk-or-test https://cdn.example/foto.png?sig=SIG"}}`
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(hostile))
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.Error(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "exatamente um retry; a segunda falha propaga")
	assert.Equal(t, 1, f.getCount())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus(), "status final continua tipado")
	var ue *upstreamerr.UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, float64(400), ue.Code, "código original preservado")
	assert.Contains(t, err.Error(), "API error (400)")
	for _, forbidden := range []string{mediaB64, "still rejected", "sk-or-test", "cdn.example", "SIG", "foto.png"} {
		assert.NotContains(t, err.Error(), forbidden)
		assert.NotContains(t, ue.SanitizedUpstreamDiagnostic(), forbidden)
	}
	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
}

func TestOpenRouterMultimodalRetryMatrixWithoutRetry(t *testing.T) {
	t.Run("4xx_sem_anexos", func(t *testing.T) {
		f := newORMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"bad request sk-or-test"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("oi"))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Zero(t, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(400), ue.Code)
		assert.Equal(t, http.StatusBadRequest, ue.HTTPStatus())
		assert.NotContains(t, err.Error(), "bad request")
	})

	t.Run("5xx_com_anexos", func(t *testing.T) {
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":503,"message":"upstream exploded"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(503), ue.Code)
		assert.Equal(t, http.StatusServiceUnavailable, ue.HTTPStatus())
		assert.NotContains(t, err.Error(), "upstream exploded")
	})

	t.Run("4xx_com_anexos_todos_degradados", func(t *testing.T) {
		f := newORMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"bad request"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"}
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", invalid))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount(), "sem anexo efetivamente enviado não há retry")
		assert.Zero(t, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		messages := orDecodeMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		assert.Equal(t, "olha\n[Anexo image \"invalido.png\" não enviado ao modelo: URL inválida.]",
			orContentString(t, messages[0].Content))
	})

	t.Run("status_201_com_codigo_embutido_nao_faz_retry", func(t *testing.T) {
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"embedded code in 201"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount(), "status real 201 não classifica o código embutido")
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(402), ue.Code, "código original preservado estruturado")
		assert.Equal(t, http.StatusCreated, ue.HTTPStatus(), "status real governa")
		assert.NotContains(t, err.Error(), "embedded code in 201")
	})

	t.Run("status_302_com_codigo_embutido_nao_faz_retry", func(t *testing.T) {
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"embedded code in 302"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount(), "302 sem Location com código embutido não faz retry")
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(402), ue.Code)
		assert.Equal(t, http.StatusFound, ue.HTTPStatus(), "status real governa")
		assert.NotContains(t, err.Error(), "embedded code in 302")
	})

	t.Run("status_inferido_de_texto_pelo_wrap_nao_habilita_retry", func(t *testing.T) {
		wrapped := fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(errors.New("API error (401): HOSTILE_FREE_TEXT")))
		var statusErr mediamap.StatusError
		require.ErrorAs(t, wrapped, &statusErr)
		assert.Zero(t, statusErr.HTTPStatus(), "status de texto legado não classifica retry")
		assert.False(t, mediamap.RetryEligible(wrapped, 1), "status inferido de texto livre não habilita retry")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, wrapped, &ue)
		assert.Equal(t, http.StatusUnauthorized, ue.StatusCode, "diagnóstico legado preservado")
		assert.Contains(t, wrapped.Error(), "API error (401)")
		assert.NotContains(t, wrapped.Error(), "HOSTILE_FREE_TEXT")
	})
}

func TestOpenRouterMultimodalRetryCanceledContextPropagates(t *testing.T) {
	received := make(chan struct{}, 1)
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(_ http.ResponseWriter, r *http.Request, _ int, _ string) {
		select {
		case received <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		done <- err
	}()
	select {
	case <-received:
	case <-time.After(2 * time.Second):
		t.Fatal("POST multimodal não chegou ao servidor")
	}
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("Complete não retornou após cancelamento")
	}
	assert.Equal(t, 1, f.postCount())
	assert.Equal(t, 1, f.getCount())
	assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
}

func TestOpenRouterMultimodalRetryPreservesNotesAndNoRedownload(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"model rejected media"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "quebrado.png", URL: "ftp://example.invalid/quebrado.png"}
	tooLarge := orImageAttachment(f.mediaURL("/foto.png"), "grande.png")
	tooLarge.SizeBytes = media.MaxMediaBytes + 1
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png"), invalid, tooLarge))
	require.NoError(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount())
	assert.Equal(t, 1, f.getCount(), "somente a imagem enviada foi baixada, uma vez")
	assert.Equal(t, 1, f.getCountFor("/foto.png"))

	bodies := f.postBodies()
	first := orDecodeMessages(t, bodies[0])
	require.Len(t, first, 1)
	firstParts := orContentParts(t, first[0].Content)
	require.Len(t, firstParts, 2, "texto com as duas notas + imagem")
	wantFirstText := "olha\n" +
		`[Anexo image "quebrado.png" não enviado ao modelo: URL inválida.]` + "\n" +
		`[Anexo image "grande.png" não enviado ao modelo: tamanho acima do limite.]`
	assert.Equal(t, wantFirstText, firstParts[0]["text"])
	assert.Equal(t, "image_url", firstParts[1]["type"])

	second := orDecodeMessages(t, bodies[1])
	require.Len(t, second, 1)
	wantRetry := wantFirstText + "\n" +
		`[Anexo image "foto.png" retirado nesta tentativa somente texto.]`
	assert.Equal(t, wantRetry, orContentString(t, second[0].Content))
	assert.NotContains(t, bodies[1], "data:")
	assert.NotContains(t, bodies[1], base64.StdEncoding.EncodeToString(orTestPNG))

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"status":400`, "o status real da resposta vence o código embutido")
	assert.Contains(t, logged, `"attachment_count":1`)
}

func TestOpenRouterMultimodalRetryLogOnlyCanonicalMessageID(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"rejected"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	req := orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png"))
	req.MessageID = "https://cdn.example/a.png?sig=HOSTILE_MSG_ID"
	req.ConversationID = "Bearer HOSTILE_CONV_TOKEN"
	_, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	logged := logs()

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	for _, forbidden := range []string{"message_id", "HOSTILE_MSG_ID", "HOSTILE_CONV_TOKEN", "conversation_id", "cdn.example"} {
		assert.NotContains(t, logged, forbidden)
	}
}

type orInBandCase struct {
	name          string
	body          string
	withMedia     bool
	wantPosts     int
	wantErr       bool
	wantCode      any
	wantHTTP      int
	wantLog       bool
	wantLogStatus int
}

func TestOpenRouterMultimodalRetryInBandTopLevel(t *testing.T) {
	cases := []orInBandCase{
		{name: "4xx_reconhecido_com_anexos", body: `{"error":{"code":402,"message":"credits exhausted sk-or-test"}}`, withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 402},
		{name: "4xx_reconhecido_sem_anexos", body: `{"error":{"code":402,"message":"credits exhausted sk-or-test"}}`, wantPosts: 1, wantErr: true, wantCode: float64(402), wantHTTP: 402},
		{name: "4xx_429_com_anexos", body: `{"error":{"code":429,"message":"rate limited"}}`, withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 429},
		{name: "5xx_com_anexos", body: `{"error":{"code":502,"message":"upstream failed"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "5xx_sem_anexos", body: `{"error":{"code":502,"message":"upstream failed"}}`, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "codigo_ausente_com_anexos", body: `{"error":{"message":"no code"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 200},
		{name: "codigo_ausente_sem_anexos", body: `{"error":{"message":"no code"}}`, wantPosts: 1, wantErr: true, wantHTTP: 200},
		{name: "codigo_desconhecido_com_anexos", body: `{"error":{"code":999,"message":"unknown"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 200},
		{name: "codigo_desconhecido_sem_anexos", body: `{"error":{"code":999,"message":"unknown"}}`, wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 200},
		{name: "codigo_string_desconhecido_com_anexos", body: `{"error":{"code":"weird_code","message":"unknown"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: "weird_code", wantHTTP: 200},
		{name: "codigo_string_conhecido_sem_classe", body: `{"error":{"code":"invalid_key","message":"bad key sk-or-test"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: "invalid_key", wantHTTP: 200},
		{name: "erro_string_sem_codigo", body: `{"error":"plain free text sk-or-test"}`, withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply := tc.body
			f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
				w.Header().Set("Content-Type", "application/json")
				if attempt == 1 {
					_, _ = w.Write([]byte(reply))
					return
				}
				_, _ = w.Write(orChatOK)
			})
			logs := orCaptureWarnLogs(t)
			p := f.provider(true)
			var atts []service.MediaAttachment
			if tc.withMedia {
				atts = []service.MediaAttachment{orImageAttachment(f.mediaURL("/foto.png"), "foto.png")}
			}
			resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha", atts...))
			logged := logs()

			assert.Equal(t, tc.wantPosts, f.postCount())
			if tc.withMedia {
				assert.Equal(t, 1, f.getCount(), "um único GET, sem re-download no retry")
			} else {
				assert.Zero(t, f.getCount())
			}
			if tc.wantLog {
				assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
				assert.Contains(t, logged, fmt.Sprintf(`"status":%d`, tc.wantLogStatus))
				assert.Contains(t, logged, `"attachment_count":1`)
				for _, forbidden := range []string{"sk-or-test", "credits exhausted", "rate limited"} {
					assert.NotContains(t, logged, forbidden)
				}
				bodies := f.postBodies()
				require.Len(t, bodies, 2)
				assert.NotContains(t, bodies[1], "data:")
				second := orDecodeMessages(t, bodies[1])
				require.Len(t, second, 1)
				assert.Equal(t, "olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]",
					orContentString(t, second[0].Content))
			} else {
				assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
			}
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, resp)
				var ue *upstreamerr.UpstreamError
				require.ErrorAs(t, err, &ue)
				if tc.wantCode == nil {
					assert.Nil(t, ue.Code, "código ausente não ganha código inventado")
				} else {
					assert.Equal(t, tc.wantCode, ue.Code, "código original preservado estruturado")
				}
				assert.Equal(t, tc.wantHTTP, ue.HTTPStatus(), "classe 4xx/5xx só do código estruturado")
				for _, forbidden := range []string{
					"credits exhausted", "upstream failed", "plain free text", "no code",
					"unknown", "bad key", "sk-or-test", "weird_code",
				} {
					assert.NotContains(t, err.Error(), forbidden)
				}
			} else {
				require.NoError(t, err)
				require.NotNil(t, resp)
				assert.Equal(t, "ok", resp.Content)
			}
		})
	}
}

func orChoiceErrorBody(finishReason, errJSON string) string {
	errField := ""
	if errJSON != "" {
		errField = `,"error":` + errJSON
	}
	return `{"id":"gen-test","object":"chat.completion","model":"openai/gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"partial"},"finish_reason":"` + finishReason + `"` + errField + `}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
}

func TestOpenRouterMultimodalRetryInBandChoice(t *testing.T) {
	cases := []orInBandCase{
		{name: "choice_4xx_com_anexos", body: orChoiceErrorBody("stop", `{"code":402,"message":"credits sk-or-test"}`), withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 402},
		{name: "choice_4xx_sem_anexos", body: orChoiceErrorBody("stop", `{"code":402,"message":"credits sk-or-test"}`), wantPosts: 1, wantErr: true, wantCode: float64(402), wantHTTP: 402},
		{name: "choice_5xx_com_anexos", body: orChoiceErrorBody("stop", `{"code":502,"message":"upstream failed"}`), withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "choice_5xx_sem_anexos", body: orChoiceErrorBody("stop", `{"code":502,"message":"upstream failed"}`), wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "choice_codigo_ausente_com_anexos", body: orChoiceErrorBody("stop", `{"message":"no code"}`), withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "choice_codigo_ausente_sem_anexos", body: orChoiceErrorBody("stop", `{"message":"no code"}`), wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "choice_codigo_desconhecido", body: orChoiceErrorBody("stop", `{"code":999,"message":"unknown"}`), withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 0},
		{name: "choice_codigo_desconhecido_sem_anexos", body: orChoiceErrorBody("stop", `{"code":999,"message":"unknown"}`), wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 0},
		{name: "choice_erro_string_sem_codigo", body: orChoiceErrorBody("stop", `"plain free text sk-or-test"`), withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "finish_reason_error_sem_codigo_com_anexos", body: orChoiceErrorBody("error", ""), withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "finish_reason_error_sem_codigo_sem_anexos", body: orChoiceErrorBody("error", ""), wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "finish_reason_error_4xx_com_anexos", body: orChoiceErrorBody("error", `{"code":402,"message":"credits"}`), withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 402},
		{name: "finish_reason_error_4xx_sem_anexos", body: orChoiceErrorBody("error", `{"code":402,"message":"credits"}`), wantPosts: 1, wantErr: true, wantCode: float64(402), wantHTTP: 402},
		{name: "finish_reason_error_5xx_com_anexos", body: orChoiceErrorBody("error", `{"code":502,"message":"upstream failed"}`), withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply := tc.body
			f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
				w.Header().Set("Content-Type", "application/json")
				if attempt == 1 {
					_, _ = w.Write([]byte(reply))
					return
				}
				_, _ = w.Write(orChatOK)
			})
			logs := orCaptureWarnLogs(t)
			p := f.provider(true)
			var atts []service.MediaAttachment
			if tc.withMedia {
				atts = []service.MediaAttachment{orImageAttachment(f.mediaURL("/foto.png"), "foto.png")}
			}
			resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha", atts...))
			logged := logs()

			assert.Equal(t, tc.wantPosts, f.postCount())
			if tc.withMedia {
				assert.Equal(t, 1, f.getCount(), "um único GET, sem re-download no retry")
			} else {
				assert.Zero(t, f.getCount())
			}
			if tc.wantLog {
				assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
				assert.Contains(t, logged, fmt.Sprintf(`"status":%d`, tc.wantLogStatus))
				assert.Contains(t, logged, `"attachment_count":1`)
				for _, forbidden := range []string{"sk-or-test", "credits"} {
					assert.NotContains(t, logged, forbidden)
				}
			} else {
				assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
			}
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, resp)
				var ue *upstreamerr.UpstreamError
				require.ErrorAs(t, err, &ue)
				if tc.wantCode == nil {
					assert.Nil(t, ue.Code, "código ausente não ganha código inventado")
				} else {
					assert.Equal(t, tc.wantCode, ue.Code)
				}
				assert.Equal(t, tc.wantHTTP, ue.HTTPStatus())
				for _, forbidden := range []string{
					"credits sk-or-test", "upstream failed", "plain free text", "no code",
					"unknown", "sk-or-test",
				} {
					assert.NotContains(t, err.Error(), forbidden)
				}
			} else {
				require.NoError(t, err)
				require.NotNil(t, resp)
				assert.Equal(t, "ok", resp.Content)
			}
		})
	}
}

func TestOpenRouterMultimodalAdmissionHeldThroughRetry(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblockRetry := func() { releaseOnce.Do(func() { close(releaseRetry) }) }
	t.Cleanup(unblockRetry)
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"retry please"}}`))
			return
		}
		startOnce.Do(func() { close(retryStarted) })
		<-releaseRetry
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	p := f.provider(true)
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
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
	assert.ErrorIs(t, err, context.DeadlineExceeded, "permissão permanece retida durante o retry")
	assert.Nil(t, extraRelease)
	unblockRetry()
	require.NoError(t, <-done)
	afterRelease, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err, "permissão liberada ao fim do retry")
	afterRelease()
}

func TestOpenRouterMultimodalHostileResponsesOmitUpstreamBody(t *testing.T) {
	mediaB64 := base64.StdEncoding.EncodeToString(orTestPNG)
	cases := []struct {
		name     string
		status   int
		retries  bool
		wantCode any
		body     func(mediaURL string) string
	}{
		{
			name:    "http_4xx_corpo_nao_envelope",
			status:  http.StatusBadRequest,
			retries: true,
			body: func(mediaURL string) string {
				return `{"detail":"media echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}`
			},
		},
		{
			name:     "http_4xx_envelope",
			status:   http.StatusBadRequest,
			retries:  true,
			wantCode: float64(400),
			body: func(mediaURL string) string {
				return `{"error":{"code":400,"message":"echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}}`
			},
		},
		{
			name:     "http_200_inline_5xx_sem_retry",
			status:   http.StatusOK,
			wantCode: float64(502),
			body: func(mediaURL string) string {
				return `{"error":{"code":502,"message":"echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}}`
			},
		},
		{
			name:     "http_200_inline_4xx_retry_falho",
			status:   http.StatusOK,
			retries:  true,
			wantCode: float64(402),
			body: func(mediaURL string) string {
				return `{"error":{"code":402,"message":"echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}}`
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hostile string
			f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
				w.Header().Set("Content-Type", "application/json")
				if tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
				}
				_, _ = w.Write([]byte(hostile))
			})
			mediaURL := f.mediaURL("/foto.png")
			hostile = tc.body(mediaURL)
			p := f.provider(true)
			_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(mediaURL, "foto.png")))
			require.Error(t, err)

			wantPosts := 1
			if tc.retries {
				wantPosts = 2
			}
			assert.Equal(t, wantPosts, f.postCount())
			assert.Equal(t, 1, f.getCount())
			var ue *upstreamerr.UpstreamError
			require.ErrorAs(t, err, &ue)
			if tc.wantCode == nil {
				assert.Nil(t, ue.Code)
			} else {
				assert.Equal(t, tc.wantCode, ue.Code)
			}
			diag := ue.SanitizedUpstreamDiagnostic()
			require.NotEmpty(t, diag)
			for _, forbidden := range []string{
				mediaB64, mediaURL, "sk-or-test", "HOSTILE_FREE_TEXT", "127.0.0.1", "data:",
			} {
				assert.NotContains(t, err.Error(), forbidden)
				assert.NotContains(t, diag, forbidden)
				assert.NotContains(t, ue.Body, forbidden)
			}
		})
	}
}
```

- [ ] **Step 2: Rodar o foco e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/openrouter -run '^TestOpenRouterMultimodal(Retry|AdmissionHeld|Hostile)' -count=1`
Expected: FAIL comportamental nos cenários de retry (`postCount` = 1 em vez de 2; `TestOpenRouterMultimodalAdmissionHeldThroughRetry` falha em "retry texto-only não iniciou"); a matriz negativa (`TestOpenRouterMultimodalRetryMatrixWithoutRetry`) e o cancelamento passam contra a Task 5.

## Phase 7: Retry texto-only único e classificação estruturada no `provider.go`

> **Execution:** non-blocking — level 7 of the dependency graph. Each task here starts as soon as its `Depends on:` task is approved and committed and its file is free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 7: `provider.go` — retry texto-only único em 4xx (real ou embutido reconhecido)

**Depends on:** [6]

**Files:**
- Modify: `internal/adapters/ai/openrouter/provider.go` — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/... -count=1` — expected PASS (fecha o vermelho da Task 6; toda a suíte verde).
- `golangci-lint run ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/...` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `chatRequest`, `currentAttachments` e `Complete` da Task 5, testes da Task 6, `mediamap.RetryEligible`, `mediamap.StatusError`, `mediamap.LogRetryTextOnly`, `UpstreamError.HTTPStatus()` da Task 2 (já restrito a status real ≠ 200/0 ou código embutido em 200/0 e sem classificar `statusFromText`). `completeChat` continua aplicando `upstreamerr.Wrap` ao erro do client apenas para sanitizar o diagnóstico: status eventualmente inferido de texto legado tem `StatusCode` para a mensagem mas `HTTPStatus() == 0`, então não habilita retry.
- Produces: `chatRequestsResult{first, retry, sent}`, `(*Provider).chatRequests(ctx, req) (chatRequestsResult, error)`, `(*Provider).completeChat(ctx, chatReq) (*openai.ChatCompletionResponse, error)`, `Complete` com retry único (log `ai_multimodal_retry_text_only` e gate `ctx.Err() != nil`), `inlineError`/`choiceError` documentando a classificação estruturada de `Code` (sem mudar o corpo).

- [ ] **Step 1: Adicionar o import `errors`**

No bloco de imports de `provider.go`, acrescentar `"errors"` no grupo stdlib (ordem alfabética: após `"encoding/json"`).

- [ ] **Step 2: Substituir `Complete` e `chatRequest` pelo fluxo com retry**

Substituir `Complete` e `chatRequest` (Task 5) por:

```go
// Complete generates a completion from messages. The current (last) message
// attachments are sent inline through mediamap; when the message carries
// attachments, admission is acquired before the first GET and held (defer
// release) through the single text-only retry.
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	if len(currentAttachments(req)) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}

	requests, err := p.chatRequests(ctx, req)
	if err != nil {
		return nil, err
	}

	resp, err := p.completeChat(ctx, requests.first)
	if err != nil {
		var statusErr mediamap.StatusError
		if ctx.Err() != nil || requests.retry == nil || !mediamap.RetryEligible(err, requests.sent) || !errors.As(err, &statusErr) {
			return nil, err
		}
		mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), requests.sent)
		resp, err = p.completeChat(ctx, requests.retry)
		if err != nil {
			return nil, err
		}
	}

	choice := resp.Choices[0]
	return &service.CompletionResponse{
		Content:      choice.Message.Content,
		Model:        resp.Model,
		TokensUsed:   resp.Usage.TotalTokens,
		PromptTokens: resp.Usage.PromptTokens,
		CompTokens:   resp.Usage.CompletionTokens,
		FinishReason: choice.FinishReason,
		LatencyMs:    time.Since(startTime).Milliseconds(),
	}, nil
}

// chatRequestsResult holds the first Chat Completions request and, when at
// least one attachment was actually sent, the text-only retry request and the
// sent attachment count.
type chatRequestsResult struct {
	first *openai.ChatCompletionRequest
	retry *openai.ChatCompletionRequest
	sent  int
}

// chatRequests maps the service request onto the Chat Completions wire. System
// prompt and history keep the original string content byte-identical; only the
// current (last) message maps its attachments through
// mediamap.PrepareChatMessage with the endpoint egress policy (SupportsAll:
// every kind is sent, no unsupported_media). With no attachment actually sent
// the content stays a string (original text plus any degradation notes); with
// sent parts it becomes the []mediamap.ChatPart array (text/notes part first,
// then media in attachment order). When at least one attachment was sent it
// also builds the text-only retry request from the same prepared result (no
// new download): the current message becomes a string with the original text,
// the degradation notes and RetryAttachmentNote per sent attachment.
func (p *Provider) chatRequests(ctx context.Context, req *service.CompletionRequest) (chatRequestsResult, error) {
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

	messages := make([]openai.ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		messages = append(messages, openai.ChatMessage{
			Role:    "system",
			Content: req.SystemPrompt,
		})
	}
	for _, msg := range req.Messages {
		messages = append(messages, openai.ChatMessage{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	var (
		retryMessages []openai.ChatMessage
		sent          int
	)
	if atts := currentAttachments(req); len(atts) > 0 {
		prepared, err := mediamap.PrepareChatMessage(ctx, req, atts, mediamap.NewBudget(),
			egress.Policy{AllowLocal: p.allowLocal}, mediamap.SupportsAll)
		if err != nil {
			return chatRequestsResult{}, err
		}
		sent = len(prepared.Sent)
		idx := len(messages) - 1
		text := req.Messages[len(req.Messages)-1].Content
		if sent == 0 {
			messages[idx].Content = mediamap.CombineTextNotes(text, prepared.Notes)
		} else {
			messages[idx].Content = mediamap.ChatContentParts(text, prepared.Notes, prepared.Parts)
			notes := make([]string, 0, len(prepared.Notes)+sent)
			notes = append(notes, prepared.Notes...)
			for _, att := range prepared.Sent {
				notes = append(notes, mediamap.RetryAttachmentNote(att))
			}
			retryMessages = make([]openai.ChatMessage, len(messages))
			copy(retryMessages, messages)
			retryMessages[idx].Content = mediamap.CombineTextNotes(text, notes)
		}
	}

	first := &openai.ChatCompletionRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}
	if retryMessages == nil {
		return chatRequestsResult{first: first, sent: sent}, nil
	}
	retry := *first
	retry.Messages = retryMessages
	return chatRequestsResult{first: first, retry: &retry, sent: sent}, nil
}

// completeChat performs one POST and validates the response: client errors are
// sanitized through upstreamerr.Wrap (a status inferred from legacy text is
// diagnostic-only and never enables retry), in-band top-level and choice
// errors become typed local diagnostics, empty choices and echoed API keys
// are rejected. The errors keep the historical "OpenRouter completion failed: "
// prefix (except "no choices in OpenRouter response") and expose the structured
// status/code used by the retry policy.
func (p *Provider) completeChat(ctx context.Context, chatReq *openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
	resp, err := p.client.CreateChatCompletion(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(err))
	}
	if inlineErr := p.inlineError(resp); inlineErr != nil {
		return nil, fmt.Errorf("OpenRouter completion failed: %w", inlineErr)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in OpenRouter response")
	}
	for _, choice := range resp.Choices {
		if choiceErr := p.choiceError(choice); choiceErr != nil {
			return nil, fmt.Errorf("OpenRouter completion failed: %w", choiceErr)
		}
	}
	if p.responseEchoesKey(resp.Choices[0].Message.Content, resp.Model, resp.Choices[0].FinishReason) {
		return nil, fmt.Errorf("OpenRouter completion failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}
	return resp, nil
}
```

- [ ] **Step 3: Atualizar a documentação de `inlineError` e `choiceError` (corpo inalterado)**

Substituir as funções por (mesmas assinaturas e corpos; o `Envelope` da Task 2 preserva `Code` e `HTTPStatus` classifica só o campo estruturado):

```go
// inlineError returns a local diagnostic when a 200 response carries a
// top-level in-band error object; the free-text message is withheld. The
// provider's structured code (resp.Error.Code) is passed unchanged to the
// envelope conversion, which preserves it in UpstreamError.Code (never
// rendered); HTTPStatus classifies only that structured field, so the retry
// tells a recognized 4xx from a 5xx without interpreting any text.
func (p *Provider) inlineError(resp *openai.ChatCompletionResponse) *upstreamerr.UpstreamError {
	if resp.Error == nil {
		return nil
	}
	return upstreamerr.Envelope(http.StatusOK, "", resp.Error.Code)
}

// choiceError returns a local diagnostic when a 200 response carries an
// in-band error inside a choice (OpenRouter reports some failures this way);
// the free-text message is withheld. As in inlineError, the original
// structured code is preserved for retry classification and free text is
// never read.
func (p *Provider) choiceError(choice openai.Choice) *upstreamerr.UpstreamError {
	if choice.FinishReason != "error" && choice.Error == nil {
		return nil
	}
	if choice.Error != nil {
		return upstreamerr.Envelope(0, "", choice.Error.Code)
	}
	return upstreamerr.New(0, "OpenRouter choice reported an error", p.apiKey)
}
```

Manter intactos `currentAttachments`, `responseEchoesKey`, `Embed`, `ClassifyIntent`, `AnalyzeSentiment` e as asserções de interface.

- [ ] **Step 4: Rodar a suíte completa e o lint**

Run: `go test ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/... -count=1`
Expected: PASS.

Run: `golangci-lint run ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/...`
Expected: PASS (sem achados).

---

## Gate final (critérios de aceite da spec)

Na branch da P2, após a Task 7 (controller):

1. `go test ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/... -count=1` → PASS (inclui os 124 testes pré-existentes dos dois pacotes, a regressão texto-only, a suíte multimodal, a matriz estruturada, admissão, logs, hostis e os testes novos do `upstreamerr`).
2. `golangci-lint run ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/...` → limpo nos arquivos da spec (`provider.go`, `provider_payload_regression_test.go`, `provider_multimodal_test.go`, `provider_retry_test.go`, `upstreamerr.go`, `upstreamerr_test.go`).
3. `go vet ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/...` e `go build ./...` → PASS (campos/métodos aditivos; `cmd/server/main.go` compila sem alteração).
4. `git diff --name-only <base>..HEAD` (base = commit do plano aprovado) contém somente os 6 arquivos da seção **Arquivos da P2** (mais o próprio plano no commit do plano); `provider_test.go`, `openai/**`, `mediamap/**`, `cmd/server/main.go` e use case não aparecem.
5. Conferir que `provider_test.go` (fixtures/diagnósticos existentes) não foi editado e a suíte completa do pacote passa sem edição dele.
6. Conferir a rastreabilidade das matrizes nos testes: `TestUpstreamError_StructuredCodeAndClassification`, `TestUpstreamError_HTTPStatusRealStatusWins`, `TestUpstreamError_StructuredCodeNotSerialized`, `TestOpenRouterProvider_TextOnlyPayloadByteIdentical`, `TestOpenRouterMultimodalPayloadByType`, `TestOpenRouterMultimodalMediaOnlyOmitsTextPart`, `TestOpenRouterMultimodalRealDebit`, `TestOpenRouterMultimodalDegradationReasons`, `TestOpenRouterMultimodalEgressDefaultRestrictive`, `TestOpenRouterMultimodalAdmission`, `TestOpenRouterMultimodalRetryReal4xxTextOnlyOnce`, `TestOpenRouterMultimodalRetrySecondFailurePropagates`, `TestOpenRouterMultimodalRetryMatrixWithoutRetry`, `TestOpenRouterMultimodalRetryCanceledContextPropagates`, `TestOpenRouterMultimodalRetryPreservesNotesAndNoRedownload`, `TestOpenRouterMultimodalRetryLogOnlyCanonicalMessageID`, `TestOpenRouterMultimodalRetryInBandTopLevel`, `TestOpenRouterMultimodalRetryInBandChoice`, `TestOpenRouterMultimodalAdmissionHeldThroughRetry`, `TestOpenRouterMultimodalHostileResponsesOmitUpstreamBody` — todos presentes e verdes.
7. Conferir o critério "Nenhum `UpstreamError` resultante sem código original quando o provider o forneceu": `Envelope` preenche `Code` (usado por `inlineError`, `choiceError`, `ReadHTTPError`), e os testes de matriz afirmam `ue.Code` igual ao código original (4xx, 5xx, ausente, desconhecido, string) em top-level, choice e envelope HTTP; os testes do `upstreamerr` cobrem `Envelope`, `New`, `Wrap`, `Transport` e `ReadHTTPError`. Conferir também: (a) `Wrap` preserva o diagnóstico legado (`StatusCode`/`Error()`) sem habilitar retry (`statusFromText` → `HTTPStatus() == 0`), com teste negativo em `upstreamerr` e em `TestOpenRouterMultimodalRetryMatrixWithoutRetry`; (b) status HTTP real fora de 200/0 (201/302, 4xx, 5xx) governa e não classifica código embutido — testes negativos em `TestUpstreamError_HTTPStatusRealStatusWins` (`RetryEligible` falso para 201/204/302/304) e em `TestOpenRouterMultimodalRetryMatrixWithoutRetry` (`status_201_*`, `status_302_*` sem retry); (c) `Code` tem `json:"-"` e o JSON serializado de `UpstreamError` não contém código hostil (URL/credencial/mídia), mantendo `e.Code` acessível internamente (`TestUpstreamError_StructuredCodeNotSerialized`).
8. Conferir que não há `ai_attachment_degraded` com `unsupported_media` nem log de retry/degradacao com URL, credencial, bytes, filename ou `message_id` não canônico (asserções das Tasks 4 e 6, com `SupportsAll` na implementação).

## Riscos e pontos de atenção

- **`upstreamerr` é propriedade da P2 nesta onda:** a extensão é aditiva (`Code any` com `json:"-"`, `statusFromText` não exportado + `HTTPStatus() int`); nenhum diagnóstico de erro existente muda (testes de rótulos sanitizados pinam `Body`/`Error()` e os de `Wrap` pinam `StatusCode`/`Error()`). O plano da P5 usa um `statusError` local em `opencode/client.go` e declara que ele continua válido se a P2 mudar `upstreamerr`; um `*UpstreamError` agora também satisfaz `mediamap.StatusError`, sem conflito com o wrapper local (que continua sendo o primeiro `StatusError` do `errors.As`).
- **Código string `"invalid_key"`:** é rótulo documentado (`knownEnvelopeStringCodes`), mas não tem classe numérica 4xx/5xx; a classificação é fail-closed (não faz retry). Somente códigos numéricos documentados (`knownEnvelopeNumericCodes`) que classificam como 4xx disparam retry. Nenhum parsing de string/free text é usado na classificação (decisão de design 3; coberta na matriz top-level).
- **Status real governa; embutido só em 200/0:** `HTTPStatus()` devolve `0` quando `statusFromText`; devolve o `StatusCode` real para qualquer status ≠ 200 e ≠ 0 (4xx, 5xx, 201, 302, 204, 304…); só classifica `Code` embutido para status 200 (erro in-band em HTTP 200) ou 0 (choice sem status). Assim 400 real com `code: 503` continua retry, 503 real com `code: 400` não repete e 201/302 com `code: 402` não repete. `StatusCode` 200/0 permanece no diagnóstico (`API error (200): ...`), preservando os testes existentes do OpenRouter; `openai.Client.CreateChatCompletion` encaminha todo status ≠ 200 a `ReadHTTPError` (`internal/adapters/ai/openai/client.go:289–295`).
- **Não interpretar texto livre:** a classificação é um type switch em `float64`/`int` sobre `Code`; `Body` nunca é lido. `envelopeLabel` continua sendo o único ponto que decide o rótulo publicado (conjunto fechado). O único parsing de texto legado é o do prefixo `API error (<status>)` dentro de `Wrap`, mantido só para o diagnóstico (`StatusCode`/`Error()`), com `statusFromText` impedindo que `HTTPStatus()`/`RetryEligible` o usem.
- **`Code` fora da serialização:** `Code any` tem `json:"-"`, então `json.Marshal` de `UpstreamError` nunca emite o código original (que pode conter URL, credencial ou mídia hostil); o campo continua legível por código Go interno (`e.Code`, usado pela classificação e pelos testes de matriz). `TestUpstreamError_StructuredCodeNotSerialized` cobre string e objeto hostis.
- **Egress:** `AllowLocalEndpoints` default `false` mantém o comportamento restritivo; os testes positivos usam `provider(true)` contra servidor loopback e existe o teste negativo `TestOpenRouterMultimodalEgressDefaultRestrictive` com `default false`. Sem a G (wiring em `cmd/server/main.go:2619–2626`), produção permanece restritiva.
- **Estado global em testes:** `withAdmission` troca `mediamap.DefaultAdmission` e `orCaptureWarnLogs` troca `os.Stderr`/logger global; os testes do pacote são sequenciais (não usar `t.Parallel()` neles) e ambos restauram no `t.Cleanup`/stop. O `TestNewProvider_CatalogFailureLogOmitsURLAndCause` existente usa o mesmo padrão de pipe; executados sequencialmente, não colidem.
- **`ChatMessage.Content any` zero-value:** `any(nil)` serializaria `"content":null`; todo produtor atribui string ou `[]mediamap.ChatPart` (string vazia incluída). A regressão texto-only e o teste de mídia isolada cobrem os extremos.
- **Memória e admissão no retry:** a preparação roda uma única vez (pico do F0, 512,2 MiB medido ≤ teto 640 MiB; `AdmissionLimit = 2`); o retry reutiliza apenas as notas (strings pequenas) e descarta as partes de mídia após a primeira serialização, mantendo a permissão até o fim do retry (`TestOpenRouterMultimodalAdmissionHeldThroughRetry`). A liberação é via `defer release()` no `Complete`, inclusive em erro/cancelamento.
- **Retry e `rateLimiter`:** cada tentativa passa por `openai.Client.CreateChatCompletion`, que aplica o rate limiter e o timeout do client; o retry não duplica lógica de transporte. Timeout e cancelamento propagam sem retry (`RetryEligible` rejeita `context.Canceled`/`DeadlineExceeded` e `Complete` ainda exige `ctx.Err() == nil`).
- **Somente a mensagem atual:** anexos de histórico não são mapeados (fora de escopo); `currentAttachments` concentra a convenção usada tanto para admissão quanto para o mapeamento.
- **Fixture de regressão antiga:** o teste `TestOpenRouterProvider_TextOnlyPayloadByteIdentical` antigo tinha um anexo e fixava o comportamento de ignorá-lo; a Task 3 o converte em regressão texto-only real (sem anexos) antes da implementação (Task 5), evitando que o teste antigo quebre a suíte da Task 5.
- **`provider.go` editado em duas tasks:** a Task 5 cria `chatRequest` e a Task 7 a substitui por `chatRequests`; a ordem é garantida pelo caminho de dependências `5 → 6 → 7` (Task 6 consome a implementação da Task 5 e entrega os testes que a Task 7 fecha; `provider.go` nunca é escrito por duas tasks simultaneamente).
