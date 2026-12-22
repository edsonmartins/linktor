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
