# Inferência de IA multimodal — Implementation Plan (reescrito)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir que bots com provedor `custom` enviem múltiplos anexos ao endpoint de inferência via Chat Completions ou Responses e recebam respostas com múltiplos anexos, com degradação visível, retry texto-only em rejeição 4xx, ciclo de vida correto dos objetos e entrega outbound pelo pipeline existente.

**Architecture:** `internal/media` concentra download, escopo de URL, filename, MIME e limites de data URL. `custombody` e `openai` validam e extraem mídia por item, com retry e slot cancelável. O use case separa entrada, geração, persistência, limpeza, auditoria e projeção HTTP. Apenas `bot.response` recebe workers concorrentes; cada worker livre busca uma mensagem e respeita a exclusão por tenant e conversa na inscrição local. Análise e escalonamento continuam seriais.

**Tech Stack:** Go 1.26 (`go.mod:3`), OpenAI Chat Completions/Responses API, NATS JetStream, `plugin.ChannelCapabilities`, `storagelib.Client`/`storage.MediaSigner`, `mimetype.Detect`, `egress.Policy`, `zap`.

## Global Constraints

- **Gate da issue #16 (Task 1):** nenhuma outra task pode iniciar antes do Task 1. O gate exige merge da `feat/bot-custom-api-style` em `main` (SHA de merge em `origin/main`, não usar o tip local `ff14f2e` como substituto), `git fetch origin main`, `git rebase $base`, checagem de ancestralidade do SHA, revalidação dos contratos no `HEAD` pós-rebase (`BotConfig.EffectiveCustomAPIStyle`, `openai.Client.CreateResponse`, `ResponsesRequest`, `ResponsesResponse`, `ValidateResponses`, `postCustomWithScan`, campo `customAPIStyle string` do `Provider`, `ResponsesMinOutputTokens`, `ScanJSON`, `ScanLegacyJSON`), `go build ./...`, `go test ./...` e preservação/restauração dos docs não commitados antes do rebase. Sem stub nem duplicação de contratos da #16.
- **Um arquivo por task:** cada task cria, modifica ou deleta exatamente um arquivo (ou é gate sem arquivo). Tests novos são task própria e, sempre que o arquivo compila, o teste vermelho é commitado antes da implementação correspondente; quando o teste referencia símbolo novo (compile-red), a task de implementação imediatamente dependente fecha o vermelho antes de qualquer outra task do mesmo pacote de teste. Commits são feitos somente pelo controller, apenas com o arquivo da task.
- **Fases:** fases são níveis calculados (`fase = 1 + max(fase das dep(s))`); headers de fase não bloqueiam nada. Cada task é despachada por um subagent assim que suas `Depends on:` estão aprovadas e commitadas e seu arquivo está livre.
- **Provedor:** apenas bots com `Provider == entity.AIProviderCustom` encaminham anexos. Demais provedores registram log `ai_attachment_not_forwarded_non_custom` e seguem texto-only. `CustomEndpoint == false` nunca mapeia anexos.
- **Estilos:** Chat Completions (`POST {baseURL}/chat/completions`) e Responses (`POST {baseURL}/responses`), selecionados por `BotConfig.custom_api_style` / `EffectiveCustomAPIStyle()`. Payload texto-only (sem anexos) continua **byte a byte idêntico** ao atual nos dois estilos custom e nos provedores nativos (OpenAI nativo/OpenRouter).
- **Mensagem atual:** só a mensagem que disparou a inferência carrega anexos; o histórico é texto puro. `MessageRepository.FindByID` carrega anexos em ordem; só são usados se `message.ConversationID == conversation.ID`. Ausência (`MESSAGE_NOT_FOUND`/nil) e vínculo inválido degradam com logs distintos; erro operacional é propagado. Antes de assinar, autorizar origem e chave (`attachments/<tenantID>/...` ou `inbound/<tipo>/<canal>/...`) via `media.ScopedInputURL`; URL local `/uploads/media/` vira o proxy equivalente. `promptData` guarda URL durável sem assinatura; a requisição à IA leva cópia assinada.
- **Degradação visível (entrada):** tipo/MIME não suportado, URL inválida/fora do escopo, falha de download, arquivo vazio ou tamanho acima do teto nunca silenciosos; nota textual por motivo no prompt + log `ai_attachment_degraded` com `message_id`, `conversation_id`, `attachment_id`, `type` e `reason` (nunca URL/bytes/credencial). Com todos os anexos degradados e sem texto, a mensagem é enviada com as notas. Partes por URL (imagem nos dois estilos, documento no Responses) aplicam 64 MiB ao `SizeBytes` conhecido sem baixar; tamanho 0/ausente é enviado e o provedor decide — 4xx cai no retry texto-only único com nota por parte removida.
- **Retry texto-only:** se ao menos uma parte de anexo foi montada (`mediaParts > 0`) e o endpoint custom retorna HTTP 4xx, refazer **uma vez** no mesmo endpoint/estilo sem partes de anexo, preservando modelo, histórico, texto e notas anteriores e acrescentando uma nota por parte retirada. Falha no retry propaga erro. Sem retry para transporte, 5xx, validação em HTTP 200 ou 4xx sem mídia enviada. Log `ai_multimodal_retry_text_only`. `APIStatusError` carrega só o status (`API error (<status>)`), nunca corpo/credencial.
- **Validação/extração de saída unificadas:** bytes inline só são válidos com MIME concreto detectável (`media.ResolveInlineMIME` / `media.DetectMIME`, genérico/octeto é inválido); a mesma decisão vale para aceitação (`ValidateResponsesAndMedia`) e extração (Chat/Responses). Itens inválidos são descartados individualmente com motivo (`invalid_part`, `invalid_media`, `undetectable_mime`), sem invalidar válidos; alternativas de campo/URL são tentadas até uma válida; no Chat o array é decodificado por item; Responses lê `video_url`. `ValidateResponses` delega a `ValidateResponsesAndMedia`; sem TEXT nem mídia válida (ou só mídia inválida) retorna `ErrInvalidResponse`; mantêm-se `failed`/`error`, `text` ausente/null, `incomplete` válido e scan de credencial.
- **Tetos e orçamentos:** 64 MiB binários por mídia e agregado inline por direção; 50 MiB por data URL de `audio_url` em Responses (`media.ResponsesAudioMaxBytes`, verificado sobre a URL codificada antes do decode); 88 MiB de corpo JSON inteiro por direção somente nas completions custom (inclusive entrada texto-only); demais usos do helper custom mantêm 4 MiB; OpenRouter mantém 8 MiB; OpenAI nativo mantém `io.ReadAll`. `FitsBase64` confere tamanho decodificado (padding incluído) antes de decodificar; `ParseBase64DataURL` lê metadados por busca direta (sem `Split` proporcional a separadores). Scanner de completion limitado a 32.768 tokens JSON além do limite de profundidade; duplicidade só exigida quando `strict || apiKey != ""` para preservar Chat tokenless legado. Provisionar ≥512 MiB de heap transitório; estimativa, não limite de RSS; medir em staging.
- **Concorrência e prazo total:** um slot por processo para completion custom e outro para geração custom. Toda espera é cancelável; liberar em qualquer saída. `SubscribeBotResponse` limita a 50 s desde a entrega (`AckWait` 60 s), incluindo espera pela conversa e envio. Até `MaxAckPending` workers; excedente no servidor. Geração custom de até 45 s, com reserva de `min(5 s, restante/2)` no contexto pai. As exclusões compartilham até 3 s, com corte antes dos 2/5 finais da reserva. Finalização prioriza auditoria, registra `ai_response_audit_failed` em falha e preserva o último quinto para envio. Operações de storage que ignoram `ctx` (`LocalClient`) são aguardadas com limite (o `Execute` deixa de esperar em `ctx.Done()`/no cutoff da limpeza); upload abandonado que conclua com sucesso depois do retorno é removido em contexto próprio limitado a 3 s. Sucesso do handler do consumer de resposta é sempre ACKado; só entrega interrompida em shutdown fica sem ACK para redelivery.
- **Ciclo de vida de saída:** resultado com `ShouldEscalate == true` não processa, não baixa, não valida, não persiste nem referencia anexos de saída (nenhum objeto órfão no fluxo NATS nem no HTTP). Resultado não escalado: resolver bytes (`Data` ou URL com egresso da IA), aplicar `media.ValidateOutputMedia` (MIME detectado vs declarado + allowlist não ativa: PNG/JPEG/GIF/WebP; WAV/MP3/MP4/OGG/WebM áudio; MP4/WebM/QuickTime vídeo; texto puro — rejeita HTML/SVG/PDF/desconhecido), sanitizar filename (`media.SafeFilename`; fallback `<tipo>-<n>.<ext>`), pré-validar capability + `BodyBytes` do primeiro restante com o texto+notas final, subir somente aprovados para `attachments/<tenantID>/ai/<uuid><ext>` e usar URL durável de proxy (mesmo para `LocalClient`). Toda falha gera log (`ai_output_attachment_skipped`/`ai_output_attachment_rejected` com motivo sanitizado) e nota `[Anexo "<filename>" não enviado: <motivo> no canal <ChannelDisplayName>.]`; objeto já gravado que precise ser descartado é removido; revalidação do primeiro restante após nova nota/corpo (inclusive na nota de deadline de geração, antes da auditoria) removendo o objeto descartado. Anexos aceitos compõem `GenerateAIResponseOutput.Attachments` (URL durável), referenciados em `promptData["output_attachments"]` (sem `Data`) e entregues pelo pipeline outbound (NATS) ou devolvidos assinados por `HTTPOutput` em `POST /ai/generate` (URL durável preservada no output/auditoria).
- **Segurança de filename:** `filename` vindo do provedor/URL é metadado não confiável; `media.SafeFilename` substitui CR/LF/controles C0/C1, aspas, `;`, `/` e `\` por `_`, limita a 120 runas e devolve `""` quando vazio/`.`/`..`; aplicado na extração do adapter, no use case antes de persistir/encaminhar e no sender de email sobre nomes derivados de fallback/URL antes dos cabeçalhos MIME.
- **Logs:** nunca incluem URLs, corpos de erro brutos de fetch, bytes ou credenciais. Anexos de entrada usam `attachment_id` real; logs de saída (`ai_output_attachment_skipped`/`ai_output_attachment_rejected`) usam `message_id`, `conversation_id`, `channel_type`, `attachment_index`, `reason`, `type` e `mime_type` normalizados quando conhecidos (metadados brutos, parâmetros, controles e query nunca são logados). Exceção: se toda a resposta for rejeitada no adapter (T74/T75), `ai_output_attachment_skipped` registra IDs, índice e motivo, sem `channel_type`, indisponível nessa camada.
- **Wiring explícito:** `SetMultimodalDeps` obrigatório no servidor retorna erro sem `messageRepo` e `Execute` falha fechado para custom com `MessageID` sem configuração. Construtor de `GenerateAIResponseUseCase` preservado. `POST /ai/generate` continua exigindo `content`; entrada só de anexos é exercitada no callback NATS.

---


---

## Phase 1: Nível 1 do grafo

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent each, dispatched as they become available.

### Task 1: Gate — issue #16 em `main`, rebase e revalidação de contratos

**Depends on:** []

**Files:**
- Nenhum arquivo de código (operação de branch/rebase; não commitar).

**Verify:** rodar o script abaixo no worktree da issue 17; Expected: exit 0, com `$sha16`/`$base` registrados, contratos encontrados no `HEAD`, docs preservados, `go build ./...` e `go test ./...` verdes. Se a #16 não estiver mergeada em `origin/main`, o gate falha e nenhuma outra task pode ser despachada.

**Commit (controller only):** sem commit. Registrar `$sha16`, `$base`, saída dos contratos/build/suíte e confirmar que `plano-ai-multimodal-attachments.md` e `spec-ai-multimodal-attachments.md` voltaram ao worktree antes de apagar o backup.

**Interfaces:**
- Consumes: merge da `feat/bot-custom-api-style` em `origin/main`; Go 1.26 (`go.mod`).
- Produces: `HEAD` da branch `feat/ai-multimodal-attachments` rebasado sobre o merge verificado da #16, com docs não commitados restaurados e contratos validados no `HEAD` pós-rebase (`EffectiveCustomAPIStyle`, `CreateResponse`, `ResponsesRequest`, `ResponsesResponse`, `ValidateResponses`, `postCustomWithScan`, `customAPIStyle string`, `ResponsesMinOutputTokens`, `ScanLegacyJSON`, `ScanJSON`).

- [ ] **Step 1: Executar o gate no worktree da issue 17**

```powershell
$sha16 = gh pr list --state merged --base main --head feat/bot-custom-api-style --json mergeCommit --jq '.[0].mergeCommit.oid'
if ($LASTEXITCODE -ne 0 -or $sha16 -notmatch '^[a-f0-9]{40}$') { throw 'Gate bloqueado: merge da #16 ausente' }
if ((git branch --show-current) -ne 'feat/ai-multimodal-attachments') { throw 'Worktree errado' }
$goVersion = (go version)
if ($goVersion -notmatch 'go1\.26(\.|\s|$)') { throw "Go 1.26 esperado (go.mod), encontrado: $goVersion" }
git fetch origin main
if ($LASTEXITCODE -ne 0) { throw 'fetch falhou' }
$base = git rev-parse origin/main
git merge-base --is-ancestor $sha16 $base
if ($LASTEXITCODE -ne 0) { throw 'Merge da #16 não está em origin/main' }
$hasChanges = [bool](git status --porcelain)
$backup = $null
if ($hasChanges) {
    git stash push -u -m 'issue-17: preservar plano e spec antes do rebase'
    if ($LASTEXITCODE -ne 0) { throw 'stash falhou' }
    $backup = git rev-parse 'stash@{0}'
}
git rebase $base
if ($LASTEXITCODE -ne 0) { throw 'Resolva ou aborte o rebase antes de restaurar o stash' }
git merge-base --is-ancestor $sha16 HEAD
if ($LASTEXITCODE -ne 0) { throw 'HEAD sem o merge verificado' }
$contracts = @(
    'func (c BotConfig) EffectiveCustomAPIStyle() string',
    'func (c *Client) CreateResponse(',
    'type ResponsesRequest struct',
    'type ResponsesResponse struct',
    'func ValidateResponses(resp *ResponsesResponse, apiKey string) error',
    'func (c *Client) postCustomWithScan(ctx context.Context, path string, body []byte, result any, strictScan bool) error',
    'customAPIStyle string',
    'ResponsesMinOutputTokens',
    'func ScanLegacyJSON(',
    'func ScanJSON('
)
foreach ($contract in $contracts) {
    git grep -n -F $contract HEAD -- internal/domain/entity/bot.go internal/adapters/ai/openai internal/adapters/ai/custombody
    if ($LASTEXITCODE -ne 0) { throw "Contrato pós-rebase ausente: $contract" }
}
git grep -n -F 'go 1.26' HEAD -- go.mod
if ($LASTEXITCODE -ne 0) { throw 'go.mod sem Go 1.26 no HEAD' }
if ($hasChanges) {
    git stash apply $backup
    if ($LASTEXITCODE -ne 0) { throw "Resolva a restauração; backup preservado: $backup" }
    if (-not (Test-Path 'docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-ai-multimodal-attachments.md') -or
        -not (Test-Path 'docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/spec-ai-multimodal-attachments.md')) {
        throw 'Docs não commitados não foram restaurados'
    }
}
go build ./...
if ($LASTEXITCODE -ne 0) { throw 'Build de base falhou' }
go test ./...
if ($LASTEXITCODE -ne 0) { throw 'Suíte de base falhou' }
```

- [ ] **Step 2: Registrar evidência**

Registrar `$sha16`, `$base`, saída dos contratos/build/suíte e `git status --porcelain` mostrando plano e spec não commitados. Sem stub e sem rebase sobre a feature não mergeada.

---



---

## Phase 2: Nível 2 do grafo

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 5 tasks, one subagent each, dispatched as they become available.

### Task 2: Teste do contrato `MediaAttachment`

**Depends on:** [1]

**Files:**
- Create: `internal/application/service/ai_provider_attachments_test.go`

**Verify:** `go test ./internal/application/service/... -run TestMessage_WithAttachments` — Expected: FAIL [build failed] — `undefined: MediaAttachment` / `undefined: OutputAttachmentIssue`. Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (base pós-#16).
- Produces: testes que fixam as tags JSON de `service.MediaAttachment` (`id`, `type`, `mime_type`, `filename`, `url`, `size_bytes`; `Data json:"-"`), `Message.Attachments`/`CompletionResponse.Attachments` (`omitempty`), `CompletionRequest.MessageID` (`json:"-"`) e `CompletionResponse.AttachmentIssues` (`json:"-"`).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/service/ai_provider_attachments_test.go`:

```go
package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessage_WithAttachments(t *testing.T) {
	msg := Message{
		Role:    "user",
		Content: "olha isso",
		Attachments: []MediaAttachment{{
			ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: "https://cdn/a.png", SizeBytes: 100, Data: []byte{1, 2},
		}},
	}
	b, err := json.Marshal(msg)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"attachments"`)
	assert.Contains(t, string(b), `"type":"image"`)
	assert.Contains(t, string(b), `"mime_type":"image/png"`)
	assert.Contains(t, string(b), `"size_bytes":100`)
	assert.Contains(t, string(b), `"id":"att-1"`)
	assert.NotContains(t, string(b), `"data"`)

	var got Message
	require.NoError(t, json.Unmarshal(b, &got))
	msg.Attachments[0].Data = nil
	got.Attachments[0].Data = nil
	assert.Equal(t, msg, got)

	plain, err := json.Marshal(Message{Role: "user", Content: "x"})
	require.NoError(t, err)
	assert.NotContains(t, string(plain), `"attachments"`)
}

func TestCompletionResponse_WithAttachments(t *testing.T) {
	resp := CompletionResponse{
		Content:          "ok",
		Attachments:      []MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("img"), SizeBytes: 3}},
		AttachmentIssues: []OutputAttachmentIssue{{Index: 1, Reason: "invalid_media"}},
	}
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"attachments"`)
	assert.Contains(t, string(b), `"type":"image"`)
	assert.NotContains(t, string(b), `"data"`)
	assert.NotContains(t, string(b), `"AttachmentIssues"`)

	plain, err := json.Marshal(CompletionResponse{Content: "ok"})
	require.NoError(t, err)
	assert.NotContains(t, string(plain), `"attachments"`)
}

func TestCompletionRequest_MessageIDNotSerialized(t *testing.T) {
	req := CompletionRequest{Model: "m", MessageID: "msg-1", Messages: []Message{{Role: "user", Content: "hi"}}}
	b, err := json.Marshal(req)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "message_id")
	assert.NotContains(t, string(b), "msg-1")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/service/... -run TestMessage_WithAttachments -v`
Expected: FAIL [build failed] — `undefined: MediaAttachment`.

---

### Task 4: Testes do parse e limite de base64/data URL

**Depends on:** [1]

**Files:**
- Create: `internal/media/dataurl_test.go`

**Verify:** `go test ./internal/media/... -run 'TestFitsBase64|TestParseBase64DataURL'` — Expected: FAIL [build failed] — `undefined: FitsBase64` (pacote `internal/media` sem produção ainda). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1.
- Produces: testes de `FitsBase64(raw, limit)`, `DecodeBase64`, `ParseBase64DataURL(raw, limit)` cobrindo canonicalidade, padding, limite checado antes do decode (alocação transitória limitada mesmo com payload de 8 MiB e limite 4) e cabeçalho com muitos separadores sem alocação proporcional.

- [ ] **Step 1: Write the failing test**

Criar `internal/media/dataurl_test.go`:

```go
package media

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFitsBase64(t *testing.T) {
	require.True(t, FitsBase64("AAAA", 3))
	require.False(t, FitsBase64("AAAA", 2))
	require.False(t, FitsBase64("AAA", 3))
	require.False(t, FitsBase64("AA\r\nAA", 3))
	require.False(t, FitsBase64("", 3))
	require.False(t, FitsBase64("AA==", 0))
	require.True(t, FitsBase64("AA==", 1))
}

func TestParseBase64DataURL(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WAVEfmt data"))
	declared, data, ok := ParseBase64DataURL("data:audio/wav;codecs=1;base64,"+payload, 64)
	require.True(t, ok)
	require.Equal(t, "audio/wav", declared)
	require.Equal(t, []byte("RIFF\x24\x00\x00\x00WAVEfmt data"), data)

	_, _, ok = ParseBase64DataURL("data:audio/wav,raw", 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64,!!", 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64,"+payload, 4)
	require.False(t, ok)
}

func TestParseBase64DataURL_LimitBeforeDecode(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString(make([]byte, 8<<20))
	raw := "data:image/png;base64," + payload
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, ok := ParseBase64DataURL(raw, 4)
	runtime.ReadMemStats(&after)
	require.False(t, ok)
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(512<<10))
}

func TestParseBase64DataURL_ManySeparatorsNoProportionalAlloc(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WAVEfmt data"))
	raw := "data:audio/wav" + strings.Repeat(";x", 1<<20) + ";base64," + payload
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	declared, data, ok := ParseBase64DataURL(raw, 64)
	runtime.ReadMemStats(&after)
	require.True(t, ok)
	require.Equal(t, "audio/wav", declared)
	require.Equal(t, []byte("RIFF\x24\x00\x00\x00WAVEfmt data"), data)
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/media/... -run 'TestFitsBase64|TestParseBase64DataURL' -v`
Expected: FAIL [build failed] — `undefined: FitsBase64`.

---

### Task 14: Teste de sanitização de filename nos cabeçalhos MIME (email)

**Depends on:** [1]

**Files:**
- Create: `internal/adapters/email/sender_filename_test.go`

**Verify:** `go test ./internal/adapters/email/... -run TestBuildOutboundEmail_SanitizesProviderFilenameHeaders` — Expected: FAIL em runtime contra o sender atual (nome com CR/LF/aspas chega aos cabeçalhos; `Bcc`/`X-Injected` injetados e/ou `\r`/`\n`/aspas no filename). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.Message`/`outbound.Media`, `buildOutboundEmail`, `NewSESProvider`, `(*SESProvider).buildRawMessage` (existentes).
- Produces: prova de que filename explícito malicioso e filename derivado de URL percent-encoded são sanitizados no sender e não alteram cabeçalhos MIME do SES.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/email/sender_filename_test.go`:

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

	malicious := "evil\r\nBcc: injected@example.com\"\r\nX-Injected: 1.png"
	for _, tc := range []struct {
		name     string
		url      string
		filename string
	}{
		{"explicit_name", srv.URL + "/a.pdf", malicious},
		{"url_derived_name", srv.URL + "/a%0d%0aBcc:%20injected@example.com%22.png", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := &outbound.Message{
				To:      "customer@example.com",
				Content: outbound.Media{URL: tc.url, Filename: tc.filename, Caption: "see"},
			}
			em := buildOutboundEmail(context.Background(), msg)
			require.Len(t, em.Attachments, 1)
			name := em.Attachments[0].Filename
			assert.NotContains(t, name, "\r")
			assert.NotContains(t, name, "\n")
			assert.NotContains(t, name, "\"")
			assert.NotContains(t, name, "/")
			assert.NotContains(t, name, "\\")

			p, err := NewSESProvider(&Config{Provider: ProviderSES, FromEmail: "from@example.com", SESRegion: "us-east-1"})
			require.NoError(t, err)
			raw := p.buildRawMessage(em)
			for _, line := range strings.Split(raw, "\r\n") {
				assert.False(t, strings.HasPrefix(line, "Bcc:"), "injected Bcc header: %q", line)
				assert.False(t, strings.HasPrefix(line, "X-Injected:"), "injected header: %q", line)
			}
			assert.Contains(t, raw, "filename=\""+name+"\"")
		})
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/email/... -run TestBuildOutboundEmail_SanitizesProviderFilenameHeaders -v`
Expected: FAIL — `should not contain "\r"` / `should be false` para cabeçalho `Bcc:` / `X-Injected:`.

---

### Task 45: Teste dos tipos de mídia em `custombody`

**Depends on:** [1]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_media_types_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestURLValueAndFormatMIME` — Expected: FAIL [build failed] — `URLValue`/campos `Status`/`Result`/`VideoURL`/`FormatMIME` inexistentes. Red baseline desta task (compile-red no pacote `custombody`; a Task 46 fecha antes de qualquer outra task deste pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`custombody.ResponsesResponse`/`ResponsesOutputItem`/`ResponsesContentItem` da #16).
- Produces: testes de `URLValue` (string ou `{"url":...}`, forma desconhecida vira `""`), `FormatMIME` (string ou `{"type":...}`) e dos campos `Status`/`Result` em `ResponsesOutputItem` e de mídia em `ResponsesContentItem` (incluindo `VideoURL`).

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_media_types_test.go`:

```go
package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func TestURLValueAndFormatMIME(t *testing.T) {
	var part ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":{"url":"https://cdn.example/a.png"}}`), &part))
	require.Equal(t, URLValue("https://cdn.example/a.png"), part.ImageURL)

	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":{"type":"audio/wav"}}`), &part))
	require.Equal(t, "audio/wav", part.FormatMIME())

	var bad ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":123}`), &bad))
	require.Equal(t, URLValue(""), bad.ImageURL)

	var video ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}}`), &video))
	require.Equal(t, URLValue("https://cdn.example/v.mp4"), video.VideoURL)

	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":"AAAA"}`), &item))
	require.Equal(t, "completed", item.Status)
	require.NotNil(t, item.Result)
	require.Equal(t, "AAAA", *item.Result)
	_ = strPtr
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run TestURLValueAndFormatMIME -v`
Expected: FAIL [build failed] — `undefined: URLValue`, `part.VideoURL undefined`, etc.

---

### Task 83: Teste de rajada do consumidor NATS contra o `AckWait` (JetStream real)

**Depends on:** [1]

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_burst_test.go`

**Verify:** com um `nats-server` descartável (`AI_MULTIMODAL_TEST_NATS_URL`), `go test ./internal/infrastructure/nats/... -run TestAIConsumerBurst` — Expected: FAIL em runtime contra o `AIConsumer.subscribe` serial atual: só a primeira mensagem chega ao handler dentro do `AckWait` curto do teste; as demais ficam na fila local esperando o handler anterior. Sem `AI_MULTIMODAL_TEST_NATS_URL`, o teste é pulado. Red baseline desta task; Task 84 fecha imediatamente.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`AIConsumer`/`EnsureStream`/`subscribe`/`NewClient` existentes), `jetstream.Msg`/`Metadata`, `config.NATSConfig`.
- Produces: 7 mensagens para 5 workers com `AckWait: 2s`; prazo comum de 1,5 s para saturar, drenar e confirmar ACKs via `AckFloor`, metadados obrigatórios, IDs únicos e observação ≥ `AckWait`. Em cancelamento, exercita separadamente: (a) entregas concluídas com sucesso antes do retorno continuam ACKadas (mesmo com a inscrição cancelada, sem redelivery) e (b) entregas ainda incompletas que retornam erro por cancelamento ficam sem ACK e sem iniciar mensagens que ficaram no servidor.

- [ ] **Step 1: Write the failing test**

Criar `internal/infrastructure/nats/ai_consumer_burst_test.go`:

```go
package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func TestAIConsumerBurst(t *testing.T) {
	endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL")
	if endpoint == "" {
		t.Skip("AI_MULTIMODAL_TEST_NATS_URL não definido")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)
	defer client.Close()
	ai := NewAIConsumer(client)
	require.NoError(t, ai.EnsureStream(ctx))

	stream, err := client.JetStream().Stream(ctx, StreamAI)
	require.NoError(t, err)
	const capacity, burst = 5, 7
	const ackWait = 2 * time.Second
	type delivery struct {
		id string
		meta *jetstream.MsgMetadata
		err error
	}
	for _, tc := range []struct {
		name         string
		shutdownMode string // "", "incomplete" or "success"
	}{{"ack", ""}, {"cancel_incomplete", "incomplete"}, {"cancel_success_acks", "success"}} {
		t.Run(tc.name, func(t *testing.T) {
			cancelFull := tc.shutdownMode != ""
			consumeCtx, cancelConsume := context.WithCancel(ctx)
			defer cancelConsume()
			subject := SubjectBotResponse(fmt.Sprintf("burst-%d", time.Now().UnixNano()))
			cfg := ConsumerConfig{
				Stream: StreamAI, Name: ConsumerAIResponder, FilterSubject: subject,
				MaxDeliver: 3, AckWait: ackWait, MaxAckPending: capacity,
			}
			release := make(chan struct{})
			started := make(chan delivery, 3*burst)
			finished := make(chan struct{}, 3*burst)
			require.NoError(t, ai.subscribe(consumeCtx, cfg, func(msg jetstream.Msg) error {
				meta, err := msg.Metadata()
				var req BotResponseRequest
				if decodeErr := json.Unmarshal(msg.Data(), &req); err == nil {
					err = decodeErr
				}
				started <- delivery{req.MessageID, meta, err}
				defer func() { finished <- struct{}{} }()
				select {
				case <-consumeCtx.Done():
					if tc.shutdownMode == "success" {
						// The callback already published the outbound and
						// returns success after the subscription was canceled.
						return nil
					}
					return consumeCtx.Err()
				case <-release:
					return err
				}
			}))
			t.Cleanup(func() {
				cancelConsume()
				require.NoError(t, stream.DeleteConsumer(ctx, cfg.Name))
				// Cancellation deliberately leaves unacknowledged test messages.
				require.NoError(t, stream.Purge(ctx, jetstream.WithPurgeSubject(subject)))
			})
			consumer, err := stream.Consumer(ctx, cfg.Name)
			require.NoError(t, err)

			// One clock from before first publish, for admission and confirmed ACKs.
			budget, cancelBudget := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancelBudget()
			var last uint64
			want := map[string]bool{}
			for i := 0; i < burst; i++ {
				id := fmt.Sprintf("m-%d", i)
				want[id] = true
				payload, err := json.Marshal(BotResponseRequest{MessageID: id})
				require.NoError(t, err)
				ack, err := client.JetStream().Publish(budget, subject, payload)
				require.NoError(t, err)
				last = ack.Sequence
			}
			waitStarted := func(n int) {
				t.Helper()
				for i := 0; i < n; i++ {
					select {
					case d := <-started:
						require.NoError(t, d.err)
						require.NotNil(t, d.meta)
						require.Equal(t, uint64(1), d.meta.NumDelivered)
						require.True(t, want[d.id], "unexpected or duplicate ID %s", d.id)
						delete(want, d.id)
					case <-budget.Done():
						t.Fatal("handlers did not start within the common AckWait budget")
					}
				}
			}
			waitStarted(capacity)
			info, err := consumer.Info(budget)
			require.NoError(t, err)
			require.Equal(t, capacity, info.NumAckPending)
			require.Equal(t, uint64(burst-capacity), info.NumPending, "overflow stays on the server")

			if cancelFull {
				cancelConsume()
				for i := 0; i < capacity; i++ {
					select {
					case <-finished:
					case <-budget.Done():
						t.Fatal("in-flight handler did not stop on cancellation")
					}
				}
				if tc.shutdownMode == "success" {
					tick := time.NewTicker(10 * time.Millisecond)
					defer tick.Stop()
					for {
						info, err = consumer.Info(budget)
						require.NoError(t, err)
						if info.AckFloor.Consumer == capacity &&
							info.NumAckPending == 0 && info.NumPending == burst-capacity {
							break
						}
						select {
						case <-tick.C:
						case <-budget.Done():
							t.Fatal("successful completed deliveries must be ACKed even on shutdown")
						}
					}
				}
			} else {
				close(release)
				waitStarted(burst - capacity)
				tick := time.NewTicker(10 * time.Millisecond)
				defer tick.Stop()
				for {
					info, err = consumer.Info(budget)
					require.NoError(t, err)
					if info.AckFloor.Stream == last && info.AckFloor.Consumer == burst &&
						info.NumAckPending == 0 && info.NumPending == 0 {
						break
					}
					select {
					case <-tick.C:
					case <-budget.Done():
						t.Fatal("JetStream did not confirm all ACKs within budget")
					}
				}
			}
			select {
			case d := <-started:
				t.Fatalf("unexpected handler invocation: %+v", d)
			case <-time.After(ackWait + 100*time.Millisecond):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			info, err = consumer.Info(ctx)
			require.NoError(t, err)
			require.Zero(t, info.NumRedelivered)
			switch tc.shutdownMode {
			case "incomplete":
				// Still unfinished when shutdown hit: un-acked for redelivery.
				require.Zero(t, info.AckFloor.Consumer)
			case "success":
				// Completed with success before shutdown took the worker down:
				// confirmed ACK, no redelivery and overflow left on the server.
				require.Equal(t, uint64(capacity), info.AckFloor.Consumer)
				require.Equal(t, uint64(capacity), info.Delivered.Consumer)
				require.Equal(t, uint64(burst-capacity), info.NumPending)
			default:
				require.Equal(t, uint64(burst), info.Delivered.Consumer)
			}
		})
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Subir o JetStream descartável em outro terminal (`nats-server -js -p 14223 -sd (Join-Path $env:TEMP ("ai-nats-burst-" + [guid]::NewGuid()))`) e rodar:

```powershell
$env:AI_MULTIMODAL_TEST_NATS_URL = 'nats://127.0.0.1:14223'
try {
    go test ./internal/infrastructure/nats/... -run TestAIConsumerBurst -count=1 -v
} finally {
    Remove-Item Env:AI_MULTIMODAL_TEST_NATS_URL
}
```

Expected: FAIL em runtime — o consumidor serial só inicia o primeiro handler até o prazo comum de 1,5 s (`AckWait`: 2 s).

---



---

## Phase 3: Nível 3 do grafo

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 3: Implementar contrato `MediaAttachment`

**Depends on:** [2]

**Files:**
- Modify: `internal/application/service/ai_provider.go` — adicionar `MediaAttachment`, `OutputAttachmentIssue`, `Message.Attachments`, `CompletionResponse.Attachments`/`AttachmentIssues`, `CompletionRequest.MessageID`.

**Verify:** `go test ./internal/application/service/... -run 'TestMessage_WithAttachments|TestCompletionResponse_WithAttachments|TestCompletionRequest_MessageIDNotSerialized'` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 2 (testes).
- Produces: `service.MediaAttachment{ID, Type, MimeType, Filename, URL string; Data []byte \`json:"-"\`; SizeBytes int64}`; `service.OutputAttachmentIssue{Index int; Reason string}`; `Message.Attachments`; `CompletionRequest.MessageID`; `CompletionResponse.Attachments`; `CompletionResponse.AttachmentIssues`.

- [ ] **Step 1: Write minimal implementation**

Em `internal/application/service/ai_provider.go`, substituir o bloco `Message`/`CompletionRequest`/`CompletionResponse` por:

```go
// MediaAttachment describes an input or output attachment of AI inference.
// Data is only used on output (inline bytes); input uses URL.
type MediaAttachment struct {
	ID        string `json:"id,omitempty"` // input attachment id (MessageAttachment.ID)
	Type      string `json:"type"`         // image | video | audio | document
	MimeType  string `json:"mime_type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	URL       string `json:"url,omitempty"`
	Data      []byte `json:"-"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// OutputAttachmentIssue reports an output media item discarded by structural
// validation/extraction (index is 1-based in response order).
type OutputAttachmentIssue struct {
	Index  int
	Reason string
}

// Message represents a message in the completion request
type Message struct {
	Role        string            `json:"role"` // system, user, assistant
	Content     string            `json:"content"`
	Attachments []MediaAttachment `json:"attachments,omitempty"`
}

// CompletionRequest represents a request for AI completion
type CompletionRequest struct {
	Messages     []Message      `json:"messages"`
	Model        string         `json:"model"`
	MaxTokens    int            `json:"max_tokens"`
	Temperature  float64        `json:"temperature"`
	SystemPrompt string         `json:"system_prompt,omitempty"`
	Tools        []*entity.Tool `json:"tools,omitempty"`       // Available tools for the AI
	ToolChoice   string         `json:"tool_choice,omitempty"` // auto, none, required, or specific tool name
	// MessageID correlates adapter logs with the triggering message; local only.
	MessageID string `json:"-"`

	// ConversationID is the stable id of the conversation driving this
	// completion (empty for conversation-less calls: bot test, intent/sentiment
	// analysis). Gateways that route by session (Opencode Go) consume it.
	ConversationID string `json:"conversation_id,omitempty"`
}

// CompletionResponse represents a response from AI completion
type CompletionResponse struct {
	Content          string                  `json:"content"`
	Model            string                  `json:"model"`
	TokensUsed       int                     `json:"tokens_used"`
	PromptTokens     int                     `json:"prompt_tokens"`
	CompTokens       int                     `json:"completion_tokens"`
	FinishReason     string                  `json:"finish_reason"` // stop, length, tool_calls, content_filter
	Confidence       float64                 `json:"confidence,omitempty"`
	LatencyMs        int64                   `json:"latency_ms"`
	ToolCalls        []*entity.ToolCall      `json:"tool_calls,omitempty"` // Tool calls made by the AI
	Attachments      []MediaAttachment       `json:"attachments,omitempty"`
	AttachmentIssues []OutputAttachmentIssue `json:"-"`
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/application/service/... -run 'TestMessage_WithAttachments|TestCompletionResponse_WithAttachments|TestCompletionRequest_MessageIDNotSerialized' -v`
Expected: PASS.

---

### Task 5: Implementar parse/limite de base64 e data URL

**Depends on:** [4]

**Files:**
- Create: `internal/media/dataurl.go`

**Verify:** `go test ./internal/media/... -run 'TestFitsBase64|TestParseBase64DataURL'` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 4 (testes).
- Produces: `media.MaxMediaBytes = 64 << 20`; `media.ResponsesAudioMaxBytes = 50 << 20`; `media.FitsBase64(raw string, limit int) bool`; `media.DecodeBase64(raw string, limit int) ([]byte, bool)`; `media.ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool)` — parse por `IndexByte`/sufixo `;base64` sem `Split`, limite antes do decode; `MaxMediaBytes` é criado aqui (antes da Task 48, que já depende desta task) para ser consumido por `dataurl.go`, `fetch.go`, `custombody` e pelo extrator do adapter; `ResponsesAudioMaxBytes` centraliza o teto da data URL de áudio Responses usado por `custombody` e pelo adapter OpenAI.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/media/dataurl.go`:

```go
package media

import (
	"encoding/base64"
	"strings"
)

// MaxMediaBytes caps download/base64 media (64 MiB).
const MaxMediaBytes = 64 << 20

// ResponsesAudioMaxBytes caps the encoded data URL for Responses audio
// (50 MiB), including the data: prefix and base64 payload.
const ResponsesAudioMaxBytes = 50 << 20

// FitsBase64 reports whether raw is canonical base64 (length multiple of 4 and
// no line breaks) whose decoded size is in (0, limit].
func FitsBase64(raw string, limit int) bool {
	if raw == "" || len(raw)%4 != 0 || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	size := base64.StdEncoding.DecodedLen(len(raw))
	if strings.HasSuffix(raw, "==") {
		size -= 2
	} else if strings.HasSuffix(raw, "=") {
		size--
	}
	return size > 0 && size <= limit
}

// DecodeBase64 checks the decoded size before decoding, so oversized payloads
// are rejected without allocating the decoded buffer.
func DecodeBase64(raw string, limit int) ([]byte, bool) {
	if !FitsBase64(raw, limit) {
		return nil, false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

// ParseBase64DataURL parses data:<mime>[;param...];base64,<payload> without
// splitting the metadata, so a header with many separators does not allocate
// proportionally to them. The payload limit is checked before decoding.
func ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", nil, false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return "", nil, false
	}
	meta := raw[len("data:"):comma]
	if len(meta) < len(";base64") || !strings.EqualFold(meta[len(meta)-len(";base64"):], ";base64") {
		return "", nil, false
	}
	if semi := strings.IndexByte(meta, ';'); semi > 0 {
		declared = strings.TrimSpace(meta[:semi])
	}
	data, ok = DecodeBase64(raw[comma+1:], limit)
	if !ok {
		return "", nil, false
	}
	return declared, data, true
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/media/... -run 'TestFitsBase64|TestParseBase64DataURL' -v`
Expected: PASS.

---

### Task 46: Estender tipos de mídia em `custombody`

**Depends on:** [45]

**Files:**
- Modify: `internal/adapters/ai/custombody/custombody.go` — `Status`/`Result` em `ResponsesOutputItem`; `URLValue`; campos de mídia (incluindo `VideoURL`) e `FormatMIME` em `ResponsesContentItem`; `UnmarshalJSON` de `ResponsesOutputItem` decodifica `content[]` item a item com `json.RawMessage` e isola parte de mídia malformada sem derrubar a resposta inteira (`output_text` segue estrito). Mantém `ValidateResponses` antigo nesta task.

**Verify:** `go test ./internal/adapters/ai/custombody/...` — Expected: PASS (teste de tipos + suíte existente da #16).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 45 (testes); `encoding/json` já importado.
- Produces: `ResponsesOutputItem{Type, Status string; Result *string; Content []ResponsesContentItem}` com `UnmarshalJSON` isolando cada parte de `content[]` (parte de mídia com campo de tipo errado vira `{Type: <tipo>}` sem payload, descartada individualmente; `output_text` com `text` de tipo errado continua retornando erro de decode); `URLValue` com `UnmarshalJSON` tolerante; `ResponsesContentItem{Type, Text, ImageURL, AudioURL, FileURL, VideoURL, URL, FileData, Data, Format, MimeType, Filename}` e `FormatMIME() string`.

- [ ] **Step 1: Write minimal implementation**

Em `internal/adapters/ai/custombody/custombody.go`, manter `ResponsesResponse` e substituir as definições de `ResponsesOutputItem` e `ResponsesContentItem` pelo bloco abaixo. `ResponsesResponse.UnmarshalJSON` separa os itens de `output[]` antes de decodificar `status`; `ResponsesOutputItem.UnmarshalJSON` separa as partes de `content[]`.

```go
// ResponsesOutputItem is one entry of output[]. Status/Result carry
// image_generation_call output; Content carries message parts.
type ResponsesOutputItem struct {
	Type    string                 `json:"type"`
	Status  string                 `json:"status,omitempty"`
	Result  *string                `json:"result,omitempty"`
	Content []ResponsesContentItem `json:"content"`
}

// URLValue decodes a media URL field that may be a JSON string or an object
// carrying "url" (e.g. {"url": "https://..."}). Unknown shapes are ignored
// instead of failing the whole response decode.
type URLValue string

func (v *URLValue) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*v = URLValue(s)
		return nil
	}
	var obj struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &obj); err == nil {
		*v = URLValue(obj.URL)
		return nil
	}
	*v = ""
	return nil
}

// ResponsesContentItem is one entry of output[].content[]. Text is a pointer so
// a missing key or explicit null is distinguishable from an explicit empty
// string (explicit "" is valid; missing/null is not). Media fields mirror the
// known Responses media parts; citations/annotations are never read.
type ResponsesContentItem struct {
	Type     string          `json:"type"`
	Text     *string         `json:"text"`
	ImageURL URLValue        `json:"image_url,omitempty"`
	AudioURL URLValue        `json:"audio_url,omitempty"`
	FileURL  URLValue        `json:"file_url,omitempty"`
	VideoURL URLValue        `json:"video_url,omitempty"`
	URL      URLValue        `json:"url,omitempty"`
	FileData string          `json:"file_data,omitempty"`
	Data     string          `json:"data,omitempty"`
	Format   json.RawMessage `json:"format,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	Filename string          `json:"filename,omitempty"`
}

// FormatMIME extracts a MIME from format when it is a string or {"type":...}.
func (c ResponsesContentItem) FormatMIME() string {
	if len(c.Format) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(c.Format, &s); err == nil {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(c.Format, &obj); err == nil {
		return obj.Type
	}
	return ""
}

// UnmarshalJSON isolates malformed media in output[] without weakening the
// envelope or strict decoding of message content.
func (r *ResponsesResponse) UnmarshalJSON(data []byte) error {
	type responseAlias ResponsesResponse
	var decoded responseAlias
	wire := struct {
		*responseAlias
		Output []json.RawMessage `json:"output"`
	}{responseAlias: &decoded}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	for _, raw := range wire.Output {
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			continue
		}
		var item ResponsesOutputItem
		if err := json.Unmarshal(raw, &item); err != nil {
			if err == ErrInvalidResponse {
				return err
			}
			switch probe.Type {
			case "image_generation_call":
				// Keep its type for the extractor's invalid_media issue.
				item = ResponsesOutputItem{Type: probe.Type}
			case "message":
				return err
			default:
				continue
			}
		}
		decoded.Output = append(decoded.Output, item)
	}
	*r = ResponsesResponse(decoded)
	return nil
}

// UnmarshalJSON decodes each content[] part in isolation: a
// media part with a wrong-typed field is reduced to its type with no payload
// (so validation discards only that part) instead of failing the whole response
// before text and valid media are read. output_text keeps the strict #16
// decode: a malformed text value still fails the response.
func (o *ResponsesOutputItem) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type    string            `json:"type"`
		Status  json.RawMessage   `json:"status,omitempty"`
		Result  json.RawMessage   `json:"result,omitempty"`
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*o = ResponsesOutputItem{Type: wire.Type}
	var statusErr error
	if wire.Type == "image_generation_call" && len(wire.Status) > 0 {
		statusErr = json.Unmarshal(wire.Status, &o.Status)
	}
	if len(wire.Result) > 0 && string(wire.Result) != "null" {
		var result string
		if err := json.Unmarshal(wire.Result, &result); err == nil {
			o.Result = &result
		}
	}
	for _, raw := range wire.Content {
		var part ResponsesContentItem
		if err := json.Unmarshal(raw, &part); err != nil {
			var probe struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(raw, &probe)
			if probe.Type == "output_text" {
				return ErrInvalidResponse
			}
			part = ResponsesContentItem{Type: probe.Type}
		}
		o.Content = append(o.Content, part)
	}
	return statusErr
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/...`
Expected: PASS.

---

### Task 84: Paralelizar apenas `bot.response`, sem fila de capacidade após a entrega

**Depends on:** [83]

**Files:**
- Modify: `internal/infrastructure/nats/ai_consumer.go` — apenas o consumer `ConsumerAIResponder` faz pull concorrente, com um pull unitário por worker livre. Analysis/escalation mantêm o laço serial original.

**Verify:** com o `nats-server` descartável (`AI_MULTIMODAL_TEST_NATS_URL`), `go test ./internal/infrastructure/nats/... -run TestAIConsumerBurst` — Expected: PASS; também `go test ./internal/infrastructure/nats/...` sem a variável — Expected: PASS (demais testes intactos).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 83 (teste), `ConsumerConfig.MaxAckPending`, `deliveryExhausted`, `deadLetter`.
- Produces: máximo de `MaxAckPending` workers de resposta; capacidade adquirida antes do pull; timeout desde a entrega cobre a espera cancelável pela mesma conversa para todos os provedores; a espera pelo slot é **FIFO por ordem de chegada**, preservando a ordem das primeiras entregas por tenant+conversa dentro da inscrição; sucesso do handler é sempre ACKado (mesmo em shutdown, pois o outbound já foi publicado), e só trabalho interrompido em shutdown fica sem ACK para redelivery; erros continuam pelo Ack/Nak/dead-letter normal. Sem lock distribuído: a proteção vale na inscrição local, não entre réplicas nem para produtores de atualização externos ao consumer de resposta.

- [ ] **Step 1: Pull only when a worker is free and serialize each conversation**

Em `internal/infrastructure/nats/ai_consumer.go`, importar `sync`. Adicionar antes de `SubscribeBotResponse`:

```go
// botResponseSlot serializes the responses of one tenant+conversation. Waiters
// are served FIFO, so the first delivery to reach acquire takes the slot first
// and two responses of the same conversation cannot overtake each other within
// one subscription. No distributed ordering is claimed across replicas.
type botResponseSlot struct {
	mu    sync.Mutex
	held  bool
	queue []chan struct{}
	refs  int
}

type botResponseSlots struct {
	mu             sync.Mutex
	byConversation map[[2]string]*botResponseSlot
}

// handoff transfers the slot to the FIFO head, or frees it when no one waits.
func (s *botResponseSlot) handoff() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) > 0 {
		next := s.queue[0]
		s.queue = s.queue[1:]
		close(next)
		return
	}
	s.held = false
}

func (s *botResponseSlots) acquire(ctx context.Context, key [2]string) (func(), error) {
	s.mu.Lock()
	slot := s.byConversation[key]
	if slot == nil {
		slot = &botResponseSlot{}
		s.byConversation[key] = slot
	}
	slot.refs++
	s.mu.Unlock()
	dropRef := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		slot.refs--
		if slot.refs == 0 {
			delete(s.byConversation, key)
		}
	}
	release := func() { slot.handoff(); dropRef() }

	slot.mu.Lock()
	if !slot.held && len(slot.queue) == 0 {
		slot.held = true
		slot.mu.Unlock()
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	}
	ready := make(chan struct{})
	slot.queue = append(slot.queue, ready)
	slot.mu.Unlock()

	select {
	case <-ready:
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	case <-ctx.Done():
		slot.mu.Lock()
		removed := false
		for i, w := range slot.queue {
			if w == ready {
				slot.queue = append(slot.queue[:i], slot.queue[i+1:]...)
				removed = true
				break
			}
		}
		slot.mu.Unlock()
		if removed {
			dropRef()
		} else {
			// The slot was handed to us just as ctx ended; pass it on.
			release()
		}
		return nil, ctx.Err()
	}
}
```

Em `SubscribeBotResponse`, imediatamente antes de `return c.subscribe(...)`, inserir `slots := botResponseSlots{byConversation: make(map[[2]string]*botResponseSlot)}`. Na closure, como primeira instrução (antes de `json.Unmarshal`), inserir:

```go
		deliveryCtx, cancel := context.WithTimeout(ctx, cfg.AckWait-10*time.Second)
		defer cancel()
```

Substituir apenas o `return handler(ctx, &req)` dessa closure por:

```go
		release, err := slots.acquire(deliveryCtx, [2]string{req.TenantID, req.ConversationID})
		if err != nil {
			return err
		}
		defer release()
		return handler(deliveryCtx, &req)
```

Em `subscribe`, após `c.consumers = append(c.consumers, consumer)`, extrair o bloco de Ack/Nak/dead-letter do laço existente para `handle` e usar essa mesma função tanto no laço serial existente (`for msg := range msgs.Messages() { handle(msg) }`) como nos workers abaixo:

```go
	handle := func(msg jetstream.Msg) {
		err := handler(msg)
		if err == nil {
			// The outbound is already published when the handler succeeds: ack
			// even during shutdown, so redelivery cannot duplicate the response.
			_ = msg.Ack()
			return
		}
		if cfg.Name == ConsumerAIResponder && ctx.Err() != nil {
			// Interrupted by shutdown before completing: leave un-acked for
			// redelivery. Business errors while the subscription is live still
			// follow the normal Nak/dead-letter path.
			return
		}
		switch {
		case deliveryExhausted(msg, cfg.MaxDeliver):
			deadLetter(ctx, c.client, cfg.Name, msg, err)
		default:
			_ = msg.NakWithDelay(5 * time.Second)
		}
	}
	if cfg.Name == ConsumerAIResponder {
		for i := 0; i < max(1, cfg.MaxAckPending); i++ {
			go func() {
				for ctx.Err() == nil {
					// A worker cannot buffer another delivery while busy.
					batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(250*time.Millisecond))
					if err != nil {
						select {
						case <-ctx.Done():
							return
						case <-time.After(time.Second):
						}
						continue
					}
					for msg := range batch.Messages() {
						if ctx.Err() != nil {
							return
						}
						handle(msg)
					}
				}
			}()
		}
		return nil
	}
```

- [ ] **Step 2: Run the burst test against real JetStream and the package tests**

```powershell
nats-server -js -p 14223 -sd (Join-Path $env:TEMP ("ai-nats-burst-" + [guid]::NewGuid()))
```

```powershell
$env:AI_MULTIMODAL_TEST_NATS_URL = 'nats://127.0.0.1:14223'
try {
    go test ./internal/infrastructure/nats/... -run TestAIConsumerBurst -count=1 -v
    if ($LASTEXITCODE -ne 0) { throw 'Rajada JetStream falhou' }
} finally {
    Remove-Item Env:AI_MULTIMODAL_TEST_NATS_URL
}
go test ./internal/infrastructure/nats/...
```

Expected: PASS (rajada e pacote).

---



---

## Phase 4: Nível 4 do grafo

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 6: Testes do helper MIME e política de saída

**Depends on:** [5]

**Files:**
- Create: `internal/media/mime_test.go`

**Verify:** `go test ./internal/media/... -run 'TestMIMEHelpers|TestValidateOutputMedia'` — Expected: FAIL [build failed] — `undefined: ExtensionForMIME`/`NormalizeMIME`/`DetectMIME`/`ResolveInlineMIME`/`TypeForMIME`/`CanonicalType`/`ValidateOutputMedia`. Red baseline (compile-red no pacote `media`; Task 7 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 5 (dataurl.go no mesmo pacote).
- Produces: testes de normalização/aliases MIME, extensão, `DetectMIME` rejeitando bytes nulos/octeto genérico, `ResolveInlineMIME` exigindo MIME concretamente detectável, `TypeForMIME`/`CanonicalType` e `ValidateOutputMedia` rejeitando HTML/SVG/declarado divergente/bytes sem MIME.

- [ ] **Step 1: Write the failing test**

Criar `internal/media/mime_test.go`:

```go
package media

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMIMEHelpers(t *testing.T) {
	assert.Equal(t, ".png", ExtensionForMIME("image/png"))
	assert.Equal(t, ".jpg", ExtensionForMIME("IMAGE/JPEG"))
	assert.Equal(t, ".wav", ExtensionForMIME("audio/x-wav"))
	assert.Equal(t, "audio/mpeg", NormalizeMIME("audio/mp3"))
	assert.Equal(t, ".bin", ExtensionForMIME("application/x-unknown"))

	_, ok := DetectMIME(make([]byte, 32))
	require.False(t, ok, "zeros have no detectable MIME")
	m, ok := DetectMIME([]byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", m)

	declared, ok := ResolveInlineMIME("image/png", []byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", declared)
	_, ok = ResolveInlineMIME("image/png", make([]byte, 32))
	require.False(t, ok)

	assert.Equal(t, "audio", TypeForMIME("audio/wav", ""))
	assert.Equal(t, "image", TypeForMIME("", "image"))
	assert.Equal(t, "document", CanonicalType("text/plain"))
}

func TestValidateOutputMedia(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	m, ok := ValidateOutputMedia("image/png", png)
	require.True(t, ok)
	assert.Equal(t, "image/png", m)

	_, ok = ValidateOutputMedia("image/jpeg", png)
	require.False(t, ok, "declared/detected mismatch")
	_, ok = ValidateOutputMedia("image/png", []byte("<html><script>alert(1)</script></html>"))
	require.False(t, ok, "active content")
	_, ok = ValidateOutputMedia("image/png", make([]byte, 32))
	require.False(t, ok, "undetectable bytes")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/media/... -run 'TestMIMEHelpers|TestValidateOutputMedia' -v`
Expected: FAIL [build failed] — `undefined: ExtensionForMIME`.

---

### Task 15: Teste do contrato de API multimodal do use case

**Depends on:** [3]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_api_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestMultimodalAPI_SetterAndOutputField` — Expected: FAIL [build failed] — `SetMultimodalDeps undefined`, `Attachments` inexistente em `GenerateAIResponseOutput`. Red baseline (compile-red em `usecase_test`; Task 16 fecha antes de qualquer outra task do pacote `usecase`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3 (`service.MediaAttachment` não usado aqui; contrato base).
- Produces: testes do setter `SetMultimodalDeps` (erro sem `messageRepo`, sucesso com repo) e do campo `GenerateAIResponseOutput.Attachments` com `omitempty`.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_multimodal_api_test.go`:

```go
package usecase_test

import (
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiMessageRepo struct{ repository.MessageRepository }

func TestMultimodalAPI_SetterAndOutputField(t *testing.T) {
	uc := usecase.NewGenerateAIResponseUseCase(nil, nil, nil, nil, nil, nil, nil, nil)
	require.Error(t, uc.SetMultimodalDeps(nil, nil, nil, egress.Policy{}, ""))
	require.NoError(t, uc.SetMultimodalDeps(&apiMessageRepo{}, nil, nil, egress.Policy{}, ""))

	b, err := json.Marshal(usecase.GenerateAIResponseOutput{Response: "ok"})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "attachments")

	out := usecase.GenerateAIResponseOutput{Attachments: []*usecase.AttachmentInput{{Type: "image", URL: "https://api.test/x.png"}}}
	b, err = json.Marshal(out)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"type":"image"`)
	assert.Contains(t, string(b), `"attachments"`)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run TestMultimodalAPI_SetterAndOutputField -v`
Expected: FAIL [build failed] — `uc.SetMultimodalDeps undefined` / `unknown field Attachments`.

---

### Task 36: Teste do caminho legado `BotServiceImpl.processAIMessage` com anexos

**Depends on:** [3]

**Files:**
- Create: `internal/application/service/bot_multimodal_test.go`

**Verify:** `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal` — Expected: FAIL [build failed] — `svc.SetMediaSigner undefined`. Red baseline (compile-red em `service`; Task 37 fecha imediatamente; nenhuma outra task testa o pacote `service`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3 (`service.MediaAttachment`); `BotServiceImpl.processAIMessage`, helpers `newTestBotService`/`mockAIProvider` de `bot_test.go`.
- Produces: testes do caminho legado: custom recebe anexos com ID real e URL assinada; `MessageID` no request; `message.ConversationID == conversation.ID` obrigatório; não-custom não recebe anexos.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/service/bot_multimodal_test.go`:

```go
package service

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func legacyCustomBot() *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom", entity.BotTypeAI, entity.AIProviderCustom, "m")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://ai.example/v1"
	return bot
}

func TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(botRepo, nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	bot := legacyCustomBot()
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png", SizeBytes: 10}},
	}
	_, err := svc.processAIMessage(ctx, message, &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}, bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, "msg-1", mock.lastReq.MessageID)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, "att-1", last.Attachments[0].ID)
	assert.Contains(t, last.Attachments[0].URL, "exp=")
	assert.Contains(t, last.Attachments[0].URL, "sig=")
}

func TestProcessAIMessage_Multimodal_LegacyGuardAndNonCustom(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	message := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Content: "hi", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}}}
	_, err := svc.processAIMessage(ctx, message, &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}, bot, &entity.ConversationContext{})
	require.NoError(t, err)
	for _, m := range mock.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}

	customMock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return customMock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	_, err = svc.processAIMessage(ctx, message, &entity.Conversation{ID: "other-conv"}, legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	for _, m := range customMock.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v`
Expected: FAIL [build failed] — `svc.SetMediaSigner undefined`.

---

### Task 44: Teste de regressão do payload texto-only no OpenRouter

**Depends on:** [3]

**Files:**
- Create: `internal/adapters/ai/openrouter/provider_payload_regression_test.go`

**Verify:** `go test ./internal/adapters/ai/openrouter/... -run TestOpenRouterProvider_TextOnlyPayloadByteIdentical` — Expected: PASS (guarda de regressão; `openai.ChatMessage`/`ChatCompletionRequest` não podem mudar).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3; `openai.ChatMessage`/`openai.ChatCompletionRequest` (inalterados).
- Produces: prova de que o payload texto-only do OpenRouter permanece byte a byte igual mesmo com `service.Message.Attachments` presente no JSON de entrada (ignorado).

- [ ] **Step 1: Write the regression test**

Criar `internal/adapters/ai/openrouter/provider_payload_regression_test.go`:

```go
package openrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/stretchr/testify/require"
)

func TestOpenRouterProvider_TextOnlyPayloadByteIdentical(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
	}))
	defer srv.Close()

	var req service.CompletionRequest
	require.NoError(t, json.Unmarshal([]byte(`{
		"model":"modelo-1","max_tokens":10,"temperature":0.2,"system_prompt":"sys",
		"messages":[{"role":"user","content":"hi","attachments":[
			{"type":"image","mime_type":"image/png","filename":"a.png","url":"https://cdn.example/a.png"}
		]}]
	}`), &req))

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: srv.URL, DefaultModel: "modelo-1"})
	_, err := p.Complete(context.Background(), &req)
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	require.Equal(t, `{"model":"modelo-1","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`, bodies[0])
}
```

- [ ] **Step 2: Run the test and record the passing baseline**

Run: `go test ./internal/adapters/ai/openrouter/... -run TestOpenRouterProvider_TextOnlyPayloadByteIdentical -v`
Expected: PASS. Deve continuar verde ao fim do plano.

---

### Task 47: Testes do validador/extrator de mídia do Responses

**Depends on:** [46, 5]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_media_validate_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestValidateResponsesAndMedia` — Expected: FAIL [build failed] — `undefined: ValidateResponsesAndMedia`/`OutputMedia`/`MediaDiscard`. Red baseline (compile-red em `custombody`; Task 48 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 46 (tipos estendidos), Task 5 (`media.ResponsesAudioMaxBytes`).
- Produces: testes de `ValidateResponsesAndMedia`: mídia só reconhecível (PNG real) aceita; bytes nulos/sem MIME detectável rejeitados com `undetectable_mime` (sozinhos → `ErrInvalidResponse`; com texto → descarte); partes conhecidas (imagem/arquivo/áudio/`video_url` lendo o campo) aceitas; alternativas URL inválida→válida; `failed`/`error`/`output_text` null/credencial/`incomplete`; data URL de áudio em `audio_url` com exatamente 50 MiB é aceita e com 4 bytes a mais é rejeitada antes do decode (`invalid_media`), preservando uma URL alternativa válida no mesmo item.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_media_validate_test.go`:

```go
package custombody

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/require"
)

const validateMediaPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func TestValidateResponsesAndMedia_MediaOnlyRecognizable(t *testing.T) {
	resp := &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutputItem{{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}},
	}
	files, discarded, err := ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Empty(t, discarded)
	require.Len(t, files, 1)
	require.Equal(t, "image", files[0].Kind)
	require.Equal(t, "image/png", files[0].MIME)
	require.NotEmpty(t, files[0].Data)
}

func TestValidateResponsesAndMedia_UndetectableRejected(t *testing.T) {
	zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	sole := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)}}}
	_, discarded, err := ValidateResponsesAndMedia(sole, "")
	require.ErrorIs(t, err, ErrInvalidResponse)
	require.Len(t, discarded, 1)
	require.Equal(t, "undetectable_mime", discarded[0].Reason)

	withText := &ResponsesResponse{Output: []ResponsesOutputItem{
		{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("ok")}}},
		{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)},
	}}
	files, discarded, err := ValidateResponsesAndMedia(withText, "")
	require.NoError(t, err)
	require.Empty(t, files)
	require.Len(t, discarded, 1)
	require.Equal(t, "undetectable_mime", discarded[0].Reason)
}

func TestValidateResponsesAndMedia_ContentPartsAndAlternatives(t *testing.T) {
	for _, part := range []ResponsesContentItem{
		{Type: "output_image", ImageURL: URLValue("https://cdn.example/a.png")},
		{Type: "input_image", ImageURL: URLValue("https://cdn.example/a.png")},
		{Type: "output_file", FileURL: URLValue("https://cdn.example/a.pdf")},
		{Type: "output_audio", AudioURL: URLValue("data:audio/wav;base64,UklGRiQAAABXQVZFZm10IGRhdGE=")},
		{Type: "input_file", FileData: "data:application/pdf;base64,JVBERi0xLjQ="},
		{Type: "output_image", ImageURL: URLValue("data:image/png;base64," + validateMediaPNG)},
		{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")},
	} {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{part}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err, "part %+v", part)
		require.Empty(t, discarded, "part %+v", part)
		require.Len(t, files, 1)
	}

	alt := ResponsesContentItem{Type: "output_image", ImageURL: URLValue("ftp://bad/x.png"), URL: URLValue("https://cdn.example/ok.png")}
	resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{alt}}}}
	files, _, err := ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "https://cdn.example/ok.png", files[0].URL)

	vid := ResponsesContentItem{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")}
	resp = &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{vid}}}}
	files, _, err = ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "https://cdn.example/v.mp4", files[0].URL)
}

func TestValidateResponsesAndMedia_KeepsFailuresAndCredentialLeak(t *testing.T) {
	media := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	_, _, err := ValidateResponsesAndMedia(&ResponsesResponse{Status: "failed", Output: []ResponsesOutputItem{media}}, "")
	require.ErrorIs(t, err, ErrResponseFailed)
	errRaw := json.RawMessage(`{"message":"x"}`)
	_, _, err = ValidateResponsesAndMedia(&ResponsesResponse{Error: &errRaw, Output: []ResponsesOutputItem{media}}, "")
	require.ErrorIs(t, err, ErrResponseFailed)

	nullText := &ResponsesResponse{Output: []ResponsesOutputItem{media, {Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: nil}}}}}
	_, _, err = ValidateResponsesAndMedia(nullText, "")
	require.ErrorIs(t, err, ErrInvalidResponse)

	leak := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}}
	_, _, err = ValidateResponsesAndMedia(leak, "sk-secret")
	require.ErrorIs(t, err, ErrCredentialLeak)

	incomplete := &ResponsesResponse{Status: "incomplete", Output: []ResponsesOutputItem{media}}
	_, _, err = ValidateResponsesAndMedia(incomplete, "")
	require.NoError(t, err)
}

func TestValidateResponsesAndMedia_AudioDataURLCap(t *testing.T) {
	const prefix = "data:audio/x-wav;base64," // 24 bytes (multiple of 4)
	payloadLen := media.ResponsesAudioMaxBytes - len(prefix)
	require.Zero(t, payloadLen%4)
	decodedLen := payloadLen / 4 * 3
	decoded := make([]byte, decodedLen)
	copy(decoded, []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data"))
	exact := prefix + base64.StdEncoding.EncodeToString(decoded)
	require.Len(t, exact, media.ResponsesAudioMaxBytes)

	t.Run("exact_value_accepted", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(exact)},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, discarded)
		require.Len(t, files, 1)
		require.Equal(t, "audio", files[0].Kind)
		require.Equal(t, "audio/wav", files[0].MIME)
	})

	t.Run("first_value_above_rejected_before_decode", func(t *testing.T) {
		over := exact + "AAAA"
		require.Len(t, over, media.ResponsesAudioMaxBytes+4)
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(over)},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Len(t, discarded, 1)
		require.Equal(t, "invalid_media", discarded[0].Reason)
	})

	t.Run("oversized_data_url_does_not_hide_valid_alternative", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(exact + "AAAA"), URL: URLValue("https://cdn.example/a.wav")},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, discarded)
		require.Len(t, files, 1)
		require.Equal(t, "https://cdn.example/a.wav", files[0].URL)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run TestValidateResponsesAndMedia -v`
Expected: FAIL [build failed] — `undefined: ValidateResponsesAndMedia`.

---

### Task 53: Teste da forma dos tipos/conteúdo custom do adapter OpenAI

**Depends on:** [3]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_types_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run TestMultimodalTypes_ContentShape` — Expected: FAIL [build failed] — `undefined: textContent`/`chatPartsContent`/`responsesPartsContent`/`customChatPart`/`customResponsesPart`. Red baseline (compile-red em `openai`; Task 54 fecha antes de qualquer outra task deste pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3.
- Produces: testes da serialização de `customContent`: string para texto-only e array para partes; garante `textContent`/`chatPartsContent`/`responsesPartsContent` e tipos de partes.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_types_test.go`:

```go
package openai

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMultimodalTypes_ContentShape(t *testing.T) {
	b, err := json.Marshal(textContent("hi"))
	require.NoError(t, err)
	require.Equal(t, `"hi"`, string(b))

	b, err = json.Marshal(chatPartsContent([]customChatPart{{Type: "text", Text: "hi"}}))
	require.NoError(t, err)
	require.Equal(t, `[{"type":"text","text":"hi"}]`, string(b))

	b, err = json.Marshal(responsesPartsContent([]customResponsesPart{{Type: "input_text", Text: "hi"}}))
	require.NoError(t, err)
	require.Equal(t, `[{"type":"input_text","text":"hi"}]`, string(b))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run TestMultimodalTypes_ContentShape -v`
Expected: FAIL [build failed] — `undefined: textContent`.

---



---

## Phase 5: Nível 5 do grafo

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 7: Implementar helpers MIME e política de saída

**Depends on:** [6]

**Files:**
- Create: `internal/media/mime.go`

**Verify:** `go test ./internal/media/... -run 'TestMIMEHelpers|TestValidateOutputMedia'` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 6 (testes), `github.com/gabriel-vasile/mimetype`.
- Produces: `media.NormalizeMIME`, `media.ExtensionForMIME`, `media.DetectMIME(data) (string, bool)`, `media.ResolveInlineMIME(declared string, data []byte) (string, bool)`, `media.TypeForMIME(mime, hint string) string`, `media.CanonicalType(mimeType string) string`, `media.ValidateOutputMedia(declared string, data []byte) (string, bool)`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/media/mime.go`:

```go
package media

import (
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// NormalizeMIME lowercases a MIME type, strips parameters and maps common
// aliases to one canonical form.
func NormalizeMIME(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	switch m {
	case "audio/mp3":
		return "audio/mpeg"
	case "audio/x-wav":
		return "audio/wav"
	default:
		return m
	}
}

// ExtensionForMIME returns a deterministic file extension for known media types.
func ExtensionForMIME(mimeType string) string {
	switch NormalizeMIME(mimeType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav":
		return ".wav"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4":
		return ".m4a"
	case "audio/webm":
		return ".webm"
	case "video/mp4":
		return ".mp4"
	case "application/pdf":
		return ".pdf"
	default:
		return ".bin"
	}
}

// DetectMIME returns the concrete MIME inferred from bytes. Generic
// application/octet-stream (unknown) is not a detectable MIME.
func DetectMIME(data []byte) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	detected := NormalizeMIME(mimetype.Detect(data).String())
	if detected == "" || detected == "application/octet-stream" {
		return "", false
	}
	return detected, true
}

// ResolveInlineMIME is the shared validity rule for inline media bytes: a
// concrete detected MIME is required. A concrete declared MIME is metadata and
// is kept so callers can verify it against the bytes before upload.
func ResolveInlineMIME(declared string, data []byte) (string, bool) {
	detected, ok := DetectMIME(data)
	if !ok {
		return "", false
	}
	declared = NormalizeMIME(declared)
	if declared == "" || declared == "application/octet-stream" {
		return detected, true
	}
	return declared, true
}

// TypeForMIME derives the canonical attachment type, falling back to the hint
// when there is no MIME (URL-only references).
func TypeForMIME(mime, hint string) string {
	mime = NormalizeMIME(mime)
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "image"
	case strings.HasPrefix(mime, "video/"):
		return "video"
	case strings.HasPrefix(mime, "audio/"):
		return "audio"
	case mime != "":
		return "document"
	}
	switch hint = strings.ToLower(strings.TrimSpace(hint)); hint {
	case "image", "video", "audio", "document":
		return hint
	}
	return ""
}

// CanonicalType derives image|video|audio|document from a MIME type.
func CanonicalType(mimeType string) string {
	switch {
	case strings.HasPrefix(NormalizeMIME(mimeType), "image/"):
		return "image"
	case strings.HasPrefix(NormalizeMIME(mimeType), "video/"):
		return "video"
	case strings.HasPrefix(NormalizeMIME(mimeType), "audio/"):
		return "audio"
	default:
		return "document"
	}
}

// ValidateOutputMedia detects the effective MIME from bytes and enforces the
// untrusted-output policy: concrete detected MIME, declared metadata must match
// when concrete, and only reviewed non-active MIME families are allowed inline.
func ValidateOutputMedia(declared string, data []byte) (string, bool) {
	detected, ok := DetectMIME(data)
	if !ok {
		return "", false
	}
	declared = NormalizeMIME(declared)
	if declared != "" && declared != "application/octet-stream" && declared != detected {
		return detected, false
	}
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp",
		"audio/wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/webm",
		"video/mp4", "video/webm", "video/quicktime", "text/plain":
		return detected, true
	default:
		return detected, false
	}
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/media/... -run 'TestMIMEHelpers|TestValidateOutputMedia' -v`
Expected: PASS.

---

### Task 16: Adicionar dependências, setter e campo `Attachments` no use case

**Depends on:** [15]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — campos multimodais no struct, `SetMultimodalDeps`, campo `Attachments` no output e imports. `Execute` permanece inalterado nesta task.

**Verify:** `go test ./internal/application/usecase/...` — Expected: PASS (API test + suíte existente; `SetMultimodalDeps` valida `messageRepo`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 15 (testes), `repository.MessageRepository`, `storage.Client`, `*storage.MediaSigner`, `egress.Policy`.
- Produces: campos `messageRepo`, `mediaStore`, `mediaSigner`, `egressPolicy`, `mediaBase` em `GenerateAIResponseUseCase`; `(*GenerateAIResponseUseCase).SetMultimodalDeps(messageRepo repository.MessageRepository, mediaStore storageLib.Client, mediaSigner *storageLib.MediaSigner, egressPolicy egress.Policy, mediaBase string) error` (erro `"multimodal message repository is required"` sem repo); `GenerateAIResponseOutput.Attachments []*AttachmentInput \`json:"attachments,omitempty"\``.

- [ ] **Step 1: Write minimal implementation**

Em `internal/application/usecase/generate_ai_response.go`, ampliar imports e adicionar campos/setter:

```go
import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	storageLib "github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/errors"
)
```

Adicionar em `GenerateAIResponseOutput`:

```go
	Attachments    []*AttachmentInput  `json:"attachments,omitempty"`
```

Adicionar em `GenerateAIResponseUseCase`:

```go
	messageRepo      repository.MessageRepository
	mediaStore       storageLib.Client
	mediaSigner      *storageLib.MediaSigner
	egressPolicy     egress.Policy
	mediaBase        string
```

Após o construtor, adicionar:

```go
// SetMultimodalDeps configures production multimodal inference before work is
// accepted. The constructor signature stays unchanged for existing callers.
func (uc *GenerateAIResponseUseCase) SetMultimodalDeps(
	messageRepo repository.MessageRepository,
	mediaStore storageLib.Client,
	mediaSigner *storageLib.MediaSigner,
	egressPolicy egress.Policy,
	mediaBase string,
) error {
	if messageRepo == nil {
		return fmt.Errorf("multimodal message repository is required")
	}
	uc.messageRepo = messageRepo
	uc.mediaStore = mediaStore
	uc.mediaSigner = mediaSigner
	uc.egressPolicy = egressPolicy
	uc.mediaBase = mediaBase
	return nil
}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/...`
Expected: PASS.

---

### Task 54: Implementar tipos isolados do caminho custom multimodal (OpenAI)

**Depends on:** [53, 5]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_types.go`

**Verify:** `go test ./internal/adapters/ai/openai/...` — Expected: PASS (teste de tipos + suíte existente da #16; nenhum tipo legado alterado).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 53 (testes), Task 5 (`media.ResponsesAudioMaxBytes`).
- Produces: constantes de degradação e `responsesAudioMax = media.ResponsesAudioMaxBytes`; `customContent`/`textContent`/`chatPartsContent`/`responsesPartsContent`; tipos privados `customChatRequest`/`customChatMessage`/`customChatPart`/`customImageURL`/`customInputAudio`/`customFile`/`customResponsesRequest`/`customResponsesMessage`/`customResponsesPart`/`customAudioFormat`; `mappedMessage{role,text,notes,retryNotes,parts}`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/multimodal_types.go`:

```go
package openai

import (
	"encoding/json"

	"github.com/msgfy/linktor/internal/media"
)

const (
	responsesAudioMax = media.ResponsesAudioMaxBytes // data URL ceiling for input_audio in Responses

	degradeUnsupportedType = "unsupported_type"
	degradeUnsupportedMIME = "unsupported_mime"
	degradeInvalidURL      = "invalid_url"
	degradeFetchFailed     = "download_failed"
	degradeTooLarge        = "too_large"
)

// customContent serializes as a JSON string for text-only messages or as a
// JSON array for multimodal parts, preserving the legacy byte-identical shape
// when no attachments are mapped.
type customContent struct {
	raw json.RawMessage
}

func textContent(s string) customContent {
	b, _ := json.Marshal(s)
	return customContent{raw: b}
}

func chatPartsContent(parts []customChatPart) customContent {
	b, _ := json.Marshal(parts)
	return customContent{raw: b}
}

func responsesPartsContent(parts []customResponsesPart) customContent {
	b, _ := json.Marshal(parts)
	return customContent{raw: b}
}

func (c customContent) MarshalJSON() ([]byte, error) {
	if len(c.raw) == 0 {
		return []byte(`""`), nil
	}
	return c.raw, nil
}

func (c *customContent) UnmarshalJSON(data []byte) error {
	c.raw = append(c.raw[:0], data...)
	return nil
}

// Chat Completions custom request/response types (isolated from ChatMessage,
// ChatCompletionRequest, ResponsesRequest, OpenRouter and native OpenAI).
type customChatRequest struct {
	Model       string              `json:"model"`
	Messages    []customChatMessage `json:"messages"`
	MaxTokens   int                 `json:"max_tokens,omitempty"`
	Temperature float64             `json:"temperature,omitempty"`
}

type customChatMessage struct {
	Role    string        `json:"role"`
	Content customContent `json:"content"`
}

type customChatPart struct {
	Type       string            `json:"type"`
	Text       string            `json:"text,omitempty"`
	ImageURL   *customImageURL   `json:"image_url,omitempty"`
	InputAudio *customInputAudio `json:"input_audio,omitempty"`
	File       *customFile       `json:"file,omitempty"`
}

type customImageURL struct {
	URL string `json:"url"`
}

type customInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type customFile struct {
	FileData string `json:"file_data"`
	Filename string `json:"filename,omitempty"`
}

// Responses custom request types.
type customResponsesRequest struct {
	Model           string                   `json:"model"`
	Input           []customResponsesMessage `json:"input"`
	MaxOutputTokens int                      `json:"max_output_tokens,omitempty"`
}

type customResponsesMessage struct {
	Role    string        `json:"role"`
	Content customContent `json:"content"`
}

type customResponsesPart struct {
	Type     string             `json:"type"`
	Text     string             `json:"text,omitempty"`
	ImageURL string             `json:"image_url,omitempty"`
	AudioURL string             `json:"audio_url,omitempty"`
	FileURL  string             `json:"file_url,omitempty"`
	Filename string             `json:"filename,omitempty"`
	Format   *customAudioFormat `json:"format,omitempty"`
}

type customAudioFormat struct {
	Type string `json:"type"`
}

type mappedMessage struct {
	role       string
	text       string
	notes      []string
	retryNotes []string
	parts      []any // customChatPart or customResponsesPart
}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/adapters/ai/openai/...`
Expected: PASS.

---



---

## Phase 6: Nível 6 do grafo

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 5 tasks, one subagent each, dispatched as they become available.

### Task 8: Testes de `SafeFilename`

**Depends on:** [7]

**Files:**
- Create: `internal/media/filename_test.go`

**Verify:** `go test ./internal/media/... -run TestSafeFilename` — Expected: FAIL [build failed] — `undefined: SafeFilename`. Red baseline (compile-red em `media`; Task 9 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 7.
- Produces: testes de `SafeFilename`: trim, substituição de CR/LF/aspas/`/`/`\`/`;` por `_`, vazio para `.`/`..`/controle, limite de 120 runas.

- [ ] **Step 1: Write the failing test**

Criar `internal/media/filename_test.go`:

```go
package media

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSafeFilename(t *testing.T) {
	assert.Equal(t, "a.png", SafeFilename(" a.png "))
	assert.Equal(t, "a__b_c_.png", SafeFilename("a\r\nb/c\".png"))
	assert.Equal(t, "x_y;z", SafeFilename("x\\y;z"))
	assert.Equal(t, "", SafeFilename(" .. "))
	assert.Equal(t, "", SafeFilename("\r\n\t"))
	long := SafeFilename(strings.Repeat("x", 130))
	assert.Len(t, []rune(long), 120)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/media/... -run TestSafeFilename -v`
Expected: FAIL [build failed] — `undefined: SafeFilename`.

---

### Task 17: Harness de testes do `GenerateAIResponseUseCase` multimodal

**Depends on:** [16]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_helpers_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestMultimodalAPI_SetterAndOutputField` — Expected: PASS (harness compila e não colide com helpers existentes; baseline verde).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 16 (`SetMultimodalDeps`), `service.AIProviderFactory`, `storage.Client`, `storage.MediaSigner`, `testutil.NewMockProducer`.
- Produces: fakes reutilizados pelas tasks de teste do use case: `mmMessageRepo`, `mmStore` (com `fail`, `failAt`, `waitUploadAt`, `waitDeleteCtx`, `deleted`; `Delete` honra `ctx.Err()` como o MinIO), `mmChannelRepo`, `mmConversationRepo`, `mmResponseRepo`, `mmContextRepo`, `mmProvider` (com `started`/`release` para cancelamento), `mmSetup`, `mmBot`, `mmInput`.

- [ ] **Step 1: Write the test harness file**

Criar `internal/application/usecase/generate_ai_response_multimodal_helpers_test.go`:

```go
package usecase_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

type mmMessageRepo struct {
	lookupErr error
	repository.MessageRepository
	msgs map[string]*entity.Message
}

func (r *mmMessageRepo) FindByID(_ context.Context, id string) (*entity.Message, error) {
	if r.lookupErr != nil {
		return nil, r.lookupErr
	}
	if m, ok := r.msgs[id]; ok {
		return m, nil
	}
	return nil, apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")
}

type mmStore struct {
	mu            sync.Mutex
	objects       map[string][]byte
	types         map[string]string
	fail          bool
	failAt        int
	waitUploadAt  int
	uploads       int
	waitDeleteCtx bool
	deleteLive    int
	deleted       []string
}

func newMMStore() *mmStore {
	return &mmStore{objects: map[string][]byte{}, types: map[string]string{}}
}

func (s *mmStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.mu.Lock()
	s.uploads++
	n := s.uploads
	failed := s.fail || (s.failAt > 0 && n == s.failAt)
	blocked := s.waitUploadAt > 0 && n == s.waitUploadAt
	if !failed && !blocked {
		s.objects[key] = append([]byte(nil), data...)
		s.types[key] = contentType
	}
	s.mu.Unlock()
	if blocked {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if failed {
		return "", errors.New("upload failed")
	}
	return "https://api.test/api/v1/media/" + key, nil
}

func (s *mmStore) Delete(ctx context.Context, key string) error {
	if s.waitDeleteCtx {
		if ctx.Err() == nil {
			s.mu.Lock()
			s.deleteLive++
			s.mu.Unlock()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	delete(s.types, key)
	s.deleted = append(s.deleted, key)
	return nil
}

func (s *mmStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}

func (s *mmStore) Open(_ context.Context, key string) (io.ReadCloser, string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, "", 0, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(data)), s.types[key], int64(len(data)), nil
}

type mmChannelRepo struct {
	repository.ChannelRepository
	channel *entity.Channel
}

func (r mmChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.channel, nil
}

type mmConversationRepo struct {
	repository.ConversationRepository
	conversation *entity.Conversation
}

func (r mmConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conversation, nil
}

type mmResponseRepo struct {
	repository.AIResponseRepository
	last *entity.AIResponse
}

func (r *mmResponseRepo) Create(ctx context.Context, resp *entity.AIResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.last = resp
	return nil
}

type mmContextRepo struct {
	repository.ConversationContextRepository
}

func (r mmContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (r mmContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type mmProvider struct {
	service.AIProvider
	name    entity.AIProviderType
	lastReq *service.CompletionRequest
	out     *service.CompletionResponse
	err     error
	started chan struct{}
	release chan struct{}
}

func (p *mmProvider) Name() entity.AIProviderType {
	if p.name != "" {
		return p.name
	}
	return entity.AIProviderCustom
}

func (p *mmProvider) IsAvailable() bool { return true }

func (p *mmProvider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	p.lastReq = req
	if p.started != nil {
		select {
		case p.started <- struct{}{}:
		default:
		}
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.out, nil
}

func mmSetup(t *testing.T, channelType string, repo *mmMessageRepo, provider *mmProvider, store storage.Client, signer *storage.MediaSigner) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo) {
	t.Helper()
	factory := service.NewAIProviderFactory()
	if provider.Name() == entity.AIProviderCustom {
		service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
		t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	} else {
		factory.Register(provider)
	}
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelType(channelType), ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	respRepo := &mmResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, nil, respRepo,
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(repo, store, signer, egress.Policy{AllowLocal: true}, "https://api.test"))
	return uc, respRepo
}

func mmBot(provider entity.AIProviderType) *entity.Bot {
	return &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: provider,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
}

func mmInput() *usecase.GenerateAIResponseInput {
	return &usecase.GenerateAIResponseInput{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", Content: "analise",
	}
}
```

- [ ] **Step 2: Run the check and record the passing baseline**

Run: `go test ./internal/application/usecase/... -run TestMultimodalAPI_SetterAndOutputField -v`
Expected: PASS.

---

### Task 48: Implementar validação/extração de mídia no `custombody`

**Depends on:** [47, 5, 7]

**Files:**
- Create: `internal/adapters/ai/custombody/media.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestValidateResponsesAndMedia` — Expected: PASS. (`ValidateResponses` ainda usa o corpo antigo nesta task.)

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 47 (testes), Tasks 5/7 (`media.ParseBase64DataURL`, `media.DecodeBase64`, `media.ResolveInlineMIME`, `media.MaxMediaBytes`, `media.ResponsesAudioMaxBytes`).
- Produces: `custombody.OutputMedia{Kind, URL, MIME, Format, Filename string; Data []byte}`; `custombody.MediaDiscard{Index int; Reason string}`; `custombody.ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error)` — mesma decisão de validade do extrator Chat, alternativas URLs/datas em ordem, `video_url` lido, motivos `invalid_media`/`undetectable_mime`; data URL de áudio (`input_audio`/`output_audio`/`audio_url`) acima de `media.ResponsesAudioMaxBytes` (50 MiB) é rejeitada pelo tamanho da URL codificada antes do decode, sem descartar o item se outra alternativa for válida.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/custombody/media.go`:

```go
package custombody

import (
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/media"
)

// OutputMedia is one structurally valid media item extracted from a Responses
// payload, in response order.
type OutputMedia struct {
	Kind     string
	URL      string
	MIME     string
	Format   string
	Filename string
	Data     []byte
}

// MediaDiscard reports one media item discarded during validation/extraction.
type MediaDiscard struct {
	Index  int
	Reason string
}

// ValidateResponsesAndMedia validates and extracts media in one pass. Validity
// of inline bytes requires a concrete MIME detected from the bytes
// (media.ResolveInlineMIME), the same rule the Chat extractor uses.
func ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error) {
	if resp.Error != nil || resp.Status == "failed" {
		return nil, nil, ErrResponseFailed
	}
	hasText := resp.OutputText != nil
	for _, item := range resp.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" {
				if part.Text == nil {
					return nil, nil, ErrInvalidResponse
				}
				hasText = true // an explicit empty string is valid
			}
		}
	}
	if apiKey != "" && strings.Contains(resp.Text(), apiKey) {
		return nil, nil, ErrCredentialLeak
	}
	var files []OutputMedia
	var discarded []MediaDiscard
	remaining, index := media.MaxMediaBytes, 0
	add := func(meta OutputMedia, urls, datas []string) {
		index++
		declared := media.NormalizeMIME(meta.MIME)
		undetectable := false
		tryInline := func(raw, dataMime string) bool {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				return false
			}
			// Responses audio data URLs have their own encoded-size ceiling
			// (50 MiB), checked before decoding; another alternative in the
			// same item may still be valid.
			if meta.Kind == "audio" && strings.HasPrefix(raw, "data:") && len(raw) > media.ResponsesAudioMaxBytes {
				return false
			}
			var data []byte
			var ok bool
			if strings.HasPrefix(raw, "data:") {
				dataMime, data, ok = media.ParseBase64DataURL(raw, remaining)
			} else {
				data, ok = media.DecodeBase64(raw, remaining)
			}
			if !ok {
				return false
			}
			mime, ok := media.ResolveInlineMIME(firstMIMEType(declared, dataMime), data)
			if !ok {
				undetectable = true
				return false
			}
			remaining -= len(data)
			cand := meta
			cand.MIME, cand.Data, cand.URL = mime, data, ""
			files = append(files, cand)
			return true
		}
		for _, raw := range urls {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if strings.HasPrefix(raw, "data:") {
				if tryInline(raw, "") {
					return
				}
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				continue
			}
			cand := meta
			cand.URL = raw
			if declared != "" {
				cand.MIME = declared
			}
			files = append(files, cand)
			return
		}
		for _, raw := range datas {
			if tryInline(raw, "") {
				return
			}
		}
		reason := "invalid_media"
		if undetectable {
			reason = "undetectable_mime"
		}
		discarded = append(discarded, MediaDiscard{Index: index, Reason: reason})
	}
	for _, item := range resp.Output {
		if item.Type == "image_generation_call" {
			if item.Status == "completed" && item.Result != nil {
				add(OutputMedia{Kind: "image"}, nil, []string{*item.Result})
			} else {
				add(OutputMedia{Kind: "image"}, nil, nil)
			}
			continue
		}
		for _, p := range item.Content {
			var kind string
			var urls, datas []string
			switch p.Type {
			case "output_image", "input_image", "image_url":
				kind = "image"
				urls = []string{string(p.ImageURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_audio", "output_audio", "audio_url":
				kind = "audio"
				urls = []string{string(p.AudioURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_file", "output_file", "file_url":
				kind = "document"
				urls = []string{string(p.FileURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_video", "output_video", "video_url":
				kind = "video"
				urls = []string{string(p.VideoURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			default:
				continue
			}
			add(OutputMedia{Kind: kind, MIME: p.MimeType, Format: p.FormatMIME(), Filename: p.Filename}, urls, datas)
		}
	}
	if !hasText && len(files) == 0 {
		return nil, discarded, ErrInvalidResponse
	}
	return files, discarded, nil
}

func firstMIMEType(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/... -run TestValidateResponsesAndMedia -v`
Expected: PASS.

---

### Task 55: Testes de entrada multimodal Chat (matriz, notas, logs sanitizados)

**Depends on:** [54]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_input_chat_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestMultiInputChat'` — Expected: FAIL em runtime contra o caminho atual (mappers ainda enviam apenas texto; payload sem partes/notas). Red baseline desta task; fica verde na Task 77 (roteamento), após Task 67 (mapa Chat).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54 (tipos; `NewProvider`/`Provider.Complete` existentes).
- Produces: testes do mapeamento Chat (matriz imagem/áudio WAV real/PDF/vídeo/texto/FTP inválida; ordem; notas; histórico como string; todos degradados sem texto; falha de fetch distinta; tamanho real vazio/38 MiB acima de 50 MiB de data URL; log estruturado sanitizado sem query).

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_input_chat_test.go`:

```go
package openai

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

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type micCaptured struct {
	Path string
	Body []byte
}

func micServer(t *testing.T, handler func(w http.ResponseWriter, path string)) (*httptest.Server, func() []micCaptured) {
	t.Helper()
	var mu sync.Mutex
	var got []micCaptured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			mu.Lock()
			got = append(got, micCaptured{Path: r.URL.Path, Body: b})
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []micCaptured {
		mu.Lock()
		defer mu.Unlock()
		return append([]micCaptured(nil), got...)
	}
}

func micProvider(srv *httptest.Server, style string, custom bool) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey: "sk-test", BaseURL: srv.URL + "/v1", CustomEndpoint: custom,
		AllowLocalEndpoints: true, CustomAPIStyle: style,
		// High rate avoids the default per-minute limiter dominating slot and
		// retry timing in tests.
		RateLimit: 60000,
	})
}

const micChatReply = `{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`

var micWAV = []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")

func TestMultiInputChat(t *testing.T) {
	srv, captured := micServer(t, func(w http.ResponseWriter, path string) {
		switch path {
		case "/files/a.wav":
			_, _ = w.Write(micWAV)
		case "/files/doc.pdf":
			_, _ = w.Write([]byte("%PDF-1.4 pdf"))
		default:
			_, _ = w.Write([]byte(micChatReply))
		}
	})
	p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
	req := &service.CompletionRequest{Model: "m", MaxTokens: 50, Temperature: 0.2, SystemPrompt: "sys", Messages: []service.Message{
		{Role: "user", Content: "historico"},
		{Role: "assistant", Content: "resposta"},
		{Role: "user", Content: "analise", Attachments: []service.MediaAttachment{
			{ID: "att-img", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://cdn.example/a.png"},
			{ID: "att-aud", Type: "audio", MimeType: "audio/wav", Filename: "a.wav", URL: srv.URL + "/files/a.wav"},
			{ID: "att-doc", Type: "document", MimeType: "application/pdf", Filename: "d.pdf", URL: srv.URL + "/files/doc.pdf"},
			{ID: "att-vid", Type: "video", MimeType: "video/mp4", Filename: "v.mp4", URL: "https://cdn.example/v.mp4"},
			{ID: "att-txt", Type: "document", MimeType: "text/plain", Filename: "n.txt", URL: "https://cdn.example/n.txt"},
			{ID: "att-bad", Type: "image", MimeType: "image/png", Filename: "bad.png", URL: "ftp://cdn.example/bad.png"},
		}},
	}}
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Content)

	got := captured()
	require.Len(t, got, 1)
	require.Equal(t, "/v1/chat/completions", got[0].Path)
	var body struct {
		Model       string  `json:"model"`
		MaxTokens   int     `json:"max_tokens"`
		Temperature float64 `json:"temperature"`
		Messages    []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(got[0].Body, &body))
	assert.Equal(t, "m", body.Model)
	assert.Equal(t, 50, body.MaxTokens)
	assert.Equal(t, 0.2, body.Temperature)
	require.Len(t, body.Messages, 4)
	require.JSONEq(t, `"historico"`, string(body.Messages[1].Content))
	require.JSONEq(t, `"resposta"`, string(body.Messages[2].Content))

	var parts []map[string]any
	require.NoError(t, json.Unmarshal(body.Messages[3].Content, &parts))
	require.Len(t, parts, 4)
	assert.Equal(t, "text", parts[0]["type"])
	text := parts[0]["text"].(string)
	assert.Contains(t, text, "analise")
	assert.Contains(t, text, "tipo video não suportado")
	assert.Contains(t, text, "MIME text/plain não suportado")
	assert.Contains(t, text, "URL inválida")
	assert.Equal(t, "image_url", parts[1]["type"])
	assert.Equal(t, "https://cdn.example/a.png", parts[1]["image_url"].(map[string]any)["url"])
	assert.Equal(t, "input_audio", parts[2]["type"])
	assert.Equal(t, base64.StdEncoding.EncodeToString(micWAV), parts[2]["input_audio"].(map[string]any)["data"])
	assert.Equal(t, "wav", parts[2]["input_audio"].(map[string]any)["format"])
	assert.Equal(t, "file", parts[3]["type"])
	assert.Equal(t, "data:application/pdf;base64,"+base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 pdf")), parts[3]["file"].(map[string]any)["file_data"])
	assert.Equal(t, "d.pdf", parts[3]["file"].(map[string]any)["filename"])
}

func TestMultiInputChat_SanitizedLogAndActualSize(t *testing.T) {
	if os.Getenv("AI_MEDIA_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMultiInputChat_SanitizedLogAndActualSize$")
		cmd.Env = append(os.Environ(), "AI_MEDIA_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{`"msg":"ai_attachment_degraded"`, `"message_id":"m-log"`, `"attachment_id":"a-log"`, `"reason":"empty_download"`, `"reason":"too_large"`} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "sensitive-query-value")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	for _, tc := range []struct{ path, note string }{
		{"/empty", "arquivo vazio"},
		{"/actual-large", "tamanho acima do limite"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/empty":
				w.WriteHeader(200)
			case "/actual-large":
				block := strings.Repeat("x", 1<<20)
				for i := 0; i < 38; i++ {
					if _, err := io.WriteString(w, block); err != nil {
						return
					}
				}
			default:
				b, _ := io.ReadAll(r.Body)
				var req struct {
					Input []struct {
						Content json.RawMessage `json:"content"`
					} `json:"input"`
				}
				if json.Unmarshal(b, &req) != nil || len(req.Input) != 1 || !strings.Contains(string(req.Input[0].Content), tc.note) {
					w.WriteHeader(400)
					return
				}
				_, _ = io.WriteString(w, `{"model":"m","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
			}
		}))
		p := micProvider(srv, entity.CustomAPIStyleResponses, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			MessageID: "m-log", Messages: []service.Message{{Role: "user", Attachments: []service.MediaAttachment{
				{ID: "a-log", Type: "audio", MimeType: "audio/wav", SizeBytes: 1, URL: srv.URL + tc.path + "?key=sensitive-query-value"},
			}}},
		})
		srv.Close()
		require.NoError(t, err)
	}
}

func TestMultiInputChat_AllDegradedAndFetchFailure(t *testing.T) {
	srv, captured := micServer(t, func(w http.ResponseWriter, path string) {
		if path == "/files/missing.wav" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(micChatReply))
	})
	p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "", Attachments: []service.MediaAttachment{
		{ID: "v1", Type: "video", MimeType: "video/mp4", Filename: "v.mp4", URL: "https://cdn.example/v.mp4"},
	}}}})
	require.NoError(t, err)
	var body struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(captured()[0].Body, &body))
	var content string
	require.NoError(t, json.Unmarshal(body.Messages[0].Content, &content))
	assert.Contains(t, content, `[Anexo "v.mp4" não enviado ao modelo: tipo video não suportado.]`)

	srv2, captured2 := micServer(t, func(w http.ResponseWriter, path string) {
		if path == "/files/missing.wav" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(micChatReply))
	})
	p2 := micProvider(srv2, entity.CustomAPIStyleChatCompletions, true)
	_, err = p2.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x", Attachments: []service.MediaAttachment{
		{ID: "a1", Type: "audio", MimeType: "audio/wav", Filename: "missing.wav", URL: srv2.URL + "/files/missing.wav"},
	}}}})
	require.NoError(t, err)
	var body2 struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(captured2()[0].Body, &body2))
	var content2 string
	require.NoError(t, json.Unmarshal(body2.Messages[0].Content, &content2))
	assert.Contains(t, content2, `[Anexo "missing.wav" não enviado ao modelo: falha ao obter o arquivo.]`)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestMultiInputChat' -v`
Expected: FAIL em runtime — payload atual não contém `"array"` de partes nem as notas esperadas.

---

### Task 59: Testes do retry texto-only (Chat e Responses)

**Depends on:** [54]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_retry_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestProviderRetry_TextOnly'` — Expected: FAIL em runtime (4xx com mídia hoje retorna erro sem retry). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `NewProvider`/`Provider.Complete`.
- Produces: testes de 4xx com mídia → exatamente 1 retry no mesmo endpoint/estilo sem partes de mídia e com notas por parte retirada; input só de mídia não vira mensagem vazia; falha no retry propaga; sem retry para transporte, 5xx, validação em HTTP 200 e 4xx sem partes de mídia montadas.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_retry_test.go`:

```go
package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mrtRecord struct {
	Path, Body string
}

func mrtServer(t *testing.T, respond func(call int, path, body string, w http.ResponseWriter)) (*httptest.Server, func() []mrtRecord) {
	t.Helper()
	var mu sync.Mutex
	var got []mrtRecord
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		call := len(got) + 1
		got = append(got, mrtRecord{Path: r.URL.Path, Body: string(b)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		respond(call, r.URL.Path, string(b), w)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []mrtRecord {
		mu.Lock()
		defer mu.Unlock()
		return append([]mrtRecord(nil), got...)
	}
}

func mrtProvider(srv *httptest.Server, style string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey: "sk-retry", BaseURL: srv.URL + "/v1", CustomEndpoint: true,
		AllowLocalEndpoints: true, CustomAPIStyle: style,
	})
}

func mrtRequest() *service.CompletionRequest {
	return &service.CompletionRequest{
		Model: "m", MaxTokens: 33, Temperature: 0.4, SystemPrompt: "sys",
		Messages: []service.Message{
			{Role: "user", Content: "anterior"},
			{Role: "assistant", Content: "resposta anterior"},
			{Role: "user", Content: "analise", Attachments: []service.MediaAttachment{
				{ID: "a1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://cdn.example/a.png"},
				{ID: "a2", Type: "video", MimeType: "video/mp4", Filename: "v.mp4", URL: "https://cdn.example/v.mp4"},
			}},
		},
	}
}

func TestProviderRetry_TextOnly_ChatAndResponses(t *testing.T) {
	for _, style := range []string{entity.CustomAPIStyleChatCompletions, entity.CustomAPIStyleResponses} {
		t.Run(style, func(t *testing.T) {
			good := `{"model":"m","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`
			invalid := `{"choices":[{"message":{}}]}`
			inputKey := "messages"
			if style == entity.CustomAPIStyleResponses {
				good = `{"model":"m","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
				invalid = `{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`
				inputKey = "input"
			}
			for _, tc := range []struct {
				name                      string
				status, calls             int
				noMedia, transport        bool
				badReply, failRetry       bool
			}{
				{name: "4xx_retry", status: 400, calls: 2},
				{name: "attachment_only", status: 400, calls: 2},
				{name: "retry_fails", status: 400, calls: 2, failRetry: true},
				{name: "transport", calls: 1, transport: true},
				{name: "5xx", status: 500, calls: 1},
				{name: "validation_200", calls: 1, badReply: true},
				{name: "4xx_without_media", status: 400, calls: 1, noMedia: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					srv, captured := mrtServer(t, func(call int, _, _ string, w http.ResponseWriter) {
						if tc.transport {
							panic(http.ErrAbortHandler)
						}
						if tc.status != 0 && (call == 1 || tc.failRetry) {
							w.WriteHeader(tc.status)
							return
						}
						body := good
						if tc.badReply {
							body = invalid
						}
						_, _ = io.WriteString(w, body)
					})
					req := mrtRequest()
					if tc.name == "attachment_only" {
						req.Messages[2].Content = ""
					}
					if tc.noMedia {
						req.Messages[2].Attachments = req.Messages[2].Attachments[1:]
					}
					out, err := mrtProvider(srv, style).Complete(context.Background(), req)
					got := captured()
					require.Len(t, got, tc.calls)
					if tc.name != "4xx_retry" && tc.name != "attachment_only" {
						require.Error(t, err)
						return
					}
					require.NoError(t, err)
					require.Equal(t, "ok", out.Content)
					require.Equal(t, got[0].Path, got[1].Path)
					var retry map[string]json.RawMessage
					require.NoError(t, json.Unmarshal([]byte(got[1].Body), &retry))
					require.JSONEq(t, `"m"`, string(retry["model"]))
					var messages []service.Message
					require.NoError(t, json.Unmarshal(retry[inputKey], &messages))
					require.Len(t, messages, 4)
					assert.Equal(t, "sys", messages[0].Content)
					assert.Equal(t, "anterior", messages[1].Content)
					assert.Equal(t, "resposta anterior", messages[2].Content)
					assert.Contains(t, messages[3].Content, "tipo video não suportado")
					assert.Contains(t, messages[3].Content, `Anexo "a.png" não enviado ao modelo: o provedor rejeitou`)
					assert.NotContains(t, got[1].Body, "cdn.example")
					if style == entity.CustomAPIStyleChatCompletions {
						assert.Contains(t, got[0].Body, `"type":"image_url"`)
					} else {
						assert.Contains(t, got[0].Body, `"type":"input_image"`)
					}
				})
			}
		})
	}
}

func TestProviderRetry_TextOnly_AttachmentOnlyPayload(t *testing.T) {
	srv, captured := mrtServer(t, func(call int, _, _ string, w http.ResponseWriter) {
		if call == 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
	})
	req := mrtRequest()
	req.Messages[2].Content = ""
	out, err := mrtProvider(srv, entity.CustomAPIStyleChatCompletions).Complete(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "ok", out.Content)
	require.Len(t, captured(), 2)
	var retry struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(captured()[1].Body), &retry))
	require.Len(t, retry.Messages, 4)
	assert.Contains(t, retry.Messages[3].Content, `Anexo "a.png" não enviado ao modelo: o provedor rejeitou`)
	assert.NotEmpty(t, retry.Messages[3].Content)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestProviderRetry_TextOnly' -v`
Expected: FAIL em runtime — 4xx retorna erro sem segundo request.

---



---

## Phase 7: Nível 7 do grafo

> **Execution:** non-blocking — level 7 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 7 tasks, one subagent each, dispatched as they become available.

### Task 9: Implementar `SafeFilename`

**Depends on:** [8]

**Files:**
- Create: `internal/media/filename.go`

**Verify:** `go test ./internal/media/... -run TestSafeFilename` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 8 (testes).
- Produces: `media.SafeFilename(name string) string` — substitui controles C0/C1, CR/LF, aspas, `;`, `/` e `\` por `_`, faz trim de espaços/pontos, limita a 120 runas e devolve `""` quando não sobra nome utilizável.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/media/filename.go`:

```go
package media

import "strings"

// SafeFilename replaces characters that are unsafe in filenames and MIME
// header values (controls including CR/LF, quotes, path separators and ';')
// with '_' and trims surrounding spaces/dots. It returns "" when nothing
// usable remains, so callers can apply their fallback name.
func SafeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			b.WriteRune('_')
		case r == '"' || r == '\'' || r == '\\' || r == '/' || r == ';':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return ""
	}
	if runes := []rune(out); len(runes) > 120 {
		out = strings.TrimRight(string(runes[:120]), " .")
	}
	return out
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/media/... -run TestSafeFilename -v`
Expected: PASS.

---

### Task 18: Teste das tags JSON de `AttachmentInput`

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/send_message_attachment_input_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestAttachmentInput_JSONTags` — Expected: FAIL em runtime (struct atual sem tags JSON serializa `Type`/`URL`/`MimeType`...). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `usecase.AttachmentInput`, Task 17 (baseline de compilação do pacote de teste).
- Produces: teste que fixa as tags `type`, `url`, `filename`, `mime_type`, `size_bytes`, `thumbnail_url` (com `omitempty` nos opcionais).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/send_message_attachment_input_test.go`:

```go
package usecase_test

import (
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/stretchr/testify/require"
)

func TestAttachmentInput_JSONTags(t *testing.T) {
	b, err := json.Marshal(usecase.AttachmentInput{
		Type: "image", URL: "https://api.test/x.png", Filename: "x.png",
		MimeType: "image/png", SizeBytes: 10, ThumbnailURL: "https://api.test/t.png",
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image","url":"https://api.test/x.png","filename":"x.png","mime_type":"image/png","size_bytes":10,"thumbnail_url":"https://api.test/t.png"}`, string(b))

	b, err = json.Marshal(usecase.AttachmentInput{Type: "image", URL: "https://api.test/x.png"})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image","url":"https://api.test/x.png"}`, string(b))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run TestAttachmentInput_JSONTags -v`
Expected: FAIL em runtime — `_test.go` mostra `{"Type":"image","URL":...}` em vez das tags.

---

### Task 20: Testes de entrada multimodal do use case (titularidade, escopo, assinatura)

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_test.go`

**Verify:** `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_MultimodalInput'` — Expected: FAIL em runtime (`Execute` ainda não carrega anexos nem propaga erro de lookup). Red baseline desta task; fica verde na Task 22 após Task 21.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 17 (harness `mm*`), Task 16 (`SetMultimodalDeps`).
- Produces: testes de entrega de anexos da mensagem atual: vínculo obrigatório (`msg.ConversationID == conversation.ID`), só última mensagem usuário com anexos, URL assinada na requisição e durável sem query na auditoria, `MessageID` propagado, erro operacional de lookup propaga `failed to load inference message`, referências fora do escopo degradam com nota/log sem aparecer em auditoria, bot não-custom não recebe anexos.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_input_test.go`:

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning(t *testing.T) {
	foreign := &entity.Message{ID: "msg-1", ConversationID: "other-conv", Attachments: []*entity.MessageAttachment{{ID: "att-foreign", Type: "image", MimeType: "image/png", Filename: "f.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/f.png"}}}
	repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": foreign}}
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc, _ := mmSetup(t, "webchat", repo, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, p.lastReq)
	for _, m := range p.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
	assert.Equal(t, "msg-1", p.lastReq.MessageID)

	own := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=old"}}}
	repo2 := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": own}}
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	p2 := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc2, audit := mmSetup(t, "webchat", repo2, p2, newMMStore(), signer)
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc2.Execute(context.Background(), in2)
	require.NoError(t, err)
	last := p2.lastReq.Messages[len(p2.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, "att-1", last.Attachments[0].ID)
	assert.Contains(t, last.Attachments[0].URL, "exp=")
	assert.Contains(t, last.Attachments[0].URL, "sig=")
	for _, m := range p2.lastReq.Messages[:len(p2.lastReq.Messages)-1] {
		assert.Empty(t, m.Attachments)
	}
	require.NotNil(t, audit.last)
	promptJSON, err := json.Marshal(audit.last.Prompt["messages"])
	require.NoError(t, err)
	assert.NotContains(t, string(promptJSON), "exp=")
	assert.NotContains(t, string(promptJSON), "sig=")
	assert.Contains(t, string(promptJSON), "https://api.test/api/v1/media/attachments/tenant-1/a.png")
}

func TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom(t *testing.T) {
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{lookupErr: errors.New("db unavailable")}, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, p.lastReq)

	for _, raw := range []string{
		"https://api.test/api/v1/media/attachments/other/x.png",
		"https://api.test/api/v1/media/inbound/webchat/other/x.png",
		"https://foreign.test/api/v1/media/attachments/tenant-1/x.png",
	} {
		repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "a", Type: "image", URL: raw}}}}}
		pp := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
		u, audit := mmSetup(t, "webchat", repo, pp, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		_, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		last := pp.lastReq.Messages[len(pp.lastReq.Messages)-1]
		require.Empty(t, last.Attachments)
		assert.Contains(t, last.Content, "fora do escopo")
		body, err := json.Marshal(audit.last.Prompt)
		require.NoError(t, err)
		assert.NotContains(t, string(body), raw)
	}

	nonCustom := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}}}}}
	unc, _ := mmSetup(t, "webchat", repo, nonCustom, newMMStore(), nil)
	inc := mmInput()
	inc.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = unc.Execute(context.Background(), inc)
	require.NoError(t, err)
	for _, m := range nonCustom.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_MultimodalInput' -v`
Expected: FAIL em runtime — `failed to load inference message` ausente e anexos não chegam ao provider.

---

### Task 49: Teste do wrapper `ValidateResponses` aceitando mídia

**Depends on:** [48]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_validate_delegate_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestValidateResponses_'` — Expected: FAIL em runtime (o `ValidateResponses` antigo ainda rejeita resposta só de mídia). Red baseline desta task; fica verde na Task 50.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 48 (`ValidateResponsesAndMedia`), Task 46 (tipos).
- Produces: testes do contrato `ValidateResponses`: resposta só de mídia reconhecível (PNG) e `video_url` aceitas; bytes nulos/sem MIME detectável rejeitados; `failed`/`error`, `output_text` null, credencial e `incomplete` preservados.

- [ ] **Step 1: Write the test**

Criar `internal/adapters/ai/custombody/custombody_validate_delegate_test.go`:

```go
package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateResponses_MediaOnlyAndInvalid(t *testing.T) {
	media := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	require.NoError(t, ValidateResponses(&ResponsesResponse{Status: "completed", Output: []ResponsesOutputItem{media}}, ""))

	video := ResponsesOutputItem{Type: "message", Content: []ResponsesContentItem{{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")}}}
	require.NoError(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{video}}, ""))

	zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	undetectable := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)}
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{undetectable}}, ""), ErrInvalidResponse)

	incomplete := &ResponsesResponse{Status: "incomplete", Output: []ResponsesOutputItem{media}}
	require.NoError(t, ValidateResponses(incomplete, ""))

	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Status: "failed", Output: []ResponsesOutputItem{media}}, ""), ErrResponseFailed)
	errRaw := json.RawMessage(`{"message":"x"}`)
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Error: &errRaw, Output: []ResponsesOutputItem{media}}, ""), ErrResponseFailed)
	nullText := &ResponsesResponse{Output: []ResponsesOutputItem{media, {Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: nil}}}}}
	require.ErrorIs(t, ValidateResponses(nullText, ""), ErrInvalidResponse)
	leak := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}}
	require.ErrorIs(t, ValidateResponses(leak, "sk-secret"), ErrCredentialLeak)
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "file_citation", URL: URLValue("https://cdn.example/cite")}}}}}, ""), ErrInvalidResponse)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run TestValidateResponses_MediaOnlyAndInvalid -v`
Expected: FAIL em runtime — `ValidateResponses` rejeita a resposta só de mídia.

---

### Task 56: Testes de entrada multimodal Responses

**Depends on:** [54, 55]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_input_responses_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestMultiInputResponses'` — Expected: FAIL em runtime (mapeamento atual não emite `input_image`/`input_audio`/`input_file`). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `mirResponsesReply` e `micServer`/`micProvider`/`micWAV` do arquivo irmão `multimodal_input_chat_test.go` (Task 55; mesmo pacote de teste; dependência de compilação coberta pela cadeia [54]).
- Produces: testes da matriz Responses (`input_text`, `input_image`, `input_audio` com WAV real e `format.type`, `input_file` com filename; vídeo e áudio com `SizeBytes` 50 MiB → nota de limite; ordem; histórico string; payload texto-only).

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_input_responses_test.go`:

```go
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mirResponsesReply = `{"model":"m","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

func TestMultiInputResponses(t *testing.T) {
	srv, captured := micServer(t, func(w http.ResponseWriter, path string) {
		switch path {
		case "/files/a.wav":
			_, _ = w.Write(micWAV)
		default:
			_, _ = w.Write([]byte(mirResponsesReply))
		}
	})
	p := micProvider(srv, entity.CustomAPIStyleResponses, true)
	req := &service.CompletionRequest{Model: "m", MaxTokens: 20, SystemPrompt: "sys", Messages: []service.Message{
		{Role: "user", Content: "historico"},
		{Role: "user", Content: "analise", Attachments: []service.MediaAttachment{
			{ID: "a1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://cdn.example/a.png"},
			{ID: "a2", Type: "audio", MimeType: "audio/wav", Filename: "a.wav", URL: srv.URL + "/files/a.wav"},
			{ID: "a3", Type: "document", MimeType: "text/plain", Filename: "d.txt", URL: "https://cdn.example/d.txt"},
			{ID: "a4", Type: "video", MimeType: "video/mp4", Filename: "v.mp4", URL: "https://cdn.example/v.mp4"},
			{ID: "a5", Type: "audio", MimeType: "audio/mpeg", Filename: "big.mp3", URL: "https://cdn.example/big.mp3", SizeBytes: 50 << 20},
		}},
	}}
	_, err := p.Complete(context.Background(), req)
	require.NoError(t, err)

	got := captured()
	require.Len(t, got, 1)
	require.Equal(t, "/v1/responses", got[0].Path)
	var body struct {
		Model           string `json:"model"`
		MaxOutputTokens int    `json:"max_output_tokens"`
		Input           []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	require.NoError(t, json.Unmarshal(got[0].Body, &body))
	assert.Equal(t, 20, body.MaxOutputTokens)
	require.Len(t, body.Input, 3)
	require.JSONEq(t, `"historico"`, string(body.Input[1].Content))

	var parts []map[string]any
	require.NoError(t, json.Unmarshal(body.Input[2].Content, &parts))
	require.Len(t, parts, 4)
	assert.Equal(t, "input_text", parts[0]["type"])
	text := parts[0]["text"].(string)
	assert.Contains(t, text, "tipo video não suportado")
	assert.Contains(t, text, "tamanho acima do limite")
	assert.Equal(t, "input_image", parts[1]["type"])
	assert.Equal(t, "https://cdn.example/a.png", parts[1]["image_url"])
	assert.Equal(t, "input_audio", parts[2]["type"])
	assert.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(micWAV), parts[2]["audio_url"])
	assert.Equal(t, "audio/wav", parts[2]["format"].(map[string]any)["type"])
	assert.Equal(t, "input_file", parts[3]["type"])
	assert.Equal(t, "https://cdn.example/d.txt", parts[3]["file_url"])
	assert.Equal(t, "d.txt", parts[3]["filename"])
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestMultiInputResponses' -v`
Expected: FAIL em runtime — payload atual não contém `"input_image"`.

---

### Task 60: Testes de extração de saída Chat (por item, alternativas, `video_url`, MIME detectável)

**Depends on:** [54, 55]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_output_chat_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestOutputChat'` — Expected: FAIL em runtime (Chat atual só lê `content` string e ignora mídia). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `micServer`/`micProvider`/`micChatReply` (Task 55).
- Produces: testes de extração Chat: `content` array com texto/imagem/áudio WAV/PDF/vídeo; parte com JSON inválido (`file:123`) isolada sem invalidar válidas; alt `image_url` FTP inválida → `url` válida; `message.audio`/`message.images`; bytes nulos sem MIME descartados com motivo `undetectable_mime` (também com texto presente); só mídia válida aceita; só mídia inválida retorna erro e registra `ai_output_attachment_skipped` sanitizado antes do erro; issues com motivos; credencial (`sk-test`) dividida entre partes de texto é rejeitada com `ErrCredentialLeak` no texto final.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_output_chat_test.go`:

```go
package openai

import (
	"context"
	"encoding/base64"
	"net/http"
	"os"
	"os/exec"
	"testing"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mocPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func outputReplyProvider(t *testing.T, style, reply string) (*Provider, func() []string) {
	t.Helper()
	srv, captured := micServer(t, func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(reply)) })
	return micProvider(srv, style, true), func() []string {
		var out []string
		for _, r := range captured() {
			out = append(out, string(r.Body))
		}
		return out
	}
}

func TestOutputChat_Extraction(t *testing.T) {
	reply := `{
		"model":"m",
		"choices":[{"finish_reason":"stop","message":{"role":"assistant",
			"content":[
				{"type":"text","text":"texto "},
				{"type":"image_url","image_url":{"url":"https://cdn.example/out.png"}},
				{"type":"input_audio","input_audio":{"data":"` + base64.StdEncoding.EncodeToString(micWAV) + `","format":"wav"}},
				{"type":"file","file":{"file_data":"data:application/pdf;base64,` + base64.StdEncoding.EncodeToString([]byte("%PDF-1.4")) + `","filename":"doc.pdf"}},
				{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}},
				{"type":"file","file":123},
				{"type":"image_url","image_url":{"url":"ftp://bad/x.png"}},
				{"type":"audio","data":"!!not-base64!!"},
				{"type":"text","text":"fim"}
			],
			"audio":{"data":"` + base64.StdEncoding.EncodeToString([]byte("ID3mp3")) + `","format":"mp3"},
			"images":[{"image_url":"https://cdn.example/img.jpg"}]
		}}],
		"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}
	}`
	p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
	require.NoError(t, err)
	assert.Equal(t, "texto fim", resp.Content)
	require.Len(t, resp.AttachmentIssues, 3)
	require.Len(t, resp.Attachments, 6)

	assert.Equal(t, "image", resp.Attachments[0].Type)
	assert.Equal(t, "https://cdn.example/out.png", resp.Attachments[0].URL)
	assert.Equal(t, "audio", resp.Attachments[1].Type)
	assert.Equal(t, micWAV, resp.Attachments[1].Data)
	assert.Equal(t, "audio/wav", resp.Attachments[1].MimeType)
	assert.Equal(t, "document", resp.Attachments[2].Type)
	assert.Equal(t, []byte("%PDF-1.4"), resp.Attachments[2].Data)
	assert.Equal(t, "application/pdf", resp.Attachments[2].MimeType)
	assert.Equal(t, "video", resp.Attachments[3].Type)
	assert.Equal(t, "https://cdn.example/v.mp4", resp.Attachments[3].URL)
	assert.Equal(t, "audio", resp.Attachments[4].Type)
	assert.Equal(t, "audio/mpeg", resp.Attachments[4].MimeType)
	assert.Equal(t, "image", resp.Attachments[5].Type)
	assert.Equal(t, "https://cdn.example/img.jpg", resp.Attachments[5].URL)
}

func TestOutputChat_MediaOnlyAlternativesAndUndetectable(t *testing.T) {
	t.Run("media_only_ok", func(t *testing.T) {
		reply := `{"choices":[{"message":{"content":[{"type":"image_url","image_url":{"url":"https://example.test/x.png"}}]}}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
		out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		require.Empty(t, out.Content)
		require.Len(t, out.Attachments, 1)
	})
	t.Run("media_only_malformed", func(t *testing.T) {
		reply := `{"choices":[{"message":{"content":[{"type":"image_url","image_url":{"url":"ftp://example.test/x.png"}}]}}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.Error(t, err)
	})
	t.Run("alternative_valid_after_invalid", func(t *testing.T) {
		reply := `{"choices":[{"message":{"content":[{"type":"image_url","image_url":{"url":"ftp://bad/x.png"},"url":"https://cdn.example/ok.png"}]}}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
		out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		assert.Equal(t, "https://cdn.example/ok.png", out.Attachments[0].URL)
	})
	t.Run("undetectable_bytes_discarded", func(t *testing.T) {
		zeros := base64.StdEncoding.EncodeToString(make([]byte, 24))
		reply := `{"choices":[{"message":{"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + zeros + `"}}]}}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.Error(t, err)
	})
	t.Run("text_plus_undetectable_keeps_reason", func(t *testing.T) {
		zeros := base64.StdEncoding.EncodeToString(make([]byte, 24))
		reply := `{"choices":[{"message":{"content":[{"type":"text","text":"ok"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + zeros + `"}}]}}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
		out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		assert.Equal(t, "ok", out.Content)
		require.Empty(t, out.Attachments)
		require.Len(t, out.AttachmentIssues, 1)
		assert.Equal(t, "undetectable_mime", out.AttachmentIssues[0].Reason)
	})
	t.Run("valid_media_beside_bad_json_part", func(t *testing.T) {
		reply := `{"choices":[{"message":{"content":[{"type":"file","file":123},{"type":"image_url","image_url":{"url":"https://cdn.example/ok.png"}}]}}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
		out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		require.Len(t, out.AttachmentIssues, 1)
		assert.Equal(t, "invalid_part", out.AttachmentIssues[0].Reason)
	})
}

func TestOutputChat_MalformedOuterMedia(t *testing.T) {
	for _, tc := range []struct {
		name, images, wantURL string
	}{
		{"malformed_image_item", `[{"url":123},{"url":"https://cdn.example/outer.png"}]`, "https://cdn.example/outer.png"},
		{"malformed_images_field", `{"url":"https://cdn.example/ignore.png"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"model":"m","choices":[{"message":{"role":"assistant",
				"content":[{"type":"text","text":"ok"},{"type":"image_url","image_url":"https://cdn.example/inner.png"}],
				"audio":{"data":123},"images":` + tc.images + `},"finish_reason":"stop"}]}`
			p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
			out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
			require.NoError(t, err)
			assert.Equal(t, "ok", out.Content)
			want := []string{"https://cdn.example/inner.png"}
			if tc.wantURL != "" {
				want = append(want, tc.wantURL)
			}
			var got []string
			for _, att := range out.Attachments {
				got = append(got, att.URL)
			}
			assert.Equal(t, want, got)
			assert.Equal(t, []service.OutputAttachmentIssue{
				{Index: 2, Reason: "invalid_part"}, {Index: 3, Reason: "invalid_part"},
			}, out.AttachmentIssues)
		})
	}
}

func TestOutputChat_AllInvalidLogsSanitized(t *testing.T) {
	if os.Getenv("AI_OUTPUT_CHAT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOutputChat_AllInvalidLogsSanitized$")
		cmd.Env = append(os.Environ(), "AI_OUTPUT_CHAT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{`"msg":"ai_output_attachment_skipped"`, `"message_id":"m-log"`, `"conversation_id":"conv-log"`, `"attachment_index":1`, `"reason":"undetectable_mime"`} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "sensitive-query-value")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	zeros := base64.StdEncoding.EncodeToString(make([]byte, 24))
	reply := `{"choices":[{"message":{"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + zeros + `"},"filename":"x?sig=sensitive-query-value"}]}}]}`
	p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{MessageID: "m-log", ConversationID: "conv-log", Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
	require.Error(t, err)
}

func TestOutputChat_CredentialSplitAcrossParts(t *testing.T) {
	// "sk-" + "test" only forms the apiKey after the text parts are concatenated;
	// the per-string wire scanner cannot see it, so completeCustomChat must
	// re-check the final text and reject with ErrCredentialLeak.
	reply := `{"model":"m","choices":[{"finish_reason":"stop","message":{"role":"assistant",
		"content":[{"type":"text","text":"sk-"},{"type":"text","text":"test"}]}}]}`
	p, _ := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, reply)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
	require.ErrorIs(t, err, custombody.ErrCredentialLeak)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestOutputChat' -v`
Expected: FAIL em runtime — attachments vazios/no `AttachmentIssues`.

---

### Task 63: Testes do slot de completion (serialização, cancelamento e liberação)

**Depends on:** [54, 55]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_slot_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestProviderSlot'` — Expected: FAIL em runtime (sem slot, a chamada em espera alcança o servidor — `requests` vira 2 — e também não serializa). Red baseline desta task; cobre parte do achado 4.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `micServer`/`micProvider`/`micChatReply`.
- Produces: testes de um slot global por processo com barreiras no servidor de teste: primeira completion bloqueando no servidor mantém `requests == 1` enquanto a segunda espera (cancelada por ctx retorna erro sem alcançar o servidor); cancelar explicitamente a primeira chamada em voo (a que detém o slot) e erro 5xx liberam o slot para a próxima completion. Sem slot o teste fica vermelho de forma demonstrável (a chamada em espera chega ao servidor).

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_slot_test.go`:

```go
package openai

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/require"
)

func TestProviderSlot_SerializesAndReleases(t *testing.T) {
	testReq := func() *service.CompletionRequest {
		return &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}}
	}
	start := func(ctx context.Context, p *Provider) <-chan error {
		done := make(chan error, 1)
		go func() { _, err := p.Complete(ctx, testReq()); done <- err }()
		return done
	}
	wait := func(t *testing.T, done <-chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(2 * time.Second):
			t.Fatal("completion did not return")
			return nil
		}
	}
	verifyReleased := func(t *testing.T, p *Provider) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.NoError(t, wait(t, start(ctx, p)))
	}
	waitStarted := func(t *testing.T, started <-chan struct{}) {
		t.Helper()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("request never reached the HTTP handler")
		}
	}
	t.Run("serializes_and_cancels_waiting", func(t *testing.T) {
		release := make(chan struct{})
		doRelease := sync.OnceFunc(func() { close(release) })
		defer doRelease()
		var mu sync.Mutex
		requests := 0
		firstStarted := make(chan struct{}, 1)
		srv, _ := micServer(t, func(w http.ResponseWriter, path string) {
			mu.Lock()
			requests++
			mu.Unlock()
			select {
			case firstStarted <- struct{}{}:
			default:
			}
			<-release
			_, _ = w.Write([]byte(micChatReply))
		})
		p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
		firstCtx, cancelFirst := context.WithCancel(context.Background())
		defer cancelFirst()
		done := start(firstCtx, p)
		waitStarted(t, firstStarted)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		require.Error(t, wait(t, start(ctx, p)))
		mu.Lock()
		gotRequests := requests
		mu.Unlock()
		require.Equal(t, 1, gotRequests, "waiting call must not reach the server while the first holds the slot")
		doRelease()
		require.NoError(t, wait(t, done))
		verifyReleased(t, p)
	})
	t.Run("cancel_during_request_releases_slot", func(t *testing.T) {
		release := make(chan struct{})
		doRelease := sync.OnceFunc(func() { close(release) })
		defer doRelease()
		started := make(chan struct{}, 1)
		var mu sync.Mutex
		requests := 0
		srv, _ := micServer(t, func(w http.ResponseWriter, path string) {
			mu.Lock()
			requests++
			n := requests
			mu.Unlock()
			if n == 1 {
				select {
				case started <- struct{}{}:
				default:
				}
				<-release
				return
			}
			_, _ = w.Write([]byte(micChatReply))
		})
		p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
		firstCtx, cancelFirst := context.WithCancel(context.Background())
		defer cancelFirst()
		firstDone := start(firstCtx, p)
		waitStarted(t, started)
		cancelFirst()
		require.Error(t, wait(t, firstDone))
		doRelease()
		verifyReleased(t, p)
	})
	t.Run("error_releases_slot", func(t *testing.T) {
		first := true
		srv, _ := micServer(t, func(w http.ResponseWriter, path string) {
			if first {
				first = false
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(micChatReply))
		})
		p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.Error(t, wait(t, start(ctx, p)))
		verifyReleased(t, p)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestProviderSlot' -v`
Expected: FAIL em runtime — segunda chamada não aguarda slot / cancelamento não é respeitado na espera.

---



---

## Phase 8: Nível 8 do grafo

> **Execution:** non-blocking — level 8 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 9 tasks, one subagent each, dispatched as they become available.

### Task 10: Testes de escopo de URL de entrada (`ScopedInputURL`)

**Depends on:** [9]

**Files:**
- Create: `internal/media/urls_test.go`

**Verify:** `go test ./internal/media/... -run TestScopedInputURL` — Expected: FAIL [build failed] — `undefined: ScopedInputURL`. Red baseline (compile-red em `media`; Task 11 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 9 (pacote `media` compilando).
- Produces: testes de `ScopedInputURL`: URL de `LocalClient` `/uploads/media/...` normalizada para `/api/v1/media/...`, chave preservada e assinável, tenant/canal errados rejeitados, origem estranha/`..`/`//`/userinfo rejeitados.

- [ ] **Step 1: Write the failing test**

Criar `internal/media/urls_test.go`:

```go
package media

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScopedInputURLLocalClient(t *testing.T) {
	ctx := context.Background()
	store := storage.NewLocalClient(t.TempDir(), "/uploads/media")
	key := "inbound/webchat/ch-1/a.png"
	raw, err := store.Upload(ctx, key, []byte("fixture"), "image/png")
	require.NoError(t, err)
	durable, ok := ScopedInputURL(raw, "https://api.test", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	require.Equal(t, "https://api.test/api/v1/media/"+key, durable)
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	u, err := url.Parse(signer.SignURL(durable))
	require.NoError(t, err)
	gotKey, ok := storage.MediaKeyFromURL(u.String())
	require.True(t, ok)
	require.Equal(t, key, gotKey)
	require.NoError(t, signer.Verify(gotKey, u.Query().Get("exp"), u.Query().Get("sig")))
	_, ok = ScopedInputURL(raw, "https://api.test", "tenant-1", "webchat", "other")
	require.False(t, ok)
}

func TestScopedInputURLRejectsOutsideScope(t *testing.T) {
	base := "https://api.test"
	for _, raw := range []string{
		"https://other.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/attachments/other/a.png",
		"https://api.test/api/v1/media/attachments/tenant-1/../x.png",
		"//api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://user@api.test/api/v1/media/attachments/tenant-1/a.png",
	} {
		_, ok := ScopedInputURL(raw, base, "tenant-1", "webchat", "ch-1")
		assert.False(t, ok, raw)
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/media/... -run TestScopedInputURL -v`
Expected: FAIL [build failed] — `undefined: ScopedInputURL`.

---

### Task 19: Adicionar tags JSON em `AttachmentInput`

**Depends on:** [18]

**Files:**
- Modify: `internal/application/usecase/send_message.go` — tags JSON em `AttachmentInput`.

**Verify:** `go test ./internal/application/usecase/... -run 'TestAttachmentInput_JSONTags|TestSendMessage'` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 18 (teste).
- Produces: `usecase.AttachmentInput` com tags `type`, `url`, `filename,omitempty`, `mime_type,omitempty`, `size_bytes,omitempty`, `thumbnail_url,omitempty`.

- [ ] **Step 1: Modify the type**

Em `internal/application/usecase/send_message.go`, substituir:

```go
// AttachmentInput represents an attachment to be sent
type AttachmentInput struct {
	Type         string `json:"type"`
	URL          string `json:"url"`
	Filename     string `json:"filename,omitempty"`
	MimeType     string `json:"mime_type,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/application/usecase/... -run 'TestAttachmentInput_JSONTags|TestSendMessage'`
Expected: PASS.

---

### Task 38: Sanitizar filename no sender de email

**Depends on:** [14, 9]

**Files:**
- Modify: `internal/adapters/email/sender.go` — importar `mediafetch "github.com/msgfy/linktor/internal/media"`; em `buildOutboundEmail`, sanitizar o nome retornado pelo fetch (`mediafetch.SafeFilename`, fallback `"file"`). Mantém `outbound.FetchMedia` nesta task.

**Verify:** `go test ./internal/adapters/email/...` — Expected: PASS (teste de filename da Task 14 + suíte existente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 14 (teste), Task 9 (`media.SafeFilename`).
- Produces: `buildOutboundEmail` grava `Attachment.Filename` sanitizado (sem CR/LF/aspas/separadores), impedindo injeção em cabeçalhos MIME do SES e demais providers.

- [ ] **Step 1: Write minimal implementation**

Em `internal/adapters/email/sender.go`, adicionar o import e ajustar o bloco `attach`:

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

No bloco `attach := func(m outbound.Media)`:

```go
	attach := func(m outbound.Media) {
		if m.URL == "" {
			return
		}
		data, name, err := outbound.FetchMedia(ctx, m.URL, m.Filename)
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
		if email.TextBody != "" {
			email.TextBody += "\n"
		}
		email.TextBody += m.URL
		if email.HTMLBody != "" {
			escaped := html.EscapeString(m.URL)
			if u, err := url.Parse(m.URL); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
				escaped = `<a href="` + escaped + `">` + escaped + `</a>`
			}
			email.HTMLBody += `<p>` + escaped + `</p>`
		}
	}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/adapters/email/...`
Expected: PASS.

---

### Task 50: `ValidateResponses` delega para `ValidateResponsesAndMedia`

**Depends on:** [49]

**Files:**
- Modify: `internal/adapters/ai/custombody/custombody.go` — substituir o corpo de `ValidateResponses` por delegação a `ValidateResponsesAndMedia`.

**Verify:** `go test ./internal/adapters/ai/custombody/...` — Expected: PASS (todos os testes do pacote, incluindo o wrapper da Task 49).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 49 (teste), Task 48 (`ValidateResponsesAndMedia`).
- Produces: `ValidateResponses(resp, apiKey)` retorna o mesmo erro de `ValidateResponsesAndMedia` (uma única decodificação/validação; sem segunda extração).

- [ ] **Step 1: Write minimal implementation**

Em `internal/adapters/ai/custombody/custombody.go`, substituir toda a implementação de `ValidateResponses` (incluindo o comentário de contrato) por:

```go
// ValidateResponses enforces the Responses contract on an already-decoded body
// using the same media validation/extraction decision as the adapter.
func ValidateResponses(resp *ResponsesResponse, apiKey string) error {
	_, _, err := ValidateResponsesAndMedia(resp, apiKey)
	return err
}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/adapters/ai/custombody/...`
Expected: PASS.

---

### Task 57: Testes do teto de tamanho em partes por URL (Chat e Responses)

**Depends on:** [54, 55, 56]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_url_limits_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestMultiInputURLKnownSizeCap'` — Expected: FAIL em runtime (URLs com 64 MiB+1 hoje são enviadas sem checar `SizeBytes`). Red baseline desta task; cobre o achado 7.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `micServer`/`micProvider`/`micChatReply`/`mirResponsesReply` dos arquivos irmãos (Tasks 55/56).
- Produces: testes de `SizeBytes` conhecido > 64 MiB degradando imagens (Chat e Responses) e documento (Responses) sem aparecer no body; `SizeBytes` 0/ausente enviado como URL.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_url_limits_test.go`:

```go
package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiInputURLKnownSizeCap(t *testing.T) {
	srv, captured := micServer(t, func(w http.ResponseWriter, path string) {
		if strings.HasSuffix(path, "/responses") {
			_, _ = w.Write([]byte(mirResponsesReply))
			return
		}
		_, _ = w.Write([]byte(micChatReply))
	})

	// Chat image URL above 64 MiB is degraded without download.
	p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x", Attachments: []service.MediaAttachment{
		{ID: "img", Type: "image", MimeType: "image/png", Filename: "big.png", URL: "https://cdn.example/big.png", SizeBytes: (64 << 20) + 1},
	}}}})
	require.NoError(t, err)
	got := captured()[0]
	var chatBody struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(got.Body, &chatBody))
	var chatContent string
	require.NoError(t, json.Unmarshal(chatBody.Messages[0].Content, &chatContent))
	assert.Contains(t, chatContent, "tamanho acima do limite")
	assert.NotContains(t, string(got.Body), "https://cdn.example/big.png")

	// Responses image/doc URLs above the cap degrade; unknown size (0) is sent.
	p2 := micProvider(srv, entity.CustomAPIStyleResponses, true)
	_, err = p2.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x", Attachments: []service.MediaAttachment{
		{ID: "img", Type: "image", MimeType: "image/png", Filename: "big.png", URL: "https://cdn.example/big.png", SizeBytes: (64 << 20) + 1},
		{ID: "doc", Type: "document", MimeType: "application/pdf", Filename: "big.pdf", URL: "https://cdn.example/big.pdf", SizeBytes: (64 << 20) + 1},
		{ID: "unknown", Type: "image", MimeType: "image/png", Filename: "u.png", URL: "https://cdn.example/u.png"},
	}}}})
	require.NoError(t, err)
	got2 := captured()[1]
	var respBody struct {
		Input []struct {
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	require.NoError(t, json.Unmarshal(got2.Body, &respBody))
	assert.Contains(t, string(got2.Body), "tamanho acima do limite")
	assert.Contains(t, string(got2.Body), `"image_url":"https://cdn.example/u.png"`)
	assert.NotContains(t, string(got2.Body), "https://cdn.example/big.pdf")
	assert.NotContains(t, string(got2.Body), "https://cdn.example/big.png")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestMultiInputURLKnownSizeCap' -v`
Expected: FAIL em runtime — URLs grandes aparecem no body.

---

### Task 58: Teste de regressão byte a byte do payload texto-only (adapter custom)

**Depends on:** [54, 55, 56]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_text_only_regression_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestMultiInput_TextOnlyPayloadByteIdentical'` — Expected: PASS (guarda de regressão contra o roteamento custom; deve continuar verde após a Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `micServer`/`micProvider`/`micChatReply`/`mirResponsesReply`.
- Produces: prova de payload texto-only byte a byte nos dois estilos custom e de que `CustomEndpoint == false` (OpenAI nativo) ignora `Message.Attachments`.

- [ ] **Step 1: Write the regression test**

Criar `internal/adapters/ai/openai/multimodal_text_only_regression_test.go`:

```go
package openai

import (
	"context"
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/require"
)

func TestMultiInput_TextOnlyPayloadByteIdentical(t *testing.T) {
	t.Run("custom_chat", func(t *testing.T) {
		srv, captured := micServer(t, func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(micChatReply)) })
		p := micProvider(srv, entity.CustomAPIStyleChatCompletions, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.2, SystemPrompt: "sys",
			Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		require.Equal(t, `{"model":"m","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`, string(captured()[0].Body))
	})
	t.Run("custom_responses", func(t *testing.T) {
		srv, captured := micServer(t, func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(mirResponsesReply)) })
		p := micProvider(srv, entity.CustomAPIStyleResponses, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 20, Temperature: 0.2, SystemPrompt: "sys",
			Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		require.Equal(t, `{"model":"m","input":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_output_tokens":20}`, string(captured()[0].Body))
	})
	t.Run("native_openai_ignores_attachments", func(t *testing.T) {
		srv, captured := micServer(t, func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(micChatReply)) })
		p := micProvider(srv, "", false)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.2, SystemPrompt: "sys",
			Messages: []service.Message{{Role: "user", Content: "hi", Attachments: []service.MediaAttachment{
				{ID: "a1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://cdn.example/a.png"},
			}}},
		})
		require.NoError(t, err)
		require.Equal(t, `{"model":"m","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`, string(captured()[0].Body))
	})
}
```

- [ ] **Step 2: Run the test and record the passing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestMultiInput_TextOnlyPayloadByteIdentical' -v`
Expected: PASS.

---

### Task 61: Testes de extração de saída Responses (mídia reconhecível, `video_url`, descartes)

**Depends on:** [54, 55, 60, 46]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_output_responses_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestOutputResponses'` — Expected: FAIL em runtime (Responses atual só extrai `output_text` e rejeita mídia só; resposta mista não isola parte inválida; descarte final não é logado). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `outputReplyProvider`/`mocPNG`/`micWAV` (Task 60); `mirResponsesReply` (Task 56); Task 46 (`ResponsesOutputItem.UnmarshalJSON` isolado por parte, pressuposto pelo baseline de resposta mista).
- Produces: testes de extração Responses via provider: `output_text` + mídia em ordem, `image_generation_call` completed/failed/in_progress, alternativa URL inválida→válida, `video_url` lido do campo, bytes nulos (`data` sem MIME) → `undetectable_mime`, citações não viram anexo, só mídia reconhecível aceita (filenames `image-1`/`image-2`), só mídia malformada retorna erro; resposta MISTA (parte de mídia com campo de tipo errado + texto válido + mídia válida) preserva texto/mídia e descarta só a parte inválida, mantendo `output_text` malformado rejeitado; log sanitizado `ai_output_attachment_skipped` quando toda a mídia é inválida e a resposta inteira é rejeitada.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_output_responses_test.go`:

```go
package openai

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOutputResponses_Extraction(t *testing.T) {
	reply := `{
		"model":"m","status":"completed",
		"usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5},
		"output":[
			{"type":"message","content":[
				{"type":"output_text","text":"veja "},
				{"type":"output_image","image_url":"ftp://bad/x","url":"https://cdn.example/resp.png"},
				{"type":"input_file","file_data":"data:application/pdf;base64,` + base64.StdEncoding.EncodeToString([]byte("%PDF-1.4")) + `","filename":"r.pdf"},
				{"type":"output_audio","audio_url":"data:audio/wav;base64,` + base64.StdEncoding.EncodeToString(micWAV) + `"},
				{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}},
				{"type":"output_text","text":"fim","annotations":[{"type":"url_citation","url":"https://cdn.example/citation"}]}
			]},
			{"type":"image_generation_call","status":"completed","result":"` + mocPNG + `"},
			{"type":"image_generation_call","status":"failed","result":"` + mocPNG + `"},
			{"type":"image_generation_call","status":"in_progress"},
			{"type":"image_generation_call","status":"completed","result":"!!not-base64!!"},
			{"type":"message","content":[{"type":"output_image","data":"` + base64.StdEncoding.EncodeToString(make([]byte, 24)) + `"}]}
		]
	}`
	p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
	require.NoError(t, err)
	assert.Equal(t, "veja fim", resp.Content)
	require.Len(t, resp.Attachments, 5)
	require.Len(t, resp.AttachmentIssues, 4)
	assert.Equal(t, "image", resp.Attachments[0].Type)
	assert.Equal(t, "https://cdn.example/resp.png", resp.Attachments[0].URL)
	assert.Equal(t, "document", resp.Attachments[1].Type)
	assert.Equal(t, []byte("%PDF-1.4"), resp.Attachments[1].Data)
	assert.Equal(t, "audio", resp.Attachments[2].Type)
	assert.Equal(t, micWAV, resp.Attachments[2].Data)
	assert.Equal(t, "video", resp.Attachments[3].Type)
	assert.Equal(t, "https://cdn.example/v.mp4", resp.Attachments[3].URL)
	assert.Equal(t, "image", resp.Attachments[4].Type)
	assert.Equal(t, "image/png", resp.Attachments[4].MimeType)
	assert.Equal(t, "image-1.png", resp.Attachments[4].Filename)
	assert.Equal(t, int64(len(resp.Attachments[4].Data)), resp.Attachments[4].SizeBytes)
	for _, att := range resp.Attachments {
		assert.NotEqual(t, "https://cdn.example/citation", att.URL)
	}
	var reasons []string
	for _, issue := range resp.AttachmentIssues {
		reasons = append(reasons, issue.Reason)
	}
	assert.Contains(t, reasons, "undetectable_mime")
}

func TestOutputResponses_MediaOnlyAndMalformed(t *testing.T) {
	t.Run("media_only_accepted", func(t *testing.T) {
		reply := `{"model":"m","status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"` + mocPNG + `"},{"type":"image_generation_call","status":"completed","result":"` + mocPNG + `"}],"usage":{"total_tokens":1}}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		assert.Equal(t, "", resp.Content)
		require.Len(t, resp.Attachments, 2)
		assert.Equal(t, "image-1.png", resp.Attachments[0].Filename)
		assert.Equal(t, "image-2.png", resp.Attachments[1].Filename)
	})
	t.Run("malformed_media_only_invalid", func(t *testing.T) {
		reply := `{"model":"m","status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"!!not-base64!!"}],"usage":{"total_tokens":1}}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.Error(t, err)
	})
}

func TestOutputResponses_MixedInvalidPart(t *testing.T) {
	t.Run("invalid_media_part_keeps_text_and_valid_media", func(t *testing.T) {
		reply := `{"model":"m","status":"completed","output":[
			{"type":"message","content":[
				{"type":"output_text","text":"ok "},
				{"type":"output_image","data":123,"mime_type":"image/png"},
				{"type":"output_image","image_url":"https://cdn.example/ok.png"},
				{"type":"output_text","text":"fim"}
			]},
			{"type":"image_generation_call","status":123,"result":"` + mocPNG + `"},
			{"type":"image_generation_call","status":"completed","result":"` + mocPNG + `"}
		],"usage":{"total_tokens":7}}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		assert.Equal(t, "ok fim", resp.Content)
		require.Len(t, resp.Attachments, 2)
		assert.Equal(t, "https://cdn.example/ok.png", resp.Attachments[0].URL)
		assert.Equal(t, "image-1.png", resp.Attachments[1].Filename)
		require.Len(t, resp.AttachmentIssues, 2)
		assert.Equal(t, 1, resp.AttachmentIssues[0].Index)
		assert.Equal(t, "invalid_media", resp.AttachmentIssues[0].Reason)
		assert.Equal(t, 3, resp.AttachmentIssues[1].Index)
		assert.Equal(t, "invalid_media", resp.AttachmentIssues[1].Reason)
	})
	t.Run("malformed_output_text_still_rejected", func(t *testing.T) {
		reply := `{"model":"m","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":123}]}]}`
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.Error(t, err)
	})
}

func TestOutputResponses_AllInvalidLogsSanitized(t *testing.T) {
	if os.Getenv("AI_OUTPUT_RESP_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOutputResponses_AllInvalidLogsSanitized$")
		cmd.Env = append(os.Environ(), "AI_OUTPUT_RESP_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{`"msg":"ai_output_attachment_skipped"`, `"message_id":"m-log"`, `"conversation_id":"conv-log"`, `"attachment_index":1`, `"reason":"undetectable_mime"`} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "sensitive-query-value")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	zeros := base64.StdEncoding.EncodeToString(make([]byte, 24))
	reply := `{"model":"m","status":"completed","output":[{"type":"message","content":[{"type":"output_image","filename":"x?sig=sensitive-query-value","data":"` + zeros + `","mime_type":"image/png"}]}]}`
	p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{MessageID: "m-log", ConversationID: "conv-log", Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
	require.Error(t, err)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestOutputResponses' -v`
Expected: FAIL em runtime — mídia só / mídia em `output[].content[]` não suportada.

---

### Task 62: Testes do orçamento de corpo 88 MiB (fixture com mídia reconhecível)

**Depends on:** [54, 60]

**Files:**
- Create: `internal/adapters/ai/openai/multimodal_budget_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/... -run 'TestCustomSuccessBodyBudget'` — Expected: FAIL em runtime (limite atual 4 MiB; resposta >4 MiB/88 MiB rejeitada; request >4 MiB). Red baseline desta task; fixture de limite usa bytes com assinatura PNG reconhecível (não bytes nulos), conforme achado 2.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 54; `outputReplyProvider` (Task 60).
- Produces: testes de resposta exatamente em 88 MiB com 64 MiB de mídia PNG reconhecível aceita, acima de 88 MiB falha `could not read custom OpenAI response`, agregado inline 32 MiB + 32 MiB+1 mantém 1 anexo e 1 issue, request acima de 88 MiB falha `request exceeds body budget` sem enviar HTTP.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/openai/multimodal_budget_test.go`:

```go
package openai

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/require"
)

func mbgInline(size int) string {
	data := make([]byte, size)
	copy(data, []byte("\x89PNG\r\n\x1a\n"))
	return base64.StdEncoding.EncodeToString(data)
}

func TestCustomSuccessBodyBudget(t *testing.T) {
	const wireLimit = 88 << 20
	const mediaLimit = 64 << 20
	prefix, suffix := `{"status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"`, `"}]}`
	t.Run("exact-wire-limit", func(t *testing.T) {
		reply := prefix + mbgInline(mediaLimit) + suffix
		reply += strings.Repeat(" ", wireLimit-len(reply))
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		require.Len(t, out.Attachments[0].Data, mediaLimit)
	})
	t.Run("above-wire-limit", func(t *testing.T) {
		reply := prefix + mbgInline(mediaLimit) + suffix
		reply += strings.Repeat(" ", wireLimit+1-len(reply))
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.ErrorContains(t, err, "could not read custom OpenAI response")
	})
	t.Run("aggregate-inline-limit", func(t *testing.T) {
		result := func(n int) string {
			return `{"type":"image_generation_call","status":"completed","result":"` + mbgInline(n) + `"}`
		}
		reply := `{"status":"completed","output":[` + result(32<<20) + `,` + result((32<<20)+1) + `]}`
		require.Less(t, len(reply), wireLimit)
		p, _ := outputReplyProvider(t, entity.CustomAPIStyleResponses, reply)
		out, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "m", Messages: []service.Message{{Role: "user", Content: "x"}}})
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		require.Len(t, out.AttachmentIssues, 1)
	})
	t.Run("aggregate-request-wire-limit", func(t *testing.T) {
		p, requests := outputReplyProvider(t, entity.CustomAPIStyleChatCompletions, `{}`)
		req := &service.CompletionRequest{Model: "m", SystemPrompt: strings.Repeat("s", 45<<20), Messages: []service.Message{{Role: "user", Content: strings.Repeat("x", 44<<20)}}}
		_, err := p.Complete(context.Background(), req)
		require.ErrorContains(t, err, "request exceeds body budget")
		require.Empty(t, requests())
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestCustomSuccessBodyBudget' -v`
Expected: FAIL em runtime — `could not read custom OpenAI response` / `request exceeds body budget` divergentes.

---

### Task 73: Implementar slot de completion custom cancelável

**Depends on:** [63, 54]

**Files:**
- Create: `internal/adapters/ai/openai/completion_slot.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken'` — Expected: PASS (compila; slot passa a ser exercitado na Task 76/77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 63 (testes de slot), Task 54 (tipos).
- Produces: `customCompletionSlot = make(chan struct{}, 1)` e `acquireCustomCompletionSlot(ctx) (func(), error)` — checa `ctx.Err()` antes/depois de adquirir, espera cancelável, release idempotente seguro para `defer`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/completion_slot.go`:

```go
package openai

import "context"

// customCompletionSlot admits one custom completion per process so the
// transient memory of body build, scan and decode stays bounded. Wait and work
// honor ctx; the slot is always released on return/error/cancel.
var customCompletionSlot = make(chan struct{}, 1)

func acquireCustomCompletionSlot(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case customCompletionSlot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-customCompletionSlot
			return nil, err
		}
		return func() { <-customCompletionSlot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS.

---



---

## Phase 9: Nível 9 do grafo

> **Execution:** non-blocking — level 9 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 11: Implementar `ProxyURL` e `ScopedInputURL`

**Depends on:** [10]

**Files:**
- Create: `internal/media/urls.go`

**Verify:** `go test ./internal/media/... -run TestScopedInputURL` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 10 (testes), `storage.MediaProxyPath`/`storage.MediaKeyFromURL`.
- Produces: `media.ProxyURL(base, key string) string`; `media.ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool)` — autoriza origem configurada ou path local, canonicaliza `/uploads/media/`→`/api/v1/media/`, rejeita `..`, `//`, userinfo, host estranho, chave fora de `attachments/<tenant>/...` ou `inbound/<tipo>/<canal>/...`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/media/urls.go`:

```go
package media

import (
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/infrastructure/storage"
)

// ProxyURL builds the durable media-proxy URL for a stored key.
func ProxyURL(base, key string) string {
	return strings.TrimRight(base, "/") + (&url.URL{Path: storage.MediaProxyPath + key}).EscapedPath()
}

// ScopedInputURL trusts only the configured API origin or a root-relative
// stored path. LocalClient's default path maps to the identical proxy key.
func ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool) {
	u, err := url.Parse(raw)
	origin, baseErr := url.Parse(base)
	if err != nil || baseErr != nil || origin.User != nil ||
		(origin.Scheme != "https" && origin.Scheme != "http") || origin.Hostname() == "" ||
		(origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.Fragment != "" ||
		u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.HasPrefix(raw, "//") {
		return "", false
	}
	if u.IsAbs() && (!strings.EqualFold(u.Scheme, origin.Scheme) || !strings.EqualFold(u.Host, origin.Host)) {
		return "", false
	}
	if !u.IsAbs() && u.Host != "" {
		return "", false
	}
	proxyPath := u.Path
	if localKey, ok := strings.CutPrefix(proxyPath, "/uploads/media/"); ok {
		proxyPath = storage.MediaProxyPath + localKey
	}
	if !strings.HasPrefix(proxyPath, storage.MediaProxyPath) {
		return "", false
	}
	key, ok := storage.MediaKeyFromURL((&url.URL{Path: proxyPath}).String())
	if !ok || strings.Contains(key, "\\") {
		return "", false
	}
	segments := strings.Split(key, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", false
		}
	}
	if tenant != "" && len(segments) > 2 && segments[0] == "attachments" && segments[1] == tenant ||
		channelID != "" && len(segments) > 3 && segments[0] == "inbound" && segments[1] == channelType && segments[2] == channelID {
		return ProxyURL(base, key), true
	}
	return "", false
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/media/... -run TestScopedInputURL -v`
Expected: PASS.

---

### Task 51: Teste do teto de tokens no scanner de completion

**Depends on:** [50]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_scan_limit_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestScanCompletionJSON_Limit` — Expected: FAIL [build failed] — `undefined: ScanCompletionJSON`. Red baseline (compile-red em `custombody`; Task 52 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 46/48/50 (pacote `custombody` compilando).
- Produces: testes de `ScanCompletionJSON`: aceita JSON pequeno, rejeita >32.768 tokens com `ErrInvalidResponse`; preserva duplicidade para `strict`/`apiKey != ""`, mantém `ScanJSON` estrito e permite duplicata em `ScanCompletionJSON(strict=false, apiKey="")` (Chat tokenless legado).

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_scan_limit_test.go`:

```go
package custombody

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScanCompletionJSON_Limit(t *testing.T) {
	require.NoError(t, ScanCompletionJSON([]byte(`{"a":"x"}`), "", true))
	require.NoError(t, ScanCompletionJSON([]byte(`{"a":"x"}`), "sk-test", false))

	many := make([]byte, 0, 100000)
	many = append(many, '[')
	for i := 0; i < 32770; i++ {
		if i > 0 {
			many = append(many, ',')
		}
		many = append(many, '1')
	}
	many = append(many, ']')
	require.ErrorIs(t, ScanCompletionJSON(many, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(many, "", false), ErrInvalidResponse)

	dup := []byte(`{"a":1,"a":2}`)
	require.NoError(t, ScanCompletionJSON(dup, "", false))
	require.ErrorIs(t, ScanCompletionJSON(dup, "sk-test", false), ErrInvalidResponse)
	require.ErrorIs(t, ScanJSON(dup, ""), ErrInvalidResponse)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run TestScanCompletionJSON_Limit -v`
Expected: FAIL [build failed] — `undefined: ScanCompletionJSON`.

---



---

## Phase 10: Nível 10 do grafo

> **Execution:** non-blocking — level 10 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 12: Testes do helper de fetch e erro sanitizado

**Depends on:** [11]

**Files:**
- Create: `internal/media/fetch_test.go`

**Verify:** `go test ./internal/media/... -run 'TestFetchMedia|TestErrorReason'` — Expected: FAIL [build failed] — `undefined: FetchMedia`/`ErrTooLarge`/`ErrInvalidURL`. Red baseline (compile-red em `media`; Task 13 fecha imediatamente; `MaxMediaBytes` já existe desde a Task 5).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 11 (pacote compilando).
- Produces: testes migrados de `outbound/fetch_test` + teto real 64 MiB (`TestFetchMediaWithPolicy_ActualLimit`), política de egresso bloqueando/permitindo localhost, cancelamento de ctx em `FetchMediaWithPolicy`, `FetchMedia` legado (bytes/filename/fallback, non-2xx, URL inválida) e `ErrorReason` sanitizado.

- [ ] **Step 1: Write the failing test**

Criar `internal/media/fetch_test.go`:

```go
package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchMediaWithPolicy_ActualLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		block := strings.Repeat("x", 1<<20)
		for i := 0; i < 64; i++ {
			if _, err := io.WriteString(w, block); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, "x")
	}))
	t.Cleanup(srv.Close)
	_, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true})
	require.ErrorIs(t, err, ErrTooLarge)
}

func TestFetchMediaReturnsBytesAndFilename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("PNGDATA"))
	}))
	defer srv.Close()

	data, name, err := FetchMedia(context.Background(), srv.URL+"/media/pic.png", "")
	require.NoError(t, err)
	assert.Equal(t, "PNGDATA", string(data))
	assert.Equal(t, "pic.png", name)

	_, name, err = FetchMedia(context.Background(), srv.URL+"/media/pic.png", "custom.bin")
	require.NoError(t, err)
	assert.Equal(t, "custom.bin", name)
}

func TestFetchMediaErrorsOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	_, _, err := FetchMedia(context.Background(), srv.URL, "")
	assert.Error(t, err)
}

func TestFetchMediaErrorsOnInvalidURL(t *testing.T) {
	_, _, err := FetchMedia(context.Background(), "ftp://example.com/a.png", "")
	assert.ErrorIs(t, err, ErrInvalidURL)
	assert.Equal(t, "invalid_url", ErrorReason(err))
}

func TestFetchMediaWithPolicy_BlocksLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	_, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: false})
	assert.Error(t, err)
	assert.Equal(t, "fetch_failed", ErrorReason(err))
}

func TestFetchMediaWithPolicy_AllowsLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	data, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true})
	require.NoError(t, err)
	assert.Equal(t, "ok", string(data))
}

func TestFetchMediaWithPolicy_ContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, err := FetchMediaWithPolicy(ctx, srv.URL, "", egress.Policy{AllowLocal: true})
	assert.Error(t, err)
}

func TestErrorReason(t *testing.T) {
	assert.Equal(t, "", ErrorReason(nil))
	assert.Equal(t, "too_large", ErrorReason(ErrTooLarge))
	assert.Equal(t, "invalid_url", ErrorReason(ErrInvalidURL))
	assert.Equal(t, "fetch_failed", ErrorReason(errors.New("boom https://secret.example/x")))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/media/... -run 'TestFetchMedia|TestErrorReason' -v`
Expected: FAIL [build failed] — `undefined: FetchMedia`.

---

### Task 21: Implementar carga de anexos da mensagem atual (use case)

**Depends on:** [20, 3, 11]

**Files:**
- Create: `internal/application/usecase/multimodal_input.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope'` — Expected: PASS (compila; os testes de entrada ficam verdes na Task 22 ao ligar no `Execute`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 20 (testes), Task 3 (`service.MediaAttachment`), Task 11 (`media.ScopedInputURL`), `errors.AppError`/`ErrCodeMessageNotFound`.
- Produces: `(*GenerateAIResponseUseCase).prepareInputMessages(ctx, input, conversation, channel, bot, messages) (preparedInput, error)` com `auditMessages`/`requestMessages`; `appendResponseNotes(base string, notes []string) string`. Carrega `FindByID`, valida vínculo, distingue operacional (`failed to load inference message`) de ausência, autoriza escopo, assina cópia de request (`mediaSigner.SignURL` nil-safe) mantendo auditoria com URL durável, loga não-custom, adiciona notas de fora-do-escopo.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/multimodal_input.go`:

```go
package usecase

import (
	"context"
	stderrors "errors"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

type preparedInput struct {
	auditMessages   []service.Message
	requestMessages []service.Message
}

// prepareInputMessages loads only the triggering message's attachments, checks
// ownership and media scope, and builds the signed request copy while keeping
// the audit slice with durable unsigned URLs.
func (uc *GenerateAIResponseUseCase) prepareInputMessages(
	ctx context.Context,
	input *GenerateAIResponseInput,
	conversation *entity.Conversation,
	channel *entity.Channel,
	bot *entity.Bot,
	messages []service.Message,
) (preparedInput, error) {
	if input.MessageID != "" && bot.Provider == entity.AIProviderCustom && uc.messageRepo == nil {
		return preparedInput{}, errors.New(errors.ErrCodeInternal, "multimodal message repository is not configured")
	}
	var auditAttachments, requestAttachments []service.MediaAttachment
	var rejectedInputNotes []string
	if input.MessageID != "" && uc.messageRepo != nil {
		msg, mErr := uc.messageRepo.FindByID(ctx, input.MessageID)
		fields := []zap.Field{zap.String("message_id", input.MessageID), zap.String("conversation_id", conversation.ID)}
		var appErr *errors.AppError
		switch {
		case mErr != nil && (!stderrors.As(mErr, &appErr) || appErr.Code != errors.ErrCodeMessageNotFound):
			logger.Error("ai_attachment_message_lookup_failed", fields...)
			return preparedInput{}, errors.Wrap(mErr, errors.ErrCodeInternal, "failed to load inference message")
		case msg == nil || mErr != nil:
			logger.Warn("ai_attachment_message_missing", fields...)
		case msg.ConversationID != conversation.ID:
			logger.Warn("ai_attachment_message_unlinked", fields...)
		default:
			if bot.Provider == entity.AIProviderCustom {
				for _, att := range msg.Attachments {
					if att == nil {
						continue
					}
					base := service.MediaAttachment{
						ID: att.ID, Type: att.Type, MimeType: att.MimeType, Filename: att.Filename,
						SizeBytes: att.SizeBytes,
					}
					durable, allowed := media.ScopedInputURL(att.URL, uc.mediaBase, input.TenantID, string(channel.Type), channel.ID)
					if !allowed {
						rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]")
						logger.Warn("ai_attachment_degraded", append(fields,
							zap.String("reason", "media_out_of_scope"), zap.String("attachment_id", att.ID))...)
						continue
					}
					audit := base
					audit.URL = durable
					auditAttachments = append(auditAttachments, audit)
					signed := base
					signed.URL = uc.mediaSigner.SignURL(durable)
					requestAttachments = append(requestAttachments, signed)
				}
			} else if len(msg.Attachments) > 0 {
				logger.Warn("ai_attachment_not_forwarded_non_custom",
					zap.String("provider", string(bot.Provider)),
					zap.String("message_id", input.MessageID),
					zap.String("conversation_id", input.ConversationID),
					zap.Int("attachments", len(msg.Attachments)))
			}
		}
	}

	auditMessages := append([]service.Message(nil), messages...)
	if len(auditAttachments) > 0 && len(auditMessages) > 0 && auditMessages[len(auditMessages)-1].Role == "user" {
		auditMessages[len(auditMessages)-1].Attachments = auditAttachments
	}
	if len(rejectedInputNotes) > 0 && len(auditMessages) > 0 {
		last := &auditMessages[len(auditMessages)-1]
		last.Content = appendResponseNotes(last.Content, rejectedInputNotes)
	}
	requestMessages := append([]service.Message(nil), auditMessages...)
	if len(requestAttachments) > 0 && len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
		requestMessages[len(requestMessages)-1].Attachments = requestAttachments
	}
	return preparedInput{auditMessages: auditMessages, requestMessages: requestMessages}, nil
}

func appendResponseNotes(base string, notes []string) string {
	if len(notes) == 0 {
		return base
	}
	joined := strings.Join(notes, "\n")
	if base == "" {
		return joined
	}
	return base + "\n" + joined
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope' -v`
Expected: PASS (baseline existente; `TestGenerateAIResponse_MultimodalInput_*` fica verde na Task 22).

---

### Task 37: Mapeamento multimodal no caminho legado `processAIMessage`

**Depends on:** [36, 11]

**Files:**
- Modify: `internal/application/service/bot.go` — `SetMediaSigner`; mapeamento de `message.Attachments` para última mensagem usuário quando custom e vinculada; log para não-custom; `MessageID` no `CompletionRequest`.

**Verify:** `go test ./internal/application/service/...` — Expected: PASS (teste legado + suíte existente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 36 (teste), Task 3 (`MediaAttachment`), Task 11 (`media.ScopedInputURL`), `storage.Signer.SignURL` nil-safe.
- Produces: `(*BotServiceImpl).SetMediaSigner(signer *storage.MediaSigner, mediaBase string)`; `processAIMessage` usa `media.ScopedInputURL`, anexa cópias assinadas à última mensagem usuário, degrada fora-do-escopo com nota/log, loga `ai_attachment_not_forwarded_non_custom` para não-custom e preenche `MessageID` (helper `messageID`).

- [ ] **Step 1: Write minimal implementation**

Em `internal/application/service/bot.go`:
- ampliar imports com `storageLib "github.com/msgfy/linktor/internal/infrastructure/storage"` e `"github.com/msgfy/linktor/internal/media"`;
- adicionar campos `mediaSigner *storageLib.MediaSigner` e `mediaBase string` ao struct `BotServiceImpl`;
- adicionar o setter:

```go
// SetMediaSigner installs the optional media URL signer for the legacy
// processAIMessage input attachments (nil-safe). Must be called before the
// first ProcessMessage on a custom bot.
func (s *BotServiceImpl) SetMediaSigner(signer *storageLib.MediaSigner, mediaBase string) {
	s.mediaSigner = signer
	s.mediaBase = mediaBase
}
```

Em `processAIMessage`, após `tools := bot.GetTools()` e antes de montar `CompletionRequest`, inserir:

```go
	requestMessages := append([]Message(nil), messages...)
	if message != nil && message.ConversationID == conversation.ID && len(message.Attachments) > 0 {
		if bot.Provider != entity.AIProviderCustom {
			logger.Warn("ai_attachment_not_forwarded_non_custom",
				zap.String("provider", string(bot.Provider)),
				zap.String("message_id", message.ID),
				zap.String("conversation_id", conversation.ID),
				zap.Int("attachments", len(message.Attachments)))
		} else if len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
			channelType := ""
			if s.channelRepo != nil {
				if ch, err := s.channelRepo.FindByID(ctx, conversation.ChannelID); err == nil && ch != nil && ch.TenantID == conversation.TenantID {
					channelType = string(ch.Type)
				}
			}
			atts := make([]MediaAttachment, 0, len(message.Attachments))
			for _, att := range message.Attachments {
				if att == nil {
					continue
				}
				durable, allowed := media.ScopedInputURL(att.URL, s.mediaBase, conversation.TenantID, channelType, conversation.ChannelID)
				if !allowed {
					requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"
					logger.Warn("ai_attachment_degraded", zap.String("reason", "media_out_of_scope"),
						zap.String("message_id", message.ID), zap.String("conversation_id", conversation.ID), zap.String("attachment_id", att.ID))
					continue
				}
				atts = append(atts, MediaAttachment{
					ID: att.ID, Type: att.Type, MimeType: att.MimeType, Filename: att.Filename,
					URL: s.mediaSigner.SignURL(durable), SizeBytes: att.SizeBytes,
				})
			}
			requestMessages[len(requestMessages)-1].Attachments = atts
		}
	}
```

No `provider.Complete(...)`, trocar `Messages: messages` por `Messages: requestMessages` e adicionar `MessageID: messageID(message)`. Adicionar o helper perto de `processAIMessage`:

```go
func messageID(message *entity.Message) string {
	if message == nil {
		return ""
	}
	return message.ID
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/application/service/...`
Expected: PASS.

---

### Task 52: Implementar `ScanCompletionJSON` com teto de tokens

**Depends on:** [51]

**Files:**
- Modify: `internal/adapters/ai/custombody/custombody.go` — `ScanCompletionJSON(respBody, apiKey, strict)`; `scanJSON` com `maxTokens`; limite de 32.768 tokens no scanner de completion; duplicidade exigida apenas quando `strict || apiKey != ""`; wrappers `ScanJSON`/`ScanLegacyJSON` preservados (cap 0).

**Verify:** `go test ./internal/adapters/ai/custombody/...` — Expected: PASS (todos os testes do pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 51 (testes), Task 50 (pacote compilando).
- Produces: `custombody.ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error` com limite 32768 tokens; `ScanJSON`/`ScanLegacyJSON` mantêm comportamento (sem teto) e compatibilidade de duplicidade.

- [ ] **Step 1: Write minimal implementation**

Em `internal/adapters/ai/custombody/custombody.go`:

```go
// ScanJSON scans the raw JSON token stream: every string value is checked
// against the credential (when non-empty) and duplicate keys in the same object
// are rejected, so duplicate keys cannot hide a credential, a failed status or
// an in-band error from the final decode. Field names are keys, never values.
// Requires one complete JSON value. Keys use encoding/json Unicode folding.
func ScanJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, true, 0)
}

// ScanLegacyJSON preserves literal duplicate-key checks for authenticated
// custom Chat Completions and Embeddings.
func ScanLegacyJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, false, 0)
}

// ScanCompletionJSON is the custom completion scanner: it keeps the duplicate
// key/credential checks and caps the token count so a body near the wire limit
// cannot amplify into millions of tiny tokens/parts.
func ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error {
	return scanJSON(respBody, apiKey, strict, 32768)
}
```

Na função `scanJSON`, alterar assinatura e laço:

```go
func scanJSON(respBody []byte, apiKey string, strict bool, maxTokens int) error {
	type frame struct {
		object    bool
		keys      map[string]bool
		expectKey bool
	}
	var stack []frame
	seenRoot := false
	dec := json.NewDecoder(bytes.NewReader(respBody))
	// Keep out-of-range numeric literals from failing the token scan.
	dec.UseNumber()
	for count := 0; ; count++ {
		tok, err := dec.Token()
		if err == io.EOF {
			if strict && (!seenRoot || len(stack) != 0) {
				return ErrInvalidResponse
			}
			return nil
		}
		if err != nil {
			return ErrInvalidResponse
		}
		if maxTokens > 0 && count >= maxTokens {
			return ErrInvalidResponse
		}
		// ...restante do switch permanece igual...
```

No ramo de chave duplicada dentro do `switch t := tok.(type)` / `case string`, trocar:

```go
				if (strict || apiKey != "") && stack[len(stack)-1].keys[key] {
					return ErrInvalidResponse
				}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/...`
Expected: PASS.

---



---

## Phase 11: Nível 11 do grafo

> **Execution:** non-blocking — level 11 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 13: Implementar `FetchMedia`/`FetchMediaWithPolicy`/`ErrorReason`

**Depends on:** [12]

**Files:**
- Create: `internal/media/fetch.go`

**Verify:** `go test ./internal/media/... -run 'TestFetchMedia|TestErrorReason'` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 12 (testes), `media.MaxMediaBytes` (Task 5, transitiva via Task 12), `egress.NewHTTPClient`/`egress.Policy`.
- Produces: `media.ErrTooLarge`/`media.ErrInvalidURL`; `FetchMedia(ctx, url, fallbackName) ([]byte, string, error)` (cliente legado, teto 64 MiB); `FetchMediaWithPolicy(ctx, url, fallbackName, policy)` (cliente de egresso 60 s, honra ctx); `ErrorReason(err) string` (`too_large`/`invalid_url`/`fetch_failed`).

- [ ] **Step 1: Write minimal implementation**

Criar `internal/media/fetch.go`:

```go
package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/egress"
)

var (
	// ErrTooLarge marks a media response above MaxMediaBytes.
	ErrTooLarge = errors.New("media exceeds maximum size")
	// ErrInvalidURL marks a malformed or non-http(s) media URL.
	ErrInvalidURL = errors.New("invalid media URL")
)

// fetchClient is the legacy sender client (no egress policy).
var fetchClient = &http.Client{Timeout: 60 * time.Second}

// FetchMedia preserves the legacy sender behavior: a simple HTTP client and the
// 64 MiB cap, used by channel senders for Linktor-hosted media.
func FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error) {
	req, err := newFetchRequest(ctx, mediaURL)
	if err != nil {
		return nil, "", err
	}
	resp, err := fetchClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("media fetch failed: %w", err)
	}
	return readMediaResponse(resp, mediaURL, fallbackName)
}

// FetchMediaWithPolicy downloads media through the egress policy client. The
// request honors ctx cancellation/deadline; the client timeout is only an
// upper bound for one request.
func FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error) {
	req, err := newFetchRequest(ctx, mediaURL)
	if err != nil {
		return nil, "", err
	}
	client := egress.NewHTTPClient(policy, 60*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("media fetch failed: %w", err)
	}
	return readMediaResponse(resp, mediaURL, fallbackName)
}

func newFetchRequest(ctx context.Context, mediaURL string) (*http.Request, error) {
	u, err := url.Parse(strings.TrimSpace(mediaURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrInvalidURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrInvalidURL
	}
	return req, nil
}

func readMediaResponse(resp *http.Response, mediaURL, fallbackName string) ([]byte, string, error) {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("media fetch returned %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxMediaBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("media read failed")
	}
	if len(data) > MaxMediaBytes {
		return nil, "", fmt.Errorf("%w: exceeds %d bytes", ErrTooLarge, MaxMediaBytes)
	}
	return data, mediaFilename(mediaURL, fallbackName), nil
}

func mediaFilename(mediaURL, fallbackName string) string {
	if fallbackName != "" {
		return fallbackName
	}
	if u, err := url.Parse(mediaURL); err == nil {
		if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
			return base
		}
	}
	return "file"
}

// ErrorReason maps a fetch error to a bounded, URL-free reason for logs.
func ErrorReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrTooLarge):
		return "too_large"
	case errors.Is(err, ErrInvalidURL):
		return "invalid_url"
	default:
		return "fetch_failed"
	}
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/media/... -run 'TestFetchMedia|TestErrorReason' -v`
Expected: PASS.

---

### Task 22: Ligar a carga de anexos no `Execute`

**Depends on:** [21]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — chamar `prepareInputMessages` após `BuildMessagesForAI`, usar `prepared.auditMessages` em `saveAIResponse` e `prepared.requestMessages`/`MessageID` em `CompletionRequest`.

**Verify:** `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_MultimodalInput|TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope'` — Expected: PASS (testes de entrada da Task 20 verdes + suíte existente; o teste de tags da Task 18 é coberto na Task 19 e no gate final).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 20 (testes), Task 21 (`prepareInputMessages`/`preparedInput`).
- Produces: `Execute` propaga `MessageID` no request e usa anexos assinados só na requisição, mantendo `messages` de auditoria com URL durável.

- [ ] **Step 1: Wire the input preparation**

Em `internal/application/usecase/generate_ai_response.go`, após o bloco que trata erro de `BuildMessagesForAI`, inserir:

```go
	prepared, err := uc.prepareInputMessages(ctx, input, conversation, channel, bot, messages)
	if err != nil {
		return nil, err
	}
	messages = prepared.auditMessages
```

No `completionReq`, trocar `Messages: messages` e adicionar `MessageID`:

```go
	completionReq := &service.CompletionRequest{
		Messages:       prepared.requestMessages,
		Model:          bot.Model,
		MaxTokens:      maxTokens,
		Temperature:    temperature,
		ConversationID: input.ConversationID,
		MessageID:      input.MessageID,
	}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_MultimodalInput|TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope'`
Expected: PASS (mesmo filtro da Verify; o teste vermelho de tags da Task 18 só roda na Task 19 e no gate final).

---

### Task 64: `APIStatusError` e orçamento de corpo custom no client

**Depends on:** [52, 54, 59, 62]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` — `APIStatusError`; `customMaxResponseBytes = 88 << 20`; `postCustomWithScan` como wrapper para `postCustomWithBudget(ctx, path, body, result, strictScan, limit)`; `postCustomWithBudget` com limite de request/response, rate-limit nas completions custom, `ScanCompletionJSON` no teto de 88 MiB, erros de transporte sanitizados (preservando `ctx.Err()`), status não-200 tipado.

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_Complete|TestProvider_Embed|TestProvider_Name|TestProvider_Models|TestProvider_DefaultModel|TestProvider_IsAvailable'` — Expected: PASS (suíte existente; retry/budget novos ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 52 (`custombody.ScanCompletionJSON`), Task 62 (testes de budget), Task 59 (retry), Task 54 (tipos).
- Produces: `openai.APIStatusError{StatusCode int}` com `Error() == "API error (<status>)"`; `const customMaxResponseBytes = 88 << 20`; `(*Client).postCustomWithBudget(ctx, path, body, result, strictScan, limit)`; `postCustomWithScan` delega com `egress.MaxResponseBytes` (4 MiB) sem alterar comportamento dos callers existentes.

- [ ] **Step 1: Add typed error, constant and budget method**

Em `internal/adapters/ai/openai/client.go`, após `APIError`, adicionar:

```go
// APIStatusError is a non-200 custom endpoint status. It carries only the
// status code — never the response body, headers or credential.
type APIStatusError struct {
	StatusCode int
}

func (e *APIStatusError) Error() string {
	return fmt.Sprintf("API error (%d)", e.StatusCode)
}

// Larger only for the two conversation completion calls, not probes or embeddings.
const customMaxResponseBytes = 88 << 20
```

Substituir o corpo de `postCustomWithScan` por wrapper + `postCustomWithBudget`:

```go
func (c *Client) postCustomWithScan(ctx context.Context, path string, body []byte, result any, strictScan bool) error {
	return c.postCustomWithBudget(ctx, path, body, result, strictScan, egress.MaxResponseBytes)
}

func (c *Client) postCustomWithBudget(ctx context.Context, path string, body []byte, result any, strictScan bool, limit int64) error {
	endpoint, err := egress.BuildEndpoint(c.baseURL, path)
	if err != nil {
		return fmt.Errorf("invalid custom OpenAI endpoint")
	}
	if limit == customMaxResponseBytes && int64(len(body)) > limit {
		return fmt.Errorf("custom OpenAI request exceeds body budget")
	}
	if limit == customMaxResponseBytes {
		if err := c.rateLimiter.Wait(ctx); err != nil {
			return fmt.Errorf("rate limit wait: %w", err)
		}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("could not create custom OpenAI request")
	}
	c.setHeaders(httpReq)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("custom OpenAI request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &APIStatusError{StatusCode: resp.StatusCode}
	}
	respBody, err := egress.ReadLimited(resp.Body, limit)
	if err != nil {
		return fmt.Errorf("could not read custom OpenAI response")
	}
	if limit == customMaxResponseBytes {
		if err := custombody.ScanCompletionJSON(respBody, c.apiKey, strictScan); err != nil {
			return err
		}
	} else if strictScan {
		if err := custombody.ScanJSON(respBody, c.apiKey); err != nil {
			return err
		}
	} else if c.apiKey != "" {
		if err := custombody.ScanLegacyJSON(respBody, c.apiKey); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(respBody, result); err != nil {
		return fmt.Errorf("invalid custom OpenAI response")
	}
	return nil
}
```

Não modificar `readResponseBody` nem o limite de OpenRouter em `upstreamerr.ReadSuccessBody`. O `json.Unmarshal(respBody, result)` continua igual: `ResponsesResponse.UnmarshalJSON` isola `output[]` e `ResponsesOutputItem.UnmarshalJSON` isola `content[]` (Task 46), preservando a validação estrita de `output_text.text`.

- [ ] **Step 2: Compile and run the existing client baseline**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_Complete|TestProvider_Embed|TestProvider_Name|TestProvider_Models|TestProvider_DefaultModel|TestProvider_IsAvailable'`
Expected: PASS (baseline existente; budget/retry completos dependem das Tasks 74-77).

---



---

## Phase 12: Nível 12 do grafo

> **Execution:** non-blocking — level 12 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 7 tasks, one subagent each, dispatched as they become available.

### Task 23: Testes de cancelamento, prazo total e liberação do slot do use case

**Depends on:** [22]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_cancel_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestGenerateAIResponse_CancelAndSlotRelease` — Expected: FAIL em runtime (sem slot, a segunda execução não espera nem é cancelada; erro/liberação não são observados). Red baseline desta task; fica verde na Task 25 após Task 24.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 17 (harness `mm*` com `started`/`release`), Task 22.
- Produces: testes de slot de geração do use case: primeira execução bloqueada no provider segura o slot; segunda com `ctx` expirado retorna erro sem chamar provider; após liberar/cancelar a primeira, a próxima execução adquire o slot; erro do provider (escalonamento) também libera o slot.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_cancel_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_CancelAndSlotRelease(t *testing.T) {
	t.Run("waiting_for_slot_respects_context_and_does_not_leak", func(t *testing.T) {
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		first := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}, started: started, release: release}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, first, newMMStore(), nil)
		in1 := mmInput()
		in1.Bot = mmBot(entity.AIProviderCustom)
		done := make(chan error, 1)
		go func() { _, err := uc.Execute(context.Background(), in1); done <- err }()
		<-started

		second := &mmProvider{out: &service.CompletionResponse{Content: "ok2", Model: "m"}}
		uc2, _ := mmSetup(t, "webchat", &mmMessageRepo{}, second, newMMStore(), nil)
		in2 := mmInput()
		in2.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := uc2.Execute(ctx, in2)
		require.Error(t, err)
		assert.Nil(t, second.lastReq)

		close(release)
		require.NoError(t, <-done)
		_, err = uc2.Execute(context.Background(), in2)
		require.NoError(t, err)
		require.NotNil(t, second.lastReq)
	})
	t.Run("provider_error_releases_slot", func(t *testing.T) {
		failing := &mmProvider{err: context.DeadlineExceeded}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, failing, newMMStore(), nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.True(t, out.ShouldEscalate)

		ok := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
		ucOk, _ := mmSetup(t, "webchat", &mmMessageRepo{}, ok, newMMStore(), nil)
		_, err = ucOk.Execute(context.Background(), in)
		require.NoError(t, err)
		require.NotNil(t, ok.lastReq)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run TestGenerateAIResponse_CancelAndSlotRelease -v`
Expected: FAIL em runtime — segunda execução não aguarda slot/cancelamento.

---

### Task 39: Migrar sender de email para `internal/media.FetchMedia`

**Depends on:** [38, 13]

**Files:**
- Modify: `internal/adapters/email/sender.go` — trocar `outbound.FetchMedia` por `mediafetch.FetchMedia` (alias já importado na Task 38).

**Verify:** `go test ./internal/adapters/email/...` — Expected: PASS (inclui o teste de sanitização da Task 14).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 38 (mesmo arquivo), Task 13 (`media.FetchMedia`).
- Produces: sender de email usa o helper compartilhado; `outbound.FetchMedia` não é mais referenciado no pacote.

- [ ] **Step 1: Switch the fetch call**

Em `internal/adapters/email/sender.go`, no bloco `attach`:

```go
		data, name, err := mediafetch.FetchMedia(ctx, m.URL, m.Filename)
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/adapters/email/...`
Expected: PASS.

---

### Task 40: Migrar sender Mattermost para `internal/media.FetchMedia`

**Depends on:** [13]

**Files:**
- Modify: `internal/adapters/mattermost/sender.go` — importar `zap` e `mediafetch "github.com/msgfy/linktor/internal/media"`; substituir as duas chamadas `outbound.FetchMedia`; logs de fallback com `mediafetch.ErrorReason(err)`.

**Verify:** `go test ./internal/adapters/mattermost/...` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 13 (`media.FetchMedia`, `media.ErrorReason`).
- Produces: uploads nativos usam o helper compartilhado; logs de fallback sem `err.Error()` bruto (motivo sanitizado).

- [ ] **Step 1: Write minimal implementation**

Em `internal/adapters/mattermost/sender.go`:
- adicionar imports `mediafetch "github.com/msgfy/linktor/internal/media"` e `"go.uber.org/zap"`;
- em `sendMedia` e `sendMediaGroup`, trocar `outbound.FetchMedia(ctx, ...)` por `mediafetch.FetchMedia(ctx, ...)`;
- nos dois logs de fallback, trocar:

```go
			logger.Warn("mattermost: native media upload failed, falling back to link", zap.String("reason", mediafetch.ErrorReason(err)))
```

```go
			logger.Warn("mattermost: native media group upload failed, falling back to links", zap.String("reason", mediafetch.ErrorReason(err)))
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/adapters/mattermost/...`
Expected: PASS.

---

### Task 41: Migrar sender Slack para `internal/media.FetchMedia`

**Depends on:** [13]

**Files:**
- Modify: `internal/adapters/slack/sender.go` — importar `zap` e `mediafetch`; substituir as duas chamadas `outbound.FetchMedia`; logs de fallback com `mediafetch.ErrorReason(err)`.

**Verify:** `go test ./internal/adapters/slack/...` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 13 (`media.FetchMedia`, `media.ErrorReason`).
- Produces: uploads nativos usam o helper compartilhado; logs de fallback sanitizados.

- [ ] **Step 1: Write minimal implementation**

Em `internal/adapters/slack/sender.go`:
- adicionar imports `mediafetch "github.com/msgfy/linktor/internal/media"` e `"go.uber.org/zap"`;
- em `sendMedia` e `sendMediaGroup`, trocar `outbound.FetchMedia(ctx, ...)` por `mediafetch.FetchMedia(ctx, ...)`;
- nos logs de fallback, substituir por:

```go
			logger.Warn("slack: native media upload failed, falling back to link", zap.String("reason", mediafetch.ErrorReason(err)))
```

```go
			logger.Warn("slack: native media group upload failed, falling back to links", zap.String("reason", mediafetch.ErrorReason(err)))
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/adapters/slack/...`
Expected: PASS.

---

### Task 42: Remover teste duplicado de fetch em `internal/outbound`

**Depends on:** [13]

**Files:**
- Delete: `internal/outbound/fetch_test.go`

**Verify:** `go test ./internal/outbound/...` — Expected: PASS (testes de fetch já migrados para `internal/media/fetch_test.go`; `fetch.go` legado ainda existe e compila).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 13 (novo helper + testes em `media`).
- Produces: nenhum.

- [ ] **Step 1: Delete the file**

```powershell
git rm internal/outbound/fetch_test.go
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/outbound/...`
Expected: PASS.

---

### Task 65: Expor `allowLocal` no client custom

**Depends on:** [64]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` — campo `allowLocal bool` no struct `Client`, preenchido de `config.AllowLocalEndpoints` em `NewClient`.

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestNewClient|TestClient_'` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 64 (mesmo arquivo).
- Produces: `Client.allowLocal` preenchido em `NewClient`; o mapper multimodal usa `egress.Policy{AllowLocal: p.client.allowLocal}` sem alterar `Provider`/construtores públicos.

- [ ] **Step 1: Add the field**

Em `internal/adapters/ai/openai/client.go`, adicionar `allowLocal bool` ao struct `Client` e `allowLocal: config.AllowLocalEndpoints,` ao literal de `NewClient`:

```go
type Client struct {
	httpClient         *http.Client
	baseURL            string
	apiKey             string
	orgID              string
	rateLimiter        *rate.Limiter
	customEndpoint     bool
	extraHeaders       map[string]string
	errorBodyReadLimit int64
	restrictRedirects  bool
	decodeChoiceErrors bool
	allowLocal         bool
	mu                 sync.RWMutex
}
```

```go
	return &Client{
		httpClient:         httpClient,
		baseURL:            baseURL,
		apiKey:             apiKey,
		orgID:              config.OrgID,
		rateLimiter:        rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
		customEndpoint:     config.CustomEndpoint,
		extraHeaders:       config.ExtraHeaders,
		errorBodyReadLimit: config.ErrorBodyReadLimit,
		restrictRedirects:  config.RestrictRedirects,
		decodeChoiceErrors: config.DecodeChoiceErrors,
		allowLocal:         config.AllowLocalEndpoints,
	}
```

- [ ] **Step 2: Run the client tests**

Run: `go test ./internal/adapters/ai/openai/... -run 'TestNewClient|TestClient_'`
Expected: PASS.

---

### Task 70: Implementar helpers do retry texto-only

**Depends on:** [54, 59, 64]

**Files:**
- Create: `internal/adapters/ai/openai/retry.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken'` — Expected: PASS (compila; os testes de retry ficam verdes na Task 77 após completions/roteamento).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 64 (`APIStatusError`), Task 59 (testes de retry), Task 54 (tipos).
- Produces: `shouldRetryTextOnly(err error, mediaParts int) (int, bool)` (somente `*APIStatusError` 4xx e `mediaParts > 0`) e `logRetryTextOnly(req *service.CompletionRequest, status, mediaParts int)` com log `ai_multimodal_retry_text_only`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/retry.go`:

```go
package openai

import (
	"errors"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// shouldRetryTextOnly reports whether err is an HTTP 4xx after at least one
// media part was actually built, returning the status for the retry log.
func shouldRetryTextOnly(err error, mediaParts int) (int, bool) {
	var statusErr *APIStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode < 400 || statusErr.StatusCode >= 500 || mediaParts == 0 {
		return 0, false
	}
	return statusErr.StatusCode, true
}

func logRetryTextOnly(req *service.CompletionRequest, status, mediaParts int) {
	fields := []zap.Field{
		zap.Int("status", status),
		zap.Int("attachments", mediaParts),
		zap.String("message_id", req.MessageID),
	}
	if req.ConversationID != "" {
		fields = append(fields, zap.String("conversation_id", req.ConversationID))
	}
	logger.Warn("ai_multimodal_retry_text_only", fields...)
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS (compilação e baseline existente; retry multimodal ainda depende das Tasks 74-77).

---



---

## Phase 13: Nível 13 do grafo

> **Execution:** non-blocking — level 13 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 24: Implementar slot de geração custom com prazo total

**Depends on:** [23]

**Files:**
- Create: `internal/application/usecase/multimodal_slot.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope'` — Expected: PASS (compila; slot passa a ser exercitado na Task 25).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 23 (testes).
- Produces: `customGenerationTimeout = 45 * time.Second`, `postGenerationReserve = 5 * time.Second` e `withCustomGenerationSlot(ctx) (context.Context, func(), error)` — teto de geração adicional sobre o deadline já preparado pelo chamador; aquisição cancelável e liberação mesmo se o contexto expirar durante a aquisição.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/multimodal_slot.go`:

```go
package usecase

import (
	"context"
	"time"
)

// customGenerationTimeout bounds the whole custom generation in this process:
// waiting for the slot, input downloads, provider call, output downloads
// and uploads. It does not include the post-generation reserve.
const customGenerationTimeout = 45 * time.Second

const postGenerationReserve = 5 * time.Second

var customGenerationSlot = make(chan struct{}, 1)

// withCustomGenerationSlot acquires the single custom-generation slot and
// returns a context bounded by customGenerationTimeout (or the caller's
// earlier deadline). The caller supplies the cutoff before post-generation
// work. The release function is safe to defer after a nil error.
func withCustomGenerationSlot(ctx context.Context) (context.Context, func(), error) {
	slotCtx, cancel := context.WithTimeout(ctx, customGenerationTimeout)
	if err := slotCtx.Err(); err != nil {
		cancel()
		return nil, nil, err
	}
	select {
	case customGenerationSlot <- struct{}{}:
		if err := slotCtx.Err(); err != nil {
			<-customGenerationSlot
			cancel()
			return nil, nil, err
		}
		return slotCtx, func() {
			<-customGenerationSlot
			cancel()
		}, nil
	case <-slotCtx.Done():
		cancel()
		return nil, nil, slotCtx.Err()
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope' -v`
Expected: PASS.

---

### Task 43: Remover `FetchMedia` duplicado de `internal/outbound`

**Depends on:** [39, 40, 41, 42]

**Files:**
- Delete: `internal/outbound/fetch.go`

**Verify:** `git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'` (esperado exit 1), `go build ./...` e `go test ./internal/outbound/...` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 13 (novo helper), 39-41 (senders migrados), 42 (teste duplicado removido).
- Produces: `FetchMedia` existe apenas em `internal/media`.

- [ ] **Step 1: Verify no callers remain**

```powershell
git grep -n -E '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'
```
Expected: exit 1 (nenhuma chamada qualificada).

- [ ] **Step 2: Delete the file and verify**

```powershell
git rm internal/outbound/fetch.go
go build ./...
go test ./internal/outbound/...
```
Expected: PASS.

---

### Task 66: Implementar helpers de mídia/notas do adapter OpenAI (input)

**Depends on:** [54, 55, 56, 57, 65, 13, 7]

**Files:**
- Create: `internal/adapters/ai/openai/input_media.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compila; os testes novos de entrada ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 5/7/13 (`media`), Task 54 (tipos), Task 65 (`Client.allowLocal`).
- Produces: `combineTextNotes`, `attachmentNote` (notas com filename sanitizado), `safeAttachmentType`, `logAttachmentDegraded` (log `ai_attachment_degraded` sanitizado com message_id/conversation_id/attachment_id/type/reason), `validMediaURL`, `normalizedInputType`, `(*Provider).fetchAttachmentMedia` (teto metadata+actual+agregado, egresso pela política do client, `empty_download`/`download_failed`/`invalid_url`/`too_large`), `base64EncodedLen`, `requestHasAttachments`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/input_media.go`:

```go
package openai

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

func combineTextNotes(text string, notes []string) string {
	items := make([]string, 0, len(notes)+1)
	if text != "" {
		items = append(items, text)
	}
	for _, n := range notes {
		if n != "" {
			items = append(items, n)
		}
	}
	return strings.Join(items, "\n")
}

func attachmentNote(att service.MediaAttachment, reason string) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = att.ID
	}
	if name == "" {
		name = att.Type
	}
	var detail string
	switch reason {
	case degradeUnsupportedType:
		detail = fmt.Sprintf("tipo %s não suportado", att.Type)
	case degradeUnsupportedMIME:
		detail = fmt.Sprintf("MIME %s não suportado", att.MimeType)
	case degradeInvalidURL:
		detail = "URL inválida"
	case degradeFetchFailed:
		detail = "falha ao obter o arquivo"
	case degradeTooLarge:
		detail = "tamanho acima do limite"
	case "upstream_rejected_media":
		detail = "o provedor rejeitou a solicitação com mídia"
	case "empty_download":
		detail = "arquivo vazio"
	default:
		detail = "anexo não suportado"
	}
	return fmt.Sprintf("[Anexo %q não enviado ao modelo: %s.]", name, detail)
}

func safeAttachmentType(att service.MediaAttachment) string {
	switch typ := normalizedInputType(att); typ {
	case "audio", "image", "video", "document":
		return typ
	default:
		return "unknown"
	}
}

func logAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string) {
	fields := []zap.Field{
		zap.String("reason", reason),
		zap.String("type", safeAttachmentType(att)),
		zap.String("message_id", req.MessageID),
	}
	if att.ID != "" {
		fields = append(fields, zap.String("attachment_id", att.ID))
	}
	if req.ConversationID != "" {
		fields = append(fields, zap.String("conversation_id", req.ConversationID))
	}
	logger.Warn("ai_attachment_degraded", fields...)
}

func validMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return raw == strings.TrimSpace(raw) && err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func normalizedInputType(att service.MediaAttachment) string {
	t := strings.ToLower(strings.TrimSpace(att.Type))
	if t != "" {
		return t
	}
	m := media.NormalizeMIME(att.MimeType)
	switch {
	case strings.HasPrefix(m, "image/"):
		return "image"
	case strings.HasPrefix(m, "audio/"):
		return "audio"
	case strings.HasPrefix(m, "video/"):
		return "video"
	default:
		return "document"
	}
}

func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string) {
	if att.SizeBytes > media.MaxMediaBytes {
		return nil, degradeTooLarge
	}
	policy := egress.Policy{AllowLocal: p.client.allowLocal}
	data, _, err := media.FetchMediaWithPolicy(ctx, att.URL, att.Filename, policy)
	if err != nil {
		switch {
		case errors.Is(err, media.ErrTooLarge):
			return nil, degradeTooLarge
		case errors.Is(err, media.ErrInvalidURL):
			return nil, degradeInvalidURL
		default:
			return nil, degradeFetchFailed
		}
	}
	if len(data) == 0 {
		return nil, "empty_download"
	}
	if len(data) > remaining {
		return nil, degradeTooLarge
	}
	return data, ""
}

func base64EncodedLen(n int64) int64 {
	return ((n + 2) / 3) * 4
}

func requestHasAttachments(msgs []service.Message) bool {
	for _, m := range msgs {
		if len(m.Attachments) > 0 {
			return true
		}
	}
	return false
}
```

- [ ] **Step 2: Compile and run the existing baseline**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS (baseline; entrada multimodal ainda não roteada).

---



---

## Phase 14: Nível 14 do grafo

> **Execution:** non-blocking — level 14 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 25: Ligar slot e prazo total no `Execute` custom

**Depends on:** [22, 24]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — após validação do bot ativo, adquirir `withCustomGenerationSlot` para bots custom e usar o contexto derivado no restante do `Execute`.

**Verify:** `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput'` — Expected: PASS; também `go test ./internal/application/usecase/... -run TestGenerateAIResponse` — Expected: PASS nos testes existentes.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 23 (testes), Task 24 (`withCustomGenerationSlot`), Task 22.
- Produces: `Execute` limita custom a 45 s de geração e 50 s no total (ou deadline anterior do chamador); reserva `min(5s, restante/2)` antes de iniciar a geração. T32 divide essa reserva: até 3/5 para limpeza, 1/5 para finalizar (auditoria prioritária) e 1/5 para o envio pelo callback. Libera slot por `defer`.

- [ ] **Step 1: Wire the slot**

Em `internal/application/usecase/generate_ai_response.go`, após o bloco:

```go
	if !bot.IsActive() {
		return nil, errors.New(errors.ErrCodeBadRequest, "bot is not active")
	}
```

inserir:

```go
	callCtx := ctx
	var callDeadline time.Time
	var reserve time.Duration
	if bot.Provider == entity.AIProviderCustom {
		var cancelCall context.CancelFunc
		callCtx, cancelCall = context.WithTimeout(ctx, customGenerationTimeout+postGenerationReserve)
		defer cancelCall()
		callDeadline, _ = callCtx.Deadline()
		reserve = min(postGenerationReserve, time.Until(callDeadline)/2)
		genParent, cancelGen := context.WithDeadline(callCtx, callDeadline.Add(-reserve))
		defer cancelGen()
		genCtx, release, slotErr := withCustomGenerationSlot(genParent)
		if slotErr != nil {
			return nil, slotErr
		}
		defer release()
		ctx = genCtx
	}
```

`callCtx` continua ativo até o prazo total; `ctx` é apenas da geração. `time` já está importado. T32 reutiliza `callDeadline` e `reserve` calculados aqui, sem reiniciar prazos.

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput' -v`
Expected: PASS. Rodar também `go test ./internal/application/usecase/... -run TestGenerateAIResponse` e confirmar os testes existentes verdes.

---

### Task 67: Implementar mapeamento de entrada Chat

**Depends on:** [66, 55, 57]

**Files:**
- Create: `internal/adapters/ai/openai/input_chat.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compilação/baseline; testes de entrada Chat ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 66 (`attachmentNote`, `logAttachmentDegraded`, `fetchAttachmentMedia`, `normalizedInputType`, `validMediaURL`), Task 54 (tipos), Task 57 (teto de URL).
- Produces: `(*Provider).mapChatInput(ctx, req) ([]mappedMessage, int)` e `mapChatAttachment` — matriz Chat (imagem URL com teto `SizeBytes`, áudio WAV/MP3 baixado e base64, PDF baixado com `data:` e filename sanitizado, vídeo/outros MIME/tipos degradam), notas/retryNotes por parte montada, log por degradação, `remaining` agregado 64 MiB.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/input_chat.go`:

```go
package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

func (p *Provider) mapChatInput(ctx context.Context, req *service.CompletionRequest) ([]mappedMessage, int) {
	out := make([]mappedMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		out = append(out, mappedMessage{role: "system", text: req.SystemPrompt})
	}
	mediaParts, remaining := 0, media.MaxMediaBytes
	for _, msg := range req.Messages {
		m := mappedMessage{role: msg.Role, text: msg.Content}
		for _, att := range msg.Attachments {
			part, reason := p.mapChatAttachment(ctx, att, &remaining)
			if part == nil {
				m.notes = append(m.notes, attachmentNote(att, reason))
				logAttachmentDegraded(req, att, reason)
				continue
			}
			m.parts = append(m.parts, part)
			m.retryNotes = append(m.retryNotes, attachmentNote(att, "upstream_rejected_media"))
			mediaParts++
		}
		out = append(out, m)
	}
	return out, mediaParts
}

func (p *Provider) mapChatAttachment(ctx context.Context, att service.MediaAttachment, remaining *int) (any, string) {
	mime := media.NormalizeMIME(att.MimeType)
	switch normalizedInputType(att) {
	case "image":
		if !validMediaURL(att.URL) {
			return nil, degradeInvalidURL
		}
		if att.SizeBytes > media.MaxMediaBytes {
			return nil, degradeTooLarge
		}
		return customChatPart{Type: "image_url", ImageURL: &customImageURL{URL: att.URL}}, ""
	case "audio":
		var format string
		switch mime {
		case "audio/wav":
			format = "wav"
		case "audio/mpeg":
			format = "mp3"
		default:
			return nil, degradeUnsupportedMIME
		}
		if !validMediaURL(att.URL) {
			return nil, degradeInvalidURL
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, *remaining)
		if reason != "" {
			return nil, reason
		}
		*remaining -= len(data)
		return customChatPart{Type: "input_audio", InputAudio: &customInputAudio{
			Data: base64.StdEncoding.EncodeToString(data), Format: format,
		}}, ""
	case "document":
		if mime != "application/pdf" {
			return nil, degradeUnsupportedMIME
		}
		if !validMediaURL(att.URL) {
			return nil, degradeInvalidURL
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, *remaining)
		if reason != "" {
			return nil, reason
		}
		*remaining -= len(data)
		return customChatPart{Type: "file", File: &customFile{
			FileData: "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data),
			Filename: media.SafeFilename(att.Filename),
		}}, ""
	default:
		return nil, degradeUnsupportedType
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS.

---

### Task 68: Implementar mapeamento de entrada Responses

**Depends on:** [66, 56, 57]

**Files:**
- Create: `internal/adapters/ai/openai/input_responses.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compilação/baseline; testes de entrada Responses ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 66, Task 54, Task 57.
- Produces: `(*Provider).mapResponsesInput(ctx, req) ([]mappedMessage, int)` e `mapResponsesAttachment` — matriz Responses (`input_image` URL com teto `SizeBytes`, `input_audio` com MIME permitido, data URL ≤50 MiB checada antes/depois do download e agregado 64 MiB, `input_file` URL com filename sanitizado e teto `SizeBytes`, vídeo degrada), notas/retryNotes/log.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/input_responses.go`:

```go
package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

func (p *Provider) mapResponsesInput(ctx context.Context, req *service.CompletionRequest) ([]mappedMessage, int) {
	out := make([]mappedMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		out = append(out, mappedMessage{role: "system", text: req.SystemPrompt})
	}
	mediaParts, remaining := 0, media.MaxMediaBytes
	for _, msg := range req.Messages {
		m := mappedMessage{role: msg.Role, text: msg.Content}
		for _, att := range msg.Attachments {
			part, reason := p.mapResponsesAttachment(ctx, att, &remaining)
			if part == nil {
				m.notes = append(m.notes, attachmentNote(att, reason))
				logAttachmentDegraded(req, att, reason)
				continue
			}
			m.parts = append(m.parts, part)
			m.retryNotes = append(m.retryNotes, attachmentNote(att, "upstream_rejected_media"))
			mediaParts++
		}
		out = append(out, m)
	}
	return out, mediaParts
}

func (p *Provider) mapResponsesAttachment(ctx context.Context, att service.MediaAttachment, remaining *int) (any, string) {
	mime := media.NormalizeMIME(att.MimeType)
	switch normalizedInputType(att) {
	case "image":
		if !validMediaURL(att.URL) {
			return nil, degradeInvalidURL
		}
		if att.SizeBytes > media.MaxMediaBytes {
			return nil, degradeTooLarge
		}
		return customResponsesPart{Type: "input_image", ImageURL: att.URL}, ""
	case "audio":
		switch mime {
		case "audio/wav", "audio/mpeg", "audio/mp4", "audio/webm", "audio/ogg":
		default:
			return nil, degradeUnsupportedMIME
		}
		prefix := "data:" + mime + ";base64,"
		if att.SizeBytes > 0 && int64(len(prefix))+base64EncodedLen(att.SizeBytes) > responsesAudioMax {
			return nil, degradeTooLarge
		}
		if !validMediaURL(att.URL) {
			return nil, degradeInvalidURL
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, *remaining)
		if reason != "" {
			return nil, reason
		}
		if int64(len(prefix))+base64EncodedLen(int64(len(data))) > responsesAudioMax {
			return nil, degradeTooLarge
		}
		*remaining -= len(data)
		return customResponsesPart{
			Type:     "input_audio",
			AudioURL: prefix + base64.StdEncoding.EncodeToString(data),
			Format:   &customAudioFormat{Type: mime},
		}, ""
	case "document":
		if !validMediaURL(att.URL) {
			return nil, degradeInvalidURL
		}
		if att.SizeBytes > media.MaxMediaBytes {
			return nil, degradeTooLarge
		}
		return customResponsesPart{
			Type:     "input_file",
			FileURL:  att.URL,
			Filename: media.SafeFilename(att.Filename),
		}, ""
	default:
		return nil, degradeUnsupportedType
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS.

---

### Task 71: Implementar helpers de campos/bytes/URL da extração de saída

**Depends on:** [66, 60, 61, 5, 7]

**Files:**
- Create: `internal/adapters/ai/openai/extract_media.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken'` — Expected: PASS (compila; extração fica verde nas Tasks 72/77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 5/7 (`media.ParseBase64DataURL`, `media.DecodeBase64`, `media.ResolveInlineMIME`, `media.TypeForMIME`, `media.SafeFilename`, `media.MaxMediaBytes`), Tasks 60/61 (testes); `pkg/logger`/`zap`.
- Produces: `flexMediaURL` (string ou `{"url":...}`); `mediaFields{URLs, Datas []string; MimeType, Format, Filename, Hint string}`; `formatString`, `formatStringToMIME`, `firstNonEmpty`; `attachmentFromBytes`, `attachmentFromInline`, `attachmentFromURL`, `attachmentFromFields` retornando `(service.MediaAttachment, string)` onde o segundo valor é `""` em sucesso, `undetectable_mime` quando decodificou bytes inline sem MIME detectável ou `invalid_media` nos demais descartes — mesma decisão de MIME detectável (`ResolveInlineMIME`) do validador Responses; alternativas são tentadas em ordem; filename passa por `SafeFilename`; `logOutputDiscards(req, issues)` emite `ai_output_attachment_skipped` sanitizado (`message_id`, `conversation_id` quando houver, `attachment_index`, `reason`) e é chamado antes de rejeitar respostas sem texto nem mídia válida.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/extract_media.go`:

```go
package openai

import (
	"encoding/json"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// flexMediaURL accepts a JSON string or {"url":"..."} in response media
// fields. Unknown shapes decode to "" so only that field/part is discarded.
type flexMediaURL string

func (v *flexMediaURL) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*v = flexMediaURL(s)
		return nil
	}
	var obj struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &obj); err == nil {
		*v = flexMediaURL(obj.URL)
		return nil
	}
	*v = ""
	return nil
}

// mediaFields gathers every candidate field of one response media item so an
// invalid first field never hides a valid alternative.
type mediaFields struct {
	URLs     []string
	Datas    []string
	MimeType string
	Format   string
	Filename string
	Hint     string
}

func formatString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Type
	}
	return ""
}

func formatStringToMIME(format string) string {
	format = strings.TrimSpace(format)
	switch strings.ToLower(format) {
	case "wav":
		return "audio/wav"
	case "mp3":
		return "audio/mpeg"
	case "":
		return ""
	}
	if strings.Contains(format, "/") {
		return format
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func attachmentFromBytes(data []byte, declaredMime, hint, filename string) (service.MediaAttachment, string) {
	if len(data) == 0 || len(data) > media.MaxMediaBytes {
		return service.MediaAttachment{}, "invalid_media"
	}
	mime, ok := media.ResolveInlineMIME(declaredMime, data)
	if !ok {
		return service.MediaAttachment{}, "undetectable_mime"
	}
	typ := media.TypeForMIME(mime, hint)
	if typ == "" {
		return service.MediaAttachment{}, "invalid_media"
	}
	return service.MediaAttachment{
		Type: typ, MimeType: mime, Filename: media.SafeFilename(filename),
		Data: data, SizeBytes: int64(len(data)),
	}, ""
}

func attachmentFromInline(raw, declaredMime, hint, filename string, limit int) (service.MediaAttachment, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return service.MediaAttachment{}, "invalid_media"
	}
	var data []byte
	var dataMime string
	var ok bool
	if strings.HasPrefix(raw, "data:") {
		dataMime, data, ok = media.ParseBase64DataURL(raw, limit)
	} else {
		data, ok = media.DecodeBase64(raw, limit)
	}
	if !ok {
		return service.MediaAttachment{}, "invalid_media"
	}
	return attachmentFromBytes(data, firstNonEmpty(declaredMime, dataMime), hint, filename)
}

func attachmentFromURL(raw, declaredMime, hint, filename string, limit int) (service.MediaAttachment, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return service.MediaAttachment{}, "invalid_media"
	}
	if strings.HasPrefix(raw, "data:") {
		return attachmentFromInline(raw, declaredMime, hint, filename, limit)
	}
	if !validMediaURL(raw) {
		return service.MediaAttachment{}, "invalid_media"
	}
	mime := media.NormalizeMIME(declaredMime)
	typ := media.TypeForMIME(mime, hint)
	if typ == "" {
		return service.MediaAttachment{}, "invalid_media"
	}
	return service.MediaAttachment{
		Type: typ, MimeType: mime, Filename: media.SafeFilename(filename), URL: raw,
	}, ""
}

func attachmentFromFields(f mediaFields, limit int) (service.MediaAttachment, string) {
	declared := firstNonEmpty(f.MimeType, formatStringToMIME(f.Format))
	undetectable := false
	for _, raw := range f.URLs {
		att, reason := attachmentFromURL(raw, declared, f.Hint, f.Filename, limit)
		if reason == "" {
			return att, ""
		}
		if reason == "undetectable_mime" {
			undetectable = true
		}
	}
	for _, raw := range f.Datas {
		att, reason := attachmentFromInline(raw, declared, f.Hint, f.Filename, limit)
		if reason == "" {
			return att, ""
		}
		if reason == "undetectable_mime" {
			undetectable = true
		}
	}
	if undetectable {
		return service.MediaAttachment{}, "undetectable_mime"
	}
	return service.MediaAttachment{}, "invalid_media"
}

// logOutputDiscards records structurally discarded output media with bounded
// fields (never URL, bytes or credential). It runs before rejecting a response
// whose media was entirely invalid so the discards remain observable.
func logOutputDiscards(req *service.CompletionRequest, issues []service.OutputAttachmentIssue) {
	for _, issue := range issues {
		fields := []zap.Field{
			zap.String("reason", issue.Reason),
			zap.Int("attachment_index", issue.Index),
			zap.String("message_id", req.MessageID),
		}
		if req.ConversationID != "" {
			fields = append(fields, zap.String("conversation_id", req.ConversationID))
		}
		logger.Warn("ai_output_attachment_skipped", fields...)
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS (compilação; a extração Chat é importada na Task 72 e exercitada via provider na Task 77).

---



---

## Phase 15: Nível 15 do grafo

> **Execution:** non-blocking — level 15 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 26: Testes de segurança/validação da saída (MIME, conteúdo ativo, filename, falhas)

**Depends on:** [25]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_security_test.go`

**Verify:** `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_OutputSecurityAndFilename|TestGenerateAIResponse_OutputLogFields'` — Expected: FAIL em runtime (`Execute` ainda não processa `completion.Attachments`). Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 17 (harness), Task 25.
- Produces: testes de saída: issues geram nota; HTML/SVG/declarado divergente/bytes sem MIME rejeitados antes do upload; filename do provedor sanitizado (sem CR/LF/aspas/barras, sufixo preservado, fallback) antes de persistir/encaminhar; storage nil, falha de upload e URL inválida com notas distintas; somente válidos sobem; logs `ai_output_attachment_skipped` e `ai_output_attachment_rejected` carregam `message_id`, `conversation_id`, `channel_type`, `attachment_index`, `type` e `mime_type` normalizados quando conhecidos e `reason`, sem metadados brutos/parâmetros/query.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_security_test.go`:

```go
package usecase_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputSecurityAndFilename(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	p := &mmProvider{out: &service.CompletionResponse{
		Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 1, Reason: "invalid_media"}},
		Attachments: []service.MediaAttachment{
			{MimeType: "image/png", Filename: "../../evil\r\nX-Injected: 1\".png", Data: []byte("<html><script>alert(1)</script></html>")},
			{MimeType: "image/svg+xml", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
			{MimeType: "image/png", Filename: "../evil\r\nX-Injected: 1\".png", Data: png},
		},
	}}
	store := newMMStore()
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 1)
	require.Len(t, store.objects, 1)
	name := out.Attachments[0].Filename
	assert.NotContains(t, name, "\r")
	assert.NotContains(t, name, "\n")
	assert.NotContains(t, name, "\"")
	assert.NotContains(t, name, "/")
	assert.NotContains(t, name, "\\")
	assert.True(t, strings.HasSuffix(name, ".png"))
	assert.Contains(t, out.Response, "conteúdo ativo não permitido")
	assert.Contains(t, out.Response, "mídia inválida")

	t.Run("storage_nil", func(t *testing.T) {
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, nil, nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "armazenamento de mídia indisponível")
	})
	t.Run("upload_failure", func(t *testing.T) {
		st := newMMStore()
		st.fail = true
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, st, nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "falha ao salvar no armazenamento")
	})
	t.Run("invalid_output_url", func(t *testing.T) {
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", URL: "ftp://bad/x.png"}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, newMMStore(), nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "URL inválida")
	})
}

func TestGenerateAIResponse_OutputLogFields(t *testing.T) {
	if os.Getenv("AI_USECASE_OUTPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_OutputLogFields$")
		cmd.Env = append(os.Environ(), "AI_USECASE_OUTPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{
			`"msg":"ai_output_attachment_rejected"`,
			`"msg":"ai_output_attachment_skipped"`,
			`"message_id":"msg-1"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"capability_rejected"`,
			`"reason":"mime_rejected"`,
			`"type":"audio"`, `"mime_type":"audio/wav"`,
			`"type":"document"`, `"mime_type":"text/html"`,
		} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "x-evil-param")
		assert.NotContains(t, string(b), "sensitive-query-value")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: wav, SizeBytes: int64(len(wav))},
		{Type: "document", MimeType: "text/html; x-evil-param=1", Filename: "evil.html?sig=sensitive-query-value", Data: []byte("<html>evil</html>")},
	}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_OutputSecurityAndFilename|TestGenerateAIResponse_OutputLogFields' -v`
Expected: FAIL em runtime — `out.Attachments` vazio / sem notas.

---

### Task 27: Testes de orçamento de canal, descarte tardio e limpeza limitada

**Depends on:** [25]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_budget_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestGenerateAIResponse_OutputBudgetAndCleanup` — Expected: FAIL em runtime. Red baseline desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 17 (harness, incluindo `failAt`/`waitUploadAt`/`waitDeleteCtx`/`deleted`), Task 25.
- Cenário de expiração tardia: o primeiro upload sobrevive, o segundo falha e exige limpeza, o terceiro aguarda o fim da geração. O `Delete` consome a janela compartilhada de limpeza. Exigir que a auditoria registre apenas a URL durável e os metadados do sobrevivente e que ainda reste tempo para envio.
- Produces: testes de rejeição individual de canal (áudio WAV rejeitado no Webchat mantendo imagem), `BodyBytes` do primeiro restante com texto de 1 MiB (SMS), rejeição tardia após falha de upload do segundo removendo objeto já publicado (`store.objects` vazio, `deleted` não vazio, notas para os dois), remoção EFETIVA do objeto já publicado após o deadline de geração (upload do segundo estoura o prazo de geração; a nota de deadline revalida o primeiro já gravado, descarta e remove o objeto, com auditoria preservada), limpeza com contexto limitado (store que bloqueia em `<-ctx.Done()` não trava o `Execute` após deadline de 80 ms), remoção lenta com orçamento preservado para auditoria, e storage local que ignora ctx (upload bloqueado além do prazo/reserva): `Execute` retorna dentro do prazo do chamador com auditoria preservada, nenhum upload novo é iniciado após o deadline e, quando o upload abandonado conclui com sucesso depois do cancelamento do chamador, o objeto é removido sem ficar órfão.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_budget_test.go`:

```go
package usecase_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputBudgetAndCleanup(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("channel_rejection_individual", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "ok.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 28)...), SizeBytes: 44},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		assert.Equal(t, "image", out.Attachments[0].Type)
		assert.Contains(t, out.Response, "não é suportado no canal Webchat")
		assert.Contains(t, out.Response, `[Anexo "no.wav" não enviado:`)
		require.Len(t, store.objects, 1)
	})
	t.Run("first_remaining_budget_uses_final_body", func(t *testing.T) {
		store := newMMStore()
		full := make([]byte, 5<<20)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{
			Content: strings.Repeat("t", 1<<20), Model: "m",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
				{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
			},
		}}
		uc, _ := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		require.Len(t, store.objects, 1)
		assert.Equal(t, "second.png", out.Attachments[0].Filename)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
		assert.Empty(t, store.deleted, "first was rejected before upload")
	})
	t.Run("late_budget_rejection_removes_uploaded_object", func(t *testing.T) {
		store := newMMStore()
		store.failAt = 2
		full := make([]byte, (5<<20)-10)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.Empty(t, out.Attachments)
		assert.Empty(t, store.objects)
		assert.GreaterOrEqual(t, len(store.deleted), 1)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
	})
	t.Run("cleanup_uses_bounded_context", func(t *testing.T) {
		store := newMMStore()
		store.fail = true
		store.waitDeleteCtx = true
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := uc.Execute(ctx, in); done <- err }()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("Execute blocked on cleanup after context deadline")
		}
	})
	t.Run("effective_cleanup_after_generation_timeout", func(t *testing.T) {
		store := newMMStore()
		store.waitUploadAt = 2
		full := make([]byte, (5<<20)-10)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		// A geração usa só metade deste prazo curto. A nota do deadline do
		// segundo upload revalida o primeiro já gravado e o descarta.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := uc.Execute(ctx, in)
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
		assert.Empty(t, out.Attachments)
		assert.Empty(t, store.objects, "uploaded object must be removed after the generation deadline")
		assert.NotEmpty(t, store.deleted)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
		require.NotNil(t, audit.last, "audit must still run in the reserved window")
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})
	t.Run("late_timeout_and_slow_cleanup_leave_budget_for_survivor_audit", func(t *testing.T) {
		store := newMMStore()
		store.failAt = 2       // Enfileira uma exclusão antes de expirar a geração.
		store.waitUploadAt = 3 // Só retorna quando o contexto da geração expira.
		store.waitDeleteCtx = true
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "survivor.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "failed.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "slow.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := uc.Execute(ctx, in)
		require.NoError(t, err)
		require.NoError(t, ctx.Err(), "callback must retain time for outbound send")
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.Greater(t, time.Until(deadline), 150*time.Millisecond, "leave a usable send budget")
		store.mu.Lock()
		uploads, liveDeletes, objects := store.uploads, store.deleteLive, len(store.objects)
		store.mu.Unlock()
		require.Equal(t, 3, uploads)
		require.Equal(t, 1, liveDeletes, "cleanup must start under a live context after generation expires")
		require.Len(t, out.Attachments, 1)
		require.Equal(t, 1, objects)
		assert.Equal(t, "survivor.png", out.Attachments[0].Filename)
		assert.Contains(t, out.Response, `[Anexo "failed.png" não enviado:`)
		assert.Contains(t, out.Response, `[Anexo "slow.png" não enviado:`)
		require.NotNil(t, audit.last, "the repository rejects writes with an expired generation context")
		refs, ok := audit.last.Prompt["output_attachments"].([]map[string]interface{})
		require.True(t, ok)
		require.Len(t, refs, 1)
		require.NotEmpty(t, out.Attachments[0].URL)
		assert.Equal(t, out.Attachments[0].URL, refs[0]["url"])
		assert.Equal(t, "survivor.png", refs[0]["filename"])
	})
	t.Run("upload_ignoring_ctx_beyond_reserve_leaves_no_orphan", func(t *testing.T) {
		// LocalClient Upload/Delete ignore ctx. The first upload blocks past
		// the whole reserve: Execute must still return within the caller
		// deadline with audit preserved, never start the second upload, and
		// remove the object once the abandoned upload finally succeeds.
		base := newMMStore()
		store := &localCtxStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{})}
		unblock := sync.OnceFunc(func() { close(store.block) })
		defer unblock()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		// Caller budget 2s: generation deadline ~1s, finalize cutoff ~1.8s.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		type result struct {
			count int
			resp  string
			err   error
		}
		done := make(chan result, 1)
		go func() {
			o, err := uc.Execute(ctx, in)
			r := result{err: err}
			if o != nil {
				r.count = len(o.Attachments)
				r.resp = o.Response
			}
			done <- r
		}()
		select {
		case <-store.started:
		case <-time.After(2 * time.Second):
			t.Fatal("first upload never started")
		}
		var res result
		select {
		case res = <-done:
		case <-time.After(1700 * time.Millisecond):
			t.Fatal("Execute blocked on a storage operation that ignores ctx")
		}
		require.NoError(t, res.err)
		require.NoError(t, ctx.Err(), "caller budget must survive for finalize/send")
		assert.Zero(t, res.count)
		assert.Contains(t, res.resp, `[Anexo "a.png" não enviado:`)
		assert.Contains(t, res.resp, `[Anexo "b.png" não enviado:`)
		require.NotNil(t, audit.last, "audit must still run in the reserved finalize window")
		// Cancel the caller before the abandoned upload finishes: cleanup must
		// still remove the late object with its own bounded context.
		cancel()
		unblock()
		require.Eventually(t, func() bool {
			base.mu.Lock()
			defer base.mu.Unlock()
			return base.uploads == 1 && len(base.objects) == 0 && len(base.deleted) == 1
		}, 2*time.Second, 10*time.Millisecond, "late upload object must be removed without orphan")
	})
}

// localCtxStore mimics LocalClient (MEDIA_UPLOAD_DIR): Upload ignores ctx and
// only finishes when block is closed, then stores the object.
type localCtxStore struct {
	*mmStore
	started chan struct{}
	block   chan struct{}
	once    sync.Once
}

func (s *localCtxStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.once.Do(func() { close(s.started) })
	<-s.block
	return s.mmStore.Upload(ctx, key, data, contentType)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run TestGenerateAIResponse_OutputBudgetAndCleanup -v`
Expected: FAIL em runtime — sem processamento de anexos/limpeza.

---

### Task 28: Testes do ciclo de vida dos objetos e escalonamento

**Depends on:** [25]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_lifecycle_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestGenerateAIResponse_OutputLifecycle` — Expected: FAIL em runtime. Red baseline desta task; cobre o achado 6.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 17 (harness), Task 25.
- Produces: testes de ciclo de vida: `ShouldEscalate` (threshold 0.99) não grava objetos nem `output_attachments`; resultado aceito grava exatamente 1 objeto, referenciado pela URL durável em `output` e em `promptData["output_attachments"]` (sem bytes). Projeção HTTP pertence à T34, cujo teste compila após T33.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_lifecycle_test.go`:

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"testing"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputLifecycle(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("escalation_stores_nothing", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "talvez", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		in.Bot.Config.ConfidenceThreshold = 0.99
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.True(t, out.ShouldEscalate)
		assert.Empty(t, out.Attachments)
		assert.Empty(t, store.objects)
		require.NotNil(t, audit.last)
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})
	t.Run("accepted_object_referenced_by_audit_and_output", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		require.Len(t, store.objects, 1)
		var storedKey string
		for k := range store.objects {
			storedKey = k
		}
		assert.Contains(t, out.Attachments[0].URL, storedKey)
		require.NotNil(t, audit.last)
		refs, ok := audit.last.Prompt["output_attachments"]
		require.True(t, ok)
		raw, err := json.Marshal(refs)
		require.NoError(t, err)
		assert.Contains(t, string(raw), out.Attachments[0].URL)
		assert.NotContains(t, string(raw), "pngdata")
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run TestGenerateAIResponse_OutputLifecycle -v`
Expected: FAIL em runtime — sem anexos/auditoria. Não referencia `HTTPOutput`; a projeção HTTP é testada na T34, depois de T33.

---

### Task 29: Teste da janela de URL assinada contra `MediaHandler`

**Depends on:** [25]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_signed_url_test.go`

**Verify:** `go test ./internal/application/usecase/... -run TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed` — Expected: FAIL em runtime (anexo não é persistido). Red baseline desta task; cobre o contrato de URL durável×assinada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 17 (harness), Task 25, `handlers.NewMediaHandler`, `storage.NewLocalClient`, `storage.NewMediaSigner`.
- Produces: prova de que a saída persistida tem URL durável sem query sob `attachments/tenant-1/ai/...`, a cópia assinada abre no `MediaHandler` (200) e a URL sem assinatura recebe 401 com a janela de transição fechada.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_signed_url_test.go`:

```go
package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := storage.NewLocalClient(t.TempDir(), "/uploads/media")
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	p := &mmProvider{out: &service.CompletionResponse{Content: "", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, signer)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 1)
	durable := out.Attachments[0].URL
	assert.NotContains(t, durable, "?")
	signed := signer.SignURL(durable)
	assert.Contains(t, signed, "exp=")
	assert.Contains(t, signed, "sig=")
	assert.Empty(t, out.Response)
	key, ok := storage.MediaKeyFromURL(durable)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(key, "attachments/tenant-1/ai/"))

	h := handlers.NewMediaHandler(store, handlers.MediaAccess{Signer: signer, UnsignedUntil: time.Now().Add(-time.Hour)})
	router := gin.New()
	router.GET("/api/v1/media/*key", h.Serve)
	u, err := url.Parse(signed)
	require.NoError(t, err)
	serve := func(rawPath string) int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, rawPath, nil))
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, serve(u.RequestURI()))
	assert.Equal(t, http.StatusUnauthorized, serve(u.Path))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed -v`
Expected: FAIL em runtime — `out.Attachments` vazio.

---

### Task 69: Implementar montagem de bodies com retry texto-only

**Depends on:** [67, 68]

**Files:**
- Create: `internal/adapters/ai/openai/request_body.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compilação/baseline; retry/budget ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 67/68 (`mappedMessage` com `parts`/`notes`/`retryNotes`), Task 54 (`customContent`/`textContent`/`chatPartsContent`/`responsesPartsContent`).
- Produces: `buildCustomChatBody(model, maxTokens, temperature, mapped, stripMedia) ([]byte, error)` e `buildCustomResponsesBody(model, maxOutputTokens, mapped, stripMedia) ([]byte, error)` — sem mídia/mensagens sem partes continuam `content` string; com partes vira array com texto+notas primeiro e partes na ordem; `stripMedia` remove partes e acrescenta `retryNotes` (notas por parte retirada) mantendo o texto original.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/request_body.go`:

```go
package openai

import "encoding/json"

func buildCustomChatBody(model string, maxTokens int, temperature float64, mapped []mappedMessage, stripMedia bool) ([]byte, error) {
	req := customChatRequest{
		Model: model, Messages: make([]customChatMessage, 0, len(mapped)),
		MaxTokens: maxTokens, Temperature: temperature,
	}
	for _, m := range mapped {
		content := combineTextNotes(m.text, m.notes)
		if stripMedia {
			content = combineTextNotes(content, m.retryNotes)
		}
		if stripMedia || len(m.parts) == 0 {
			req.Messages = append(req.Messages, customChatMessage{Role: m.role, Content: textContent(content)})
			continue
		}
		parts := make([]customChatPart, 0, len(m.parts)+1)
		if content != "" {
			parts = append(parts, customChatPart{Type: "text", Text: content})
		}
		for _, raw := range m.parts {
			parts = append(parts, raw.(customChatPart))
		}
		req.Messages = append(req.Messages, customChatMessage{Role: m.role, Content: chatPartsContent(parts)})
	}
	return json.Marshal(req)
}

func buildCustomResponsesBody(model string, maxOutputTokens int, mapped []mappedMessage, stripMedia bool) ([]byte, error) {
	req := customResponsesRequest{
		Model: model, Input: make([]customResponsesMessage, 0, len(mapped)),
		MaxOutputTokens: maxOutputTokens,
	}
	for _, m := range mapped {
		content := combineTextNotes(m.text, m.notes)
		if stripMedia {
			content = combineTextNotes(content, m.retryNotes)
		}
		if stripMedia || len(m.parts) == 0 {
			req.Input = append(req.Input, customResponsesMessage{Role: m.role, Content: textContent(content)})
			continue
		}
		parts := make([]customResponsesPart, 0, len(m.parts)+1)
		if content != "" {
			parts = append(parts, customResponsesPart{Type: "input_text", Text: content})
		}
		for _, raw := range m.parts {
			parts = append(parts, raw.(customResponsesPart))
		}
		req.Input = append(req.Input, customResponsesMessage{Role: m.role, Content: responsesPartsContent(parts)})
	}
	return json.Marshal(req)
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS.

---

### Task 72: Implementar extração Chat (por item, alternativas, `video_url`)

**Depends on:** [71, 60]

**Files:**
- Create: `internal/adapters/ai/openai/extract_chat.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken'` — Expected: PASS (compila; extração passa a ser exercitada via provider na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 71 (`flexMediaURL`, `mediaFields`, `attachmentFromFields`, `firstNonEmpty`, `formatString`), Task 60 (testes), `service.MediaAttachment`/`OutputAttachmentIssue`, `media.MaxMediaBytes`.
- Produces: tipos `customChatResponse`/`customChatReply`/`customReplyAudio`/`customReplyImage`/`customReplyFile`/`customChatResponsePart`; `extractChatResult(resp) (text string, atts []service.MediaAttachment, issues []service.OutputAttachmentIssue)` — decodifica array item a item com `json.RawMessage`, isola parte inválida (`invalid_part`), tenta URLs/datas alternativos na mesma parte, lê `video_url`, `message.audio` e `message.images`, lê bytes inline com a mesma regra de MIME detectável e preserva o motivo devolvido por `attachmentFromFields` (`undetectable_mime` para bytes sem MIME detectável, `invalid_media` para o restante).

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/extract_chat.go`:

```go
package openai

import (
	"encoding/json"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

type customChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string          `json:"finish_reason"`
		Message      customChatReply `json:"message"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
}

type customChatReply struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Audio   json.RawMessage `json:"audio,omitempty"`
	Images  json.RawMessage `json:"images,omitempty"`
}

type customReplyAudio struct {
	Data     string          `json:"data,omitempty"`
	Format   json.RawMessage `json:"format,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	URL      string          `json:"url,omitempty"`
	Filename string          `json:"filename,omitempty"`
}

type customReplyImage struct {
	ImageURL flexMediaURL      `json:"image_url,omitempty"`
	URL      string            `json:"url,omitempty"`
	MimeType string            `json:"mime_type,omitempty"`
	Filename string            `json:"filename,omitempty"`
	Audio    *customReplyAudio `json:"audio,omitempty"`
}

type customReplyFile struct {
	FileData string `json:"file_data,omitempty"`
	FileURL  string `json:"file_url,omitempty"`
	URL      string `json:"url,omitempty"`
	Filename string `json:"filename,omitempty"`
}

type customChatResponsePart struct {
	Type       string            `json:"type"`
	Text       string            `json:"text,omitempty"`
	ImageURL   flexMediaURL      `json:"image_url,omitempty"`
	URL        string            `json:"url,omitempty"`
	VideoURL   flexMediaURL      `json:"video_url,omitempty"`
	File       *customReplyFile  `json:"file,omitempty"`
	InputFile  *customReplyFile  `json:"input_file,omitempty"`
	OutputFile *customReplyFile  `json:"output_file,omitempty"`
	Data       string            `json:"data,omitempty"`
	FileData   string            `json:"file_data,omitempty"`
	FileURL    string            `json:"file_url,omitempty"`
	Format     json.RawMessage   `json:"format,omitempty"`
	MimeType   string            `json:"mime_type,omitempty"`
	Filename   string            `json:"filename,omitempty"`
	InputAudio *customReplyAudio `json:"input_audio,omitempty"`
	Audio      *customReplyAudio `json:"audio,omitempty"`
}

func audioFields(a *customReplyAudio, hint string) mediaFields {
	return mediaFields{
		URLs: []string{a.URL}, Datas: []string{a.Data},
		MimeType: a.MimeType, Format: formatString(a.Format),
		Filename: a.Filename, Hint: hint,
	}
}

func replyFileFields(f *customReplyFile, outer customChatResponsePart) mediaFields {
	return mediaFields{
		URLs: []string{f.FileURL, f.URL, outer.FileURL, outer.URL},
		Datas: []string{f.FileData, outer.FileData, outer.Data},
		MimeType: outer.MimeType, Format: formatString(outer.Format),
		Filename: firstNonEmpty(outer.Filename, f.Filename), Hint: "document",
	}
}

func extractChatResult(resp *customChatResponse) (string, []service.MediaAttachment, []service.OutputAttachmentIssue) {
	if len(resp.Choices) == 0 {
		return "", nil, nil
	}
	msg := resp.Choices[0].Message
	var text strings.Builder
	var atts []service.MediaAttachment
	var issues []service.OutputAttachmentIssue
	index, remaining := 0, media.MaxMediaBytes
	recordIssue := func(reason string) {
		index++
		issues = append(issues, service.OutputAttachmentIssue{Index: index, Reason: reason})
	}
	appendFields := func(fields ...mediaFields) {
		index++
		reason := "invalid_media"
		for _, f := range fields {
			att, why := attachmentFromFields(f, remaining)
			if why == "" {
				remaining -= len(att.Data)
				atts = append(atts, att)
				return
			}
			if why == "undetectable_mime" {
				reason = why
			}
		}
		issues = append(issues, service.OutputAttachmentIssue{Index: index, Reason: reason})
	}
	trimmed := strings.TrimSpace(string(msg.Content))
	if trimmed != "" {
		var asString string
		if err := json.Unmarshal(msg.Content, &asString); err == nil {
			text.WriteString(asString)
		} else {
			var rawParts []json.RawMessage
			if err := json.Unmarshal(msg.Content, &rawParts); err == nil {
				for _, raw := range rawParts {
					var part customChatResponsePart
					if err := json.Unmarshal(raw, &part); err != nil {
						var probe struct {
							Type string `json:"type"`
						}
						_ = json.Unmarshal(raw, &probe)
						if strings.ToLower(strings.TrimSpace(probe.Type)) != "text" {
							recordIssue("invalid_part")
						}
						continue
					}
					appendChatResponsePart(part, &text, appendFields)
				}
			} else {
				recordIssue("invalid_part")
			}
		}
	}
	if msg.Audio != nil {
		var audio *customReplyAudio
		if err := json.Unmarshal(msg.Audio, &audio); err != nil {
			recordIssue("invalid_part")
		} else if audio != nil {
			appendFields(audioFields(audio, "audio"))
		}
	}
	var rawImages []json.RawMessage
	if msg.Images != nil {
		if err := json.Unmarshal(msg.Images, &rawImages); err != nil {
			recordIssue("invalid_part")
			rawImages = nil
		}
	}
	for _, raw := range rawImages {
		var img *customReplyImage
		if err := json.Unmarshal(raw, &img); err != nil || img == nil {
			recordIssue("invalid_part")
			continue
		}
		imageField := mediaFields{
			URLs: []string{img.URL, string(img.ImageURL)},
			MimeType: img.MimeType, Filename: img.Filename, Hint: "image",
		}
		if img.Audio != nil {
			appendFields(imageField, audioFields(img.Audio, "audio"))
		} else {
			appendFields(imageField)
		}
	}
	return text.String(), atts, issues
}

func appendChatResponsePart(part customChatResponsePart, text *strings.Builder, appendFields func(...mediaFields)) {
	switch strings.ToLower(strings.TrimSpace(part.Type)) {
	case "text":
		text.WriteString(part.Text)
	case "image_url":
		appendFields(mediaFields{
			URLs: []string{string(part.ImageURL), part.URL},
			Datas: []string{part.Data, part.FileData},
			MimeType: part.MimeType, Filename: part.Filename, Hint: "image",
		})
	case "audio", "input_audio", "output_audio":
		var fields []mediaFields
		if part.Audio != nil {
			fields = append(fields, audioFields(part.Audio, "audio"))
		}
		if part.InputAudio != nil {
			fields = append(fields, audioFields(part.InputAudio, "audio"))
		}
		fields = append(fields, mediaFields{
			URLs: []string{part.URL, part.FileURL}, Datas: []string{part.Data, part.FileData},
			MimeType: part.MimeType, Format: formatString(part.Format),
			Filename: part.Filename, Hint: "audio",
		})
		appendFields(fields...)
	case "file", "input_file", "output_file":
		var fields []mediaFields
		if part.File != nil {
			fields = append(fields, replyFileFields(part.File, part))
		}
		if part.InputFile != nil {
			fields = append(fields, replyFileFields(part.InputFile, part))
		}
		if part.OutputFile != nil {
			fields = append(fields, replyFileFields(part.OutputFile, part))
		}
		fields = append(fields, mediaFields{
			URLs: []string{part.FileURL, part.URL}, Datas: []string{part.FileData, part.Data},
			MimeType: part.MimeType, Format: formatString(part.Format),
			Filename: part.Filename, Hint: "document",
		})
		appendFields(fields...)
	case "video", "video_url", "output_video":
		appendFields(mediaFields{
			URLs: []string{string(part.VideoURL), part.URL, part.FileURL},
			Datas: []string{part.Data, part.FileData},
			MimeType: part.MimeType, Filename: part.Filename, Hint: "video",
		})
	default:
		if part.MimeType != "" || part.URL != "" || part.FileURL != "" || part.Data != "" || part.FileData != "" {
			mime := media.NormalizeMIME(part.MimeType)
			appendFields(mediaFields{
				URLs: []string{part.URL, part.FileURL}, Datas: []string{part.Data, part.FileData},
				MimeType: mime, Format: formatString(part.Format),
				Filename: part.Filename, Hint: media.TypeForMIME(mime, ""),
			})
		}
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS (compilação; extração Chat ainda não é chamada até a Task 74/77).

---



---

## Phase 16: Nível 16 do grafo

> **Execution:** non-blocking — level 16 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 30: Implementar coleta/validação de candidatos de saída

**Depends on:** [13, 7, 11, 9, 26, 27, 28, 29]

**Files:**
- Create: `internal/application/usecase/output_candidates.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope|TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput'` — Expected: PASS (compila; testes de saída ficam verdes na Task 32).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 5/7/9/11/13 (`media` helpers), Tasks 26-29 (testes de saída); `plugin.DeliveryCapabilitiesFor`/`ValidateAttachment`/`ChannelDisplayName`; `uuid`.
- Produces: `outputCandidate{input *AttachmentInput; index int; key string; data []byte; uploaded bool}`; `outputFilename` (SafeFilename + fallback `<tipo>-<n>.<ext>` via `media.CanonicalType`/`ExtensionForMIME`); `outputNote`; `validOutputURL`; `validMediaOrigin`; `outputLogMIME`/`outputLogType`/`outputLogIdentity`/`outputLogFields` normalizam `type` e `mime_type` (metadados brutos nunca vão ao log); logs `ai_output_attachment_skipped`/`ai_output_attachment_rejected` carregam `message_id`, `conversation_id`, `channel_type`, `attachment_index`, `type` e `mime_type` quando conhecidos e `reason`; `collectOutputCandidates` — issues viram notas; fetch com política de egresso e teto; vazio/URL inválida/tamanho; `media.ValidateOutputMedia` (MIME/bytes/ativo); storage nil; origem pública; pré-validação de capability antes de upload; chave `attachments/<tenantID>/ai/<uuid><ext>`; URL durável `media.ProxyURL`; agregado `remaining` 64 MiB.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/output_candidates.go`:

```go
package usecase

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)

type outputCandidate struct {
	input    *AttachmentInput
	index    int
	key      string
	data     []byte
	uploaded bool
}

func canonicalOutputType(mimeType string) string {
	return media.CanonicalType(mimeType)
}

func outputFilename(att service.MediaAttachment, idx int, mimeType string) string {
	if name := media.SafeFilename(att.Filename); name != "" {
		return name
	}
	mime := media.NormalizeMIME(mimeType)
	if mime == "" {
		mime = media.NormalizeMIME(att.MimeType)
	}
	typ := canonicalOutputType(mime)
	ext := ".bin"
	if mime != "" {
		ext = media.ExtensionForMIME(mime)
	}
	return fmt.Sprintf("%s-%d%s", typ, idx, ext)
}

func outputNote(filename, reason, channelName string) string {
	if strings.Contains(reason, "no canal ") {
		return fmt.Sprintf(`[Anexo %q não enviado: %s.]`, filename, reason)
	}
	return fmt.Sprintf(`[Anexo %q não enviado: %s no canal %s.]`, filename, reason, channelName)
}

func validOutputURL(raw string) bool {
	u, err := url.Parse(raw)
	return raw == strings.TrimSpace(raw) && err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func validMediaOrigin(base string) bool {
	origin, err := url.Parse(base)
	return err == nil && origin.Hostname() != "" && (origin.Scheme == "https" || origin.Scheme == "http") &&
		origin.User == nil && (origin.Path == "" || origin.Path == "/") &&
		origin.RawQuery == "" && origin.Fragment == ""
}

// outputLogMIME keeps only normalized, safe MIME metadata for logs; raw
// provider metadata with parameters or control characters is omitted.
func outputLogMIME(raw string) string {
	m := media.NormalizeMIME(raw)
	if m == "" {
		return ""
	}
	for _, r := range m {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '/' || r == '.' || r == '+' || r == '-' || r == '_' {
			continue
		}
		return ""
	}
	return m
}

func outputLogType(raw string) string {
	switch t := strings.ToLower(strings.TrimSpace(raw)); t {
	case "image", "video", "audio", "document":
		return t
	default:
		return ""
	}
}

func outputLogIdentity(att service.MediaAttachment, detectedMIME string) (string, string) {
	mimeType := outputLogMIME(detectedMIME)
	if mimeType == "" {
		mimeType = outputLogMIME(att.MimeType)
	}
	return outputLogType(media.TypeForMIME(mimeType, att.Type)), mimeType
}

func outputLogFields(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) []zap.Field {
	fields := []zap.Field{
		zap.String("message_id", input.MessageID),
		zap.String("conversation_id", input.ConversationID),
		zap.String("channel_type", channelType),
		zap.Int("attachment_index", idx),
		zap.String("reason", reason),
	}
	if typ = outputLogType(typ); typ != "" {
		fields = append(fields, zap.String("type", typ))
	}
	if mimeType = outputLogMIME(mimeType); mimeType != "" {
		fields = append(fields, zap.String("mime_type", mimeType))
	}
	return fields
}

func (uc *GenerateAIResponseUseCase) logOutputSkipped(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) {
	logger.Warn("ai_output_attachment_skipped", outputLogFields(input, channelType, idx, typ, mimeType, reason)...)
}

func (uc *GenerateAIResponseUseCase) logOutputRejected(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) {
	logger.Warn("ai_output_attachment_rejected", outputLogFields(input, channelType, idx, typ, mimeType, reason)...)
}

func (uc *GenerateAIResponseUseCase) collectOutputCandidates(
	ctx context.Context,
	input *GenerateAIResponseInput,
	channel *entity.Channel,
	attachments []service.MediaAttachment,
	issues []service.OutputAttachmentIssue,
) ([]outputCandidate, []string) {
	channelType := string(channel.Type)
	channelName := plugin.ChannelDisplayName(channelType)
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	var candidates []outputCandidate
	var notes []string
	for _, issue := range issues {
		notes = append(notes, outputNote(fmt.Sprintf("anexo-%d", issue.Index), "mídia inválida", channelName))
		uc.logOutputSkipped(input, channelType, issue.Index, "", "", issue.Reason)
	}
	remaining := media.MaxMediaBytes
	originOK := validMediaOrigin(uc.mediaBase)
	for i, att := range attachments {
		idx := i + 1
		data := att.Data
		declaredMime := att.MimeType
		logType, logMime := outputLogIdentity(att, "")
		if len(data) == 0 && att.URL != "" {
			if !validOutputURL(att.URL) {
				notes = append(notes, outputNote(outputFilename(att, idx, ""), "URL inválida", channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, "invalid_url")
				continue
			}
			fetched, _, err := media.FetchMediaWithPolicy(ctx, att.URL, att.Filename, uc.egressPolicy)
			if err != nil {
				reason, text := "download_failed", "falha ao obter o arquivo"
				if stderrors.Is(err, media.ErrTooLarge) {
					reason, text = "too_large", "tamanho acima do limite"
				}
				notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), text, channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, reason)
				continue
			}
			data = fetched
		}
		if len(data) == 0 {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "mídia inválida", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "invalid_media")
			continue
		}
		if len(data) > remaining {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "tamanho acima do limite", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "too_large")
			continue
		}
		mimeType, allowed := media.ValidateOutputMedia(declaredMime, data)
		logType, logMime = outputLogIdentity(att, mimeType)
		if !allowed {
			notes = append(notes, outputNote(outputFilename(att, idx, mimeType), "MIME incompatível ou conteúdo ativo não permitido", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "mime_rejected")
			continue
		}
		filename := outputFilename(att, idx, mimeType)
		if uc.mediaStore == nil {
			notes = append(notes, outputNote(filename, "armazenamento de mídia indisponível", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "storage_unavailable")
			continue
		}
		if !originOK {
			notes = append(notes, outputNote(filename, "origem pública de mídia indisponível", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "media_origin_unavailable")
			continue
		}
		key := fmt.Sprintf("attachments/%s/ai/%s%s", input.TenantID, uuid.New().String(), media.ExtensionForMIME(mimeType))
		in := &AttachmentInput{
			Type: canonicalOutputType(mimeType), URL: media.ProxyURL(uc.mediaBase, key),
			Filename: filename, MimeType: mimeType, SizeBytes: int64(len(data)),
		}
		if err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
			URL: in.URL, Type: in.Type, MimeType: in.MimeType, Filename: in.Filename, SizeBytes: in.SizeBytes,
		}); err != nil {
			notes = append(notes, outputNote(filename, err.Error(), channelName))
			uc.logOutputRejected(input, channelType, idx, logType, logMime, "capability_rejected")
			continue
		}
		remaining -= len(data)
		candidates = append(candidates, outputCandidate{input: in, index: idx, key: key, data: data})
	}
	return candidates, notes
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope|TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput'`
Expected: PASS (compilação e baseline; saída fica verde na Task 32).

---

### Task 74: Implementar completion Chat custom com retry

**Depends on:** [67, 69, 70, 72, 73, 64, 55, 57, 59]

**Files:**
- Create: `internal/adapters/ai/openai/complete_chat.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compilação/baseline; entrada/retry/saída Chat ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 67/69/70/72/73/64/54; `custombody.ErrInvalidResponse`; `logOutputDiscards` (Task 71).
- Produces: `(*Provider).completeCustomChat(ctx, req, model, maxTokens, temperature, startTime) (*service.CompletionResponse, error)` — mapeia entrada, monta body, chama `postCustomWithBudget("/chat/completions", ..., false, customMaxResponseBytes)`, retry único texto-only em 4xx com `mediaParts > 0`, extrai `extractChatResult`, rejeita credencial dividida entre partes de texto no texto final concatenado (`ErrCredentialLeak`, mesma verificação sanitizada de Responses), rejeita resposta sem texto nem mídia utilizável (`ErrInvalidResponse`) registrando os descartes com `logOutputDiscards` antes do retorno de erro, devolve tokens/latência/finish reason.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/complete_chat.go`:

```go
package openai

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
)

func (p *Provider) completeCustomChat(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, startTime time.Time) (*service.CompletionResponse, error) {
	mapped, mediaParts := p.mapChatInput(ctx, req)
	body, err := buildCustomChatBody(model, maxTokens, temperature, mapped, false)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	call := func(body []byte) (*customChatResponse, error) {
		var resp customChatResponse
		if err := p.client.postCustomWithBudget(ctx, "/chat/completions", body, &resp, false, customMaxResponseBytes); err != nil {
			return nil, err
		}
		return &resp, nil
	}
	resp, err := call(body)
	if err != nil {
		if status, ok := shouldRetryTextOnly(err, mediaParts); ok {
			logRetryTextOnly(req, status, mediaParts)
			retryBody, mErr := buildCustomChatBody(model, maxTokens, temperature, mapped, true)
			if mErr != nil {
				return nil, fmt.Errorf("OpenAI completion failed: %w", mErr)
			}
			resp, err = call(retryBody)
		}
		if err != nil {
			return nil, fmt.Errorf("OpenAI completion failed: %w", err)
		}
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in OpenAI response")
	}
	content, atts, issues := extractChatResult(resp)
	// The wire scanner only sees individual JSON strings, so a credential split
	// across text parts would slip through. Re-check the final concatenated text
	// exactly like ValidateResponsesAndMedia does for Responses.
	if p.client.apiKey != "" && strings.Contains(content, p.client.apiKey) {
		return nil, fmt.Errorf("OpenAI completion failed: %w", custombody.ErrCredentialLeak)
	}
	if strings.TrimSpace(content) == "" && len(atts) == 0 {
		logOutputDiscards(req, issues)
		return nil, fmt.Errorf("OpenAI completion failed: %w", custombody.ErrInvalidResponse)
	}
	return &service.CompletionResponse{
		Content: content, Attachments: atts, AttachmentIssues: issues,
		Model: resp.Model, TokensUsed: resp.Usage.TotalTokens,
		PromptTokens: resp.Usage.PromptTokens, CompTokens: resp.Usage.CompletionTokens,
		FinishReason: resp.Choices[0].FinishReason,
		LatencyMs:    time.Since(startTime).Milliseconds(),
	}, nil
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS.

---

### Task 75: Implementar completion Responses custom com retry e extração

**Depends on:** [68, 69, 70, 71, 73, 64, 48, 56, 57, 59, 5, 7]

**Files:**
- Create: `internal/adapters/ai/openai/complete_responses.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compilação/baseline; Responses/retry/saída ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 68/69/70/73/64/54, Task 48 (`custombody.ValidateResponsesAndMedia`), Tasks 5/7 (`media`), `logOutputDiscards` (Task 71).
- Produces: `(*Provider).completeCustomResponses(ctx, req, model, maxTokens, startTime) (*service.CompletionResponse, error)` — clamp `max_output_tokens` ≥ `ResponsesMinOutputTokens`, mapeia entrada, chama `postCustomWithBudget("/responses", ..., true, customMaxResponseBytes)`, retry texto-only em 4xx com `mediaParts > 0`, usa `ValidateResponsesAndMedia` uma única vez, registra os descartes com `logOutputDiscards` quando `ValidateResponsesAndMedia` rejeita a resposta inteira (antes do retorno de erro), converte `OutputMedia` em `MediaAttachment` (MIME detectado/declarado, filename sanitizado e fallback `image-<n><ext>`, `SizeBytes=len(Data)`), `AttachmentIssues` dos descartes, tokens/finish reason/status incomplete.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/complete_responses.go`:

```go
package openai

import (
	"context"
	"fmt"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

func (p *Provider) completeCustomResponses(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, startTime time.Time) (*service.CompletionResponse, error) {
	maxOutputTokens := maxTokens
	if maxOutputTokens < custombody.ResponsesMinOutputTokens {
		maxOutputTokens = custombody.ResponsesMinOutputTokens
	}
	mapped, mediaParts := p.mapResponsesInput(ctx, req)
	body, err := buildCustomResponsesBody(model, maxOutputTokens, mapped, false)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	call := func(body []byte) (*custombody.ResponsesResponse, error) {
		var resp custombody.ResponsesResponse
		if err := p.client.postCustomWithBudget(ctx, "/responses", body, &resp, true, customMaxResponseBytes); err != nil {
			return nil, err
		}
		return &resp, nil
	}
	resp, err := call(body)
	if err != nil {
		if status, ok := shouldRetryTextOnly(err, mediaParts); ok {
			logRetryTextOnly(req, status, mediaParts)
			retryBody, mErr := buildCustomResponsesBody(model, maxOutputTokens, mapped, true)
			if mErr != nil {
				return nil, fmt.Errorf("OpenAI completion failed: %w", mErr)
			}
			resp, err = call(retryBody)
		}
		if err != nil {
			return nil, fmt.Errorf("OpenAI completion failed: %w", err)
		}
	}
	files, discarded, err := custombody.ValidateResponsesAndMedia(resp, p.client.apiKey)
	issues := make([]service.OutputAttachmentIssue, 0, len(discarded))
	for _, d := range discarded {
		issues = append(issues, service.OutputAttachmentIssue{Index: d.Index, Reason: d.Reason})
	}
	if err != nil {
		logOutputDiscards(req, issues)
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	content := resp.Text()
	atts := make([]service.MediaAttachment, 0, len(files))
	imageCount := 0
	for _, f := range files {
		mime := media.NormalizeMIME(firstNonEmpty(f.MIME, formatStringToMIME(f.Format)))
		name := media.SafeFilename(f.Filename)
		if len(f.Data) != 0 {
			resolved, ok := media.ResolveInlineMIME(mime, f.Data)
			if !ok {
				issues = append(issues, service.OutputAttachmentIssue{Index: len(atts) + len(issues) + 1, Reason: "undetectable_mime"})
				continue
			}
			mime = resolved
			if f.Kind == "image" && name == "" {
				imageCount++
				name = fmt.Sprintf("image-%d%s", imageCount, media.ExtensionForMIME(mime))
			}
		}
		atts = append(atts, service.MediaAttachment{
			Type: media.TypeForMIME(mime, f.Kind), MimeType: mime, Filename: name,
			URL: f.URL, Data: f.Data, SizeBytes: int64(len(f.Data)),
		})
	}
	tokensUsed := resp.Usage.TotalTokens
	if tokensUsed == 0 {
		tokensUsed = resp.Usage.InputTokens + resp.Usage.OutputTokens
	}
	finishReason := "stop"
	if resp.Status == "incomplete" {
		finishReason = "length"
	}
	return &service.CompletionResponse{
		Content: content, Attachments: atts, AttachmentIssues: issues,
		Model: resp.Model, TokensUsed: tokensUsed,
		PromptTokens: resp.Usage.InputTokens, CompTokens: resp.Usage.OutputTokens,
		FinishReason: finishReason, LatencyMs: time.Since(startTime).Milliseconds(),
	}, nil
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS.

---



---

## Phase 17: Nível 17 do grafo

> **Execution:** non-blocking — level 17 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 31: Implementar upload, orçamento do primeiro restante e limpeza

**Depends on:** [30]

**Files:**
- Create: `internal/application/usecase/output_upload.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope'` — Expected: PASS (compila; saída fica verde na Task 32).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 30 (`collectOutputCandidates`, `outputCandidate`, `outputNote`), `plugin.DeliveryBodyBytes`/`ValidateAttachment`.
- Produces: `(*GenerateAIResponseUseCase).processOutputAttachments(ctx, cleanupParent, input, channel, baseText, attachments, issues) ([]*AttachmentInput, []string)` — uploads sob `ctx` com espera limitada mesmo quando o storage ignora o contexto (`LocalClient`): a chamada roda em goroutine e o `Execute` para de esperar em `ctx.Done()`, descarta o candidato com nota/log, revalida o primeiro restante (inclusive objeto já gravado) e agenda remoção do objeto se o upload abandonado concluir com sucesso. Limpeza normal usa um único contexto compartilhado derivado de `cleanupParent` (máximo 3 s a partir da primeira limpeza, limitado pelo cutoff em `cleanupParent` da T32) e cada `Delete` também é esperado com limite, sem bloquear o orçamento de auditoria/envio. Exceção explícita ao contexto do pai: a remoção de upload abandonado que só conclui depois do cutoff usa `context.WithTimeout(context.WithoutCancel(cleanupParent), 3*time.Second)` (valores preservados, prazo próprio de 3 s) para não deixar objeto órfão após o retorno; falha é registrada como `cleanup_failed`. Nunca usa a geração expirada. Todos os logs de saída carregam `type`/`mime_type` normalizados quando conhecidos.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/output_upload.go`:

```go
package usecase

import (
	"context"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/plugin"
)

// processOutputAttachments validates and persists the model's output media.
// Any candidate discarded after upload is removed from storage; every discard
// yields a visible note and a structured log.
func (uc *GenerateAIResponseUseCase) processOutputAttachments(
	ctx context.Context,
	cleanupParent context.Context,
	input *GenerateAIResponseInput,
	channel *entity.Channel,
	baseText string,
	attachments []service.MediaAttachment,
	issues []service.OutputAttachmentIssue,
) ([]*AttachmentInput, []string) {
	channelType := string(channel.Type)
	channelName := plugin.ChannelDisplayName(channelType)
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	candidates, notes := uc.collectOutputCandidates(ctx, input, channel, attachments, issues)

	type deletion struct {
		key      string
		index    int
		typ      string
		mimeType string
	}
	var discarded []deletion
	recheckFirst := func() {
		for len(candidates) > 0 {
			first := candidates[0]
			bodyBytes := plugin.DeliveryBodyBytes(channelType, appendResponseNotes(baseText, notes), "")
			err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
				URL: first.input.URL, Type: first.input.Type, MimeType: first.input.MimeType,
				Filename: first.input.Filename, SizeBytes: first.input.SizeBytes, BodyBytes: bodyBytes,
			})
			if err == nil {
				break
			}
			if first.uploaded {
				discarded = append(discarded, deletion{
					key: first.key, index: first.index,
					typ: first.input.Type, mimeType: first.input.MimeType,
				})
			}
			notes = append(notes, outputNote(first.input.Filename, err.Error(), channelName))
			uc.logOutputRejected(input, channelType, first.index, first.input.Type, first.input.MimeType, "channel_budget")
			candidates = candidates[1:]
		}
	}
	// uploadBounded never lets a storage call that ignores ctx consume the
	// audit/send reserve. If an abandoned upload later succeeds, its object is
	// deleted with a bounded cleanup context detached from the expired parent.
	uploadBounded := func(c outputCandidate) error {
		done := make(chan error, 1)
		go func() {
			_, err := uc.mediaStore.Upload(ctx, c.key, c.data, c.input.MimeType)
			done <- err
		}()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			go func() {
				if err := <-done; err == nil {
					cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(cleanupParent), 3*time.Second)
					defer cancel()
					if err := uc.mediaStore.Delete(cleanupCtx, c.key); err != nil {
						uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "cleanup_failed")
					}
				}
			}()
			return ctx.Err()
		}
	}
	recheckFirst()
	for i := 0; i < len(candidates); {
		c := candidates[i]
		if c.uploaded {
			i++
			continue
		}
		// Do not start new uploads once the generation deadline passed; a
		// note added here changes BodyBytes and must revalidate the first
		// remaining (possibly already uploaded and needing removal).
		if ctx.Err() != nil {
			notes = append(notes, outputNote(c.input.Filename, "falha ao salvar no armazenamento", channelName))
			uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_deadline")
			candidates = append(candidates[:i], candidates[i+1:]...)
			recheckFirst()
			i = 0
			continue
		}
		if err := uploadBounded(c); err != nil {
			timedOut := ctx.Err() != nil
			notes = append(notes, outputNote(c.input.Filename, "falha ao salvar no armazenamento", channelName))
			if timedOut {
				uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_deadline")
			} else {
				uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_failed")
				discarded = append(discarded, deletion{
					key: c.key, index: c.index,
					typ: c.input.Type, mimeType: c.input.MimeType,
				})
			}
			candidates = append(candidates[:i], candidates[i+1:]...)
			recheckFirst()
			i = 0
			continue
		}
		candidates[i].uploaded = true
		i++
	}
	if len(discarded) > 0 {
		cleanupCtx, cancel := context.WithTimeout(cleanupParent, 3*time.Second)
		defer cancel()
		for _, d := range discarded {
			if cleanupCtx.Err() != nil {
				uc.logOutputSkipped(input, channelType, d.index, d.typ, d.mimeType, "cleanup_failed")
				continue
			}
			done := make(chan error, 1)
			go func(key string) { done <- uc.mediaStore.Delete(cleanupCtx, key) }(d.key)
			select {
			case err := <-done:
				if err != nil {
					uc.logOutputSkipped(input, channelType, d.index, d.typ, d.mimeType, "cleanup_failed")
				}
			case <-cleanupCtx.Done():
				// Delete may ignore ctx (LocalClient); do not block finalize.
				uc.logOutputSkipped(input, channelType, d.index, d.typ, d.mimeType, "cleanup_failed")
			}
		}
	}
	out := make([]*AttachmentInput, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.input)
	}
	return out, notes
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope'`
Expected: PASS.

---

### Task 76: Implementar dispatch das completions custom com slot

**Depends on:** [74, 75]

**Files:**
- Create: `internal/adapters/ai/openai/complete_dispatch.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'` — Expected: PASS (compilação/baseline; slot/retry/saída ficam verdes na Task 77).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 74/75, Task 73 (`acquireCustomCompletionSlot`), `entity.CustomAPIStyleResponses`.
- Produces: `(*Provider).completeCustomMultimodal(ctx, req, model, maxTokens, temperature, startTime) (*service.CompletionResponse, error)` — adquire slot com espera cancelável (erro vira `OpenAI completion failed: %w`), `defer release()`, despacha Responses ou Chat.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/openai/complete_dispatch.go`:

```go
package openai

import (
	"context"
	"fmt"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
)

// completeCustomMultimodal is the single custom completion entry point for
// both styles. It holds the per-process completion slot and honors ctx.
func (p *Provider) completeCustomMultimodal(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, startTime time.Time) (*service.CompletionResponse, error) {
	release, err := acquireCustomCompletionSlot(ctx)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	defer release()
	if p.customAPIStyle == entity.CustomAPIStyleResponses {
		return p.completeCustomResponses(ctx, req, model, maxTokens, startTime)
	}
	return p.completeCustomChat(ctx, req, model, maxTokens, temperature, startTime)
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/... -run 'TestClient_|TestProvider_'`
Expected: PASS.

---



---

## Phase 18: Nível 18 do grafo

> **Execution:** non-blocking — level 18 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 32: Ligar processamento de saída, escalonamento e auditoria no `Execute`

**Depends on:** [31, 28, 29]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — chamar `processOutputAttachments` somente quando `!output.ShouldEscalate`; compor `output.Response` com notas; registrar `promptData["output_attachments"]` em `saveAIResponse`.

**Verify:** `go test ./internal/application/usecase/... -run TestGenerateAIResponse` — Expected: PASS (testes de entrada/cancelamento/saída/segurança/budget/lifecycle/signed URL + suíte existente; os testes de API/helpers/tags são cobertos nas Tasks 17/19 e no gate final).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 31 (`processOutputAttachments`), Tasks 28/29 (testes de ciclo de vida/URL), Task 25 (`callCtx`).
- Produces: `Execute` compõe anexos/notas somente fora de escalonamento; `saveAIResponse` guarda metadados/URL durável sem `Data`. Para custom, limpeza termina antes do prazo de finalização; auditoria é priorizada em contexto ainda ativo, sem consumir a margem do envio. Em falha da auditoria, registra `ai_response_audit_failed` sanitizado e entrega a saída válida se o chamador ainda estiver ativo.

- [ ] **Step 1: Wire output processing and audit references**

Em `internal/application/usecase/generate_ai_response.go`, adicionar os imports `github.com/msgfy/linktor/pkg/logger` e `go.uber.org/zap` se ainda ausentes. Após o bloco de `ConfidenceThreshold`, substituir os blocos de contexto/auditoria/publicação (antes de `return output, nil`) por:

```go
	// Escalated results are discarded by the NATS callback; do not store output
	// media for them. Non-escalated results are stored and referenced by the
	// outbound message (NATS) or returned with signed URLs (HTTP) and by audit.
	custom := bot.Provider == entity.AIProviderCustom
	if !output.ShouldEscalate {
		cleanupParent := callCtx
		if custom {
			var cancelCleanup context.CancelFunc
			cleanupParent, cancelCleanup = context.WithDeadline(callCtx, callDeadline.Add(-2*reserve/5))
			defer cancelCleanup()
		}
		outputAttachments, outputNotes := uc.processOutputAttachments(
			ctx, cleanupParent, input, channel, completion.Content, completion.Attachments, completion.AttachmentIssues,
		)
		output.Attachments = outputAttachments
		output.Response = appendResponseNotes(completion.Content, outputNotes)
	}
	if custom {
		var cancelFinalize context.CancelFunc
		ctx, cancelFinalize = context.WithDeadline(callCtx, callDeadline.Add(-reserve/5))
		defer cancelFinalize()
	}
	saveAudit := func() {
		if err := uc.saveAIResponse(ctx, input, output, bot, messages); err != nil && custom {
			logger.Warn("ai_response_audit_failed",
				zap.String("message_id", input.MessageID),
				zap.String("conversation_id", input.ConversationID),
				zap.String("channel_type", string(channel.Type)),
				zap.String("reason", "audit_write_failed"))
		}
	}
	if custom {
		saveAudit()
	}
	_ = uc.contextService.AddAssistantMessage(ctx, input.ConversationID, output.Response, "")
	if !custom {
		saveAudit()
	}
	uc.publishResponseEvent(ctx, input, output, bot)
```

Em `saveAIResponse`, após `promptData["max_tokens"] = bot.Config.MaxTokens`, inserir:

```go
	if len(output.Attachments) > 0 {
		refs := make([]map[string]interface{}, 0, len(output.Attachments))
		for _, att := range output.Attachments {
			refs = append(refs, map[string]interface{}{
				"type": att.Type, "url": att.URL, "filename": att.Filename,
				"mime_type": att.MimeType, "size_bytes": att.SizeBytes,
			})
		}
		promptData["output_attachments"] = refs
	}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run TestGenerateAIResponse`
Expected: PASS (mesmo filtro da Verify; não inclui o teste vermelho de tags da Task 18, coberto na Task 19 e no gate final).

---

### Task 77: Rotear `Provider.Complete` custom para o caminho multimodal

**Depends on:** [76, 58, 59, 60, 61, 62, 63, 55, 56, 57, 44]

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go` — no `Complete`, para `p.client.customEndpoint`, delegar a `p.completeCustomMultimodal(...)`; remover o bloco exclusivo de Responses da #16 (agora inalcançável) e o import `custombody` se ficar sem uso; caminho nativo intacto.

**Verify:** `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...` — Expected: PASS (todos os testes novos de entrada/retry/saída/budget/slot e as regressões texto-only/OpenRouter; cobre os achados 2, 3 e 7 no adapter).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 76 (`completeCustomMultimodal`), Tasks 58-63 (testes), Task 77 depende dos mapeadores/completions das Tasks 66-76.
- Produces: toda completion custom (Chat e Responses, com ou sem anexos) passa pelo caminho privado; `CustomEndpoint == false` conserva `ChatMessage`/payload nativo; OpenRouter inalterado.

- [ ] **Step 1: Replace the custom branch**

Em `internal/adapters/ai/openai/provider.go`, em `Complete`, substituir o bloco da #16:

```go
	// Custom Responses API: same completion contract, different endpoint/body.
	// The Responses API rejects max_output_tokens below 16 (the same limit the
	// [Validar] probe uses); clamp only here so Chat Completions keeps the
	// configured max_tokens untouched.
	if p.client.customEndpoint && p.customAPIStyle == entity.CustomAPIStyleResponses {
		maxOutputTokens := maxTokens
		if maxOutputTokens < custombody.ResponsesMinOutputTokens {
			maxOutputTokens = custombody.ResponsesMinOutputTokens
		}
		resp, err := p.client.CreateResponse(ctx, &ResponsesRequest{
			Model:           model,
			Input:           messages,
			MaxOutputTokens: maxOutputTokens,
		})
		if err != nil {
			return nil, fmt.Errorf("OpenAI completion failed: %w", err)
		}
		tokensUsed := resp.Usage.TotalTokens
		if tokensUsed == 0 {
			tokensUsed = resp.Usage.InputTokens + resp.Usage.OutputTokens
		}
		finishReason := "stop"
		if resp.Status == "incomplete" {
			finishReason = "length"
		}
		return &service.CompletionResponse{
			Content:      resp.Text(),
			Model:        resp.Model,
			TokensUsed:   tokensUsed,
			PromptTokens: resp.Usage.InputTokens,
			CompTokens:   resp.Usage.OutputTokens,
			FinishReason: finishReason,
			LatencyMs:    time.Since(startTime).Milliseconds(),
		}, nil
	}
```

por:

```go
	// Custom multimodal path: every custom completion (Chat and Responses),
	// including text-only input (the response can carry media). Without
	// attachments the request marshals byte-identically to the previous path.
	if p.client.customEndpoint {
		return p.completeCustomMultimodal(ctx, req, model, maxTokens, temperature, startTime)
	}
```

Remover o import `"github.com/msgfy/linktor/internal/adapters/ai/custombody"` de `provider.go` (sem uso após a remoção do bloco).

- [ ] **Step 2: Run the adapter and OpenRouter tests**

Run: `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...`
Expected: PASS.

---



---

## Phase 19: Nível 19 do grafo

> **Execution:** non-blocking — level 19 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 33: Implementar projeção HTTP com URLs assinadas

**Depends on:** [32, 16]

**Files:**
- Create: `internal/application/usecase/http_output.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_OutputLifecycle'` — Expected: PASS (baseline de ciclo de vida; T34 verifica a cópia assinada).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 32 (resultado com `Attachments`), Task 16 (`mediaSigner` nil-safe).
- Produces: `(*GenerateAIResponseUseCase).HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput` — retorna cópia rasa com `Attachments` copiados e `URL = mediaSigner.SignURL(copy.URL)` (nil-safe); nil/vazio retorna o próprio resultado.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/http_output.go`:

```go
package usecase

// HTTPOutput returns a copy of the generation result with signed media URLs
// for the HTTP caller, leaving the stored/outbound result with durable URLs.
func (uc *GenerateAIResponseUseCase) HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput {
	if result == nil || len(result.Attachments) == 0 {
		return result
	}
	out := *result
	out.Attachments = make([]*AttachmentInput, 0, len(result.Attachments))
	for _, attachment := range result.Attachments {
		copied := *attachment
		copied.URL = uc.mediaSigner.SignURL(copied.URL)
		out.Attachments = append(out.Attachments, &copied)
	}
	return &out
}
```

- [ ] **Step 2: Compile and run the lifecycle check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run 'TestGenerateAIResponse_OutputLifecycle'`
Expected: PASS.

---

### Task 78: Teste do callback NATS e prazo total no `cmd/server`

**Depends on:** [32]

**Files:**
- Create: `cmd/server/bot_response_wiring_test.go`

**Verify:** `go test ./cmd/server/... -run 'TestBotResponse'` — Expected: FAIL [build failed] — `undefined: botResponseSendInput` / `undefined: botResponseCallbackWithTimeout` / `undefined: botResponseTimeout`. Red baseline desta task (compile-red em `cmd/server`; Task 79 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 32 (`GenerateAIResponseOutput.Attachments`), Task 17-like usecase constructor/fakes, `nats.BotResponseRequest`.
- Produces: testes de `botResponseSendInput` (texto+anexos → `ContentTypeText` e anexos; só anexos → tipo do primeiro anexo; escalado/vazio/nil → não envia), `botResponseTimeout < 60s` (AckWait) e `botResponseCallbackWithTimeout` com provider bloqueante retornando dentro do prazo curto.

- [ ] **Step 1: Write the failing test**

Criar `cmd/server/bot_response_wiring_test.go`:

```go
package main

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotResponseSendInput(t *testing.T) {
	req := &nats.BotResponseRequest{TenantID: "tenant-1", ConversationID: "conv-1", BotID: "bot-1"}
	atts := []*usecase.AttachmentInput{{Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/ai/x.png?sig=s", Filename: "x.png", MimeType: "image/png", SizeBytes: 10}}
	t.Run("text_and_attachments", func(t *testing.T) {
		in, ok := botResponseSendInput(req, &usecase.GenerateAIResponseOutput{Response: "veja", Model: "m", Confidence: 0.9, Attachments: atts})
		require.True(t, ok)
		assert.Equal(t, entity.ContentTypeText, in.ContentType)
		assert.Equal(t, "veja", in.Content)
		require.Len(t, in.Attachments, 1)
		assert.Equal(t, "bot-1", in.SenderID)
		assert.Equal(t, entity.SenderTypeBot, in.SenderType)
		assert.Equal(t, "m", in.Metadata["ai_model"])
		assert.Equal(t, "0.90", in.Metadata["ai_confidence"])
	})
	t.Run("attachments_only", func(t *testing.T) {
		in, ok := botResponseSendInput(req, &usecase.GenerateAIResponseOutput{Response: "", Model: "m", Attachments: atts})
		require.True(t, ok)
		assert.Equal(t, entity.ContentTypeImage, in.ContentType)
		assert.Empty(t, in.Content)
		require.Len(t, in.Attachments, 1)
	})
	t.Run("not_sent", func(t *testing.T) {
		for _, result := range []*usecase.GenerateAIResponseOutput{
			nil,
			{Response: "x", ShouldEscalate: true, Attachments: atts},
			{Response: ""},
		} {
			in, ok := botResponseSendInput(req, result)
			assert.False(t, ok)
			assert.Nil(t, in)
		}
	})
}

type brwMessageRepo struct{ repository.MessageRepository }

func (brwMessageRepo) FindByID(context.Context, string) (*entity.Message, error) { return nil, nil }

type brwChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r brwChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type brwConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r brwConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type brwContextRepo struct{ repository.ConversationContextRepository }

func (brwContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}
func (brwContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type brwResponseRepo struct{ repository.AIResponseRepository }

func (brwResponseRepo) Create(context.Context, *entity.AIResponse) error { return nil }

type brwBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r brwBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type brwBlockingProvider struct{ service.AIProvider }

func (brwBlockingProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (brwBlockingProvider) IsAvailable() bool           { return true }
func (brwBlockingProvider) Complete(ctx context.Context, _ *service.CompletionRequest) (*service.CompletionResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestBotResponseCallback_TotalDeadline(t *testing.T) {
	assert.Less(t, botResponseTimeout, 60*time.Second, "must stay below JetStream AckWait")
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return brwBlockingProvider{} })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom, Model: "m", Channels: []string{"ch-1"}, Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"}}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), brwBotRepo{bot: bot}, brwResponseRepo{},
		service.NewConversationContextService(brwContextRepo{}, nil), nil, testutil.NewMockProducer(),
		brwChannelRepo{ch: ch}, brwConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(brwMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	callback := botResponseCallbackWithTimeout(uc, nil, 80*time.Millisecond)
	start := time.Now()
	err := callback(context.Background(), &nats.BotResponseRequest{TenantID: "tenant-1", ConversationID: "conv-1", ChannelID: "ch-1", BotID: "bot-1", MessageID: "msg-1", Content: "x"})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), time.Second)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./cmd/server/... -run 'TestBotResponse' -v`
Expected: FAIL [build failed] — `undefined: botResponseSendInput`.

---



---

## Phase 20: Nível 20 do grafo

> **Execution:** non-blocking — level 20 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 34: Teste do contrato HTTP de `POST /ai/generate` com anexos

**Depends on:** [32, 33, 19]

**Files:**
- Create: `internal/api/handlers/ai_generate_attachments_test.go`

**Verify:** `go test ./internal/api/handlers/... -run TestAIHandler_GenerateResponse_ExposesAttachments` — Expected: FAIL em runtime contra o handler atual (`RespondSuccess(c, response)` devolve URL durável sem `sig=`/`exp=`). Red baseline desta task; a Task 35 liga `HTTPOutput` e fecha o vermelho (achado 8).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 32 (use case produz anexos), Task 33 (`HTTPOutput`), Task 19 (tags JSON), `handlers.NewAIHandler`/`GenerateResponse`, `storage.NewMediaSigner`.
- Produces: teste do envelope HTTP `data.attachments[]` com `type`, `url` assinada (`sig`/`exp`), `filename` fallback `image-1*`, `mime_type`, `size_bytes`, sem `data`; request com `content` vazio continua 400.

- [ ] **Step 1: Write the test**

Criar `internal/api/handlers/ai_generate_attachments_test.go`:

```go
package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type hgaResponseRepo struct{ repository.AIResponseRepository }

func (hgaResponseRepo) Create(context.Context, *entity.AIResponse) error { return nil }

type hgaBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r hgaBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type hgaMessageRepo struct{ repository.MessageRepository }

func (hgaMessageRepo) FindByID(context.Context, string) (*entity.Message, error) { return nil, nil }

type hgaChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r hgaChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type hgaConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r hgaConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type hgaContextRepo struct{ repository.ConversationContextRepository }

func (hgaContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}
func (hgaContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type hgaStore struct {
	data []byte
	key  string
}

func (s *hgaStore) Upload(_ context.Context, key string, data []byte, _ string) (string, error) {
	s.key = key
	s.data = append([]byte(nil), data...)
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *hgaStore) Delete(context.Context, string) error { return nil }
func (s *hgaStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *hgaStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

type hgaProvider struct{ service.AIProvider }

func (hgaProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (hgaProvider) IsAvailable() bool           { return true }
func (hgaProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{
		Content: "veja", Model: "m",
		Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\npngdata"), SizeBytes: 14}},
	}, nil
}

func TestAIHandler_GenerateResponse_ExposesAttachments(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return hgaProvider{} })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	store := &hgaStore{}
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), hgaBotRepo{bot: bot}, hgaResponseRepo{},
		service.NewConversationContextService(hgaContextRepo{}, nil), nil, testutil.NewMockProducer(),
		hgaChannelRepo{ch: ch}, hgaConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(hgaMessageRepo{}, store, signer, egress.Policy{AllowLocal: true}, "https://api.test"))
	const durable = "https://api.test/api/v1/media/attachments/tenant-1/ai/test.png"
	original := &usecase.GenerateAIResponseOutput{Attachments: []*usecase.AttachmentInput{{URL: durable}}}
	projection := uc.HTTPOutput(original)
	require.Len(t, projection.Attachments, 1)
	assert.Contains(t, projection.Attachments[0].URL, "sig=")
	assert.Equal(t, durable, original.Attachments[0].URL, "HTTP projection must not mutate the durable result")
	h := handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})

	body := `{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("tenant_id", "tenant-1")
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/ai/generate", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	h.GenerateResponse(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var envelope struct {
		Data struct {
			Response    string `json:"response"`
			Attachments []struct {
				Type      string `json:"type"`
				URL       string `json:"url"`
				Filename  string `json:"filename"`
				MimeType  string `json:"mime_type"`
				SizeBytes int64  `json:"size_bytes"`
				Data      string `json:"data"`
			} `json:"attachments"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope), rec.Body.String())
	assert.Equal(t, "veja", envelope.Data.Response)
	require.Len(t, envelope.Data.Attachments, 1)
	att := envelope.Data.Attachments[0]
	assert.Equal(t, "image", att.Type)
	assert.Contains(t, att.URL, "sig=")
	assert.Contains(t, att.URL, "exp=")
	assert.Equal(t, "image/png", att.MimeType)
	assert.Equal(t, int64(15), att.SizeBytes)
	assert.True(t, strings.Contains(att.URL, "/api/v1/media/attachments/tenant-1/ai/"))
	assert.True(t, strings.HasPrefix(att.Filename, "image-1"))
	assert.Empty(t, att.Data)

	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Set("tenant_id", "tenant-1")
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/ai/generate", strings.NewReader(
		`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":""}`))
	c.Request.Header.Set("Content-Type", "application/json")
	h.GenerateResponse(c)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/api/handlers/... -run TestAIHandler_GenerateResponse_ExposesAttachments -v`
Expected: FAIL em runtime — `URL` durável não contém `sig=`/`exp=` (handler ainda não chama `HTTPOutput`).

---

### Task 79: Implementar o callback do consumidor com prazo total

**Depends on:** [78]

**Files:**
- Modify: `cmd/server/main.go` — adicionar `botResponseTimeout = 50 * time.Second`, `botResponseSendInput`, `botResponseCallbackWithTimeout`, `botResponseCallback`; substituir a closure inline de `SubscribeBotResponse` por `botResponseCallback(generateAIResponseUC, sendMessageUC)`.

**Verify:** `go test ./cmd/server/...` — Expected: PASS (testes de wiring + suíte existente de `cmd/server`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 78 (testes), `usecase.GenerateAIResponseUseCase`, `usecase.SendMessageUseCase`, `nats.BotResponseHandler`.
- Produces: `botResponseSendInput(req, result) (*usecase.SendMessageInput, bool)`; callback compartilhado que aplica timeout total de 50 s (< `AckWait` 60 s) cobrindo geração/downloads/uploads/limpeza/send, envia texto+anexos ou só anexos, e ignora escalado/vazio/nil.

- [ ] **Step 1: Add helpers and replace the inline callback**

Em `cmd/server/main.go`, antes de `buildCustomAIProvider`, adicionar:

```go
// botResponseTimeout bounds the whole callback (generation, downloads, uploads,
// cleanup and outbound send); it must stay below the JetStream AckWait (60 s).
const botResponseTimeout = 50 * time.Second

// botResponseSendInput maps a generated AI response (text and/or attachments)
// to the outbound message sent to the contact. Attachment-only responses use
// the first attachment type as ContentType; escalation/empty responses are not
// sent.
func botResponseSendInput(req *nats.BotResponseRequest, result *usecase.GenerateAIResponseOutput) (*usecase.SendMessageInput, bool) {
	if result == nil || result.ShouldEscalate || (result.Response == "" && len(result.Attachments) == 0) {
		return nil, false
	}
	contentType := entity.ContentTypeText
	if result.Response == "" && len(result.Attachments) > 0 {
		contentType = entity.ContentType(result.Attachments[0].Type)
	}
	return &usecase.SendMessageInput{
		TenantID:       req.TenantID,
		ConversationID: req.ConversationID,
		SenderID:       req.BotID,
		SenderType:     entity.SenderTypeBot,
		ContentType:    contentType,
		Content:        result.Response,
		Metadata: map[string]string{
			"ai_model":      result.Model,
			"ai_confidence": fmt.Sprintf("%.2f", result.Confidence),
		},
		Attachments: result.Attachments,
	}, true
}

// botResponseCallbackWithTimeout is the callback shared with production and
// tests; the timeout covers the total JetStream delivery budget.
func botResponseCallbackWithTimeout(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase, timeout time.Duration) nats.BotResponseHandler {
	return func(ctx context.Context, req *nats.BotResponseRequest) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		result, err := generate.Execute(ctx, &usecase.GenerateAIResponseInput{
			MessageID:      req.MessageID,
			ConversationID: req.ConversationID,
			TenantID:       req.TenantID,
			ChannelID:      req.ChannelID,
			Content:        req.Content,
		})
		if err != nil {
			return err
		}
		if input, ok := botResponseSendInput(req, result); ok {
			_, err = send.Execute(ctx, input)
		}
		return err
	}
}

func botResponseCallback(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase) nats.BotResponseHandler {
	return botResponseCallbackWithTimeout(generate, send, botResponseTimeout)
}
```

No bloco de `SubscribeBotResponse`, substituir a closure inline por:

```go
			if err := aiConsumer.SubscribeBotResponse(ctx, botResponseCallback(generateAIResponseUC, sendMessageUC)); err != nil {
				logger.Warn("Failed to subscribe to bot response: " + err.Error())
			}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./cmd/server/...`
Expected: PASS.

---



---

## Phase 21: Nível 21 do grafo

> **Execution:** non-blocking — level 21 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 35: Projetar `HTTPOutput` no handler `POST /ai/generate`

**Depends on:** [34]

**Files:**
- Modify: `internal/api/handlers/ai.go` — em `(*AIHandler).GenerateResponse`, devolver `h.generateResponseUC.HTTPOutput(response)` no `RespondSuccess`.

**Verify:** `go test ./internal/api/handlers/...` — Expected: PASS (teste de anexos HTTP + suíte existente do pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 34 (teste), Task 33 (`HTTPOutput`).
- Produces: `POST /ai/generate` serializa cópias assinadas dos anexos sem alterar o resultado usado para entrega/auditoria; request inalterado.

- [ ] **Step 1: Use the signed projection**

Em `internal/api/handlers/ai.go`, na função `GenerateResponse`, substituir o final:

```go
	response, err := h.generateResponseUC.Execute(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, h.generateResponseUC.HTTPOutput(response))
}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/api/handlers/...`
Expected: PASS.

---

### Task 80: Wiring de dependências multimodais em `cmd/server/main.go`

**Depends on:** [79, 37, 32]

**Files:**
- Modify: `cmd/server/main.go` — mover `mediaStore := buildMediaStore()` para antes de `generateAIResponseUC`; chamar `generateAIResponseUC.SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL())` com `logger.Fatal` em erro; chamar `botService.SetMediaSigner(mediaSigner, mediaPublicBaseURL())` após criar `botService`.

**Verify:** `go build ./...` e `go test ./cmd/server/...` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 79 (mesmo arquivo), Task 37 (`SetMediaSigner`), Task 32 (use case com `SetMultimodalDeps`), variáveis existentes `messageRepo`, `mediaSigner`, `aiEgressPolicy`, `mediaPublicBaseURL()`, `sendMessageUC`/`botService`.
- Produces: servidor falha no boot se `SetMultimodalDeps` falhar; use case e caminho legado recebem storage/signer/egresso/base; uma única inicialização de `mediaStore` usada pelo webchat/webhook e pelo use case.

- [ ] **Step 1: Move mediaStore and inject dependencies**

Em `cmd/server/main.go`:
- mover `mediaStore := buildMediaStore()` da posição atual (perto de `webchatHandler`) para imediatamente antes de `generateAIResponseUC := usecase.NewGenerateAIResponseUseCase(` e remover a declaração antiga;
- após a criação de `generateAIResponseUC`, adicionar:

```go
	if err := generateAIResponseUC.SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL()); err != nil {
		logger.Fatal("AI multimodal wiring failed: " + err.Error())
	}
```

- após `botService := service.NewBotService(...)`, adicionar:

```go
	botService.SetMediaSigner(mediaSigner, mediaPublicBaseURL())
```

- [ ] **Step 2: Run build and package tests**

Run: `go build ./...` e `go test ./cmd/server/...`
Expected: PASS.

---



---

## Phase 22: Nível 22 do grafo

> **Execution:** non-blocking — level 22 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent each, dispatched as they become available.

### Task 81: Integração até `PublishOutbound` e rajada na mesma conversa com bot não-custom

**Depends on:** [77, 79, 80, 84]

**Files:**
- Create: `cmd/server/bot_response_multimodal_integration_test.go`

**Verify:** `go test ./cmd/server/... -run 'TestGenerateAIResponse_Integration'` — Expected: PASS (inclui o cenário com JetStream descartável quando `AI_MULTIMODAL_TEST_NATS_URL` estiver definido).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 77 (provider real), 79 (`botResponseCallback` real), 80 (wiring/build), `buildCustomAIProvider`, `SendMessageUseCase`, `testutil.NewMockProducer`, `nats.AIConsumer`/`Producer`.
- Produces: prova dos dois estilos (entrada multimodal assinada → endpoint `httptest` → extração → storage → capability → callback real → `SendMessageUseCase` → `PublishOutbound` com URL durável, objeto existente referenciado pela mensagem outbound e por `promptData["output_attachments"]`); cenário de escalonamento prova que nenhum objeto é gravado, nenhuma mensagem/outbound é publicada e a auditoria não tem `output_attachments`.

- [ ] **Step 1: Write the integration test**

Criar `cmd/server/bot_response_multimodal_integration_test.go`:

```go
package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const intgPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

type intgMessageRepo struct {
	repository.MessageRepository
	mu          sync.Mutex
	msg         *entity.Message
	attachments []*entity.MessageAttachment
	created     []*entity.Message
}

func (r *intgMessageRepo) FindByID(context.Context, string) (*entity.Message, error) { return r.msg, nil }
func (r *intgMessageRepo) Create(_ context.Context, m *entity.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, m)
	return nil
}
func (r *intgMessageRepo) CreateAttachment(_ context.Context, a *entity.MessageAttachment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attachments = append(r.attachments, a)
	return nil
}
func (r *intgMessageRepo) UpdateStatus(context.Context, string, entity.MessageStatus, string) error {
	return nil
}

type intgChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r intgChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type intgConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r intgConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}
func (r intgConversationRepo) Update(context.Context, *entity.Conversation) error { return nil }

type intgContactRepo struct {
	repository.ContactRepository
	contact *entity.Contact
}

func (r intgContactRepo) FindByID(context.Context, string) (*entity.Contact, error) {
	return r.contact, nil
}
func (r intgContactRepo) FindIdentitiesByContact(context.Context, string) ([]*entity.ContactIdentity, error) {
	return []*entity.ContactIdentity{{ChannelType: string(entity.ChannelTypeWebChat), Identifier: "visitor-1"}}, nil
}

type intgBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r intgBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type intgContextRepo struct{ repository.ConversationContextRepository }

func (intgContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}
func (intgContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type intgResponseRepo struct {
	repository.AIResponseRepository
	mu   sync.Mutex
	last *entity.AIResponse
}

func (r *intgResponseRepo) Create(_ context.Context, a *entity.AIResponse) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = a
	return nil
}

type intgStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (s *intgStore) Upload(_ context.Context, key string, data []byte, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = append([]byte(nil), data...)
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *intgStore) Delete(context.Context, string) error { return nil }
func (s *intgStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *intgStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

func requireResponseACKs(t *testing.T, ctx context.Context, client *nats.Client) {
	t.Helper()
	consumer, err := client.JetStream().Consumer(ctx, nats.StreamAI, nats.ConsumerAIResponder)
	require.NoError(t, err)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		info, err := consumer.Info(ctx)
		require.NoError(t, err)
		if info.NumAckPending == 0 && info.NumPending == 0 && info.AckFloor.Consumer == info.Delivered.Consumer {
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestGenerateAIResponse_Integration(t *testing.T) {
	for _, style := range []string{entity.CustomAPIStyleChatCompletions, entity.CustomAPIStyleResponses} {
		t.Run(style, func(t *testing.T) {
			var mu sync.Mutex
			var inputBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				inputBody = string(b)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/responses" {
					_, _ = w.Write([]byte(`{"model":"m","status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"` + intgPNGBase64 + `"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
					return
				}
				_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + intgPNGBase64 + `"}}]},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
			}))
			defer srv.Close()

			service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider { return buildCustomAIProvider(bot, true) })
			t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

			ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
			conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", ContactID: "contact-1"}
			contact := &entity.Contact{ID: "contact-1", TenantID: "tenant-1"}
			bot := &entity.Bot{
				ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
				Model: "m", Channels: []string{"ch-1"},
				Config: entity.BotConfig{CustomBaseURL: srv.URL + "/v1", CustomAPIKey: "sk-intg", CustomAPIStyle: style},
			}
			msgRepo := &intgMessageRepo{msg: &entity.Message{
				ID: "msg-1", ConversationID: "conv-1",
				Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png"}},
			}}
			store := &intgStore{objects: map[string][]byte{}}
			signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
			producer := testutil.NewMockProducer()
			respRepo := &intgResponseRepo{}
			genUC := usecase.NewGenerateAIResponseUseCase(
				service.NewAIProviderFactory(), intgBotRepo{bot: bot}, respRepo,
				service.NewConversationContextService(intgContextRepo{}, nil), nil, producer,
				intgChannelRepo{ch: ch}, intgConversationRepo{conv: conv},
			)
			require.NoError(t, genUC.SetMultimodalDeps(msgRepo, store, signer, egress.Policy{AllowLocal: true}, "https://api.test"))
			sendUC := usecase.NewSendMessageUseCase(msgRepo, intgConversationRepo{conv: conv}, intgChannelRepo{ch: ch}, intgContactRepo{contact: contact}, producer)
			callback := botResponseCallback(genUC, sendUC)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			req := &nats.BotResponseRequest{MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: ""}
			if endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL"); endpoint != "" {
				client, err := nats.NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
				require.NoError(t, err)
				defer client.Close()
				consumer := nats.NewAIConsumer(client)
				require.NoError(t, consumer.EnsureStream(ctx))
				done := make(chan error, 1)
				require.NoError(t, consumer.SubscribeBotResponse(ctx, func(ctx context.Context, req *nats.BotResponseRequest) error {
					err := callback(ctx, req)
					select {
					case done <- err:
					default:
					}
					return err
				}))
				require.NoError(t, nats.NewProducer(client).PublishBotResponse(ctx, req))
				select {
				case err := <-done:
					require.NoError(t, err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				requireResponseACKs(t, ctx, client)
			} else {
				require.NoError(t, callback(ctx, req))
			}

			mu.Lock()
			body := inputBody
			mu.Unlock()
			if style == entity.CustomAPIStyleResponses {
				assert.Contains(t, body, `"type":"input_image"`)
			} else {
				assert.Contains(t, body, `"type":"image_url"`)
			}
			assert.Contains(t, body, "sig=")
			require.Len(t, producer.OutboundMessages, 1)
			ob := producer.OutboundMessages[0]
			require.Len(t, ob.Attachments, 1)
			require.Len(t, msgRepo.created, 1)
			assert.Empty(t, msgRepo.created[0].Content)
			assert.Equal(t, entity.ContentTypeImage, msgRepo.created[0].ContentType)
			assert.Equal(t, "image", ob.Attachments[0].Type)
			assert.NotContains(t, ob.Attachments[0].URL, "sig=")
			require.Len(t, msgRepo.attachments, 1)
			assert.Equal(t, ob.Attachments[0].URL, msgRepo.attachments[0].URL)
			require.Len(t, store.objects, 1)
			for key := range store.objects {
				assert.Contains(t, ob.Attachments[0].URL, key)
			}
			respRepo.mu.Lock()
			audit := respRepo.last
			respRepo.mu.Unlock()
			require.NotNil(t, audit)
			raw, err := json.Marshal(audit.Prompt["output_attachments"])
			require.NoError(t, err)
			assert.Contains(t, string(raw), ob.Attachments[0].URL)
		})
	}
}

func TestGenerateAIResponse_IntegrationEscalationDiscardsOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"` + intgPNGBase64 + `"}],"usage":{"total_tokens":2}}`))
	}))
	defer srv.Close()
	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider { return buildCustomAIProvider(bot, true) })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", ContactID: "contact-1"}
	contact := &entity.Contact{ID: "contact-1", TenantID: "tenant-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: srv.URL + "/v1", CustomAPIKey: "sk-intg", CustomAPIStyle: entity.CustomAPIStyleResponses, ConfidenceThreshold: 0.99},
	}
	msgRepo := &intgMessageRepo{msg: &entity.Message{ID: "msg-1", ConversationID: "conv-1"}}
	store := &intgStore{objects: map[string][]byte{}}
	producer := testutil.NewMockProducer()
	respRepo := &intgResponseRepo{}
	genUC := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), intgBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(intgContextRepo{}, nil), nil, producer,
		intgChannelRepo{ch: ch}, intgConversationRepo{conv: conv},
	)
	require.NoError(t, genUC.SetMultimodalDeps(msgRepo, store, storage.NewMediaSigner("secret", "https://api.test", time.Hour), egress.Policy{AllowLocal: true}, "https://api.test"))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, intgConversationRepo{conv: conv}, intgChannelRepo{ch: ch}, intgContactRepo{contact: contact}, producer)
	callback := botResponseCallback(genUC, sendUC)
	err := callback(context.Background(), &nats.BotResponseRequest{MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: ""})
	require.NoError(t, err)
	assert.Empty(t, store.objects)
	assert.Empty(t, producer.OutboundMessages)
	assert.Empty(t, msgRepo.created)
	respRepo.mu.Lock()
	audit := respRepo.last
	respRepo.mu.Unlock()
	require.NotNil(t, audit)
	assert.NotContains(t, audit.Prompt, "output_attachments")
}

type intgBurstProvider struct {
	service.AIProvider
	name entity.AIProviderType
}

func (p intgBurstProvider) Name() entity.AIProviderType { return p.name }
func (p intgBurstProvider) IsAvailable() bool { return true }
func (p intgBurstProvider) Complete(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{Content: req.Messages[len(req.Messages)-1].Content, Model: "m"}, nil
}

type intgBurstContextRepo struct {
	repository.ConversationContextRepository
	mu sync.Mutex
	windows map[string][]entity.ContextMessage
	updating chan string
	release <-chan struct{}
}

func (r *intgBurstContextRepo) FindByConversation(ctx context.Context, id string) (*entity.ConversationContext, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &entity.ConversationContext{
		ID: id, ConversationID: id,
		ContextWindow: append([]entity.ContextMessage(nil), r.windows[id]...),
	}, ctx.Err()
}

func (r *intgBurstContextRepo) Update(ctx context.Context, c *entity.ConversationContext) error {
	last := c.ContextWindow[len(c.ContextWindow)-1].Content
	r.updating <- last
	if last == "native-1" {
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Same whole-window replacement as the DB, not an append in the fake.
	r.windows[c.ConversationID] = append([]entity.ContextMessage(nil), c.ContextWindow...)
	return nil
}

func TestGenerateAIResponse_IntegrationSameConversationBurst(t *testing.T) {
	endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL")
	if endpoint == "" {
		t.Skip("requires disposable JetStream")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	client, err := nats.NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)
	defer client.Close()
	consumer := nats.NewAIConsumer(client)
	require.NoError(t, consumer.EnsureStream(ctx))
	release := make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(release) })
	defer releaseFirst()
	repo := &intgBurstContextRepo{
		windows: make(map[string][]entity.ContextMessage), updating: make(chan string, 3), release: release,
	}
	factory := service.NewAIProviderFactory()
	factory.Register(intgBurstProvider{name: entity.AIProviderOpenAI})
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return intgBurstProvider{name: entity.AIProviderCustom}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	const tenant = "tenant-burst"
	callbacks := map[string]nats.BotResponseHandler{}
	for id, kind := range map[string]entity.AIProviderType{"native": entity.AIProviderOpenAI, "custom": entity.AIProviderCustom} {
		ch := &entity.Channel{ID: id, TenantID: tenant, Type: entity.ChannelTypeWebChat}
		conv := &entity.Conversation{ID: id, TenantID: tenant, ChannelID: id}
		bot := &entity.Bot{
			ID: id, TenantID: tenant, Status: entity.BotStatusActive, Provider: kind, Channels: []string{id},
			Model: "m", Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1", ConfidenceThreshold: 0.99},
		}
		uc := usecase.NewGenerateAIResponseUseCase(factory, intgBotRepo{bot: bot}, &intgResponseRepo{},
			service.NewConversationContextService(repo, nil), nil, testutil.NewMockProducer(),
			intgChannelRepo{ch: ch}, intgConversationRepo{conv: conv})
		require.NoError(t, uc.SetMultimodalDeps(&intgMessageRepo{}, nil, nil, egress.Policy{}, ""))
		// Low confidence keeps this test on the context update path without Send.
		callbacks[id] = botResponseCallback(uc, nil)
	}
	done := make(chan error, 3)
	require.NoError(t, consumer.SubscribeBotResponse(ctx, func(ctx context.Context, req *nats.BotResponseRequest) error {
		callback := callbacks[req.ConversationID]
		if callback == nil {
			return nil
		}
		err := callback(ctx, req)
		done <- err
		return err
	}))
	producer := nats.NewProducer(client)
	publish := func(conv, id string) {
		t.Helper()
		require.NoError(t, producer.PublishBotResponse(ctx, &nats.BotResponseRequest{
			TenantID: tenant, ChannelID: conv, ConversationID: conv, MessageID: id, Content: id,
		}))
	}
	expectUpdate := func(want string) {
		t.Helper()
		select {
		case got := <-repo.updating:
			require.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	publish("native", "native-1")
	expectUpdate("native-1")
	publish("native", "native-2")
	publish("custom", "custom-1")
	expectUpdate("custom-1")
	select {
	case got := <-repo.updating:
		t.Fatalf("same conversation entered Update while its first snapshot was still uncommitted: %s", got)
	case <-time.After(200 * time.Millisecond):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	releaseFirst()
	expectUpdate("native-2")
	for i := 0; i < 3; i++ {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	requireResponseACKs(t, ctx, client)
	window, err := repo.FindByConversation(ctx, "native")
	require.NoError(t, err)
	require.Len(t, window.ContextWindow, 2)
	assert.Equal(t, "native-1", window.ContextWindow[0].Content)
	assert.Equal(t, "native-2", window.ContextWindow[1].Content)
}
```

- [ ] **Step 2: Run the integration test and watch it pass**

Run: `go test ./cmd/server/... -run 'TestGenerateAIResponse_Integration' -v`
Expected: PASS.

Obrigatório também com JetStream descartável (não apontar para cluster compartilhado), em dois terminais:

```powershell
# Primeiro terminal; encerrar após o teste.
nats-server -js -p 14222 -sd (Join-Path $env:TEMP ("ai-nats-" + [guid]::NewGuid()))
```

```powershell
$env:AI_MULTIMODAL_TEST_NATS_URL = 'nats://127.0.0.1:14222'
try {
    go test ./cmd/server/... -run '^TestGenerateAIResponse_Integration($|SameConversationBurst$)' -count=1 -v
    if ($LASTEXITCODE -ne 0) { throw 'Integração JetStream falhou' }
} finally {
    Remove-Item Env:AI_MULTIMODAL_TEST_NATS_URL
}
```

Para ambos os estilos, provar publicação da requisição no JetStream e execução da mesma função inscrita em produção; o producer de outbound é capturado pelo `MockProducer`. `Content` de entrada e saída é vazio, e o anexo segue durável até `PublishOutbound`; o cenário de escalonamento não grava objetos.

---



---

## Phase 23: Nível 23 do grafo

> **Execution:** non-blocking — level 23 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent each, dispatched as they become available.

### Task 82: Gate final — regressão global e lint

**Depends on:** [35, 37, 39, 40, 41, 43, 44, 52, 77, 80, 81, 83, 84]

**Files:**
- Nenhum (gate de verificação).

**Verify:** `go test ./...` e `golangci-lint run` — Expected: PASS, zero erros.

**Commit (controller only):** Sem commit — gate de verificação; reportar as saídas dos comandos.

**Interfaces:**
- Consumes: todas as tasks anteriores.
- Produces: evidência de suíte completa e lint verdes.

- [ ] **Step 1: Run full tests and lint**

```powershell
go test ./...
golangci-lint run
```

Expected: ambos PASS. Se falhar, o controller despacha correção pelo ciclo de desenvolvimento antes de reportar conclusão.

---


## Handoff para revisão

- **Ordenação/TDD:** tasks de teste compiláveis foram escritas antes da implementação que as fazem passar (ex.: Task 34 falha contra o handler atual e a Task 35 liga `HTTPOutput`; Tasks 39-43 removem o legado após migração; Tasks 55-63 são vermelhas contra o adapter atual e a Task 77 as fecha; Task 83 é vermelha contra o `AIConsumer.subscribe` serial no JetStream real e a Task 84 fecha). Tasks compile-red (`Task 2→3`, `Task 45→46`, `Task 47→48`, `Task 51→52`, `Task 53→54`, `Task 36→37`, `Task 78→79`) têm a implementação imediatamente dependente e todas as demais tasks do pacote de teste dependem dela (sem corrida pelo tipo).
- **Um arquivo por task:** todas as tasks escrevem exatamente um arquivo (ou são gates sem arquivo); os únicos arquivos com múltiplas tasks têm cadeia de dependência (`custombody.go` 46→50→52; `generate_ai_response.go` 16→22→25→32; `client.go` 64→65; `email/sender.go` 38→39; `cmd/server/main.go` 79→80; `provider.go` 77).
- **Riscos de rollout:** configurar `MEDIA_PUBLIC_BASE_URL`/`BASE_URL`; referências CDN não re-hospedadas são degradadas. Executar as Tasks 81 e 83 com JetStream descartável e medir memória no limite (Tasks 62/77). Revisar `AckWait` antes de ampliar prazos. A serialização por conversa protege apenas a inscrição local de respostas. A reserva de até 5 s cobre limpeza, finalização e envio. Nenhum contrato da #16 é substituído por stub.
