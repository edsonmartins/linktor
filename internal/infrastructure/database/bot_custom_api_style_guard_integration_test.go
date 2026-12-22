//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type urlChangeBeforeBotUpdate struct {
	repository.BotRepository
	changeURL func(context.Context) error
}

func (r urlChangeBeforeBotUpdate) Update(ctx context.Context, bot *entity.Bot) error {
	if err := r.changeURL(ctx); err != nil {
		return err
	}
	return r.BotRepository.Update(ctx, bot)
}

func TestBotRepository_Update_CustomAPIStyleSnapshotGuard(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewBotRepository(db, nil)
	tenantID := seedTenant(t, ctx, db)
	bot := &entity.Bot{
		ID: uuid.New().String(), TenantID: tenantID, Name: "bot-style-guard",
		Type: entity.BotTypeAI, Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: entity.CustomAPIStyleResponses},
	}
	require.NoError(t, repo.Create(ctx, bot))

	// Stale writer: snapshot carries the legacy style while the row already
	// has "responses"; the UPDATE must match no row (conflict) and must not
	// restore the old style.
	stale := *bot
	stale.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
	stale.Config.OriginalCustomAPIStyle = ""
	stale.Config.OriginalCustomAPIStyleSet = true
	err = repo.Update(ctx, &stale)
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	stored, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)

	// Fresh snapshot matches: the style update succeeds.
	fresh := *stored
	fresh.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
	fresh.Config.OriginalCustomAPIStyle = entity.CustomAPIStyleResponses
	fresh.Config.OriginalCustomAPIStyleSet = true
	require.NoError(t, repo.Update(ctx, &fresh))

	stored, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, entity.CustomAPIStyleChatCompletions, stored.Config.CustomAPIStyle)

	// Provider guard: a concurrent conversion (custom -> openai) leaves the
	// URL and dormant style unchanged, so only the provider snapshot catches a
	// stale PUT /config that would otherwise restore the old provider.
	staleBeforeConversion := *stored
	converted := *stored
	converted.Provider = entity.AIProviderOpenAI
	converted.Config.OriginalProvider = string(entity.AIProviderCustom)
	converted.Config.OriginalProviderSet = true
	require.NoError(t, repo.Update(ctx, &converted))

	stored, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	require.Equal(t, entity.AIProviderOpenAI, stored.Provider)
	require.Equal(t, entity.CustomAPIStyleChatCompletions, stored.Config.CustomAPIStyle)

	staleProvider := staleBeforeConversion
	staleProvider.Config.OriginalProvider = string(entity.AIProviderCustom)
	staleProvider.Config.OriginalProviderSet = true
	staleProvider.Config.OriginalCustomAPIStyle = entity.CustomAPIStyleChatCompletions
	staleProvider.Config.OriginalCustomAPIStyleSet = true
	staleProvider.Config.OriginalCustomBaseURL = "https://api.exemplo.com/v1"
	staleProvider.Config.OriginalCustomBaseURLSet = true
	staleProvider.Model = "modelo-obsoleto"
	err = repo.Update(ctx, &staleProvider)
	require.Error(t, err)
	appErr = apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	stored, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must not be reverted")
	assert.Equal(t, "modelo-1", stored.Model, "stale write must not apply")

	// Only Create supplies an absolute revision. Both writers read revision 1.
	revBot := &entity.Bot{
		ID: uuid.New().String(), TenantID: tenantID, Name: "bot-revision-guard",
		Type: entity.BotTypeAI, Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{
			CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIKey: "sk-token-1",
			CustomAPIStyle: entity.CustomAPIStyleResponses, CustomAPIKeyRevision: 1,
		},
	}
	require.NoError(t, repo.Create(ctx, revBot))
	storedRev, err := repo.FindByID(ctx, revBot.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, storedRev.Config.CustomAPIKeyRevision)

	second := *storedRev
	replaced := *storedRev
	replaced.Config.CustomAPIKey = "sk-token-2"
	replaced.Config.OriginalCustomAPIStyle = storedRev.Config.CustomAPIStyle
	replaced.Config.OriginalCustomAPIStyleSet = true
	replaced.Config.OriginalProvider = string(storedRev.Provider)
	replaced.Config.OriginalProviderSet = true
	require.NoError(t, repo.Update(ctx, &replaced))
	require.Equal(t, 2, replaced.Config.CustomAPIKeyRevision)
	storedRev, err = repo.FindByID(ctx, revBot.ID)
	require.NoError(t, err)
	require.Equal(t, 2, storedRev.Config.CustomAPIKeyRevision)
	require.Equal(t, "sk-token-2", storedRev.Config.CustomAPIKey)

	// The probe observed token 2. The second writer still has snapshot 1.
	staleRev := *storedRev
	second.Config.CustomAPIKey = "sk-token-3"
	require.NoError(t, repo.Update(ctx, &second))
	require.Equal(t, 3, second.Config.CustomAPIKeyRevision)
	staleRev.Model = "modelo-obsoleto"
	staleRev.Config.CustomAPIKey = "" // preserve mode
	staleRev.Config.OriginalCustomAPIKeyRevision = storedRev.Config.CustomAPIKeyRevision
	staleRev.Config.OriginalCustomAPIKeyRevisionSet = true
	staleRev.Config.OriginalCustomAPIStyle = storedRev.Config.CustomAPIStyle
	staleRev.Config.OriginalCustomAPIStyleSet = true
	staleRev.Config.OriginalProvider = string(storedRev.Provider)
	staleRev.Config.OriginalProviderSet = true
	err = repo.Update(ctx, &staleRev)
	require.Error(t, err)
	appErr = apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	storedRev, err = repo.FindByID(ctx, revBot.ID)
	require.NoError(t, err)
	assert.Equal(t, "modelo-1", storedRev.Model, "stale write must not apply")
	require.Equal(t, 3, storedRev.Config.CustomAPIKeyRevision)
	require.Equal(t, "sk-token-3", storedRev.Config.CustomAPIKey)

	// Concurrent replacements must return distinct committed revisions.
	results := make(chan error, 2)
	start := make(chan struct{})
	writers := [2]entity.Bot{*storedRev, *storedRev}
	for i, key := range []string{"sk-token-A", "sk-token-B"} {
		writers[i].Config.CustomAPIKey = key
		go func(b *entity.Bot) {
			<-start
			results <- repo.Update(ctx, b)
		}(&writers[i])
	}
	close(start)
	errA, errB := <-results, <-results
	require.NoError(t, errA)
	require.NoError(t, errB)
	require.ElementsMatch(t, []int{4, 5}, []int{
		writers[0].Config.CustomAPIKeyRevision, writers[1].Config.CustomAPIKeyRevision,
	})
	winner := writers[0]
	if winner.Config.CustomAPIKeyRevision != 5 {
		winner = writers[1]
	}
	// Update without echo, UpdateConfig and AddEscalationRule all pass a
	// stale config through the same SQL, with no revision guard.
	staleRev.Config.OriginalCustomAPIKeyRevisionSet = false
	for _, mode := range []string{"update", "config", "rule"} {
		write := staleRev
		switch mode {
		case "update":
			write.Config.CustomAPIKey = entity.RedactedSecret
		case "config":
			write.Config.SystemPrompt = "config edit"
		case "rule":
			write.AddEscalationRule(entity.EscalationRule{})
		}
		require.NoError(t, repo.Update(ctx, &write))
		require.Equal(t, 5, write.Config.CustomAPIKeyRevision)
		current, err := repo.FindByID(ctx, write.ID)
		require.NoError(t, err)
		require.Equal(t, 5, current.Config.CustomAPIKeyRevision)
		require.Equal(t, winner.Config.CustomAPIKey, current.Config.CustomAPIKey)
	}
	// /config replacement and explicit tokenless, both from stale input.
	config := staleRev
	config.Config.CustomAPIKey = "sk-config-new"
	require.NoError(t, repo.Update(ctx, &config))
	require.Equal(t, 6, config.Config.CustomAPIKeyRevision)
	current, err := repo.FindByID(ctx, config.ID)
	require.NoError(t, err)
	require.Equal(t, "sk-config-new", current.Config.CustomAPIKey)
	require.Equal(t, 6, current.Config.CustomAPIKeyRevision)
	clear := staleRev
	clear.Config.ClearCustomAPIKey = true
	require.NoError(t, repo.Update(ctx, &clear))
	current, err = repo.FindByID(ctx, clear.ID)
	require.NoError(t, err)
	require.Empty(t, current.Config.CustomAPIKey)
	require.Equal(t, 7, current.Config.CustomAPIKeyRevision)
}

func TestBotService_Update_ReplacementRejectsConcurrentURLOnlyChange(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewBotRepository(db, nil)
	tenantID := seedTenant(t, ctx, db)
	oldURL := "https://api.exemplo.com/v1"
	newURL := "https://outro.exemplo.com/v1"
	bot := &entity.Bot{
		ID: uuid.New().String(), TenantID: tenantID, Name: "bot-url-race",
		Type: entity.BotTypeAI, Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{
			CustomBaseURL: oldURL, CustomAPIKey: "sk-old",
			CustomAPIStyle: entity.CustomAPIStyleResponses, CustomAPIKeyRevision: 1,
		},
	}
	require.NoError(t, repo.Create(ctx, bot))

	// The replacement writer's service read sees oldURL; a URL-only change
	// commits after that read and before its UPDATE executes.
	wrapped := urlChangeBeforeBotUpdate{
		BotRepository: repo,
		changeURL: func(ctx context.Context) error {
			current, err := repo.FindByID(ctx, bot.ID)
			if err != nil {
				return err
			}
			current.Config.CustomBaseURL = newURL
			current.Config.CustomAPIKey = entity.RedactedSecret // preserve the stored token
			current.Config.OriginalCustomBaseURL = oldURL
			current.Config.OriginalCustomBaseURLSet = true
			return repo.Update(ctx, current)
		},
	}
	svc := service.NewBotService(wrapped, nil, nil, nil, nil, nil)
	snapshotURL := oldURL
	snapshotStyle := entity.CustomAPIStyleResponses
	newKey := "sk-replacement-new"
	_, err = svc.Update(ctx, bot.ID, &service.UpdateBotInput{
		CustomAPIKey:           &newKey,
		OriginalCustomBaseURL:  &snapshotURL,
		OriginalCustomAPIStyle: &snapshotStyle,
	})
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	stored, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, newURL, stored.Config.CustomBaseURL, "concurrent URL-only change must not be overwritten")
	assert.Equal(t, "sk-old", stored.Config.CustomAPIKey, "replacement must not land after the conflict")
	assert.Equal(t, 1, stored.Config.CustomAPIKeyRevision)
}
