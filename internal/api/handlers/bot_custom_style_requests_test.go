package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotHandler_Create_CustomAPIStyle(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	w, c := newTestContext(http.MethodPost, "/bots", CreateBotRequest{
		Name: "Custom Bot", Type: "customer_service", Provider: "custom", Model: "modelo-1",
		CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Len(t, botRepo.Bots, 1)
	for _, stored := range botRepo.Bots {
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
	}

	w, c = newTestContext(http.MethodPost, "/bots", CreateBotRequest{
		Name: "Custom Bot", Type: "customer_service", Provider: "custom", Model: "modelo-1",
		CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: "bogus",
	})
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Len(t, botRepo.Bots, 1)

	w, c = newTestContext(http.MethodPost, "/bots", CreateBotRequest{
		Name: "OpenAI Bot", Type: "customer_service", Provider: "openai", Model: "gpt-4",
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "custom_api_style is only supported by the custom provider")
	assert.Len(t, botRepo.Bots, 1)
}

func TestBotHandler_UpdateAndConfig_CustomAPIStyle(t *testing.T) {
	style := entity.CustomAPIStyleResponses
	bad := "bogus"

	// PUT /bots/:id (custom)
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIStyle: &bad})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	// Non-custom bot: explicit style rejected.
	openaiBot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	openaiBot.ID = "bot-openai"
	repo.Bots["bot-openai"] = openaiBot
	w, c = newTestContext(http.MethodPut, "/bots/bot-openai", UpdateBotRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-openai"}}
	handler.Update(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Empty(t, repo.Bots["bot-openai"].Config.CustomAPIStyle)

	// PUT /bots/:id/config (custom)
	handler, repo = setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)
	w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIStyle: &bad})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	// PUT /bots/:id/config on a non-custom bot: omission accepted (dormant style
	// preserved), explicit same value rejected.
	handler, repo = setupPreservingBotHandler(t)
	openaiBot = entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	openaiBot.ID = "bot-openai"
	openaiBot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
	repo.Bots["bot-openai"] = openaiBot
	prompt := "novo prompt"
	w, c = newTestContext(http.MethodPut, "/bots/bot-openai/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-openai"}}
	handler.UpdateConfig(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-openai"].Config.CustomAPIStyle)

	w, c = newTestContext(http.MethodPut, "/bots/bot-openai/config", UpdateBotConfigRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-openai"}}
	handler.UpdateConfig(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "custom_api_style is only supported by the custom provider")
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-openai"].Config.CustomAPIStyle)
}

// rotatingStyleBotRepository simulates a concurrent PUT /bots/:id that commits
// a new style right after the handler's first read (call #0). Later reads see
// the new style; a handler that forwards the read snapshot gets 409 from the
// service check, while a handler that drops it would overwrite the new style.
type rotatingStyleBotRepository struct {
	*preservingBotRepository
	findCalls    int
	rotatedStyle string
}

func (r *rotatingStyleBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.preservingBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.findCalls == 0 {
		if stored := r.mockBotRepository.Bots[id]; stored != nil {
			moved := *stored
			moved.Config.CustomAPIStyle = r.rotatedStyle
			r.mockBotRepository.Bots[id] = &moved
		}
	}
	r.findCalls++
	return bot, nil
}

func newHandlerWithBotRepo(repo repository.BotRepository) *BotHandler {
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	aiFactory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:      "sk-fixture",
		entity.AIProviderAnthropic:   "sk-fixture",
		entity.AIProviderOpenRouter:  "sk-fixture",
		entity.AIProviderOpenCodeGo:  "sk-fixture",
		entity.AIProviderOpenCodeZen: "sk-fixture",
	})
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	return NewBotHandler(service.NewBotService(repo, channelRepo, contextRepo, contextService, aiFactory, flowEngine))
}

func TestBotHandler_UpdateConfig_ConcurrentStyleChangeReturnsConflictPreservingNewStyle(t *testing.T) {
	base := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	repo := &rotatingStyleBotRepository{preservingBotRepository: base, rotatedStyle: entity.CustomAPIStyleResponses}
	handler := newHandlerWithBotRepo(repo)
	bot := seedCustomBotForHandler(base)
	bot.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
	originalPrompt := bot.Config.SystemPrompt

	prompt := "novo prompt"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	stored := base.Bots["bot-1"]
	require.NotNil(t, stored)
	assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle, "concurrent style must be preserved")
	assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale write must not apply")
}

// rotatingProviderBotRepository simulates a concurrent PUT /bots/:id that
// converts the bot from custom to openai right after the handler's first read
// (call #0), leaving URL and style unchanged/dormant. Later reads see the
// converted provider; a handler that forwards the provider snapshot gets 409
// from the service check, while a handler that drops it would accept the stale
// config over the conversion.
type rotatingProviderBotRepository struct {
	*preservingBotRepository
	findCalls       int
	rotatedProvider entity.AIProviderType
}

func (r *rotatingProviderBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.preservingBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.findCalls == 0 {
		if stored := r.mockBotRepository.Bots[id]; stored != nil {
			moved := *stored
			moved.Provider = r.rotatedProvider
			r.mockBotRepository.Bots[id] = &moved
		}
	}
	r.findCalls++
	return bot, nil
}

func TestBotHandler_UpdateConfig_ConcurrentProviderConversionReturnsConflictPreservingConversion(t *testing.T) {
	base := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	repo := &rotatingProviderBotRepository{preservingBotRepository: base, rotatedProvider: entity.AIProviderOpenAI}
	handler := newHandlerWithBotRepo(repo)
	bot := seedCustomBotForHandler(base)
	bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
	originalPrompt := bot.Config.SystemPrompt

	prompt := "novo prompt"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	stored := base.Bots["bot-1"]
	require.NotNil(t, stored)
	assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must be preserved")
	assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale config must not apply")
}

func TestBotHandler_UpdateConfig_ConcurrentProviderConversionWithExplicitStyleReturnsConflict(t *testing.T) {
	base := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	repo := &rotatingProviderBotRepository{preservingBotRepository: base, rotatedProvider: entity.AIProviderOpenAI}
	handler := newHandlerWithBotRepo(repo)
	bot := seedCustomBotForHandler(base)
	bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
	style := entity.CustomAPIStyleResponses

	// The handler read the bot while it was still custom; a concurrent
	// PUT /bots/:id converted it to openai before the service read. The
	// forwarded provider snapshot must 409 before the explicit style is
	// validated against the freshly loaded non-custom provider (400).
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	stored := base.Bots["bot-1"]
	require.NotNil(t, stored)
	assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must be preserved")
	assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
}

func TestBotHandler_Update_StaleEndpointSnapshotsConflict(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)
	// Another session moved the stored endpoint after this page's read/probe.
	stored := *repo.Bots["bot-1"]
	stored.Config.CustomBaseURL = "https://outro.exemplo.com/v2"
	stored.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
	repo.Bots["bot-1"] = &stored

	probedURL := "https://api.exemplo.com/v1"
	probedStyle := ""
	newKey := "sk-new-token"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
		CustomBaseURL: &probedURL, CustomAPIStyle: &probedStyle, CustomAPIKey: &newKey,
		OriginalCustomBaseURL: &probedURL, OriginalCustomAPIStyle: &probedStyle,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	stored = *repo.Bots["bot-1"]
	assert.Equal(t, "https://outro.exemplo.com/v2", stored.Config.CustomBaseURL)
	assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
	assert.Equal(t, "sk-stored", stored.Config.CustomAPIKey)
}

func TestBotHandler_Update_CarriesProbedEndpointSettings(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)

	origURL := "https://api.exemplo.com/v1"
	origStyle := ""
	newURL := "https://novo.exemplo.com/v2"
	newStyle := entity.CustomAPIStyleResponses
	newKey := "sk-new-token"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
		CustomBaseURL: &newURL, CustomAPIStyle: &newStyle, CustomAPIKey: &newKey,
		OriginalCustomBaseURL: &origURL, OriginalCustomAPIStyle: &origStyle,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	stored := repo.Bots["bot-1"]
	assert.Equal(t, newURL, stored.Config.CustomBaseURL)
	assert.Equal(t, newStyle, stored.Config.CustomAPIStyle)
	assert.Equal(t, newKey, stored.Config.CustomAPIKey)
}

func TestBotHandler_Update_RedactedMarkerStillPreservesStoredToken(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)
	redacted := entity.RedactedSecret

	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIKey: &redacted})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
}

func TestBotHandler_Update_CustomAPIKeyRevision(t *testing.T) {
	handler, botRepo := setupPreservingBotHandler(t)
	bot := seedCustomBotForHandler(botRepo)
	originalModel := bot.Model

	// The page loaded revision 1; another session replaced the stored token
	// (the SQL update advances the revision to 2). The save echoing 1 must 409
	// without applying.
	stored := botRepo.Bots["bot-1"]
	stored.Config.CustomAPIKeyRevision = 2
	stale := 1
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIKeyRevision: &stale})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusConflict, w.Code)

	// Fresh revision and omission are both accepted.
	fresh := 2
	w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIKeyRevision: &fresh})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusOK, w.Code)

	w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, originalModel, botRepo.Bots["bot-1"].Model, "no stale write must apply")
}
