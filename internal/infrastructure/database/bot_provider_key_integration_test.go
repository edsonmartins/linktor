//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBotWithProviderKeyForIntegration(tenantID, providerKey string) *entity.Bot {
	bot := entity.NewBot(tenantID, "Provider Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4o")
	bot.ID = uuid.New().String()
	bot.Config.ProviderAPIKey = providerKey
	return bot
}

// botConfigSecretAtRest reads the raw stored value of a secret key from the
// JSONB config column; "" when the key is absent.
func botConfigSecretAtRest(t *testing.T, ctx context.Context, db *PostgresDB, botID, key string) string {
	t.Helper()
	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT COALESCE(config->>$2, '') FROM bots WHERE id = $1`, botID, key).Scan(&stored))
	return stored
}

func TestBotRepository_ProviderAPIKeyEncryptedAtRest(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newBotWithProviderKeyForIntegration(tenantID, "sk-provider-plain")
	require.NoError(t, repo.Create(ctx, bot))

	stored := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotContains(t, stored, "sk-provider-plain")
}

func TestBotRepository_ProviderAPIKeyPreservedOnEmptyUpdate(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newBotWithProviderKeyForIntegration(tenantID, "sk-first")
	require.NoError(t, repo.Create(ctx, bot))
	before := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	require.NotEmpty(t, before)

	// Blank edit (empty incoming key) must keep the stored ciphertext.
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	got.Name = "renamed"
	got.Config.ProviderAPIKey = ""
	require.NoError(t, repo.Update(ctx, got))

	after := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	assert.Equal(t, before, after)
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", got2.Name)
	assert.Equal(t, "sk-first", got2.Config.ProviderAPIKey)
}

func TestBotRepository_ProviderAPIKeyPreservedOnRedactedUpdate(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newBotWithProviderKeyForIntegration(tenantID, "sk-redacted")
	require.NoError(t, repo.Create(ctx, bot))
	before := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	require.NotEmpty(t, before)

	// Redacted token also preserves; a non-secret field change persists with it.
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	got.Config.ProviderAPIKey = entity.RedactedSecret
	got.Config.SystemPrompt = "prompt apos token redigido"
	require.NoError(t, repo.Update(ctx, got))

	after := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	assert.Equal(t, before, after)
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "prompt apos token redigido", got2.Config.SystemPrompt)
	assert.Equal(t, "sk-redacted", got2.Config.ProviderAPIKey)
}

func TestBotRepository_ProviderAPIKeyCleared(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newBotWithProviderKeyForIntegration(tenantID, "sk-to-clear")
	require.NoError(t, repo.Create(ctx, bot))

	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	got.Config.ProviderAPIKey = ""
	got.Config.ClearProviderAPIKey = true
	require.NoError(t, repo.Update(ctx, got))

	var hasKey bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'provider_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&hasKey))
	assert.False(t, hasKey)
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, got2.Config.ProviderAPIKey)
}

func TestBotRepository_ProviderAPIKeyReplaced(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newBotWithProviderKeyForIntegration(tenantID, "sk-old")
	require.NoError(t, repo.Create(ctx, bot))
	oldCipher := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	require.NotEmpty(t, oldCipher)

	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	got.Config.ProviderAPIKey = "sk-new"
	require.NoError(t, repo.Update(ctx, got))

	newCipher := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	assert.NotEqual(t, oldCipher, newCipher)
	assert.True(t, crypto.IsEncrypted(newCipher))
	assert.NotContains(t, newCipher, "sk-new")
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-new", got2.Config.ProviderAPIKey)
}

func TestBotRepository_ProviderAPIKeyAndCustomKeyCoexist(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-custom")
	bot.Config.ProviderAPIKey = "sk-provider"
	require.NoError(t, repo.Create(ctx, bot))
	customCipher := botConfigSecretAtRest(t, ctx, db, bot.ID, "custom_api_key")
	providerCipher := botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key")
	require.NotEmpty(t, customCipher)
	require.NotEmpty(t, providerCipher)

	// Blank edit: both keys preserved independently.
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	got.Config.CustomAPIKey = ""
	got.Config.ProviderAPIKey = ""
	require.NoError(t, repo.Update(ctx, got))
	assert.Equal(t, customCipher, botConfigSecretAtRest(t, ctx, db, bot.ID, "custom_api_key"))
	assert.Equal(t, providerCipher, botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key"))

	// The destination guard belongs to custom_api_key only: a stored URL moved
	// underneath the caller must not block a provider-key write riding along
	// with a fresh custom token (custom guard inactive on replace).
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_base_url}', to_jsonb($1::text), true) WHERE id = $2`,
		"https://moved.example/v1", bot.ID)
	require.NoError(t, err)
	got.Config.CustomAPIKey = "sk-custom-new"
	got.Config.ProviderAPIKey = ""
	require.NoError(t, repo.Update(ctx, got))
	assert.Equal(t, providerCipher, botConfigSecretAtRest(t, ctx, db, bot.ID, "provider_api_key"))
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-custom-new", got2.Config.CustomAPIKey)

	// Clearing the provider key leaves the custom key untouched.
	got2.Config.ProviderAPIKey = ""
	got2.Config.ClearProviderAPIKey = true
	require.NoError(t, repo.Update(ctx, got2))
	var hasProviderKey bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'provider_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&hasProviderKey))
	assert.False(t, hasProviderKey)
	got3, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-custom-new", got3.Config.CustomAPIKey)
	assert.Empty(t, got3.Config.ProviderAPIKey)
}
