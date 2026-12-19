package handlers

import (
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveCustomDiscoveryWithBot(t *testing.T) {
	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL:  "https://api.exemplo.com/v1",
			CustomAPIKey:   "sk-stored-token",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{})
	c.Set("tenant_id", "tenant-1")
	_ = w

	// Explicit key takes precedence over the bot lookup: no bot is loaded.
	normalizedURL, token, bot, err := resolveCustomDiscoveryWithBot(c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", "sk-test-key", "bot-1", false)
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/v1", normalizedURL)
	assert.Equal(t, "sk-test-key", token)
	assert.Nil(t, bot, "an explicit api_key must take precedence over the bot lookup")

	// Without an explicit key the bot is loaded once and supplies both the
	// stored token and the stored style.
	_, token, bot, err = resolveCustomDiscoveryWithBot(c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", "", "bot-1", false)
	require.NoError(t, err)
	assert.Equal(t, "sk-stored-token", token)
	require.NotNil(t, bot)
	assert.Equal(t, "bot-1", bot.ID)
	assert.Equal(t, entity.CustomAPIStyleResponses, bot.Config.CustomAPIStyle)

	// No bot referenced: nil bot, empty token.
	_, token, bot, err = resolveCustomDiscoveryWithBot(c, handler.botService, "tenant-1", "https://api.exemplo.com/v1", "", "", false)
	require.NoError(t, err)
	assert.Empty(t, token)
	assert.Nil(t, bot)
}

func TestResolveCustomValidation(t *testing.T) {
	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom, Model: "modelo-salvo",
		Config: entity.BotConfig{
			CustomBaseURL:  "https://api.exemplo.com/v1",
			CustomAPIKey:   "sk-stored-token",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	_, c := newTestContext(http.MethodPost, "/ai/providers/custom/validate", ValidateProviderModelsRequest{})
	c.Set("tenant_id", "tenant-1")

	t.Run("explicit key wins and bot is still returned for model/style", func(t *testing.T) {
		normalizedURL, token, bot, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", "sk-test-key", "bot-1", false)
		require.NoError(t, err)
		assert.Equal(t, "https://api.exemplo.com/v1", normalizedURL)
		assert.Equal(t, "sk-test-key", token)
		require.NotNil(t, bot)
		assert.Equal(t, "modelo-salvo", bot.Model)
		assert.Equal(t, entity.CustomAPIStyleResponses, bot.Config.CustomAPIStyle)
	})

	t.Run("tokenless returns no token and the authorized bot", func(t *testing.T) {
		_, token, bot, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://outro.exemplo.com/v2", "", "bot-1", true)
		require.NoError(t, err)
		assert.Empty(t, token)
		require.NotNil(t, bot)
	})

	t.Run("stored token requires same destination", func(t *testing.T) {
		_, _, _, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://outro.exemplo.com/v2", "", "bot-1", false)
		require.Error(t, err)
	})

	t.Run("redaction marker is rejected as a probe credential", func(t *testing.T) {
		for _, key := range []string{entity.RedactedSecret, entity.RedactedSecret + " "} {
			_, _, _, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", key, "bot-1", false)
			require.Error(t, err)
			assert.True(t, apperrors.IsValidation(err))
		}
	})
}
