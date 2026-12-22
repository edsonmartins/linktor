# Senders/outbound V2 — Fetch compartilhado + sanitização de filename — Plano de implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
> **Execução:** um subagente por task, despachado pelo controller assim que as tasks em `Depends on:` estiverem aprovadas e commitadas e o arquivo da task estiver livre. O implementador nunca commita: o controller commita somente o arquivo listado em `Files:`.

**Goal:** Migrar os senders de email, Mattermost e Slack para `internal/media.FetchMedia`, sanitizar o filename antes dos cabeçalhos MIME do email e remover o fetch duplicado de `internal/outbound`, com testes de regressão T14 e T44.

**Architecture:** Os senders passam a consumir os contratos já entregues pela F0 em `internal/media` (`FetchMedia`, `SafeFilename`, `ErrorReason`). O sender de email aplica `SafeFilename` no nome retornado pelo fetch (fallback `"file"`) antes de montar `Attachment.Filename`; Mattermost e Slack migram as chamadas de fetch e trocam `err.Error()` nos logs de fallback por `media.ErrorReason(err)`. Por último, o helper duplicado `internal/outbound/fetch.go` e seu teste são removidos.

**Tech Stack:** Go 1.26 (`go.mod`), `net/http`, `mime/multipart`, `testing`/`testify`, `go.uber.org/zap` (via `pkg/logger`), contratos `internal/media` da F0.

## Restrições globais

- Somente bots `Provider == "custom"` encaminham anexos; demais provedores logam `ai_attachment_not_forwarded_non_custom` e seguem texto-only (não tocado nesta fatia).
- Payload texto-only (sem anexos) permanece **byte a byte idêntico** nos dois estilos custom e nos provedores nativos (OpenAI nativo/OpenRouter) — garantido pelo teste da Task 1.
- Tetos: 64 MiB binários por mídia e agregado por direção; 50 MiB para `audio_url` no Responses; 88 MiB de corpo JSON agregado só nas completions de conversa custom. Go 1.26 (`go.mod`).
- Segurança: `filename` do provedor sanitizado (`media.SafeFilename`); logs nunca incluem credenciais, bytes binários nem URLs.
- **Um arquivo por task**; commits somente pelo controller, apenas com o arquivo da task.
- Fora de escopo: use case, wiring, adapter de IA (V6), JetStream, WhatsApp, e o comentário de `internal/api/handlers/attachment.go:22` (não é chamada qualificada e está fora da fatia).
- Verificação local com pacotes-alvo (Windows): não rodar `go test ./...` sem filtro; a validação global fica no checkpoint do controller.

## Contratos consumidos da F0 (presentes no branch `feat/ai-multimodal-v2-senders`, base `b9dafee`)

Conferidos contra o código real em `internal/media/`:

```go
// internal/media/fetch.go
func FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error)
func ErrorReason(err error) string

// internal/media/filename.go
func SafeFilename(name string) string
```

- O pacote é `media` em `github.com/msgfy/linktor/internal/media`; nos senders ele é importado com o alias `mediafetch` (nome usado no contrato da spec). O alias evita colisão com a variável/parâmetro local `media outbound.Media` em Mattermost e Slack.
- `FetchMedia` devolve o filename **sem sanitizar** (fallback explícito ou `path.Base` do path já decodificado da URL, `internal/media/fetch.go:87-97`). Por isso o sender de email precisa aplicar `SafeFilename` e o fallback `"file"` antes de usar o nome em `Attachment.Filename` (`internal/adapters/email/sender.go:103-127`).
- `ErrorReason` mapeia o erro para motivo limitado e sem URL (`too_large`, `invalid_url`, `fetch_failed`), `internal/media/fetch.go:100-111`.
- Únicos chamadores de `outbound.FetchMedia`: `internal/adapters/email/sender.go:107`, `internal/adapters/mattermost/sender.go:77,96`, `internal/adapters/slack/sender.go:80,95`.

## Baseline verificado neste worktree (`b9dafee`)

```
go test ./internal/adapters/email/... ./internal/adapters/mattermost/... ./internal/adapters/slack/... ./internal/outbound/... ./internal/adapters/ai/openrouter/...
ok  github.com/msgfy/linktor/internal/adapters/email
ok  github.com/msgfy/linktor/internal/adapters/mattermost
ok  github.com/msgfy/linktor/internal/adapters/slack
ok  github.com/msgfy/linktor/internal/outbound
ok  github.com/msgfy/linktor/internal/adapters/ai/openrouter
```

---

## Phase 1: Testes de regressão e migrações independentes

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 5 tasks, one subagent each, dispatched as they become available.

### Task 1: Teste de regressão do payload texto-only no OpenRouter (T44)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openrouter/provider_payload_regression_test.go`

**Verify:** `go test ./internal/adapters/ai/openrouter/... -run TestOpenRouterProvider_TextOnlyPayloadByteIdentical -v` — Expected: PASS (guarda de regressão; o baseline atual já é verde).

**Acceptance criteria:**
- O body HTTP do único `POST /chat/completions` é exatamente `{"model":"modelo-1","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`.
- Método ou rota divergentes no handler falham o teste visivelmente (via `t.Errorf`), e o handler captura o corpo sem bloquear nem travar `Complete`.
- Exatamente uma chamada `POST /chat/completions` é capturada antes da comparação dos bytes.
- O `service.Message` de entrada carrega `attachments` no JSON, mas anexos não vazam para `openai.ChatMessage`/`openai.ChatCompletionRequest`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.CompletionRequest`/`service.Message` (F0, campo `Attachments []MediaAttachment`), `NewProvider`, `ProviderConfig`, `(*Provider).Complete`.
- Produces: guarda de regressão; nenhum símbolo novo de produção.

- [ ] **Step 1: Write the regression test**

Create `internal/adapters/ai/openrouter/provider_payload_regression_test.go`:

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
		"messages":[{"role":"user","content":"hi","attachments":[
			{"type":"image","mime_type":"image/png","filename":"a.png","url":"https://cdn.example/a.png"}
		]}]
	}`), &req))
	require.Len(t, req.Messages, 1)
	require.Len(t, req.Messages[0].Attachments, 1)

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: srv.URL, DefaultModel: "modelo-1"})
	_, err := p.Complete(context.Background(), &req)
	require.NoError(t, err)

	mu.Lock()
	got := append([]string(nil), bodies...)
	mu.Unlock()
	require.Len(t, got, 1, "expected exactly one POST /chat/completions call")
	require.Equal(t,
		`{"model":"modelo-1","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`,
		got[0])
}
```

- [ ] **Step 2: Run the test and record the passing baseline**

Run: `go test ./internal/adapters/ai/openrouter/... -run TestOpenRouterProvider_TextOnlyPayloadByteIdentical -v`
Expected: PASS.

---

### Task 2: Teste de sanitização de filename nos cabeçalhos MIME do email (T14)

**Depends on:** []

**Files:**
- Create: `internal/adapters/email/sender_filename_test.go`

**Verify:** `go test ./internal/adapters/email/... -run TestBuildOutboundEmail_SanitizesProviderFilenameHeaders -v` — Expected: FAIL (baseline vermelho: nome malicioso explícito e nome derivado de URL percent-encoded chegam com CR/LF/aspas/separadores ao filename; o MIME bruto recebe linhas `Bcc:`/`X-Injected:`; fallbacks não viram `"file"`).

**Acceptance criteria:**
- Filename explícito malicioso e filename derivado de URL percent-encoded não contêm `\r`, `\n`, aspa dupla, `/`, `\` nem `;`.
- O MIME bruto do SES não contém linhas iniciadas por `Bcc:` ou `X-Injected:` nem as sequências `\r\nBcc:`/`\r\nX-Injected:`.
- Filename que esvazia após sanitização cai para `"file"` (explícito e derivado de URL).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.Message`/`outbound.Media`, `buildOutboundEmail`, `NewSESProvider`, `(*SESProvider).buildRawMessage` (todos existentes).
- Produces: testes de regressão da Task 6 (T38/T39); nenhum símbolo novo de produção.

- [ ] **Step 1: Write the failing test**

Create `internal/adapters/email/sender_filename_test.go`:

```go
package email

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/outbound"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildOutboundEmail_SanitizesProviderFilenameHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("%PDF-1.4 fake"))
	}))
	defer srv.Close()

	malicious := "dir/evil\r\nBcc: injected@example.com\"\r\nX-Injected: 1; x.png"
	for _, tc := range []struct {
		name     string
		url      string
		filename string
	}{
		{"explicit_malicious_name", srv.URL + "/a.pdf", malicious},
		{"url_derived_percent_encoded_name", srv.URL + "/a%5Cevil%0d%0aBcc:%20injected@example.com%22%3Bx.png", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := &outbound.Message{
				To:      "customer@example.com",
				Content: outbound.Media{URL: tc.url, Filename: tc.filename, Caption: "see"},
			}

			em := buildOutboundEmail(context.Background(), msg)

			require.Len(t, em.Attachments, 1)
			name := em.Attachments[0].Filename
			for _, forbidden := range []string{"\r", "\n", `"`, "/", `\`, ";"} {
				assert.NotContains(t, name, forbidden)
			}
			assert.NotEmpty(t, name)

			p, err := NewSESProvider(&Config{Provider: ProviderSES, FromEmail: "from@example.com", SESRegion: "us-east-1"})
			require.NoError(t, err)
			raw := p.buildRawMessage(em)
			for _, line := range strings.Split(raw, "\r\n") {
				assert.False(t, strings.HasPrefix(line, "Bcc:"), "injected Bcc header: %q", line)
				assert.False(t, strings.HasPrefix(line, "X-Injected:"), "injected header: %q", line)
			}
			assert.NotContains(t, raw, "\r\nBcc:")
			assert.NotContains(t, raw, "\r\nX-Injected:")
			assert.Contains(t, raw, "filename=\""+name+"\"")
		})
	}

	for _, tc := range []struct {
		name     string
		url      string
		filename string
	}{
		{"explicit_name_empty_after_sanitize_falls_back_to_file", srv.URL + "/a.pdf", " .. "},
		{"url_derived_name_empty_after_sanitize_falls_back_to_file", srv.URL + "/%20", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := &outbound.Message{
				To:      "customer@example.com",
				Content: outbound.Media{URL: tc.url, Filename: tc.filename, Caption: "see"},
			}

			em := buildOutboundEmail(context.Background(), msg)

			require.Len(t, em.Attachments, 1)
			assert.Equal(t, "file", em.Attachments[0].Filename)
		})
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/email/... -run TestBuildOutboundEmail_SanitizesProviderFilenameHeaders -v`
Expected: FAIL — nomes maliciosos contêm `\r`/`\n`/aspas/separadores e o MIME bruto contém `Bcc:`/`X-Injected:`; fallbacks devolvem o nome original em vez de `file`.

---

### Task 3: Migrar sender Mattermost para `media.FetchMedia` e logs sanitizados (T40)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/mattermost/sender.go:3-107`

**Verify:** `go test ./internal/adapters/mattermost/...` — Expected: PASS (`TestSenderMediaGroupUploadsAllFilesAndPostsIDs` exercita o upload nativo via `mediafetch.FetchMedia`).

**Acceptance criteria:**
- As duas chamadas em `sendMedia` e `sendMediaGroup` usam `mediafetch.FetchMedia(ctx, ...)`; nenhuma referência a `outbound.FetchMedia` no arquivo.
- Os dois logs de fallback em `Send` usam `zap.String("reason", mediafetch.ErrorReason(err))` e não concatenam `err.Error()`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `media.FetchMedia`, `media.ErrorReason` (F0), `logger.Warn`, `zap.String`.
- Produces: sender Mattermost sem `outbound.FetchMedia`; logs de fallback com motivo limitado.

- [ ] **Step 1: Update imports**

Em `internal/adapters/mattermost/sender.go`, trocar o bloco de imports por:

```go
import (
	"context"
	"errors"
	"fmt"
	"strings"

	mediafetch "github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/internal/outbound"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)
```

- [ ] **Step 2: Migrate both fetch calls**

Em `sendMedia`:

```go
	data, filename, err := mediafetch.FetchMedia(ctx, media.URL, media.Filename)
```

Em `sendMediaGroup`:

```go
		data, filename, err := mediafetch.FetchMedia(ctx, item.URL, item.Filename)
```

- [ ] **Step 3: Sanitize fallback logs**

Em `Send`, substituir os dois logs:

```go
			logger.Warn("mattermost: native media upload failed, falling back to link", zap.String("reason", mediafetch.ErrorReason(err)))
```

```go
			logger.Warn("mattermost: native media group upload failed, falling back to links", zap.String("reason", mediafetch.ErrorReason(err)))
```

- [ ] **Step 4: Run package tests**

Run: `go test ./internal/adapters/mattermost/...`
Expected: PASS.

---

### Task 4: Migrar sender Slack para `media.FetchMedia` e logs sanitizados (T41)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/slack/sender.go:3-109`

**Verify:** `go test ./internal/adapters/slack/...` — Expected: PASS (`TestSenderMediaGroupUploadsAllFilesInOneExternalComplete` exercita o upload nativo via `mediafetch.FetchMedia`).

**Acceptance criteria:**
- As duas chamadas em `sendMedia` e `sendMediaGroup` usam `mediafetch.FetchMedia(ctx, ...)`; nenhuma referência a `outbound.FetchMedia` no arquivo.
- Os dois logs de fallback em `Send` usam `zap.String("reason", mediafetch.ErrorReason(err))` e não concatenam `err.Error()`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `media.FetchMedia`, `media.ErrorReason` (F0), `logger.Warn`, `zap.String`.
- Produces: sender Slack sem `outbound.FetchMedia`; logs de fallback com motivo limitado.

- [ ] **Step 1: Update imports**

Em `internal/adapters/slack/sender.go`, trocar o bloco de imports por:

```go
import (
	"context"
	"errors"
	"fmt"
	"strings"

	mediafetch "github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/internal/outbound"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)
```

- [ ] **Step 2: Migrate both fetch calls**

Em `sendMedia`:

```go
	data, filename, err := mediafetch.FetchMedia(ctx, media.URL, media.Filename)
```

Em `sendMediaGroup`:

```go
		data, filename, err := mediafetch.FetchMedia(ctx, item.URL, item.Filename)
```

- [ ] **Step 3: Sanitize fallback logs**

Em `Send`, substituir os dois logs:

```go
			logger.Warn("slack: native media upload failed, falling back to link", zap.String("reason", mediafetch.ErrorReason(err)))
```

```go
			logger.Warn("slack: native media group upload failed, falling back to links", zap.String("reason", mediafetch.ErrorReason(err)))
```

- [ ] **Step 4: Run package tests**

Run: `go test ./internal/adapters/slack/...`
Expected: PASS.

---

### Task 5: Remover teste duplicado de fetch em `internal/outbound` (T42)

**Depends on:** []

**Files:**
- Delete: `internal/outbound/fetch_test.go`

**Verify:** `go test ./internal/outbound/...` — Expected: PASS (`fetch.go` ainda existe até a Task 7; os demais testes do pacote continuam passando).

**Acceptance criteria:**
- `internal/outbound/fetch_test.go` não existe mais.
- O pacote `internal/outbound` continua compilando e seus testes passam.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada (remoção do teste duplicado; a cobertura de fetch já vive em `internal/media/fetch_test.go`).
- Produces: nada.

- [ ] **Step 1: Delete the file**

```powershell
Remove-Item -LiteralPath internal/outbound/fetch_test.go
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/outbound/...`
Expected: PASS.

---

## Phase 2: Implementação do sender de email (T38/T39)

> **Execution:** non-blocking — level 2 of the dependency graph. The single task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: Sanitizar filename e migrar sender de email para `media.FetchMedia` (T38/T39)

**Depends on:** [2]

**Files:**
- Modify: `internal/adapters/email/sender.go:3-127`

**Verify:** `go test ./internal/adapters/email/...` — Expected: PASS (inclui `TestBuildOutboundEmail_SanitizesProviderFilenameHeaders` da Task 2 e a suíte existente).

**Acceptance criteria:**
- `buildOutboundEmail` chama `mediafetch.FetchMedia(ctx, m.URL, m.Filename)`, aplica `mediafetch.SafeFilename(name)` e usa `"file"` quando o resultado fica vazio.
- `Attachment.Filename` e `tipoDoConteudo` usam o nome já sanitizado; o MIME bruto não ganha cabeçalhos injetados.
- Nenhuma referência a `outbound.FetchMedia` em `internal/adapters/email/sender.go`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 2 (`internal/adapters/email/sender_filename_test.go`), `mediafetch.FetchMedia`, `mediafetch.SafeFilename` (F0).
- Produces: `buildOutboundEmail` com `Attachment.Filename` sanitizado (fallback `"file"`) para todos os providers de email, incluindo o MIME bruto do SES.

- [ ] **Step 1: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/email/... -run TestBuildOutboundEmail_SanitizesProviderFilenameHeaders -v`
Expected: FAIL pelos motivos registrados na Task 2.

- [ ] **Step 2: Update imports**

Em `internal/adapters/email/sender.go`, incluir o alias `mediafetch` no bloco de imports:

```go
import (
	"context"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"

	mediafetch "github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/internal/outbound"
)
```

- [ ] **Step 3: Migrate the fetch call and sanitize the filename**

No bloco `attach := func(m outbound.Media)`, substituir as linhas iniciais por:

```go
	attach := func(m outbound.Media) {
		if m.URL == "" {
			return
		}
		data, name, err := mediafetch.FetchMedia(ctx, m.URL, m.Filename)
		if err == nil && len(data) > 0 {
			name = mediafetch.SafeFilename(name)
			if name == "" {
				name = "file"
			}
			email.Attachments = append(email.Attachments, &Attachment{
				Filename:    name,
				ContentType: tipoDoConteudo(m.MimeType, msg.Meta("mime_type"), name),
				Content:     data,
			})
			return
		}
```

O restante do bloco `attach` (fallback de link no corpo texto/HTML) permanece inalterado.

- [ ] **Step 4: Run package tests**

Run: `go test ./internal/adapters/email/...`
Expected: PASS.

- [ ] **Step 5: Confirm no legacy fetch call in the package**

Run: `git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- internal/adapters/email`
Expected: saída vazia, exit code 1.

---

## Phase 3: Remoção do fetch duplicado de `internal/outbound` (T43)

> **Execution:** non-blocking — level 3 of the dependency graph. The single task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 7: Remover `FetchMedia` duplicado de `internal/outbound` (T43)

**Depends on:** [3, 4, 5, 6]

**Files:**
- Delete: `internal/outbound/fetch.go`

**Verify:** `git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'` (Expected: saída vazia, exit 1) e `go test ./internal/outbound/...` (Expected: pacote `ok`).

**Acceptance criteria:**
- `internal/outbound/fetch.go` e `internal/outbound/fetch_test.go` não existem mais.
- Nenhuma chamada qualificada `outbound.FetchMedia(` permanece em `*.go`.
- `internal/outbound` passa nos testes e `FetchMedia` existe apenas em `internal/media`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 3, 4, 6 (senders migrados) e Task 5 (teste duplicado removido).
- Produces: ausência de `FetchMedia` em `internal/outbound`; helper único em `internal/media`.

- [ ] **Step 1: Verify no qualified callers remain**

```powershell
git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'
```

Expected: saída vazia, exit code 1 (o único comentário restante menciona `outbound.FetchMedia.` sem parêntese e não casa com a regex).

- [ ] **Step 2: Delete the file**

```powershell
Remove-Item -LiteralPath internal/outbound/fetch.go
```

- [ ] **Step 3: Run the final targeted verification**

```powershell
git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'
go test ./internal/outbound/...
```

Expected: grep sem saída (exit 1); `internal/outbound` `ok` (os demais arquivos Go do pacote permanecem).

---

## Decisões e divergências justificadas

- **T38/T39 em uma única task (Task 6):** ambos alteram o mesmo bloco `attach` do mesmo arquivo (`internal/adapters/email/sender.go`) e só fazem sentido juntos; separar produziria estado intermediário sem valor e duas execuções do mesmo pacote. A task cobre explicitamente T38 (sanitização) e T39 (migração do fetch).
- **T40/T41 sem novos arquivos de teste:** a spec restringe os testes novos a T14 e T44 e declara que os testes existentes dos senders bastam; `TestSenderMediaGroupUploadsAllFilesAndPostsIDs` (Mattermost) e `TestSenderMediaGroupUploadsAllFilesInOneExternalComplete` (Slack) já exercitam `sendMediaGroup` pelo helper migrado. O formato sanitizado dos logs é garantido pelo contrato `media.ErrorReason` e verificado no código (não há teste de captura de log pedido).
- **Teste T14 ampliado:** além dos dois casos do monólito (nome explícito malicioso e derivado de URL percent-encoded, agora também com `/`, `\` e `;`), foram adicionados casos de fallback `"file"` para nome que esvazia após `SafeFilename` (explícito `" .. "` e derivado de URL `/%20`), conforme requisito 1 da spec. O teste usa `NewSESProvider`/`(*SESProvider).buildRawMessage` reais e verificado no repo.
- **Import alias `mediafetch`:** a spec já escreve `mediafetch.FetchMedia`/`mediafetch.SafeFilename`/`mediafetch.ErrorReason`; o import real é `mediafetch "github.com/msgfy/linktor/internal/media"`. O alias é obrigatório na prática em Mattermost/Slack porque `media` é nome de variável/parâmetro local (`media outbound.Media`) em `Send`/`sendMedia`.
- **Comentário `internal/api/handlers/attachment.go:22`:** menciona `outbound.FetchMedia.` apenas em texto, não é chamada qualificada e está fora do escopo da V2; não é alterado.
- **Task 7 sem build global nem teste de OpenRouter:** a remoção de `internal/outbound/fetch.go` não depende da Task 1 (T44). A Task 7 roda apenas o grep de chamadas e os testes de `internal/outbound`. O build global fica no checkpoint do controller para evitar que o carregamento dos pacotes leia o `_test.go` de T44 durante sua edição no worktree compartilhado. O teste de OpenRouter roda na Task 1 e no checkpoint.

## Checkpoint do controller (validação global no SHA final da V2)

Após aprovação das tasks e commits, o controller valida no SHA final da V2 e registra comando, SHA e resultado no ledger `.superpowers/sdd/plano-v2-senders/progress.md` (referência do baseline e dos skips Windows em `plano-v1-legado.md:529–535`):

```powershell
go build ./...
go test ./internal/adapters/email/... ./internal/adapters/mattermost/... ./internal/adapters/slack/... ./internal/outbound/... ./internal/adapters/ai/openrouter/...
git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'
go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...
```

Expected: build ok; cinco pacotes `ok` (inclui OpenRouter/T44); grep vazio (exit 1); suíte global filtrada `ok` no SHA final. O `-skip` cobre somente os três testes determinísticos pré-existentes do baseline Windows documentados em `plano-v1-legado.md:529–535`.

Se `internal/adapters/webchat` falhar em `TestHandleClientMessage_SameSessionKeepsOneConversation` sob carga (flake conhecido, baseline em `.superpowers/sdd/plano-f0-fundacao/progress.md`, checkpoints 1–3b), o controller repete a suíte global filtrada no **mesmo SHA** e registra ambos os resultados no ledger de execução; não incluir esse flake no `-skip`. Se a falha persistir no rerun no mesmo SHA, tratar como regressão.

Não rodar `go test ./...` sem filtro localmente no Windows; no passo final da decomposição, o CI Linux (`go test -race -count=1 ./...` em `.github/workflows/ci.yml`) permanece gate do PR F0→`main`.
