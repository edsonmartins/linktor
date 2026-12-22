# Custom Endpoint Error Detail Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Exibir na resposta 502 de `fetchCustomModels` o status HTTP e a mensagem sanitizada retornada pelo endpoint `custom` quando `GET {base_url}/models` responde status diferente de 200.

**Architecture:** A mudança fica contida em `internal/api/handlers/bot.go` e `internal/api/handlers/bot_custom_models_test.go`. O branch `resp.StatusCode != http.StatusOK` de `fetchCustomModels` chama `customEndpointErrorDetail`, que lê no máximo `upstreamerr.MaxErrorBodyBytes` bytes do corpo (se a leitura atingir o limite, tratada como possivelmente truncada, o detalhe é omitido), extrai a mensagem de campos JSON de forma independente (`error.message`, `error` string, `message`, `detail`; fallback cru trim), sanitiza com `upstreamerr.New(statusCode, detail, apiKey).Body` e falha fechado se `containsTokenVariant(sanitized, apiKey)` detectar o token efetivo no texto sanitizado ou em composições limitadas (BFS com dedupe e teto de 64 variantes) de decodificação percentual leniente (`lenientPercentDecode`, que preserva `%` inválido e decodifica cada `%XX` válido) e de escapes JSON (`decodeJSONEscapes`: `\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t` e `\uXXXX`/pares substitutos UTF-16 válidos, preservando substitutos altos/baixos inválidos ou isolados literalmente) — cobre `\uXXXX`, `%5CuXXXX`, múltiplas rodadas de URL, escapes inválidos misturados (`100% %5Cu...`), substitutos inválidos antes do token (`\uD800\u0073...`) e barras parcialmente escapadas (`sk-ab\/cd/ef`) no fallback válido ou inválido. A mensagem final é `custom endpoint returned HTTP <status>[: <detail>]`; qualquer corpo vazio, ilegível, que atinja `upstreamerr.MaxErrorBodyBytes` ou com token residual publica apenas o status. `probeCustomEndpoint` e os demais caminhos não mudam.

**Tech Stack:** Go 1.26, Gin, `net/http/httptest`, testify (`assert`/`require`).

## Global Constraints

- Em `fetchCustomModels`, quando `resp.StatusCode != http.StatusOK`, ler no máximo `upstreamerr.MaxErrorBodyBytes` (8 KiB) do corpo da resposta; se a leitura atingir ou exceder `upstreamerr.MaxErrorBodyBytes` (possivelmente truncado), omitir o detalhe e publicar apenas o status (sem fallback cru). Corpo completo abaixo do limite é processado normalmente.
- A mensagem pública do erro 502 começa com `custom endpoint returned HTTP <status>` (ex.: `custom endpoint returned HTTP 401`).
- Quando o corpo traz uma mensagem, acrescentar `: <mensagem>`: corpo JSON extrai `error.message`, `error` quando string, `message` ou `detail` (campos decodificados de forma independente; tipo incompatível em um campo não descarta os demais); corpo não-JSON ou JSON sem esses campos usa o corpo cru (trim).
- O texto extraído DEVE ser sanitizado com `upstreamerr.New(statusCode, detail, apiKey).Body`, que redige o token efetivo (formas crua, JSON-escaped e URL-encoded) e trunca em 512 runas; após sanitizar, verificar `containsTokenVariant(sanitized, apiKey)` e omitir o detalhe se o token efetivo for detectado (fail-closed, cobrindo `ContainsKey` mais composições limitadas de decodificação percentual leniente — preservando `%` inválido e decodificando `%XX` válidos — e de escapes JSON — `\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t`, `\uXXXX` e pares substitutos UTF-16 válidos, preservando literalmente substitutos inválidos/isolados —, inclusive URL→escape JSON como `%5Cu0073...`, `%` inválido misturado como `100% %5Cu0073...`, substituto inválido antes do token como `\uD800\u0073k-secret-token` e barras parcialmente escapadas como `sk-ab\/cd/ef`, no fallback válido ou inválido).
- Corpo vazio, em branco, ilegível ou que atinja/exceda `upstreamerr.MaxErrorBodyBytes` → apenas `custom endpoint returned HTTP <status>`.
- O status HTTP continua 502 com código `BAD_GATEWAY`; o token efetivo nunca pode aparecer na resposta, em nenhuma codificação.
- Respostas 200 (inclusive erros in-band do probe), falhas de transporte, demais mensagens e o caminho de probe ficam inalterados; `probeCustomEndpoint` NÃO deve mudar; `TestValidate_CustomProbeFailureIs502` deve permanecer verde.
- Fora de escopo: mudanças na UI admin, i18n, docs Swagger e mensagens de provedores não-custom.
- Cada task escreve exatamente um arquivo; o implementador não commita; apenas o controlador commita o arquivo da task.

---

## Phase 1: Contrato de testes

> **Execution:** non-blocking — level 1 of the dependency graph. 1 task, one subagent each, dispatched immediately.

### Task 1: Atualizar e adicionar testes do erro de status do endpoint custom

**Depends on:** []

**Files:**
- Modify: `internal/api/handlers/bot_custom_models_test.go` — imports (adicionar `upstreamerr`), substituir `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken` (linhas 94-123) e adicionar `TestBotHandler_CustomModels_ErrorDetail` e `TestBotHandler_CustomModels_ErrorDetailSurrogatePair` logo após ele.

**Verify:** `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -v` — expected to fail until Task 3 lands; the red test is this task's deliverable.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only `internal/api/handlers/bot_custom_models_test.go` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers existentes no pacote `handlers`: `setupCustomModelsTest(t *testing.T) (*BotHandler, *mockBotRepository)`, `newTestContext(method, path string, body any) (*httptest.ResponseRecorder, *gin.Context)` e o tipo `CustomModelsRequest`; constante `upstreamerr.MaxErrorBodyBytes` do pacote `internal/adapters/ai/upstreamerr`.
- Produces: testes `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken`, `TestBotHandler_CustomModels_ErrorDetail`, `TestBotHandler_CustomModels_ErrorDetailSurrogatePair` e `TestBotHandler_CustomModels_ErrorDetailPartiallyEscapedSlash` que fixam o contrato da R1/R2, incluindo token em URL-encoding alternativo, composição URL→Unicode (`%5Cu0073...`, simples e dupla), JSON com campo irmão incompatível, corpo acima e exatamente no limite de 8 KiB, escape Unicode em fallback JSON válido ou inválido/truncado, par substituto UTF-16 válido (`sk-😀x`; `sk-😀` tem 7 bytes e é rejeitado por `ValidateCustomAPIKeyInput`, mínimo 8 bytes, antes do upstream), substituto inválido antes do token (`\uD800\u0073...`) e barras parcialmente escapadas (`sk-ab\/cd/ef`).

- [ ] **Step 1: Adicionar o import de `upstreamerr` ao arquivo de teste**

Bloco de imports resultante:

```go
import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)
```

- [ ] **Step 2: Substituir o teste existente e adicionar o teste de tabela**

Substituir a função `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken` (linhas 94-123) pelo código abaixo (as quatro funções). Nota: `sk-😀` tem 7 bytes e é rejeitado por `ValidateCustomAPIKeyInput` (mínimo 8 bytes) antes de chegar ao upstream; o teste de par substituto usa `sk-😀x` (8 bytes), mantendo o par UTF-16 e o caminho `APIKey`.

```go
func TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + secret + `"}}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, "custom endpoint returned HTTP 401: bad key [redacted]", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
}

func TestBotHandler_CustomModels_ErrorDetail(t *testing.T) {
	const secret = "sk-secret-token"
	overLimitBody := `{"reason":"\u0073k-secret-token","padding":"` + strings.Repeat("x", upstreamerr.MaxErrorBodyBytes) + `"}`
	atLimitBody := `{"reason":"` + strings.Repeat("x", upstreamerr.MaxErrorBodyBytes-len(`{"reason":""}`)) + `"}`
	cases := []struct {
		name        string
		status      int
		body        string
		wantMessage string
		notContains []string
	}{
		{
			name:        "upstream invalid API key message",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"Invalid API key provided.","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}`,
			wantMessage: "custom endpoint returned HTTP 401: Invalid API key provided.",
		},
		{
			name:        "error string",
			status:      http.StatusBadRequest,
			body:        `{"error":"model not found"}`,
			wantMessage: "custom endpoint returned HTTP 400: model not found",
		},
		{
			name:        "top-level message",
			status:      http.StatusNotFound,
			body:        `{"message":"no such endpoint"}`,
			wantMessage: "custom endpoint returned HTTP 404: no such endpoint",
		},
		{
			name:        "top-level detail",
			status:      http.StatusForbidden,
			body:        `{"detail":"forbidden"}`,
			wantMessage: "custom endpoint returned HTTP 403: forbidden",
		},
		{
			name:        "incompatible sibling field does not discard error message",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"Unauthorized"},"detail":[]}`,
			wantMessage: "custom endpoint returned HTTP 401: Unauthorized",
		},
		{
			name:        "json without message fields uses raw body",
			status:      http.StatusServiceUnavailable,
			body:        `{"status":"down"}`,
			wantMessage: `custom endpoint returned HTTP 503: {"status":"down"}`,
		},
		{
			name:        "empty body shows only status",
			status:      http.StatusInternalServerError,
			body:        "",
			wantMessage: "custom endpoint returned HTTP 500",
		},
		{
			name:        "blank body shows only status",
			status:      http.StatusBadGateway,
			body:        " \n\t ",
			wantMessage: "custom endpoint returned HTTP 502",
		},
		{
			name:        "non-JSON body is redacted and truncated",
			status:      http.StatusInternalServerError,
			body:        "token " + secret + " " + strings.Repeat("x", 600),
			wantMessage: "custom endpoint returned HTTP 500: token [redacted] " + strings.Repeat("x", 495),
		},
		{
			name:        "URL-encoded token in message omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"bad key %73k-secret-token"}}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%73k-secret-token"},
		},
		{
			name:        "URL-encoded JSON unicode escape omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"%5Cu0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%5Cu0073k-secret-token"},
		},
		{
			name:        "double URL-encoded JSON unicode escape omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"%255Cu0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%255Cu0073k-secret-token", "%5Cu0073k-secret-token"},
		},
		{
			name:        "invalid percent sign with URL-encoded JSON unicode escape omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"100% %5Cu0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%5Cu0073k-secret-token"},
		},
		{
			name:        "escaped token in complete JSON fallback omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"\u0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "escaped token in invalid JSON fallback omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"\u0073k-secret-token"`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "invalid high surrogate before escaped token omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"\uD800\u0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "body over 8 KiB with escaped token omits detail",
			status:      http.StatusUnauthorized,
			body:        overLimitBody,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "body over 8 KiB without token omits detail",
			status:      http.StatusInternalServerError,
			body:        `{"padding":"` + strings.Repeat("x", upstreamerr.MaxErrorBodyBytes) + `"}`,
			wantMessage: "custom endpoint returned HTTP 500",
		},
		{
			name:        "body exactly 8 KiB without token omits detail",
			status:      http.StatusInternalServerError,
			body:        atLimitBody,
			wantMessage: "custom endpoint returned HTTP 500",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			handler, _ := setupCustomModelsTest(t)
			w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
				BaseURL: srv.URL,
				APIKey:  secret,
			})
			c.Set("tenant_id", "tenant-1")

			handler.CustomModels(c)

			assert.Equal(t, http.StatusBadGateway, w.Code)
			var resp struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, tc.wantMessage, resp.Error.Message)
			assert.NotContains(t, w.Body.String(), secret)
			for _, forbidden := range tc.notContains {
				assert.NotContains(t, w.Body.String(), forbidden)
			}
		})
	}
}

func TestBotHandler_CustomModels_ErrorDetailSurrogatePair(t *testing.T) {
	// "sk-😀" is 7 bytes and would be rejected by ValidateCustomAPIKeyInput
	// (minimum 8 bytes) before reaching upstream; "sk-😀x" keeps the UTF-16
	// surrogate pair while using the APIKey path.
	const secret = "sk-😀x"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"reason":"sk-\uD83D\uDE00x"}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "custom endpoint returned HTTP 401", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
	assert.NotContains(t, w.Body.String(), `\uD83D\uDE00`)
}

func TestBotHandler_CustomModels_ErrorDetailPartiallyEscapedSlash(t *testing.T) {
	const secret = "sk-ab/cd/ef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"reason":"sk-ab\/cd/ef"}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "custom endpoint returned HTTP 401", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
	assert.NotContains(t, w.Body.String(), `sk-ab\/cd/ef`)
}
```

- [ ] **Step 3: Rodar a verificação e registrar o baseline vermelho**

Run: `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail|ErrorDetailSurrogatePair|ErrorDetailPartiallyEscapedSlash)" -v`

Expected: FAIL — todos os casos (incluindo `{"error":{"message":"Unauthorized"},"detail":[]}`, token em `%73k-secret-token`, `%5Cu0073k-secret-token`, `%255Cu0073k-secret-token`, `100% %5Cu0073k-secret-token`, JSON inválido/truncado com `\u0073k-secret-token`, substituto inválido `\uD800\u0073k-secret-token`, corpo JSON acima de 8 KiB, corpo exatamente com 8 KiB sem token, corpo acima de 8 KiB sem token, par substituto UTF-16 `sk-😀x` e barras parcialmente escapadas `sk-ab\/cd/ef`) falham na igualdade da mensagem porque `fetchCustomModels` ainda retorna `"custom endpoint returned an unexpected response"` em vez de `custom endpoint returned HTTP <status>...`. Esse vermelho é o entregável desta task.

## Phase 2: Helpers de extração e sanitização

> **Execution:** non-blocking — level 2 of the dependency graph. 1 task, one subagent each, dispatched as soon as Task 1 is approved and committed.

### Task 2: Adicionar imports e helpers de detalhe sanitizado em `bot.go`

**Depends on:** [1] — the compile check of this task compiles the test file delivered by Task 1.

**Files:**
- Modify: `internal/api/handlers/bot.go` — bloco de imports (adicionar `io`, `unicode/utf16` e `upstreamerr`) e inserir os helpers `customEndpointErrorDetail`, `decodeJSONEscapes`, `lenientPercentDecode`/`hexNibble`, `containsTokenVariant`, `jsonErrorDetail` e `jsonStringValue` após `fetchCustomModels`; NÃO alterar `fetchCustomModels` nesta task.

**Verify:** `go test ./internal/api/handlers -run '^$'` — compiles the package and its tests with the new helpers; expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only `internal/api/handlers/bot.go` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `upstreamerr.MaxErrorBodyBytes` (`const = 8 * 1024`), `upstreamerr.MaxDiagnosticRunes` (`const = 512`), `upstreamerr.New(statusCode int, body, apiKey string) *UpstreamError` (campo `Body` é o texto sanitizado) e `upstreamerr.ContainsKey(text, apiKey string) bool` do pacote `internal/adapters/ai/upstreamerr`; `strconv.ParseUint` (já importado); `utf16.DecodeRune(r1, r2 rune) rune` de `unicode/utf16`; testes de Task 1 compilando no pacote.
- Produces: helpers não exportados no pacote `handlers`:
  - `customEndpointErrorDetail(resp *http.Response, apiKey string) string` — lê no máximo `upstreamerr.MaxErrorBodyBytes` bytes; retorna `""` para erro de leitura, leitura que atinge ou excede `upstreamerr.MaxErrorBodyBytes` (possivelmente truncada), corpo vazio/em branco, ou texto sanitizado vazio/contendo o token efetivo segundo `containsTokenVariant(sanitized, apiKey)` (fail-closed).
  - `decodeJSONEscapes(text string) string` — decodifica todos os escapes de string JSON (`\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t` e `\uXXXX`, com pares substitutos UTF-16 válidos via `utf16.DecodeRune`: só consome o segundo escape quando o primeiro é substituto alto `0xD800..0xDBFF` e o segundo é substituto baixo `0xDC00..0xDFFF`; substituto alto sem par baixo válido ou substituto baixo isolado é preservado literalmente sem consumir o escape seguinte) e mantém literal qualquer escape inválido/incompleto; cobre barras parcialmente escapadas (`sk-ab\/cd/ef`). Usado para a checagem de token no fallback válido ou inválido.
  - `lenientPercentDecode(text string) string` e `hexNibble(c byte) (byte, bool)` — decodifica cada `%XX` válido individualmente e mantém `%` inválido literal (um escape malformado não esconde outro trecho codificado).
  - `containsTokenVariant(text, apiKey string) bool` — BFS com dedupe (`seen`) e teto de 64 variantes (ao atingir o teto retorna `true`, fail-closed) que testa `upstreamerr.ContainsKey(current, apiKey)` em `text` e em composições de `decodeJSONEscapes` e `lenientPercentDecode`; cobre URL→escape JSON (`%5Cu0073...`), múltiplas rodadas de URL, `%` inválido misturado e escapes JSON parciais. Retorna `false` para `apiKey == ""`.
  - `jsonErrorDetail(raw []byte, fallback string) string` — extrai `error.message`, `error` string, `message` ou `detail` de forma independente (ignorando tipo incompatível sem descartar os demais); cai no `fallback` quando não há esses campos ou o corpo não é JSON.
  - `jsonStringValue(raw json.RawMessage) string` — decodifica um valor JSON string com trim; retorna `""` quando ausente ou não é string.
  - Contrato (a conexão ocorre na Task 3): mensagem `custom endpoint returned HTTP <status>` ou `custom endpoint returned HTTP <status>: <detail sanitizado>`, código `BAD_GATEWAY` (502).

- [ ] **Step 1: Rodar os testes de Task 1 e registrar o baseline vermelho**

Run: `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -v`

Expected: FAIL — a implementação ainda retorna `"custom endpoint returned an unexpected response"`; os helpers ainda não estão conectados.

- [ ] **Step 2: Adicionar imports e helpers em `internal/api/handlers/bot.go` (sem tocar em `fetchCustomModels`)**

Bloco de imports resultante:

```go
import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/errors"
)
```

Inserir os helpers imediatamente após o fechamento de `fetchCustomModels` e antes do comentário de `probeCustomEndpoint` (não alterar `probeCustomEndpoint`):

```go
// customEndpointErrorDetail extracts the upstream error message from a non-200
// /models response and sanitizes it: the effective token is redacted and the
// text is capped at upstreamerr.MaxDiagnosticRunes. An empty, blank,
// unreadable body, a body reaching upstreamerr.MaxErrorBodyBytes (possibly
// truncated), or a sanitized detail that still contains the key (including
// URL/JSON-escape composed encodings in the raw fallback) yields "".
func customEndpointErrorDetail(resp *http.Response, apiKey string) string {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, upstreamerr.MaxErrorBodyBytes))
	if err != nil || len(raw) >= upstreamerr.MaxErrorBodyBytes {
		return ""
	}
	detail := jsonErrorDetail(raw, strings.TrimSpace(string(raw)))
	if detail == "" {
		return ""
	}
	sanitized := upstreamerr.New(resp.StatusCode, detail, apiKey).Body
	if sanitized == "" || containsTokenVariant(sanitized, apiKey) {
		return ""
	}
	return sanitized
}

// decodeJSONEscapes decodes JSON string escapes (\" \\ \/ \b \f \n \r \t and
// \uXXXX including surrogate pairs) and keeps unknown/incomplete escapes
// literal, so token detection covers partially escaped tokens.
func decodeJSONEscapes(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 >= len(text) {
			b.WriteByte(text[i])
			continue
		}
		switch text[i+1] {
		case '"', '\\', '/':
			b.WriteByte(text[i+1])
			i++
		case 'b':
			b.WriteByte('\b')
			i++
		case 'f':
			b.WriteByte('\f')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case 'u':
			if i+5 < len(text) {
				if code, err := strconv.ParseUint(text[i+2:i+6], 16, 16); err == nil {
					switch {
					case code >= 0xD800 && code <= 0xDBFF:
						if i+11 < len(text) && text[i+6] == '\\' && text[i+7] == 'u' {
							if low, err := strconv.ParseUint(text[i+8:i+12], 16, 16); err == nil && low >= 0xDC00 && low <= 0xDFFF {
								b.WriteRune(utf16.DecodeRune(rune(code), rune(low)))
								i += 11
								continue
							}
						}
						b.WriteString(text[i : i+6])
						i += 5
						continue
					case code >= 0xDC00 && code <= 0xDFFF:
						b.WriteString(text[i : i+6])
						i += 5
						continue
					default:
						b.WriteRune(rune(code))
						i += 5
						continue
					}
				}
			}
			b.WriteByte(text[i])
		default:
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

// lenientPercentDecode decodes every valid %XX sequence and keeps an invalid
// percent sign literal, so one malformed escape cannot hide another encoded
// key fragment.
func lenientPercentDecode(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if hi, ok := hexNibble(text[i+1]); ok {
				if lo, ok := hexNibble(text[i+2]); ok {
					b.WriteByte(hi<<4 | lo)
					i += 2
					continue
				}
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// containsTokenVariant reports whether text or a bounded composition of
// lenient percent decoding and JSON escape decoding still contains the
// effective key (fail-closed).
func containsTokenVariant(text, apiKey string) bool {
	if apiKey == "" {
		return false
	}
	seen := map[string]struct{}{text: {}}
	queue := []string{text}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if upstreamerr.ContainsKey(current, apiKey) {
			return true
		}
		next := []string{decodeJSONEscapes(current), lenientPercentDecode(current)}
		for _, candidate := range next {
			if _, ok := seen[candidate]; ok {
				continue
			}
			if len(seen) >= 64 {
				return true
			}
			seen[candidate] = struct{}{}
			queue = append(queue, candidate)
		}
	}
	return false
}

// jsonErrorDetail picks the message carried by a JSON error body: error.message
// (OpenAI envelope), error when it is a string, then top-level message or
// detail. Each field is decoded independently so an incompatible sibling field
// never discards a valid message. Any other body falls back to the trimmed raw
// text.
func jsonErrorDetail(raw []byte, fallback string) string {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fallback
	}
	if rawError, ok := payload["error"]; ok {
		if message := jsonStringValue(rawError); message != "" {
			return message
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(rawError, &envelope) == nil {
			if message := jsonStringValue(envelope["message"]); message != "" {
				return message
			}
		}
	}
	for _, key := range []string{"message", "detail"} {
		if message := jsonStringValue(payload[key]); message != "" {
			return message
		}
	}
	return fallback
}

// jsonStringValue returns the trimmed JSON string value in raw, or "" when raw
// is absent or not a JSON string.
func jsonStringValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}
```

- [ ] **Step 3: Rodar a verificação de compilação e confirmar verde (testes de Task 1 seguem vermelhos)**

Run: `go test ./internal/api/handlers -run '^$'`

Expected: PASS — pacote `handlers` e seus testes compilam com os helpers novos.

Run: `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -v`

Expected: FAIL — os helpers ainda não estão conectados a `fetchCustomModels`; o vermelho persiste até a Task 3.

## Phase 3: Conexão no handler

> **Execution:** non-blocking — level 3 of the dependency graph. 1 task, one subagent each, dispatched as soon as Tasks 1 and 2 are approved and committed.

### Task 3: Usar `customEndpointErrorDetail` no branch não-200 de `fetchCustomModels`

**Depends on:** [1, 2] — consumes tests from Task 1 and helpers from Task 2; edits the same `bot.go` written by Task 2.

**Files:**
- Modify: `internal/api/handlers/bot.go` — substituir o branch `if resp.StatusCode != http.StatusOK` de `fetchCustomModels` (linhas 987-989).

**Verify:** `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -v` — the tests from Task 1, now expected to pass.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only `internal/api/handlers/bot.go` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `customEndpointErrorDetail(resp *http.Response, apiKey string) string` de Task 2; `strconv.Itoa(int) string` (já importado); `errors.New(errors.ErrCodeBadGateway, message)` do pacote `pkg/errors`.
- Produces: contrato de erro de `fetchCustomModels` para status != 200: mensagem `custom endpoint returned HTTP <status>` ou `custom endpoint returned HTTP <status>: <detail sanitizado>`, status 502, código `BAD_GATEWAY`.

- [ ] **Step 1: Rodar os testes de Task 1 e registrar o baseline vermelho**

Run: `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -v`

Expected: FAIL — helpers existem, mas `fetchCustomModels` ainda retorna `"custom endpoint returned an unexpected response"`.

- [ ] **Step 2: Substituir o branch não-200 de `fetchCustomModels` em `internal/api/handlers/bot.go`**

Antes:

```go
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
```

Depois:

```go
	if resp.StatusCode != http.StatusOK {
		message := "custom endpoint returned HTTP " + strconv.Itoa(resp.StatusCode)
		if detail := customEndpointErrorDetail(resp, apiKey); detail != "" {
			message += ": " + detail
		}
		return nil, errors.New(errors.ErrCodeBadGateway, message)
	}
```

- [ ] **Step 3: Rodar a verificação e as regressões e confirmar verde**

Run: `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -v`

Expected: PASS.

Run: `go test ./internal/api/handlers -run "TestBotHandler_CustomModels|TestValidate_CustomProbeFailureIs502" -v`

Expected: PASS — todos os testes de `CustomModels` continuam verdes e `TestValidate_CustomProbeFailureIs502` (caminho de probe) permanece inalterado e verde.

Run: `go test ./internal/api/handlers/...`

Expected: PASS — pacote `handlers` inteiro verde (R2).
