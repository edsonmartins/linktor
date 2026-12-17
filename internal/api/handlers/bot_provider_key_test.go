package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// providerKeyPreservingRepository mirrors BotRepository's provider-override
// semantics without a DB — the same role preservingBotRepository plays for the
// custom token: an empty or redacted incoming ProviderAPIKey keeps the stored
// value, ClearProviderAPIKey removes it, any other value replaces it.
// FindByID returns a copy so the stored row is not mutated before Update.
// The incoming write is recorded so tests can tell an atomic preserve from a
// plaintext rewrite.
type providerKeyPreservingRepository struct {
	*mockBotRepository
	lastIncomingProviderAPIKey string
}

func (r *providerKeyPreservingRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.mockBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	clone := *bot
	return &clone, nil
}

func (r *providerKeyPreservingRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if r.ReturnError != nil {
		return r.ReturnError
	}
	r.lastIncomingProviderAPIKey = bot.Config.ProviderAPIKey
	out := *bot
	stored := r.mockBotRepository.Bots[bot.ID]
	switch {
	case out.Config.ClearProviderAPIKey:
		out.Config.ProviderAPIKey = ""
	case out.Config.ProviderAPIKey == "" || out.Config.ProviderAPIKey == entity.RedactedSecret:
		if stored != nil {
			out.Config.ProviderAPIKey = stored.Config.ProviderAPIKey
		}
	}
	out.Config.ClearProviderAPIKey = false
	r.mockBotRepository.Bots[bot.ID] = &out
	return nil
}

func setupProviderKeyBotHandler(t *testing.T) (*BotHandler, *providerKeyPreservingRepository) {
	t.Helper()
	repo := &providerKeyPreservingRepository{mockBotRepository: newMockBotRepository()}
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	// Fixture env credential for the required-policy providers (same as
	// setupPreservingBotHandler): these tests do not target the policy.
	aiFactory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:      "test-key-fixture",
		entity.AIProviderAnthropic:   "test-key-fixture",
		entity.AIProviderOpenRouter:  "test-key-fixture",
		entity.AIProviderOpenCodeGo:  "test-key-fixture",
		entity.AIProviderOpenCodeZen: "test-key-fixture",
	})
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	botService := service.NewBotService(repo, channelRepo, contextRepo, contextService, aiFactory, flowEngine)
	return NewBotHandler(botService), repo
}

// setupCredentialFreeBotHandler is setupBotTest without the env credential
// fixture: with no env credential and no store, the required-credential policy
// must block the provider.
func setupCredentialFreeBotHandler(t *testing.T) (*BotHandler, *mockBotRepository) {
	t.Helper()
	botRepo := newMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	botService := service.NewBotService(botRepo, channelRepo, contextRepo, contextService, aiFactory, flowEngine)
	return NewBotHandler(botService), botRepo
}

func TestBotHandler_Create_ProviderAPIKeySaved(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	body := map[string]any{
		"name":             "OpenAI Bot",
		"type":             "ai",
		"provider":         "openai",
		"model":            "gpt-4",
		"provider_api_key": "sk-provider-override",
	}
	w, c := newTestContext(http.MethodPost, "/bots", body)
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)

	require.Equal(t, http.StatusCreated, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-provider-override")

	var resp struct {
		Data struct {
			Config struct {
				ProviderAPIKey string `json:"provider_api_key"`
			} `json:"config"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, entity.RedactedSecret, resp.Data.Config.ProviderAPIKey)

	// The stored bot keeps the real token (redaction happens at serialization).
	var stored *entity.Bot
	for _, b := range botRepo.Bots {
		stored = b
	}
	require.NotNil(t, stored)
	assert.Equal(t, "sk-provider-override", stored.Config.ProviderAPIKey)
}

func TestBotHandler_Create_ProviderAPIKeyOnCustom400(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	body := map[string]any{
		"name":             "Custom Bot",
		"type":             "ai",
		"provider":         "custom",
		"model":            "modelo-1",
		"custom_base_url":  "https://api.exemplo.com/v1",
		"provider_api_key": "sk-not-accepted",
	}
	w, c := newTestContext(http.MethodPost, "/bots", body)
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Empty(t, botRepo.Bots)
}

func TestBotHandler_Create_RequiredWithoutCredential400(t *testing.T) {
	handler, botRepo := setupCredentialFreeBotHandler(t)

	body := map[string]any{
		"name":     "OpenAI Bot",
		"type":     "ai",
		"provider": "openai",
		"model":    "gpt-4",
	}
	w, c := newTestContext(http.MethodPost, "/bots", body)
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)

	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "AI provider openai requires an API token")
	assert.Empty(t, botRepo.Bots)
}

func TestBotHandler_Update_ClearProviderAPIKey(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Config.ProviderAPIKey = "sk-old-override"
	botRepo.Bots["bot-1"] = bot

	w, c := newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{"clear_provider_api_key": true})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code)
	stored := botRepo.Bots["bot-1"]
	assert.True(t, stored.Config.ClearProviderAPIKey, "repo must receive ClearProviderAPIKey: true")
	assert.Empty(t, stored.Config.ProviderAPIKey)
}

func TestBotHandler_UpdateConfig_ProviderAPIKeyPreserved(t *testing.T) {
	handler, repo := setupProviderKeyBotHandler(t)
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Config.ProviderAPIKey = "sk-stored-provider"
	repo.Bots["bot-1"] = bot

	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", map[string]any{
		"provider_api_key": entity.RedactedSecret,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	require.Equal(t, http.StatusOK, w.Code)
	// The write must carry the atomic-preserve marker, never the plaintext:
	// the repository keeps the stored value.
	assert.Equal(t, entity.RedactedSecret, repo.lastIncomingProviderAPIKey)
	assert.Equal(t, "sk-stored-provider", repo.Bots["bot-1"].Config.ProviderAPIKey)
	assert.NotContains(t, w.Body.String(), "sk-stored-provider")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)
}
