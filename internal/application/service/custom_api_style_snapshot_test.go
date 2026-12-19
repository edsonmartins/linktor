package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// styleGuardedBotRepository mirrors BotRepository.Update's style and provider
// snapshot guards without a DB: when the caller supplied a snapshot, the
// UPDATE only matches if the stored custom_api_style/provider still equals it.
// rotateStoredStyle/rotateStoredProvider simulate a concurrent writer
// committing a change after the caller's read.
type styleGuardedBotRepository struct {
	*MockBotRepository
	rotateStoredStyle    string
	rotateStoredProvider entity.AIProviderType
}

func (r *styleGuardedBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	stored := r.MockBotRepository.Bots[bot.ID]
	if stored != nil && (r.rotateStoredStyle != "" || r.rotateStoredProvider != "") {
		moved := *stored
		if r.rotateStoredStyle != "" {
			moved.Config.CustomAPIStyle = r.rotateStoredStyle
		}
		if r.rotateStoredProvider != "" {
			moved.Provider = r.rotateStoredProvider
		}
		r.MockBotRepository.Bots[bot.ID] = &moved
		stored = &moved
	}
	styleGuard := bot.Config.OriginalCustomAPIStyleSet || bot.Config.OriginalCustomAPIStyle != ""
	if stored != nil && styleGuard && stored.Config.CustomAPIStyle != bot.Config.OriginalCustomAPIStyle {
		return apperrors.New(apperrors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	providerGuard := bot.Config.OriginalProviderSet || bot.Config.OriginalProvider != ""
	if stored != nil && providerGuard && string(stored.Provider) != bot.Config.OriginalProvider {
		return apperrors.New(apperrors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	return r.MockBotRepository.Update(ctx, bot)
}

func newStyleGuardedService(bot *entity.Bot, rotate string) (*BotServiceImpl, *styleGuardedBotRepository) {
	return newStyleGuardedServiceWithProvider(bot, rotate, "")
}

func newStyleGuardedServiceWithProvider(bot *entity.Bot, rotateStyle string, rotateProvider entity.AIProviderType) (*BotServiceImpl, *styleGuardedBotRepository) {
	repo := &styleGuardedBotRepository{
		MockBotRepository:    NewMockBotRepository(),
		rotateStoredStyle:    rotateStyle,
		rotateStoredProvider: rotateProvider,
	}
	repo.Bots[bot.ID] = bot
	contextRepo := newMockConversationContextRepository()
	return NewBotService(repo, testutil.NewMockChannelRepository(), contextRepo, NewConversationContextService(contextRepo, nil), envCredFactory(), nil), repo
}

func seedCustomStyleBot(style string) *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIStyle = style
	return bot
}

func TestBotService_AddEscalationRulePreservesStyle(t *testing.T) {
	ctx := context.Background()

	t.Run("normal path keeps style and saves rule", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{Condition: entity.EscalationConditionKeyword, Value: "humano", Priority: "high"})
		require.NoError(t, err)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
		require.Len(t, stored.Config.EscalationRules, 1)
		require.NotNil(t, repo.LastUpdate)
		assert.True(t, repo.LastUpdate.Config.OriginalCustomAPIStyleSet)
		assert.Equal(t, entity.CustomAPIStyleResponses, repo.LastUpdate.Config.OriginalCustomAPIStyle)
		assert.True(t, repo.LastUpdate.Config.OriginalProviderSet)
		assert.Equal(t, string(entity.AIProviderCustom), repo.LastUpdate.Config.OriginalProvider)
	})

	t.Run("concurrent style change returns conflict and does not restore old style", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleChatCompletions)
		svc, repo := newStyleGuardedService(bot, entity.CustomAPIStyleResponses)
		err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{Condition: entity.EscalationConditionKeyword, Value: "humano"})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle, "new style must not be overwritten")
		assert.Empty(t, stored.Config.EscalationRules, "rule must not be written on conflict")
	})
}

func TestBotService_CustomAPIStyleSnapshot(t *testing.T) {
	ctx := context.Background()

	t.Run("update config rejects stale style snapshot", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		cfg := repo.Bots[bot.ID].Config
		cfg.OriginalCustomAPIStyle = entity.CustomAPIStyleChatCompletions
		cfg.OriginalCustomAPIStyleSet = true
		err := svc.UpdateConfig(ctx, bot.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots[bot.ID].Config.CustomAPIStyle)
	})

	t.Run("update sets snapshot and rejects concurrent style change", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleChatCompletions)
		svc, repo := newStyleGuardedService(bot, entity.CustomAPIStyleResponses)
		originalPrompt := repo.Bots[bot.ID].Config.SystemPrompt
		prompt := "novo"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{SystemPrompt: &prompt})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
		assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale update must not overwrite the prompt")
	})

	t.Run("update config sets snapshot from loaded style", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleChatCompletions)
		svc, repo := newStyleGuardedService(bot, "")
		cfg := repo.Bots[bot.ID].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true
		require.NoError(t, svc.UpdateConfig(ctx, bot.ID, cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots[bot.ID].Config.CustomAPIStyle)
		require.NotNil(t, repo.LastUpdate)
		assert.True(t, repo.LastUpdate.Config.OriginalCustomAPIStyleSet)
		assert.Equal(t, entity.CustomAPIStyleChatCompletions, repo.LastUpdate.Config.OriginalCustomAPIStyle)
		assert.True(t, repo.LastUpdate.Config.OriginalProviderSet)
		assert.Equal(t, string(entity.AIProviderCustom), repo.LastUpdate.Config.OriginalProvider)
	})

	t.Run("update sets provider snapshot from loaded bot", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		prompt := "novo"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{SystemPrompt: &prompt})
		require.NoError(t, err)
		require.NotNil(t, repo.LastUpdate)
		assert.True(t, repo.LastUpdate.Config.OriginalProviderSet)
		assert.Equal(t, string(entity.AIProviderCustom), repo.LastUpdate.Config.OriginalProvider)
	})

	t.Run("update config rejects concurrent provider conversion", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		originalPrompt := bot.Config.SystemPrompt
		svc, repo := newStyleGuardedServiceWithProvider(bot, "", entity.AIProviderOpenAI)
		cfg := repo.Bots[bot.ID].Config
		cfg.SystemPrompt = "novo prompt"
		err := svc.UpdateConfig(ctx, bot.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must not be reverted")
		assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale config must not apply")
	})

	t.Run("update config rejects stale provider snapshot forwarded by the handler", func(t *testing.T) {
		// Plain mock repo (no snapshot guard) so the 409 can only come from the
		// service checking the handler-forwarded provider snapshot before
		// writing; envCredFactory supplies the OpenAI env credential so a
		// missing guard lets the stale write advance instead of panicking.
		botRepo := NewMockBotRepository()
		converted := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		originalPrompt := converted.Config.SystemPrompt
		// Simulate a concurrent conversion committed after the handler's read
		// and before the service's read: the repo now returns openai while the
		// handler-built config still carries the custom provider snapshot.
		cfg := converted.Config
		cfg.OriginalProvider = string(entity.AIProviderCustom)
		cfg.OriginalProviderSet = true
		cfg.SystemPrompt = "novo prompt"
		converted.Provider = entity.AIProviderOpenAI
		botRepo.Bots[converted.ID] = converted

		svc := newTestBotService(botRepo, nil, envCredFactory())
		err := svc.UpdateConfig(ctx, converted.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := botRepo.Bots[converted.ID]
		assert.Equal(t, entity.AIProviderOpenAI, stored.Provider)
		assert.Equal(t, originalPrompt, stored.Config.SystemPrompt)
	})

	t.Run("update config rejects stale provider snapshot before explicit style validation", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		// Concurrent conversion already committed before the service read.
		bot.Provider = entity.AIProviderOpenAI
		botRepo.Bots[bot.ID] = bot
		cfg := bot.Config
		cfg.OriginalProvider = string(entity.AIProviderCustom)
		cfg.OriginalProviderSet = true
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true

		svc := newTestBotService(botRepo, nil, envCredFactory())
		err := svc.UpdateConfig(ctx, bot.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code, "stale provider snapshot must 409 before the 400 style check")
		assert.Equal(t, entity.AIProviderOpenAI, botRepo.Bots[bot.ID].Provider)
	})

	t.Run("update rejects stale client endpoint snapshots", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		// Another session moved URL and style after the page read/probed.
		stored := *repo.Bots[bot.ID]
		stored.Config.CustomBaseURL = "https://outro.exemplo.com/v2"
		stored.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
		repo.Bots[bot.ID] = &stored

		probedURL := "https://api.exemplo.com/v1"
		probedStyle := entity.CustomAPIStyleResponses
		newKey := "sk-new-token"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{
			CustomBaseURL: &probedURL, CustomAPIStyle: &probedStyle, CustomAPIKey: &newKey,
			OriginalCustomBaseURL: &probedURL, OriginalCustomAPIStyle: &probedStyle,
		})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

		final := repo.Bots[bot.ID]
		assert.Equal(t, "https://outro.exemplo.com/v2", final.Config.CustomBaseURL)
		assert.Equal(t, entity.CustomAPIStyleChatCompletions, final.Config.CustomAPIStyle)
		assert.NotEqual(t, newKey, final.Config.CustomAPIKey)
	})

	t.Run("update rejects stale client style snapshot alone", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		stored := *repo.Bots[bot.ID]
		stored.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
		repo.Bots[bot.ID] = &stored

		url := "https://api.exemplo.com/v1"
		probedStyle := entity.CustomAPIStyleResponses
		newKey := "sk-new-token"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{
			CustomBaseURL: &url, CustomAPIStyle: &probedStyle, CustomAPIKey: &newKey,
			OriginalCustomBaseURL: &url, OriginalCustomAPIStyle: &probedStyle,
		})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		assert.Equal(t, entity.CustomAPIStyleChatCompletions, repo.Bots[bot.ID].Config.CustomAPIStyle)
	})

	t.Run("update accepts matching client snapshots and writes carried settings", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")

		origURL := "https://api.exemplo.com/v1"
		origStyle := entity.CustomAPIStyleResponses
		newURL := "https://novo.exemplo.com/v2"
		newStyle := entity.CustomAPIStyleChatCompletions
		newKey := "sk-new-token"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{
			CustomBaseURL: &newURL, CustomAPIStyle: &newStyle, CustomAPIKey: &newKey,
			OriginalCustomBaseURL: &origURL, OriginalCustomAPIStyle: &origStyle,
		})
		require.NoError(t, err)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, newURL, stored.Config.CustomBaseURL)
		assert.Equal(t, newStyle, stored.Config.CustomAPIStyle)
		assert.Equal(t, newKey, stored.Config.CustomAPIKey)
	})
}

func TestBotService_Update_CustomAPIKeyRevisionGuard(t *testing.T) {
	ctx := context.Background()

	t.Run("stale credential revision conflicts without applying", func(t *testing.T) {
		// The page loaded revision 1 and probed the stored token; another
		// session then replaced the token (revision 2). The save echoes 1 and
		// must 409 without touching the newer credential or the model.
		botRepo := NewMockBotRepository()
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-rev"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyRevision = 1
		botRepo.Bots["bot-rev"] = bot

		// Concurrent session: new token bumps the stored revision.
		stored := botRepo.Bots["bot-rev"]
		stored.Config.CustomAPIKeyRevision = 2
		stored.Config.CustomAPIKey = "nk-outra-sessao"

		svc := newTestBotService(botRepo, nil, envCredFactory())
		stale := 1
		prompt := "prompt obsoleto"
		_, err := svc.Update(ctx, "bot-rev", &UpdateBotInput{CustomAPIKeyRevision: &stale, SystemPrompt: &prompt})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

		final := botRepo.Bots["bot-rev"]
		assert.Equal(t, "nk-outra-sessao", final.Config.CustomAPIKey, "new credential must be preserved")
		assert.Equal(t, 2, final.Config.CustomAPIKeyRevision)
		assert.NotEqual(t, "prompt obsoleto", final.Config.SystemPrompt, "stale write must not apply")
	})

	t.Run("fresh revision is accepted and absent field skips the guard", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		bot := entity.NewBot("tenant-1", "Custom Bot 2", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-rev-2"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyRevision = 2
		botRepo.Bots["bot-rev-2"] = bot

		svc := newTestBotService(botRepo, nil, envCredFactory())
		fresh := 2
		prompt := "novo prompt"
		_, err := svc.Update(ctx, "bot-rev-2", &UpdateBotInput{CustomAPIKeyRevision: &fresh, SystemPrompt: &prompt})
		require.NoError(t, err)
		assert.Equal(t, "novo prompt", botRepo.Bots["bot-rev-2"].Config.SystemPrompt)
		require.True(t, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevisionSet)
		require.Equal(t, fresh, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevision)

		prompt2 := "sem revisao"
		_, err = svc.Update(ctx, "bot-rev-2", &UpdateBotInput{SystemPrompt: &prompt2})
		require.NoError(t, err)
		assert.Equal(t, "sem revisao", botRepo.Bots["bot-rev-2"].Config.SystemPrompt)
		require.False(t, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevisionSet)
		require.Zero(t, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevision)
	})

	for _, tc := range []struct {
		path, key string
		clear     bool
	}{
		{"update", "sk-token-new", false}, {"update", "", true},
		{"config", "sk-token-new", false}, {"config", "", true},
		{"config", "", false}, {"rule", "", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
			bot.Config.CustomAPIKey = "sk-token-old"
			bot.Config.CustomAPIKeyRevision = 2
			svc, repo := newStyleGuardedService(bot, "")
			var err error
			switch tc.path {
			case "update":
				_, err = svc.Update(ctx, bot.ID, &UpdateBotInput{CustomAPIKey: &tc.key, Tokenless: tc.clear})
			case "config":
				cfg := bot.Config
				cfg.CustomAPIKey, cfg.ClearCustomAPIKey = tc.key, tc.clear
				err = svc.UpdateConfig(ctx, bot.ID, cfg, nil)
			case "rule":
				err = svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{})
			}
			require.NoError(t, err)
			require.NotNil(t, repo.LastUpdate)
			got := repo.LastUpdate.Config
			require.False(t, got.OriginalCustomAPIKeyRevisionSet)
			require.Equal(t, 2, got.CustomAPIKeyRevision, "only SQL advances the counter")
			require.Equal(t, tc.clear, got.ClearCustomAPIKey)
			if tc.key == "" && !tc.clear {
				require.Contains(t, []string{"", entity.RedactedSecret}, got.CustomAPIKey)
			} else {
				require.Equal(t, tc.key, got.CustomAPIKey)
			}
		})
	}
}
