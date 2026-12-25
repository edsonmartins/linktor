# Plano de Implementação — URL assinada do anexo na nota do retry text-only (#64)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Incluir a URL assinada do media proxy na nota de retirada do retry texto-only (`mediamap.RetryAttachmentNote`), mantendo a nota atual quando a URL não é assinada e sem alterar callers, logs ou notas de degradação.

**Architecture:** Um helper `media.IsSignedProxyURL(raw string) bool` valida a URL assinada do proxy (`storage.MediaKeyFromURL` ok + `exp` e `sig` não vazios). `RetryAttachmentNote` em `internal/adapters/ai/mediamap/prepare.go` passa a anexar `Disponível para download em: <url>` quando `att.URL` passa nesse helper; os seis callers já entregam `att.URL` assinada em `Prepared.Sent`, então nenhum caller muda.

**Tech Stack:** Go 1.26 (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `net/url`, `internal/media`, `internal/infrastructure/storage`, `internal/adapters/ai/mediamap`, `internal/adapters/ai/openai`, `cmd/server`.

## Global Constraints

- Nota do retry é **uma linha** e vai **apenas** ao texto do retry enviado ao modelo.
- Com URL assinada: `[Anexo <kind> "<nome>" retirado nesta tentativa somente texto. Disponível para download em: <url assinada>]`; sem `exp`/`sig` a nota é exatamente a atual, sem URL.
- Kind e nome sanitizado mantêm os fallbacks atuais (`desconhecido` / `anexo`); `media.SafeFilename` inalterado.
- Só entra URL que passe em `media.IsSignedProxyURL`: chave válida via `storage.MediaKeyFromURL` e query com `exp` e `sig` não vazios; URLs duráveis sem assinatura, CDN/externas, `data:`, vazias e query parcial são omitidas.
- `AttachmentNote` e `LogAttachmentDegraded` não mudam; logs continuam sem URL; id e byte count continuam proibidos na nota do retry (R9 revisada: só a URL assinada do próprio anexo é permitida).
- Gatilho do retry (HTTP 4xx, tentativa única, sem novo download), audit com URL durável não assinada e validade/assinatura (`mediaSigner.SignURL`, `ScopedInputURL`) não mudam.
- Nenhum caller de `RetryAttachmentNote` e nenhum builder/factory de provider muda.
- Um arquivo por task; commits somente pelo controller (com `code-review-graph update` antes de cada commit); implementadores deixam alterações não commitadas.

## Arquivos (um por task)

- `internal/media/urls_test.go` — Task 1 (adiciona `TestIsSignedProxyURL`).
- `internal/adapters/ai/mediamap/prepare_test.go` — Task 2 (atualiza `TestRetryAttachmentNote`).
- `internal/adapters/ai/openai/input_native_test.go` — Task 3 (retry nativo Chat Completions).
- `internal/adapters/ai/openai/request_body_test.go` — Task 4 (retry custom Chat Completions + Responses).
- `cmd/server/multimodal_noncustom_integration_test.go` — Task 5 (regra nova no retry de integração; hoje afirma `NotContains(posts[1], f.mediaURL)` na linha 288 e passaria a falhar com a URL assinada).
- `internal/adapters/ai/mediamap/degrade_test.go` — Task 6 (regressão: `AttachmentNote` segue sem URL com URL assinada do proxy).
- `internal/media/urls.go` — Task 7 (adiciona `IsSignedProxyURL`).
- `internal/adapters/ai/mediamap/prepare.go` — Task 8 (`RetryAttachmentNote` + docstring).

Não alterar: os seis callers (`openai/request_body.go:68,83`, `openai/input_native.go:63`, `anthropic/provider.go:306`, `openrouter/provider.go:307`, `opencode/provider.go:317`, `ollama/provider.go:196`), `AttachmentNote`/`LogAttachmentDegraded` (`mediamap/degrade.go`), `mediaSigner.SignURL`/`ScopedInputURL`, use case e wiring.

## Decisões de design

1. **Validação da URL (Task 7):** `IsSignedProxyURL` segue exatamente a spec: `storage.MediaKeyFromURL(raw)` precisa aceitar a chave e `url.Parse(raw)` + `u.Query()` precisam trazer `exp` e `sig` não vazios. Não restringe scheme/host porque o media base local/integração usa `http://127.0.0.1:...`; URLs externas/CDN/data são excluídas por `MediaKeyFromURL` (o path precisa conter `storage.MediaProxyPath`).
2. **Formato da nota (Task 8):** a nota base é montada como hoje e só ganha o sufixo `" Disponível para download em: " + att.URL` quando `media.IsSignedProxyURL(att.URL)`; fecha com `]`. Sem URL assinada, os bytes de saída são idênticos aos atuais.
3. **Callers intactos:** `Prepared.Sent` preserva o `service.MediaAttachment` recebido com `att.URL`; as duas entradas de inferência já assinam (`prepareInputMessages` e `processAIMessage`) e `RetryAttachmentNote` lê `att.URL` direto.
4. **Escopo de testes além da lista literal da spec:** `cmd/server/multimodal_noncustom_integration_test.go:288` usa URL assinada real do proxy no retry e afirma ausência de `f.mediaURL`; pela regra de revisão da R9 ("URL assinada presente; demais formas ausentes") atualiza-se essa asserção. `degrade_test.go` ganha o caso de URL assinada do proxy para pinar que `AttachmentNote` continua sem URL. Nenhum outro teste existente usa URL `/api/v1/media/` com `exp`/`sig` em retry: os demais usam URLs httptest sem assinatura, então a nota atual permanece igual.

## Rastreabilidade requisitos → tasks

| Requisito da spec | Tasks |
|---|---|
| Helper `IsSignedProxyURL` (chave válida + `exp`/`sig` não vazios; rejeita durável/CDN/data/vazia/parcial) | 1 (teste), 7 (implementação) |
| Nota com URL assinada no formato exato; sem URL assinada idêntica à atual; uma linha | 2 (teste unitário), 8 (implementação) |
| Fluxo de retry Chat Completions nativo com URL assinada | 3 (teste), 8 |
| Fluxo de retry Chat Completions custom + Responses com URL assinada e URL durável omitida | 4 (teste), 8 |
| Fluxo de integração (nativo, `prepareInputMessages` e `processAIMessage`) com URL assinada; demais formas ausentes | 5 (teste), 8 |
| Revisão R9: URL assinada permitida na nota; id/byte count proibidos; logs e `AttachmentNote` sem URL | 2, 3, 4, 5, 6, 8 |
| Callers, gatilho do retry, audit durável, `SignURL`/`ScopedInputURL` inalterados | Nenhuma task altera (verificado por leitura) |

---

## Phase 1: Testes (vermelho) e regressão

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 1: `internal/media/urls_test.go` — `TestIsSignedProxyURL`

**Depends on:** []

**Files:**
- Modify: `internal/media/urls_test.go:77` — adiciona `TestIsSignedProxyURL` ao final do arquivo.

**Verify:** `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1` — expected FAIL to build: `undefined: IsSignedProxyURL` (a Task 7 cria o helper). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `IsSignedProxyURL(raw string) bool` (será criado na Task 7); `assert` já importado em `urls_test.go`.
- Produces: `TestIsSignedProxyURL` — pinará o helper da Task 7.

- [ ] **Step 1: Adicionar o teste ao final de `internal/media/urls_test.go`**

```go
func TestIsSignedProxyURL(t *testing.T) {
	signed := "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1700000000&sig=deadbeef"
	assert.True(t, IsSignedProxyURL(signed))
	assert.True(t, IsSignedProxyURL("/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=x"), "path-only signed URL")
	for _, raw := range []string{
		"",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1700000000",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?sig=deadbeef",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=&sig=deadbeef",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1700000000&sig=",
		"https://api.test/api/v1/media/../etc/passwd?exp=1&sig=deadbeef",
		"https://cdn.example/a.png?exp=1&sig=deadbeef",
		"data:image/png;base64,AAAA",
	} {
		assert.False(t, IsSignedProxyURL(raw), raw)
	}
}
```

- [ ] **Step 2: Rodar o teste e registrar o baseline vermelho**

Run: `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1`
Expected: FAIL to build com `undefined: IsSignedProxyURL`.

- [ ] **Step 3: Reportar o resultado da verificação e deixar o arquivo não commitado**

### Task 2: `internal/adapters/ai/mediamap/prepare_test.go` — nota do retry com URL assinada

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/mediamap/prepare_test.go:244-251` — substitui `TestRetryAttachmentNote`.

**Verify:** `go test ./internal/adapters/ai/mediamap -run '^TestRetryAttachmentNote$' -count=1` — expected FAIL: a nota com URL assinada ainda sai sem `Disponível para download em:` (Task 8 implementa). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `RetryAttachmentNote(att service.MediaAttachment) string` (existente em `mediamap/prepare.go:171`), `service.MediaAttachment` (existente em `internal/application/service/ai_provider.go:18`).
- Produces: `TestRetryAttachmentNote` atualizado para a revisão da R9 (URL assinada presente; demais formas ausentes; uma linha).

- [ ] **Step 1: Substituir `TestRetryAttachmentNote` em `internal/adapters/ai/mediamap/prepare_test.go`**

```go
func TestRetryAttachmentNote(t *testing.T) {
	signed := "https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf?exp=1700000000&sig=deadbeef"
	assert.Equal(t,
		`[Anexo image "a_b.png" retirado nesta tentativa somente texto.]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "image", Filename: "a/b.png"}))
	assert.Equal(t,
		`[Anexo desconhecido "anexo" retirado nesta tentativa somente texto.]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "sticker", Filename: ""}))
	assert.Equal(t,
		`[Anexo document "arquivo.pdf" retirado nesta tentativa somente texto. Disponível para download em: `+signed+`]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "document", Filename: "arquivo.pdf", URL: signed}))
	assert.NotContains(t,
		RetryAttachmentNote(service.MediaAttachment{Type: "document", Filename: "arquivo.pdf", URL: signed}), "\n",
		"nota continua em uma linha")
	for _, raw := range []string{
		"",
		"https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf",
		"https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf?exp=1700000000",
		"https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf?sig=deadbeef",
		"https://cdn.example/arquivo.pdf?exp=1700000000&sig=deadbeef",
		"data:application/pdf;base64,AAAA",
	} {
		assert.Equal(t,
			`[Anexo document "arquivo.pdf" retirado nesta tentativa somente texto.]`,
			RetryAttachmentNote(service.MediaAttachment{Type: "document", Filename: "arquivo.pdf", URL: raw}), raw)
	}
}
```

- [ ] **Step 2: Rodar o teste e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/mediamap -run '^TestRetryAttachmentNote$' -count=1`
Expected: FAIL — a asserção da nota com URL assinada falha porque a nota atual omite `Disponível para download em: <url>`.

- [ ] **Step 3: Reportar o resultado da verificação e deixar o arquivo não commitado**

### Task 3: `internal/adapters/ai/openai/input_native_test.go` — retry nativo Chat com URL assinada

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/input_native_test.go:437` — adiciona `TestNativeRetryAttachmentNoteSignedProxyURL` após `TestNativeMultimodalMappingParts`.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeRetryAttachmentNoteSignedProxyURL$' -count=1` — expected FAIL: `retryText` ainda é `olha\n[Anexo image "foto.png" retirado nesta tentativa somente texto.]`, sem a URL assinada (Task 8 implementa). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `newNtvServer`, `ntvPNG`, `ntvProvider`, `mediaSrv.url` (existentes em `input_native_test.go`), `p.nativeMessages(ctx, req) (first, retry []ChatMessage, sent int, err error)` (existente em `openai/input_native.go:35`), `service.CompletionRequest`/`Message`/`MediaAttachment`.
- Produces: `TestNativeRetryAttachmentNoteSignedProxyURL` — fluxo de retry do Chat Completions nativo com URL assinada do proxy.

- [ ] **Step 1: Adicionar o teste após `TestNativeMultimodalMappingParts` em `internal/adapters/ai/openai/input_native_test.go`**

```go
// TestNativeRetryAttachmentNoteSignedProxyURL pins the native Chat retry note:
// a signed media-proxy URL is appended to the note and the retry stays a single
// line per note.
func TestNativeRetryAttachmentNoteSignedProxyURL(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/api/v1/media/attachments/t/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, true)
	signed := mediaSrv.url("/api/v1/media/attachments/t/foto.png?exp=1700000000&sig=deadbeef")
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role: "user", Content: "olha",
		Attachments: []service.MediaAttachment{{
			Type: "image", MimeType: "image/png", Filename: "foto.png", URL: signed,
		}},
	}}}

	first, retry, sent, err := p.nativeMessages(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, sent)
	require.Len(t, first, 1)
	require.Len(t, retry, 1)
	retryText, ok := retry[0].Content.(string)
	require.True(t, ok, "retry é content string: %T", retry[0].Content)
	assert.Equal(t,
		"olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto. Disponível para download em: "+signed+"]",
		retryText)
	assert.Equal(t, 1, mediaSrv.getsTotal(), "um GET no total, nenhum no retry")
}
```

- [ ] **Step 2: Rodar o teste e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeRetryAttachmentNoteSignedProxyURL$' -count=1`
Expected: FAIL — `retryText` sem `Disponível para download em: <url assinada>`.

- [ ] **Step 3: Reportar o resultado da verificação e deixar o arquivo não commitado**

### Task 4: `internal/adapters/ai/openai/request_body_test.go` — retry custom Chat e Responses com URL assinada

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/request_body_test.go:737` — adiciona `TestRetryAttachmentNoteSignedProxyURL` ao final.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestRetryAttachmentNoteSignedProxyURL$' -count=1` — expected FAIL nos dois subtests (`chat` e `responses`): a nota de retirada ainda sai sem `Disponível para download em:` (Task 8 implementa). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `newV6RBServer`, `v6rbProvider`, `v6rbStyles`, `v6rbPNGPayload`, `v6rbModel`, `v6rbQuestion`, `v6rbDecode`, `v6rbContentText`, `v6rbLineCount` (existentes em `request_body_test.go`), `p.mapMessages(ctx, req, responses)` (existente em `openai/request_body.go:32`), `requestBody(msgs, model, maxTokens, temperature, responses, retry)` (existente em `openai/request_body.go:101`).
- Produces: `TestRetryAttachmentNoteSignedProxyURL` — fluxo de retry dos dois estilos custom (Chat Completions e Responses) com URL assinada presente e URL durável omitida.

- [ ] **Step 1: Adicionar o teste ao final de `internal/adapters/ai/openai/request_body_test.go`**

```go
// TestRetryAttachmentNoteSignedProxyURL pins the retry note of both custom
// styles: a signed media-proxy URL is appended to the note, while an unsigned
// proxy URL of another sent attachment stays out of the retry text.
func TestRetryAttachmentNoteSignedProxyURL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)

	for _, style := range v6rbStyles {
		t.Run(style.name, func(t *testing.T) {
			srv := newV6RBServer(t, map[string][]byte{
				"/api/v1/media/attachments/t/foto.png": v6rbPNGPayload,
				"/api/v1/media/attachments/t/doc.pdf":  []byte("%PDF-1.4\nv6rb-pdf\n"),
			})
			signed := srv.url("/api/v1/media/attachments/t/foto.png?exp=1700000000&sig=deadbeef")
			durable := srv.url("/api/v1/media/attachments/t/doc.pdf")
			p := v6rbProvider(srv.baseURL())
			req := &service.CompletionRequest{Messages: []service.Message{{
				Role: "user", Content: v6rbQuestion,
				Attachments: []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: signed},
					{Type: "document", MimeType: "application/pdf", Filename: "doc.pdf", URL: durable},
				},
			}}}

			msgs, count, err := p.mapMessages(ctx, req, style.responses)
			require.NoError(t, err)
			assert.Equal(t, 2, count)

			retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
			require.NoError(t, err)
			retryText := v6rbContentText(t, v6rbDecode(t, retry).contents[0])
			assert.Equal(t, 3, v6rbLineCount(retryText), "texto + duas notas, cada uma numa linha")
			assert.Contains(t, retryText,
				`[Anexo image "foto.png" retirado nesta tentativa somente texto. Disponível para download em: `+signed+`]`)
			assert.Contains(t, retryText,
				`[Anexo document "doc.pdf" retirado nesta tentativa somente texto.]`)
			assert.NotContains(t, retryText, durable, "URL durável sem assinatura fica fora da nota")
			assert.NotContains(t, string(retry), "data:", "retry texto-only não leva mídia inline")
		})
	}
}
```

- [ ] **Step 2: Rodar o teste e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/openai -run '^TestRetryAttachmentNoteSignedProxyURL$' -count=1`
Expected: FAIL nos subtests `chat` e `responses` — a nota de retirada não contém a URL assinada.

- [ ] **Step 3: Reportar o resultado da verificação e deixar o arquivo não commitado**

### Task 5: `cmd/server/multimodal_noncustom_integration_test.go` — retry de integração com URL assinada

**Depends on:** []

**Files:**
- Modify: `cmd/server/multimodal_noncustom_integration_test.go:282-290` — atualiza as asserções do conteúdo do retry em `checkRetry`.

**Verify:** `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1` — expected FAIL nos subtests `retry_failed_escalation_does_not_leak` e `legacy_retry_failed_escalation_does_not_leak`: a nota de retirada não contém `Disponível para download em: <url assinada>` (Task 8 implementa). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `f.mediaURL`, `f.tenant`, `posts[1]` (existentes em `checkRetry`), `strings` já importado.
- Produces: `checkRetry` atualizado: a nota de retirada (uma linha) contém a URL assinada do proxy; `data:` e base64 continuam ausentes; o resultado de escalonamento (linhas 273-277) continua sem URL, `sig=` ou `https://`.

- [ ] **Step 1: Substituir as linhas 282-290 de `cmd/server/multimodal_noncustom_integration_test.go`**

Old:

```go
		var retry struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.Unmarshal([]byte(posts[1]), &retry))
		require.NotEmpty(t, retry.Messages)
		assert.Contains(t, retry.Messages[len(retry.Messages)-1].Content, "retirado nesta tentativa somente texto")
		assert.NotContains(t, posts[1], f.mediaURL)
		assert.NotContains(t, posts[1], "data:")
		assert.NotContains(t, posts[1], base64.StdEncoding.EncodeToString(v7intPNG))
```

New:

```go
		var retry struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.Unmarshal([]byte(posts[1]), &retry))
		require.NotEmpty(t, retry.Messages)
		retryContent := retry.Messages[len(retry.Messages)-1].Content
		assert.Contains(t, retryContent, "retirado nesta tentativa somente texto")
		var retryNote string
		for _, line := range strings.Split(retryContent, "\n") {
			if strings.HasPrefix(line, `[Anexo image "a.png" retirado nesta tentativa somente texto.`) {
				retryNote = line
			}
		}
		require.NotEmpty(t, retryNote, "nota de retirada numa única linha")
		assert.Contains(t, retryNote, "Disponível para download em: "+f.mediaURL+"/api/v1/media/attachments/"+f.tenant+"/in.png?exp=")
		assert.Contains(t, retryNote, "&sig=")
		assert.True(t, strings.HasSuffix(retryNote, "]"), "URL assinada fecha a nota: %q", retryNote)
		assert.NotContains(t, posts[1], "data:")
		assert.NotContains(t, posts[1], base64.StdEncoding.EncodeToString(v7intPNG))
```

- [ ] **Step 2: Rodar o teste e registrar o baseline vermelho**

Run: `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1`
Expected: FAIL — `retryNote` sem `Disponível para download em: <url assinada>` nos dois subtests de retry.

- [ ] **Step 3: Reportar o resultado da verificação e deixar o arquivo não commitado**

### Task 6: `internal/adapters/ai/mediamap/degrade_test.go` — regressão de `AttachmentNote` sem URL

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/mediamap/degrade_test.go:86-87` — adiciona asserção de URL assinada do proxy em `TestAttachmentNote`.

**Verify:** `go test ./internal/adapters/ai/mediamap -run '^TestAttachmentNote$' -count=1` — expected PASS já no baseline: `AttachmentNote` nunca usa `att.URL` (a Task 8 não toca essa função). A asserção é o deliverable de regressão.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `AttachmentNote(att service.MediaAttachment, reason string) string`, `ReasonFetchFailed` (existentes em `mediamap/degrade.go`).
- Produces: regressão em `TestAttachmentNote` de que a URL assinada do proxy não entra na nota de degradação local.

- [ ] **Step 1: Adicionar o caso de URL assinada do proxy em `TestAttachmentNote` (antes do fechamento da função, linha 87)**

```go
	signedProxy := service.MediaAttachment{
		Type:     "image",
		MimeType: "image/png",
		Filename: "foto.png",
		URL:      "https://api.test/api/v1/media/attachments/tenant-1/foto.png?exp=1700000000&sig=deadbeef",
	}
	proxyNote := AttachmentNote(signedProxy, ReasonFetchFailed)
	assert.Equal(t, `[Anexo image "foto.png" não enviado ao modelo: falha ao obter o arquivo.]`, proxyNote,
		"nota de degradação local continua sem URL mesmo com URL assinada do proxy")
```

- [ ] **Step 2: Rodar o teste e registrar o baseline verde**

Run: `go test ./internal/adapters/ai/mediamap -run '^TestAttachmentNote$' -count=1`
Expected: PASS (regressão já garantida pela implementação atual; a Task 8 não altera `AttachmentNote`).

- [ ] **Step 3: Reportar o resultado da verificação e deixar o arquivo não commitado**

## Phase 2: Helper de validação

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 7: `internal/media/urls.go` — `IsSignedProxyURL`

**Depends on:** [1]

**Files:**
- Modify: `internal/media/urls.go:54` — adiciona `IsSignedProxyURL` após `ScopedInputURL`.

**Verify:** `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1` — expected PASS (fecha o vermelho da Task 1).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `storage.MediaKeyFromURL(raw string) (string, bool)` (existente em `internal/infrastructure/storage/mediasign.go:126`), `net/url.Parse`, `url.Values.Get`; imports `net/url` e `internal/infrastructure/storage` já presentes em `urls.go`.
- Produces: `media.IsSignedProxyURL(raw string) bool` — true somente quando `storage.MediaKeyFromURL(raw)` aceita a chave e a query tem `exp` e `sig` não vazios. A Task 8 consome essa função.

- [ ] **Step 1: Rodar o teste e registrar o baseline vermelho herdado da Task 1**

Run: `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1`
Expected: FAIL to build com `undefined: IsSignedProxyURL`.

- [ ] **Step 2: Adicionar o helper ao final de `internal/media/urls.go`**

```go
// IsSignedProxyURL reports whether raw is a media-proxy URL carrying a signed
// query (non-empty exp and sig). Unsigned durable URLs, foreign URLs, data
// URLs and partial-query URLs are rejected.
func IsSignedProxyURL(raw string) bool {
	if _, ok := storage.MediaKeyFromURL(raw); !ok {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	q := u.Query()
	return q.Get("exp") != "" && q.Get("sig") != ""
}
```

- [ ] **Step 3: Rodar o mesmo teste e ver passar**

Run: `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1`
Expected: PASS

- [ ] **Step 4: Reportar o resultado da verificação e deixar o arquivo não commitado**

## Phase 3: Nota do retry

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 8: `internal/adapters/ai/mediamap/prepare.go` — `RetryAttachmentNote` com URL assinada

**Depends on:** [2, 3, 4, 5, 7] — testes vermelhos das Tasks 2–5 e helper da Task 7.

**Files:**
- Modify: `internal/adapters/ai/mediamap/prepare.go:167-181` — `RetryAttachmentNote` e docstring.

**Verify:**
- `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1` — expected PASS.
- `go test ./internal/adapters/ai/mediamap -run '^(TestRetryAttachmentNote|TestAttachmentNote|TestLogAttachmentDegraded)$' -count=1` — expected PASS.
- `go test ./internal/adapters/ai/openai -run '^(TestNativeRetryAttachmentNoteSignedProxyURL|TestRetryAttachmentNoteSignedProxyURL)$' -count=1` — expected PASS.
- `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1` — expected PASS.
- `go test ./internal/adapters/ai/anthropic ./internal/adapters/ai/openrouter ./internal/adapters/ai/opencode ./internal/adapters/ai/ollama -run 'Retry' -count=1` — expected PASS (callers existentes com URLs sem assinatura mantêm a nota atual).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `media.IsSignedProxyURL(raw string) bool` (Task 7), `media.SafeFilename` (existente em `internal/media/filename.go:9`), `InputKind(att)` (existente em `mediamap/degrade.go:31`), `service.MediaAttachment`.
- Produces: `RetryAttachmentNote(att service.MediaAttachment) string` — mesma assinatura; anexa ` Disponível para download em: <att.URL>` antes de `]` somente quando `media.IsSignedProxyURL(att.URL)` é true.

- [ ] **Step 1: Rodar os testes e registrar o baseline vermelho**

Run: `go test ./internal/adapters/ai/mediamap -run '^TestRetryAttachmentNote$' -count=1`
Expected: FAIL — a nota com URL assinada sai sem `Disponível para download em:`.
Run: `go test ./internal/adapters/ai/openai -run '^(TestNativeRetryAttachmentNoteSignedProxyURL|TestRetryAttachmentNoteSignedProxyURL)$' -count=1`
Expected: FAIL — retry sem a URL assinada na nota.
Run: `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1`
Expected: FAIL — `retryNote` sem `Disponível para download em: <url assinada>`.

- [ ] **Step 2: Substituir `RetryAttachmentNote` em `internal/adapters/ai/mediamap/prepare.go`**

```go
// RetryAttachmentNote builds the note appended for one sent attachment on the
// text-only retry (R5): it identifies the attachment by safe kind and
// sanitized filename and appends its signed media-proxy download URL when
// present (R9 revision: the attachment's own signed URL is allowed; id and
// byte count stay forbidden and logs never carry URLs). It is a single line so
// the retry text keeps one note per line.
func RetryAttachmentNote(att service.MediaAttachment) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = "anexo"
	}
	kind := InputKind(att)
	if kind == "" {
		kind = "desconhecido"
	}
	note := fmt.Sprintf("[Anexo %s %q retirado nesta tentativa somente texto.", kind, name)
	if media.IsSignedProxyURL(att.URL) {
		note += " Disponível para download em: " + att.URL
	}
	return note + "]"
}
```

- [ ] **Step 3: Rodar todas as verificações e ver passar**

Run: `go test ./internal/media -run '^TestIsSignedProxyURL$' -count=1`
Expected: PASS
Run: `go test ./internal/adapters/ai/mediamap -run '^(TestRetryAttachmentNote|TestAttachmentNote|TestLogAttachmentDegraded)$' -count=1`
Expected: PASS
Run: `go test ./internal/adapters/ai/openai -run '^(TestNativeRetryAttachmentNoteSignedProxyURL|TestRetryAttachmentNoteSignedProxyURL)$' -count=1`
Expected: PASS
Run: `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1`
Expected: PASS
Run: `go test ./internal/adapters/ai/anthropic ./internal/adapters/ai/openrouter ./internal/adapters/ai/opencode ./internal/adapters/ai/ollama -run 'Retry' -count=1`
Expected: PASS

- [ ] **Step 4: Reportar o resultado da verificação e deixar o arquivo não commitado**
