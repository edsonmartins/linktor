# Caminho legado `BotServiceImpl.processAIMessage` (V1) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Dar ao caminho legado de geração (`BotServiceImpl.processAIMessage`, em `internal/application/service/bot.go`) o mesmo tratamento multimodal de entrada dos bots `custom`: anexos da mensagem atual assinados na última mensagem do usuário, `MessageID` propagado, e aviso estruturado para provedores não-custom.

**Architecture:** `BotServiceImpl` ganha um assinador opcional (`SetMediaSigner`) e, ao montar o `CompletionRequest` em `processAIMessage`, copia a fatia de mensagens e só mapeia `message.Attachments` para a última mensagem `user` quando `bot.Provider == entity.AIProviderCustom`; anexos só são assinados/encaminhados se `message.ConversationID == conversation.ID` e se `media.ScopedInputURL` autorizar origem/chave. No escopo vira `MediaAttachment` com URL assinada (`mediaSigner.SignURL`, nil-safe) e `Filename` sanitizado (`media.SafeFilename`). Mensagem não vinculada e anexo vinculado fora do escopo nunca são assinados nem encaminhados e degradam com nota textual própria + log `ai_attachment_degraded` com `reason` distinto (`message_unlinked` vs `media_out_of_scope`). Não-custom loga `ai_attachment_not_forwarded_non_custom` e segue texto-only; `MessageID` (`json:"-"`) é sempre preenchido.

**Tech Stack:** Go 1.26 (`go.mod`), testes com `testing` + `github.com/stretchr/testify` (`assert`/`require`), logger `go.uber.org/zap` via `pkg/logger`, contratos F0 `internal/media` e `internal/infrastructure/storage` (`storage.MediaSigner`).

## Global Constraints

- Somente bots `Provider == "custom"` encaminham anexos; demais provedores logam `ai_attachment_not_forwarded_non_custom` e seguem texto-only.
- Payload texto-only (sem anexos) permanece **byte a byte idêntico** nos dois estilos custom e nos provedores nativos (OpenAI nativo/OpenRouter).
- Tetos: 64 MiB binários por mídia e agregado por direção; 50 MiB para `audio_url` no Responses; 88 MiB de corpo JSON agregado só nas completions de conversa custom. Go 1.26 (`go.mod`).
- Segurança: `filename` do provedor sanitizado (`media.SafeFilename`); URL externa devolvida pela IA buscada com a política de egresso (`egress.Policy`, mesmo `AllowLocal` da #16); logs nunca incluem credenciais, bytes binários nem URLs.
- **Um arquivo por task**; commits somente pelo controller, apenas com o arquivo da task.
- Só `bot.response` usa workers concorrentes; análise e escalonamento seguem seriais.
- Escopo V1: apenas `internal/application/service/bot.go` e `internal/application/service/bot_multimodal_test.go`; sem adapter real nem JetStream; nada de `GenerateAIResponseUseCase` (V4) ou adapter (V6).
- Vínculo obrigatório: só usa anexos quando `message.ConversationID == conversation.ID`; **mensagem não vinculada** nunca é assinada nem encaminhada e degrada com nota textual + log `ai_attachment_degraded` (`reason: message_unlinked`).
- Escopo de mídia: cada anexo vinculado passa por `media.ScopedInputURL`; **anexo vinculado fora do escopo** degrada com nota textual + log `ai_attachment_degraded` (`reason: media_out_of_scope`), sem assinatura nem encaminhamento.
- URL enviada ao modelo é a cópia assinada (`mediaSigner.SignURL`, nil-safe); nome do anexo sanitizado (`media.SafeFilename`).

## Decisões do plano (ambiguidades e divergências)

- **Mensagem não vinculada degrada (resolução do dono da spec; diverge do T37 do monólito):** o monólito ignorava silenciosamente anexos de mensagem não vinculada (`message.ConversationID != conversation.ID`). Por resolução obrigatória do dono da spec, os dois casos degradam com nota + log distintos: (a) mensagem não vinculada → nota `"\n[Anexo não enviado ao modelo: mensagem não vinculada à conversa.]"` + `ai_attachment_degraded` com `reason: "message_unlinked"`; (b) anexo vinculado fora do escopo → nota `"\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"` + `ai_attachment_degraded` com `reason: "media_out_of_scope"`. Nenhum dos dois assina ou encaminha anexos.
- **Log non-custom:** `ai_attachment_not_forwarded_non_custom` é emitido sempre que a mensagem tem anexos e `bot.Provider != entity.AIProviderCustom` (o guard de provedor é avaliado antes do de vínculo); campos `provider`, `message_id`, `conversation_id`, `attachments` (quantidade); sem URL. Mensagem não-custom nunca mapeia anexos.
- **Nota/log por anexo rejeitado:** cada anexo rejeitado (não vinculado ou fora do escopo) acrescenta exatamente uma nota ao `Content` da última mensagem `user` e emite exatamente um `ai_attachment_degraded` com `message_id`, `conversation_id`, `attachment_id` e `reason`; dois anexos rejeitados geram duas notas e dois logs. Nota e log não incluem URL, filename nem bytes.
- **`media.SafeFilename` no mapeamento:** o trecho de detalhe T37 do monólito copiava `att.Filename` cru; a spec V1 (req. 4) exige sanitização, então o plano usa `Filename: media.SafeFilename(att.Filename)` (se sanitizar para `""`, o campo fica vazio e `omitempty` o omite do JSON; o adapter decide fallback).
- **Ordem teste → implementação:** Task 1 cria o teste (vermelho de compilação por `SetMediaSigner` indefinido) e Task 2 implementa e fecha; preserva o encadeamento T36→T37 do monólito e a fase derivada (Task 2 = fase 2).
- **Import sem alias:** `bot.go` usa `"github.com/msgfy/linktor/internal/infrastructure/storage"` como `storage` (não há conflito de nome no arquivo; o monólito usava alias `storageLib` sem necessidade).
- **`MessageID` incondicional:** preenchido em todo `CompletionRequest` de `processAIMessage` (custom e não-custom), via helper `messageID(message)`; o campo tem `json:"-"` (F0), então o payload texto-only permanece byte a byte igual.
- **Anexos todos degradados:** `atts` é slice vazio (`make(..., 0, n)`), atribuído à mensagem; `attachments,omitempty` omite slice vazio no JSON, mantendo o payload texto-only idêntico.
- **Captura isolada de logs:** mantém `logger.Init("warn", "json")` e captura de stderr, como nos testes de `internal/adapters/ai/openrouter/provider_test.go` e `internal/adapters/ai/opencode/provider_test.go`. Diverge no isolamento: `pkg/logger` mantém um ponteiro privado e não oferece API para reinstalar o logger anterior; reexecutar só o teste em subprocesso com `os/exec` preserva intactos o logger anterior e `os.Stderr` do processo pai, sem mudar a API de produção. `Cmd.Run` drena e fecha ambas as pontas do pipe de stderr, inclusive se uma asserção abortar no filho; as asserções do pai só começam após `Run`.
- **Verificação vs checkpoint (divergência de ambiente):** o aceite local é `go test ./internal/application/service/...`. Não há runner Linux neste fluxo de verticais: o controller valida a suíte global no SHA final de cada vertical no Windows, com os três skips e a regra de rerun do baseline dos ledgers (Step 4). Como o PR V1→F0 não tem `main` como base, o gate obrigatório da suíte global sem filtro em Linux é o CI do PR final F0→`main`.

---

## Phase 1: Teste do caminho legado

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 1: Teste do caminho legado `BotServiceImpl.processAIMessage` com anexos

**Depends on:** []

**Files:**
- Create: `internal/application/service/bot_multimodal_test.go`

**Verify:** `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v` — Expected: FAIL [build failed] — `svc.SetMediaSigner undefined` (baseline vermelho; Task 2 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.MediaAttachment`, `Message`, `CompletionRequest` (F0, `internal/application/service/ai_provider.go`); `entity.Message`/`entity.MessageAttachment`; `storage.NewMediaSigner` (`internal/infrastructure/storage/mediasign.go`); `logger.Init`/`logger.Warn` (`pkg/logger/logger.go`); helpers `newTestBotService`, `mockAIProvider`, `NewMockBotRepository` de `internal/application/service/bot_test.go`; `NewAIProviderFactory`, `SetCustomProviderBuilder` de `internal/application/service/ai_provider.go`.
- Produces: testes `TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments`, `TestProcessAIMessage_Multimodal_LegacyNonCustomDoesNotForward`, `TestProcessAIMessage_Multimodal_LegacyUnlinkedConversationDegrades`, `TestProcessAIMessage_Multimodal_LegacyOutOfScopeDegrades`, `TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical`; ajudantes `legacyCustomBot`, `legacyValidAttachment`, `legacyConversation`, `captureWarnLogs`, `assertLegacyDegradationLogs`, `legacyBaselineJSON`; constantes `legacyNoteUnlinked`, `legacyNoteOutOfScope`, `legacyValidMediaURL`.

- [ ] **Step 1: Write the test file**

Criar `internal/application/service/bot_multimodal_test.go`:

```go
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	legacyNoteUnlinked   = "\n[Anexo não enviado ao modelo: mensagem não vinculada à conversa.]"
	legacyNoteOutOfScope = "\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"
	legacyValidMediaURL  = "https://api.test/api/v1/media/attachments/tenant-1/a.png"
)

func legacyCustomBot() *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom", entity.BotTypeAI, entity.AIProviderCustom, "m")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://ai.example/v1"
	return bot
}

func legacyConversation(id string) *entity.Conversation {
	return &entity.Conversation{ID: id, TenantID: "tenant-1", ChannelID: "ch-1"}
}

func legacyValidAttachment() *entity.MessageAttachment {
	return &entity.MessageAttachment{
		ID: "att-1", Type: "image", MimeType: "image/png",
		Filename:  "bad\r\nname.png",
		URL:       legacyValidMediaURL,
		SizeBytes: 10,
	}
}

// captureWarnLogs returns events in the parent; only the child runs the scenario.
func captureWarnLogs(t *testing.T) (events []map[string]any, inParent bool) {
	t.Helper()
	const childEnv = "LINKTOR_TEST_V1_WARN_CHILD"
	if os.Getenv(childEnv) == t.Name() {
		require.NoError(t, logger.Init("warn", "json"))
		return nil, false
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.timeout=30s")
	cmd.Env = append(cmd.Environ(), childEnv+"="+t.Name())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	require.NoError(t, err, "child stdout:\n%s\nchild stderr:\n%s", stdout.String(), stderr.String())

	dec := json.NewDecoder(&stderr)
	for {
		var event map[string]any
		err := dec.Decode(&event)
		if err == io.EOF {
			return events, true
		}
		require.NoError(t, err)
		require.NotNil(t, event)
		delete(event, "ts")
		delete(event, "caller")
		events = append(events, event)
	}
}

func assertLegacyDegradationLogs(t *testing.T, events []map[string]any, conversationID, reason string, attachmentIDs ...string) {
	t.Helper()
	require.Len(t, events, len(attachmentIDs))
	pending := make(map[string]bool, len(attachmentIDs))
	for _, id := range attachmentIDs {
		pending[id] = true
	}
	for _, event := range events {
		id, _ := event["attachment_id"].(string)
		require.Contains(t, pending, id, "unexpected or duplicate attachment_id")
		assert.Equal(t, map[string]any{
			"level":           "warn",
			"msg":             "ai_attachment_degraded",
			"reason":          reason,
			"attachment_id":   id,
			"message_id":      "msg-1",
			"conversation_id": conversationID,
		}, event, "attachment_id=%s", id)
		delete(pending, id)
	}
}

func legacyBaselineJSON(t *testing.T, svc *BotServiceImpl, bot *entity.Bot, conversationID, content string) []byte {
	t.Helper()
	messages, err := svc.contextService.BuildMessagesForAI(context.Background(), conversationID, bot.Config.SystemPrompt, content, bot.Config.ContextWindowSize)
	require.NoError(t, err)
	b, err := json.Marshal(&CompletionRequest{
		Messages:       messages,
		Model:          bot.Model,
		MaxTokens:      bot.Config.MaxTokens,
		Temperature:    bot.Config.Temperature,
		Tools:          bot.GetTools(),
		ToolChoice:     bot.Config.ToolChoice,
		ConversationID: conversationID,
	})
	require.NoError(t, err)
	return b
}

func TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments(t *testing.T) {
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, "msg-1", mock.lastReq.MessageID)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	att := last.Attachments[0]
	assert.Equal(t, "att-1", att.ID)
	assert.Equal(t, "image", att.Type)
	assert.Equal(t, "image/png", att.MimeType)
	assert.Equal(t, "bad__name.png", att.Filename)
	assert.Equal(t, int64(10), att.SizeBytes)
	assert.Contains(t, att.URL, "exp=")
	assert.Contains(t, att.URL, "sig=")
}

func TestProcessAIMessage_Multimodal_LegacyNonCustomDoesNotForward(t *testing.T) {
	if events, inParent := captureWarnLogs(t); inParent {
		require.Len(t, events, 1)
		assert.Equal(t, map[string]any{
			"level":           "warn",
			"msg":             "ai_attachment_not_forwarded_non_custom",
			"provider":        "openai",
			"message_id":      "msg-1",
			"conversation_id": "conv-1",
			"attachments":     float64(1),
		}, events[0])
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, "msg-1", mock.lastReq.MessageID)
	for _, m := range mock.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
}

func TestProcessAIMessage_Multimodal_LegacyUnlinkedConversationDegrades(t *testing.T) {
	if events, inParent := captureWarnLogs(t); inParent {
		assertLegacyDegradationLogs(t, events, "other-conv", "message_unlinked", "att-1")
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "other-conv", "older", "msg-0"))
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("other-conv"), legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	assert.Empty(t, last.Attachments)
	assert.Equal(t, "hi"+legacyNoteUnlinked, last.Content)
	assert.NotContains(t, last.Content, "https://")
}

func TestProcessAIMessage_Multimodal_LegacyOutOfScopeDegrades(t *testing.T) {
	if events, inParent := captureWarnLogs(t); inParent {
		assertLegacyDegradationLogs(t, events, "conv-1", "media_out_of_scope", "att-1", "att-2")
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{
			{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://evil.example/api/v1/media/attachments/tenant-1/a.png", SizeBytes: 10},
			{ID: "att-2", Type: "image", MimeType: "image/png", Filename: "b.png", URL: "https://evil.example/api/v1/media/attachments/tenant-1/b.png", SizeBytes: 11},
		},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	assert.Empty(t, last.Attachments)
	assert.Equal(t, "hi"+legacyNoteOutOfScope+legacyNoteOutOfScope, last.Content)
}

func TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical(t *testing.T) {
	ctx := context.Background()

	t.Run("custom text-only without attachments", func(t *testing.T) {
		factory := NewAIProviderFactory()
		mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
		SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
		t.Cleanup(func() { SetCustomProviderBuilder(nil) })
		svc := newTestBotService(NewMockBotRepository(), nil, factory)
		svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
		require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
		bot := legacyCustomBot()
		expected := legacyBaselineJSON(t, svc, bot, "conv-1", "hi")
		message := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Content: "hi"}
		_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
		require.NoError(t, err)
		require.NotNil(t, mock.lastReq)
		assert.Equal(t, "msg-1", mock.lastReq.MessageID)
		got, err := json.Marshal(mock.lastReq)
		require.NoError(t, err)
		assert.Equal(t, string(expected), string(got))
		assert.NotContains(t, string(got), `"attachments"`)
		assert.NotContains(t, string(got), "message_id")
		assert.NotContains(t, string(got), "msg-1")
	})

	t.Run("non-custom with valid attachment", func(t *testing.T) {
		factory := NewAIProviderFactory()
		mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
		factory.Register(mock)
		svc := newTestBotService(NewMockBotRepository(), nil, factory)
		svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
		require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
		bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		expected := legacyBaselineJSON(t, svc, bot, "conv-1", "hi")
		message := &entity.Message{
			ID: "msg-1", ConversationID: "conv-1", Content: "hi",
			Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
		}
		_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
		require.NoError(t, err)
		require.NotNil(t, mock.lastReq)
		assert.Equal(t, "msg-1", mock.lastReq.MessageID)
		got, err := json.Marshal(mock.lastReq)
		require.NoError(t, err)
		assert.Equal(t, string(expected), string(got))
		assert.NotContains(t, string(got), `"attachments"`)
		assert.NotContains(t, string(got), "message_id")
		assert.NotContains(t, string(got), "msg-1")
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v`
Expected: FAIL [build failed] — `svc.SetMediaSigner undefined`.

---

## Phase 2: Implementação do mapeamento multimodal

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: Mapeamento multimodal e `SetMediaSigner` em `BotServiceImpl`

**Depends on:** [1]

**Files:**
- Modify: `internal/application/service/bot.go` — imports (linhas 3–17); campos de `BotServiceImpl` (linhas 76–84) e `SetMediaSigner` junto de `SetVREService` (linhas 105–108); `processAIMessage` (linhas 537–569) e helper `messageID` logo após `processAIMessage` (linha 623).

**Verify:** `go test ./internal/application/service/...` — Expected: PASS (aceite local da V1; inclui os cinco `TestProcessAIMessage_Multimodal_*` da Task 1 e a suíte existente do pacote). A validação global no SHA final é responsabilidade do controller (Step 4), separada do aceite local.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (testes `TestProcessAIMessage_Multimodal_*`); `message.Attachments` (`[]*entity.MessageAttachment`), `entity.Channel.Type`/`TenantID` e `repository.ChannelRepository.FindByID`; `media.ScopedInputURL(raw, base, tenant, channelType, channelID) (string, bool)` (`internal/media/urls.go`); `media.SafeFilename(name) string` (`internal/media/filename.go`); `(*storage.MediaSigner).SignURL(raw string) string` nil-safe (`internal/infrastructure/storage/mediasign.go`); `CompletionRequest.MessageID` e `Message.Attachments` (`service.MediaAttachment`, `internal/application/service/ai_provider.go`).
- Produces: `func (s *BotServiceImpl) SetMediaSigner(signer *storage.MediaSigner, mediaBase string)`; campos `mediaSigner *storage.MediaSigner` e `mediaBase string` em `BotServiceImpl`; `processAIMessage` envia `Messages: requestMessages` (cópia com anexos assinados na última mensagem `user` quando custom+vinculada+no escopo; nota de degradação `message_unlinked` quando custom+desvinculada; nota `media_out_of_scope` quando vinculada+fora do escopo), loga `ai_attachment_not_forwarded_non_custom` (provider, message_id, conversation_id, attachments) para não-custom, loga `ai_attachment_degraded` (`reason` `message_unlinked` ou `media_out_of_scope`, message_id, conversation_id, attachment_id) por anexo rejeitado, e preenche `MessageID` via `messageID(message)`.

- [ ] **Step 1: Run the red baseline**

Run: `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v`
Expected: FAIL [build failed] — `svc.SetMediaSigner undefined` (baseline registrado na Task 1; nenhuma edição ainda).

- [ ] **Step 2: Write the minimal implementation in `internal/application/service/bot.go`**

Em `internal/application/service/bot.go`, adicionar os imports `storage` e `media` ao bloco existente:

```go
import (
	"context"
	stderrors "errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)
```

No struct `BotServiceImpl`, adicionar os campos de mídia:

```go
type BotServiceImpl struct {
	botRepo        repository.BotRepository
	channelRepo    repository.ChannelRepository
	contextRepo    repository.ConversationContextRepository
	contextService *ConversationContextService
	aiFactory      *AIProviderFactory
	flowEngine     *FlowEngineService
	vreService     *VREService // VRE for visual responses
	mediaSigner    *storage.MediaSigner
	mediaBase      string
}
```

Ao lado de `SetVREService`, adicionar o setter:

```go
// SetMediaSigner installs the optional media URL signer used for legacy
// processAIMessage input attachments (nil-safe). Must be called before the
// first ProcessMessage on a custom bot.
func (s *BotServiceImpl) SetMediaSigner(signer *storage.MediaSigner, mediaBase string) {
	s.mediaSigner = signer
	s.mediaBase = mediaBase
}
```

Em `processAIMessage`, logo após `tools := bot.GetTools()` e antes de `provider.Complete`, inserir o mapeamento:

```go
	// Map the current message's attachments onto the last user message only
	// for custom bots; unlinked messages and out-of-scope media degrade with
	// a visible note and warning instead of being signed or forwarded.
	requestMessages := append([]Message(nil), messages...)
	if message != nil && len(message.Attachments) > 0 {
		if bot.Provider != entity.AIProviderCustom {
			logger.Warn("ai_attachment_not_forwarded_non_custom",
				zap.String("provider", string(bot.Provider)),
				zap.String("message_id", message.ID),
				zap.String("conversation_id", conversation.ID),
				zap.Int("attachments", len(message.Attachments)))
		} else if len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
			linked := message.ConversationID == conversation.ID
			channelType := ""
			if linked && s.channelRepo != nil {
				if ch, err := s.channelRepo.FindByID(ctx, conversation.ChannelID); err == nil && ch != nil && ch.TenantID == conversation.TenantID {
					channelType = string(ch.Type)
				}
			}
			atts := make([]MediaAttachment, 0, len(message.Attachments))
			for _, att := range message.Attachments {
				if att == nil {
					continue
				}
				if !linked {
					requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: mensagem não vinculada à conversa.]"
					logger.Warn("ai_attachment_degraded",
						zap.String("reason", "message_unlinked"),
						zap.String("message_id", message.ID),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))
					continue
				}
				durable, allowed := media.ScopedInputURL(att.URL, s.mediaBase, conversation.TenantID, channelType, conversation.ChannelID)
				if !allowed {
					requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"
					logger.Warn("ai_attachment_degraded",
						zap.String("reason", "media_out_of_scope"),
						zap.String("message_id", message.ID),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))
					continue
				}
				atts = append(atts, MediaAttachment{
					ID:        att.ID,
					Type:      att.Type,
					MimeType:  att.MimeType,
					Filename:  media.SafeFilename(att.Filename),
					URL:       s.mediaSigner.SignURL(durable),
					SizeBytes: att.SizeBytes,
				})
			}
			requestMessages[len(requestMessages)-1].Attachments = atts
		}
	}
```

Na chamada `provider.Complete`, trocar `Messages: messages` por `Messages: requestMessages` e adicionar `MessageID: messageID(message)`:

```go
	completion, err := provider.Complete(ctx, &CompletionRequest{
		Messages:       requestMessages,
		Model:          bot.Model,
		MaxTokens:      bot.Config.MaxTokens,
		Temperature:    bot.Config.Temperature,
		Tools:          tools,
		ToolChoice:     bot.Config.ToolChoice,
		ConversationID: conversation.ID,
		MessageID:      messageID(message),
	})
```

Logo após o fechamento de `processAIMessage` e antes de `handleToolCalls`, adicionar o helper:

```go
// messageID returns the current message id for adapter log correlation.
func messageID(message *entity.Message) string {
	if message == nil {
		return ""
	}
	return message.ID
}
```

- [ ] **Step 3: Run the tests and watch them pass**

Run: `go test ./internal/application/service/...`
Expected: PASS (`ok github.com/msgfy/linktor/internal/application/service`), incluindo os cinco testes da Task 1 e a suíte existente.

- [ ] **Step 4: Record the checkpoint at the final committed SHA**

Após o commit do controller (somente `internal/application/service/bot.go`), o controller roda `go test ./internal/application/service/...` no SHA final e registra o resultado como aceite local da V1.

Separadamente, como em cada vertical, o controller roda a suíte global no mesmo SHA final no Windows e registra comando, SHA e resultado no ledger:

```powershell
go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...
```

O `-skip` cobre somente os três testes determinísticos pré-existentes do baseline Windows. Se `internal/adapters/webchat` falhar em `TestHandleClientMessage_SameSessionKeepsOneConversation` sob carga, repetir a suíte global no mesmo SHA antes de tratar a falha como regressão e registrar ambos os resultados, conforme `.superpowers/sdd/plano-f0-fundacao/progress.md` (checkpoints 1–3b); não incluir esse flake no `-skip`.

No passo final da decomposição, após integrar todas as verticais na F0, o PR F0→`main` dispara `.github/workflows/ci.yml` para Linux (`ubuntu-latest`). A execução global de `go test ./...` sem filtro (no workflow: `go test -race -count=1 ./...`) é gate de merge da F0. O PR V1→F0 não dispara esse CI padrão; não exigir uma execução sem filtro no Windows.
