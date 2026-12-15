//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/crypto"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBotSecretsIntegrationEncryptor(t *testing.T) *crypto.Encryptor {
	t.Helper()
	enc, err := crypto.NewEncryptor("integration-test-encryption-key-01")
	require.NoError(t, err)
	return enc
}

func newCustomBotForIntegration(tenantID, token string) *entity.Bot {
	bot := entity.NewBot(tenantID, "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = uuid.New().String()
	bot.Config.CustomModelAlias = "meu endpoint"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = token
	return bot
}

func TestBotRepository_CustomAPIKeyEncryptedAtRestAndReadBack(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-plain-secret")
	require.NoError(t, repo.Create(ctx, bot))

	// Raw JSONB column must hold ciphertext, never plaintext.
	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotContains(t, stored, "sk-plain-secret")

	// Read-back decrypts both on FindByID and FindByTenant.
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-plain-secret", got.Config.CustomAPIKey)

	listed, total, err := repo.FindByTenant(ctx, tenantID, repository.NewListParams())
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, listed, 1)
	assert.Equal(t, "sk-plain-secret", listed[0].Config.CustomAPIKey)
}

func TestBotRepository_CustomAPIKeyWithEncPrefixPlaintextRoundTrips(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	plaintext := "enc:v1:caller-supplied-plaintext"
	bot := newCustomBotForIntegration(tenantID, plaintext)
	require.NoError(t, repo.Create(ctx, bot))

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotEqual(t, plaintext, stored)

	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got.Config.CustomAPIKey)
}

func TestBotRepository_UpdatePreservesRotatedTokenAtomically(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-old")
	require.NoError(t, repo.Create(ctx, bot))

	// Stale editor loads the bot before a concurrent rotation.
	stale, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	require.Equal(t, "sk-old", stale.Config.CustomAPIKey)

	rotatedCipher, err := enc.EncryptPlaintext("sk-rotated")
	require.NoError(t, err)
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_api_key}', to_jsonb($2::text), true) WHERE id = $1`,
		bot.ID, rotatedCipher)
	require.NoError(t, err)

	// Blank edit (PUT /config): incoming key empty must preserve the ciphertext
	// present in the row at write time, not the stale value read earlier.
	stale.Name = "renamed"
	stale.Config.CustomAPIKey = ""
	require.NoError(t, repo.Update(ctx, stale))

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.Equal(t, rotatedCipher, stored)
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.Equal(t, "sk-rotated", got.Config.CustomAPIKey)

	// Redacted edit also preserves.
	got.Config.CustomAPIKey = entity.RedactedSecret
	got.Config.CustomModelAlias = "outro"
	require.NoError(t, repo.Update(ctx, got))
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "outro", got2.Config.CustomModelAlias)
	assert.Equal(t, "sk-rotated", got2.Config.CustomAPIKey)

	// Explicit tokenless removes the key.
	got2.Config.CustomAPIKey = ""
	got2.Config.ClearCustomAPIKey = true
	require.NoError(t, repo.Update(ctx, got2))
	var hasKey bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&hasKey))
	assert.False(t, hasKey)
	got3, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, got3.Config.CustomAPIKey)
}

func TestBotRepository_FindByTenantSurvivesUndecryptableToken(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	valid := newCustomBotForIntegration(tenantID, "sk-ok")
	require.NoError(t, repo.Create(ctx, valid))
	broken := newCustomBotForIntegration(tenantID, "sk-will-break")
	require.NoError(t, repo.Create(ctx, broken))
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_api_key}', to_jsonb('enc:v1:not-valid'::text), true) WHERE id = $1`,
		broken.ID)
	require.NoError(t, err)

	bots, total, err := repo.FindByTenant(ctx, tenantID, repository.NewListParams())
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	tokens := map[string]string{}
	for _, b := range bots {
		tokens[b.ID] = b.Config.CustomAPIKey
	}
	assert.Equal(t, "sk-ok", tokens[valid.ID])
	assert.Empty(t, tokens[broken.ID])
}

func TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-config-stored")
	require.NoError(t, repo.Create(ctx, bot))
	svc := service.NewBotService(repo, nil, nil, nil, nil, nil)

	// Empty token in PUT /config preserves the stored token.
	loaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	cfg := loaded.Config
	cfg.SystemPrompt = "updated prompt"
	cfg.CustomAPIKey = ""
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))

	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)
	assert.Equal(t, "updated prompt", loaded.Config.SystemPrompt)

	// Redacted token also preserves.
	cfg = loaded.Config
	cfg.CustomAPIKey = entity.RedactedSecret
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)

	// Tokenless clears the persisted key.
	cfg = loaded.Config
	cfg.CustomAPIKey = ""
	cfg.ClearCustomAPIKey = true
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, loaded.Config.CustomAPIKey)
}

type rotateBeforeBotUpdate struct {
	repository.BotRepository
	rotate func(context.Context) error
}

func (r rotateBeforeBotUpdate) Update(ctx context.Context, bot *entity.Bot) error {
	if err := r.rotate(ctx); err != nil {
		return err
	}
	return r.BotRepository.Update(ctx, bot)
}

func TestBotService_AddEscalationRule_DoesNotWriteStaleCredential(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))
	repo := NewBotRepository(db, newBotSecretsIntegrationEncryptor(t))
	tenantID := seedTenant(t, ctx, db)

	for _, moved := range []bool{false, true} {
		name := "key_rotation"
		if moved {
			name = "url_and_key_rotation"
		}
		t.Run(name, func(t *testing.T) {
			bot := newCustomBotForIntegration(tenantID, "sk-before")
			require.NoError(t, repo.Create(ctx, bot))
			nextURL := bot.Config.CustomBaseURL
			if moved {
				nextURL = "https://replacement.example/v1"
			}
			// Inject the committed rotation after the service reads its snapshot but before it writes.
			wrapped := rotateBeforeBotUpdate{BotRepository: repo, rotate: func(ctx context.Context) error {
				current := *bot
				current.Config.CustomBaseURL = nextURL
				current.Config.CustomAPIKey = "sk-after"
				return repo.Update(ctx, &current)
			}}
			svc := service.NewBotService(wrapped, nil, nil, nil, nil, nil)
			err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{
				Condition: entity.EscalationConditionKeyword, Value: "agent",
			})
			persisted, readErr := repo.FindByID(ctx, bot.ID)
			require.NoError(t, readErr)
			require.Equal(t, nextURL, persisted.Config.CustomBaseURL)
			require.Equal(t, "sk-after", persisted.Config.CustomAPIKey)
			if moved {
				var conflict *apperrors.AppError
				require.ErrorAs(t, err, &conflict)
				require.Equal(t, apperrors.ErrCodeConflict, conflict.Code)
				require.Empty(t, persisted.Config.EscalationRules)
			} else {
				require.NoError(t, err)
				require.Len(t, persisted.Config.EscalationRules, 1)
			}
		})
	}
}