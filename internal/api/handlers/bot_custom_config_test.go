package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preservingBotRepository mirrors BotRepository.Update semantics without a DB:
// blank/redacted incoming token keeps the stored value unless ClearCustomAPIKey
// explicitly removes it. FindByID returns a copy so the stored row is not
// mutated before Update.
type preservingBotRepository struct {
	*mockBotRepository
}

func (r *preservingBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.mockBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	clone := *bot
	return &clone, nil
}

func (r *preservingBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if r.ReturnError != nil {
		return r.ReturnError
	}
	existing := r.mockBotRepository.Bots[bot.ID]
	out := *bot
	if existing != nil && !out.Config.ClearCustomAPIKey &&
		(out.Config.CustomAPIKey == "" || out.Config.CustomAPIKey == entity.RedactedSecret) {
		out.Config.CustomAPIKey = existing.Config.CustomAPIKey
	}
	out.Config.ClearCustomAPIKey = false
	r.mockBotRepository.Bots[bot.ID] = &out
	return nil
}

func setupPreservingBotHandler(t *testing.T) (*BotHandler, *preservingBotRepository) {
	t.Helper()
	repo := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	botService := service.NewBotService(repo, channelRepo, contextRepo, contextService, aiFactory, flowEngine)
	return NewBotHandler(botService), repo
}

func seedCustomBotForHandler(repo *preservingBotRepository) *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomModelAlias = "meu"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-stored"
	repo.Bots["bot-1"] = bot
	return bot
}

func TestBotHandler_UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)

	profile := "new profile"
	empty := ""
	redacted := entity.RedactedSecret
	cases := []struct {
		name string
		body UpdateBotConfigRequest
	}{
		{name: "absent", body: UpdateBotConfigRequest{SystemPrompt: &profile}},
		{name: "empty", body: UpdateBotConfigRequest{CustomAPIKey: &empty}},
		{name: "redacted", body: UpdateBotConfigRequest{CustomAPIKey: &redacted}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", tc.body)
			c.Set("tenant_id", "tenant-1")
			c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
			handler.UpdateConfig(c)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
			assert.NotContains(t, w.Body.String(), "sk-stored")
			assert.Contains(t, w.Body.String(), entity.RedactedSecret)
		})
	}
}

func TestBotHandler_UpdateConfig_CustomTokenlessClearsAndDestinationChangeRequiresCredential(t *testing.T) {
	t.Run("tokenless clears stored token", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{Tokenless: true})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusOK, w.Code)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})

	t.Run("changed destination with blank token rejected; new token accepted", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomBaseURL: &newURL})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "https://api.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)

		newKey := "sk-dest-new"
		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			CustomAPIKey:  &newKey,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "https://outro.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-dest-new", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-dest-new")
	})
}

func TestBotHandler_Update_ProviderValidationAndConversionToCustom(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	repo.Bots["bot-1"] = bot

	for _, provider := range []string{"", "garbage"} {
		p := provider
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{Provider: &p})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, "provider %q should be rejected", provider)
		assert.Equal(t, entity.AIProviderOpenAI, repo.Bots["bot-1"].Provider)
	}

	provider := "custom"
	model := "modelo-1"
	alias := "meu endpoint"
	baseURL := "https://api.exemplo.com/v1/"
	key := "sk-converted"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
		Provider:         &provider,
		Model:            &model,
		CustomModelAlias: &alias,
		CustomBaseURL:    &baseURL,
		CustomAPIKey:     &key,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code)
	stored := repo.Bots["bot-1"]
	assert.Equal(t, entity.AIProviderCustom, stored.Provider)
	assert.Equal(t, "modelo-1", stored.Model)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
	assert.Equal(t, "meu endpoint", stored.Config.CustomModelAlias)
	assert.Equal(t, "sk-converted", stored.Config.CustomAPIKey)
	assert.NotContains(t, w.Body.String(), "sk-converted")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)
}
