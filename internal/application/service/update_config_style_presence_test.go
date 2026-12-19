package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotService_UpdateConfig_CustomAPIStylePresence(t *testing.T) {
	ctx := context.Background()

	t.Run("non-custom omission is accepted and keeps dormant style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config // copied from the bot: field omitted
		require.NoError(t, svc.UpdateConfig(ctx, "bot-1", cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})

	t.Run("non-custom explicit same dormant value is rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true
		err := svc.UpdateConfig(ctx, "bot-1", cfg, nil)
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_style is only supported by the custom provider", appErr.Message)
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})

	t.Run("non-custom explicit empty is rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyleSet = true
		err := svc.UpdateConfig(ctx, "bot-1", cfg, nil)
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
	})

	t.Run("custom explicit value is saved", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true
		require.NoError(t, svc.UpdateConfig(ctx, "bot-1", cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})
}
