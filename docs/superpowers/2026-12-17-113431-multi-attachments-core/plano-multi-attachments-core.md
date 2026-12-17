# Núcleo de múltiplos anexos Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Persistir ordem e progresso de entrega dos anexos, publicar o contrato ordenado `content.attachments[]`, centralizar capacidades por canal e entregar todos os anexos pelo funil único de saída conforme as capacidades do canal.

**Architecture:** A ordem (`position`) e o progresso por anexo (`delivery_*`) vão para `message_attachments`. `pkg/plugin` passa a ser a fonte única de limites/grupos por canal (`CapabilitiesFor` + validação compartilhada). O `outbound.Worker` deixa de traduzir diretamente `Attachments[0]`: `planDelivery` calcula unidades ordenadas (`Media`/`MediaGroup`) e o worker executa unidade a unidade com `DeliveryTracker`; cada sender batchável trata `MediaGroup` sem descartar arquivo.

**Tech Stack:** Go (módulo raiz), PostgreSQL + goose (SQL migrations), NATS JetStream, Prometheus client, gRPC/plugin structs, SDK Go (`sdks/go`), MCP TypeScript (`mcp/linktor-mcp-server`), Next.js/React Query/Playwright (`web/admin`).

## Global Constraints

- Escopo e decisões são os da spec `docs/superpowers/2026-12-17-113431-multi-attachments-core/spec-multi-attachments-core.md`; não ampliar escopo.
- Teto operacional Linktor: `64 MiB` por arquivo/delivery de download (`maxMediaBytes`/`FetchMedia`).
- `position` é 0-based, igual ao índice do array recebido; leitura ordena por `position, created_at, id`.
- `delivery_status` usa `pending|sent|failed`; `MarkAttachmentsDelivered`/`MarkAttachmentsFailed` só atualizam linhas `pending` do `message_id` informado (idempotentes).
- Webhook `linktor-channel-v1`: remover `content.media`; `content.attachments[]` ordenado com `url` obrigatório e `type`, `mimeType`, `filename`, `size` opcionais (`omitempty`); sem anexos o campo é omitido.
- Negação de limite é falha visível: sem descarte silencioso e sem transcodificação; envio/upload responde 400 (tipo/MIME) ou 413 (tamanho no upload) com mensagem contendo arquivo/limite/canal; nada é persistido nem publicado.
- `planDelivery` só agrupa trechos **contíguos** compatíveis; nunca reordena anexos.
- Observabilidade (INV-014/INV-021): métrica `linktor_outbound_adaptive_delivery_total{channel_type,mode}` com `mode ∈ {single,combined,grouped,split}`, sem label de tenant.
- Testes de integração de banco usam `//go:build integration` e o padrão existente (`testDBConfig(t)`, `db.RunMigrations`, comando `go test -tags=integration ./internal/infrastructure/database/ -run <Teste>`).
- **PostgreSQL descartável obrigatório**: os testes de integração executam `DROP SCHEMA public CASCADE`. Para cada check/execução, criar um banco único (ex.: `linktor_test_<runid>`) e rodar com `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"` e `-p 1` (checks que compartilham banco são serializados); nunca usar um banco compartilhado ou de desenvolvimento.
- Verificação final obrigatória (sem artefatos na worktree; saídas em `$env:TEMP`):
  - `go test ./...`
  - `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run 'TestMigrations|TestMigration00021_BackfillsPositionDeterministically|TestAttachments' -v` (banco descartável pré-criado)
  - `go -C sdks/go test ./...`
  - `npm --prefix mcp\linktor-mcp-server run typecheck` (pré-requisito: dependências já instaladas; não executar `npm ci` no Verify)
  - `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json; if ($LASTEXITCODE) { throw 'tsc falhou' } } finally { Pop-Location }`
  - Playwright: executar o bloco PowerShell da Task 40 a partir da raiz, em cópia descartável (inclusive o servidor Next), nunca iniciar `npm run dev` na worktree compartilhada.
  - `go build -o "$env:TEMP\linktor-server.exe" ./cmd/server`
  - `golangci-lint run`
- Entrega não é exatamente-uma-vez: existe uma janela residual entre o aceite do provedor e a gravação do recibo/progresso; o retry pode reenviar a unidade nessa janela. Não prometer exactly-once; documentar no código.
- Convenção de comunicação do repo: plano/spec/docs em pt-BR; mensagens de erro de validação de anexo seguem o exemplo da spec (`"foto.png" (7,2 MB) excede o limite de 5 MB para imagens no canal WhatsApp`). Cálculos de limite são em bytes/MiB.

---



## Phase 1: Base de domínio, schema, contratos e tipos

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 21 tasks, one subagent each, dispatched as they become available.

### Task 1: Campos de ordem e entrega no domínio

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/message.go:59-71`

**Verify:** `go test ./internal/domain/... -v` — passa (sem testes novos neste pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: `entity.MessageAttachment{Position int; DeliveryStatus, DeliveryExternalID, DeliveryError string}` com tags `json:"position"`, `json:"delivery_status,omitempty"`, `json:"delivery_external_id,omitempty"`, `json:"delivery_error,omitempty"`; `entity.AttachmentDeliveryProgress{ID, Status, ExternalID, Error string}` (progresso terminal ordenado do anexo).

- [ ] **Step 1: Rodar o baseline do pacote**

Run: `go test ./internal/domain/... -v`
Expected: PASS (pacote sem testes próprios).

- [ ] **Step 2: Adicionar os quatro campos em `MessageAttachment` e o struct de progresso**

```go
// MessageAttachment represents a file attached to a message
type MessageAttachment struct {
	ID                 string            `json:"id"`
	MessageID          string            `json:"message_id"`
	Type               string            `json:"type"`
	Filename           string            `json:"filename,omitempty"`
	MimeType           string            `json:"mime_type,omitempty"`
	SizeBytes          int64             `json:"size_bytes,omitempty"`
	URL                string            `json:"url"`
	ThumbnailURL       string            `json:"thumbnail_url,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	Position           int               `json:"position"`
	DeliveryStatus     string            `json:"delivery_status,omitempty"`
	DeliveryExternalID string            `json:"delivery_external_id,omitempty"`
	DeliveryError      string            `json:"delivery_error,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
}

// AttachmentDeliveryProgress is the durable progress of one attachment in
// persisted order (position, created_at, id).
type AttachmentDeliveryProgress struct {
	ID         string
	Status     string // pending | sent | failed
	ExternalID string
	Error      string
}

// OutboundPreludeID identifies the optional original leading unit without
// attachments. It cannot collide with persisted attachment UUIDs.
const OutboundPreludeID = "prelude"
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/domain/... -v`
Expected: PASS.

### Task 2: Migration `00021_message_attachments_multi.sql`

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/database/migrations/00021_message_attachments_multi.sql`

**Verify:** `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run TestMigrations_FreshAndIdempotent -v` — banco PostgreSQL descartável pré-criado; a migration nova é embutida por `//go:embed all:migrations` e aplicada; Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: schema baseline `message_attachments` (`internal/infrastructure/database/postgres.go`).
- Produces: colunas `position INTEGER NOT NULL DEFAULT 0`, `delivery_status TEXT NOT NULL DEFAULT 'pending'`, `delivery_external_id TEXT`, `delivery_error TEXT`; coluna `messages.outbound_prelude JSONB` para o progresso da unidade inicial sem anexo; backfill determinístico; índice `idx_message_attachments_message_position`.

- [ ] **Step 1: Criar a migration no formato goose**

```sql
-- +goose Up
-- Múltiplos anexos ordenados + progresso durável por anexo.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS outbound_prelude JSONB;

ALTER TABLE message_attachments
    ADD COLUMN IF NOT EXISTS position INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS delivery_status TEXT NOT NULL DEFAULT 'pending',
    ADD COLUMN IF NOT EXISTS delivery_external_id TEXT,
    ADD COLUMN IF NOT EXISTS delivery_error TEXT;

-- Backfill determinístico dos legados: mesma message_id ordena por
-- (created_at, id) e recebe position 0-based.
WITH numbered AS (
    SELECT id,
           ROW_NUMBER() OVER (PARTITION BY message_id ORDER BY created_at, id) - 1 AS position
    FROM message_attachments
)
UPDATE message_attachments AS a
SET position = numbered.position
FROM numbered
WHERE a.id = numbered.id;

CREATE INDEX IF NOT EXISTS idx_message_attachments_message_position
    ON message_attachments(message_id, position, created_at, id);

-- +goose Down
ALTER TABLE messages DROP COLUMN IF EXISTS outbound_prelude;
DROP INDEX IF EXISTS idx_message_attachments_message_position;
ALTER TABLE message_attachments
    DROP COLUMN IF EXISTS delivery_error,
    DROP COLUMN IF EXISTS delivery_external_id,
    DROP COLUMN IF EXISTS delivery_status,
    DROP COLUMN IF EXISTS position;
```

- [ ] **Step 2: Rodar a verificação**

Run: `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run TestMigrations_FreshAndIdempotent -v`
Expected: PASS (PostgreSQL descartável pré-criado com as mesmas variáveis `LINKTOR_DATABASE_*` do repo; o teste executa `DROP SCHEMA public CASCADE`).

### Task 3: Proto com `position` aditivo em `Attachment`

**Depends on:** []

**Files:**
- Modify: `proto/message/message.proto:42-52`

**Verify:** `Select-String -Path proto\message\message.proto -Pattern 'int32 position = 9;'` — Expected: uma linha encontrada com `int32 position = 9;`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `message Attachment` existente.
- Produces: campo proto aditivo `int32 position = 9` em `linktor.message.Attachment`.

- [ ] **Step 1: Registrar o baseline**

Run: `Select-String -Path proto\message\message.proto -Pattern 'position'`
Expected: sem saída.

- [ ] **Step 2: Adicionar o campo ao final de `Attachment`**

```protobuf
// Message attachment
message Attachment {
  string id = 1;
  string type = 2;
  string filename = 3;
  string mime_type = 4;
  int64 size_bytes = 5;
  string url = 6;
  string thumbnail_url = 7;
  map<string, string> metadata = 8;
  int32 position = 9;
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `Select-String -Path proto\message\message.proto -Pattern 'int32 position = 9;'`
Expected: uma linha encontrada.

### Task 4: Extensão de `plugin.ChannelCapabilities`

**Depends on:** []

**Files:**
- Modify: `pkg/plugin/types.go:106-129`

**Verify:** `go build ./pkg/plugin` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.ContentType` existente.
- Produces: `plugin.MediaRule{Type ContentType; MimeTypes []string; MaxSizeBytes int64}`, `plugin.MediaGroupRule{Types []ContentType; MaxItems int}`, campos `MediaRules []MediaRule`, `MaxTotalMediaSize int64`, `MediaGroupRules []MediaGroupRule` em `ChannelCapabilities` (tags JSON `media_rules,omitempty`, `max_total_media_size,omitempty`, `media_group_rules,omitempty`).

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./pkg/plugin`
Expected: exit 0.

- [ ] **Step 2: Estender o struct**

```go
// MediaRule define os limites de um tipo de mídia no canal.
type MediaRule struct {
	Type         ContentType // image | video | audio | document | sticker
	MimeTypes    []string    // MIME aceitos (comparação case-insensitive sem parâmetros); vazio = qualquer MIME do Type
	MaxSizeBytes int64       // tamanho máximo por arquivo (0 = sem limite por arquivo)
}

// MediaGroupRule define um agrupamento nativo: tipos que podem dividir a mesma entrega.
type MediaGroupRule struct {
	Types    []ContentType
	MaxItems int
}

// ChannelCapabilities describes what a channel adapter can do
type ChannelCapabilities struct {
	// Supported content types
	SupportedContentTypes []ContentType `json:"supported_content_types"`

	// Features
	SupportsMedia           bool `json:"supports_media"`
	SupportsLocation        bool `json:"supports_location"`
	SupportsTemplates       bool `json:"supports_templates"`
	SupportsInteractive     bool `json:"supports_interactive"`
	SupportsReadReceipts    bool `json:"supports_read_receipts"`
	SupportsTypingIndicator bool `json:"supports_typing_indicator"`
	SupportsReactions       bool `json:"supports_reactions"`
	SupportsReplies         bool `json:"supports_replies"`
	SupportsForwarding      bool `json:"supports_forwarding"`

	// Limits
	MaxMessageLength  int   `json:"max_message_length"`
	MaxMediaSize      int64 `json:"max_media_size"`
	MaxAttachments    int   `json:"max_attachments"`
	MaxTotalMediaSize int64 `json:"max_total_media_size,omitempty"`

	// Supported media types
	SupportedMediaTypes []string `json:"supported_media_types"`

	// Per-type limits and native grouping rules (multi-attachments contract).
	MediaRules      []MediaRule      `json:"media_rules,omitempty"`
	MediaGroupRules []MediaGroupRule `json:"media_group_rules,omitempty"`
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./pkg/plugin`
Expected: exit 0.

### Task 5: `ID` do anexo no payload NATS

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/nats/producer.go:108-117`

**Verify:** `go build ./internal/infrastructure/nats` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `nats.AttachmentData` existente.
- Produces: `nats.AttachmentData.ID string \`json:"id,omitempty"\`` (primeiro campo do struct).

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/infrastructure/nats`
Expected: exit 0.

- [ ] **Step 2: Adicionar o campo**

```go
// AttachmentData represents attachment information
type AttachmentData struct {
	ID           string            `json:"id,omitempty"`
	Type         string            `json:"type"`
	URL          string            `json:"url"`
	Filename     string            `json:"filename,omitempty"`
	MimeType     string            `json:"mime_type,omitempty"`
	SizeBytes    int64             `json:"size_bytes,omitempty"`
	ThumbnailURL string            `json:"thumbnail_url,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/infrastructure/nats`
Expected: exit 0.

### Task 6: `outbound.MediaGroup`

**Depends on:** []

**Files:**
- Modify: `internal/outbound/message.go:11-73`

**Verify:** `go test ./internal/outbound -run TestTranslate -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.Content`, `outbound.Media`, `outbound.Kind`.
- Produces: `outbound.KindMediaGroup Kind = "media_group"`; `outbound.MediaGroup{Items []Media; Caption string}` com `Kind() Kind`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/outbound -run TestTranslate -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o kind e o tipo**

```go
const (
	KindText        Kind = "text"
	KindTemplate    Kind = "template"
	KindMedia       Kind = "media"
	KindMediaGroup  Kind = "media_group"
	KindInteractive Kind = "interactive"
	KindReaction    Kind = "reaction"
)
```

```go
// MediaGroup é um lote/álbum nativo: vários itens entregues numa única chamada
// do provedor. Caption acompanha somente o primeiro item da entrega.
type MediaGroup struct {
	Items   []Media
	Caption string
}

func (MediaGroup) Kind() Kind { return KindMediaGroup }
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/outbound -run TestTranslate -v`
Expected: PASS.

### Task 7: Métrica `linktor_outbound_adaptive_delivery_total`

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/metrics/metrics.go:159-208`

**Verify:** `go test ./internal/infrastructure/metrics -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `promauto`, `normalizeChannel` existentes.
- Produces: `metrics.AdaptiveDelivery` (`CounterVec` labels `channel_type`,`mode`), constantes `AdaptiveModeSingle/Combined/Grouped/Split` e `RecordAdaptiveDelivery(channelType, mode string)`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/infrastructure/metrics -v`
Expected: PASS.

- [ ] **Step 2: Adicionar a métrica e o recorder**

```go
// Adaptive delivery mode label values (bounded set).
const (
	AdaptiveModeSingle   = "single"
	AdaptiveModeCombined = "combined"
	AdaptiveModeGrouped  = "grouped"
	AdaptiveModeSplit    = "split"
)

// AdaptiveDelivery counts how the outbound planner grouped/split attachments,
// by channel type and mode. No tenant label (INV-021).
var AdaptiveDelivery = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: namespace,
	Subsystem: "outbound",
	Name:      "adaptive_delivery_total",
	Help:      "Adaptive outbound deliveries, by channel type and mode (single|combined|grouped|split).",
}, []string{"channel_type", "mode"})

// RecordAdaptiveDelivery increments the adaptive-delivery counter.
func RecordAdaptiveDelivery(channelType, mode string) {
	AdaptiveDelivery.WithLabelValues(normalizeChannel(channelType), mode).Inc()
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/infrastructure/metrics -v`
Expected: PASS.

### Task 8: Envelope `linktor-channel-v1` com `content.attachments[]`

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/webhook/envelope.go:134-147`

**Verify:** `go test ./internal/infrastructure/webhook -run TestInboundEnvelopeGolden -v` — Expected: PASS (troca compilável: `MediaPayload`/`Media` ficam temporariamente até a task de limpeza do envelope).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: `webhook.MessageContent{Text string; Media *MediaPayload (temporário/deprecated); Attachments []AttachmentPayload}` e `webhook.AttachmentPayload{URL, Type, MimeType, Filename string; Size int64}`; `MediaPayload` mantido temporariamente para o dispatcher/testes antigos compilarem.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/infrastructure/webhook -run TestInboundEnvelopeGolden -v`
Expected: PASS.

- [ ] **Step 2: Adicionar a lista mantendo os símbolos antigos temporariamente**

```go
// MessageContent carries text and/or the ordered attachment list.
type MessageContent struct {
	Text string `json:"text,omitempty"`
	// Deprecated: kept temporarily so dispatcher/tests migrate in separate
	// tasks; the cleanup task removes this field and MediaPayload.
	Media       *MediaPayload       `json:"media,omitempty"`
	Attachments []AttachmentPayload `json:"attachments,omitempty"`
}

// MediaPayload describes a legacy single attachment by URL (deprecated).
type MediaPayload struct {
	URL      string `json:"url"`
	MimeType string `json:"mimeType,omitempty"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Caption  string `json:"caption,omitempty"`
}

// AttachmentPayload describes one attachment by URL. The array order is the
// persisted attachment order (position); url is required.
type AttachmentPayload struct {
	URL      string `json:"url"`
	Type     string `json:"type,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/infrastructure/webhook -run TestInboundEnvelopeGolden -v`
Expected: PASS.

### Task 9: Código de erro HTTP 413

**Depends on:** []

**Files:**
- Modify: `pkg/errors/errors.go:25-50,107-136`

**Verify:** `go test ./pkg/errors -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ErrorCode`, `codeToStatus`.
- Produces: `errors.ErrCodePayloadTooLarge` mapeado para `http.StatusRequestEntityTooLarge` (413).

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./pkg/errors -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o código e o mapeamento HTTP**

```go
	// Payload acima do limite aceito pelo canal/upload.
	ErrCodePayloadTooLarge ErrorCode = "PAYLOAD_TOO_LARGE"
```

```go
	case ErrCodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./pkg/errors -v`
Expected: PASS.

### Task 10: Payload de outbox `message.received` com `type`

**Depends on:** []

**Files:**
- Modify: `internal/application/usecase/receive_message.go:472-488`

**Verify:** `go test ./internal/application/usecase -run TestReceiveMessage -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.MessageAttachment`.
- Produces: cada item de `attachmentsPayload` carrega `url`, `type`, `mime_type`, `filename`, `size_bytes` na ordem de `message.Attachments`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/application/usecase -run TestReceiveMessage -v`
Expected: PASS.

- [ ] **Step 2: Incluir `type` no mapa**

```go
func attachmentsPayload(attachments []*entity.MessageAttachment) []map[string]interface{} {
	if len(attachments) == 0 {
		return nil
	}
	out := make([]map[string]interface{}, 0, len(attachments))
	for _, att := range attachments {
		out = append(out, map[string]interface{}{
			"url":        att.URL,
			"type":       att.Type,
			"mime_type":  att.MimeType,
			"filename":   att.Filename,
			"size_bytes": att.SizeBytes,
		})
	}
	return out
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/application/usecase -run TestReceiveMessage -v`
Expected: PASS.

### Task 11: Slack client com upload de vários arquivos

**Depends on:** []

**Files:**
- Modify: `internal/adapters/slack/client.go:164-292`

**Verify:** `go test ./internal/adapters/slack -run TestUploadFile -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `getUploadURLExternal`, `postBytes` existentes.
- Produces: `slack.FileRef{ID, Title string}`; `(*Client).UploadFileBytes(ctx, filename string, data []byte) (string, error)`; `(*Client).CompleteUploadExternal(ctx, channelID string, files []FileRef, initialComment string) error`; `UploadFile` continua com a mesma assinatura e comportamento.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/slack -run TestUploadFile -v`
Expected: PASS.

- [ ] **Step 2: Refatorar `UploadFile` e expor as duas etapas**

```go
// FileRef identifies one uploaded file when sharing a multi-file upload.
type FileRef struct {
	ID    string
	Title string
}

// UploadFileBytes reserves an upload URL, sends the bytes and returns the file
// id without sharing it in a channel (use CompleteUploadExternal afterwards).
func (c *Client) UploadFileBytes(ctx context.Context, filename string, data []byte) (string, error) {
	uploadURL, fileID, err := c.getUploadURLExternal(ctx, filename, len(data))
	if err != nil {
		return "", err
	}
	if err := c.postBytes(ctx, uploadURL, filename, data); err != nil {
		return "", err
	}
	return fileID, nil
}

// UploadFile shares a file to a channel using Slack's external upload flow.
// initialComment becomes the message text. Returns the new file id.
func (c *Client) UploadFile(ctx context.Context, channelID, filename, initialComment string, data []byte) (string, error) {
	fileID, err := c.UploadFileBytes(ctx, filename, data)
	if err != nil {
		return "", err
	}
	if err := c.CompleteUploadExternal(ctx, channelID, []FileRef{{ID: fileID, Title: filename}}, initialComment); err != nil {
		return "", err
	}
	return fileID, nil
}

// CompleteUploadExternal finalizes one or more uploaded files and shares them
// in channelID, optionally with an initial comment.
func (c *Client) CompleteUploadExternal(ctx context.Context, channelID string, files []FileRef, initialComment string) error {
	if len(files) == 0 {
		return fmt.Errorf("slack: no files to complete")
	}
	payload := map[string]interface{}{
		"channel_id": channelID,
	}
	items := make([]map[string]string, 0, len(files))
	for _, f := range files {
		items = append(items, map[string]string{"id": f.ID, "title": f.Title})
	}
	payload["files"] = items
	if initialComment != "" {
		payload["initial_comment"] = initialComment
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBase+"/files.completeUploadExternal", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+c.botToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &apiError{Code: resp.StatusCode}
	}

	var result struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	if !result.OK {
		return &apiError{Err: result.Error}
	}
	return nil
}
```

Remover a função antiga `completeUploadExternal` (linhas 251-292).

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/slack -run TestUploadFile -v`
Expected: PASS.

### Task 12: Meta com lista de anexos no conteúdo de saída

**Depends on:** []

**Files:**
- Modify: `internal/adapters/meta/types.go:169-174`

**Verify:** `go build ./internal/adapters/meta` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `meta.MessageAttachment`.
- Produces: `meta.MessageContent.Attachments []MessageAttachment \`json:"attachments,omitempty"\``.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/meta`
Expected: exit 0.

- [ ] **Step 2: Adicionar o campo**

```go
// MessageContent holds the message content
type MessageContent struct {
	Text         string             `json:"text,omitempty"`
	Attachment   *MessageAttachment `json:"attachment,omitempty"`
	Attachments  []MessageAttachment `json:"attachments,omitempty"`
	QuickReplies []QuickReply       `json:"quick_replies,omitempty"`
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/meta`
Expected: exit 0.

### Task 13: Telegram client com `SendMediaGroup`

**Depends on:** []

**Files:**
- Modify: `internal/adapters/telegram/client.go:179-217`

**Verify:** `go build ./internal/adapters/telegram` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `tgbotapi.BotAPI`.
- Produces: `(*telegram.Client).SendMediaGroup(chatID int64, media []interface{}) ([]tgbotapi.Message, error)`.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/telegram`
Expected: exit 0.

- [ ] **Step 2: Adicionar o método**

```go
// SendMediaGroup envia um álbum (2-10 itens) e devolve as mensagens criadas.
func (c *Client) SendMediaGroup(chatID int64, media []interface{}) ([]tgbotapi.Message, error) {
	cfg := tgbotapi.NewMediaGroup(chatID, media)
	return c.api.SendMediaGroup(cfg)
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/telegram`
Expected: exit 0.

### Task 14: SDK Go — `MessageContent` com anexos e input de envio

**Depends on:** []

**Files:**
- Modify: `sdks/go/types/conversation.go:25-125`

**Verify:** `go -C sdks/go build ./...` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: `types.AttachmentContent{URL, Type, MimeType, Filename string; Size int64}` (shape webhook); `types.AttachmentInput{URL, Type, Filename, MimeType string; SizeBytes int64}` (shape REST request); `types.MessageAttachment` (shape REST response, JSON da entidade com `position`/`delivery_*`); `MessageContent` (shape webhook) com `Attachments []AttachmentContent` e sem `Media`; `Message` com `Content string` e `Attachments []MessageAttachment` na raiz; `SendMessageInput` REST com `content`, `content_type`, `attachments[]`, `metadata`.

- [ ] **Step 1: Rodar o baseline**

Run: `go -C sdks/go build ./...`
Expected: exit 0.

- [ ] **Step 2: Separar os tipos de webhook e REST**

```go
// AttachmentContent is one ordered attachment in message content
// (webhook linktor-channel-v1 content.attachments[]).
type AttachmentContent struct {
	URL      string `json:"url"`
	Type     string `json:"type,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// AttachmentInput is one already-uploaded attachment accepted by the REST send
// routes under attachments[].
type AttachmentInput struct {
	URL       string `json:"url"`
	Type      string `json:"type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// MessageAttachment is one attachment in the REST message response
// (entity.MessageAttachment JSON), including persisted order and delivery state.
type MessageAttachment struct {
	ID                 string            `json:"id"`
	MessageID          string            `json:"message_id"`
	Type               string            `json:"type"`
	Filename           string            `json:"filename,omitempty"`
	MimeType           string            `json:"mime_type,omitempty"`
	SizeBytes          int64             `json:"size_bytes,omitempty"`
	URL                string            `json:"url"`
	ThumbnailURL       string            `json:"thumbnail_url,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	Position           int               `json:"position"`
	DeliveryStatus     string            `json:"delivery_status,omitempty"`
	DeliveryExternalID string            `json:"delivery_external_id,omitempty"`
	DeliveryError      string            `json:"delivery_error,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
}
```

```go
// MessageContent is the content block of linktor-channel-v1 message events.
type MessageContent struct {
	Text        string              `json:"text,omitempty"`
	Attachments []AttachmentContent `json:"attachments,omitempty"`
	Location    *LocationContent    `json:"location,omitempty"`
	Buttons     []ButtonContent     `json:"buttons,omitempty"`
}
```

```go
// Message is a message returned by the REST API: content is a string and
// attachments live at the root of the message.
type Message struct {
	ID             string              `json:"id"`
	ConversationID string              `json:"conversation_id"`
	SenderType     SenderType          `json:"sender_type"`
	SenderID       string              `json:"sender_id,omitempty"`
	ContentType    ContentType         `json:"content_type"`
	Content        string              `json:"content,omitempty"`
	Metadata       map[string]string   `json:"metadata,omitempty"`
	Status         MessageStatus       `json:"status"`
	ExternalID     string              `json:"external_id,omitempty"`
	ErrorMessage   string              `json:"error_message,omitempty"`
	Attachments    []MessageAttachment `json:"attachments,omitempty"`
	SentAt         *time.Time          `json:"sent_at,omitempty"`
	DeliveredAt    *time.Time          `json:"delivered_at,omitempty"`
	ReadAt         *time.Time          `json:"read_at,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
}
```

```go
// SendMessageInput is the body of POST /conversations/{id}/messages.
type SendMessageInput struct {
	Text        string                 `json:"text,omitempty"` // Temporário: SendText legado até a migração do chamador.
	Content     string                 `json:"content,omitempty"`
	ContentType string                 `json:"content_type,omitempty"`
	Attachments []AttachmentInput      `json:"attachments,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go -C sdks/go build ./...`
Expected: exit 0.

### Task 15: README do SDK Go com o novo shape do webhook

**Depends on:** []

**Files:**
- Modify: `sdks/go/README.md:107-110,220-250`

**Verify:** `Select-String -Path sdks\go\README.md -Pattern 'content\.attachments'` — Expected: linha encontrada; `Select-String -Path sdks\go\README.md -Pattern 'Content: "Hello!"'` — Expected: linha encontrada; `Select-String -Path sdks\go\README.md -Pattern 'Text: "Hello!"'` — Expected: sem saída.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]` da spec.
- Produces: documentação do webhook sem `content.media` e exemplo de `SendMessage` com `Content: "Hello!"` (contrato REST).

- [ ] **Step 1: Registrar o baseline**

Run: `Select-String -Path sdks\go\README.md -Pattern 'content\.attachments'`
Expected: sem saída.

- [ ] **Step 2: Acrescentar a nota do contrato e atualizar o exemplo de envio**

```markdown
### Message attachments (`message.received`)

`data.message.content` carries `text` and, when the message has files, the
ordered list `attachments[]` (`url`, `type`, `mimeType`, `filename`, `size`).
`content.media` was removed in the multi-attachments contract; consumers must
read `content.attachments[]` (see `../../docs/migrations/2026-12-17-webhook-content-attachments.md`).
```

No bloco "Send message with options" (linhas 107-110), substituir o exemplo por:

```go
msg, _ := client.Conversations.SendMessage(ctx, "conv-id", &types.SendMessageInput{
    Content: "Hello!",
    Metadata: map[string]interface{}{"key": "value"},
})
```

- [ ] **Step 3: Repetir a verificação**

Run: `Select-String -Path sdks\go\README.md -Pattern 'content\.attachments'`; `Select-String -Path sdks\go\README.md -Pattern 'Content: "Hello!"'`
Expected: linhas encontradas.

### Task 16: MCP — `MessageAttachment` alinhado à entidade

**Depends on:** []

**Files:**
- Modify: `mcp/linktor-mcp-server/src/api/types.ts:196-228`

**Verify:** `npm --prefix mcp\linktor-mcp-server run typecheck` — Expected: exit 0 (pré-requisito: dependências já instaladas; não executar `npm ci` no Verify).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: JSON da entidade `entity.MessageAttachment`.
- Produces: `MessageAttachment` com `size_bytes`, `thumbnail_url`, `position`, `delivery_status`, `delivery_external_id`, `delivery_error`, `metadata`, `created_at`; `Message` já expõe `attachments?: MessageAttachment[]`.

- [ ] **Step 1: Rodar o baseline**

Run: `npm --prefix mcp\linktor-mcp-server run typecheck`
Expected: exit 0.

- [ ] **Step 2: Atualizar a interface**

```ts
export interface MessageAttachment {
  id: string;
  message_id: string;
  type: string;
  url: string;
  filename?: string;
  mime_type?: string;
  size_bytes?: number;
  thumbnail_url?: string;
  metadata?: Record<string, string>;
  position: number;
  delivery_status?: 'pending' | 'sent' | 'failed';
  delivery_external_id?: string;
  delivery_error?: string;
  created_at: string;
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `npm --prefix mcp\linktor-mcp-server run typecheck`
Expected: exit 0.

### Task 17: Admin — tipo `MessageAttachment` alinhado à entidade

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts:276-285`

**Verify:** `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json } finally { Pop-Location }` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: JSON da entidade.
- Produces: `MessageAttachment` com `size_bytes`, `thumbnail_url`, `metadata`, `position`, `delivery_status`, `delivery_external_id`, `delivery_error`.

- [ ] **Step 1: Rodar o baseline**

Run: `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json } finally { Pop-Location }`
Expected: exit 0.

- [ ] **Step 2: Atualizar a interface**

```ts
export interface MessageAttachment {
  id: string
  message_id: string
  type: string
  url: string
  filename?: string
  mime_type?: string
  size_bytes?: number
  thumbnail_url?: string
  metadata?: Record<string, string>
  position: number
  delivery_status?: 'pending' | 'sent' | 'failed'
  delivery_external_id?: string
  delivery_error?: string
  created_at: string
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json } finally { Pop-Location }`
Expected: exit 0.

### Task 18: Admin — envio preserva rascunho/anexos quando falha

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/conversations/chat-view.tsx:815-855,1127-1138,1490-1498`

**Verify:** `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json } finally { Pop-Location }` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `sendMessage` mutation (`useMutation`) e toast global de `lib/query.tsx`.
- Produces: `Composer` com `onSend: (content, attachments) => Promise<void>`; limpa **somente o conteúdo/anexos submetidos** após `onSend` resolver (edições feitas durante o envio permanecem); falha propaga para o toast global (`error.message`).

- [ ] **Step 1: Rodar o baseline**

Run: `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json } finally { Pop-Location }`
Expected: exit 0.

- [ ] **Step 2: Alterar Composer e a chamada da mutation**

```tsx
interface ComposerProps {
  conversationId: string
  onSend: (content: string, attachments: UploadedAttachment[]) => Promise<void>
  onTyping: (isTyping: boolean) => void
  isSending: boolean
}
```

```tsx
  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!canSend) return
    onTyping(false)
    const submittedContent = content.trim()
    const submittedAttachments = attachments
    try {
      await onSend(submittedContent, submittedAttachments)
      // Limpa apenas o que foi submetido; edições feitas enquanto o envio
      // estava em voo permanecem no composer (anexos novos ficam; submetidos saem).
      setContent((prev) => (prev.trim() === submittedContent ? '' : prev))
      setAttachments((prev) =>
        prev.filter((att) => !submittedAttachments.some((s) => s.url === att.url))
      )
    } catch {
      // O toast global do React Query mostra error.message da API; o rascunho
      // e os anexos ficam para o agente corrigir e reenviar.
    }
  }
```

No JSX do `ChatView` (linha ~1494):

```tsx
      <Composer
        conversationId={conversationId}
        onSend={async (content, attachments) => {
          await sendMessage.mutateAsync({ content, attachments })
        }}
        onTyping={handleTyping}
        isSending={sendMessage.isPending}
      />
```

Manter a mutation `sendMessage` sem `onError` próprio (o `defaultOptions.mutations.onError` de `lib/query.tsx` faz `toastError('Error', error.message)`).

- [ ] **Step 3: Repetir a verificação**

Run: `Push-Location web\admin; try { npx tsc --noEmit --incremental false -p tsconfig.json } finally { Pop-Location }`
Expected: exit 0.

### Task 19: Nota de migração do webhook `linktor-channel-v1`

**Depends on:** []

**Files:**
- Create: `docs/migrations/2026-12-17-webhook-content-attachments.md`

**Verify:** `Select-String -Path docs\migrations\2026-12-17-webhook-content-attachments.md -Pattern 'content\.attachments'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: decisão 3 da spec (quebra deliberada de `content.media`).
- Produces: nota de release/migração em `docs/migrations/2026-12-17-webhook-content-attachments.md` para VendaX/DeskLenz e integrações externas; o README do SDK referencia esta localização como `../../docs/migrations/2026-12-17-webhook-content-attachments.md`.

- [ ] **Step 1: Confirmar que o arquivo não existe**

Run: `Test-Path docs\migrations\2026-12-17-webhook-content-attachments.md`
Expected: `False`.

- [ ] **Step 2: Criar a nota**

````markdown
# Mudança incompatível: `message.received` usa `content.attachments[]`

Data: 2026-12-17
Contrato: `linktor-channel-v1`

## O que mudou

`data.message.content.media` (objeto único) foi **removido**. No lugar, eventos
com anexos trazem `data.message.content.attachments[]`, uma lista ordenada pela
ordem persistida (`position`):

```json
{
  "content": {
    "text": "segue os arquivos",
    "attachments": [
      {"url": "https://cdn/1.jpg", "type": "image", "mimeType": "image/jpeg", "filename": "1.jpg", "size": 1024},
      {"url": "https://cdn/2.pdf", "type": "document", "mimeType": "application/pdf", "filename": "2.pdf", "size": 2048}
    ]
  }
}
```

- `url` é sempre presente; `type`, `mimeType`, `filename`, `size` são opcionais (`omitempty`).
- Sem anexos, o campo `attachments` é omitido (e `media` não existe mais).
- A ordem do array é a do `position` persistido.

## Migração para consumidores (VendaX/DeskLenz e integrações)

1. Trocar a leitura de `data.message.content.media` por
   `data.message.content.attachments[]` (array).
2. Tratar o array vazio/ausente como "sem anexo" e usar `content.text` para o texto.
3. Persistir/encaminhar todos os itens na ordem recebida, sem assumir um único anexo.

A API REST (`attachments[]` no request/resposta `entity.Message.Attachments`
com `position`/`delivery_*`) e o SDK Go foram atualizados junto; consumidores
externos do webhook precisam migrar no mesmo deploy.
````

- [ ] **Step 3: Repetir a verificação**

Run: `Select-String -Path docs\migrations\2026-12-17-webhook-content-attachments.md -Pattern 'content\.attachments'`
Expected: linha encontrada.

### Task 20: Consumer NATS sinaliza progresso durante handlers longos

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/nats/consumer.go:44-52,94-112,174-235`

**Verify:** `go build ./internal/infrastructure/nats` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ConsumerConfig.AckWait`, `jetstream.Msg` do `nats.go`.
- Produces: `ConsumerConfig.outbound bool`; `outboundFetchSize(cfg ConsumerConfig) int` (1 para outbound, 10 para os demais); `keepAliveInterval(ackWait time.Duration) time.Duration`; `runWithInProgress(msg jetstream.Msg, interval time.Duration, fn func() error) error` (encerra e aguarda a goroutine antes de retornar); somente `SubscribeOutbound` marca `outbound: true` e chama `msg.InProgress()` periodicamente enquanto o handler roda, sem mudar backoff/política de retry.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/infrastructure/nats`
Expected: exit 0.

- [ ] **Step 2: Sinalizar progresso durante o handler**

Adicionar helpers:

```go
// outboundFetchSize avoids leasing messages that cannot start yet.
func outboundFetchSize(cfg ConsumerConfig) int {
	if cfg.outbound {
		return 1
	}
	return 10
}

// keepAliveInterval returns how often to signal InProgress while a handler is
// running (AckWait/3), or 0 to disable. It only extends the ack window; backoff
// and retry policy are unchanged.
func keepAliveInterval(ackWait time.Duration) time.Duration {
	if ackWait <= 0 {
		return 0
	}
	interval := ackWait / 3
	if interval <= 0 {
		interval = ackWait
	}
	return interval
}

func runWithInProgress(msg jetstream.Msg, interval time.Duration, fn func() error) error {
	if interval <= 0 {
		return fn()
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				_ = msg.InProgress()
			}
		}
	}()
	defer func() {
		close(done)
		<-stopped
	}()
	return fn()
}
```

Em `ConsumerConfig`, adicionar `outbound bool`. Somente no literal em `SubscribeOutbound`, adicionar `outbound: true`. Em `subscribe`, antes do loop:

```go
	batchSize := outboundFetchSize(cfg)
	var interval time.Duration
	if cfg.outbound {
		interval = keepAliveInterval(cfg.AckWait)
	}
```

Usar `consumer.Fetch(batchSize, jetstream.FetchMaxWait(5*time.Second))` no loop e executar o handler assim (o heartbeat é encerrado antes de ACK/NAK):

```go
				for msg := range msgs.Messages() {
					if err := runWithInProgress(msg, interval, func() error { return handler(msg) }); err != nil {
						if deliveryExhausted(msg, cfg.MaxDeliver) {
							deadLetter(ctx, c.client, cfg.Name, msg, err)
						} else {
							msg.NakWithDelay(5 * time.Second)
						}
					} else {
						msg.Ack()
					}
				}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/infrastructure/nats`
Expected: exit 0.

### Task 21: SMS client preserva erro da Twilio para classificação

**Depends on:** []

**Files:**
- Modify: `internal/adapters/sms/client.go:1-105`

**Verify:** `go build ./internal/adapters/sms` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `github.com/twilio/twilio-go/client.TwilioRestError`.
- Produces: `(*Client).SendMessage` devolve `(nil, err)` quando `CreateMessage` falha (preserva o tipo do erro); `isPermanentTwilioError(err error) bool` (4xx exceto 429 = permanente; 5xx/rede = transitório).

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/sms`
Expected: exit 0.

- [ ] **Step 2: Preservar o erro em vez de convertê-lo em texto**

Imports: adicionar `"errors"` e `twilioclient "github.com/twilio/twilio-go/client"`.

Em `SendMessage`, substituir o bloco de erro:

```go
	resp, err := c.api.Api.CreateMessage(params)
	if err != nil {
		return nil, err
	}
```

Adicionar helper:

```go
// isPermanentTwilioError classifies provider rejections (4xx except 429) as
// permanent so the sender stops retrying and continues the remaining units.
func isPermanentTwilioError(err error) bool {
	var restErr *twilioclient.TwilioRestError
	if errors.As(err, &restErr) {
		return restErr.Status >= 400 && restErr.Status < 500 && restErr.Status != 429
	}
	return false
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/sms`
Expected: exit 0.

## Phase 2: Capacidades centralizadas, repositório, senders e contratos

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 35 tasks, one subagent each, dispatched as they become available.

### Task 22: `plugin.CapabilitiesFor`

**Depends on:** [4]

**Files:**
- Create: `pkg/plugin/capabilities.go`

**Verify:** `go build ./pkg/plugin` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ChannelCapabilities`, `MediaRule`, `MediaGroupRule`, `ContentType` da Task 4.
- Produces: `plugin.CapabilitiesFor(channelType string) *ChannelCapabilities` cobrindo `whatsapp`, `whatsapp_unofficial`, `whatsapp_official`, `telegram`, `email`, `sms`, `rcs`, `facebook`, `instagram`, `webchat`, `teams`, `slack`, `mattermost`, `direto`; retorna `nil` para desconhecidos/`whatsapp_remote`; `plugin.BridgeCapabilities() *ChannelCapabilities` para o planejamento individual do bridge `whatsapp_remote`; `plugin.DeliveryCapabilitiesFor(channelType string) *ChannelCapabilities` devolve `BridgeCapabilities()` para `whatsapp_remote` e `CapabilitiesFor` para os demais (perfil único para worker, validação síncrona e upload).

- [ ] **Step 1: Registrar o baseline**

Run: `go build ./pkg/plugin`
Expected: exit 0.

- [ ] **Step 2: Criar a tabela centralizada**

```go
package plugin

const mib = 1 << 20

func rule(t ContentType, maxBytes int64, mimes ...string) MediaRule {
	return MediaRule{Type: t, MimeTypes: mimes, MaxSizeBytes: maxBytes}
}

func groupRule(maxItems int, types ...ContentType) MediaGroupRule {
	return MediaGroupRule{Types: types, MaxItems: maxItems}
}

var (
	capWhatsApp = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation, ContentTypeContact,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: false,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: true,
		SupportsReactions: true, SupportsReplies: true, SupportsForwarding: true,
		MaxMessageLength: 65536,
		MaxMediaSize:     64 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/webp",
			"video/mp4", "video/3gpp",
			"audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg",
			"application/pdf", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 16*mib, "image/jpeg", "image/png", "image/webp"),
			rule(ContentTypeVideo, 16*mib, "video/mp4", "video/3gpp"),
			rule(ContentTypeAudio, 16*mib, "audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg"),
			rule(ContentTypeDocument, 64*mib, "application/pdf", "application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
		},
	}

	capWhatsAppOfficial = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation, ContentTypeContact,
			ContentTypeTemplate, ContentTypeInteractive,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: true,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: false,
		SupportsReactions: true, SupportsReplies: true, SupportsForwarding: false,
		MaxMessageLength: 4096,
		MaxMediaSize:     64 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png",
			"audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg",
			"video/mp4", "video/3gp",
			"application/pdf", "application/vnd.ms-powerpoint", "application/msword",
			"application/vnd.ms-excel",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			"application/vnd.openxmlformats-officedocument.presentationml.presentation",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"text/plain",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 5*mib, "image/jpeg", "image/png"),
			rule(ContentTypeVideo, 16*mib, "video/mp4", "video/3gp"),
			rule(ContentTypeAudio, 16*mib, "audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg"),
			rule(ContentTypeDocument, 64*mib,
				"application/pdf", "application/vnd.ms-powerpoint", "application/msword",
				"application/vnd.ms-excel",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				"application/vnd.openxmlformats-officedocument.presentationml.presentation",
				"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
				"text/plain"),
		},
	}

	capTelegram = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation, ContentTypeContact,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: false,
		SupportsInteractive: true, SupportsReadReceipts: false, SupportsTypingIndicator: true,
		SupportsReactions: false, SupportsReplies: true, SupportsForwarding: false,
		MaxMessageLength: 4096,
		MaxMediaSize:     20 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif", "image/webp",
			"video/mp4",
			"audio/mpeg", "audio/ogg", "audio/mp4",
			"application/pdf", "application/zip", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 5*mib, "image/jpeg", "image/png", "image/gif", "image/webp"),
			rule(ContentTypeVideo, 20*mib, "video/mp4"),
			rule(ContentTypeAudio, 20*mib, "audio/mpeg", "audio/ogg", "audio/mp4"),
			rule(ContentTypeDocument, 20*mib, "application/pdf", "application/zip",
				"application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
		},
		MediaGroupRules: []MediaGroupRule{
			groupRule(10, ContentTypeImage, ContentTypeVideo),
			groupRule(10, ContentTypeDocument),
			groupRule(10, ContentTypeAudio),
		},
	}

	capEmail = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{ContentTypeText, ContentTypeDocument},
		SupportsMedia: true, SupportsTemplates: true, SupportsReplies: true,
		MaxMessageLength:  0,
		MaxMediaSize:      18 * mib, // teto bruto por arquivo
		MaxAttachments:    10,
		MaxTotalMediaSize: 25 * mib, // mensagem inteira (anexos em Base64 + corpo)
		SupportedMediaTypes: []string{
			"application/pdf", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			"application/vnd.ms-excel",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"image/jpeg", "image/png", "image/gif",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 18*mib, "image/jpeg", "image/png", "image/gif"),
			rule(ContentTypeDocument, 18*mib, "application/pdf", "application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				"application/vnd.ms-excel",
				"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"),
		},
	}

	capSMS = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{ContentTypeText, ContentTypeImage},
		SupportsMedia: true,
		MaxMessageLength:  1600,
		MaxMediaSize:      5 * mib,
		MaxAttachments:    10,
		MaxTotalMediaSize: 5 * mib, // corpo + anexos na mesma MMS
		SupportedMediaTypes: []string{"image/jpeg", "image/png", "image/gif"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 0, "image/jpeg", "image/png", "image/gif"),
		},
	}

	capRCS = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo,
			ContentTypeDocument, ContentTypeLocation, ContentTypeInteractive,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: false,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: true,
		SupportsReactions: false, SupportsReplies: true, SupportsForwarding: false,
		MaxMessageLength: 3072,
		MaxMediaSize:     64 * mib,
		MaxAttachments:   1,
		MaxTotalMediaSize: 64 * mib,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif",
			"video/mp4", "video/3gpp",
			"audio/mp3", "audio/aac",
			"application/pdf",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib, "image/jpeg", "image/png", "image/gif"),
			rule(ContentTypeVideo, 64*mib, "video/mp4", "video/3gpp"),
			rule(ContentTypeAudio, 64*mib, "audio/mp3", "audio/aac"),
			rule(ContentTypeDocument, 64*mib, "application/pdf"),
		},
	}

	capFacebook = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: true,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: true,
		SupportsReactions: false, SupportsReplies: false, SupportsForwarding: false,
		MaxMessageLength: 2000,
		MaxMediaSize:     25 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif", "video/mp4", "audio/mpeg", "application/pdf",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 8*mib, "image/jpeg", "image/png", "image/gif"),
			rule(ContentTypeVideo, 25*mib, "video/mp4"),
			rule(ContentTypeAudio, 25*mib, "audio/mpeg"),
			rule(ContentTypeDocument, 25*mib, "application/pdf"),
		},
		MediaGroupRules: []MediaGroupRule{
			groupRule(30, ContentTypeImage),
		},
	}

	capInstagram = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
		},
		SupportsMedia: true, SupportsReadReceipts: true, SupportsReactions: true,
		MaxMessageLength: 1000,
		MaxMediaSize:     25 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "video/mp4", "audio/mp4", "*/*",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 8*mib, "image/jpeg", "image/png"),
			rule(ContentTypeVideo, 25*mib, "video/mp4"),
			rule(ContentTypeAudio, 25*mib, "audio/mp4"),
			rule(ContentTypeDocument, 25*mib),
		},
		MediaGroupRules: []MediaGroupRule{
			groupRule(10, ContentTypeImage),
		},
	}

	capWebChat = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeDocument,
		},
		SupportsMedia: true, SupportsInteractive: true, SupportsReadReceipts: true,
		SupportsTypingIndicator: true, SupportsReplies: true,
		MaxMessageLength: 4096,
		MaxMediaSize:     10 * mib,
		MaxAttachments:   5,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif", "image/webp",
			"application/pdf", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 10*mib, "image/jpeg", "image/png", "image/gif", "image/webp"),
			rule(ContentTypeDocument, 10*mib, "application/pdf", "application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
		},
	}

	capTeams = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia: true,
		MaxMediaSize:   64 * mib,
		MaxAttachments: 10,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capSlack = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia: true,
		MaxMediaSize:   64 * mib,
		MaxAttachments: 10,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capMattermost = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia: true,
		MaxMediaSize:   64 * mib,
		MaxAttachments: 10,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capDireto = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia: true,
		MaxMediaSize:   25 * mib,
		MaxAttachments: 1,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 25*mib), rule(ContentTypeVideo, 25*mib),
			rule(ContentTypeAudio, 25*mib), rule(ContentTypeDocument, 25*mib),
		},
	}

	// capWhatsAppRemotePlan is only the outbound planning profile for the
	// Linktor Bridge channel. The bridge adapter keeps its own dynamic
	// GetChannelInfo and stays out of the static CapabilitiesFor table; outbound
	// still plans one unit per attachment instead of dropping files.
	capWhatsAppRemotePlan = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia:        true,
		MaxMessageLength:     65536,
		MaxMediaSize:         64 * mib,
		MaxAttachments:       1,
		SupportedMediaTypes:  []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capabilitiesTable = map[string]*ChannelCapabilities{
		"whatsapp":            capWhatsApp,
		"whatsapp_unofficial": capWhatsApp,
		"whatsapp_official":   capWhatsAppOfficial,
		"telegram":            capTelegram,
		"email":               capEmail,
		"sms":                 capSMS,
		"rcs":                 capRCS,
		"facebook":            capFacebook,
		"instagram":           capInstagram,
		"webchat":             capWebChat,
		"teams":               capTeams,
		"slack":               capSlack,
		"mattermost":          capMattermost,
		"direto":              capDireto,
	}
)

// CapabilitiesFor returns the central capability definition for a channel type.
// Unknown types (including whatsapp_remote, whose adapter is dynamic) return nil.
func CapabilitiesFor(channelType string) *ChannelCapabilities {
	return capabilitiesTable[channelType]
}

// BridgeCapabilities returns the outbound planning profile for the
// whatsapp_remote bridge channel.
func BridgeCapabilities() *ChannelCapabilities { return capWhatsAppRemotePlan }

// DeliveryCapabilitiesFor shares the bridge delivery profile without adding
// the bridge to the static adapter table.
func DeliveryCapabilitiesFor(channelType string) *ChannelCapabilities {
	if channelType == string(ChannelTypeWhatsAppRemote) {
		return BridgeCapabilities()
	}
	return CapabilitiesFor(channelType)
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./pkg/plugin`
Expected: exit 0.

### Task 23: Helper compartilhado de validação de anexo

**Depends on:** [4]

**Files:**
- Create: `pkg/plugin/validate.go`

**Verify:** `go build ./pkg/plugin` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ChannelCapabilities`, `MediaRule`, `ContentType` (Task 4).
- Produces: `plugin.AttachmentInput{URL, Type, MimeType, Filename string; SizeBytes, BodyBytes int64}`; `plugin.AttachmentError{Message string; TooLarge bool}`; `plugin.NormalizeAttachmentType(AttachmentInput) string`; `plugin.AttachmentWireSize(channelType string, size int64) int64`; `plugin.ValidateAttachment(caps *ChannelCapabilities, channelType string, att AttachmentInput) error` (exige URL); `plugin.ValidateUpload(caps *ChannelCapabilities, channelType string, att AttachmentInput) error` (não exige URL); `plugin.DeliveryBodyBytes(channelType, text, html string) int64` (orçamento conservador de corpo/headers; prefere `html` ao texto como o SMTP); `plugin.AttachmentBudgetBytes(channelType string, att AttachmentInput) int64` (Base64 + CRLF + framing/headers no e-mail); `plugin.ChannelDisplayName(channelType string) string`.

- [ ] **Step 1: Registrar o baseline**

Run: `go build ./pkg/plugin`
Expected: exit 0.

- [ ] **Step 2: Criar o helper**

```go
package plugin

import (
	"fmt"
	"strings"
)

// AttachmentInput is the minimal attachment metadata validated against a
// channel's capabilities. BodyBytes is the message body cost that shares the
// channel total budget (SMS/email) with the first attachment.
type AttachmentInput struct {
	URL       string
	Type      string
	MimeType  string
	Filename  string
	SizeBytes int64
	BodyBytes int64
}

// AttachmentError is a capability validation failure. TooLarge lets the upload
// handler answer 413 instead of 400.
type AttachmentError struct {
	Message  string
	TooLarge bool
}

func (e *AttachmentError) Error() string { return e.Message }

// NormalizeAttachmentType returns the canonical attachment type: lower-case
// declared Type, else inferred from MimeType prefix, else document.
func NormalizeAttachmentType(att AttachmentInput) string {
	t := strings.ToLower(strings.TrimSpace(att.Type))
	if t != "" {
		return t
	}
	mime := strings.ToLower(strings.TrimSpace(att.MimeType))
	switch {
	case strings.HasPrefix(mime, "image/"):
		return string(ContentTypeImage)
	case strings.HasPrefix(mime, "video/"):
		return string(ContentTypeVideo)
	case strings.HasPrefix(mime, "audio/"):
		return string(ContentTypeAudio)
	default:
		return string(ContentTypeDocument)
	}
}

// AttachmentWireSize is the bytes an attachment occupies in the channel's
// total budget: email counts Base64-encoded size; other channels count raw bytes.
func AttachmentWireSize(channelType string, size int64) int64 {
	if size <= 0 {
		return 0
	}
	if channelType == "email" {
		encoded := ((size + 2) / 3) * 4
		return encoded + 2*((encoded+75)/76) // SMTP escreve CRLF inclusive na última linha.
	}
	return size
}

// DeliveryBodyBytes bounds the encoded body and reserves top-level SMTP
// headers, separators and customary routing headers for every email batch.
func DeliveryBodyBytes(channelType, text, html string) int64 {
	if channelType != "email" {
		return int64(len(text))
	}
	if html != "" {
		text = html
	}
	return 32<<10 + 4*int64(len(text))
}

// AttachmentBudgetBytes includes part framing and encoded filename headers.
func AttachmentBudgetBytes(channelType string, att AttachmentInput) int64 {
	cost := AttachmentWireSize(channelType, att.SizeBytes)
	if channelType == "email" {
		cost += 512 + 8*int64(len(att.Filename)) + int64(len(att.MimeType))
	}
	return cost
}

// ValidateAttachment checks one outbound attachment against caps. Nil caps
// (unknown channel) skip validation. Empty MimeType validates by Type only.
// URL is required on the outbound path.
func ValidateAttachment(caps *ChannelCapabilities, channelType string, att AttachmentInput) error {
	return validateAttachment(caps, channelType, att, true)
}

// ValidateUpload validates an uploaded file before it has a URL (URL is not
// required in this path).
func ValidateUpload(caps *ChannelCapabilities, channelType string, att AttachmentInput) error {
	return validateAttachment(caps, channelType, att, false)
}

func validateAttachment(caps *ChannelCapabilities, channelType string, att AttachmentInput, requireURL bool) error {
	if caps == nil {
		return nil
	}
	attType := NormalizeAttachmentType(att)
	channelName := ChannelDisplayName(channelType)
	name := attachmentDisplayName(att)
	if att.SizeBytes < 0 {
		return &AttachmentError{Message: fmt.Sprintf("%s tem tamanho inválido", name)}
	}
	if requireURL && strings.TrimSpace(att.URL) == "" {
		return &AttachmentError{Message: fmt.Sprintf("%s sem URL não pode ser entregue no canal %s", name, channelName)}
	}
	rule := mediaRuleForType(caps, attType)
	if rule == nil {
		return &AttachmentError{Message: fmt.Sprintf("%s (tipo %q) não é suportado no canal %s", name, attType, channelName)}
	}
	mime := normalizedMime(att.MimeType)
	if mime != "" && len(rule.MimeTypes) > 0 && !mimeInList(rule.MimeTypes, mime) {
		return &AttachmentError{Message: fmt.Sprintf("%s (MIME %q) não é suportado no canal %s", name, att.MimeType, channelName)}
	}
	if rule.MaxSizeBytes > 0 && att.SizeBytes > rule.MaxSizeBytes {
		return &AttachmentError{
			TooLarge: true,
			Message: fmt.Sprintf("%s (%s) excede o limite de %s para %s no canal %s",
				name, formatMB(att.SizeBytes), formatMB(rule.MaxSizeBytes), typeLabelPt(attType), channelName),
		}
	}
	if caps.MaxTotalMediaSize > 0 {
		body := att.BodyBytes
		if channelType == "email" && body == 0 {
			body = DeliveryBodyBytes(channelType, "", "")
		}
		cost := AttachmentBudgetBytes(channelType, att) + body
		if cost > caps.MaxTotalMediaSize {
			return &AttachmentError{
				TooLarge: true,
				Message: fmt.Sprintf("%s (%s) excede o limite total de %s no canal %s",
					name, formatMB(cost), formatMB(caps.MaxTotalMediaSize), channelName),
			}
		}
	}
	return nil
}

// ChannelDisplayName maps a channel type to the name used in user-facing
// validation messages.
func ChannelDisplayName(channelType string) string {
	switch channelType {
	case "whatsapp", "whatsapp_unofficial":
		return "WhatsApp"
	case "whatsapp_official":
		return "WhatsApp Official"
	case "whatsapp_remote":
		return "WhatsApp Bridge"
	case "telegram":
		return "Telegram"
	case "email":
		return "Email"
	case "sms":
		return "SMS"
	case "rcs":
		return "RCS"
	case "facebook":
		return "Facebook"
	case "instagram":
		return "Instagram"
	case "webchat":
		return "Webchat"
	case "teams":
		return "Teams"
	case "slack":
		return "Slack"
	case "mattermost":
		return "Mattermost"
	case "direto":
		return "Direto"
	default:
		return channelType
	}
}

func mediaRuleForType(caps *ChannelCapabilities, attType string) *MediaRule {
	for i := range caps.MediaRules {
		if string(caps.MediaRules[i].Type) == attType {
			return &caps.MediaRules[i]
		}
	}
	return nil
}

func attachmentDisplayName(att AttachmentInput) string {
	if strings.TrimSpace(att.Filename) != "" {
		return fmt.Sprintf("%q", att.Filename)
	}
	return "anexo"
}

func normalizedMime(mime string) string {
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	switch mime {
	case "video/3gp":
		return "video/3gpp"
	case "audio/mp3", "audio/x-mpeg":
		return "audio/mpeg"
	default:
		return mime
	}
}

func mimeInList(allowed []string, mime string) bool {
	for _, a := range allowed {
		if normalizedMime(a) == mime {
			return true
		}
	}
	return false
}

func formatMB(n int64) string {
	const mb = 1 << 20
	if n <= 0 {
		return "0 MB"
	}
	s := strings.Replace(fmt.Sprintf("%.1f", float64(n)/float64(mb)), ".", ",", 1)
	s = strings.TrimSuffix(s, ",0")
	return s + " MB"
}

func typeLabelPt(attType string) string {
	switch attType {
	case "image":
		return "imagens"
	case "video":
		return "vídeos"
	case "audio":
		return "áudios"
	case "document":
		return "documentos"
	case "sticker":
		return "figurinhas"
	default:
		return attType
	}
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./pkg/plugin`
Expected: exit 0.

### Task 24: gRPC mapeia os campos novos de capability

**Depends on:** [4]

**Files:**
- Modify: `pkg/plugin/grpc.go:82-108,210-303`

**Verify:** `go build ./pkg/plugin` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: campos novos de `ChannelCapabilities` (Task 4).
- Produces: `CapabilitiesResponse` com `MediaRules []MediaRule`, `MaxTotalMediaSize int64`, `MediaGroupRules []MediaGroupRule`; mapeamento aditivo servidor→resposta e resposta→cliente.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./pkg/plugin`
Expected: exit 0.

- [ ] **Step 2: Adicionar os campos e o mapeamento**

Em `GRPCServer.GetChannelInfo` (após `caps.MaxMediaSize = ...`):

```go
		caps.MediaRules = info.Capabilities.MediaRules
		caps.MaxTotalMediaSize = info.Capabilities.MaxTotalMediaSize
		caps.MediaGroupRules = info.Capabilities.MediaGroupRules
```

Em `GRPCClient.GetChannelInfo` (após `caps.MaxMediaSize = ...`):

```go
		caps.MediaRules = resp.Capabilities.MediaRules
		caps.MaxTotalMediaSize = resp.Capabilities.MaxTotalMediaSize
		caps.MediaGroupRules = resp.Capabilities.MediaGroupRules
```

Em `CapabilitiesResponse`:

```go
type CapabilitiesResponse struct {
	SupportedContentTypes []string
	SupportsMedia         bool
	SupportsLocation      bool
	SupportsTemplates     bool
	SupportsInteractive   bool
	SupportsReadReceipts  bool
	MaxMessageLength      int32
	MaxMediaSize          int64
	MediaRules            []MediaRule
	MaxTotalMediaSize     int64
	MediaGroupRules       []MediaGroupRule
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./pkg/plugin`
Expected: exit 0.

### Task 25: Repositório grava e lê `position`/`delivery_*`

**Depends on:** [1, 2]

**Files:**
- Modify: `internal/infrastructure/database/message_repo.go:381-445,663-749`

**Verify:** `go build ./internal/infrastructure/database` — Expected: exit 0.

**Nota:** o schema permite `size_bytes NULL` (`postgres.go:360`); as duas leituras fazem `Scan` em `*int64` e preservam `0` para legado NULL.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: campos da Task 1, colunas da Task 2.
- Produces: `CreateAttachment` grava `position`, `delivery_status` (default `pending` quando vazio), `delivery_external_id`, `delivery_error`; `FindAttachmentsByMessage` e `attachAttachments` leem os campos e ordenam por `position, created_at, id`.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/infrastructure/database`
Expected: exit 0.

- [ ] **Step 2: Atualizar as três funções**

`CreateAttachment`:

```go
// CreateAttachment creates a message attachment
func (r *MessageRepository) CreateAttachment(ctx context.Context, attachment *entity.MessageAttachment) error {
	metadata, err := json.Marshal(attachment.Metadata)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal metadata")
	}
	status := attachment.DeliveryStatus
	if status == "" {
		status = "pending"
	}

	query := `
		INSERT INTO message_attachments (
			id, message_id, type, filename, mime_type, size_bytes,
			url, thumbnail_url, metadata, created_at,
			position, delivery_status, delivery_external_id, delivery_error
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	`

	_, err = r.db.Pool.Exec(ctx, query,
		attachment.ID,
		attachment.MessageID,
		attachment.Type,
		nullString(attachment.Filename),
		nullString(attachment.MimeType),
		attachment.SizeBytes,
		attachment.URL,
		nullString(attachment.ThumbnailURL),
		metadata,
		attachment.CreatedAt,
		attachment.Position,
		status,
		nullString(attachment.DeliveryExternalID),
		nullString(attachment.DeliveryError),
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create attachment")
	}

	return nil
}
```

`FindAttachmentsByMessage`:

```go
// FindAttachmentsByMessage finds attachments for a message in persisted order.
func (r *MessageRepository) FindAttachmentsByMessage(ctx context.Context, messageID string) ([]*entity.MessageAttachment, error) {
	query := `
		SELECT id, message_id, type, filename, mime_type, size_bytes,
		       url, thumbnail_url, metadata, created_at,
		       position, delivery_status, delivery_external_id, delivery_error
		FROM message_attachments
		WHERE message_id = $1
		ORDER BY position, created_at, id
	`

	rows, err := r.db.Pool.Query(ctx, query, messageID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query attachments")
	}
	defer rows.Close()

	var attachments []*entity.MessageAttachment
	for rows.Next() {
		var a entity.MessageAttachment
		var metadata []byte
		var sizeBytes *int64
		var filename, mimeType, thumbnailURL, deliveryExternalID, deliveryError *string

		err := rows.Scan(
			&a.ID, &a.MessageID, &a.Type, &filename, &mimeType,
			&sizeBytes, &a.URL, &thumbnailURL, &metadata, &a.CreatedAt,
			&a.Position, &a.DeliveryStatus, &deliveryExternalID, &deliveryError,
		)
		if err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan attachment")
		}

		if sizeBytes != nil {
			a.SizeBytes = *sizeBytes
		}
		if filename != nil {
			a.Filename = *filename
		}
		if mimeType != nil {
			a.MimeType = *mimeType
		}
		if thumbnailURL != nil {
			a.ThumbnailURL = *thumbnailURL
		}
		if deliveryExternalID != nil {
			a.DeliveryExternalID = *deliveryExternalID
		}
		if deliveryError != nil {
			a.DeliveryError = *deliveryError
		}

		if err := json.Unmarshal(metadata, &a.Metadata); err != nil {
			a.Metadata = make(map[string]string)
		}

		attachments = append(attachments, &a)
	}

	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate attachments")
	}

	return attachments, nil
}
```

Em `attachAttachments`, trocar a query/scan:

```go
	query := `
		SELECT id, message_id, type, filename, mime_type, size_bytes,
		       url, thumbnail_url, metadata, created_at,
		       position, delivery_status, delivery_external_id, delivery_error
		FROM message_attachments
		WHERE message_id = ANY($1)
		ORDER BY message_id, position, created_at, id
	`
```

```go
	for rows.Next() {
		var a entity.MessageAttachment
		var metadata []byte
		var sizeBytes *int64
		var filename, mimeType, thumbnailURL, deliveryExternalID, deliveryError *string

		if err := rows.Scan(
			&a.ID, &a.MessageID, &a.Type, &filename, &mimeType,
			&sizeBytes, &a.URL, &thumbnailURL, &metadata, &a.CreatedAt,
			&a.Position, &a.DeliveryStatus, &deliveryExternalID, &deliveryError,
		); err != nil {
			return errors.Wrap(err, errors.ErrCodeInternal, "failed to scan attachment")
		}

		if sizeBytes != nil {
			a.SizeBytes = *sizeBytes
		}
		if filename != nil {
			a.Filename = *filename
		}
		if mimeType != nil {
			a.MimeType = *mimeType
		}
		if thumbnailURL != nil {
			a.ThumbnailURL = *thumbnailURL
		}
		if deliveryExternalID != nil {
			a.DeliveryExternalID = *deliveryExternalID
		}
		if deliveryError != nil {
			a.DeliveryError = *deliveryError
		}
		if err := json.Unmarshal(metadata, &a.Metadata); err != nil {
			a.Metadata = make(map[string]string)
		}

		if m := byID[a.MessageID]; m != nil {
			att := a
			m.Attachments = append(m.Attachments, &att)
		}
	}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/infrastructure/database`
Expected: exit 0.

### Task 26: Repositório — progresso durável por anexo

**Depends on:** [1, 2]

**Files:**
- Create: `internal/infrastructure/database/message_delivery.go`

**Verify:** `go build ./internal/infrastructure/database` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: schema da Task 2, `entity.AttachmentDeliveryProgress` (Task 1) e `*MessageRepository` (`r.db.Pool`).
- Produces: `(*MessageRepository).MarkAttachmentsDelivered(ctx, messageID string, attachmentIDs []string, externalID string) error`; `MarkAttachmentsFailed(ctx, messageID string, attachmentIDs []string, errMsg string) error`; `AttachmentDeliveryProgress(ctx, messageID string) ([]entity.AttachmentDeliveryProgress, error)` (progresso terminal ordenado por `position, created_at, id`, com status, ID externo e erro, incluindo a linha sintética `OutboundPreludeID` lida de `messages.outbound_prelude` antes dos anexos).

- [ ] **Step 1: Registrar o baseline**

Run: `go build ./internal/infrastructure/database`
Expected: exit 0.

- [ ] **Step 2: Criar os métodos de progresso**

```go
package database

import (
	"context"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
)

// MarkAttachmentsDelivered marks the given pending attachments of messageID
// as sent with the provider's id. Idempotent: non-pending rows are untouched.
func (r *MessageRepository) MarkAttachmentsDelivered(ctx context.Context, messageID string, attachmentIDs []string, externalID string) error {
	if len(attachmentIDs) == 1 && attachmentIDs[0] == entity.OutboundPreludeID {
		return r.markOutboundPrelude(ctx, messageID, "sent", externalID, "")
	}
	if len(attachmentIDs) == 0 {
		return nil
	}
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE message_attachments
		SET delivery_status = 'sent',
		    delivery_external_id = NULLIF($3, ''),
		    delivery_error = NULL
		WHERE message_id = $1 AND id = ANY($2) AND delivery_status = 'pending'
	`, messageID, attachmentIDs, externalID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark attachments delivered")
	}
	return nil
}

// MarkAttachmentsFailed marks the given pending attachments as failed with
// errMsg. Idempotent: non-pending rows are untouched.
func (r *MessageRepository) MarkAttachmentsFailed(ctx context.Context, messageID string, attachmentIDs []string, errMsg string) error {
	if len(attachmentIDs) == 1 && attachmentIDs[0] == entity.OutboundPreludeID {
		return r.markOutboundPrelude(ctx, messageID, "failed", "", errMsg)
	}
	if len(attachmentIDs) == 0 {
		return nil
	}
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE message_attachments
		SET delivery_status = 'failed',
		    delivery_error = NULLIF($3, '')
		WHERE message_id = $1 AND id = ANY($2) AND delivery_status = 'pending'
	`, messageID, attachmentIDs, errMsg)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark attachments failed")
	}
	return nil
}

// markOutboundPrelude keeps the first terminal outcome without inserting
// a synthetic row in the public attachments array.
func (r *MessageRepository) markOutboundPrelude(ctx context.Context, messageID, status, externalID, errMsg string) error {
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE messages
		SET outbound_prelude = jsonb_build_object(
			'status', $2::text, 'external_id', $3::text, 'error', $4::text)
		WHERE id = $1 AND outbound_prelude IS NULL
	`, messageID, status, externalID, errMsg)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark outbound prelude")
	}
	return nil
}

// AttachmentDeliveryProgress returns a recorded prelude, then every attachment
// in persisted order with its durable status, provider id and failure reason.
// A redelivery uses it to skip resolved items, keep the original caption owner
// and close the message outcome from the accumulated result.
func (r *MessageRepository) AttachmentDeliveryProgress(ctx context.Context, messageID string) ([]entity.AttachmentDeliveryProgress, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT id, status, external_id, error FROM (
			SELECT id::text AS id, delivery_status AS status,
			       COALESCE(delivery_external_id, '') AS external_id,
			       COALESCE(delivery_error, '') AS error, position, created_at
			FROM message_attachments WHERE message_id = $1
			UNION ALL
			SELECT $2::text, outbound_prelude->>'status',
			       outbound_prelude->>'external_id', outbound_prelude->>'error', -1, NULL
			FROM messages WHERE id = $1 AND outbound_prelude IS NOT NULL
		) AS progress
		ORDER BY position, created_at, id
	`, messageID, entity.OutboundPreludeID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query attachment progress")
	}
	defer rows.Close()

	var out []entity.AttachmentDeliveryProgress
	for rows.Next() {
		var p entity.AttachmentDeliveryProgress
		if err := rows.Scan(&p.ID, &p.Status, &p.ExternalID, &p.Error); err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan attachment progress")
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate attachment progress")
	}
	return out, nil
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/infrastructure/database`
Expected: exit 0.

### Task 27: Dispatcher monta `content.attachments[]` completo

**Depends on:** [8]

**Files:**
- Modify: `internal/infrastructure/webhook/dispatcher.go:525-531,617-643`

**Verify:** `go build ./internal/infrastructure/webhook` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `AttachmentPayload`/`MessageContent` da Task 8.
- Produces: `buildContent` preenche `Attachments` com todos os anexos em ordem (lendo `url`, `type`, `mime_type`, `filename`, `size_bytes`); método `media()` removido.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/infrastructure/webhook`
Expected: exit 0.

- [ ] **Step 2: Substituir `buildContent` e `media()` por `attachments()`**

```go
func buildContent(p eventPayload) MessageContent {
	return MessageContent{
		Text:        p.str("content"),
		Attachments: p.attachments(),
	}
}
```

```go
// attachments extracts the ordered attachment list from the payload's
// "attachments" array (JSON-decoded maps). Entries without url are skipped.
func (p eventPayload) attachments() []AttachmentPayload {
	raw, ok := p["attachments"].([]interface{})
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]AttachmentPayload, 0, len(raw))
	for _, item := range raw {
		first, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		att := eventPayload(first)
		url := att.str("url")
		if url == "" {
			continue
		}
		payload := AttachmentPayload{
			URL:      url,
			Type:     att.str("type"),
			MimeType: att.str("mime_type"),
			Filename: att.str("filename"),
		}
		if size, ok := first["size_bytes"].(float64); ok {
			payload.Size = int64(size)
		}
		out = append(out, payload)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/infrastructure/webhook`
Expected: exit 0.

### Task 28: Telegram sender trata `MediaGroup`

**Depends on:** [6, 13]

**Files:**
- Modify: `internal/adapters/telegram/sender.go:74-160`

**Verify:** `go test ./internal/adapters/telegram -run TestClassifyError -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup` (Task 6), `(*Client).SendMediaGroup` (Task 13).
- Produces: `dispatch` aceita `outbound.MediaGroup` e envia álbum 2–10 via `sendMediaGroup`; caption só no primeiro item; `ProviderMessageID` = primeira mensagem retornada.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/telegram -run TestClassifyError -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o case e `sendMediaGroup`**

Em `dispatch`, após `case outbound.Media:`:

```go
	case outbound.MediaGroup:
		return s.sendMediaGroup(chatID, c)
```

Adicionar:

```go
func (s *telegramSender) sendMediaGroup(chatID int64, group outbound.MediaGroup) (string, error) {
	if len(group.Items) == 0 || len(group.Items) > 10 {
		return "", outbound.Permanentf("telegram media group requires 1-10 items")
	}
	if len(group.Items) == 1 {
		item := group.Items[0]
		item.Caption = group.Caption
		return s.sendMedia(chatID, item)
	}
	media := make([]interface{}, 0, len(group.Items))
	for i, item := range group.Items {
		if item.URL == "" {
			return "", outbound.Permanentf("telegram media requires a URL")
		}
		caption := ""
		if i == 0 {
			caption = group.Caption
		}
		switch item.Type {
		case outbound.MediaImage:
			m := tgbotapi.NewInputMediaPhoto(tgbotapi.FileURL(item.URL))
			m.Caption = caption
			media = append(media, m)
		case outbound.MediaVideo:
			m := tgbotapi.NewInputMediaVideo(tgbotapi.FileURL(item.URL))
			m.Caption = caption
			media = append(media, m)
		case outbound.MediaAudio:
			m := tgbotapi.NewInputMediaAudio(tgbotapi.FileURL(item.URL))
			m.Caption = caption
			media = append(media, m)
		case outbound.MediaDocument:
			m := tgbotapi.NewInputMediaDocument(tgbotapi.FileURL(item.URL))
			m.Caption = caption
			media = append(media, m)
		default:
			return "", outbound.Permanentf("unsupported media type %q", item.Type)
		}
	}
	msgs, err := s.client.SendMediaGroup(chatID, media)
	if err != nil {
		return "", err
	}
	if len(msgs) == 0 {
		return "", outbound.Permanentf("telegram returned no message for media group")
	}
	return strconv.Itoa(msgs[0].MessageID), nil
}
```

`tgbotapi` já está importado em `internal/adapters/telegram/sender.go:10`; não adicionar import duplicado.

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/telegram -run TestClassifyError -v`
Expected: PASS.

### Task 29: E-mail sender trata `MediaGroup`

**Depends on:** [6]

**Files:**
- Modify: `internal/adapters/email/sender.go:78-117,181-189`

**Verify:** `go test ./internal/adapters/email -run TestBuildOutboundEmail -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup` (Task 6), `outbound.FetchMedia`.
- Produces: `buildOutboundEmail` baixa cada item do grupo via `FetchMedia` e anexa todos; item cujo fetch falhe vira link no `TextBody` e, quando houver `HTMLBody`, também em `HTMLBody`; `emailSubjectBody` usa `group.Caption` como corpo.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/email -run TestBuildOutboundEmail -v`
Expected: PASS.

- [ ] **Step 2: Substituir o bloco de mídia e o case de corpo**

Adicionar `"html"` e `"net/url"` aos imports.

Em `buildOutboundEmail` (substituir o `if m, ok := msg.Content.(outbound.Media); ...`):

```go
	attach := func(m outbound.Media) {
		if m.URL == "" {
			return
		}
		data, name, err := outbound.FetchMedia(ctx, m.URL, m.Filename)
		if err == nil && len(data) > 0 {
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
	switch c := msg.Content.(type) {
	case outbound.Media:
		attach(c)
	case outbound.MediaGroup:
		for _, item := range c.Items {
			attach(item)
		}
	}
```

Em `emailSubjectBody`:

```go
	case outbound.Media:
		body = strings.TrimSpace(c.Caption)
	case outbound.MediaGroup:
		body = strings.TrimSpace(c.Caption)
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/email -run TestBuildOutboundEmail -v`
Expected: PASS.

### Task 30: Plugin sender repassa `MediaGroup` completo

**Depends on:** [6]

**Files:**
- Modify: `internal/outbound/plugin_sender.go:117-173`

**Verify:** `go test ./internal/outbound -run TestToPluginMessage -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup` (Task 6).
- Produces: `toPluginMessage` mapeia `MediaGroup` para `plugin.OutboundMessage.Attachments` com todos os itens na ordem, `ContentType` do primeiro item e `Content = Caption`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/outbound -run TestToPluginMessage -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o case `MediaGroup` em `toPluginMessage`**

```go
	case MediaGroup:
		if len(c.Items) == 0 {
			out.ContentType = plugin.ContentTypeText
			break
		}
		first := c.Items[0]
		out.ContentType = plugin.ContentType(first.Type)
		out.Content = c.Caption
		if first.URL != "" {
			out.Metadata["media_url"] = first.URL
		}
		if first.Filename != "" {
			out.Metadata["filename"] = first.Filename
		}
		if first.MimeType != "" {
			out.Metadata["mime_type"] = first.MimeType
		}
		atts := make([]*plugin.Attachment, 0, len(c.Items))
		for _, item := range c.Items {
			if item.URL == "" {
				continue
			}
			atts = append(atts, &plugin.Attachment{
				Type:     string(item.Type),
				URL:      item.URL,
				Filename: item.Filename,
				MimeType: item.MimeType,
			})
		}
		out.Attachments = atts
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/outbound -run TestToPluginMessage -v`
Expected: PASS.

### Task 31: Slack sender trata `MediaGroup`

**Depends on:** [6, 11]

**Files:**
- Modify: `internal/adapters/slack/sender.go:37-108`

**Verify:** `go test ./internal/adapters/slack -run TestRenderText -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup`, `(*Client).UploadFileBytes`, `(*Client).CompleteUploadExternal` (Task 11).
- Produces: `Send` sobe cada item do grupo e chama `CompleteUploadExternal` com todos os `FileRef` e `group.Caption` como comentário; falha cai no fallback de links (`renderText` suporta `MediaGroup`).

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/slack -run TestRenderText -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o caminho de grupo e o fallback**

Em `Send`, após o bloco de `outbound.Media`:

```go
	if group, ok := msg.Content.(outbound.MediaGroup); ok && len(group.Items) > 0 {
		if fileID, err := s.sendMediaGroup(ctx, channel, group); err == nil {
			return &outbound.Receipt{ProviderMessageID: fileID}, nil
		} else {
			logger.Warn("slack: native media group upload failed, falling back to links: " + err.Error())
		}
	}
```

Adicionar:

```go
func (s *slackSender) sendMediaGroup(ctx context.Context, channel string, group outbound.MediaGroup) (string, error) {
	refs := make([]FileRef, 0, len(group.Items))
	for _, item := range group.Items {
		if item.URL == "" {
			return "", outbound.Permanentf("slack: media requires a URL")
		}
		data, filename, err := outbound.FetchMedia(ctx, item.URL, item.Filename)
		if err != nil {
			return "", err
		}
		fileID, err := s.client.UploadFileBytes(ctx, filename, data)
		if err != nil {
			return "", err
		}
		refs = append(refs, FileRef{ID: fileID, Title: filename})
	}
	if err := s.client.CompleteUploadExternal(ctx, channel, refs, group.Caption); err != nil {
		return "", err
	}
	return refs[0].ID, nil
}
```

Em `renderText`, adicionar case:

```go
	case outbound.MediaGroup:
		lines := make([]string, 0, len(c.Items)+1)
		if c.Caption != "" {
			lines = append(lines, c.Caption)
		}
		for _, item := range c.Items {
			if item.URL == "" {
				return "", outbound.Permanentf("slack: media requires a URL")
			}
			lines = append(lines, item.URL)
		}
		if len(lines) == 0 {
			return "", outbound.Permanentf("slack: empty media group")
		}
		return strings.Join(lines, "\n"), nil
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/slack -run TestRenderText -v`
Expected: PASS.

### Task 32: Teams sender trata `MediaGroup`

**Depends on:** [6]

**Files:**
- Modify: `internal/adapters/teams/sender.go:57-95`

**Verify:** `go test ./internal/adapters/teams -run TestBuildOutboundActivity -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup` (Task 6).
- Produces: `buildOutboundActivity` mapeia `MediaGroup` para array `Attachments` na mesma `Activity`, `Text = Caption`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/teams -run TestBuildOutboundActivity -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o case**

```go
	case outbound.MediaGroup:
		if len(c.Items) == 0 {
			return nil, outbound.Permanentf("teams: empty media group")
		}
		activity.Text = c.Caption
		for _, item := range c.Items {
			if item.URL == "" {
				return nil, outbound.Permanentf("teams: media requires a URL")
			}
			activity.Attachments = append(activity.Attachments, Attachment{
				ContentType: mediaContentType(item.Type),
				ContentURL:  item.URL,
				Name:        item.Filename,
			})
		}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/teams -run TestBuildOutboundActivity -v`
Expected: PASS.

### Task 33: Mattermost sender trata `MediaGroup`

**Depends on:** [6]

**Files:**
- Modify: `internal/adapters/mattermost/sender.go:37-112`

**Verify:** `go test ./internal/adapters/mattermost -run TestRenderText -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup`, `(*Client).UploadFile`, `(*Client).CreatePostWithFiles`.
- Produces: `Send` sobe cada arquivo e chama `CreatePostWithFiles` com todos os `file_ids` e `group.Caption`; falha cai no fallback de links (`renderText` suporta `MediaGroup`).

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/mattermost -run TestRenderText -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o caminho de grupo e o fallback**

Em `Send`, após o bloco de `outbound.Media`:

```go
	if group, ok := msg.Content.(outbound.MediaGroup); ok && len(group.Items) > 0 {
		if postID, err := s.sendMediaGroup(ctx, channelID, group); err == nil {
			return &outbound.Receipt{ProviderMessageID: postID}, nil
		} else {
			logger.Warn("mattermost: native media group upload failed, falling back to links: " + err.Error())
		}
	}
```

Adicionar:

```go
func (s *mattermostSender) sendMediaGroup(ctx context.Context, channelID string, group outbound.MediaGroup) (string, error) {
	fileIDs := make([]string, 0, len(group.Items))
	for _, item := range group.Items {
		if item.URL == "" {
			return "", outbound.Permanentf("mattermost: media requires a URL")
		}
		data, filename, err := outbound.FetchMedia(ctx, item.URL, item.Filename)
		if err != nil {
			return "", err
		}
		fileID, err := s.client.UploadFile(ctx, channelID, filename, data)
		if err != nil {
			return "", err
		}
		fileIDs = append(fileIDs, fileID)
	}
	return s.client.CreatePostWithFiles(ctx, channelID, group.Caption, fileIDs)
}
```

Em `renderText`, adicionar case:

```go
	case outbound.MediaGroup:
		lines := make([]string, 0, len(c.Items)+1)
		if c.Caption != "" {
			lines = append(lines, c.Caption)
		}
		for _, item := range c.Items {
			if item.URL == "" {
				return "", outbound.Permanentf("mattermost: media requires a URL")
			}
			lines = append(lines, item.URL)
		}
		if len(lines) == 0 {
			return "", outbound.Permanentf("mattermost: empty media group")
		}
		return strings.Join(lines, "\n"), nil
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/mattermost -run TestRenderText -v`
Expected: PASS.

### Task 34: SMS sender trata `MediaGroup`

**Depends on:** [6, 21]

**Files:**
- Modify: `internal/adapters/sms/sender.go:40-97`

**Verify:** `go test ./internal/adapters/sms -run TestSenderFactory -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup` (Task 6), `isPermanentTwilioError` (Task 21).
- Produces: `Send` classifica rejeição permanente da Twilio como `outbound.Permanent(err)` (não vira retry); `smsBody` retorna `(group.Caption, urls de todos os itens)` para `MediaGroup`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/adapters/sms -run TestSenderFactory -v`
Expected: PASS.

- [ ] **Step 2: Classificar erro do cliente e adicionar `MediaGroup`**

Em `Send`:

```go
	res, err := s.client.SendMessage(msg.To, body, mediaURLs)
	if err != nil {
		if isPermanentTwilioError(err) {
			return nil, outbound.Permanent(err)
		}
		return nil, err
	}
```

Em `smsBody`:

```go
	case outbound.MediaGroup:
		urls := make([]string, 0, len(c.Items))
		for _, item := range c.Items {
			if item.URL != "" {
				urls = append(urls, item.URL)
			}
		}
		return c.Caption, urls
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/sms -run TestSenderFactory -v`
Expected: PASS.

### Task 35: Facebook client com envio de lista de anexos

**Depends on:** [12]

**Files:**
- Modify: `internal/adapters/facebook/client.go:82-112`

**Verify:** `go build ./internal/adapters/facebook` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `meta.MessageContent.Attachments` (Task 12).
- Produces: `(*facebook.Client).SendAttachmentsAs(ctx, recipientID string, attachments []meta.MessageAttachment, messagingType, tag string) (*meta.SendMessageResponse, error)`.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/facebook`
Expected: exit 0.

- [ ] **Step 2: Adicionar o método**

```go
// SendAttachmentsAs envia vários anexos na mesma mensagem do Messenger.
func (c *Client) SendAttachmentsAs(ctx context.Context, recipientID string, attachments []meta.MessageAttachment, messagingType, tag string) (*meta.SendMessageResponse, error) {
	msg := &meta.OutboundMessage{
		Recipient:     meta.MessageRecipient{ID: recipientID},
		MessagingType: defaultMessagingType(messagingType),
		Tag:           tag,
		Message: meta.MessageContent{
			Attachments: attachments,
		},
	}

	return c.api.SendMessage(ctx, c.config.PageID, msg)
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/facebook`
Expected: exit 0.

### Task 36: Instagram client com envio de lista de anexos

**Depends on:** [12]

**Files:**
- Modify: `internal/adapters/instagram/client.go:60-105`

**Verify:** `go build ./internal/adapters/instagram` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `meta.MessageContent.Attachments` (Task 12).
- Produces: `(*instagram.Client).SendAttachmentsAs(ctx, recipientID string, attachments []meta.MessageAttachment, messagingType, tag string) (*meta.SendMessageResponse, error)`.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/instagram`
Expected: exit 0.

- [ ] **Step 2: Adicionar o método**

```go
// SendAttachmentsAs envia vários anexos na mesma mensagem do Instagram DM.
func (c *Client) SendAttachmentsAs(ctx context.Context, recipientID string, attachments []meta.MessageAttachment, messagingType, tag string) (*meta.SendMessageResponse, error) {
	msg := &meta.OutboundMessage{
		Recipient:     meta.MessageRecipient{ID: recipientID},
		MessagingType: defaultMessagingType(messagingType),
		Tag:           tag,
		Message: meta.MessageContent{
			Attachments: attachments,
		},
	}
	return c.api.SendInstagramMessage(ctx, c.config.InstagramID, msg)
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/instagram`
Expected: exit 0.

### Task 37: SDK Go — `DirectSendInput` com anexos

**Depends on:** [14]

**Files:**
- Modify: `sdks/go/types/message_send.go:17-24`

**Verify:** `go -C sdks/go build ./...` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `types.AttachmentInput` (Task 14).
- Produces: `DirectSendInput.Attachments []AttachmentInput \`json:"attachments,omitempty"\``.

- [ ] **Step 1: Rodar o baseline**

Run: `go -C sdks/go build ./...`
Expected: exit 0.

- [ ] **Step 2: Adicionar o campo**

```go
type DirectSendInput struct {
	ChannelID string `json:"channel_id"`
	To        string `json:"to"`
	// ContentType is currently restricted to "text" (the default when empty).
	ContentType string            `json:"content_type,omitempty"`
	Text        string            `json:"text,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	Attachments []AttachmentInput `json:"attachments,omitempty"`
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go -C sdks/go build ./...`
Expected: exit 0.

### Task 38: Normalizador preenche `Position` e `ID`

**Depends on:** [1, 5]

**Files:**
- Modify: `internal/application/service/message_normalizer.go:106-135,181-209`

**Verify:** `go test ./internal/application/service -run TestMessageNormalizer -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.MessageAttachment.Position` (Task 1), `nats.AttachmentData.ID` (Task 5).
- Produces: `normalizeAttachments` atribui `Position = index`; `ToOutbound` preenche `nats.AttachmentData.ID` com `att.ID`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/application/service -run TestMessageNormalizer -v`
Expected: PASS.

- [ ] **Step 2: Atualizar os dois laços**

Em `ToOutbound`:

```go
	attachments := make([]nats.AttachmentData, 0, len(msg.Attachments))
	for _, att := range msg.Attachments {
		attachments = append(attachments, nats.AttachmentData{
			ID:           att.ID,
			Type:         att.Type,
			URL:          att.URL,
			Filename:     att.Filename,
			MimeType:     att.MimeType,
			SizeBytes:    att.SizeBytes,
			ThumbnailURL: att.ThumbnailURL,
			Metadata:     att.Metadata,
		})
	}
```

Em `normalizeAttachments`:

```go
	result := make([]*entity.MessageAttachment, 0, len(attachments))
	for i, att := range attachments {
		attachment := &entity.MessageAttachment{
			ID:           uuid.New().String(),
			Type:         att.Type,
			Filename:     att.Filename,
			MimeType:     att.MimeType,
			SizeBytes:    att.SizeBytes,
			URL:            att.URL,
			ThumbnailURL:   att.ThumbnailURL,
			Metadata:       att.Metadata,
			Position:       i,
			DeliveryStatus: "pending",
			CreatedAt:      time.Now(),
		}

		if attachment.Metadata == nil {
			attachment.Metadata = make(map[string]string)
		}

		result = append(result, attachment)
	}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/application/service -run TestMessageNormalizer -v`
Expected: PASS.

### Task 39: Testes do envelope com `attachments[]` ordenado

**Depends on:** [8]

**Files:**
- Modify: `internal/infrastructure/webhook/envelope_test.go:52-95`

**Verify:** `go test ./internal/infrastructure/webhook -run TestInboundEnvelope -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `AttachmentPayload`, `MessageContent.Attachments` (Task 8).
- Produces: substitui `TestInboundEnvelopeWithMedia` por um teste que valida `content.attachments[]` ordenado, com `type`/`mimeType`/`size`, e ausência de `content.media`.

- [ ] **Step 1: Substituir o teste antigo de mídia e cobrir omissão**

```go
func TestInboundEnvelopeWithAttachments(t *testing.T) {
	env := &Envelope{
		ID:        "evt_456",
		Type:      TypeMessageReceived,
		Timestamp: fixedTime,
		TenantID:  "tenant_abc",
		Data: InboundData{
			Message: InboundMessagePayload{
				ID:          "msg_2",
				Direction:   "inbound",
				ContentType: "image",
				Content: MessageContent{
					Text: "look",
					Attachments: []AttachmentPayload{
						{URL: "https://cdn/x.jpg", Type: "image", MimeType: "image/jpeg", Filename: "x.jpg", Size: 1024},
						{URL: "https://cdn/y.pdf", Type: "document", MimeType: "application/pdf", Filename: "y.pdf"},
					},
				},
				SenderType: "contact",
			},
			ConversationID: "conv_2",
			ContactID:      "contact_2",
			ChannelID:      "ch_2",
			ChannelType:    "teams",
		},
	}

	got, err := MarshalEnvelope(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	content := decoded["data"].(map[string]interface{})["message"].(map[string]interface{})["content"].(map[string]interface{})
	if _, ok := content["media"]; ok {
		t.Fatal("content.media must not exist in linktor-channel-v1")
	}
	atts, ok := content["attachments"].([]interface{})
	if !ok || len(atts) != 2 {
		t.Fatalf("attachments = %#v", content["attachments"])
	}
	first := atts[0].(map[string]interface{})
	second := atts[1].(map[string]interface{})
	if first["url"] != "https://cdn/x.jpg" || first["type"] != "image" || first["mimeType"] != "image/jpeg" || first["size"] != float64(1024) {
		t.Errorf("unexpected first attachment: %v", first)
	}
	if second["url"] != "https://cdn/y.pdf" || second["type"] != "document" || second["mimeType"] != "application/pdf" {
		t.Errorf("unexpected second attachment: %v", second)
	}
}

func TestInboundEnvelopeWithoutAttachmentsOmitsAttachments(t *testing.T) {
	env := &Envelope{
		ID: "evt_457", Type: TypeMessageReceived, Timestamp: fixedTime, TenantID: "tenant_abc",
		Data: InboundData{
			Message: InboundMessagePayload{
				ID: "msg_3", Direction: "inbound", ContentType: "text",
				Content: MessageContent{Text: "oi"}, SenderType: "contact",
			},
			ConversationID: "conv_3", ContactID: "contact_3", ChannelID: "ch_3", ChannelType: "slack",
		},
	}
	got, err := MarshalEnvelope(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	content := decoded["data"].(map[string]interface{})["message"].(map[string]interface{})["content"].(map[string]interface{})
	if _, ok := content["attachments"]; ok {
		t.Fatal("attachments must be omitted when empty")
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/infrastructure/webhook -run TestInboundEnvelope -v`
Expected: PASS.

### Task 40: Teste e2e admin — toast de limite preserva rascunho e edição em voo

**Depends on:** [18]

**Files:**
- Create: `web/admin/e2e/attachments.spec.ts`

**Verify:** executar o bloco PowerShell do Step 2 a partir da raiz — Expected: PASS (servidor e artefatos fora da worktree).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Composer` que limpa somente o conteúdo submetido (Task 18), toast global `error.message`, rotas de upload/envio mockadas.
- Produces: spec Playwright cobrindo rejeição com mensagem de limite (fixture com tamanho que justifica 5 MiB) + rascunho/anexo preservados, e resposta atrasada de sucesso preservando edição feita durante o envio.

- [ ] **Step 1: Escrever o spec**

```ts
import { test, expect, type Page } from '@playwright/test'
import { setupAuth } from './helpers'

const conv = {
  id: 'conv-1',
  channel_id: 'ch-1',
  contact_id: 'contact-1',
  status: 'open',
  priority: 'normal',
  unread_count: 0,
  created_at: '2026-12-17T10:00:00Z',
  updated_at: '2026-12-17T12:00:00Z',
  last_message_at: '2026-12-17T12:00:00Z',
  contact: { id: 'contact-1', name: 'Cliente Limite', phone: '+5511999999999' },
  channel: { id: 'ch-1', type: 'whatsapp_official' },
}

const limitMessage =
  '"foto.png" (7,2 MB) excede o limite de 5 MB para imagens no canal WhatsApp Official'

function latch() {
  let open!: () => void
  const ready = new Promise<void>((resolve) => { open = resolve })
  return { ready, open }
}

type SendMode = 'reject' | { intercepted: () => void; release: Promise<void> }

async function mockConversation(page: Page, sendMode: SendMode) {
  await page.route('**/api/v1/conversations**', async (route) => {
    const url = route.request().url()
    const method = route.request().method()
    if (url.includes('/attachments') && method === 'POST') {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          success: true,
          data: {
            url: 'https://cdn.example/foto.png',
            type: 'image',
            filename: 'foto.png',
            mime_type: 'image/png',
            size_bytes: 7549747, // ~7,2 MiB: justifica a mensagem de 5 MB
          },
        }),
      })
      return
    }
    if (url.includes('/messages') && method === 'POST') {
      if (sendMode !== 'reject') {
        sendMode.intercepted()
        await sendMode.release
        await route.fulfill({
          status: 201,
          contentType: 'application/json',
          body: JSON.stringify({
            success: true,
            data: {
              id: 'msg-new',
              conversation_id: 'conv-1',
              sender_type: 'user',
              content_type: 'image',
              content: 'primeira',
              status: 'pending',
              attachments: [
                {
                  id: 'att-1',
                  message_id: 'msg-new',
                  type: 'image',
                  url: 'https://cdn.example/foto.png',
                  filename: 'foto.png',
                  mime_type: 'image/png',
                  size_bytes: 7549747,
                  position: 0,
                  delivery_status: 'pending',
                  created_at: '2026-12-17T12:00:00Z',
                },
              ],
              created_at: '2026-12-17T12:00:00Z',
            },
          }),
        })
        return
      }
      await route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({
          success: false,
          error: { code: 'VALIDATION_ERROR', message: limitMessage },
        }),
      })
      return
    }
    if (url.includes('/messages')) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: [] }),
      })
      return
    }
    if (/\/conversations\/conv-1(\?|$)/.test(url)) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: conv }),
      })
      return
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ success: true, data: [conv] }),
    })
  })
  await page.route('**/api/v1/conversations/conv-1/escalation-context', async (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ success: true, data: {} }) })
  )
  await page.route('**/api/v1/users**', async (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ success: true, data: [] }) })
  )
  await page.route('**/api/v1/channels**', async (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ success: true, data: [] }) })
  )
}

test.describe('Attachment limit feedback in chat composer', () => {
  test('shows the API limit message and keeps the draft and attachment', async ({ page }) => {
    await setupAuth(page, 'admin')
    await mockConversation(page, 'reject')

    await page.goto('/conversations')
    await page.getByRole('button').filter({ hasText: 'Cliente Limite' }).first().click()

    await page.locator('input[type="file"]').setInputFiles({
      name: 'foto.png',
      mimeType: 'image/png',
      buffer: Buffer.from('fake-image-bytes'),
    })
    await expect(page.getByText('foto.png')).toBeVisible()

    const input = page.getByPlaceholder('Type a message...')
    await input.fill('minha legenda')
    await page.locator('form button[type="submit"]').click()

    await expect(page.getByText(limitMessage).last()).toBeVisible()
    await expect(input).toHaveValue('minha legenda')
    await expect(page.getByText('foto.png')).toBeVisible()
  })

  test('preserves editor changes made while a delayed send is in flight', async ({ page }) => {
    await setupAuth(page, 'admin')
    const intercepted = latch()
    const release = latch()
    await mockConversation(page, { intercepted: intercepted.open, release: release.ready })

    await page.goto('/conversations')
    await page.getByRole('button').filter({ hasText: 'Cliente Limite' }).first().click()

    await page.locator('input[type="file"]').setInputFiles({
      name: 'foto.png',
      mimeType: 'image/png',
      buffer: Buffer.from('fake-image-bytes'),
    })
    await expect(page.getByText('foto.png')).toBeVisible()

    const input = page.getByPlaceholder('Type a message...')
    await input.fill('primeira')
    const responsePromise = page.waitForResponse(
      (response) => response.url().includes('/messages') && response.request().method() === 'POST'
    )
    try {
      await page.locator('form button[type="submit"]').click()
      await intercepted.ready
      await input.fill('segunda')
    } finally {
      release.open()
    }
    await responsePromise

    await expect(input).toHaveValue('segunda', { timeout: 5000 })
    await expect(page.getByText('foto.png')).toHaveCount(0)
  })
})
```

- [ ] **Step 2: Rodar a verificação**

Rodar da raiz com a porta 3000 livre; `CI` impede reutilizar outro servidor. A cópia inclui o spec ainda não commitado e instala dependências só no temporário.

```powershell
$copy = Join-Path $env:TEMP ("linktor-playwright-" + [guid]::NewGuid())
$previousCI = $env:CI
try {
    robocopy (Join-Path $PWD 'web\admin') $copy /E /XD node_modules .next playwright-report test-results .git /NFL /NDL /NJH /NJS
    if ($LASTEXITCODE -ge 8) { throw "robocopy falhou: $LASTEXITCODE" }
    Push-Location $copy
    try {
        $env:CI = '1'
        npm ci
        if ($LASTEXITCODE) { throw 'npm ci falhou' }
        npx playwright test e2e/attachments.spec.ts --reporter=line --output (Join-Path $copy 'results')
        if ($LASTEXITCODE) { throw 'Playwright falhou' }
    } finally {
        Pop-Location
    }
} finally {
    $env:CI = $previousCI
    Remove-Item -LiteralPath $copy -Recurse -Force -ErrorAction SilentlyContinue
}
```
Expected: PASS.

### Task 41: Teste do progresso do consumer em entrega lenta

**Depends on:** [20]

**Files:**
- Create: `internal/infrastructure/nats/consumer_progress_test.go`

**Verify:** `go test -race ./internal/infrastructure/nats -run 'TestRunWithInProgress|TestKeepAliveInterval|TestOutboundFetchSize' -v` — Expected: PASS (toolchain C do Go race detector disponível).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `runWithInProgress`, `keepAliveInterval` (Task 20).
- Produces: teste com `jetstream.Msg` fake (embed da interface) provando que o handler lento recebe `InProgress()` e que erro do handler propaga sem esperar o intervalo.

- [ ] **Step 1: Criar o teste**

```go
package nats

import (
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

type fakeProgressMsg struct {
	jetstream.Msg
	beat chan struct{}
}

func (f *fakeProgressMsg) InProgress() error {
	select {
	case f.beat <- struct{}{}:
	default:
	}
	return nil
}

func TestRunWithInProgressSignalsDuringSlowHandler(t *testing.T) {
	msg := &fakeProgressMsg{beat: make(chan struct{}, 1)}
	err := runWithInProgress(msg, 5*time.Millisecond, func() error {
		select {
		case <-msg.beat:
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("handler não recebeu InProgress")
		}
	})
	if err != nil {
		t.Fatalf("runWithInProgress: %v", err)
	}
}

func TestOutboundFetchSize(t *testing.T) {
	if got := outboundFetchSize(ConsumerConfig{outbound: true}); got != 1 {
		t.Fatalf("outbound fetch = %d, want 1", got)
	}
	if got := outboundFetchSize(ConsumerConfig{}); got != 10 {
		t.Fatalf("other fetch = %d, want 10", got)
	}
}

func TestRunWithInProgressPropagatesHandlerError(t *testing.T) {
	msg := &fakeProgressMsg{}
	want := errors.New("handler falhou")
	err := runWithInProgress(msg, time.Hour, func() error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func TestKeepAliveInterval(t *testing.T) {
	if got := keepAliveInterval(60 * time.Second); got != 20*time.Second {
		t.Fatalf("interval = %v, want 20s", got)
	}
	if got := keepAliveInterval(0); got != 0 {
		t.Fatalf("interval(0) = %v, want 0", got)
	}
	if got := keepAliveInterval(2 * time.Second); got <= 0 {
		t.Fatalf("interval = %v, want > 0", got)
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test -race ./internal/infrastructure/nats -run 'TestRunWithInProgress|TestKeepAliveInterval|TestOutboundFetchSize' -v`
Expected: PASS.

### Task 42: Docs — `api/receber-eventos.md` com `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/api/receber-eventos.md:175-220`

**Verify:** `Select-String -Path web\docs\docs\api\receber-eventos.md -Pattern 'content\.attachments'` — Expected: linha encontrada; `Select-String -Path web\docs\docs\api\receber-eventos.md -Pattern 'content\.media'` só pode aparecer em nota de migração.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]` (Task 8) e nota de migração (Task 19).
- Produces: tabela de campos e exemplo de mensagem com mídia usando `attachments[]` ordenado.

- [ ] **Step 1: Atualizar tabela, exemplo e nota**

Linha da tabela:

```markdown
| `message.content.attachments` | Lista ordenada de anexos (`position`), cada um com `url`, `type`, `mimeType`, `filename`, `size`. Omitido quando não há anexos |
```

Substituir o exemplo/bloco de "Mensagem com mídia" por:

```json
{
  "message": {
    "id": "3c9a4b1d-0e2f-4a6b-8c7d-5e4f3a2b1c0d",
    "direction": "inbound",
    "contentType": "image",
    "content": {
      "text": "Segue o comprovante",
      "attachments": [
        {
          "url": "https://linktor.suaempresa.com/api/v1/media/inbound/whatsapp_official/CHANNEL_ID/7f3b2a.jpg",
          "type": "image",
          "mimeType": "image/jpeg",
          "filename": "comprovante.jpg",
          "size": 184213
        }
      ]
    },
    "senderId": "+5511999999999",
    "senderType": "contact"
  }
}
```

Adicionar após o exemplo:

```markdown
> **Migração:** o campo único `content.media` foi removido; consumidores devem
> ler `content.attachments[]` na ordem recebida (veja
> [a nota de migração](../../../../docs/migrations/2026-12-17-webhook-content-attachments.md)).
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\api\receber-eventos.md -Pattern 'content\.attachments'`
Expected: linha encontrada.

### Task 43: Docs — `api/midia.md` aponta para `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/api/midia.md:70-82`

**Verify:** `Select-String -Path web\docs\docs\api\midia.md -Pattern 'content\.attachments\[\]\.url'` — Expected: pelo menos 2 linhas encontradas.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: referências de download e tabela de URLs atualizadas.

- [ ] **Step 1: Substituir as referências**

Na tabela "Onde aparecem URLs de mídia":

```markdown
| Webhook de saída (`data.message.content.attachments[].url`) | **Não** — é a referência durável, sem `exp`/`sig` |
```

Em "Baixar a mídia recebida":

```markdown
Ao receber um `message.received` com `data.message.content.attachments[].url` (veja
[Receber eventos](receber-eventos.md)), há dois caminhos:
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\api\midia.md -Pattern 'content\.attachments\[\]\.url'`
Expected: 2 linhas encontradas.

### Task 44: Docs — guia `canais/direto.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/direto.md:884-892`

**Verify:** `Select-String -Path web\docs\docs\canais\direto.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: tabela do webhook Direto atualizada (o payload de entrada do provedor com `"media"` permanece intocado).

- [ ] **Step 1: Substituir a linha da tabela**

```markdown
| `data.message.content.attachments[]` | Lista ordenada de anexos: `url`, `type`, `mimeType`, `filename`, `size` |
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\direto.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 45: Docs — guia `canais/email.md` com lista completa de anexos

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/email.md:855-880`

**Verify:** `Select-String -Path web\docs\docs\canais\email.md -Pattern 'content\.attachments\[\]'` — Expected: linhas encontradas; sem "apenas o primeiro anexo".

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: exemplo JSON e bullet atualizados para todos os anexos ordenados.

- [ ] **Step 1: Atualizar exemplo e descrição**

Trocar `"media": { ... }` do exemplo por:

```json
        "attachments": [
          {
            "url": "https://linktor.suaempresa.com/media/comprovante.pdf",
            "type": "document",
            "mimeType": "application/pdf",
            "filename": "comprovante.pdf",
            "size": 48211
          }
        ]
```

Trocar o bullet:

```markdown
- O evento traz todos os anexos em `content.attachments[]`, na ordem persistida. A forma da URL depende do
  armazenamento do servidor.
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\email.md -Pattern 'content\.attachments\[\]'`
Expected: linhas encontradas.

### Task 46: Docs — guia `canais/facebook.md` com todos os anexos

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/facebook.md:766-770`

**Verify:** `Select-String -Path web\docs\docs\canais\facebook.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: bullet atualizado sem "só o primeiro anexo".

- [ ] **Step 1: Substituir o bullet**

```markdown
- Mídia chega em `content.attachments[]`, com a URL de cada anexo apontando para o endereço da Meta; todos os anexos são entregues na ordem recebida.
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\facebook.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 47: Docs — guia `canais/instagram.md` com todos os anexos

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/instagram.md:781-785`

**Verify:** `Select-String -Path web\docs\docs\canais\instagram.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: bullet atualizado sem "só o primeiro anexo".

- [ ] **Step 1: Substituir o bullet**

```markdown
- Mídia chega em `content.attachments[]`, com a URL de cada anexo apontando para o endereço da Meta; todos os anexos são entregues na ordem recebida.
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\instagram.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 48: Docs — guia `canais/mattermost.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/mattermost.md:774-778`

**Verify:** `Select-String -Path web\docs\docs\canais\mattermost.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: tabela do webhook Mattermost atualizada com lista completa.

- [ ] **Step 1: Substituir a linha da tabela**

```markdown
| `data.message.content.attachments[]` | Presente quando há arquivos **e** o Linktor conseguiu hospedá-los: lista ordenada com `url`, `type`, `mimeType`, `filename`, `size` |
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\mattermost.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 49: Docs — guia `canais/rcs.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/rcs.md:671-677`

**Verify:** `Select-String -Path web\docs\docs\canais\rcs.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: bullet de mídia RCS atualizado.

- [ ] **Step 1: Substituir o bullet**

```markdown
- Mídia recebida (Zenvia) vem em `content.attachments[]`, com `contentType` `image`, `video`, `audio` ou `document`
  conforme o MIME; o Linktor baixa o arquivo e o re-hospeda no armazenamento do servidor.
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\rcs.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 50: Docs — guia `canais/slack.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/slack.md:775-779`

**Verify:** `Select-String -Path web\docs\docs\canais\slack.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: tabela do webhook Slack atualizada com lista completa.

- [ ] **Step 1: Substituir a linha da tabela**

```markdown
| `data.message.content.attachments[]` | Presente quando há arquivos: lista ordenada com `url`, `type`, `mimeType`, `filename`, `size` |
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\slack.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 51: Docs — guia `canais/sms.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/sms.md:655-674`

**Verify:** `Select-String -Path web\docs\docs\canais\sms.md -Pattern 'content\.attachments\[\]'` — Expected: linhas encontradas.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: bullets de MMS atualizados (todas as mídias em `content.attachments[]`).

- [ ] **Step 1: Atualizar os dois bullets**

```markdown
- Num MMS, `contentType` é `image` e `content.attachments[]` lista todas as mídias recebidas, na ordem. As mídias da
  Twilio ficam atrás de autenticação; o Linktor as baixa com o Account SID e o Auth Token e as
  re-hospeda no armazenamento do servidor.
```

```markdown
- **MMS recebido vira `image`**, qualquer que seja o tipo real do arquivo; o MIME verdadeiro vai em
  `content.attachments[].mimeType`.
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\sms.md -Pattern 'content\.attachments\[\]'`
Expected: linhas encontradas.

### Task 52: Docs — guia `canais/teams.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/teams.md:846-850`

**Verify:** `Select-String -Path web\docs\docs\canais\teams.md -Pattern 'content\.attachments\[\]'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: tabela do webhook Teams atualizada.

- [ ] **Step 1: Substituir a linha da tabela**

```markdown
| `data.message.content.attachments[]` | Presente quando há anexos: lista ordenada com `url`, `type`, `mimeType`, `filename` |
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\teams.md -Pattern 'content\.attachments\[\]'`
Expected: linha encontrada.

### Task 53: Docs — guia `canais/telegram.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/telegram.md:669-730`

**Verify:** `Select-String -Path web\docs\docs\canais\telegram.md -Pattern 'content\.attachments\[\]'` — Expected: linhas encontradas; `content.media` ausente.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: as três referências ao contrato antigo atualizadas.

- [ ] **Step 1: Substituir as três referências**

```markdown
- Em mensagens com mídia, `content.attachments[]` traz `url`, `type`, `mimeType`, `filename` e `size` por anexo. O Telegram
  entrega apenas um `file_id`; o Linktor baixa o arquivo (`getFile`) e o grava no armazenamento de
  mídia do servidor, e é essa URL que chega no evento.
```

```markdown
  download de um arquivo recebido falha, `content.attachments[].url` traz só o `file_id` do Telegram, não uma
  URL.
```

```markdown
| Mídia recebida com `content.attachments[].url` que não é uma URL | Arquivo acima do limite de download da Bot API ou armazenamento de mídia indisponível | Verifique o armazenamento em [Observabilidade](../painel/observabilidade.md) e o tamanho do arquivo. |
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\telegram.md -Pattern 'content\.attachments\[\]'`
Expected: linhas encontradas.

### Task 54: Docs — guia `canais/voz.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/voz.md:475-487`

**Verify:** `Select-String -Path web\docs\docs\canais\voz.md -Pattern 'content\.attachments\[\]|"attachments"'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: exemplo de `message.received` de voz atualizado.

- [ ] **Step 1: Trocar `"media": {...}` do exemplo por lista**

```json
      "content": {
        "text": "Voice recording",
        "attachments": [
          {
            "url": "https://linktor.suaempresa.com/media/recado.mp3",
            "type": "audio",
            "mimeType": "audio/mpeg"
          }
        ]
      },
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\voz.md -Pattern '"attachments"'`
Expected: linha encontrada.

### Task 55: Docs — guia `canais/webchat.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/webchat.md:885-900`

**Verify:** `Select-String -Path web\docs\docs\canais\webchat.md -Pattern '"attachments"'` — Expected: linha encontrada.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: exemplo de `message.received` do Webchat atualizado.

- [ ] **Step 1: Trocar `"media": {...}` do exemplo por lista**

```json
      "content": {
        "attachments": [
          {
            "url": "https://linktor.suaempresa.com/media/webchat/CHANNEL_ID/3f6c0a52.jpg",
            "type": "image",
            "mimeType": "image/jpeg",
            "filename": "foto.jpg",
            "size": 184320
          }
        ]
      },
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\webchat.md -Pattern '"attachments"'`
Expected: linha encontrada.

### Task 56: Docs — guia `canais/whatsapp-oficial.md` usa `content.attachments[]`

**Depends on:** [8, 19]

**Files:**
- Modify: `web/docs/docs/canais/whatsapp-oficial.md:836-840,924-928`

**Verify:** `Select-String -Path web\docs\docs\canais\whatsapp-oficial.md -Pattern 'content\.attachments\[\]'` — Expected: linhas encontradas; `content.media` ausente.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato `content.attachments[]`.
- Produces: referências de entrada e exemplo de webhook atualizados.

- [ ] **Step 1: Substituir as duas referências**

```markdown
URL utilizável em `content.attachments[].url`.
```

```markdown
Mídia chega em `data.message.content.attachments[]` (lista ordenada; cada item com `url`, `type`, `mimeType`, `filename`, `size`).
```

- [ ] **Step 2: Rodar a verificação**

Run: `Select-String -Path web\docs\docs\canais\whatsapp-oficial.md -Pattern 'content\.attachments\[\]'`
Expected: linhas encontradas.

## Phase 3: Testes de capability/planner/contratos, validação síncrona e adoção de capabilities nos adapters

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 33 tasks, one subagent each, dispatched as they become available.

### Task 57: Teste de integração do backfill da migration

**Depends on:** [2, 25]

**Files:**
- Create: `internal/infrastructure/database/migrations_00021_integration_test.go`

**Verify:** `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run TestMigration00021_BackfillsPositionDeterministically -v` — Expected: PASS (banco descartável pré-criado).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `testDBConfig`, `seedConversation`, `migrationsFS`, `baselineMigration`; `NewMessageRepository`/`FindAttachmentsByMessage` (Task 25).
- Produces: teste que aplica baseline..00020, insere anexos legados com empate de `created_at` e `size_bytes NULL`, aplica 00021 e **lê os legados pelo repositório**, validando `position` determinístico, `delivery_status='pending'` e `SizeBytes == 0`.

- [ ] **Step 1: Escrever o teste**

```go
//go:build integration

package database

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func newGooseProvider(t *testing.T, db *PostgresDB) *goose.Provider {
	t.Helper()
	sqlDB, err := sql.Open("pgx", db.dsn)
	if err != nil {
		t.Fatalf("open sql.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatalf("migrations fs: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub,
		goose.WithGoMigrations(baselineMigration()))
	if err != nil {
		t.Fatalf("goose provider: %v", err)
	}
	return provider
}

func TestMigration00021_BackfillsPositionDeterministically(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if _, err := db.Pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}

	provider := newGooseProvider(t, db)
	if _, err := provider.UpTo(ctx, 20); err != nil {
		t.Fatalf("up to 20: %v", err)
	}

	convID := seedConversation(t, ctx, db)
	msgID := uuid.New().String()
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO messages (id, conversation_id, sender_type, content_type, content, status, created_at)
		 VALUES ($1, $2, 'contact', 'image', '', 'delivered', $3)`,
		msgID, convID, time.Now().UTC()); err != nil {
		t.Fatalf("seed message: %v", err)
	}

	base := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	tie := base.Add(time.Minute)
	legacy := []struct {
		id string
		at time.Time
	}{
		{"00000000-0000-0000-0000-000000000002", tie},         // 0 (tie, menor id)
		{"00000000-0000-0000-0000-000000000003", tie},         // 1 (tie)
		{"00000000-0000-0000-0000-000000000001", base.Add(time.Hour)}, // 2 (created_at maior)
	}
	for _, row := range legacy {
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO message_attachments (id, message_id, type, url, created_at)
			 VALUES ($1, $2, 'image', 'https://cdn.example/x.png', $3)`,
			row.id, msgID, row.at); err != nil {
			t.Fatalf("seed legacy attachment: %v", err)
		}
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("apply 00021: %v", err)
	}

	// Legados são lidos pelo repositório (size_bytes NULL vira 0; ordem por
	// position/created_at/id).
	repo := NewMessageRepository(db)
	got, err := repo.FindAttachmentsByMessage(ctx, msgID)
	if err != nil {
		t.Fatalf("find legacy attachments via repo: %v", err)
	}

	wantIDs := []string{
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000001",
	}
	if len(got) != len(wantIDs) {
		t.Fatalf("got %d rows, want %d", len(got), len(wantIDs))
	}
	for i := range wantIDs {
		a := got[i]
		if a.ID != wantIDs[i] || a.Position != i || a.DeliveryStatus != "pending" {
			t.Fatalf("row %d = (id=%s pos=%d status=%s), want (%s,%d,pending)",
				i, a.ID, a.Position, a.DeliveryStatus, wantIDs[i], i)
		}
		if a.SizeBytes != 0 {
			t.Fatalf("legacy NULL size_bytes must scan as 0, got %d", a.SizeBytes)
		}
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run TestMigration00021_BackfillsPositionDeterministically -v`
Expected: PASS (o teste executa `DROP SCHEMA public CASCADE`; use banco descartável).

### Task 58: Testes que fixam a tabela de capabilities

**Depends on:** [4, 22]

**Files:**
- Create: `pkg/plugin/capabilities_test.go`

**Verify:** `go test ./pkg/plugin -run 'TestCapabilitiesFor|TestBridgeCapabilitiesKnownButOutsideStaticTable' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CapabilitiesFor` (Task 22), `MediaRule`/`MediaGroupRule` (Task 4).
- Produces: testes que fixam limites por arquivo, anexos por entrega, total por entrega, regras de agrupamento e canais desconhecidos.

- [ ] **Step 1: Escrever os testes**

```go
package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCapabilitiesFor_CoversAllTableChannels(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		channel        string
		maxAttachments int
		maxTotal       int64
		groupRules     int
		maxMedia       int64
	}{
		{"whatsapp", 1, 0, 0, 64 * mib},
		{"whatsapp_unofficial", 1, 0, 0, 64 * mib},
		{"whatsapp_official", 1, 0, 0, 64 * mib},
		{"telegram", 1, 0, 3, 20 * mib},
		{"email", 10, 25 * mib, 0, 18 * mib},
		{"sms", 10, 5 * mib, 0, 5 * mib},
		{"rcs", 1, 64 * mib, 0, 64 * mib},
		{"facebook", 1, 0, 1, 25 * mib},
		{"instagram", 1, 0, 1, 25 * mib},
		{"webchat", 5, 0, 0, 10 * mib},
		{"teams", 10, 0, 0, 64 * mib},
		{"slack", 10, 0, 0, 64 * mib},
		{"mattermost", 10, 0, 0, 64 * mib},
		{"direto", 1, 0, 0, 25 * mib},
	}
	for _, tc := range cases {
		t.Run(tc.channel, func(t *testing.T) {
			caps := CapabilitiesFor(tc.channel)
			require.NotNil(t, caps)
			assert.Equal(t, tc.maxAttachments, caps.MaxAttachments)
			assert.Equal(t, tc.maxTotal, caps.MaxTotalMediaSize)
			assert.Len(t, caps.MediaGroupRules, tc.groupRules)
			assert.Equal(t, tc.maxMedia, caps.MaxMediaSize)
			assert.NotEmpty(t, caps.MediaRules)
		})
	}
}

func TestCapabilitiesFor_MediaRuleLimitsPinTable(t *testing.T) {
	const mib = int64(1 << 20)
	ruleSize := func(channel, attType string) int64 {
		caps := CapabilitiesFor(channel)
		require.NotNil(t, caps)
		for _, r := range caps.MediaRules {
			if string(r.Type) == attType {
				return r.MaxSizeBytes
			}
		}
		t.Fatalf("%s: missing MediaRule for %s", channel, attType)
		return 0
	}
	cases := []struct {
		channel string
		attType string
		want    int64
	}{
		{"whatsapp", "image", 16 * mib}, {"whatsapp", "video", 16 * mib},
		{"whatsapp", "audio", 16 * mib}, {"whatsapp", "document", 64 * mib},
		{"whatsapp_official", "image", 5 * mib}, {"whatsapp_official", "video", 16 * mib},
		{"whatsapp_official", "audio", 16 * mib}, {"whatsapp_official", "document", 64 * mib},
		{"telegram", "image", 5 * mib}, {"telegram", "video", 20 * mib},
		{"telegram", "audio", 20 * mib}, {"telegram", "document", 20 * mib},
		{"email", "image", 18 * mib}, {"email", "document", 18 * mib},
		{"sms", "image", 0},
		{"rcs", "image", 64 * mib}, {"rcs", "video", 64 * mib},
		{"rcs", "audio", 64 * mib}, {"rcs", "document", 64 * mib},
		{"facebook", "image", 8 * mib}, {"facebook", "video", 25 * mib},
		{"facebook", "audio", 25 * mib}, {"facebook", "document", 25 * mib},
		{"instagram", "image", 8 * mib}, {"instagram", "video", 25 * mib},
		{"instagram", "audio", 25 * mib}, {"instagram", "document", 25 * mib},
		{"webchat", "image", 10 * mib}, {"webchat", "document", 10 * mib},
		{"teams", "image", 64 * mib}, {"teams", "video", 64 * mib},
		{"teams", "audio", 64 * mib}, {"teams", "document", 64 * mib},
		{"slack", "image", 64 * mib}, {"slack", "video", 64 * mib},
		{"slack", "audio", 64 * mib}, {"slack", "document", 64 * mib},
		{"mattermost", "image", 64 * mib}, {"mattermost", "video", 64 * mib},
		{"mattermost", "audio", 64 * mib}, {"mattermost", "document", 64 * mib},
		{"direto", "image", 25 * mib}, {"direto", "video", 25 * mib},
		{"direto", "audio", 25 * mib}, {"direto", "document", 25 * mib},
	}
	for _, tc := range cases {
		if got := ruleSize(tc.channel, tc.attType); got != tc.want {
			t.Errorf("%s/%s = %d, want %d", tc.channel, tc.attType, got, tc.want)
		}
	}
	assert.Equal(t, CapabilitiesFor("whatsapp"), CapabilitiesFor("whatsapp_unofficial"))
}

func TestCapabilitiesFor_RuleCountsAndSummaries(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		channel  string
		rules    int
		maxMedia int64
	}{
		{"whatsapp", 4, 64 * mib},
		{"whatsapp_official", 4, 64 * mib},
		{"telegram", 4, 20 * mib},
		{"email", 2, 18 * mib},
		{"sms", 1, 5 * mib},
		{"rcs", 4, 64 * mib},
		{"facebook", 4, 25 * mib},
		{"instagram", 4, 25 * mib},
		{"webchat", 2, 10 * mib},
		{"teams", 4, 64 * mib},
		{"slack", 4, 64 * mib},
		{"mattermost", 4, 64 * mib},
		{"direto", 4, 25 * mib},
	}
	for _, tc := range cases {
		caps := CapabilitiesFor(tc.channel)
		require.NotNil(t, caps)
		assert.Len(t, caps.MediaRules, tc.rules, tc.channel)
		assert.Equal(t, tc.maxMedia, caps.MaxMediaSize, tc.channel)
	}
	// Instagram: documento genérico (regra com MimeTypes vazio, 25 MiB) também aparece no resumo.
	ig := CapabilitiesFor("instagram")
	assert.Contains(t, ig.SupportedMediaTypes, "*/*")
	// Canais sem endpoint de descoberta não anunciam flags não-mídia novas.
	for _, ch := range []string{"teams", "slack", "mattermost", "direto"} {
		assert.False(t, CapabilitiesFor(ch).SupportsReplies, ch)
	}
}

func TestBridgeCapabilitiesKnownButOutsideStaticTable(t *testing.T) {
	assert.Nil(t, CapabilitiesFor("whatsapp_remote"))
	bridge := BridgeCapabilities()
	require.NotNil(t, bridge)
	assert.Equal(t, 1, bridge.MaxAttachments)
	assert.Len(t, bridge.MediaRules, 4)
}

func TestCapabilitiesFor_MediaGroupRulesAndMimeTables(t *testing.T) {
	tg := CapabilitiesFor("telegram")
	require.Len(t, tg.MediaGroupRules, 3)
	assert.Equal(t, []ContentType{ContentTypeImage, ContentTypeVideo}, tg.MediaGroupRules[0].Types)
	assert.Equal(t, 10, tg.MediaGroupRules[0].MaxItems)
	assert.Equal(t, []ContentType{ContentTypeDocument}, tg.MediaGroupRules[1].Types)
	assert.Equal(t, 10, tg.MediaGroupRules[1].MaxItems)
	assert.Equal(t, []ContentType{ContentTypeAudio}, tg.MediaGroupRules[2].Types)
	assert.Equal(t, 10, tg.MediaGroupRules[2].MaxItems)

	fb := CapabilitiesFor("facebook")
	require.Len(t, fb.MediaGroupRules, 1)
	assert.Equal(t, []ContentType{ContentTypeImage}, fb.MediaGroupRules[0].Types)
	assert.Equal(t, 30, fb.MediaGroupRules[0].MaxItems)

	ig := CapabilitiesFor("instagram")
	require.Len(t, ig.MediaGroupRules, 1)
	assert.Equal(t, []ContentType{ContentTypeImage}, ig.MediaGroupRules[0].Types)
	assert.Equal(t, 10, ig.MediaGroupRules[0].MaxItems)

	for _, r := range CapabilitiesFor("slack").MediaRules {
		assert.Empty(t, r.MimeTypes)
	}
}

func TestCapabilitiesFor_UnknownReturnsNil(t *testing.T) {
	assert.Nil(t, CapabilitiesFor("whatsapp_remote"))
	assert.Nil(t, CapabilitiesFor("voice"))
	assert.Nil(t, CapabilitiesFor("does_not_exist"))
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./pkg/plugin -run 'TestCapabilitiesFor|TestBridgeCapabilitiesKnownButOutsideStaticTable' -v`
Expected: PASS.

### Task 59: Testes do helper de validação

**Depends on:** [22, 23]

**Files:**
- Create: `pkg/plugin/validate_test.go`

**Verify:** `go test ./pkg/plugin -run 'TestValidateAttachment|TestAttachmentWireSizeAndBudgetBoundaries|TestNormalizeAttachmentType' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ValidateAttachment`, `AttachmentInput`, `AttachmentError`, `NormalizeAttachmentType`, `AttachmentWireSize`, `AttachmentBudgetBytes`, `DeliveryBodyBytes` (Task 23), `CapabilitiesFor`, `DeliveryCapabilitiesFor`, `BridgeCapabilities` (Task 22).
- Produces: testes de MIME/tipo, MimeType vazio, limite por arquivo/total com formato de mensagem em pt-BR, capability nil.

- [ ] **Step 1: Escrever os testes**

```go
package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAttachment_RejectsUnsupportedTypeAndMime(t *testing.T) {
	err := ValidateAttachment(CapabilitiesFor("whatsapp"), "whatsapp", AttachmentInput{
		URL: "https://cdn/fig.webp", Type: "sticker", Filename: "fig.webp", MimeType: "image/webp", SizeBytes: 10,
	})
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.False(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "sticker")
	assert.Contains(t, attErr.Message, "WhatsApp")

	err = ValidateAttachment(CapabilitiesFor("telegram"), "telegram", AttachmentInput{
		URL: "https://cdn/foto.bmp", Type: "image", Filename: "foto.bmp", MimeType: "image/bmp", SizeBytes: 10,
	})
	require.Error(t, err)
	attErr, ok = err.(*AttachmentError)
	require.True(t, ok)
	assert.False(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "image/bmp")
	assert.Contains(t, attErr.Message, "Telegram")
}

func TestValidateAttachment_EmptyMimeValidatesByType(t *testing.T) {
	assert.NoError(t, ValidateAttachment(CapabilitiesFor("telegram"), "telegram", AttachmentInput{
		URL: "https://cdn/foto.png", Type: "image", Filename: "foto.png", SizeBytes: 1 << 20,
	}))
	assert.NoError(t, ValidateAttachment(CapabilitiesFor("whatsapp"), "whatsapp", AttachmentInput{
		URL: "https://cdn/foto.png", Type: "image", Filename: "foto.png", MimeType: "IMAGE/PNG; charset=binary", SizeBytes: 10,
	}))
}

func TestValidateAttachment_SizeLimitMessage(t *testing.T) {
	size := int64(7549747) // ~7,2 MiB
	err := ValidateAttachment(CapabilitiesFor("whatsapp_official"), "whatsapp_official", AttachmentInput{
		URL: "https://cdn/foto.png", Type: "image", Filename: "foto.png", MimeType: "image/png", SizeBytes: size,
	})
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.True(t, attErr.TooLarge)
	assert.Equal(t,
		`"foto.png" (7,2 MB) excede o limite de 5 MB para imagens no canal WhatsApp Official`,
		attErr.Message)
}

func TestValidateAttachment_TotalLimitMessage(t *testing.T) {
	err := ValidateAttachment(CapabilitiesFor("sms"), "sms", AttachmentInput{
		URL: "https://cdn/grande.png", Type: "image", Filename: "grande.png", MimeType: "image/png", SizeBytes: 6 << 20,
	})
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.True(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "grande.png")
	assert.Contains(t, attErr.Message, "limite total")
	assert.Contains(t, attErr.Message, "5 MB")
	assert.Contains(t, attErr.Message, "SMS")
}

func TestValidateAttachment_RejectsNegativeSizeAndEmptyURL(t *testing.T) {
	err := ValidateAttachment(CapabilitiesFor("whatsapp"), "whatsapp", AttachmentInput{
		URL: "https://cdn/a.png", Type: "image", Filename: "a.png", SizeBytes: -1,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tamanho inválido")

	err = ValidateAttachment(CapabilitiesFor("email"), "email", AttachmentInput{
		URL: "", Type: "document", Filename: "a.pdf", MimeType: "application/pdf", SizeBytes: 10,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sem URL")
	// Upload ainda não tem URL; a validação de upload não exige URL.
	assert.NoError(t, ValidateUpload(CapabilitiesFor("email"), "email", AttachmentInput{
		URL: "", Type: "document", Filename: "a.pdf", MimeType: "application/pdf", SizeBytes: 10,
	}))
}

func TestAttachmentWireSizeAndBudgetBoundaries(t *testing.T) {
	const mib = int64(1 << 20)
	assert.Equal(t, int64(78), AttachmentWireSize("email", 57))
	assert.Equal(t, int64(84), AttachmentWireSize("email", 58))
	assert.Equal(t, int64(10), AttachmentWireSize("whatsapp", 10))

	emailCaps := CapabilitiesFor("email")
	att := AttachmentInput{
		URL: "https://cdn/a.pdf", Type: "document", Filename: "a.pdf",
		MimeType: "application/pdf", SizeBytes: 18 * mib,
	}
	assert.NoError(t, ValidateAttachment(emailCaps, "email", att))
	att.BodyBytes = DeliveryBodyBytes("email", "curto", strings.Repeat("=", int(mib/4)))
	assert.Equal(t, DeliveryBodyBytes("email", "", "")+mib, att.BodyBytes)
	require.ErrorContains(t, ValidateAttachment(emailCaps, "email", att), "limite total")
	bridge := DeliveryCapabilitiesFor("whatsapp_remote")
	require.Same(t, BridgeCapabilities(), bridge)
	att.SizeBytes = 65 * mib
	require.ErrorContains(t, ValidateAttachment(bridge, "whatsapp_remote", att), "64 MB")
	tooBig := ValidateAttachment(emailCaps, "email", AttachmentInput{
		URL: "https://cdn/a.pdf", Type: "document", Filename: "a.pdf",
		MimeType: "application/pdf", SizeBytes: 18*mib + 1,
	})
	require.Error(t, tooBig)
	assert.Contains(t, tooBig.Error(), "18 MB")

	smsCaps := CapabilitiesFor("sms")
	assert.NoError(t, ValidateAttachment(smsCaps, "sms", AttachmentInput{
		URL: "https://cdn/a.png", Type: "image", Filename: "a.png",
		MimeType: "image/png", SizeBytes: 5*mib - 3, BodyBytes: 3,
	}))
	err := ValidateAttachment(smsCaps, "sms", AttachmentInput{
		URL: "https://cdn/a.png", Type: "image", Filename: "a.png",
		MimeType: "image/png", SizeBytes: 5 * mib, BodyBytes: 3,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "limite total")
}

func TestValidateAttachment_NilCapabilitiesSkips(t *testing.T) {
	assert.NoError(t, ValidateAttachment(nil, "whatsapp_remote", AttachmentInput{URL: "https://cdn/a", Type: "image", SizeBytes: 99 << 20}))
}

func TestNormalizeAttachmentType(t *testing.T) {
	assert.Equal(t, "image", NormalizeAttachmentType(AttachmentInput{MimeType: "image/png"}))
	assert.Equal(t, "video", NormalizeAttachmentType(AttachmentInput{MimeType: "video/mp4"}))
	assert.Equal(t, "audio", NormalizeAttachmentType(AttachmentInput{MimeType: "audio/ogg"}))
	assert.Equal(t, "document", NormalizeAttachmentType(AttachmentInput{}))
	assert.Equal(t, "image", NormalizeAttachmentType(AttachmentInput{Type: "IMAGE"}))
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./pkg/plugin -run 'TestValidateAttachment|TestAttachmentWireSizeAndBudgetBoundaries|TestNormalizeAttachmentType' -v`
Expected: PASS.

### Task 60: Teste do mapeamento gRPC dos campos novos

**Depends on:** [22, 24]

**Files:**
- Create: `pkg/plugin/grpc_capabilities_test.go`

**Verify:** `go test ./pkg/plugin -run TestGRPCGetChannelInfoMapsExtendedCapabilities -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `GRPCServer`, `GRPCClient`, `CapabilitiesResponse` (Task 24), `CapabilitiesFor` (Task 22).
- Produces: cobertura do round-trip servidor→resposta→cliente dos campos `MediaRules`/`MaxTotalMediaSize`/`MediaGroupRules`.

- [ ] **Step 1: Escrever o teste**

```go
package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

type grpcStubAdapter struct {
	*BaseAdapter
}

func newGRPCStubAdapter() *grpcStubAdapter {
	info := &ChannelInfo{
		Type:         ChannelTypeEmail,
		Name:         "Email",
		Capabilities: CapabilitiesFor("email"),
	}
	return &grpcStubAdapter{BaseAdapter: NewBaseAdapter(ChannelTypeEmail, info)}
}

func (a *grpcStubAdapter) SendMessage(context.Context, *OutboundMessage) (*SendResult, error) {
	return &SendResult{Success: true}, nil
}

func (a *grpcStubAdapter) Connect(context.Context) error    { return nil }
func (a *grpcStubAdapter) Disconnect(context.Context) error { return nil }

type stubChannelAdapterClient struct {
	ChannelAdapterClient
	info *ChannelInfoResponse
}

func (s *stubChannelAdapterClient) GetChannelInfo(context.Context, *emptypb.Empty, ...grpc.CallOption) (*ChannelInfoResponse, error) {
	return s.info, nil
}

func TestGRPCGetChannelInfoMapsExtendedCapabilities(t *testing.T) {
	srv := &GRPCServer{Impl: newGRPCStubAdapter()}
	resp, err := srv.GetChannelInfo(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.NotNil(t, resp.Capabilities)
	assert.Len(t, resp.Capabilities.MediaRules, 2)
	assert.Len(t, resp.Capabilities.MediaGroupRules, 0)
	assert.Equal(t, int64(25*(1<<20)), resp.Capabilities.MaxTotalMediaSize)

	client := &GRPCClient{client: &stubChannelAdapterClient{info: resp}}
	info := client.GetChannelInfo()
	require.NotNil(t, info.Capabilities)
	assert.Len(t, info.Capabilities.MediaRules, 2)
	assert.Len(t, info.Capabilities.MediaGroupRules, 0)
	assert.Equal(t, int64(25*(1<<20)), info.Capabilities.MaxTotalMediaSize)
	assert.Equal(t, int64(18*(1<<20)), info.Capabilities.MediaRules[0].MaxSizeBytes)

	adapter := newGRPCStubAdapter()
	adapter.GetChannelInfo().Capabilities = CapabilitiesFor("telegram")
	resp, err = (&GRPCServer{Impl: adapter}).GetChannelInfo(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.Len(t, resp.Capabilities.MediaGroupRules, 3)
	groupClient := &GRPCClient{client: &stubChannelAdapterClient{info: resp}}
	rules := groupClient.GetChannelInfo().Capabilities.MediaGroupRules
	require.Len(t, rules, 3)
	assert.Equal(t, MediaGroupRule{Types: []ContentType{ContentTypeImage, ContentTypeVideo}, MaxItems: 10}, rules[0])
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./pkg/plugin -run TestGRPCGetChannelInfoMapsExtendedCapabilities -v`
Expected: PASS.

### Task 61: Planejador `planDelivery`

**Depends on:** [1, 4, 5, 6, 23]

**Files:**
- Create: `internal/outbound/plan.go`

**Verify:** `go build ./internal/outbound` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `nats.OutboundMessage`/`AttachmentData.ID` (Task 5), `entity.AttachmentDeliveryProgress`/`OutboundPreludeID` (Task 1), `outbound.MediaGroup`/`Media` (Task 6), `plugin.ChannelCapabilities`/`ValidateAttachment`/`AttachmentWireSize`/`AttachmentBudgetBytes`/`DeliveryBodyBytes`/`NormalizeAttachmentType` (Tasks 4, 23), `translate` existente.
- Produces: `DeliveryUnit{Content Content; AttachmentIDs []string; Prelude, First bool; Err error}` e `progressIDs() []string` (identidade `entity.OutboundPreludeID` para a unidade inicial sem anexo; `First` marca o dono original de `html_body` e do ID externo); `planDelivery(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities, progress []entity.AttachmentDeliveryProgress) ([]DeliveryUnit, error)`. `progress` é o progresso persistido completo **em ordem** (status/ID externo/erro); itens `sent`/`failed` são pulados e agem como barreira de contiguidade, a legenda pertence somente ao anexo original de índice 0, custos Base64/MMS usam `AttachmentWireSize`/`AttachmentBudgetBytes`/`DeliveryBodyBytes`, e `Err` é erro permanente de validação da unidade.

- [ ] **Step 1: Registrar o baseline**

Run: `go build ./internal/outbound`
Expected: exit 0.

- [ ] **Step 2: Criar o planejador**

```go
package outbound

import (
	"strings"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/plugin"
)

// DeliveryUnit is one provider delivery produced by planDelivery.
type DeliveryUnit struct {
	Content       Content
	AttachmentIDs []string
	Prelude       bool // Unidade original de texto/conteúdo estruturado, sem UUID de anexo.
	First         bool // Dono original de html_body e do ID externo da mensagem.
	// Err carries a plan-time permanent validation failure for this unit; the
	// worker marks AttachmentIDs failed and continues with the other units.
	Err error
}

func (u DeliveryUnit) progressIDs() []string {
	if u.Prelude {
		return []string{entity.OutboundPreludeID}
	}
	return u.AttachmentIDs
}

// deliveryPrelude uses the original payload, not the pending subset. It is
// called for known channels with attachments only.
func deliveryPrelude(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities) Content {
	if isStructuredContent(raw) {
		return translate(raw).Content
	}
	first := raw.Attachments[0]
	if raw.Content != "" && channelDropsAudioCaption(raw.ChannelType) &&
		mediaTypeForAttachment(first) == MediaAudio &&
		validateAttachment(caps, raw.ChannelType, first, 0) == nil {
		return Text{Body: raw.Content}
	}
	return nil
}

// planDelivery turns the transport payload into ordered delivery units using
// the channel's capabilities. progress is the persisted progress in order
// (position, created_at, id): resolved items are skipped and break contiguous
// groups/batches. Caption belongs only to original attachment index 0.
func planDelivery(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities, progress []entity.AttachmentDeliveryProgress) ([]DeliveryUnit, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw.Attachments) == 0 || caps == nil {
		return []DeliveryUnit{{Content: translate(raw).Content, First: true}}, nil
	}

	resolved := make(map[string]bool, len(progress))
	for _, p := range progress {
		if p.Status != "" && p.Status != "pending" {
			resolved[p.ID] = true
		}
	}
	n := len(raw.Attachments)
	isResolved := func(idx int) bool {
		return raw.Attachments[idx].ID != "" && resolved[raw.Attachments[idx].ID]
	}

	prelude := deliveryPrelude(raw, caps)
	var units []DeliveryUnit
	if prelude != nil && !resolved[entity.OutboundPreludeID] {
		units = append(units, DeliveryUnit{Content: prelude, Prelude: true, First: true})
	}
	batchBody := func(idx int) int64 {
		if idx == 0 && prelude == nil {
			return plugin.DeliveryBodyBytes(raw.ChannelType, raw.Content, raw.Metadata["html_body"])
		}
		return plugin.DeliveryBodyBytes(raw.ChannelType, "", "")
	}
	invalid := make([]error, n)
	for i, att := range raw.Attachments {
		if isResolved(i) {
			continue
		}
		invalid[i] = validateAttachment(caps, raw.ChannelType, att, batchBody(i))
	}

	captionFor := func(idx int) string {
		if prelude != nil || idx != 0 {
			return ""
		}
		return raw.Content
	}
	appendSingle := func(idx int) {
		att := raw.Attachments[idx]
		caption := captionFor(idx)
		media := mediaFromAttachment(att, caption)
		units = append(units, DeliveryUnit{
			Content:       media,
			AttachmentIDs: []string{att.ID},
			First:         idx == 0 && prelude == nil,
		})
	}
	appendBatch := func(idxs []int, startIdx int) {
		if len(idxs) == 1 {
			appendSingle(idxs[0])
			return
		}
		caption := captionFor(startIdx)
		items := make([]Media, 0, len(idxs))
		ids := make([]string, 0, len(idxs))
		for _, idx := range idxs {
			att := raw.Attachments[idx]
			items = append(items, mediaFromAttachment(att, ""))
			ids = append(ids, att.ID)
		}
		units = append(units, DeliveryUnit{
			Content:       MediaGroup{Items: items, Caption: caption},
			AttachmentIDs: ids,
			First:         startIdx == 0 && prelude == nil,
		})
	}
	appendInvalid := func(idx int) {
		units = append(units, DeliveryUnit{
			AttachmentIDs: []string{raw.Attachments[idx].ID},
			First:         idx == 0 && prelude == nil,
			Err:           invalid[idx],
		})
	}

	switch {
	case len(caps.MediaGroupRules) > 0:
		for i := 0; i < n; {
			if isResolved(i) {
				i++
				continue
			}
			if invalid[i] != nil {
				appendInvalid(i)
				i++
				continue
			}
			rule := matchingGroupRule(caps.MediaGroupRules, attachmentType(raw.Attachments[i]))
			if rule == nil {
				appendSingle(i)
				i++
				continue
			}
			idxs := []int{i}
			j := i + 1
			for j < n && len(idxs) < rule.MaxItems && !isResolved(j) && invalid[j] == nil &&
				ruleContainsType(rule, attachmentType(raw.Attachments[j])) {
				idxs = append(idxs, j)
				j++
			}
			appendBatch(idxs, i)
			i = j
		}
	case caps.MaxAttachments > 1:
		for i := 0; i < n; {
			if isResolved(i) {
				i++
				continue
			}
			if invalid[i] != nil {
				appendInvalid(i)
				i++
				continue
			}
			budget := caps.MaxTotalMediaSize
			if budget > 0 {
				budget -= batchBody(i)
			}
			var idxs []int
			var total int64
			j := i
			for j < n && len(idxs) < caps.MaxAttachments {
				if isResolved(j) || invalid[j] != nil {
					break
				}
				att := raw.Attachments[j]
				cost := plugin.AttachmentBudgetBytes(raw.ChannelType, plugin.AttachmentInput{
					SizeBytes: att.SizeBytes, Filename: att.Filename, MimeType: att.MimeType,
				})
				if budget > 0 && len(idxs) > 0 && total+cost > budget {
					break
				}
				idxs = append(idxs, j)
				total += cost
				j++
			}
			appendBatch(idxs, i)
			i = j
		}
	default:
		for i := 0; i < n; i++ {
			if isResolved(i) {
				continue
			}
			if invalid[i] != nil {
				appendInvalid(i)
				continue
			}
			appendSingle(i)
		}
	}

	return units, nil
}

func isStructuredContent(raw *nats.OutboundMessage) bool {
	switch strings.ToLower(raw.ContentType) {
	case "template", "interactive", "reaction":
		return true
	default:
		return false
	}
}

func channelDropsAudioCaption(channelType string) bool {
	return channelType == "whatsapp" || channelType == "whatsapp_unofficial" || channelType == "whatsapp_official"
}

func validateAttachment(caps *plugin.ChannelCapabilities, channelType string, att nats.AttachmentData, bodyBytes int64) error {
	return plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
		URL:       att.URL,
		Type:      att.Type,
		MimeType:  att.MimeType,
		Filename:  att.Filename,
		SizeBytes: att.SizeBytes,
		BodyBytes: bodyBytes,
	})
}

func attachmentType(att nats.AttachmentData) string {
	return plugin.NormalizeAttachmentType(plugin.AttachmentInput{Type: att.Type, MimeType: att.MimeType})
}

func matchingGroupRule(rules []plugin.MediaGroupRule, attType string) *plugin.MediaGroupRule {
	for i := range rules {
		if ruleContainsType(&rules[i], attType) && rules[i].MaxItems > 0 {
			return &rules[i]
		}
	}
	return nil
}

func ruleContainsType(rule *plugin.MediaGroupRule, attType string) bool {
	for _, t := range rule.Types {
		if string(t) == attType {
			return true
		}
	}
	return false
}

func mediaTypeForAttachment(att nats.AttachmentData) MediaType {
	switch attachmentType(att) {
	case string(plugin.ContentTypeImage):
		return MediaImage
	case string(plugin.ContentTypeVideo):
		return MediaVideo
	case string(plugin.ContentTypeAudio):
		return MediaAudio
	default:
		return MediaDocument
	}
}

func mediaFromAttachment(att nats.AttachmentData, caption string) Media {
	return Media{
		Type:     mediaTypeForAttachment(att),
		URL:      att.URL,
		Caption:  caption,
		Filename: att.Filename,
		MimeType: att.MimeType,
	}
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/outbound`
Expected: exit 0.

### Task 62: Teste de integração de round-trip `position`/`delivery_*`

**Depends on:** [2, 25, 26]

**Files:**
- Modify: `internal/infrastructure/database/message_repo_integration_test.go:1-15,245-...` (adicionar `fmt` nos imports e função ao final)

**Verify:** `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run 'TestAttachments_PositionAndDeliveryRoundTrip|TestAttachments_PreludeProgressRoundTrip' -v` — Expected: PASS (banco descartável pré-criado).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CreateAttachment`, `FindAttachmentsByMessage` (Task 25); `MarkAttachmentsDelivered`, `MarkAttachmentsFailed`, `AttachmentDeliveryProgress` (Task 26); helpers `seedConversation`, `insertMessage`.
- Produces: teste G-005 de persistência/ordem/idempotência dos campos novos, leitura de `size_bytes NULL` via `FindAttachmentsByMessage` e via `attachAttachments` (`FindByConversation`), validação do progresso terminal ordenado (status/ID externo/erro) e round-trip do progresso durável da unidade inicial sem anexo (`OutboundPreludeID` em `messages.outbound_prelude`, primeiro na ordem e invisível em `Message.Attachments`).

- [ ] **Step 1: Adicionar o import `fmt` e a função de teste**

```go
import (
	"context"
	stderrors "errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)
```

```go
func TestAttachments_PreludeProgressRoundTrip(t *testing.T) {
	ctx := t.Context()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)
	for _, want := range []entity.AttachmentDeliveryProgress{
		{ID: entity.OutboundPreludeID, Status: "sent", ExternalID: "corpo-1"},
		{ID: entity.OutboundPreludeID, Status: "failed", Error: "corpo rejeitado"},
	} {
		t.Run(want.Status, func(t *testing.T) {
			msg := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusPending, time.Now())
			att := &entity.MessageAttachment{
				ID: uuid.New().String(), MessageID: msg.ID, Type: "image",
				URL: "https://cdn.example/a.png", CreatedAt: time.Now(),
			}
			if err := repo.CreateAttachment(ctx, att); err != nil {
				t.Fatal(err)
			}
			ids := []string{entity.OutboundPreludeID}
			if want.Status == "sent" {
				err = repo.MarkAttachmentsDelivered(ctx, msg.ID, ids, want.ExternalID)
			} else {
				err = repo.MarkAttachmentsFailed(ctx, msg.ID, ids, want.Error)
			}
			if err != nil {
				t.Fatal(err)
			}
			// Uma gravação posterior não substitui o resultado terminal.
			if err := repo.MarkAttachmentsDelivered(ctx, msg.ID, ids, "duplicado"); err != nil {
				t.Fatal(err)
			}
			reader := NewMessageRepository(db)
			progress, err := reader.AttachmentDeliveryProgress(ctx, msg.ID)
			if err != nil || len(progress) != 2 || progress[0] != want || progress[1].ID != att.ID {
				t.Fatalf("progress = %+v, err = %v, want %+v antes do anexo %s", progress, err, want, att.ID)
			}
			attachments, err := reader.FindAttachmentsByMessage(ctx, msg.ID)
			if err != nil || len(attachments) != 1 || attachments[0].ID != att.ID {
				t.Fatalf("attachments = %+v, err = %v: não deve expor prelude", attachments, err)
			}
		})
	}
}

func TestAttachments_PositionAndDeliveryRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)
	m := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusPending, time.Now())

	now := time.Now()
	ids := make([]string, 3)
	for _, pos := range []int{2, 0, 1} {
		id := uuid.New().String()
		ids[pos] = id
		att := &entity.MessageAttachment{
			ID: id, MessageID: m.ID, Type: "image",
			Filename: fmt.Sprintf("f%d.png", pos), MimeType: "image/png",
			SizeBytes: int64(pos+1) * 100,
			URL:       fmt.Sprintf("https://cdn.example/f%d.png", pos),
			Position:  pos, CreatedAt: now,
		}
		if err := repo.CreateAttachment(ctx, att); err != nil {
			t.Fatalf("create attachment %d: %v", pos, err)
		}
	}

	got, err := repo.FindAttachmentsByMessage(ctx, m.ID)
	if err != nil {
		t.Fatalf("find attachments: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d attachments, want 3", len(got))
	}
	for i, a := range got {
		if a.Position != i || a.ID != ids[i] {
			t.Fatalf("attachment %d = (pos=%d id=%s), want (pos=%d id=%s)", i, a.Position, a.ID, i, ids[i])
		}
		if a.DeliveryStatus != "pending" {
			t.Fatalf("attachment %d delivery_status = %q, want pending", i, a.DeliveryStatus)
		}
	}

	if err := repo.MarkAttachmentsDelivered(ctx, m.ID, []string{ids[0]}, "ext-0"); err != nil {
		t.Fatalf("mark delivered: %v", err)
	}
	if err := repo.MarkAttachmentsFailed(ctx, m.ID, []string{ids[1]}, "falha 1"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	progress, err := repo.AttachmentDeliveryProgress(ctx, m.ID)
	if err != nil {
		t.Fatalf("attachment progress: %v", err)
	}
	if len(progress) != 3 {
		t.Fatalf("progress len = %d, want 3", len(progress))
	}
	if progress[0].ID != ids[0] || progress[0].Status != "sent" || progress[0].ExternalID != "ext-0" {
		t.Fatalf("progress[0] = %+v", progress[0])
	}
	if progress[1].ID != ids[1] || progress[1].Status != "failed" || progress[1].Error != "falha 1" {
		t.Fatalf("progress[1] = %+v", progress[1])
	}
	if progress[2].ID != ids[2] || progress[2].Status != "pending" {
		t.Fatalf("progress[2] = %+v", progress[2])
	}

	// Idempotência: delivered não sobrescreve linha failed; delivered muda pending -> sent.
	if err := repo.MarkAttachmentsDelivered(ctx, m.ID, []string{ids[1]}, "ext-x"); err != nil {
		t.Fatalf("idempotent delivered: %v", err)
	}
	if err := repo.MarkAttachmentsDelivered(ctx, m.ID, []string{ids[2]}, "ext-2"); err != nil {
		t.Fatalf("mark delivered 2: %v", err)
	}

	got, err = repo.FindAttachmentsByMessage(ctx, m.ID)
	if err != nil {
		t.Fatalf("reload attachments: %v", err)
	}
	if got[0].DeliveryStatus != "sent" || got[0].DeliveryExternalID != "ext-0" {
		t.Fatalf("att0 = %+v", got[0])
	}
	if got[1].DeliveryStatus != "failed" || got[1].DeliveryError != "falha 1" || got[1].DeliveryExternalID != "" {
		t.Fatalf("att1 must stay failed with original error: %+v", got[1])
	}
	if got[2].DeliveryStatus != "sent" || got[2].DeliveryExternalID != "ext-2" {
		t.Fatalf("att2 = %+v", got[2])
	}

	reloaded, err := repo.FindByID(ctx, m.ID)
	if err != nil {
		t.Fatalf("find message: %v", err)
	}
	if len(reloaded.Attachments) != 3 || reloaded.Attachments[0].Position != 0 || reloaded.Attachments[1].Position != 1 {
		t.Fatalf("FindByID attachments out of order: %+v", reloaded.Attachments)
	}

	// attachAttachments (listagem) também precisa ler size_bytes NULL como 0.
	legacyMsg := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusPending, time.Now())
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO message_attachments (id, message_id, type, url, created_at)
		VALUES ($1, $2, 'document', 'https://cdn.example/legacy.pdf', NOW())`,
		uuid.New().String(), legacyMsg.ID); err != nil {
		t.Fatalf("seed legacy null-size attachment: %v", err)
	}
	params := NewListParams()
	page, _, err := repo.FindByConversation(ctx, convID, params)
	if err != nil {
		t.Fatalf("find by conversation: %v", err)
	}
	foundLegacy := false
	for _, msg := range page {
		if msg.ID != legacyMsg.ID {
			continue
		}
		if len(msg.Attachments) != 1 || msg.Attachments[0].SizeBytes != 0 || msg.Attachments[0].DeliveryStatus != "pending" {
			t.Fatalf("attachAttachments legacy read = %+v", msg.Attachments)
		}
		foundLegacy = true
	}
	if !foundLegacy {
		t.Fatalf("legacy message not found in FindByConversation")
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run 'TestAttachments_PositionAndDeliveryRoundTrip|TestAttachments_PreludeProgressRoundTrip' -v`
Expected: PASS (banco descartável).

### Task 63: Teste do dispatcher com todos os anexos em ordem

**Depends on:** [27, 39]

**Files:**
- Modify: `internal/infrastructure/webhook/dispatcher_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/infrastructure/webhook -run TestDispatcherInboundCarriesAllAttachmentsInOrderWithoutMedia -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Dispatcher.handle`/`buildContent`/`attachments()` (Task 27), envelope `AttachmentPayload` (Task 8).
- Produces: teste que garante `content.attachments[]` completo/ordenado e ausência de `content.media`.

- [ ] **Step 1: Adicionar o teste**

```go
func TestDispatcherInboundCarriesAllAttachmentsInOrderWithoutMedia(t *testing.T) {
	pub := &recordingPublisher{}
	d := NewDispatcher(pub, &fakeChannels{channel: newTestChannel()})

	event := &nats.Event{
		Type:     nats.EventMessageReceived,
		TenantID: "tenant-1",
		Payload: map[string]interface{}{
			"channel_id":      "ch-1",
			"message_id":      "m-att",
			"conversation_id": "c-1",
			"contact_id":      "ct-1",
			"content_type":    "image",
			"content":         "veja",
			"attachments": []interface{}{
				map[string]interface{}{"url": "https://cdn/1.jpg", "type": "image", "mime_type": "image/jpeg", "filename": "1.jpg", "size_bytes": float64(100)},
				map[string]interface{}{"url": "https://cdn/2.pdf", "type": "document", "mime_type": "application/pdf", "filename": "2.pdf", "size_bytes": float64(200)},
			},
		},
	}

	if err := d.handle(context.Background(), event); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(pub.deliveries) != 1 {
		t.Fatalf("expected 1 delivery, got %d", len(pub.deliveries))
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(pub.deliveries[0].Body, &decoded); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	content := decoded["data"].(map[string]interface{})["message"].(map[string]interface{})["content"].(map[string]interface{})
	if _, ok := content["media"]; ok {
		t.Fatal("content.media must not be present")
	}
	atts, ok := content["attachments"].([]interface{})
	if !ok || len(atts) != 2 {
		t.Fatalf("attachments = %#v", content["attachments"])
	}
	first := atts[0].(map[string]interface{})
	second := atts[1].(map[string]interface{})
	if first["url"] != "https://cdn/1.jpg" || first["type"] != "image" || first["mimeType"] != "image/jpeg" || first["size"] != float64(100) {
		t.Fatalf("first attachment = %#v", first)
	}
	if second["url"] != "https://cdn/2.pdf" || second["type"] != "document" || second["mimeType"] != "application/pdf" {
		t.Fatalf("second attachment = %#v", second)
	}
}

func TestDispatcherInboundWithoutAttachmentsOmitsAttachments(t *testing.T) {
	pub := &recordingPublisher{}
	d := NewDispatcher(pub, &fakeChannels{channel: newTestChannel()})
	event := &nats.Event{
		Type:     nats.EventMessageReceived,
		TenantID: "tenant-1",
		Payload: map[string]interface{}{
			"channel_id": "ch-1", "message_id": "m-text", "conversation_id": "c-1",
			"contact_id": "ct-1", "content_type": "text", "content": "oi",
		},
	}
	if err := d.handle(context.Background(), event); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(pub.deliveries) != 1 {
		t.Fatalf("expected 1 delivery, got %d", len(pub.deliveries))
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(pub.deliveries[0].Body, &decoded); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	content := decoded["data"].(map[string]interface{})["message"].(map[string]interface{})["content"].(map[string]interface{})
	if _, ok := content["attachments"]; ok {
		t.Fatalf("attachments must be omitted without attachments: %#v", content)
	}
	if _, ok := content["media"]; ok {
		t.Fatalf("media must not be present: %#v", content)
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/infrastructure/webhook -run 'TestDispatcherInboundCarriesAllAttachmentsInOrderWithoutMedia|TestDispatcherInboundWithoutAttachmentsOmitsAttachments' -v`
Expected: PASS.

### Task 64: Teste do receive com `Position` e payload de outbox ordenado

**Depends on:** [10, 38]

**Files:**
- Modify: `internal/application/usecase/receive_message_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/application/usecase -run TestReceiveMessage_PersistsAttachmentPositionsAndOutboxPayloadOrder -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ReceiveMessageUseCase.Execute`, `attachmentsPayload` com `type` (Task 10), normalizer com `Position` (Task 38).
- Produces: teste de posições persistidas e ordem/tipo no payload `message.received`.

- [ ] **Step 1: Adicionar o teste**

```go
func TestReceiveMessage_PersistsAttachmentPositionsAndOutboxPayloadOrder(t *testing.T) {
	f := newReceiveMessageFixture()
	channel := makeChannel("ch-1", "tenant-1")
	f.channelRepo.Channels[channel.ID] = channel
	inbound := makeInbound("ch-1", "tenant-1")
	inbound.ExternalID = "ext-multi"
	inbound.ContentType = "image"
	inbound.Content = "album"
	inbound.Attachments = []nats.AttachmentData{
		{Type: "image", URL: "https://example.com/1.jpg", Filename: "1.jpg", MimeType: "image/jpeg", SizeBytes: 10},
		{Type: "document", URL: "https://example.com/2.pdf", Filename: "2.pdf", MimeType: "application/pdf", SizeBytes: 20},
	}

	out, err := f.uc.Execute(context.Background(), inbound)
	require.NoError(t, err)
	require.Len(t, out.Message.Attachments, 2)
	assert.Equal(t, 0, out.Message.Attachments[0].Position)
	assert.Equal(t, 1, out.Message.Attachments[1].Position)

	stored := f.messageRepo.Attachments[out.Message.ID]
	require.Len(t, stored, 2)
	assert.Equal(t, 0, stored[0].Position)
	assert.Equal(t, 1, stored[1].Position)

	require.Len(t, f.messageRepo.OutboxEvents, 1)
	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(f.messageRepo.OutboxEvents[0].Payload, &payload))
	rawAtts, ok := payload["attachments"].([]interface{})
	require.True(t, ok)
	require.Len(t, rawAtts, 2)
	first := rawAtts[0].(map[string]interface{})
	second := rawAtts[1].(map[string]interface{})
	assert.Equal(t, "image", first["type"])
	assert.Equal(t, "https://example.com/1.jpg", first["url"])
	assert.Equal(t, "document", second["type"])
	assert.Equal(t, "https://example.com/2.pdf", second["url"])
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/application/usecase -run TestReceiveMessage_PersistsAttachmentPositionsAndOutboxPayloadOrder -v`
Expected: PASS.

### Task 65: `MessageService.Send` valida e persiste posição/IDs

**Depends on:** [1, 4, 5, 22, 23]

**Files:**
- Modify: `internal/application/service/message.go:1-13,162-181,200-209,288-305`

**Verify:** `go test ./internal/application/service -run TestMessageService -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.DeliveryCapabilitiesFor`, `plugin.ValidateAttachment`/`AttachmentInput`, `plugin.DeliveryBodyBytes` (Tasks 22, 23), `entity.MessageAttachment.Position` (Task 1), `nats.AttachmentData.ID` (Task 5).
- Produces: `MessageService.Send` rejeita anexo inválido (inclui URL vazia, tamanho negativo, MIME/tamanho) antes de persistir/publicar; `Position = index`; `DeliveryStatus = "pending"`; `toOutboundAttachments` inclui `ID`; helper de pacote `validateOutboundAttachments(channelType string, atts []MessageAttachmentInput, body, html string) error`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/application/service -run TestMessageService -v`
Expected: PASS.

- [ ] **Step 2: Aplicar as mudanças**

Import: adicionar `"github.com/msgfy/linktor/pkg/plugin"`.

Em `Send`, logo após a checagem de tenant do canal (linha ~206-208):

```go
	if err := validateOutboundAttachments(string(channel.Type), input.Attachments, input.Content, input.Metadata["html_body"]); err != nil {
		return nil, err
	}
```

No laço de persistência de anexos:

```go
	for i, in := range input.Attachments {
		att := &entity.MessageAttachment{
			ID:             uuid.New().String(),
			MessageID:      message.ID,
			Type:           in.Type,
			Filename:       in.Filename,
			MimeType:       in.MimeType,
			SizeBytes:      in.SizeBytes,
			URL:            in.URL,
			Position:       i,
			DeliveryStatus: "pending",
			CreatedAt:      now,
		}
		if err := s.messageRepo.CreateAttachment(ctx, att); err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to save attachment")
		}
		message.Attachments = append(message.Attachments, att)
	}
```

Em `toOutboundAttachments`: incluir `ID: a.ID` no `nats.AttachmentData`.

Adicionar helper:

```go
// validateOutboundAttachments rejects synchronous sends whose attachments
// violate channel capabilities (URL/limit/MIME/type) before persistence/publish.
func validateOutboundAttachments(channelType string, atts []MessageAttachmentInput, body, html string) error {
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	if caps == nil {
		return nil
	}
	bodyBytes := plugin.DeliveryBodyBytes(channelType, body, html)
	for i, a := range atts {
		attBody := int64(0)
		if i == 0 {
			attBody = bodyBytes
		}
		if err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
			URL: a.URL, Type: a.Type, MimeType: a.MimeType, Filename: a.Filename,
			SizeBytes: a.SizeBytes, BodyBytes: attBody,
		}); err != nil {
			return errors.Validation(err.Error())
		}
	}
	return nil
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/application/service -run TestMessageService -v`
Expected: PASS.

### Task 66: `SendMessageUseCase.Execute` valida e persiste posição/IDs

**Depends on:** [1, 5, 22, 23]

**Files:**
- Modify: `internal/application/usecase/send_message.go:1-13,99-105,151-166,243-257`

**Verify:** `go test ./internal/application/usecase -run TestSendMessageUseCase -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.DeliveryCapabilitiesFor`, `plugin.ValidateAttachment`, `plugin.DeliveryBodyBytes` (Tasks 22, 23), `Position` (Task 1), `AttachmentData.ID` (Task 5).
- Produces: `Execute` rejeita anexo inválido antes de persistir/publicar; `Position = index`; `toNATSAttachments` inclui `ID`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/application/usecase -run TestSendMessageUseCase -v`
Expected: PASS.

- [ ] **Step 2: Aplicar as mudanças**

Import: adicionar `"github.com/msgfy/linktor/pkg/plugin"`.

Em `Execute`, após `if !channel.IsActive() { ... }`:

```go
	if caps := plugin.DeliveryCapabilitiesFor(string(channel.Type)); caps != nil {
		bodyBytes := plugin.DeliveryBodyBytes(string(channel.Type), input.Content, input.Metadata["html_body"])
		for i, att := range input.Attachments {
			attBody := int64(0)
			if i == 0 {
				attBody = bodyBytes
			}
			if err := plugin.ValidateAttachment(caps, string(channel.Type), plugin.AttachmentInput{
				URL: att.URL, Type: att.Type, MimeType: att.MimeType, Filename: att.Filename,
				SizeBytes: att.SizeBytes, BodyBytes: attBody,
			}); err != nil {
				return nil, errors.Validation(err.Error())
			}
		}
	}
```

Na criação de anexos:

```go
	for i, att := range input.Attachments {
		attachment := &entity.MessageAttachment{
			ID:             uuid.New().String(),
			MessageID:      message.ID,
			Type:           att.Type,
			URL:            att.URL,
			Filename:       att.Filename,
			MimeType:       att.MimeType,
			SizeBytes:      att.SizeBytes,
			ThumbnailURL:   att.ThumbnailURL,
			Metadata:       make(map[string]string),
			Position:       i,
			DeliveryStatus: "pending",
			CreatedAt:      now,
		}
		message.Attachments = append(message.Attachments, attachment)
	}
```

Em `toNATSAttachments`: incluir `ID: att.ID` no `nats.AttachmentData`.

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/application/usecase -run TestSendMessageUseCase -v`
Expected: PASS.

### Task 67: Teste do adapter Telegram fixa 20 MiB

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/telegram/adapter_test.go:33`

**Nota:** usar `suite.T()` em testes de suite; este teste usa `t` de `TestNewAdapter` (não é suite).

**Verify:** `go test ./internal/adapters/telegram -run TestNewAdapter -v` — Expected: FAIL (`50*1024*1024` != `20*1024*1024`) até a Task 93; o teste vermelho é o entregável.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewAdapter().GetCapabilities()`.
- Produces: expectativa fixada em `20 * 1024 * 1024`.

- [ ] **Step 1: Alterar a asserção**

```go
	assert.Equal(t, int64(20*1024*1024), caps.MaxMediaSize)
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/telegram -run TestNewAdapter -v`
Expected: FAIL, got `52428800` (50 MiB) want `20971520` (20 MiB) — a Task 93 torna verde.

### Task 68: Teste do adapter WhatsApp Official fixa 64 MiB

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/whatsapp_official/adapter_test.go:73`

**Verify:** `go test ./internal/adapters/whatsapp_official -run TestNewAdapter -v` — Expected: FAIL (`16 MiB` != `64 MiB`) até a Task 94.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewAdapter().GetCapabilities()`.
- Produces: expectativa fixada em `64 * 1024 * 1024`.

- [ ] **Step 1: Alterar a asserção**

```go
		assert.Equal(t, int64(64*1024*1024), caps.MaxMediaSize)
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/whatsapp_official -run TestNewAdapter -v`
Expected: FAIL, got `16777216` want `67108864` — a Task 94 torna verde.

### Task 69: Teste do adapter Email fixa 18 MiB

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/email/adapter_test.go:34`

**Verify:** `go test ./internal/adapters/email -run TestNewAdapter -v` — Expected: FAIL (`25 MiB` != `18 MiB`) até a Task 95.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewAdapter().GetCapabilities()`.
- Produces: expectativa fixada em `18 * 1024 * 1024`.

- [ ] **Step 1: Alterar a asserção**

```go
	assert.Equal(t, int64(18*1024*1024), caps.MaxMediaSize)
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/email -run TestNewAdapter -v`
Expected: FAIL, got `26214400` want `18874368` — a Task 95 torna verde.

### Task 70: Teste do adapter Instagram fixa 25 MiB

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/instagram/adapter_test.go:30`

**Verify:** `go test ./internal/adapters/instagram -run TestNewAdapter -v` — Expected: FAIL (`8 MiB` != `25 MiB`) até a Task 96.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewAdapter().GetCapabilities()`.
- Produces: expectativa fixada em `25 * 1024 * 1024`.

- [ ] **Step 1: Alterar a asserção**

```go
	assert.Equal(t, int64(25*1024*1024), caps.MaxMediaSize)
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/instagram -run TestNewAdapter -v`
Expected: FAIL, got `8388608` want `26214400` — a Task 96 torna verde.

### Task 71: Teste do adapter RCS fixa 64 MiB

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/rcs/adapter_test.go:64`

**Verify:** `go test ./internal/adapters/rcs -run TestNewAdapter_Capabilities_MaxMediaSize -v` — Expected: FAIL (`10 MiB` != `64 MiB`) até a Task 97.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewAdapter().GetChannelInfo().Capabilities`.
- Produces: expectativa fixada em `64 * 1024 * 1024`.

- [ ] **Step 1: Alterar a asserção**

```go
	assert.Equal(t, int64(64*1024*1024), info.Capabilities.MaxMediaSize)
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/rcs -run TestNewAdapter_Capabilities_MaxMediaSize -v`
Expected: FAIL, got `10485760` want `67108864` — a Task 97 torna verde.

### Task 72: Teste do adapter WhatsApp fixa 64 MiB

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/whatsapp/adapter_test.go:90`

**Verify:** `go test ./internal/adapters/whatsapp -run TestAdapterTestSuite/TestNewAdapter_HasCorrectCapabilities -v` — Expected: FAIL (`100 MiB` != `64 MiB`) até a Task 98.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewAdapter().GetCapabilities()`.
- Produces: expectativa fixada em `64 * 1024 * 1024`.

- [ ] **Step 1: Alterar a asserção**

```go
	assert.Equal(suite.T(), int64(64*1024*1024), caps.MaxMediaSize)
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/whatsapp -run TestAdapterTestSuite/TestNewAdapter_HasCorrectCapabilities -v`
Expected: FAIL, got `104857600` want `67108864` — a Task 98 torna verde.

### Task 73: Teste do Telegram sender com `MediaGroup`

**Depends on:** [28]

**Files:**
- Modify: `internal/adapters/telegram/sender_test.go` (adicionar imports e teste)

**Verify:** `go test ./internal/adapters/telegram -run TestSenderMediaGroupSendsAlbumWithCaptionOnFirst -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `telegramSender.Send` (Task 28), `Client.SendMediaGroup` (Task 13), `tg-bot-api` fake endpoint.
- Produces: teste de álbum com ordem, caption só no primeiro e recibo da primeira mensagem.

- [ ] **Step 1: Adicionar o teste**

Imports necessários em `sender_test.go`:

```go
import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/msgfy/linktor/internal/outbound"
)
```

```go
func TestSenderMediaGroupSendsAlbumWithCaptionOnFirst(t *testing.T) {
	var media []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"test","username":"testbot"}}`))
		case strings.HasSuffix(r.URL.Path, "/sendMediaGroup"):
			_ = r.ParseForm()
			if raw := r.FormValue("media"); raw != "" {
				if err := json.Unmarshal([]byte(raw), &media); err != nil {
					t.Errorf("unmarshal media: %v", err)
				}
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"message_id":101,"chat":{"id":42}},{"message_id":102,"chat":{"id":42}}]}`))
		default:
			t.Errorf("unexpected telegram path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("TOKEN", srv.URL+"/bot%s/%s")
	if err != nil {
		t.Fatalf("bot api: %v", err)
	}
	s := &telegramSender{client: &Client{api: bot, botToken: "TOKEN", httpClient: srv.Client(), apiBaseURL: srv.URL}}
	rec, err := s.Send(context.Background(), &outbound.Message{
		To: "42",
		Content: outbound.MediaGroup{Caption: "álbum", Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg", Filename: "1.jpg"},
			{Type: outbound.MediaVideo, URL: "https://cdn/2.mp4", Filename: "2.mp4"},
		}},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if rec.ProviderMessageID != "101" {
		t.Fatalf("receipt = %q, want 101", rec.ProviderMessageID)
	}
	if len(media) != 2 {
		t.Fatalf("media items = %d, want 2: %#v", len(media), media)
	}
	if media[0]["media"] != "https://cdn/1.jpg" || media[0]["caption"] != "álbum" {
		t.Fatalf("first item = %#v", media[0])
	}
	if media[1]["media"] != "https://cdn/2.mp4" {
		t.Fatalf("second item = %#v", media[1])
	}
	if _, has := media[1]["caption"]; has {
		t.Fatalf("caption must be only on the first item: %#v", media[1])
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/telegram -run TestSenderMediaGroupSendsAlbumWithCaptionOnFirst -v`
Expected: PASS.

### Task 74: Teste do E-mail sender com `MediaGroup`

**Depends on:** [23, 29]

**Files:**
- Modify: `internal/adapters/email/sender_test.go` (adicionar `strings` nos imports e teste ao final)

**Verify:** `go test ./internal/adapters/email -run 'TestBuildOutboundEmail_MediaGroupFetchesAllAndFallsBackToLink|TestSMTPAttachmentBudgetCoversSerializedMessage' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `buildOutboundEmail` com `MediaGroup` (Task 29), `FetchMedia`.
- Produces: teste de múltiplos anexos na ordem, um fetch falhando vira link no TextBody e no HTMLBody (quando presente), os demais seguem anexados, e prova de que o orçamento de e-mail cobre a mensagem SMTP serializada (`buildMessage`) nas fronteiras de 25 MiB.

- [ ] **Step 1: Adicionar os testes**

Adicionar `"mime"`, `"mime/multipart"`, `"net/mail"`, `"io"`, `"strings"` e `"github.com/msgfy/linktor/pkg/plugin"` aos imports se ainda não estiverem presentes.

```go
func TestBuildOutboundEmail_MediaGroupFetchesAllAndFallsBackToLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/missing.pdf") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("PDF-" + r.URL.Path))
	}))
	defer srv.Close()

	msg := &outbound.Message{
		To: "customer@example.com",
		Metadata: map[string]string{"html_body": "<p>documentos</p>"},
		Content: outbound.MediaGroup{
			Caption: "documentos",
			Items: []outbound.Media{
				{Type: outbound.MediaDocument, URL: srv.URL + "/1.pdf", Filename: "1.pdf"},
				{Type: outbound.MediaDocument, URL: srv.URL + "/missing.pdf", Filename: "missing.pdf"},
				{Type: outbound.MediaDocument, URL: srv.URL + "/2.pdf", Filename: "2.pdf"},
			},
		},
	}

	email := buildOutboundEmail(context.Background(), msg)

	require.Len(t, email.Attachments, 2)
	assert.Equal(t, "1.pdf", email.Attachments[0].Filename)
	assert.Equal(t, []byte("PDF-/1.pdf"), email.Attachments[0].Content)
	assert.Equal(t, "2.pdf", email.Attachments[1].Filename)
	assert.Equal(t, []byte("PDF-/2.pdf"), email.Attachments[1].Content)
	assert.Contains(t, email.TextBody, "documentos")
	assert.Contains(t, email.TextBody, srv.URL+"/missing.pdf")

	smtp := &SMTPProvider{config: &Config{FromEmail: "sender@example.com"}}
	wire := smtp.buildMessage(email, "<test@example.com>")
	message, err := mail.ReadMessage(strings.NewReader(string(wire)))
	require.NoError(t, err)
	mediaType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	require.NoError(t, err)
	require.Equal(t, "multipart/mixed", mediaType)
	body, err := multipart.NewReader(message.Body, params["boundary"]).NextPart()
	require.NoError(t, err)
	require.Contains(t, body.Header.Get("Content-Type"), "text/html")
	decoded, err := io.ReadAll(body)
	require.NoError(t, err)
	require.Contains(t, string(decoded), `<a href="`+srv.URL+`/missing.pdf">`)
}

func TestSMTPAttachmentBudgetCoversSerializedMessage(t *testing.T) {
	const mib = 1 << 20
	smtp := &SMTPProvider{config: &Config{FromEmail: "sender@example.com"}}
	for _, tc := range []struct {
		name string
		first, second int
		fits bool
	}{
		{"fits with MIME overhead", 17 * mib, mib, true},
		{"base64 alone is exactly 25 MiB but wire exceeds", 18 * mib, 768 << 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			email := &OutboundEmail{
				To: []string{"customer@example.com"}, Subject: "Proposta",
				TextBody: "curto", HTMLBody: "<p>" + strings.Repeat("=", 4<<10) + "</p>",
			}
			estimate := plugin.DeliveryBodyBytes("email", email.TextBody, email.HTMLBody)
			for _, size := range []int{tc.first, tc.second} {
				att := &Attachment{Filename: "proposta.pdf", ContentType: "application/pdf", Content: make([]byte, size)}
				email.Attachments = append(email.Attachments, att)
				estimate += plugin.AttachmentBudgetBytes("email", plugin.AttachmentInput{
					Filename: att.Filename, MimeType: att.ContentType, SizeBytes: int64(size),
				})
			}
			total := plugin.CapabilitiesFor("email").MaxTotalMediaSize
			wireBytes := int64(len(smtp.buildMessage(email, "<test@example.com>")))
			require.GreaterOrEqual(t, estimate, wireBytes)
			require.Equal(t, tc.fits, wireBytes <= total)
			require.Equal(t, tc.fits, estimate <= total)
		})
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/email -run 'TestBuildOutboundEmail_MediaGroupFetchesAllAndFallsBackToLink|TestSMTPAttachmentBudgetCoversSerializedMessage' -v`
Expected: PASS.

### Task 75: Teste do plugin sender com `MediaGroup`

**Depends on:** [30]

**Files:**
- Modify: `internal/outbound/plugin_sender_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/outbound -run TestToPluginMessageMediaGroupKeepsAllAttachmentsInOrder -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `toPluginMessage` com `MediaGroup` (Task 30).
- Produces: teste de ordem/all attachments e `ContentType` do primeiro item.

- [ ] **Step 1: Adicionar o teste**

```go
func TestToPluginMessageMediaGroupKeepsAllAttachmentsInOrder(t *testing.T) {
	out := toPluginMessage(&Message{
		To: "s",
		Content: MediaGroup{Caption: "álbum", Items: []Media{
			{Type: MediaImage, URL: "https://x/1.png", MimeType: "image/png"},
			{Type: MediaImage, URL: "https://x/2.png", MimeType: "image/png"},
			{Type: MediaDocument, URL: "https://x/3.pdf", Filename: "3.pdf"},
		}},
	})
	if out.ContentType != plugin.ContentTypeImage || out.Content != "álbum" {
		t.Fatalf("header mapping wrong: %+v", out)
	}
	if len(out.Attachments) != 3 {
		t.Fatalf("expected 3 attachments, got %+v", out.Attachments)
	}
	wantURLs := []string{"https://x/1.png", "https://x/2.png", "https://x/3.pdf"}
	for i, a := range out.Attachments {
		if a.URL != wantURLs[i] {
			t.Fatalf("attachment %d = %q, want %q", i, a.URL, wantURLs[i])
		}
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/outbound -run TestToPluginMessageMediaGroupKeepsAllAttachmentsInOrder -v`
Expected: PASS.

### Task 76: Testes do Slack client/sender com múltiplos arquivos

**Depends on:** [11, 31]

**Files:**
- Modify: `internal/adapters/slack/slack_test.go` (adicionar testes ao final)

**Verify:** `go test ./internal/adapters/slack -run 'TestCompleteUploadExternalSharesMultipleFiles|TestSenderMediaGroupUploadsAllFilesInOneExternalComplete' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CompleteUploadExternal`, `UploadFileBytes` (Task 11), `slackSender.Send` com `MediaGroup` (Task 31).
- Produces: testes da lista `files[]` + `initial_comment` e do caminho `MediaGroup` pelo sender.

- [ ] **Step 1: Adicionar os testes**

```go
func TestCompleteUploadExternalSharesMultipleFiles(t *testing.T) {
	var completed map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/files.completeUploadExternal") {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&completed)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	client := NewClient("xoxb-tok")
	client.apiBase = srv.URL
	err := client.CompleteUploadExternal(context.Background(), "C1", []FileRef{
		{ID: "F1", Title: "1.png"},
		{ID: "F2", Title: "2.png"},
	}, "álbum")
	if err != nil {
		t.Fatalf("CompleteUploadExternal: %v", err)
	}
	files, ok := completed["files"].([]interface{})
	if !ok || len(files) != 2 {
		t.Fatalf("files = %#v", completed["files"])
	}
	first := files[0].(map[string]interface{})
	second := files[1].(map[string]interface{})
	if first["id"] != "F1" || second["id"] != "F2" || completed["initial_comment"] != "álbum" {
		t.Fatalf("payload = %#v", completed)
	}
}

func TestSenderMediaGroupUploadsAllFilesInOneExternalComplete(t *testing.T) {
	uploads := 0
	var completed map[string]interface{}
	var postCalled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/files.getUploadURLExternal"):
			uploads++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"ok":true,"upload_url":%q,"file_id":"F%d"}`, "http://"+r.Host+"/upload", uploads)
		case r.URL.Path == "/upload":
			w.WriteHeader(http.StatusOK)
		case strings.HasSuffix(r.URL.Path, "/files.completeUploadExternal"):
			_ = json.NewDecoder(r.Body).Decode(&completed)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasPrefix(r.URL.Path, "/media/"):
			_, _ = w.Write([]byte("bytes-" + r.URL.Path))
		case strings.HasSuffix(r.URL.Path, "/chat.postMessage"):
			postCalled = true
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := &slackSender{client: &Client{botToken: "xoxb-tok", apiBase: srv.URL, httpClient: srv.Client()}}
	rec, err := s.Send(context.Background(), &outbound.Message{
		To: "C1",
		Content: outbound.MediaGroup{Caption: "álbum", Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: srv.URL + "/media/1.png", Filename: "1.png"},
			{Type: outbound.MediaImage, URL: srv.URL + "/media/2.png", Filename: "2.png"},
		}},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if postCalled {
		t.Fatal("group upload must not fall back to chat.postMessage")
	}
	if rec.ProviderMessageID != "F1" {
		t.Fatalf("receipt = %q, want F1", rec.ProviderMessageID)
	}
	if uploads != 2 {
		t.Fatalf("uploads = %d, want 2", uploads)
	}
	files, ok := completed["files"].([]interface{})
	if !ok || len(files) != 2 {
		t.Fatalf("completed files = %#v", completed["files"])
	}
	if files[0].(map[string]interface{})["id"] != "F1" || files[1].(map[string]interface{})["id"] != "F2" {
		t.Fatalf("file order wrong: %#v", files)
	}
	if completed["initial_comment"] != "álbum" {
		t.Fatalf("initial_comment = %v", completed["initial_comment"])
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/slack -run 'TestCompleteUploadExternalSharesMultipleFiles|TestSenderMediaGroupUploadsAllFilesInOneExternalComplete' -v`
Expected: PASS.

### Task 77: Teste do Teams sender com `MediaGroup`

**Depends on:** [32]

**Files:**
- Modify: `internal/adapters/teams/teams_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/adapters/teams -run TestBuildOutboundActivityMediaGroup -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `buildOutboundActivity` com `MediaGroup` (Task 32).
- Produces: teste de array `attachments` ordenado + texto = caption.

- [ ] **Step 1: Adicionar o teste**

```go
func TestBuildOutboundActivityMediaGroup(t *testing.T) {
	a, err := buildOutboundActivity(outbound.MediaGroup{
		Caption: "álbum",
		Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg", Filename: "1.jpg"},
			{Type: outbound.MediaVideo, URL: "https://cdn/2.mp4", Filename: "2.mp4"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.Text != "álbum" {
		t.Fatalf("text = %q, want álbum", a.Text)
	}
	if len(a.Attachments) != 2 {
		t.Fatalf("attachments = %+v", a.Attachments)
	}
	if a.Attachments[0].ContentURL != "https://cdn/1.jpg" || a.Attachments[1].ContentURL != "https://cdn/2.mp4" {
		t.Fatalf("attachment order wrong: %+v", a.Attachments)
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/teams -run TestBuildOutboundActivityMediaGroup -v`
Expected: PASS.

### Task 78: Teste do Mattermost sender com `MediaGroup`

**Depends on:** [33]

**Files:**
- Modify: `internal/adapters/mattermost/mattermost_test.go` (adicionar `fmt` nos imports e teste ao final)

**Verify:** `go test ./internal/adapters/mattermost -run TestSenderMediaGroupUploadsAllFilesAndPostsIDs -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mattermostSender.Send` com `MediaGroup` (Task 33), `Client` REST.
- Produces: teste de upload de cada arquivo + post com todos os `file_ids` na ordem.

- [ ] **Step 1: Adicionar o teste**

Import a acrescentar no bloco existente: `"fmt"`.

```go
func TestSenderMediaGroupUploadsAllFilesAndPostsIDs(t *testing.T) {
	uploads := 0
	var posted map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/v4/files"):
			uploads++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"file_infos":[{"id":"F%d"}]}`, uploads)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/v4/posts"):
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"post-1"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/media/"):
			_, _ = w.Write([]byte("bytes-" + r.URL.Path))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := &mattermostSender{client: NewClient(Config{BaseURL: srv.URL, BotToken: "tok"})}
	rec, err := s.Send(context.Background(), &outbound.Message{
		To: "C1",
		Content: outbound.MediaGroup{Caption: "álbum", Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: srv.URL + "/media/1.png", Filename: "1.png"},
			{Type: outbound.MediaImage, URL: srv.URL + "/media/2.png", Filename: "2.png"},
		}},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if rec.ProviderMessageID != "post-1" {
		t.Fatalf("receipt = %q, want post-1", rec.ProviderMessageID)
	}
	if uploads != 2 {
		t.Fatalf("uploads = %d, want 2", uploads)
	}
	if posted["message"] != "álbum" {
		t.Fatalf("post message = %v", posted["message"])
	}
	ids, ok := posted["file_ids"].([]interface{})
	if !ok || len(ids) != 2 || ids[0] != "F1" || ids[1] != "F2" {
		t.Fatalf("file_ids = %#v", posted["file_ids"])
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/mattermost -run TestSenderMediaGroupUploadsAllFilesAndPostsIDs -v`
Expected: PASS.

### Task 79: Teste do SMS sender com `MediaGroup`

**Depends on:** [34]

**Files:**
- Create: `internal/adapters/sms/sender_test.go`

**Verify:** `go test ./internal/adapters/sms -run 'TestSMSBodyMediaGroup|TestIsPermanentTwilioError' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `smsBody`/`isPermanentTwilioError` (Tasks 34, 21).
- Produces: teste de caption + múltiplas `MediaUrl` na ordem e classificação permanente/transitória de `TwilioRestError`.

- [ ] **Step 1: Criar o teste**

```go
package sms

import (
	"errors"
	"testing"

	twilioclient "github.com/twilio/twilio-go/client"
	"github.com/msgfy/linktor/internal/outbound"
)

func TestIsPermanentTwilioError(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		permanent bool
	}{
		{"400 bad request", &twilioclient.TwilioRestError{Status: 400, Code: 21211}, true},
		{"403 forbidden", &twilioclient.TwilioRestError{Status: 403}, true},
		{"429 rate limit", &twilioclient.TwilioRestError{Status: 429}, false},
		{"500 server", &twilioclient.TwilioRestError{Status: 500}, false},
		{"network", errors.New("dial tcp"), false},
	}
	for _, tc := range cases {
		if got := isPermanentTwilioError(tc.err); got != tc.permanent {
			t.Errorf("%s: permanent=%v want %v", tc.name, got, tc.permanent)
		}
	}
}

func TestSMSBodyMediaGroup(t *testing.T) {
	body, urls := smsBody(outbound.MediaGroup{
		Caption: "fotos",
		Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg"},
			{Type: outbound.MediaImage, URL: "https://cdn/2.jpg"},
		},
	})
	if body != "fotos" {
		t.Fatalf("body = %q, want fotos", body)
	}
	if len(urls) != 2 || urls[0] != "https://cdn/1.jpg" || urls[1] != "https://cdn/2.jpg" {
		t.Fatalf("urls = %v", urls)
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/sms -run 'TestSMSBodyMediaGroup|TestIsPermanentTwilioError' -v`
Expected: PASS.

### Task 80: Facebook sender trata `MediaGroup`

**Depends on:** [6, 12, 35]

**Files:**
- Modify: `internal/adapters/facebook/sender.go:41-73`

**Verify:** `go build ./internal/adapters/facebook` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup`, `(*facebook.Client).SendAttachmentsAs` (Task 35).
- Produces: `Send` mapeia `MediaGroup` para uma mensagem com `message.attachments[]` em ordem; caption sai antes como texto (mesmo critério do `Media`).

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/facebook`
Expected: exit 0.

- [ ] **Step 2: Adicionar o case em `Send`**

```go
	case outbound.MediaGroup:
		if len(c.Items) == 0 {
			return nil, outbound.Permanentf("empty media group")
		}
		for _, item := range c.Items {
			if item.URL == "" {
				return nil, outbound.Permanentf("media requires a URL")
			}
		}
		if c.Caption != "" {
			if _, err := receiptOrErr(s.client.SendTextMessageAs(ctx, msg.To, c.Caption, mt, tag)); err != nil {
				return nil, err
			}
		}
		atts := make([]meta.MessageAttachment, 0, len(c.Items))
		for _, item := range c.Items {
			atts = append(atts, meta.MessageAttachment{
				Type: fbAttachmentType(item.Type),
				Payload: meta.MessageAttachmentPayload{
					URL:        item.URL,
					IsReusable: true,
				},
			})
		}
		return receiptOrErr(s.client.SendAttachmentsAs(ctx, msg.To, atts, mt, tag))
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/facebook`
Expected: exit 0.

### Task 81: Instagram sender trata `MediaGroup`

**Depends on:** [6, 12, 36]

**Files:**
- Modify: `internal/adapters/instagram/sender.go:41-73`

**Verify:** `go build ./internal/adapters/instagram` — Expected: exit 0.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `outbound.MediaGroup`, `(*instagram.Client).SendAttachmentsAs` (Task 36).
- Produces: `Send` mapeia `MediaGroup` para uma mensagem com `message.attachments[]` em ordem; caption sai antes como texto.

- [ ] **Step 1: Rodar o baseline**

Run: `go build ./internal/adapters/instagram`
Expected: exit 0.

- [ ] **Step 2: Adicionar o case em `Send`**

```go
	case outbound.MediaGroup:
		if len(c.Items) == 0 {
			return nil, outbound.Permanentf("empty media group")
		}
		for _, item := range c.Items {
			if item.URL == "" {
				return nil, outbound.Permanentf("media requires a URL")
			}
		}
		if c.Caption != "" {
			if _, err := receiptOrErr(s.client.SendTextMessageAs(ctx, msg.To, c.Caption, mt, tag)); err != nil {
				return nil, err
			}
		}
		atts := make([]meta.MessageAttachment, 0, len(c.Items))
		for _, item := range c.Items {
			atts = append(atts, meta.MessageAttachment{
				Type: igAttachmentType(item.Type),
				Payload: meta.MessageAttachmentPayload{
					URL: item.URL,
				},
			})
		}
		return receiptOrErr(s.client.SendAttachmentsAs(ctx, msg.To, atts, mt, tag))
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/adapters/instagram`
Expected: exit 0.

### Task 82: Teste de contrato dos tipos do SDK Go

**Depends on:** [14, 37]

**Files:**
- Create: `sdks/go/types/attachments_test.go`

**Verify:** `go -C sdks/go test ./types -run 'TestMessageContent|TestSendInputs' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `MessageContent`/`AttachmentContent` (Task 14), `SendMessageInput` (Task 14), `DirectSendInput` (Task 37).
- Produces: teste de JSON do webhook (`mimeType`/`size`) e dos inputs REST (`mime_type`/`size_bytes`).

- [ ] **Step 1: Criar o teste**

```go
package types

import (
	"encoding/json"
	"testing"
)

func TestMessageContentUnmarshalsAttachmentsInOrder(t *testing.T) {
	raw := `{"text":"hi","attachments":[{"url":"https://cdn/1.jpg","type":"image","mimeType":"image/jpeg","filename":"1.jpg","size":10},{"url":"https://cdn/2.pdf","type":"document"}]}`
	var content MessageContent
	if err := json.Unmarshal([]byte(raw), &content); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(content.Attachments) != 2 {
		t.Fatalf("attachments = %+v", content.Attachments)
	}
	if content.Attachments[0].URL != "https://cdn/1.jpg" || content.Attachments[0].Type != "image" ||
		content.Attachments[0].MimeType != "image/jpeg" || content.Attachments[0].Size != 10 {
		t.Fatalf("first attachment = %+v", content.Attachments[0])
	}
	if content.Attachments[1].URL != "https://cdn/2.pdf" || content.Attachments[1].Type != "document" {
		t.Fatalf("second attachment = %+v", content.Attachments[1])
	}
}

func TestSendInputsMarshalAttachments(t *testing.T) {
	msg, err := json.Marshal(SendMessageInput{Attachments: []AttachmentInput{{
		URL: "https://cdn/1.png", Type: "image", Filename: "1.png", MimeType: "image/png", SizeBytes: 42,
	}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]interface{}
	_ = json.Unmarshal(msg, &got)
	atts, _ := got["attachments"].([]interface{})
	if len(atts) != 1 {
		t.Fatalf("send attachments = %v", got)
	}
	att := atts[0].(map[string]interface{})
	if att["mime_type"] != "image/png" || att["size_bytes"] != float64(42) {
		t.Fatalf("attachment shape = %v", att)
	}

	direct, err := json.Marshal(DirectSendInput{
		ChannelID: "ch",
		To:        "+55",
		Attachments: []AttachmentInput{{
			URL: "https://cdn/2.pdf", Type: "document",
		}},
	})
	if err != nil {
		t.Fatalf("marshal direct: %v", err)
	}
	var dgot map[string]interface{}
	_ = json.Unmarshal(direct, &dgot)
	dAtts, _ := dgot["attachments"].([]interface{})
	if len(dAtts) != 1 {
		t.Fatalf("direct attachments = %v", dgot)
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go -C sdks/go test ./types -run 'TestMessageContent|TestSendInputs' -v`
Expected: PASS.

### Task 83: Teste do normalizador com `Position`/`ID`

**Depends on:** [38]

**Files:**
- Modify: `internal/application/service/message_normalizer_test.go:193-227,402-441`

**Verify:** `go test ./internal/application/service -run TestMessageNormalizer -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ToOutbound`/`normalizeAttachments` atualizados (Task 38).
- Produces: asserções de `ID` em `ToOutbound` e `Position` em `normalizeAttachments`.

- [ ] **Step 1: Atualizar os testes**

Em `TestMessageNormalizer_ToOutbound`, dar ID ao anexo de fixture:

```go
		Attachments: []*entity.MessageAttachment{
			{
				ID:       "att-1",
				Type:     "image",
				URL:      "https://example.com/img.jpg",
				Filename: "photo.jpg",
				MimeType: "image/jpeg",
			},
		},
```

e acrescentar:

```go
	assert.Equal(t, "att-1", outbound.Attachments[0].ID)
```

Em `TestMessageNormalizer_NormalizeAttachments` (`converts attachments`), acrescentar:

```go
		assert.Equal(t, 0, result[0].Position)
		assert.Equal(t, 1, result[1].Position)
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/application/service -run TestMessageNormalizer -v`
Expected: PASS.

### Task 84: Upload de anexo valida por capability do canal

**Depends on:** [9, 22, 23]

**Files:**
- Modify: `internal/api/handlers/attachment.go:1-116`

**Verify:** `go build ./internal/api/handlers` — Expected: exit 0 (o handler compila com a nova assinatura; `cmd/server/main.go` é ajustado na Task 108).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.DeliveryCapabilitiesFor`/`ValidateUpload`/`AttachmentError` (Tasks 22, 23), `ErrCodePayloadTooLarge` (Task 9), `repository.ConversationRepository`/`ChannelRepository`.
- Produces: `NewAttachmentHandler(store storagelib.Client, conversations repository.ConversationRepository, channels repository.ChannelRepository) *AttachmentHandler`; `Upload` resolve conversa→canal→capability, limita o corpo em streaming antes de parsear o multipart (preservando o filename no 413 de `MaxBytesReader`), detecta o MIME pelo conteúdo com detector de formatos Office/DOCX (sem confiar no header), usa teto global 64 MiB, devolve 413 (`PAYLOAD_TOO_LARGE`, mensagem com arquivo/canal) para tamanho e 400 (`VALIDATION_ERROR`) para tipo/MIME; `UploadAttachmentResponse` inalterada.

- [ ] **Step 1: Registrar o baseline**

Run: `go build ./internal/api/handlers`
Expected: exit 0.

- [ ] **Step 2: Substituir o conteúdo do arquivo**

```go
package handlers

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/repository"
	storagelib "github.com/msgfy/linktor/internal/infrastructure/storage"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/plugin"
)

// maxUploadBytes is the Linktor-wide ceiling per uploaded file (64 MiB),
// aligned with outbound.FetchMedia. Channel capability limits still apply.
const maxUploadBytes = 64 << 20

// multipartOverheadBytes bounds the multipart envelope around one file.
const multipartOverheadBytes = 1 << 20

// AttachmentHandler handles uploading media that agents attach to outgoing
// messages. The uploaded object is stored in the shared media store and its
// public URL is returned; the client then references it when sending a message.
type AttachmentHandler struct {
	store         storagelib.Client
	conversations repository.ConversationRepository
	channels      repository.ChannelRepository
}

// NewAttachmentHandler creates a new attachment handler. store may be nil when
// no object storage is configured, in which case uploads are rejected.
func NewAttachmentHandler(store storagelib.Client, conversations repository.ConversationRepository, channels repository.ChannelRepository) *AttachmentHandler {
	return &AttachmentHandler{store: store, conversations: conversations, channels: channels}
}

// UploadAttachmentResponse is returned after a successful upload and mirrors the
// fields a subsequent send-message request expects under `attachments`.
type UploadAttachmentResponse struct {
	URL       string `json:"url"`
	Type      string `json:"type"`
	Filename  string `json:"filename"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
}

// Upload godoc
// @Summary      Upload a message attachment
// @Description  Stores an uploaded file and returns its public URL + metadata for use in a send-message request
// @Tags         messages
// @Accept       multipart/form-data
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        file formData file true "File to upload"
// @Success      201 {object} Response{data=UploadAttachmentResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      413 {object} Response
// @Failure      503 {object} Response
// @Router       /conversations/{id}/attachments [post]
func (h *AttachmentHandler) Upload(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	if h.store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "attachment storage is not configured"})
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}
	conversation, err := h.conversations.FindByID(c.Request.Context(), conversationID)
	if err != nil || conversation == nil || conversation.TenantID != tenantID {
		RespondNotFound(c, "Conversation")
		return
	}
	channel, err := h.channels.FindByID(c.Request.Context(), conversation.ChannelID)
	if err != nil || channel == nil || channel.TenantID != tenantID {
		RespondNotFound(c, "Channel")
		return
	}

	channelName := plugin.ChannelDisplayName(string(channel.Type))

	filename, data, err := readAttachmentUpload(c)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			name := "arquivo"
			if filename != "" {
				name = fmt.Sprintf("%q", filename)
			}
			RespondError(c, apperrors.New(apperrors.ErrCodePayloadTooLarge,
				fmt.Sprintf("%s excede o limite global de 64 MB no canal %s", name, channelName)))
			return
		}
		RespondValidationError(c, "Could not read the uploaded file", nil)
		return
	}
	if int64(len(data)) > maxUploadBytes {
		RespondError(c, apperrors.New(apperrors.ErrCodePayloadTooLarge,
			fmt.Sprintf("%q excede o limite global de 64 MB por arquivo no canal %s", filename, channelName)))
		return
	}

	// O detector do projeto reconhece Office e codecs que o sniff padrão
	// não diferencia. O valor vem exclusivamente do conteúdo.
	mimeType, _, err := mime.ParseMediaType(mimetype.Detect(data).String())
	if err != nil {
		RespondValidationError(c, "Could not detect the uploaded file type", nil)
		return
	}
	attachmentType := storagelib.AttachmentTypeFromMime(mimeType)
	caps := plugin.DeliveryCapabilitiesFor(string(channel.Type))
	if err := plugin.ValidateUpload(caps, string(channel.Type), plugin.AttachmentInput{
		Type:      attachmentType,
		MimeType:  mimeType,
		Filename:  filename,
		SizeBytes: int64(len(data)),
	}); err != nil {
		if attErr, ok := err.(*plugin.AttachmentError); ok && attErr.TooLarge {
			RespondError(c, apperrors.New(apperrors.ErrCodePayloadTooLarge, attErr.Message))
			return
		}
		RespondValidationError(c, err.Error(), nil)
		return
	}

	ext := filepath.Ext(filename)
	key := fmt.Sprintf("attachments/%s/%s%s", tenantID, uuid.New().String(), ext)

	url, err := h.store.Upload(c.Request.Context(), key, data, mimeType)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store attachment"})
		return
	}

	RespondCreated(c, UploadAttachmentResponse{
		URL:       url,
		Type:      attachmentType,
		Filename:  filename,
		MimeType:  mimeType,
		SizeBytes: int64(len(data)),
	})
}

// Multipart streaming keeps the parsed filename even when the body limit
// interrupts the part. Do not store before the entire envelope is checked.
func readAttachmentUpload(c *gin.Context) (filename string, data []byte, err error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBytes+multipartOverheadBytes)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return "", nil, err
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return filename, nil, err
		}
		if filename == "" && part.FormName() == "file" && part.FileName() != "" {
			filename = part.FileName()
			data, err = io.ReadAll(part)
			if err != nil {
				return filename, nil, err
			}
		} else if _, err := io.Copy(io.Discard, part); err != nil {
			return filename, nil, err
		}
	}
	if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
		return filename, nil, err
	}
	if filename == "" {
		return "", nil, errors.New("a file is required")
	}
	return filename, data, nil
}
```

- [ ] **Step 3: Repetir a verificação**

Run: `go build ./internal/api/handlers`
Expected: exit 0.

### Task 85: Adapter Facebook usa `CapabilitiesFor`

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/facebook/adapter.go:33-56`

**Verify:** `go test ./internal/adapters/facebook -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22).
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeFacebook))` em `ChannelInfo.Capabilities`.

- [ ] **Step 1: Registrar o baseline**

Run: `go test ./internal/adapters/facebook -run TestNewAdapter -v`
Expected: PASS antes da troca.

- [ ] **Step 2: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeFacebook)),
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/facebook -run TestNewAdapter -v`
Expected: PASS.

### Task 86: Adapter SMS usa `CapabilitiesFor`

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/sms/adapter.go:38-61`

**Verify:** `go test ./internal/adapters/sms -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22).
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeSMS))` em `ChannelInfo.Capabilities`.

- [ ] **Step 1: Registrar o baseline**

Run: `go test ./internal/adapters/sms -run TestNewAdapter -v`
Expected: PASS antes da troca.

- [ ] **Step 2: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeSMS)),
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/sms -run TestNewAdapter -v`
Expected: PASS.

### Task 87: Adapter Webchat usa `CapabilitiesFor`

**Depends on:** [22]

**Files:**
- Modify: `internal/adapters/webchat/adapter.go:47-70`

**Verify:** `go test ./internal/adapters/webchat -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22).
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeWebChat))` em `ChannelInfo.Capabilities`.

- [ ] **Step 1: Registrar o baseline**

Run: `go test ./internal/adapters/webchat -run TestNewAdapter -v`
Expected: PASS antes da troca.

- [ ] **Step 2: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeWebChat)),
```

- [ ] **Step 3: Repetir a verificação**

Run: `go test ./internal/adapters/webchat -run TestNewAdapter -v`
Expected: PASS.

### Task 88: Limpeza do envelope — remover `content.media`/`MediaPayload`

**Depends on:** [27, 39]

**Files:**
- Modify: `internal/infrastructure/webhook/envelope.go:134-165`

**Verify:** `go test ./internal/infrastructure/webhook -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `MessageContent.Attachments` (Task 8), dispatcher/testes migrados (Tasks 27, 39). Reservar leitura de `internal/infrastructure/webhook` com o controller durante o Verify (inclui os testes do pacote que estiverem em disco); não consome a prova da Task 63.
- Produces: `MessageContent{Text string; Attachments []AttachmentPayload}` definitivo; `Media *MediaPayload` e o tipo `MediaPayload` removidos.

- [ ] **Step 1: Remover os símbolos legados**

Em `MessageContent`, remover o campo `Media *MediaPayload` (e o comentário Deprecated). Remover o bloco:

```go
// MediaPayload describes a legacy single attachment by URL (deprecated).
type MediaPayload struct {
	URL      string `json:"url"`
	MimeType string `json:"mimeType,omitempty"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Caption  string `json:"caption,omitempty"`
}
```

- [ ] **Step 2: Rodar a verificação e checar ausência**

Run: `go test ./internal/infrastructure/webhook -v`
Expected: PASS.
Run: `Select-String -Path internal\infrastructure\webhook\*.go -Pattern 'MediaPayload'`
Expected: sem saída.

### Task 89: SDK Go — recursos de envio com envelope `data` e `content`

**Depends on:** [14, 37]

**Files:**
- Modify: `sdks/go/linktor.go:290-355`

**Verify:** `go -C sdks/go test ./...` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `types.SendMessageInput` (Task 14), `types.DirectSendInput` (Task 37).
- Produces: `SendDirect`/`SendMessage` decodificam `{success,data}`; `SendMessage` envia `content`/`content_type`/`attachments`; `SendText` usa `Content` + `ContentType: "text"`.

- [ ] **Step 1: Atualizar os dois recursos**

```go
func (r *MessagesResource) SendDirect(ctx context.Context, input *types.DirectSendInput) (*types.DirectSendResult, error) {
	var env struct {
		Data types.DirectSendResult `json:"data"`
	}
	err := r.client.post(ctx, "/messages/send", input, &env)
	return &env.Data, err
}
```

```go
// SendMessage sends a message
func (r *ConversationsResource) SendMessage(ctx context.Context, conversationID string, input *types.SendMessageInput) (*types.Message, error) {
	var env struct {
		Data types.Message `json:"data"`
	}
	err := r.client.post(ctx, "/conversations/"+conversationID+"/messages", input, &env)
	return &env.Data, err
}

// SendText sends a text message
func (r *ConversationsResource) SendText(ctx context.Context, conversationID, text string) (*types.Message, error) {
	return r.SendMessage(ctx, conversationID, &types.SendMessageInput{Content: text, ContentType: "text"})
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go -C sdks/go test ./...`
Expected: PASS.

## Phase 4: Worker adaptativo, adapters com capabilities centralizadas e testes de senders/handlers

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 15 tasks, one subagent each, dispatched as they become available.

### Task 90: Handler REST faz round-trip de anexos com `position`

**Depends on:** [1, 65]

**Files:**
- Modify: `internal/api/handlers/message_test.go:297-...` (adicionar teste ao final)

**Verify:** `go test ./internal/api/handlers -run TestMessageSendAndGet_AttachmentsRoundTripWithPositions -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `MessageHandler.Send`/`Get` e `MessageService.Send` (Task 65), `entity.MessageAttachment` (Task 1).
- Produces: teste que envia dois anexos pelo POST real (via service) e lê a resposta e o GET com `position`/`delivery_status` ordenados — não apenas um mock pronto de GET.

- [ ] **Step 1: Adicionar o teste**

```go
func TestMessageSendAndGet_AttachmentsRoundTripWithPositions(t *testing.T) {
	handler, msgRepo, convRepo, channelRepo, contactRepo, _ := setupMessageHandler()
	seedConversation(convRepo, "conv-1", "tenant-1", entity.ConversationStatusOpen)
	channelRepo.Channels["channel-1"] = &entity.Channel{
		ID: "channel-1", TenantID: "tenant-1", Type: entity.ChannelTypeWhatsApp,
	}
	contactRepo.Contacts["contact-1"] = &entity.Contact{
		ID: "contact-1", TenantID: "tenant-1", Name: "Test Contact", Phone: "+5511999999999",
	}

	payload := SendMessageRequest{
		ContentType: "image",
		Content:     "duas fotos",
		Attachments: []MessageAttachmentReq{
			{URL: "https://cdn/1.png", Type: "image", Filename: "1.png", MimeType: "image/png", SizeBytes: 10},
			{URL: "https://cdn/2.png", Type: "image", Filename: "2.png", MimeType: "image/png", SizeBytes: 20},
		},
	}
	body, _ := json.Marshal(payload)

	c, w := newMessageAuthContext()
	c.Params = gin.Params{{Key: "id", Value: "conv-1"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/conversations/conv-1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handler.Send(c)

	require.Equal(t, http.StatusCreated, w.Code)
	resp := parseMessageResponse(t, w)
	require.True(t, resp.Success)
	data, ok := resp.Data.(map[string]interface{})
	require.True(t, ok)
	attachments, ok := data["attachments"].([]interface{})
	require.True(t, ok)
	require.Len(t, attachments, 2)
	first := attachments[0].(map[string]interface{})
	second := attachments[1].(map[string]interface{})
	assert.Equal(t, float64(0), first["position"])
	assert.Equal(t, "https://cdn/1.png", first["url"])
	assert.Equal(t, "pending", first["delivery_status"])
	assert.Equal(t, float64(1), second["position"])
	assert.Equal(t, "https://cdn/2.png", second["url"])

	// Round-trip pela leitura: a mensagem persistida no mock devolve os mesmos anexos na ordem.
	msgID := data["id"].(string)
	require.NotNil(t, msgRepo.Messages[msgID])
	require.Len(t, msgRepo.Messages[msgID].Attachments, 2)

	c2, w2 := newMessageAuthContext()
	c2.Params = gin.Params{{Key: "id", Value: msgID}}
	c2.Request = httptest.NewRequest(http.MethodGet, "/messages/"+msgID, nil)
	handler.Get(c2)
	require.Equal(t, http.StatusOK, w2.Code)
	resp2 := parseMessageResponse(t, w2)
	data2 := resp2.Data.(map[string]interface{})
	atts2 := data2["attachments"].([]interface{})
	require.Len(t, atts2, 2)
	assert.Equal(t, float64(0), atts2[0].(map[string]interface{})["position"])
	assert.Equal(t, float64(1), atts2[1].(map[string]interface{})["position"])
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/api/handlers -run TestMessageSendAndGet_AttachmentsRoundTripWithPositions -v`
Expected: PASS.

### Task 91: Testes unitários do `planDelivery`

**Depends on:** [1, 22, 61]

**Files:**
- Create: `internal/outbound/plan_test.go`

**Verify:** `go test ./internal/outbound -run TestPlanDelivery -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `planDelivery`, `DeliveryUnit` (Task 61), `plugin.CapabilitiesFor` (Task 22), `entity.AttachmentDeliveryProgress` (Task 1).
- Produces: cobertura de legado `media_url`, individual, combinado, quebra por `MaxTotalMediaSize`/`MaxAttachments` (incluindo Base64 do e-mail e corpo da MMS), álbuns/grupos contíguos Telegram com barreira de item resolvido, lote de imagens Meta, validação URL/tamanho/MIME/tipo, normalização do tipo, caption na primeira unidade original, conteúdo estruturado (`QuickReplies`) e áudio WhatsApp com legenda separada em unidade `OutboundPreludeID` (identidade/progresso e `First`), skip de progresso resolvido e retorno vazio quando tudo está resolvido.

- [ ] **Step 1: Escrever os testes**

```go
package outbound

import (
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func planAtt(id, typ, url string, size int64) nats.AttachmentData {
	mime := "application/pdf"
	switch typ {
	case "image":
		mime = "image/png"
	case "video":
		mime = "video/mp4"
	case "audio":
		mime = "audio/ogg"
	}
	return nats.AttachmentData{
		ID: id, Type: typ, URL: url, Filename: "f" + id + "." + typ,
		MimeType: mime, SizeBytes: size,
	}
}

func planRaw(channelType, caption string, atts ...nats.AttachmentData) *nats.OutboundMessage {
	return &nats.OutboundMessage{
		ID: "msg-1", ChannelID: "ch-1", ChannelType: channelType,
		RecipientID: "5511999", ContentType: "text", Content: caption,
		Attachments: atts,
	}
}

func progressOf(id, status string) entity.AttachmentDeliveryProgress {
	return entity.AttachmentDeliveryProgress{ID: id, Status: status}
}

func TestPlanDelivery_WithoutAttachmentsKeepsLegacyBehavior(t *testing.T) {
	raw := &nats.OutboundMessage{
		ChannelType: "whatsapp", ContentType: "image", Content: "cap",
		Metadata: map[string]string{"media_url": "https://cdn/legacy.jpg"},
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	media, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "https://cdn/legacy.jpg", media.URL)
	assert.Equal(t, "cap", media.Caption)

	textRaw := &nats.OutboundMessage{ChannelType: "whatsapp", ContentType: "text", Content: "hi"}
	units, err = planDelivery(textRaw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	txt, ok := units[0].Content.(Text)
	require.True(t, ok)
	assert.Equal(t, "hi", txt.Body)
}

func TestPlanDelivery_IndividualChannelOneUnitPerAttachment(t *testing.T) {
	raw := planRaw("whatsapp", "caption",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "image", "https://cdn/2.png", 10),
		planAtt("a3", "document", "https://cdn/3.pdf", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 3)
	wantIDs := []string{"a1", "a2", "a3"}
	wantCaps := []string{"caption", "", ""}
	for i, u := range units {
		require.Nil(t, u.Err)
		media, ok := u.Content.(Media)
		require.True(t, ok)
		assert.Equal(t, wantCaps[i], media.Caption)
		assert.Equal(t, []string{wantIDs[i]}, u.AttachmentIDs)
	}
}

func TestPlanDelivery_CombinedChannelSingleMediaGroup(t *testing.T) {
	raw := planRaw("email", "corpo",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "document", "https://cdn/2.pdf", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("email"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "corpo", group.Caption)
	require.Len(t, group.Items, 2)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)
}

func TestPlanDelivery_CombinedChannelBreaksOnMaxAttachments(t *testing.T) {
	var atts []nats.AttachmentData
	for i := 0; i < 12; i++ {
		id := "a" + string(rune('a'+i))
		atts = append(atts, planAtt(id, "image", "https://cdn/x.png", 10))
	}
	raw := planRaw("email", "corpo", atts...)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("email"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	first, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Len(t, first.Items, 10)
	assert.Equal(t, "corpo", first.Caption)
	second, ok := units[1].Content.(MediaGroup)
	require.True(t, ok)
	assert.Len(t, second.Items, 2)
	assert.Equal(t, "", second.Caption)
}

func TestPlanDelivery_EmailBudgetIncludesFramingAndHTML(t *testing.T) {
	const mib = int64(1 << 20)
	caps := plugin.CapabilitiesFor("email")
	a18 := planAtt("a1", "document", "https://cdn/1.pdf", 18*mib) // Base64 = 24 MiB
	a1m := planAtt("a2", "document", "https://cdn/2.pdf", 786432) // Base64 = 1 MiB
	raw := planRaw("email", "", a18, a1m)
	units, err := planDelivery(raw, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 2, "25 MiB de Base64 sozinho não deixa espaço para MIME e CRLF")

	fits := planRaw("email", "curto",
		planAtt("a1", "document", "https://cdn/1.pdf", 17*mib),
		planAtt("a2", "document", "https://cdn/2.pdf", mib))
	units, err = planDelivery(fits, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.IsType(t, MediaGroup{}, units[0].Content)

	fits.Metadata = map[string]string{"html_body": strings.Repeat("=", 96<<10)}
	units, err = planDelivery(fits, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 2, "o HTML quebra um lote que caberia com o texto curto")
	require.NoError(t, units[0].Err)
	require.NoError(t, units[1].Err)
	assert.True(t, units[0].First)
	assert.False(t, units[1].First)

	// 18 MiB brutos passam; 18 MiB + 1 excede o limite por arquivo.
	overPerFile := planRaw("email", "", planAtt("big", "document", "https://cdn/big.pdf", 18*mib+1))
	units, err = planDelivery(overPerFile, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.Error(t, units[0].Err)
	assert.Contains(t, units[0].Err.Error(), "18 MB")
}

func TestPlanDelivery_SMSBudgetReservesBody(t *testing.T) {
	const mib = int64(1 << 20)
	caps := plugin.CapabilitiesFor("sms")
	body := "abc" // 3 bytes
	// 3 MiB + (5 MiB - 3 MiB - 3 bytes) + 3 bytes de corpo = 5 MiB exatos.
	a1 := planAtt("a1", "image", "https://cdn/1.png", 3*mib)
	a2 := planAtt("a2", "image", "https://cdn/2.png", 5*mib-3*mib-int64(len(body)))
	raw := planRaw("sms", body, a1, a2)
	units, err := planDelivery(raw, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)
	assert.Equal(t, body, group.Caption)

	// +1 byte no próximo anexo quebra o lote.
	raw3 := planRaw("sms", body, a1, a2, planAtt("a3", "image", "https://cdn/3.png", 1))
	units, err = planDelivery(raw3, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	assert.Equal(t, []string{"a3"}, units[1].AttachmentIDs)

	// Um único anexo de 5 MiB + corpo não cabe nem sozinho.
	alone := planRaw("sms", body, planAtt("only", "image", "https://cdn/only.png", 5*mib))
	units, err = planDelivery(alone, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.Error(t, units[0].Err)
	assert.Contains(t, units[0].Err.Error(), "limite total")
}

func TestPlanDelivery_TelegramGroupsContiguousStreaksWithoutReordering(t *testing.T) {
	raw := planRaw("telegram", "álbum",
		planAtt("a1", "image", "https://cdn/1.jpg", 10),
		planAtt("a2", "image", "https://cdn/2.jpg", 10),
		planAtt("a3", "document", "https://cdn/3.pdf", 10),
		planAtt("a4", "image", "https://cdn/4.jpg", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("telegram"), nil)
	require.NoError(t, err)
	require.Len(t, units, 3)

	first, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "álbum", first.Caption)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)

	doc, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaDocument, doc.Type)
	assert.Equal(t, "", doc.Caption)

	last, ok := units[2].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaImage, last.Type)
	assert.Equal(t, []string{"a4"}, units[2].AttachmentIDs)
}

func TestPlanDelivery_TelegramCapsGroupAtMaxItems(t *testing.T) {
	var atts []nats.AttachmentData
	for i := 0; i < 11; i++ {
		id := "i" + string(rune('a'+i))
		atts = append(atts, planAtt(id, "image", "https://cdn/x.jpg", 10))
	}
	raw := planRaw("telegram", "cap", atts...)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("telegram"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Len(t, group.Items, 10)
	tail, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "", tail.Caption)
}

func TestPlanDelivery_TelegramDoesNotGroupAcrossResolvedItem(t *testing.T) {
	raw := planRaw("telegram", "cap",
		planAtt("a1", "image", "https://cdn/1.jpg", 10),
		planAtt("a2", "image", "https://cdn/2.jpg", 10),
		planAtt("a3", "image", "https://cdn/3.jpg", 10),
	)
	progress := []entity.AttachmentDeliveryProgress{progressOf("a2", "sent")}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("telegram"), progress)
	require.NoError(t, err)
	require.Len(t, units, 2, "[a1, a2(resolvido), a3] não pode virar um álbum")
	first, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a1"}, units[0].AttachmentIDs)
	assert.Equal(t, "cap", first.Caption)
	second, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a3"}, units[1].AttachmentIDs)
	assert.Equal(t, "", second.Caption)
}

func TestPlanDelivery_MetaImageBatchAndIndividualNonImage(t *testing.T) {
	raw := planRaw("facebook", "lote",
		planAtt("a1", "image", "https://cdn/1.jpg", 10),
		planAtt("a2", "image", "https://cdn/2.jpg", 10),
		planAtt("a3", "video", "https://cdn/3.mp4", 10),
		planAtt("a4", "image", "https://cdn/4.jpg", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("facebook"), nil)
	require.NoError(t, err)
	require.Len(t, units, 3)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "lote", group.Caption)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)
	video, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaVideo, video.Type)
	assert.Equal(t, "", video.Caption)
	single, ok := units[2].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a4"}, units[2].AttachmentIDs)
	_ = single
}

func TestPlanDelivery_ValidationErrorsBecomeFailedUnits(t *testing.T) {
	const mib = int64(1 << 20)
	badMime := nats.AttachmentData{
		ID: "bad-mime", Type: "image", URL: "https://cdn/bad.gif",
		Filename: "bad.gif", MimeType: "image/gif", SizeBytes: 10,
	}
	badSize := nats.AttachmentData{
		ID: "bad-size", Type: "image", URL: "https://cdn/big.png",
		Filename: "big.png", MimeType: "image/png", SizeBytes: 6 * mib,
	}
	badURL := nats.AttachmentData{
		ID: "no-url", Type: "image", URL: "", Filename: "no-url.png", MimeType: "image/png", SizeBytes: 10,
	}
	negative := nats.AttachmentData{
		ID: "neg", Type: "image", URL: "https://cdn/neg.png", Filename: "neg.png", MimeType: "image/png", SizeBytes: -1,
	}
	raw := planRaw("whatsapp_official", "ok",
		planAtt("ok1", "image", "https://cdn/ok.png", 10),
		badMime,
		badSize,
		badURL,
		negative,
		planAtt("ok2", "image", "https://cdn/ok2.png", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp_official"), nil)
	require.NoError(t, err)
	require.Len(t, units, 6)

	first, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "ok", first.Caption)
	require.Nil(t, units[0].Err)

	require.Error(t, units[1].Err)
	assert.Contains(t, units[1].Err.Error(), "image/gif")
	require.Error(t, units[2].Err)
	assert.Contains(t, units[2].Err.Error(), "big.png")
	assert.Contains(t, units[2].Err.Error(), "5 MB")
	require.Error(t, units[3].Err)
	assert.Contains(t, units[3].Err.Error(), "sem URL")
	require.Error(t, units[4].Err)
	assert.Contains(t, units[4].Err.Error(), "tamanho inválido")

	last, ok := units[5].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "", last.Caption)
}

func TestPlanDelivery_CaptionStaysWithOriginalFirstAttachmentOnly(t *testing.T) {
	raw := planRaw("whatsapp", "legenda",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "image", "https://cdn/2.png", 10),
	)
	progress := []entity.AttachmentDeliveryProgress{
		{ID: "a1", Status: "sent", ExternalID: "ext-1"},
		progressOf("a2", "pending"),
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), progress)
	require.NoError(t, err)
	require.Len(t, units, 1)
	media, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a2"}, units[0].AttachmentIDs)
	assert.Equal(t, "", media.Caption, "legenda não pode migrar para o anexo restante")

	allResolved := []entity.AttachmentDeliveryProgress{
		{ID: "a1", Status: "sent", ExternalID: "ext-1"},
		{ID: "a2", Status: "failed", Error: "boom"},
	}
	units, err = planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), allResolved)
	require.NoError(t, err)
	assert.Empty(t, units)
}

func TestPlanDelivery_StructuredContentPreservesQuickReplies(t *testing.T) {
	raw := planRaw("webchat", "Escolha", planAtt("a1", "image", "https://cdn/1.png", 10))
	raw.ContentType = "interactive"
	raw.Metadata = map[string]string{
		"interactive_body": "Escolha",
		"quick_replies":    `[{"id":"sim","title":"Sim"},{"id":"nao","title":"Não"}]`,
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("webchat"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	inter, ok := units[0].Content.(Interactive)
	require.True(t, ok, "botões devem sobreviver quando há anexos")
	assert.Len(t, inter.Buttons, 2)
	assert.Empty(t, units[0].AttachmentIDs)
	media, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "", media.Caption, "corpo já saiu na unidade estruturada")
	assert.Equal(t, []string{"a1"}, units[1].AttachmentIDs)
}

func TestPlanDelivery_PreviouslyResolvedPreludeIsNotReplanned(t *testing.T) {
	raw := planRaw("webchat", "Escolha", planAtt("a1", "image", "https://cdn/1.png", 10))
	raw.ContentType = "interactive"
	raw.Metadata = map[string]string{"quick_replies": `[{"id":"sim","title":"Sim"}]`}
	caps := plugin.CapabilitiesFor("webchat")
	for _, status := range []string{"sent", "failed"} {
		t.Run(status, func(t *testing.T) {
			units, err := planDelivery(raw, caps, []entity.AttachmentDeliveryProgress{
				{ID: entity.OutboundPreludeID, Status: status},
			})
			require.NoError(t, err)
			require.Len(t, units, 1)
			assert.False(t, units[0].First)
			assert.Equal(t, []string{"a1"}, units[0].progressIDs())

			units, err = planDelivery(raw, caps, []entity.AttachmentDeliveryProgress{
				{ID: "a1", Status: status},
			})
			require.NoError(t, err)
			require.Len(t, units, 1)
			assert.True(t, units[0].First)
			assert.Equal(t, []string{entity.OutboundPreludeID}, units[0].progressIDs())
		})
	}
}

func TestPlanDelivery_WhatsAppAudioCaptionBecomesTextUnit(t *testing.T) {
	raw := planRaw("whatsapp", "ouve isso",
		nats.AttachmentData{
			ID: "a1", Type: "audio", URL: "https://cdn/a.ogg",
			Filename: "a.ogg", MimeType: "audio/ogg", SizeBytes: 10,
		},
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	txt, ok := units[0].Content.(Text)
	require.True(t, ok)
	assert.Equal(t, "ouve isso", txt.Body)
	assert.Empty(t, units[0].AttachmentIDs)
	media, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaAudio, media.Type)
	assert.Equal(t, "", media.Caption)
	assert.Equal(t, []string{"a1"}, units[1].AttachmentIDs)
}

func TestPlanDelivery_NormalizesTypeForValidationAndMedia(t *testing.T) {
	raw := planRaw("whatsapp", "cap",
		nats.AttachmentData{
			ID: "a1", Type: "IMAGE", URL: "https://cdn/1.png",
			Filename: "1.png", MimeType: "image/png", SizeBytes: 10,
		},
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.Nil(t, units[0].Err)
	media, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaImage, media.Type)
}

func TestPlanDelivery_SkipsResolvedAndReturnsNilWhenAllResolved(t *testing.T) {
	raw := planRaw("whatsapp", "cap",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "image", "https://cdn/2.png", 10),
		planAtt("a3", "image", "https://cdn/3.png", 10),
	)
	progress := []entity.AttachmentDeliveryProgress{
		{ID: "a1", Status: "sent"},
		{ID: "a2", Status: "sent"},
		{ID: "a3", Status: "pending"},
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), progress)
	require.NoError(t, err)
	require.Len(t, units, 1)
	assert.Equal(t, []string{"a3"}, units[0].AttachmentIDs)
	first := units[0].Content.(Media)
	assert.Equal(t, "", first.Caption)

	assert.Empty(t, func() []DeliveryUnit {
		all := []entity.AttachmentDeliveryProgress{
			{ID: "a1", Status: "sent"}, {ID: "a2", Status: "sent"}, {ID: "a3", Status: "failed", Error: "x"},
		}
		u, _ := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), all)
		return u
	}())
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/outbound -run TestPlanDelivery -v`
Expected: PASS.

### Task 92: Worker entrega unidades, rastreia progresso e agrega status

**Depends on:** [1, 4, 5, 7, 22, 23, 61]

**Files:**
- Modify: `internal/outbound/worker.go:1-233`

**Verify:** `go test ./internal/outbound -v` — Expected: PASS (testes existentes de translate/guard/logging/sign continuam verdes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `planDelivery`/`DeliveryUnit` (Task 61), `metrics.RecordAdaptiveDelivery`/modes (Task 7), `plugin.CapabilitiesFor`/`BridgeCapabilities` (Task 22), `nats.AttachmentData.ID` (Task 5).
- Produces: interface `outbound.DeliveryTracker{MarkAttachmentsDelivered(ctx, messageID string, attachmentIDs []string, externalID string) error; MarkAttachmentsFailed(ctx, messageID string, attachmentIDs []string, errMsg string) error; AttachmentDeliveryProgress(ctx, messageID string) ([]entity.AttachmentDeliveryProgress, error)}`; `(*Worker).SetDeliveryTracker(DeliveryTracker)`; `handle` adaptativo por unidades que rastreia também a unidade inicial sem anexo (`OutboundPreludeID`), propaga erro de progresso/publicação (NAK), finaliza o ramo de erro do resolver pelo resultado acumulado, preserva legenda/ID externo originais (inclusive em `failed`), separa bridge/desconhecido e registra log/métrica dos modos `combined`/`grouped`/`split`.

- [ ] **Step 1: Rodar o baseline**

Run: `go test ./internal/outbound -v`
Expected: PASS.

- [ ] **Step 2: Atualizar imports, struct e adicionar interface/setter**

Imports de `worker.go`:

```go
import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/metrics"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)
```

Antes de `type Worker struct`:

```go
// DeliveryTracker persists per-attachment delivery progress and returns the
// full ordered progress so a redelivery can skip resolved items while keeping
// the original caption owner and accumulated message outcome.
type DeliveryTracker interface {
	MarkAttachmentsDelivered(ctx context.Context, messageID string, attachmentIDs []string, externalID string) error
	MarkAttachmentsFailed(ctx context.Context, messageID string, attachmentIDs []string, errMsg string) error
	AttachmentDeliveryProgress(ctx context.Context, messageID string) ([]entity.AttachmentDeliveryProgress, error)
}
```

Adicionar campo em `Worker`:

```go
	tracker      DeliveryTracker      // optional; nil disables durable per-unit progress
```

Adicionar setter após `SetMediaURLSigner`:

```go
// SetDeliveryTracker attaches the durable per-attachment progress tracker.
// Optional; nil keeps legacy behavior (campaigns/tests).
func (w *Worker) SetDeliveryTracker(t DeliveryTracker) { w.tracker = t }
```

- [ ] **Step 3: Substituir `handle`, `recordSuccess`, `recordFailure`, `publishStatus` e adicionar helpers**

```go
type unitFailure struct {
	index int
	unit  DeliveryUnit
	err   error
}

// handle delivers one outbound message. Its return value drives NATS ack/nak:
//   - nil            -> ack (delivered, or permanently failed and recorded)
//   - non-nil error  -> nak  -> redelivered (transient failure or progress/status not persisted)
//
// Residual window: the provider may have accepted a unit before its receipt is
// persisted; a retry after that failure can resend that unit. Delivery is
// at-least-once, never exactly-once.
func (w *Worker) handle(ctx context.Context, raw *nats.OutboundMessage) error {
	start := time.Now()

	// Honor a campaign cancellation that landed after enqueue.
	if raw.Metadata != nil && raw.Metadata["campaign_id"] != "" && w.campaignRepo != nil {
		if c, err := w.campaignRepo.FindByID(ctx, raw.Metadata["campaign_id"]); err == nil && c.Status == entity.CampaignStatusCancelled {
			return nil // ack and drop; campaign was cancelled
		}
	}

	msg := translate(raw)
	caps := plugin.DeliveryCapabilitiesFor(raw.ChannelType)
	if len(raw.Attachments) > 0 && caps == nil {
		omitted := len(raw.Attachments) - 1
		if omitted < 0 {
			omitted = 0
		}
		logger.Warn("outbound: capability desconhecida; fallback legado envia somente o primeiro anexo",
			zap.String("channel_type", raw.ChannelType),
			zap.String("message_id", msg.ID),
			zap.Int("attachments", len(raw.Attachments)),
			zap.Int("omitted_attachments", omitted))
		w.logActivity(ctx, entity.LogLevelWarn, raw, msg,
			fmt.Sprintf("Capability desconhecida para %s: fallback legado envia somente o primeiro anexo (%d omitido(s))", raw.ChannelType, omitted))
	}

	trackable := w.tracker != nil && msg.CampaignRecipientID == "" &&
		len(raw.Attachments) > 0 && caps != nil && allAttachmentIDsPresent(raw.Attachments)
	if len(raw.Attachments) > 0 && w.tracker != nil && msg.CampaignRecipientID == "" && !trackable && caps != nil {
		logger.Warn("outbound: payload sem id de anexo; progresso por unidade desabilitado")
	}
	var progress []entity.AttachmentDeliveryProgress
	if trackable {
		loaded, err := w.tracker.AttachmentDeliveryProgress(ctx, raw.ID)
		if err != nil {
			logger.Warn("outbound: falha ao ler progresso dos anexos de " + raw.ID + ": " + err.Error())
			return err
		}
		progress = orderedProgress(raw, caps, loaded)
	}

	units, err := planDelivery(raw, caps, progress)
	if err != nil {
		return err
	}

	if len(units) == 0 {
		if trackable {
			// Nothing pending: close the message from the accumulated persisted
			// progress (e.g. previous attempt persisted units but failed to publish).
			return w.finalizeFromProgress(ctx, raw, msg, progress, "", start)
		}
		return nil
	}

	if len(raw.Attachments) > 0 && caps != nil {
		mode := deliveryMode(units, caps)
		metrics.RecordAdaptiveDelivery(raw.ChannelType, mode)
		logger.Info("outbound: plano adaptativo",
			zap.String("channel_type", raw.ChannelType),
			zap.String("message_id", msg.ID),
			zap.String("mode", mode),
			zap.Int("units", len(units)),
			zap.Int("attachments", len(raw.Attachments)))
		if mode != metrics.AdaptiveModeSingle {
			w.logActivity(ctx, entity.LogLevelInfo, raw, msg,
				fmt.Sprintf("Envio adaptativo: mode=%s units=%d attachments=%d", mode, len(units), len(raw.Attachments)))
		}
	}

	sender, err := w.resolver.For(ctx, msg.ChannelID)
	if err != nil {
		w.logActivity(ctx, entity.LogLevelError, raw, msg, "Envio falhou: canal sem remetente configurado — "+err.Error())
		logger.Error("outbound: cannot resolve sender for channel " + msg.ChannelID + ": " + err.Error())
		if trackable {
			for _, u := range units {
				ids := u.progressIDs()
				if merr := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, err.Error()); merr != nil {
					return merr
				}
				progress = markProgress(progress, ids, "failed", "", err.Error())
			}
			return w.finalizeFromProgress(ctx, raw, msg, progress, "", start)
		}
		metrics.RecordOutbound(raw.ChannelType, metrics.ResultFailed, start)
		return w.recordFailure(ctx, raw, msg, err.Error(), "", "")
	}

	var failures []unitFailure
	var firstExternalID string
	blockedReason := ""

	for i, unit := range units {
		ids := unit.progressIDs()
		if unit.Err != nil {
			if trackable {
				if merr := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, unit.Err.Error()); merr != nil {
					logger.Warn("outbound: falha ao marcar anexos falhos de " + msg.ID + ": " + merr.Error())
					return merr
				}
				progress = markProgress(progress, ids, "failed", "", unit.Err.Error())
			}
			failures = append(failures, unitFailure{index: i, unit: unit, err: unit.Err})
			w.logActivity(ctx, entity.LogLevelError, raw, msg, "Envio falhou (permanente): "+unit.Err.Error())
			logger.Error("outbound: permanent validation failure for " + msg.ID + ": " + unit.Err.Error())
			continue
		}

		unitMsg := *msg
		unitMsg.Content = w.signContent(unit.Content)
		unitMsg.Metadata = unitMetadata(msg.Metadata, unit.First)

		if err := w.limiter.wait(ctx, msg.ChannelID); err != nil {
			return err
		}

		receipt, err := sender.Send(ctx, &unitMsg)
		if err != nil {
			if IsPermanent(err) {
				if trackable {
					if merr := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, err.Error()); merr != nil {
						logger.Warn("outbound: falha ao marcar anexos falhos de " + msg.ID + ": " + merr.Error())
						return merr
					}
					progress = markProgress(progress, ids, "failed", "", err.Error())
				}
				failures = append(failures, unitFailure{index: i, unit: unit, err: err})
				if reason, blocked := BlockedReason(err); blocked {
					if blockedReason == "" {
						blockedReason = reason
					}
					w.logBlocked(ctx, raw, msg, reason, err.Error())
				} else {
					w.logActivity(ctx, entity.LogLevelError, raw, msg, "Envio falhou (permanente): "+err.Error())
				}
				logger.Error("outbound: permanent send failure for " + msg.ID + ": " + err.Error())
				continue
			}
			w.logActivity(ctx, entity.LogLevelWarn, raw, msg, "Envio falhou (temporário, será reenviado): "+err.Error())
			logger.Warn("outbound: transient send failure for " + msg.ID + ", will retry: " + err.Error())
			return err
		}

		if unit.First {
			firstExternalID = receipt.ProviderMessageID
		}
		if trackable {
			if merr := w.tracker.MarkAttachmentsDelivered(ctx, raw.ID, ids, receipt.ProviderMessageID); merr != nil {
				logger.Warn("outbound: falha ao marcar anexos entregues de " + msg.ID + ": " + merr.Error())
				return merr
			}
			progress = markProgress(progress, ids, "sent", receipt.ProviderMessageID, "")
		}
	}

	if trackable {
		return w.finalizeFromProgress(ctx, raw, msg, progress, blockedReason, start)
	}

	if len(failures) > 0 {
		reason := aggregateFailures(failures, len(units))
		metrics.RecordOutbound(raw.ChannelType, metrics.ResultFailed, start)
		if rerr := w.recordFailure(ctx, raw, msg, reason, firstExternalID, blockedReason); rerr != nil {
			return rerr
		}
		logger.Error("outbound: message " + msg.ID + " failed: " + reason)
		return nil
	}

	metrics.RecordOutbound(raw.ChannelType, metrics.ResultSent, start)
	if rerr := w.recordSuccess(ctx, raw, msg, &Receipt{ProviderMessageID: firstExternalID}); rerr != nil {
		return rerr
	}
	if msg.CampaignRecipientID == "" {
		w.logActivity(ctx, entity.LogLevelInfo, raw, msg, "Mensagem entregue ao canal")
	}
	return nil
}

func (w *Worker) finalizeFromProgress(ctx context.Context, raw *nats.OutboundMessage, msg *Message, progress []entity.AttachmentDeliveryProgress, blockedReason string, start time.Time) error {
	if reason, failed := progressFailures(raw, progress); failed {
		metrics.RecordOutbound(raw.ChannelType, metrics.ResultFailed, start)
		if rerr := w.recordFailure(ctx, raw, msg, reason, firstUnitExternalID(progress), blockedReason); rerr != nil {
			return rerr
		}
		logger.Error("outbound: message " + msg.ID + " failed: " + reason)
		return nil
	}
	metrics.RecordOutbound(raw.ChannelType, metrics.ResultSent, start)
	if rerr := w.recordSuccess(ctx, raw, msg, &Receipt{ProviderMessageID: firstUnitExternalID(progress)}); rerr != nil {
		return rerr
	}
	if msg.CampaignRecipientID == "" {
		w.logActivity(ctx, entity.LogLevelInfo, raw, msg, "Mensagem entregue ao canal")
	}
	return nil
}

func orderedProgress(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities, loaded []entity.AttachmentDeliveryProgress) []entity.AttachmentDeliveryProgress {
	byID := make(map[string]entity.AttachmentDeliveryProgress, len(loaded))
	for _, p := range loaded {
		byID[p.ID] = p
	}
	out := make([]entity.AttachmentDeliveryProgress, 0, len(raw.Attachments)+1)
	if deliveryPrelude(raw, caps) != nil {
		p, ok := byID[entity.OutboundPreludeID]
		if !ok {
			p = entity.AttachmentDeliveryProgress{ID: entity.OutboundPreludeID, Status: "pending"}
		}
		out = append(out, p)
	}
	for _, att := range raw.Attachments {
		if att.ID == "" {
			continue
		}
		p, ok := byID[att.ID]
		if !ok {
			p = entity.AttachmentDeliveryProgress{ID: att.ID, Status: "pending"}
		}
		out = append(out, p)
	}
	return out
}

func markProgress(progress []entity.AttachmentDeliveryProgress, ids []string, status, externalID, errMsg string) []entity.AttachmentDeliveryProgress {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	for i := range progress {
		if set[progress[i].ID] {
			progress[i].Status = status
			progress[i].ExternalID = externalID
			progress[i].Error = errMsg
		}
	}
	return progress
}

func progressFailures(raw *nats.OutboundMessage, progress []entity.AttachmentDeliveryProgress) (string, bool) {
	names := make(map[string]string, len(raw.Attachments))
	for _, a := range raw.Attachments {
		if a.ID != "" {
			names[a.ID] = a.Filename
		}
	}
	var parts []string
	for _, p := range progress {
		if p.Status != "failed" {
			continue
		}
		label := p.ID
		if p.ID == entity.OutboundPreludeID {
			label = "corpo"
		}
		if n := names[p.ID]; n != "" {
			label = n
		}
		parts = append(parts, fmt.Sprintf("unit (%s): %s", label, p.Error))
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "; "), true
}

// firstUnitExternalID returns the provider id of the original first unit only.
// It never substitutes a later unit's id when the first unit has no receipt.
func firstUnitExternalID(progress []entity.AttachmentDeliveryProgress) string {
	if len(progress) == 0 {
		return ""
	}
	first := progress[0]
	if first.Status == "sent" && first.ExternalID != "" {
		return first.ExternalID
	}
	return ""
}

func unitMetadata(base map[string]string, first bool) map[string]string {
	out := make(map[string]string, len(base))
	for k, v := range base {
		out[k] = v
	}
	if !first {
		// Body HTML belongs to the first unit only; routing/threading keys
		// (subject, in_reply_to, references, reply_to, cc, bcc, messaging_type,
		// message_tag, service_url, campaign ids) stay on every unit.
		delete(out, "html_body")
	}
	return out
}

func allAttachmentIDsPresent(atts []nats.AttachmentData) bool {
	if len(atts) == 0 {
		return false
	}
	for _, a := range atts {
		if a.ID == "" {
			return false
		}
	}
	return true
}

func aggregateFailures(failures []unitFailure, totalUnits int) string {
	if len(failures) == 1 && totalUnits == 1 {
		return failures[0].err.Error()
	}
	parts := make([]string, 0, len(failures))
	for _, f := range failures {
		parts = append(parts, fmt.Sprintf("unit %d (%s): %v", f.index+1, unitLabel(f.unit), f.err))
	}
	return strings.Join(parts, "; ")
}

func unitLabel(u DeliveryUnit) string {
	var names []string
	switch c := u.Content.(type) {
	case Media:
		if c.Filename != "" {
			names = append(names, c.Filename)
		}
	case MediaGroup:
		for _, item := range c.Items {
			if item.Filename != "" {
				names = append(names, item.Filename)
			}
		}
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	return strings.Join(u.AttachmentIDs, ", ")
}

func deliveryMode(units []DeliveryUnit, caps *plugin.ChannelCapabilities) string {
	if caps != nil && len(caps.MediaGroupRules) > 0 {
		for _, u := range units {
			if _, ok := u.Content.(MediaGroup); ok {
				return metrics.AdaptiveModeGrouped
			}
		}
	}
	if len(units) > 1 {
		return metrics.AdaptiveModeSplit
	}
	if len(units) == 1 {
		if _, ok := units[0].Content.(MediaGroup); ok {
			return metrics.AdaptiveModeCombined
		}
	}
	return metrics.AdaptiveModeSingle
}

func (w *Worker) signContent(c Content) Content {
	if w.signMediaURL == nil {
		return c
	}
	switch v := c.(type) {
	case Media:
		if v.URL != "" {
			v.URL = w.signMediaURL(v.URL)
		}
		return v
	case MediaGroup:
		items := make([]Media, len(v.Items))
		for i, item := range v.Items {
			if item.URL != "" {
				item.URL = w.signMediaURL(item.URL)
			}
			items[i] = item
		}
		v.Items = items
		return v
	default:
		return c
	}
}

func (w *Worker) recordSuccess(ctx context.Context, raw *nats.OutboundMessage, msg *Message, receipt *Receipt) error {
	if msg.CampaignRecipientID != "" {
		// Campaign sends have no Message row; update the recipient directly.
		if w.campaignRepo != nil {
			return w.campaignRepo.UpdateRecipientStatus(ctx, msg.CampaignRecipientID, entity.RecipientSent, receipt.ProviderMessageID, "")
		}
		return nil
	}
	return w.publishStatus(ctx, raw, "sent", "", receipt.ProviderMessageID, "")
}

func (w *Worker) recordFailure(ctx context.Context, raw *nats.OutboundMessage, msg *Message, reason, providerID, blockedReason string) error {
	if msg.CampaignRecipientID != "" {
		if w.campaignRepo != nil {
			return w.campaignRepo.UpdateRecipientStatus(ctx, msg.CampaignRecipientID, entity.RecipientFailed, "", reason)
		}
		return nil
	}
	return w.publishStatus(ctx, raw, "failed", reason, providerID, blockedReason)
}

func (w *Worker) publishStatus(ctx context.Context, raw *nats.OutboundMessage, status, errMsg, providerID, blockedReason string) error {
	if w.publisher == nil {
		return nil
	}
	return w.publisher.PublishStatusUpdate(ctx, &nats.StatusUpdate{
		MessageID:     raw.ID,
		ExternalID:    providerID,
		ChannelType:   raw.ChannelType,
		Status:        status,
		ErrorMessage:  errMsg,
		BlockedReason: blockedReason,
		Timestamp:     time.Now(),
	})
}
```

Substituir também o corpo de `mediaTypeFromAttachment` (usado por `translate`/`mediaContent`) para usar a mesma normalização de `planDelivery`:

```go
func mediaTypeFromAttachment(att nats.AttachmentData) MediaType {
	return mediaTypeForAttachment(att)
}
```

- [ ] **Step 4: Repetir a verificação**

Run: `go test ./internal/outbound -v`
Expected: PASS.

### Task 93: Adapter Telegram usa `CapabilitiesFor`

**Depends on:** [22, 67]

**Files:**
- Modify: `internal/adapters/telegram/adapter.go:33-70`

**Verify:** `go test ./internal/adapters/telegram -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22), expectativa da Task 67.
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeTelegram))` em `ChannelInfo.Capabilities`.

- [ ] **Step 1: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeTelegram)),
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/telegram -run TestNewAdapter -v`
Expected: PASS.

### Task 94: Adapter WhatsApp Official usa `CapabilitiesFor`

**Depends on:** [22, 68]

**Files:**
- Modify: `internal/adapters/whatsapp_official/adapter.go:40-87`

**Verify:** `go test ./internal/adapters/whatsapp_official -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22), expectativa da Task 68.
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeWhatsAppOfficial))`.

- [ ] **Step 1: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeWhatsAppOfficial)),
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/whatsapp_official -run TestNewAdapter -v`
Expected: PASS.

### Task 95: Adapter Email usa `CapabilitiesFor`

**Depends on:** [22, 69]

**Files:**
- Modify: `internal/adapters/email/adapter.go:34-58`

**Verify:** `go test ./internal/adapters/email -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22), expectativa da Task 69.
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeEmail))`.

- [ ] **Step 1: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeEmail)),
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/email -run TestNewAdapter -v`
Expected: PASS.

### Task 96: Adapter Instagram usa `CapabilitiesFor`

**Depends on:** [22, 70]

**Files:**
- Modify: `internal/adapters/instagram/adapter.go:33-56`

**Verify:** `go test ./internal/adapters/instagram -run TestNewAdapter -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22), expectativa da Task 70.
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeInstagram))`.

- [ ] **Step 1: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeInstagram)),
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/instagram -run TestNewAdapter -v`
Expected: PASS.

### Task 97: Adapter RCS usa `CapabilitiesFor`

**Depends on:** [22, 71]

**Files:**
- Modify: `internal/adapters/rcs/adapter.go:32-56`

**Verify:** `go test ./internal/adapters/rcs -run TestNewAdapter_Capabilities -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22), expectativa da Task 71.
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeRCS))`.

- [ ] **Step 1: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeRCS)),
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/rcs -run TestNewAdapter_Capabilities -v`
Expected: PASS.

### Task 98: Adapter WhatsApp usa `CapabilitiesFor`

**Depends on:** [22, 72]

**Files:**
- Modify: `internal/adapters/whatsapp/adapter.go:63-103`

**Verify:** `go test ./internal/adapters/whatsapp -run TestAdapterTestSuite -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `plugin.CapabilitiesFor` (Task 22), expectativa da Task 72.
- Produces: `NewAdapter()` usa `plugin.CapabilitiesFor(string(plugin.ChannelTypeWhatsApp))`.

- [ ] **Step 1: Trocar o literal de capabilities**

Substituir todo o bloco `Capabilities: &plugin.ChannelCapabilities{ ... }` de `NewAdapter()` por:

```go
		Capabilities: plugin.CapabilitiesFor(string(plugin.ChannelTypeWhatsApp)),
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/whatsapp -run TestAdapterTestSuite -v`
Expected: PASS.

### Task 99: Testes do `SendMessageUseCase` com posição/IDs e rejeição síncrona

**Depends on:** [66]

**Files:**
- Modify: `internal/application/usecase/send_message_test.go` (adicionar testes ao final)

**Verify:** `go test ./internal/application/usecase -run 'TestSendMessageUseCase_AttachmentsPositionsAndOutboundIDs|TestSendMessageUseCase_RejectsUnsupportedAttachment' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `SendMessageUseCase.Execute` (Task 66), helpers `setupSendMessageTest`/`activeWhatsAppChannel`.
- Produces: cobertura de `Position = index`, IDs no NATS e rejeição antes de persistir/publicar.

- [ ] **Step 1: Adicionar os testes**

```go
func TestSendMessageUseCase_AttachmentsPositionsAndOutboundIDs(t *testing.T) {
	msgRepo, convRepo, chRepo, contactRepo, producer, uc := setupSendMessageTest()
	convRepo.Conversations["conv1"] = &entity.Conversation{
		ID: "conv1", TenantID: "t1", ChannelID: "ch1", ContactID: "c1",
		Status: entity.ConversationStatusOpen,
	}
	chRepo.Channels["ch1"] = activeWhatsAppChannel("t1", "ch1")
	contactRepo.Contacts["c1"] = &entity.Contact{ID: "c1", TenantID: "t1", Phone: "5511999"}

	out, err := uc.Execute(context.Background(), &SendMessageInput{
		TenantID:       "t1",
		ConversationID: "conv1",
		SenderType:     entity.SenderTypeUser,
		ContentType:    entity.ContentTypeImage,
		Content:        "duas fotos",
		Attachments: []*AttachmentInput{
			{Type: "image", URL: "https://cdn/1.png", Filename: "1.png", MimeType: "image/png", SizeBytes: 10},
			{Type: "image", URL: "https://cdn/2.png", Filename: "2.png", MimeType: "image/png", SizeBytes: 10},
		},
	})
	require.NoError(t, err)
	require.Len(out.Message.Attachments, 2)
	assert.Equal(t, 0, out.Message.Attachments[0].Position)
	assert.Equal(t, 1, out.Message.Attachments[1].Position)
	require.Len(t, msgRepo.Attachments[out.Message.ID], 2)

	require.Len(t, producer.OutboundMessages, 1)
	outboundMsg := producer.OutboundMessages[0]
	require.Len(t, outboundMsg.Attachments, 2)
	assert.Equal(t, out.Message.Attachments[0].ID, outboundMsg.Attachments[0].ID)
	assert.Equal(t, out.Message.Attachments[1].ID, outboundMsg.Attachments[1].ID)
}

func TestSendMessageUseCase_RejectsUnsupportedAttachment(t *testing.T) {
	msgRepo, convRepo, chRepo, contactRepo, producer, uc := setupSendMessageTest()
	convRepo.Conversations["conv1"] = &entity.Conversation{
		ID: "conv1", TenantID: "t1", ChannelID: "ch1", ContactID: "c1",
		Status: entity.ConversationStatusOpen,
	}
	chRepo.Channels["ch1"] = &entity.Channel{
		ID: "ch1", TenantID: "t1", Type: entity.ChannelTypeWhatsAppOfficial,
		Name: "wa", Enabled: true, ConnectionStatus: entity.ConnectionStatusConnected,
	}
	contactRepo.Contacts["c1"] = &entity.Contact{ID: "c1", TenantID: "t1", Phone: "5511999"}

	_, err := uc.Execute(context.Background(), &SendMessageInput{
		TenantID:       "t1",
		ConversationID: "conv1",
		SenderType:     entity.SenderTypeUser,
		ContentType:    entity.ContentTypeImage,
		Attachments: []*AttachmentInput{
			{Type: "image", URL: "https://cdn/bad.gif", Filename: "bad.gif", MimeType: "image/gif", SizeBytes: 10},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "image/gif")
	assert.Empty(t, msgRepo.Messages)
	assert.Empty(t, producer.OutboundMessages)

	chRepo.Channels["ch1"].Type = entity.ChannelType("whatsapp_remote")
	_, err = uc.Execute(t.Context(), &SendMessageInput{
		TenantID: "t1", ConversationID: "conv1",
		SenderType: entity.SenderTypeUser, ContentType: entity.ContentTypeImage,
		Attachments: []*AttachmentInput{
			{Type: "image", URL: "https://cdn/big.png", Filename: "big.png", MimeType: "image/png", SizeBytes: 65 << 20},
		},
	})
	require.ErrorContains(t, err, "64 MB")
	require.ErrorContains(t, err, "WhatsApp Bridge")
	assert.Empty(t, msgRepo.Messages)
	assert.Empty(t, producer.OutboundMessages)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/application/usecase -run 'TestSendMessageUseCase_AttachmentsPositionsAndOutboundIDs|TestSendMessageUseCase_RejectsUnsupportedAttachment' -v`
Expected: PASS.

### Task 100: Teste do Facebook sender com `MediaGroup`

**Depends on:** [80]

**Files:**
- Modify: `internal/adapters/facebook/sender_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/adapters/facebook -run TestSendMediaGroupSendsAttachmentsArrayInOrder -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `fbSender.Send` com `MediaGroup` (Task 80), `servidorQueGrava`, `newTestClient`.
- Produces: teste de caption em texto separado + `message.attachments[]` na ordem.

- [ ] **Step 1: Adicionar o teste**

```go
func TestSendMediaGroupSendsAttachmentsArrayInOrder(t *testing.T) {
	var corpos []map[string]any
	srv := servidorQueGrava(t, &corpos)
	defer srv.Close()
	s := &fbSender{client: newTestClient(t, srv.URL)}

	rec, err := s.Send(context.Background(), &outbound.Message{
		To: "PSID",
		Content: outbound.MediaGroup{Caption: "álbum", Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg"},
			{Type: outbound.MediaImage, URL: "https://cdn/2.jpg"},
		}},
	})
	require.NoError(t, err)
	require.Len(t, corpos, 2)

	assert.Equal(t, "álbum", corpos[0]["message"].(map[string]any)["text"])
	atts, ok := corpos[1]["message"].(map[string]any)["attachments"].([]any)
	require.True(t, ok)
	require.Len(t, atts, 2)
	first := atts[0].(map[string]any)
	second := atts[1].(map[string]any)
	assert.Equal(t, "image", first["type"])
	assert.Equal(t, "https://cdn/1.jpg", first["payload"].(map[string]any)["url"])
	assert.Equal(t, "https://cdn/2.jpg", second["payload"].(map[string]any)["url"])
	assert.Equal(t, "mid.2", rec.ProviderMessageID)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/facebook -run TestSendMediaGroupSendsAttachmentsArrayInOrder -v`
Expected: PASS.

### Task 101: Teste do Instagram sender com `MediaGroup`

**Depends on:** [81]

**Files:**
- Modify: `internal/adapters/instagram/sender_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/adapters/instagram -run TestSendMediaGroupSendsAttachmentsArrayInOrder -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `igSender.Send` com `MediaGroup` (Task 81), `servidorQueGrava`, `newTestClient`.
- Produces: teste de caption em texto separado + `message.attachments[]` na ordem.

- [ ] **Step 1: Adicionar o teste**

```go
func TestSendMediaGroupSendsAttachmentsArrayInOrder(t *testing.T) {
	var corpos []map[string]any
	srv := servidorQueGrava(t, &corpos)
	defer srv.Close()
	s := &igSender{client: newTestClient(t, srv.URL)}

	rec, err := s.Send(context.Background(), &outbound.Message{
		To: "IGSID",
		Content: outbound.MediaGroup{Caption: "álbum", Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg"},
			{Type: outbound.MediaImage, URL: "https://cdn/2.jpg"},
		}},
	})
	require.NoError(t, err)
	require.Len(t, corpos, 2)

	assert.Equal(t, "álbum", corpos[0]["message"].(map[string]any)["text"])
	atts, ok := corpos[1]["message"].(map[string]any)["attachments"].([]any)
	require.True(t, ok)
	require.Len(t, atts, 2)
	first := atts[0].(map[string]any)
	second := atts[1].(map[string]any)
	assert.Equal(t, "image", first["type"])
	assert.Equal(t, "https://cdn/1.jpg", first["payload"].(map[string]any)["url"])
	assert.Equal(t, "https://cdn/2.jpg", second["payload"].(map[string]any)["url"])
	assert.Equal(t, "mid.2", rec.ProviderMessageID)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/adapters/instagram -run TestSendMediaGroupSendsAttachmentsArrayInOrder -v`
Expected: PASS.

### Task 102: Testes do upload de anexo por capability

**Depends on:** [84]

**Files:**
- Create: `internal/api/handlers/attachment_test.go`

**Verify:** `go test ./internal/api/handlers -run TestAttachmentUpload -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `AttachmentHandler.Upload`/`NewAttachmentHandler` (Task 84), `testutil` mock repos.
- Produces: testes de upload válido, 413 por limite do canal (com canal na mensagem), 400 por MIME detectado pelo conteúdo (header mentiroso não passa), teto antigo de 25 MiB removido (26 MiB em slack), 404 de conversa de outro tenant; usa `CreatePart` para MIME explícito e bytes com assinatura reconhecível.

- [ ] **Step 1: Criar os testes**

```go
package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAttachmentStorage struct {
	uploads int
	data    []byte
}

func (f *fakeAttachmentStorage) Upload(_ context.Context, key string, data []byte, contentType string) (string, error) {
	f.uploads++
	f.data = data
	return "https://cdn.example/" + key, nil
}
func (f *fakeAttachmentStorage) Delete(context.Context, string) error { return nil }
func (f *fakeAttachmentStorage) GetURL(_ context.Context, key string) (string, error) {
	return "https://cdn.example/" + key, nil
}
func (f *fakeAttachmentStorage) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, nil
}

func setupAttachmentHandler(channelType entity.ChannelType) (*AttachmentHandler, *fakeAttachmentStorage, *testutil.MockConversationRepository) {
	store := &fakeAttachmentStorage{}
	convRepo := testutil.NewMockConversationRepository()
	channelRepo := testutil.NewMockChannelRepository()
	convRepo.Conversations["conv-1"] = &entity.Conversation{
		ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", ContactID: "contact-1",
		Status: entity.ConversationStatusOpen,
	}
	channelRepo.Channels["ch-1"] = &entity.Channel{
		ID: "ch-1", TenantID: "tenant-1", Type: channelType,
	}
	return NewAttachmentHandler(store, convRepo, channelRepo), store, convRepo
}

func uploadAttachment(t *testing.T, h *AttachmentHandler, convID, filename, headerContentType string, data []byte) (*httptest.ResponseRecorder, Response) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename)},
		"Content-Type":        {headerContentType},
	})
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: convID}}
	c.Request = httptest.NewRequest(http.MethodPost, "/conversations/"+convID+"/attachments", &body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	h.Upload(c)

	var resp Response
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return rec, resp
}

func pngBytes(n int) []byte {
	data := []byte("\x89PNG\r\n\x1a\n")
	if n > len(data) {
		data = append(data, bytes.Repeat([]byte("a"), n-len(data))...)
	}
	return data
}

func pdfBytes(n int) []byte {
	data := []byte("%PDF-1.4\n")
	if n > len(data) {
		data = append(data, bytes.Repeat([]byte("a"), n-len(data))...)
	}
	return data
}

func TestAttachmentUpload_ValidImageUsesCapabilityAndStores(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsApp)
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", pngBytes(1024))
	require.Equal(t, http.StatusCreated, rec.Code)
	require.True(t, resp.Success)
	assert.Equal(t, 1, store.uploads)
	data, ok := resp.Data.(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "image", data["type"])
	assert.Equal(t, "foto.png", data["filename"])
}

func TestAttachmentUpload_OverChannelLimitReturns413WithMessage(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsAppOfficial)
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", pngBytes(5<<20+1))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.False(t, resp.Success)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, "foto.png")
	assert.Contains(t, resp.Error.Message, "5 MB")
	assert.Contains(t, resp.Error.Message, "WhatsApp Official")
	assert.Equal(t, 0, store.uploads)
}

func TestAttachmentUpload_UnsupportedMimeReturns400WithMessage(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeTelegram)
	// Conteúdo HTML real; header mente "image/png" — a validação usa o conteúdo.
	html := []byte("<!doctype html><html><body>oi</body></html>")
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", html)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, "text/html")
	assert.Contains(t, resp.Error.Message, "Telegram")
	assert.Equal(t, 0, store.uploads)
}

func TestAttachmentUpload_AboveOld25MiBCapWithinChannelLimit(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeSlack)
	rec, resp := uploadAttachment(t, h, "conv-1", "grande.pdf", "application/octet-stream", pdfBytes(26<<20))
	require.Equal(t, http.StatusCreated, rec.Code)
	require.True(t, resp.Success)
	assert.Equal(t, 1, store.uploads)
}

func TestAttachmentUpload_RecognizesDOCXFromContent(t *testing.T) {
	const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, entry := range []struct{ name, xml string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Olá</w:t></w:r></w:p></w:body></w:document>`},
	} {
		part, err := z.Create(entry.name)
		require.NoError(t, err)
		_, err = io.WriteString(part, entry.xml)
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())

	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsAppOfficial)
	rec, resp := uploadAttachment(t, h, "conv-1", "relatorio.docx", "application/zip", data.Bytes())
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.IsType(t, map[string]interface{}{}, resp.Data)
	assert.Equal(t, docxMIME, resp.Data.(map[string]interface{})["mime_type"])
	assert.Equal(t, data.Bytes(), store.data)
}

func TestAttachmentUpload_MaxBytesErrorKeepsParsedFilename(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsAppOfficial)
	rec, resp := uploadAttachment(t, h, "conv-1", "gigante.pdf", "application/pdf",
		pdfBytes(maxUploadBytes+multipartOverheadBytes))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, `"gigante.pdf"`)
	assert.Contains(t, resp.Error.Message, "64 MB")
	assert.Contains(t, resp.Error.Message, "WhatsApp Official")
	assert.Zero(t, store.uploads)
}

func TestAttachmentUpload_OtherTenantConversationIs404(t *testing.T) {
	h, store, convRepo := setupAttachmentHandler(entity.ChannelTypeWhatsApp)
	convRepo.Conversations["conv-1"].TenantID = "tenant-2"
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", pngBytes(64))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.False(t, resp.Success)
	assert.Equal(t, 0, store.uploads)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/api/handlers -run TestAttachmentUpload -v`
Expected: PASS.

### Task 103: `SendDirect` valida anexos antes de criar contato/conversa

**Depends on:** [65]

**Files:**
- Modify: `internal/application/service/message_direct.go:146-175`

**Verify:** `go test ./internal/application/service -run TestMessageService -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `validateOutboundAttachments` (Task 65).
- Produces: `SendDirect` rejeita anexo inválido após checar o canal e antes de reservar idempotência/criar contato e conversa.

- [ ] **Step 1: Inserir a validação**

Após o bloco de checagem `!channel.IsConnected()` e antes de `metadata := copyMetadata(input.Metadata)`:

```go
	if err := validateOutboundAttachments(string(channel.Type), input.Attachments, input.Content, input.Metadata["html_body"]); err != nil {
		return nil, err
	}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/application/service -run TestMessageService -v`
Expected: PASS.

### Task 104: Teste HTTP real dos recursos de envio do SDK Go

**Depends on:** [89]

**Files:**
- Create: `sdks/go/messages_test.go`

**Verify:** `go -C sdks/go test -run 'TestConversationsSendMessagePostsContentAttachments|TestConversationsSendTextPostsContent|TestMessagesSendDirectPostsAttachments' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Conversations.SendMessage`, `Messages.SendDirect` (Task 89), `types.SendMessageInput`/`AttachmentInput` (Tasks 14, 37).
- Produces: teste com `httptest.Server` validando POST real (`content` + dois anexos), leitura de `{success,data}` e `Message.Attachments` com `position` 0/1; e POST de `/messages/send` com envelope.

- [ ] **Step 1: Criar o teste**

```go
package linktor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/linktor/linktor-go/types"
)

func TestConversationsSendMessagePostsContentAttachmentsAndUnwrapsResponse(t *testing.T) {
	var method, path string
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"m1","conversation_id":"conv-1","sender_type":"user","content_type":"image","content":"legenda","status":"pending","attachments":[{"id":"att-1","message_id":"m1","type":"image","url":"https://cdn/1.png","filename":"1.png","mime_type":"image/png","size_bytes":10,"position":0,"delivery_status":"pending","created_at":"2026-12-17T12:00:00Z"},{"id":"att-2","message_id":"m1","type":"image","url":"https://cdn/2.png","filename":"2.png","mime_type":"image/png","size_bytes":20,"position":1,"delivery_status":"pending","created_at":"2026-12-17T12:00:00Z"}]}}`)
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	msg, err := c.Conversations.SendMessage(context.Background(), "conv-1", &types.SendMessageInput{
		Content:     "legenda",
		ContentType: "image",
		Attachments: []types.AttachmentInput{
			{URL: "https://cdn/1.png", Type: "image", Filename: "1.png", MimeType: "image/png", SizeBytes: 10},
			{URL: "https://cdn/2.png", Type: "image", Filename: "2.png", MimeType: "image/png", SizeBytes: 20},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if method != http.MethodPost || path != "/conversations/conv-1/messages" {
		t.Fatalf("request = %s %s", method, path)
	}
	if body["content"] != "legenda" || body["content_type"] != "image" {
		t.Fatalf("body = %v", body)
	}
	if _, hasText := body["text"]; hasText {
		t.Fatalf("body must send content, not text: %v", body)
	}
	reqAtts, ok := body["attachments"].([]interface{})
	if !ok || len(reqAtts) != 2 {
		t.Fatalf("request attachments = %v", body["attachments"])
	}
	firstReq := reqAtts[0].(map[string]interface{})
	if firstReq["mime_type"] != "image/png" || firstReq["size_bytes"] != float64(10) {
		t.Fatalf("first request attachment = %v", firstReq)
	}
	if msg.ID != "m1" || msg.Content != "legenda" {
		t.Fatalf("message = %+v", msg)
	}
	if len(msg.Attachments) != 2 {
		t.Fatalf("response attachments = %+v", msg.Attachments)
	}
	if msg.Attachments[0].Position != 0 || msg.Attachments[1].Position != 1 ||
		msg.Attachments[0].URL != "https://cdn/1.png" || msg.Attachments[1].URL != "https://cdn/2.png" {
		t.Fatalf("response attachments out of order = %+v", msg.Attachments)
	}
}

func TestConversationsSendTextPostsContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		err := json.NewDecoder(r.Body).Decode(&body)
		_, hasText := body["text"]
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/conversations/conv-1/messages" ||
			body["content"] != "olá" || body["content_type"] != "text" || hasText {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"m-text","content":"olá"}}`)
	}))
	defer srv.Close()

	msg, err := NewClient(WithBaseURL(srv.URL)).Conversations.SendText(context.Background(), "conv-1", "olá")
	if err != nil || msg.ID != "m-text" || msg.Content != "olá" {
		t.Fatalf("SendText = %+v, %v", msg, err)
	}
}

func TestMessagesSendDirectPostsAttachmentsAndUnwrapsResponse(t *testing.T) {
	var method, path string
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"m9","conversation_id":"conv-9","channel_id":"ch-1","status":"queued"}}`)
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	res, err := c.Messages.SendDirect(context.Background(), &types.DirectSendInput{
		ChannelID:   "ch-1",
		To:          "+5511999999999",
		ContentType: "image",
		Text:        "legenda",
		Attachments: []types.AttachmentInput{
			{URL: "https://cdn/1.png", Type: "image", MimeType: "image/png", SizeBytes: 10},
		},
	})
	if err != nil {
		t.Fatalf("SendDirect: %v", err)
	}
	if method != http.MethodPost || path != "/messages/send" {
		t.Fatalf("request = %s %s", method, path)
	}
	if body["channel_id"] != "ch-1" || body["to"] != "+5511999999999" || body["text"] != "legenda" {
		t.Fatalf("body = %v", body)
	}
	if atts, ok := body["attachments"].([]interface{}); !ok || len(atts) != 1 {
		t.Fatalf("attachments = %v", body["attachments"])
	}
	if res.ID != "m9" || res.ConversationID != "conv-9" || res.ChannelID != "ch-1" || res.Status != "queued" {
		t.Fatalf("result = %+v", res)
	}
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go -C sdks/go test -run 'TestConversationsSendMessagePostsContentAttachments|TestConversationsSendTextPostsContent|TestMessagesSendDirectPostsAttachments' -v`
Expected: PASS.

## Phase 5: Testes finais do worker/service/handler e composição

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 5 tasks, one subagent each, dispatched as they become available.

### Task 105: Testes do worker para unidades, retry acumulado, progresso e campanha

**Depends on:** [92]

**Files:**
- Create: `internal/outbound/worker_attachments_test.go`

**Verify:** `go test ./internal/outbound -run TestWorker_ -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Worker.SetDeliveryTracker`/`handle` (Task 92), `metrics.AdaptiveDelivery` (Task 7), helpers `factoryFunc`/`senderFunc`/`captureStatusPublisher`/`captureLogger` existentes nos testes do pacote.
- Produces: testes de sucesso multi-unidade, `MediaGroup` combinado/agrupado, log de canal para modo agrupado de unidade única, falha permanente continuando, retry acumulado (A falho + B timeout; A enviado + B timeout; status publish falho), erro do resolver finalizando pelo progresso acumulado, erro de progresso propagado (sem ACK), validação por unidade, unidade inicial sem anexo (texto antes de áudio/botões) com sucesso/falha atravessando retry, `html_body` só na unidade original e ID externo preservado no status `failed`, bridge `whatsapp_remote`, fallback de canal desconhecido sem marcar `sent` e campanha sem tracker.

- [ ] **Step 1: Escrever os testes**

```go
package outbound

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/metrics"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	promtestutil "github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAttachmentMark struct {
	ids   []string
	value string
}

type fakeAttachmentTracker struct {
	order            []string
	records          map[string]*entity.AttachmentDeliveryProgress
	delivered        []fakeAttachmentMark
	failed           []fakeAttachmentMark
	failDeliveredErr error
	failFailedErr    error
	progressErr      error
}

func newFakeAttachmentTracker(ids ...string) *fakeAttachmentTracker {
	f := &fakeAttachmentTracker{
		order:   ids,
		records: make(map[string]*entity.AttachmentDeliveryProgress, len(ids)),
	}
	for _, id := range ids {
		f.records[id] = &entity.AttachmentDeliveryProgress{ID: id, Status: "pending"}
	}
	return f
}

func (f *fakeAttachmentTracker) MarkAttachmentsDelivered(_ context.Context, _ string, ids []string, externalID string) error {
	if f.failDeliveredErr != nil {
		return f.failDeliveredErr
	}
	f.delivered = append(f.delivered, fakeAttachmentMark{ids: ids, value: externalID})
	for _, id := range ids {
		if r, ok := f.records[id]; ok && r.Status == "pending" {
			r.Status = "sent"
			r.ExternalID = externalID
			r.Error = ""
		}
	}
	return nil
}

func (f *fakeAttachmentTracker) MarkAttachmentsFailed(_ context.Context, _ string, ids []string, errMsg string) error {
	if f.failFailedErr != nil {
		return f.failFailedErr
	}
	f.failed = append(f.failed, fakeAttachmentMark{ids: ids, value: errMsg})
	for _, id := range ids {
		if r, ok := f.records[id]; ok && r.Status == "pending" {
			r.Status = "failed"
			r.Error = errMsg
		}
	}
	return nil
}

func (f *fakeAttachmentTracker) AttachmentDeliveryProgress(_ context.Context, _ string) ([]entity.AttachmentDeliveryProgress, error) {
	if f.progressErr != nil {
		return nil, f.progressErr
	}
	out := make([]entity.AttachmentDeliveryProgress, 0, len(f.order))
	for _, id := range f.order {
		out = append(out, *f.records[id])
	}
	return out, nil
}

type flakyStatusPublisher struct {
	updates  []*nats.StatusUpdate
	failNext bool
}

func (p *flakyStatusPublisher) PublishStatusUpdate(_ context.Context, s *nats.StatusUpdate) error {
	if p.failNext {
		p.failNext = false
		return errors.New("nats unavailable")
	}
	p.updates = append(p.updates, s)
	return nil
}

func workerForTest(t *testing.T, channelType string, sender Sender, pub StatusPublisher, campaignRepo *testutil.MockCampaignRepository) *Worker {
	t.Helper()
	repo := testutil.NewMockChannelRepository()
	ch := entity.NewChannel("tenant-1", entity.ChannelType(channelType), "ch", "")
	ch.ID = "chan-1"
	repo.Channels[ch.ID] = ch
	r := NewResolver(repo)
	r.Register(factoryFunc{t: channelType, s: sender})
	var campaigns repository.CampaignRepository
	if campaignRepo != nil {
		campaigns = campaignRepo
	}
	return NewWorker(nil, pub, r, campaigns, 0)
}

func attachmentRaw(channelType string, ids ...string) *nats.OutboundMessage {
	raw := &nats.OutboundMessage{
		ID: "msg-1", TenantID: "tenant-1", ChannelID: "chan-1", ChannelType: channelType,
		ConversationID: "conv-1", RecipientID: "5511999999999", ContentType: "text",
		Content: "caption", Metadata: map[string]string{},
	}
	for _, id := range ids {
		raw.Attachments = append(raw.Attachments, nats.AttachmentData{
			ID: id, Type: "image", URL: "https://cdn/" + id + ".png",
			Filename: "f" + id + ".png", MimeType: "image/png", SizeBytes: 10,
		})
	}
	return raw
}

func attachmentIDs(prefix string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return ids
}

func adaptiveDelta(channelType, mode string) float64 {
	return promtestutil.ToFloat64(metrics.AdaptiveDelivery.WithLabelValues(channelType, mode))
}

func TestWorker_WhatsAppMultiAttachmentSplitsAndTracksEach(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b", "c")
	w.SetDeliveryTracker(tracker)
	before := adaptiveDelta("whatsapp", metrics.AdaptiveModeSplit)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("whatsapp", "a", "b", "c")))
	require.Len(t, calls, 3)
	for i, wantID := range []string{"a", "b", "c"} {
		media, ok := calls[i].Content.(Media)
		require.True(t, ok)
		assert.Equal(t, "https://cdn/"+wantID+".png", media.URL)
		wantCaption := ""
		if i == 0 {
			wantCaption = "caption"
		}
		assert.Equal(t, wantCaption, media.Caption)
	}
	require.Len(t, tracker.delivered, 3)
	assert.Equal(t, []string{"a"}, tracker.delivered[0].ids)
	assert.Equal(t, "p-1", tracker.delivered[0].value)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
	assert.Equal(t, "p-1", pub.updates[0].ExternalID)
	assert.Equal(t, float64(1), adaptiveDelta("whatsapp", metrics.AdaptiveModeSplit)-before)
}

func TestWorker_EmailCombinedSendsOneMediaGroup(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "email", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	logs := &captureLogger{}
	w.SetChannelLogger(logs)
	before := adaptiveDelta("email", metrics.AdaptiveModeCombined)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("email", "a", "b")))
	require.Len(t, calls, 1)
	group, ok := calls[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "caption", group.Caption)
	assert.Len(t, group.Items, 2)
	require.Len(t, tracker.delivered, 1)
	assert.Len(t, tracker.delivered[0].ids, 2)
	assert.Equal(t, float64(1), adaptiveDelta("email", metrics.AdaptiveModeCombined)-before)
	// Unidade única combinada também aparece no log de canal.
	found := false
	for _, e := range logs.entries {
		if strings.Contains(e.message, "mode=combined") {
			found = true
		}
	}
	assert.True(t, found, "log de canal deve registrar o modo combined: %+v", logs.entries)
}

func TestWorker_EmailSecondBatchDropsHTMLBodyKeepsThreading(t *testing.T) {
	ids := attachmentIDs("a", 11) // 10 + 1 -> dois lotes
	raw := attachmentRaw("email", ids...)
	raw.Metadata = map[string]string{
		"subject":     "Assunto",
		"in_reply_to": "<a@x>",
		"references":  "<r@x>",
		"html_body":   "<p>corpo</p>",
	}
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	w := workerForTest(t, "email", sender, &captureStatusPublisher{}, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker(ids...))

	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	assert.Equal(t, "<p>corpo</p>", calls[0].Metadata["html_body"])
	_, hasHTML := calls[1].Metadata["html_body"]
	assert.False(t, hasHTML, "html_body não pode ser repetido no segundo lote")
	for _, c := range calls {
		assert.Equal(t, "Assunto", c.Metadata["subject"])
		assert.Equal(t, "<a@x>", c.Metadata["in_reply_to"])
		assert.Equal(t, "<r@x>", c.Metadata["references"])
	}
}

func TestWorker_TelegramAlbumsGroupedAndLogsSingleUnitGroup(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	w := workerForTest(t, "telegram", sender, &captureStatusPublisher{}, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker("a", "b"))
	logs := &captureLogger{}
	w.SetChannelLogger(logs)
	before := adaptiveDelta("telegram", metrics.AdaptiveModeGrouped)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("telegram", "a", "b")))
	require.Len(t, calls, 1)
	_, ok := calls[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, float64(1), adaptiveDelta("telegram", metrics.AdaptiveModeGrouped)-before)
	found := false
	for _, e := range logs.entries {
		if strings.Contains(e.message, "mode=grouped") && strings.Contains(e.message, "units=1") {
			found = true
		}
	}
	assert.True(t, found, "álbum de unidade única deve aparecer no log do canal: %+v", logs.entries)
}

func TestWorker_PermanentFailureContinuesAndAggregates(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if len(calls) == 1 {
			return nil, Permanentf("bad file")
		}
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b", "c")
	w.SetDeliveryTracker(tracker)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("whatsapp", "a", "b", "c")))
	require.Len(t, calls, 3)
	require.Len(t, tracker.failed, 1)
	assert.Equal(t, "a", tracker.failed[0].ids[0])
	require.Len(t, tracker.delivered, 2)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "fa.png"))
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "bad file"))
}

func TestWorker_RetryAfterPermanentAndTransientKeepsFailedOutcome(t *testing.T) {
	var calls []*Message
	attempt := 1
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if attempt == 1 {
			if len(calls) == 1 {
				return nil, Permanentf("bad file")
			}
			return nil, errors.New("timeout")
		}
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b", "c")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b", "c")

	require.Error(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2) // a falhou permanente; b deu timeout
	require.Empty(t, pub.updates, "não publica status final antes de concluir")

	attempt = 2
	calls = nil
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2, "retry envia b e c, não reenvia a")
	for _, c := range calls {
		if media, ok := c.Content.(Media); ok {
			assert.NotEqual(t, "https://cdn/a.png", media.URL)
			assert.Equal(t, "", media.Caption, "legenda pertence ao anexo original a")
		}
	}
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status, "A falhou permanentemente; mensagem lógica termina failed")
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "fa.png"))
}

func TestWorker_RetryKeepsOriginalFirstExternalIDAndCaption(t *testing.T) {
	var calls []*Message
	attempt := 1
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if attempt == 1 {
			if len(calls) == 2 {
				return nil, errors.New("timeout")
			}
			return &Receipt{ProviderMessageID: "p-A"}, nil
		}
		return &Receipt{ProviderMessageID: "p-B"}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.Error(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)

	attempt = 2
	calls = nil
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 1, "só b falta")
	media, ok := calls[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "https://cdn/b.png", media.URL)
	assert.Equal(t, "", media.Caption, "b não recebe a legenda de a")
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
	assert.Equal(t, "p-A", pub.updates[0].ExternalID, "ID externo deve ser o da primeira unidade original (a), não o de b (p-B)")
}

func TestWorker_StatusPublishFailureRetriesWithoutResending(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &flakyStatusPublisher{failNext: true}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.Error(t, w.handle(context.Background(), raw), "falha ao publicar status não pode dar ACK")
	require.Len(t, calls, 2)
	require.Empty(t, pub.updates)
	assert.Equal(t, "sent", tracker.records["a"].Status)
	assert.Equal(t, "sent", tracker.records["b"].Status)

	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2, "retry não pode chamar o provedor de novo")
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
	assert.Equal(t, "p-1", pub.updates[0].ExternalID)
}

func TestWorker_PreludeOutcomeAndHTMLSurviveRetry(t *testing.T) {
	for _, tc := range []struct {
		name string
		buttons, failPrelude, failMedia bool
		wantStatus, wantID string
	}{
		{"audio text success", false, false, false, "sent", "p-body"},
		{"buttons success", true, false, false, "sent", "p-body"},
		{"buttons failed but media sent", true, true, false, "failed", ""},
		{"audio text sent but media failed", false, false, true, "failed", "p-body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := attachmentRaw("whatsapp", "a")
			raw.Metadata["html_body"] = "<p>original</p>"
			if tc.buttons {
				raw.ContentType = "interactive"
				raw.Metadata["quick_replies"] = `[{"id":"yes","title":"Sim"}]`
			} else {
				raw.Attachments[0].Type = "audio"
				raw.Attachments[0].MimeType = "audio/ogg"
			}
			timeout := errors.New("timeout")
			var calls []*Message
			sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
				calls = append(calls, m)
				switch len(calls) {
				case 1:
					if tc.failPrelude {
						return nil, Permanentf("corpo rejeitado")
					}
					return &Receipt{ProviderMessageID: "p-body"}, nil
				case 2:
					return nil, timeout
				default:
					if tc.failMedia {
						return nil, Permanentf("anexo rejeitado")
					}
					return &Receipt{ProviderMessageID: "p-media"}, nil
				}
			})
			pub := &captureStatusPublisher{}
			w := workerForTest(t, raw.ChannelType, sender, pub, nil)
			w.SetDeliveryTracker(newFakeAttachmentTracker(entity.OutboundPreludeID, "a"))
			require.ErrorIs(t, w.handle(t.Context(), raw), timeout)
			require.Empty(t, pub.updates)
			require.NoError(t, w.handle(t.Context(), raw))
			require.Len(t, calls, 3)
			if tc.buttons {
				require.IsType(t, Interactive{}, calls[0].Content)
				require.Len(t, calls[0].Content.(Interactive).Buttons, 1)
			} else {
				require.IsType(t, Text{}, calls[0].Content)
			}
			require.IsType(t, Media{}, calls[1].Content)
			require.Equal(t, calls[1].Content, calls[2].Content)
			assert.Equal(t, "<p>original</p>", calls[0].Meta("html_body"))
			assert.Empty(t, calls[1].Meta("html_body"))
			assert.Empty(t, calls[2].Meta("html_body"))
			require.Len(t, pub.updates, 1)
			assert.Equal(t, tc.wantStatus, pub.updates[0].Status)
			assert.Equal(t, tc.wantID, pub.updates[0].ExternalID)
			if tc.failPrelude {
				assert.Contains(t, pub.updates[0].ErrorMessage, "corpo rejeitado")
			}
			if tc.failMedia {
				assert.Contains(t, pub.updates[0].ErrorMessage, "anexo rejeitado")
			}
		})
	}
}

func TestWorker_ResolverFailureFinalizesAccumulatedOutcome(t *testing.T) {
	raw := attachmentRaw("whatsapp", "sent", "rejected", "retry")
	calls := 0
	sender := senderFunc(func(context.Context, *Message) (*Receipt, error) {
		calls++
		switch calls {
		case 1:
			return &Receipt{ProviderMessageID: "original"}, nil
		case 2:
			return nil, Permanentf("rejeição anterior")
		default:
			return nil, errors.New("timeout")
		}
	})
	pub := &flakyStatusPublisher{failNext: true}
	w := workerForTest(t, raw.ChannelType, sender, pub, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker("sent", "rejected", "retry"))
	require.ErrorContains(t, w.handle(t.Context(), raw), "timeout")
	// Sem cache nem factory registrada, a resolução agora falha permanentemente.
	w.resolver.Invalidate(raw.ChannelID)
	delete(w.resolver.factories, raw.ChannelType)
	require.ErrorContains(t, w.handle(t.Context(), raw), "nats unavailable")
	require.Empty(t, pub.updates)
	require.NoError(t, w.handle(t.Context(), raw))
	require.Equal(t, 3, calls, "nenhuma unidade é reenviada")
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.Equal(t, "original", pub.updates[0].ExternalID)
	assert.Contains(t, pub.updates[0].ErrorMessage, "rejeição anterior")
	assert.Contains(t, pub.updates[0].ErrorMessage, "no outbound sender")
}

func TestWorker_ProgressWriteFailureDoesNotAck(t *testing.T) {
	sender := senderFunc(func(_ context.Context, _ *Message) (*Receipt, error) {
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	w := workerForTest(t, "whatsapp", sender, &captureStatusPublisher{}, nil)
	tracker := newFakeAttachmentTracker("a")
	tracker.failDeliveredErr = errors.New("db down")
	w.SetDeliveryTracker(tracker)

	err := w.handle(context.Background(), attachmentRaw("whatsapp", "a"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db down")
}

func TestWorker_InvalidAttachmentFailsOnlyThatUnit(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp_official", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "bad", "c")
	w.SetDeliveryTracker(tracker)

	raw := attachmentRaw("whatsapp_official", "a", "bad", "c")
	raw.Attachments[1] = nats.AttachmentData{
		ID: "bad", Type: "image", URL: "https://cdn/bad.gif",
		Filename: "bad.gif", MimeType: "image/gif", SizeBytes: 10,
	}
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	require.Len(t, tracker.failed, 1)
	assert.Equal(t, "bad", tracker.failed[0].ids[0])
	require.Len(t, tracker.delivered, 2)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "bad.gif"))
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "image/gif"))
}

func TestWorker_BridgeRemotePlansIndividualUnitsAndTracks(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp_remote", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("whatsapp_remote", "a", "b")))
	require.Len(t, calls, 2)
	require.Len(t, tracker.delivered, 2)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
}

func TestWorker_UnknownChannelKeepsLegacyFallbackWithoutMarkingSent(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	w := workerForTest(t, "mystery_channel", sender, &captureStatusPublisher{}, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	logs := &captureLogger{}
	w.SetChannelLogger(logs)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("mystery_channel", "a", "b")))
	require.Len(t, calls, 1, "fallback legado envia somente o primeiro anexo")
	assert.Empty(t, tracker.delivered, "itens não entregues não podem ser marcados sent")
	found := false
	for _, e := range logs.entries {
		if strings.Contains(e.message, "omitido") {
			found = true
		}
	}
	assert.True(t, found, "fallback deve avisar explicitamente os itens omitidos: %+v", logs.entries)
}

func TestWorker_CampaignWithoutTrackerSendsAllUnits(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	campaignRepo := testutil.NewMockCampaignRepository()
	campaignRepo.Recipients["rcpt1"] = &entity.CampaignRecipient{ID: "rcpt1", CampaignID: "camp1"}
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, campaignRepo)
	raw := attachmentRaw("whatsapp", "a", "b")
	raw.Metadata = map[string]string{"campaign_id": "camp1", "campaign_recipient_id": "rcpt1"}

	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	rcpt := campaignRepo.Recipients["rcpt1"]
	assert.Equal(t, entity.RecipientSent, rcpt.Status)
	assert.Equal(t, "p-1", rcpt.MessageID)
	assert.Empty(t, pub.updates)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/outbound -run TestWorker_ -v`
Expected: PASS.

### Task 106: Testes do `MessageService` para posição/IDs e rejeição síncrona

**Depends on:** [65, 103]

**Files:**
- Modify: `internal/application/service/message_test.go` (adicionar `require` nos imports e testes ao final)

**Verify:** `go test ./internal/application/service -run 'TestMessageService_Send_RejectsUnsupportedAttachment|TestMessageService_Send_SetsAttachmentPositionsAndOutboundIDs|TestMessageService_SendDirect_RejectsAttachmentBeforePersisting' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `MessageService.Send` (Task 65), `SendDirect` (Task 103), mocks `testutil`.
- Produces: cobertura de rejeição sincrona sem persistência/publicação, `Position = index` e IDs no NATS, e `SendDirect` sem criar contato.

- [ ] **Step 1: Adicionar os testes**

```go
func TestMessageService_Send_RejectsUnsupportedAttachment(t *testing.T) {
	msgRepo := testutil.NewMockMessageRepository()
	convRepo := testutil.NewMockConversationRepository()
	channelRepo := testutil.NewMockChannelRepository()
	contactRepo := testutil.NewMockContactRepository()
	producer := testutil.NewMockProducer()
	contactRepo.Contacts["contact1"] = &entity.Contact{ID: "contact1", TenantID: "tenant1", Phone: "5511999999999"}
	channelRepo.Channels["channel1"] = &entity.Channel{ID: "channel1", TenantID: "tenant1", Type: entity.ChannelTypeWhatsAppOfficial}
	convRepo.Conversations["conv1"] = &entity.Conversation{
		ID: "conv1", TenantID: "tenant1", ContactID: "contact1", ChannelID: "channel1",
		Status: entity.ConversationStatusOpen,
	}
	svc := NewMessageService(msgRepo, convRepo, channelRepo, contactRepo, producer)

	_, err := svc.Send(context.Background(), &SendMessageInput{
		ConversationID: "conv1",
		SenderType:     "user",
		SenderID:       "user1",
		ContentType:    "image",
		Attachments: []MessageAttachmentInput{
			{URL: "https://cdn/foto.gif", Type: "image", Filename: "foto.gif", MimeType: "image/gif", SizeBytes: 1024},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "image/gif")
	assert.Contains(t, err.Error(), "WhatsApp Official")
	assert.Empty(t, msgRepo.Messages)
	assert.Empty(t, producer.OutboundMessages)

	channelRepo.Channels["channel1"].Type = entity.ChannelType("whatsapp_remote")
	_, err = svc.Send(t.Context(), &SendMessageInput{
		ConversationID: "conv1", SenderType: "user", SenderID: "user1", ContentType: "image",
		Attachments: []MessageAttachmentInput{
			{Type: "image", URL: "https://cdn/big.png", Filename: "big.png", MimeType: "image/png", SizeBytes: 65 << 20},
		},
	})
	require.ErrorContains(t, err, "64 MB")
	require.ErrorContains(t, err, "WhatsApp Bridge")
	assert.Empty(t, msgRepo.Messages)
	assert.Empty(t, producer.OutboundMessages)
}

func TestMessageService_Send_SetsAttachmentPositionsAndOutboundIDs(t *testing.T) {
	msgRepo := testutil.NewMockMessageRepository()
	convRepo := testutil.NewMockConversationRepository()
	channelRepo := testutil.NewMockChannelRepository()
	contactRepo := testutil.NewMockContactRepository()
	producer := testutil.NewMockProducer()
	contactRepo.Contacts["contact1"] = &entity.Contact{ID: "contact1", TenantID: "tenant1", Phone: "5511999999999"}
	channelRepo.Channels["channel1"] = &entity.Channel{ID: "channel1", TenantID: "tenant1", Type: entity.ChannelTypeWhatsApp}
	convRepo.Conversations["conv1"] = &entity.Conversation{
		ID: "conv1", TenantID: "tenant1", ContactID: "contact1", ChannelID: "channel1",
		Status: entity.ConversationStatusOpen,
	}
	svc := NewMessageService(msgRepo, convRepo, channelRepo, contactRepo, producer)

	msg, err := svc.Send(context.Background(), &SendMessageInput{
		ConversationID: "conv1",
		SenderType:     "user",
		SenderID:       "user1",
		ContentType:    "image",
		Content:        "duas fotos",
		Attachments: []MessageAttachmentInput{
			{URL: "https://cdn/1.png", Type: "image", Filename: "1.png", MimeType: "image/png", SizeBytes: 10},
			{URL: "https://cdn/2.png", Type: "image", Filename: "2.png", MimeType: "image/png", SizeBytes: 10},
		},
	})
	require.NoError(t, err)
	require.Len(t, msg.Attachments, 2)
	assert.Equal(t, 0, msg.Attachments[0].Position)
	assert.Equal(t, 1, msg.Attachments[1].Position)
	require.Len(t, msgRepo.Attachments[msg.ID], 2)

	require.Len(t, producer.OutboundMessages, 1)
	out := producer.OutboundMessages[0]
	require.Len(t, out.Attachments, 2)
	assert.Equal(t, msg.Attachments[0].ID, out.Attachments[0].ID)
	assert.Equal(t, msg.Attachments[1].ID, out.Attachments[1].ID)
}

func TestMessageService_SendDirect_RejectsAttachmentBeforePersisting(t *testing.T) {
	msgRepo := testutil.NewMockMessageRepository()
	convRepo := testutil.NewMockConversationRepository()
	channelRepo := testutil.NewMockChannelRepository()
	contactRepo := testutil.NewMockContactRepository()
	producer := testutil.NewMockProducer()
	channelRepo.Channels["channel1"] = &entity.Channel{
		ID: "channel1", TenantID: "tenant1", Type: entity.ChannelType("whatsapp_remote"),
		Enabled: true, ConnectionStatus: entity.ConnectionStatusConnected,
	}
	svc := NewMessageService(msgRepo, convRepo, channelRepo, contactRepo, producer)

	_, err := svc.SendDirect(context.Background(), &DirectSendInput{
		TenantID:    "tenant1",
		ChannelID:   "channel1",
		To:          "+5511999999999",
		ContentType: "image",
		Attachments: []MessageAttachmentInput{
			{URL: "https://cdn/grande.png", Type: "image", Filename: "grande.png", MimeType: "image/png", SizeBytes: 65 << 20},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "grande.png")
	assert.Contains(t, err.Error(), "64 MB")
	assert.Empty(t, msgRepo.Messages)
	assert.Empty(t, producer.OutboundMessages)
	assert.Empty(t, contactRepo.Contacts)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/application/service -run 'TestMessageService_Send_RejectsUnsupportedAttachment|TestMessageService_Send_SetsAttachmentPositionsAndOutboundIDs|TestMessageService_SendDirect_RejectsAttachmentBeforePersisting' -v`
Expected: PASS.

### Task 107: Teste HTTP do envio direto rejeitando anexo acima do limite

**Depends on:** [103]

**Files:**
- Modify: `internal/api/handlers/message_direct_test.go` (adicionar teste ao final)

**Verify:** `go test ./internal/api/handlers -run TestDirectSend_RejectsAttachmentOverChannelLimit -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `MessageHandler.SendDirect`, `MessageService.SendDirect` (Task 103), helpers `setupDirectSend`, `seedConnectedChannel`, `postDirectSend`.
- Produces: teste de rejeição 400 com mensagem arquivo/limite/canal, chave de idempotência não reservada, sem contato/conversa/mensagem/publicação.

- [ ] **Step 1: Adicionar o teste**

Adicionar `"context"` aos imports.

```go
type reserveSpy struct {
	*testutil.MockMessageIdempotencyRepository
	calls int
}

func (s *reserveSpy) Reserve(ctx context.Context, tenantID, key, messageID string) (string, error) {
	s.calls++
	return s.MockMessageIdempotencyRepository.Reserve(ctx, tenantID, key, messageID)
}

func TestDirectSend_RejectsAttachmentOverChannelLimit(t *testing.T) {
	d := setupDirectSend()
	seedConnectedChannel(d.channels, "channel-1", "tenant-1", entity.ChannelTypeWhatsAppOfficial)
	spy := &reserveSpy{MockMessageIdempotencyRepository: d.idempotency}
	d.handler.messageService.SetIdempotencyStore(spy)

	w, resp := postDirectSend(d, map[string]interface{}{
		"channel_id":   "channel-1",
		"to":           "+5511999999999",
		"content_type": "image",
		"metadata":     map[string]interface{}{"idempotency_key": "chave-rejeitada"},
		"attachments": []map[string]interface{}{{
			"url":        "https://arquivos.exemplo/foto.png",
			"type":       "image",
			"filename":   "foto.png",
			"mime_type":  "image/png",
			"size_bytes": 6 * 1024 * 1024,
		}},
	})

	require.Equal(t, http.StatusBadRequest, w.Code)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, "foto.png")
	assert.Contains(t, resp.Error.Message, "5 MB")
	assert.Contains(t, resp.Error.Message, "WhatsApp Official")
	assert.Empty(t, d.messages.Messages)
	assert.Empty(t, d.producer.OutboundMessages)
	assert.Empty(t, d.contacts.Contacts)
	assert.Empty(t, d.convos.Conversations)
	assert.Zero(t, spy.calls, "validação deve preceder até a tentativa de reserva de idempotência")
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./internal/api/handlers -run TestDirectSend_RejectsAttachmentOverChannelLimit -v`
Expected: PASS.

### Task 108: Composition root injeta tracker/handler e preserva retry de status

**Depends on:** [26, 84, 92]

**Files:**
- Modify: `cmd/server/main.go:463-474,645,2130-2190,2234`

**Verify:** `go build -o "$env:TEMP\linktor-server.exe" ./cmd/server` — Expected: exit 0 (o binário vai para fora da worktree).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `(*Worker).SetDeliveryTracker` (Task 92), `(*MessageRepository)` métodos de progresso (Task 26), `NewAttachmentHandler(store, conversations, channels)` (Task 84).
- Produces: worker com `messageRepo` como `outbound.DeliveryTracker`; handler de upload recebendo `conversationRepo` e `channelRepo`; callback de status propaga falha de banco em vez de dar ACK.

- [ ] **Step 1: Registrar o baseline esperado (vermelho)**

Run: `go build -o "$env:TEMP\linktor-server.exe" ./cmd/server`
Expected: FAIL de compilação (`NewAttachmentHandler` já exige 3 argumentos após a Task 84, mas `main.go` ainda passa 1). A falha esperada é o baseline até este wiring.

- [ ] **Step 2: Alterar o wiring**

No bloco de criação do worker:

```go
		outboundWorker = outbound.NewWorker(consumer, producer, outboundResolver, campaignRepo, 80)
		// Progresso durável por anexo: redelivery do NATS envia só o que falta.
		outboundWorker.SetDeliveryTracker(messageRepo)
```

Na criação do handler de anexo:

```go
	attachmentHandler := handlers.NewAttachmentHandler(mediaStore, conversationRepo, channelRepo)
```

- [ ] **Step 3: Propagar falha de banco no callback de status**

Adicionar antes de `handleMessageStatusUpdate`:

```go
type statusMessageRepository interface {
	messageByExternalIDFinder
	FindByID(context.Context, string) (*entity.Message, error)
	Update(context.Context, *entity.Message) error
	UpdateStatus(context.Context, string, entity.MessageStatus, string) error
	MarkFailedWithBlockedReason(context.Context, string, string, string) error
}

func isStatusMessageNotFound(err error) bool {
	var appErr *apperrors.AppError
	return errors.As(err, &appErr) && appErr.Code == apperrors.ErrCodeMessageNotFound
}
```

Nos parâmetros de `handleMessageStatusUpdate` e `notifyMessageStatusChange`, trocar apenas `messageRepo *database.MessageRepository` por `messageRepo statusMessageRepository`. Em `handleMessageStatusUpdate`, substituir da atribuição de `messageID` até o comentário `Quem precisa saber` (não alterar o callback de `SubscribeStatus`, que já retorna esse erro ao consumidor):

```go
	messageID := status.MessageID
	if messageID == "" && status.ExternalID != "" {
		message, err := findMessageByExternalID(ctx, messageRepo, status.ExternalID, time.Sleep)
		if err != nil {
			if !isStatusMessageNotFound(err) {
				return err
			}
			logger.Warn("Ignoring status update for unknown external message id: " + status.ExternalID)
			return nil
		}
		messageID = message.ID
	}
	if messageID == "" {
		logger.Warn("Ignoring status update without message id")
		return nil
	}

	if status.ExternalID != "" {
		message, err := messageRepo.FindByID(ctx, messageID)
		if err != nil {
			if !isStatusMessageNotFound(err) {
				return err
			}
			logger.Warn("Ignoring status update for unknown message id: " + messageID)
			return nil
		}
		if message.ExternalID == "" {
			message.ExternalID = status.ExternalID
			if err := messageRepo.Update(ctx, message); err != nil {
				return err
			}
		}
	}

	var err error
	if status.Status == "failed" && status.BlockedReason != "" {
		err = messageRepo.MarkFailedWithBlockedReason(ctx, messageID, status.ErrorMessage, status.BlockedReason)
	} else {
		err = messageRepo.UpdateStatus(ctx, messageID, toMessageStatus(status.Status), status.ErrorMessage)
	}
	if err != nil {
		if !isStatusMessageNotFound(err) {
			return err
		}
		logger.Warn("Ignoring status update for unknown message id: " + messageID)
		return nil
	}
```

- [ ] **Step 4: Rodar a verificação**

Run: `go build -o "$env:TEMP\linktor-server.exe" ./cmd/server`
Expected: exit 0.

### Task 109: Remover alias Go temporário após migrar `SendText`

**Depends on:** [104]

**Files:**
- Modify: `sdks/go/types/conversation.go` (`SendMessageInput`)

**Verify:** `go -C sdks/go test ./...` — Expected: PASS, inclusive POST de `SendText` com `content` sem `text`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `SendText` migrado (Task 89) e teste HTTP do novo contrato (Task 104).
- Produces: `types.SendMessageInput` REST definitivo, sem o campo legado Go `Text`.

- [ ] **Step 1: Remover a linha temporária, deixando a struct definitiva**

```go
type SendMessageInput struct {
	Content     string                 `json:"content,omitempty"`
	ContentType string                 `json:"content_type,omitempty"`
	Attachments []AttachmentInput      `json:"attachments,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
}
```

- [ ] **Step 2: Verificar que a chamada e os testes continuam compilando**

Run: `go -C sdks/go test ./...`
Expected: PASS.

## Phase 6: Prova do retry do consumidor de status

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish. 1 task, one subagent, dispatched as soon as it becomes available.

### Task 110: Testar retry da gravação de status e preservação do recibo

**Depends on:** [108]

**Files:**
- Create: `cmd/server/message_status_retry_test.go`

**Verify:** `go test ./cmd/server -run 'TestHandleMessageStatusUpdateRetriesDatabaseFailure|TestHandleMessageStatusUpdateIgnoresNotFound' -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `handleMessageStatusUpdate`, `statusMessageRepository` (Task 108), callback `nats.StatusHandler`.
- Produces: prova determinística de falha transitória retornada ao consumidor e retry do mesmo status, com recibo, erro e motivo de bloqueio preservados.

- [ ] **Step 1: Criar o teste**

```go
package main

import (
	"context"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

type retryStatusRepo struct {
	statusMessageRepository
	message     entity.Message
	writeErr    error
	findErr     error
	blocked     string
	writes      int
}

func (r *retryStatusRepo) FindByID(context.Context, string) (*entity.Message, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	copy := r.message
	return &copy, nil
}

func (r *retryStatusRepo) Update(_ context.Context, m *entity.Message) error {
	r.message = *m
	return nil
}

func (r *retryStatusRepo) UpdateStatus(_ context.Context, _ string, status entity.MessageStatus, detail string) error {
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.message.Status = status
	r.message.ErrorMessage = detail
	return nil
}

func (r *retryStatusRepo) MarkFailedWithBlockedReason(ctx context.Context, id, detail, blocked string) error {
	if err := r.UpdateStatus(ctx, id, entity.MessageStatusFailed, detail); err != nil {
		return err
	}
	r.blocked = blocked
	return nil
}

func TestHandleMessageStatusUpdateRetriesDatabaseFailure(t *testing.T) {
	for _, tc := range []struct{ name, blocked string }{
		{"plain failure", ""}, {"guard block", "sandbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unavailable := errors.New("database unavailable")
			repo := &retryStatusRepo{message: entity.Message{Status: entity.MessageStatusPending}, findErr: unavailable}
			var consume nats.StatusHandler = func(ctx context.Context, status *nats.StatusUpdate) error {
				return handleMessageStatusUpdate(ctx, repo, nil, nil, nil, status)
			}
			event := &nats.StatusUpdate{
				MessageID: "message", Status: "failed", ExternalID: "original",
				ErrorMessage: "anexo rejeitado", BlockedReason: tc.blocked,
			}
			require.ErrorIs(t, consume(t.Context(), event), unavailable)
			require.Zero(t, repo.writes)

			repo.findErr, repo.writeErr = nil, unavailable
			require.ErrorIs(t, consume(t.Context(), event), unavailable)
			require.Equal(t, entity.MessageStatusPending, repo.message.Status)
			require.Equal(t, "original", repo.message.ExternalID)
			require.Equal(t, 1, repo.writes)

			repo.writeErr = nil
			require.NoError(t, consume(t.Context(), event))
			require.Equal(t, 2, repo.writes)
			require.Equal(t, entity.MessageStatusFailed, repo.message.Status)
			require.Equal(t, "original", repo.message.ExternalID)
			require.Equal(t, "anexo rejeitado", repo.message.ErrorMessage)
			require.Equal(t, tc.blocked, repo.blocked)
		})
	}
}

func TestHandleMessageStatusUpdateIgnoresNotFound(t *testing.T) {
	repo := &retryStatusRepo{writeErr: apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")}
	event := &nats.StatusUpdate{MessageID: "deleted", Status: "failed"}
	require.NoError(t, handleMessageStatusUpdate(t.Context(), repo, nil, nil, nil, event))
	require.Equal(t, 1, repo.writes)
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test ./cmd/server -run 'TestHandleMessageStatusUpdateRetriesDatabaseFailure|TestHandleMessageStatusUpdateIgnoresNotFound' -v`
Expected: PASS.

## Notas para o revisor

Decisões tomadas onde a spec era ambígua ou incompleta, já incorporando as decisões vinculantes do revisor:

1. **`CapabilitiesFor` recebe `string`** (para cobrir `direto`/`whatsapp_unofficial`). O adapter `whatsapp_remote` fica fora da tabela estática (`CapabilitiesFor` retorna `nil`), mas o worker usa `plugin.BridgeCapabilities()` para planejar unidades individuais e rastrear progresso desse canal conhecido. Para canal realmente desconhecido, mantém o fallback legado da spec (somente o primeiro anexo), com log/aviso explícito dos itens omitidos e sem marcar nenhum anexo como `sent`.
2. **`DeliveryTracker` tem três métodos**: `MarkAttachmentsDelivered`, `MarkAttachmentsFailed` e `AttachmentDeliveryProgress` (substitui o antigo `ResolvedAttachmentIDs`). A leitura devolve o progresso terminal **ordenado** (`position, created_at, id`) com status, ID externo e erro. `planDelivery(raw, caps, progress)` usa esse progresso: itens resolvidos são pulados e funcionam como barreira de contiguidade; a legenda pertence somente ao anexo original de índice 0; o worker fecha o status agregado a partir do resultado acumulado mesmo quando não restam unidades; o ID externo da mensagem vem do `delivery_external_id` da primeira unidade original e nunca é substituído pelo de outra unidade (se não houver recibo da primeira, fica vazio). Unidades sem anexo (texto antes de áudio ou conteúdo estruturado) têm identidade durável `OutboundPreludeID` (`messages.outbound_prelude`), entram no progresso antes dos anexos, e o status `failed` preserva o ID externo quando a primeira unidade já tinha saído.
3. **`DeliveryUnit.Err`** é campo aditivo além de `Content`/`AttachmentIDs`: `planDelivery` reporta erro permanente de validação *por unidade*. O worker não mantém ramo de erro global sem produtor; `planDelivery` retorna erro apenas para propagação defensiva.
4. **MCP não tem tipo `MessageContent`**: o contrato real usa `Message.attachments`; `MessageAttachment` foi alinhado à entidade (corrigindo `size` → `size_bytes`) sem criar tipo novo.
5. **Instagram `document` (file 25 MiB)** mantém `MimeTypes` vazio (qualquer MIME) e `SupportedMediaTypes` inclui `"*/*"` como resumo; não há allowlist local inventada. `MaxMediaSize` é o teto por arquivo do canal (regras por tipo e total da entrega continuam separadas).
6. **Slack/Teams/Mattermost/Direto** têm os mínimos de mídia e texto, `MaxMessageLength: 0`, sem flags não-mídia novas (ex.: `SupportsReplies`).
7. **Mensagens de validação em pt-BR**, vírgula decimal, `MB` no texto e nomes legíveis de canal; os 413 globais de upload também identificam o canal (`plugin.ChannelDisplayName`). Cálculos internos seguem em bytes/MiB.
8. **`SendDirect` valida antes da reserva de idempotência e da criação de contato/conversa** (AC 6); a Task 107 prova que nada é reservado/criado/publicado.
9. **Payload NATS legado sem `id` de anexo**: envio adaptativo continua entregando todos os anexos sem tracker, com aviso e retry integral; nenhum ID é fabricado nem progresso é marcado.
10. **Progresso e status não gravados não dão ACK**: erros de `MarkAttachments*` e de publicação de status propagam (NAK), inclusive no ramo de erro do resolver, que finaliza pelo progresso acumulado; o consumidor de status devolve erro transitório ao NATS e só ignora `MESSAGE_NOT_FOUND` (Task 110 testa o retry). O retry finaliza a mensagem pelo progresso acumulado sem chamar o provedor de novo. Existe janela residual entre aceite do provedor e gravação do recibo; o plano documenta que a entrega é at-least-once, não exatamente-uma-vez.
11. **Consumer NATS**: somente `SubscribeOutbound` sinaliza `msg.InProgress()` periodicamente enquanto o handler roda (`AckWait/3`), usa `Fetch(1)` para não pré-carregar entregas e encerra/aguarda a goroutine antes de ACK/NAK, sem alterar backoff ou política de retry; os demais consumers permanecem com `Fetch(10)`; teste cobre handler lento.
12. **Conteúdo estruturado e legendas**: payload com `QuickReplies`/`interactive`/`template`/`reaction` + anexos preserva o conteúdo estruturado numa unidade própria antes das mídias; `html_body` (e outros campos de corpo) só segue na primeira unidade, enquanto roteamento/threading (`subject`, `in_reply_to`, `references`, `reply_to`, `cc`, `bcc`, `messaging_type`, `message_tag`, `service_url`, ids de campanha) permanecem em todas. Em WhatsApp (oficial/não oficial) o áudio não suporta legenda nativa: o corpo sai uma única vez como unidade `Text` antes do áudio.
13. **Limites de entrega usam o custo real**: e-mail conta Base64 + CRLF + framing/headers (`AttachmentWireSize`/`AttachmentBudgetBytes`) e corpo/headers com preferência por `html_body` (`DeliveryBodyBytes`) contra 25 MiB totais; a fronteira é testada contra a mensagem SMTP serializada (`buildMessage`); SMS reserva o corpo no orçamento de 5 MiB; rejeita o que não cabe nem sozinho.
14. **Validação de entrada**: rejeita tamanho negativo, URL vazia no caminho outbound (`ValidateUpload` não exige URL), MIME/tipo/tamanho; `planDelivery` usa a mesma normalização (`NormalizeAttachmentType`) para validar, agrupar e montar `Media`. Validação síncrona, upload e worker usam `DeliveryCapabilitiesFor` (inclui o perfil do bridge). Upload limita o corpo em streaming antes de parsear o multipart, detecta MIME pelo conteúdo reconhecendo DOCX/Office sem confiar no header, inclui o filename no 413 de `MaxBytesReader` e devolve mensagens com canal.
15. **SMS/Twilio**: `sms/client.go` preserva o `TwilioRestError`; o sender classifica 4xx (exceto 429) como permanente para não virar retry nem interromper as unidades seguintes.
16. **Envelope compilável por task**: a Task 8 adiciona `attachments[]` mantendo `Media`/`MediaPayload` temporariamente; o dispatcher e os testes migram com dependências explícitas; a limpeza remove os símbolos antigos. Evento sem anexos omite `attachments`.
17. **SDK Go**: `MessageContent` (webhook) e os tipos REST (`Message` com `content` string e `attachments[]`, `SendMessageInput` com `content`/`content_type`/`attachments`) são distintos; `SendMessage`/`SendDirect` abrem o envelope `{success,data}`; teste HTTP real cobre POST/response/posições.
18. **Sticker** não ganha suporte nativo neste recorte; `migration` não adiciona `CHECK` (transições restritas no repositório).
19. **Documentação pública**: `web/docs/docs/api/{receber-eventos,midia}.md` e guias de canais foram atualizados em tasks próprias (um arquivo por task); referências ao formato antigo ficam só na nota de migração `docs/migrations/2026-12-17-webhook-content-attachments.md` (linkada do README do SDK como `../../docs/migrations/...`).
20. **PostgreSQL descartável e artefatos fora da worktree**: cada check de integração usa banco único (`linktor_test_<runid>`) e `-p 1`; nunca banco compartilhado, pois os testes executam `DROP SCHEMA public CASCADE`. Verificação final usa `--incremental false` no `tsc` em `Push-Location web\admin`/`Pop-Location`, o bloco PowerShell da Task 40 em cópia descartável (incluindo o servidor Next, para não escrever `.next` na worktree) e binário do servidor em `$env:TEMP`.
21. **Ordem de commit/revisão**: o controller commita apenas o arquivo da task após o retorno do implementer, antes da revisão do revisor; o rodapé foi alinhado a essa ordem.

**Execução:** Subagent-Driven — um subagent por task, despachado assim que as tasks de `Depends on:` estiverem aprovadas e commitadas e os arquivos livres (sem barreira de fase). O controller commita apenas o arquivo da task após o retorno do implementer, antes da revisão do `revisor-pleno`; após aprovação, a próxima task disponível é despachada. O plano e o PR finais vão para `revisor-senior`.
