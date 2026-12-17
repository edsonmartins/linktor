package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preservingBotRepository mirrors BotRepository.Update semantics without a DB:
// blank/redacted incoming token keeps the stored value unless ClearCustomAPIKey
// explicitly removes it, and only while the row still sits at the URL the
// handler snapshotted — a row that moved rejects preserve/clear with
// ErrCodeConflict and writes nothing. A brand new token is written together
// with the new destination, guard excluded. FindByID returns a copy so the
// stored row is not mutated before Update.
type preservingBotRepository struct {
	*mockBotRepository
	// rotateStoredURL simulates a concurrent writer committing a new
	// destination after the handler's read and before the UPDATE, so the
	// snapshot URL no longer matches the stored row.
	rotateStoredURL string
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
	if r.rotateStoredURL != "" {
		if existing := r.mockBotRepository.Bots[bot.ID]; existing != nil {
			moved := *existing
			moved.Config.CustomBaseURL = r.rotateStoredURL
			r.mockBotRepository.Bots[bot.ID] = &moved
		}
	}
	stored := r.mockBotRepository.Bots[bot.ID]
	// The snapshot guard only protects the stored token: preserving or removing
	// it is rejected when the row moved, while an informed new token is written
	// together with the new destination.
	touchesStoredToken := bot.Config.ClearCustomAPIKey ||
		bot.Config.CustomAPIKey == "" || bot.Config.CustomAPIKey == entity.RedactedSecret
	if stored != nil && touchesStoredToken {
		// Expected URL: the captured snapshot when present, otherwise the
		// incoming one — the same selection BotRepository.Update makes.
		expectedURL := bot.Config.CustomBaseURL
		if bot.Config.OriginalCustomBaseURLSet || bot.Config.OriginalCustomBaseURL != "" {
			expectedURL = bot.Config.OriginalCustomBaseURL
		}
		if expectedURL != stored.Config.CustomBaseURL {
			return errors.New(errors.ErrCodeConflict, "bot destination changed after the read")
		}
	}
	out := *bot
	if stored != nil && !out.Config.ClearCustomAPIKey &&
		(out.Config.CustomAPIKey == "" || out.Config.CustomAPIKey == entity.RedactedSecret) {
		out.Config.CustomAPIKey = stored.Config.CustomAPIKey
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
	// Fixture env credential for the required-policy providers: tests that do
	// not target the credential policy must not be blocked by it.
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

func seedCustomBotForHandler(repo *preservingBotRepository) *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-stored"
	bot.Config.SystemPrompt = ""
	repo.Bots["bot-1"] = bot
	return bot
}

// absentTokenRequest is the body of an update that omits custom_api_key
// entirely: the key is not present in the JSON, unlike an explicit null.
type absentTokenRequest struct {
	SystemPrompt string `json:"system_prompt"`
}

func TestBotHandler_UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted(t *testing.T) {
	profile := "new profile"
	empty := ""
	redacted := entity.RedactedSecret
	cases := []struct {
		name       string
		body       any
		wantPrompt string
	}{
		{name: "absent", body: absentTokenRequest{SystemPrompt: profile}, wantPrompt: "new profile"},
		{name: "empty", body: UpdateBotConfigRequest{CustomAPIKey: &empty}},
		{name: "redacted", body: UpdateBotConfigRequest{CustomAPIKey: &redacted}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, repo := setupPreservingBotHandler(t)
			seedCustomBotForHandler(repo)

			w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", tc.body)
			c.Set("tenant_id", "tenant-1")
			c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
			handler.UpdateConfig(c)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tc.wantPrompt, repo.Bots["bot-1"].Config.SystemPrompt)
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

	t.Run("tokenless with new destination saves URL without token", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			Tokenless:     true,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "https://outro.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})

	t.Run("tokenless with new token rejected", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		newKey := "sk-dest-new"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			CustomAPIKey:  &newKey,
			Tokenless:     true,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "https://api.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-dest-new")
	})

	t.Run("row moved after the read returns 409 and writes nothing", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)
		repo.rotateStoredURL = "https://concorrente.exemplo.com/v1"

		profile := "new profile"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &profile})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusConflict, w.Code)
		assert.Equal(t, "https://concorrente.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.Empty(t, repo.Bots["bot-1"].Config.SystemPrompt)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})
}

func TestBotHandler_UpdateConfig_ReplacesUnavailableCredential(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	bot := seedCustomBotForHandler(repo)
	// Simulate a persisted ciphertext that failed to decrypt: token empty but
	// flagged unavailable, while the stored ciphertext must be replaceable.
	bot.Config.CustomAPIKey = ""
	bot.Config.CustomAPIKeyUnavailable = true

	newKey := "sk-fixed"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIKey: &newKey})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "sk-fixed", repo.Bots["bot-1"].Config.CustomAPIKey)
	assert.False(t, repo.Bots["bot-1"].Config.CustomAPIKeyUnavailable)
	assert.NotContains(t, w.Body.String(), "sk-fixed")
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
	baseURL := "https://api.exemplo.com/v1/"
	key := "sk-converted"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
		Provider:      &provider,
		Model:         &model,
		CustomBaseURL: &baseURL,
		CustomAPIKey:  &key,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code)
	stored := repo.Bots["bot-1"]
	assert.Equal(t, entity.AIProviderCustom, stored.Provider)
	assert.Equal(t, "modelo-1", stored.Model)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
	assert.Equal(t, "sk-converted", stored.Config.CustomAPIKey)
	assert.NotContains(t, w.Body.String(), "sk-converted")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)
}

func TestBotHandler_Update_LegacyAliasKeyTreatedAsUnknownField(t *testing.T) {
	const prompt = "novo prompt"
	cases := []struct {
		name         string
		value        any
		absentMarker string
	}{
		{name: "string", value: "meu endpoint", absentMarker: "meu endpoint"},
		{name: "object", value: map[string]int{"x": 1}, absentMarker: `"x"`},
	}
	keys := []string{"custom_model_alias", "campo_desconhecido"}
	for _, tc := range cases {
		for _, key := range keys {
			t.Run(tc.name+"/"+key, func(t *testing.T) {
				handler, repo := setupPreservingBotHandler(t)
				seedCustomBotForHandler(repo)
				body := map[string]any{"system_prompt": prompt, key: tc.value}
				w, c := newTestContext(http.MethodPut, "/bots/bot-1", body)
				c.Set("tenant_id", "tenant-1")
				c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
				handler.Update(c)

				require.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, prompt, repo.Bots["bot-1"].Config.SystemPrompt)
				for _, absentKey := range keys {
					assert.NotContains(t, w.Body.String(), absentKey)
				}
				assert.NotContains(t, w.Body.String(), tc.absentMarker)
			})
		}
	}
}
