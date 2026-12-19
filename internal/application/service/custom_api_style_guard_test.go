package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotService_CustomAPIStyleGuards(t *testing.T) {
	ctx := context.Background()

	t.Run("create rejects non-empty style for non-custom provider", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		_, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "OpenAI Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderOpenAI, Model: "gpt-4",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_style is only supported by the custom provider", appErr.Message)
		assert.Empty(t, botRepo.Bots)
	})

	t.Run("update rejects style when switching away from custom", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		openai := entity.AIProviderOpenAI
		style := entity.CustomAPIStyleResponses
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &openai, CustomAPIStyle: &style})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_style is only supported by the custom provider", appErr.Message)
		assert.Equal(t, entity.AIProviderCustom, botRepo.Bots["bot-1"].Provider)
	})

	t.Run("update rejects explicit empty style for non-custom provider", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot
		empty := ""
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIStyle: &empty})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
	})

	t.Run("update away from custom without style keeps dormant style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
		botRepo.Bots["bot-1"] = bot

		openai := entity.AIProviderOpenAI
		updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &openai})
		require.NoError(t, err)
		assert.Equal(t, entity.AIProviderOpenAI, updated.Provider)
		assert.Equal(t, entity.CustomAPIStyleResponses, updated.Config.CustomAPIStyle)
	})

	t.Run("update rejects credential revision on non-custom bot", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-2"
		botRepo.Bots["bot-2"] = bot

		rev := 3
		_, err := svc.Update(ctx, "bot-2", &UpdateBotInput{CustomAPIKeyRevision: &rev})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_key_revision is only supported by the custom provider", appErr.Message)
	})

	t.Run("update rejects credential revision with new token or tokenless", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-3"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyRevision = 2
		botRepo.Bots["bot-3"] = bot

		rev, newKey := 2, "nk-new-token-9"
		_, err := svc.Update(ctx, "bot-3", &UpdateBotInput{CustomAPIKey: &newKey, CustomAPIKeyRevision: &rev})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_key_revision is only valid when preserving the stored credential", appErr.Message)

		_, err = svc.Update(ctx, "bot-3", &UpdateBotInput{Tokenless: true, CustomAPIKeyRevision: &rev})
		require.Error(t, err)
		appErr = apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_key_revision is only valid when preserving the stored credential", appErr.Message)
	})
}