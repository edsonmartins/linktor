//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each test uses a distinct provider because the credential rows live in the
// shared test database and survive across tests in a single run.

func TestAIProviderCredentialRepository_SetGetRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewAIProviderCredentialRepository(db, newBotSecretsIntegrationEncryptor(t))
	const provider = entity.AIProviderOpenAI

	require.NoError(t, repo.SetGlobalCredential(ctx, provider, "sk-global-secret", "admin@linktor"))

	got, err := repo.GetGlobalCredential(ctx, provider)
	require.NoError(t, err)
	assert.Equal(t, provider, got.Provider)
	assert.Equal(t, "sk-global-secret", got.Token)
	assert.True(t, got.HasStored)
	assert.False(t, got.Unavailable)
	assert.Equal(t, "admin@linktor", got.UpdatedBy)

	// Raw column must hold ciphertext, never plaintext.
	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT token FROM ai_provider_credentials WHERE provider = $1`, string(provider)).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotContains(t, stored, "sk-global-secret")
}

func TestAIProviderCredentialRepository_SetEncryptsPrefixedValue(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewAIProviderCredentialRepository(db, newBotSecretsIntegrationEncryptor(t))
	const provider = entity.AIProviderAnthropic

	// A token that already carries the enc prefix must be re-encrypted, not
	// mistaken for stored ciphertext.
	require.NoError(t, repo.SetGlobalCredential(ctx, provider, "enc:v1:fake", "admin"))

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT token FROM ai_provider_credentials WHERE provider = $1`, string(provider)).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotEqual(t, "enc:v1:fake", stored)

	got, err := repo.GetGlobalCredential(ctx, provider)
	require.NoError(t, err)
	assert.Equal(t, "enc:v1:fake", got.Token)
}

func TestAIProviderCredentialRepository_GetMissing(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewAIProviderCredentialRepository(db, newBotSecretsIntegrationEncryptor(t))

	got, err := repo.GetGlobalCredential(ctx, entity.AIProviderOllama)
	require.NoError(t, err)
	assert.Equal(t, service.GlobalCredential{}, got)
}

func TestAIProviderCredentialRepository_GetUndecryptable(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewAIProviderCredentialRepository(db, newBotSecretsIntegrationEncryptor(t))
	const provider = entity.AIProviderCustom

	require.NoError(t, repo.SetGlobalCredential(ctx, provider, "sk-corrupt-me", "admin"))
	_, err = db.Pool.Exec(ctx,
		`UPDATE ai_provider_credentials SET token = 'enc:v1:lixo' WHERE provider = $1`, string(provider))
	require.NoError(t, err)

	got, err := repo.GetGlobalCredential(ctx, provider)
	require.NoError(t, err)
	assert.True(t, got.Unavailable)
	assert.True(t, got.HasStored)
	assert.Empty(t, got.Token)
}

func TestAIProviderCredentialRepository_UpsertReplaces(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewAIProviderCredentialRepository(db, newBotSecretsIntegrationEncryptor(t))
	const provider = entity.AIProviderOpenRouter

	require.NoError(t, repo.SetGlobalCredential(ctx, provider, "sk-first", "first-admin"))
	require.NoError(t, repo.SetGlobalCredential(ctx, provider, "sk-second", "second-admin"))

	got, err := repo.GetGlobalCredential(ctx, provider)
	require.NoError(t, err)
	assert.Equal(t, "sk-second", got.Token)
	assert.Equal(t, "second-admin", got.UpdatedBy)

	var count int
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM ai_provider_credentials WHERE provider = $1`, string(provider)).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestAIProviderCredentialRepository_DeleteIdempotent(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewAIProviderCredentialRepository(db, newBotSecretsIntegrationEncryptor(t))
	const provider = entity.AIProviderOpenCodeGo

	// Delete without a row is not an error.
	require.NoError(t, repo.DeleteGlobalCredential(ctx, provider))

	require.NoError(t, repo.SetGlobalCredential(ctx, provider, "sk-gone", "admin"))
	require.NoError(t, repo.DeleteGlobalCredential(ctx, provider))

	got, err := repo.GetGlobalCredential(ctx, provider)
	require.NoError(t, err)
	assert.Equal(t, service.GlobalCredential{}, got)
}
