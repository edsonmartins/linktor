package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotService_CustomAPIStylePersistence(t *testing.T) {
	ctx := context.Background()

	t.Run("create persists responses and legacy empty stays empty", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: entity.CustomAPIStyleResponses,
		})
		require.NoError(t, err)
		assert.Equal(t, entity.CustomAPIStyleResponses, bot.Config.CustomAPIStyle)

		legacy, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Legacy Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1", CustomBaseURL: "https://api.exemplo.com/v2",
		})
		require.NoError(t, err)
		assert.Empty(t, legacy.Config.CustomAPIStyle)
	})

	t.Run("create rejects invalid style for custom", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		_, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: "bogus",
		})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		assert.Empty(t, botRepo.Bots)
	})

	t.Run("update sets and rejects invalid style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		style := entity.CustomAPIStyleResponses
		updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIStyle: &style})
		require.NoError(t, err)
		assert.Equal(t, entity.CustomAPIStyleResponses, updated.Config.CustomAPIStyle)

		bad := "bogus"
		_, err = svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIStyle: &bad})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})

	t.Run("update config sets and rejects invalid style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		require.NoError(t, svc.UpdateConfig(ctx, "bot-1", cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)

		cfg = botRepo.Bots["bot-1"].Config
		// Drop the transient snapshots left in the in-memory mock row by the
		// previous write (a real repository read never returns them).
		cfg.OriginalCustomAPIStyle, cfg.OriginalCustomAPIStyleSet = "", false
		cfg.OriginalProvider, cfg.OriginalProviderSet = "", false
		cfg.OriginalCustomBaseURL, cfg.OriginalCustomBaseURLSet = "", false
		cfg.CustomAPIStyle = "bogus"
		err := svc.UpdateConfig(ctx, "bot-1", cfg, nil)
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})
}
