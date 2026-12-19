package database

import (
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBotSecretsEncryptor(t *testing.T) *crypto.Encryptor {
	t.Helper()
	enc, err := crypto.NewEncryptor("unit-test-encryption-key-0123456789")
	require.NoError(t, err)
	return enc
}

func TestBotSecrets_prepareForCreate_EncryptsPlaintext(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	cfg := entity.BotConfig{
		CustomBaseURL: "https://api.exemplo.com/v1",
		CustomAPIKey:  "sk-super-secret",
	}

	saved, err := prepareBotSecretsForCreate(enc, cfg)
	require.NoError(t, err)

	assert.True(t, crypto.IsEncrypted(saved.CustomAPIKey))
	assert.NotContains(t, saved.CustomAPIKey, "sk-super-secret")
	assert.Equal(t, "https://api.exemplo.com/v1", saved.CustomBaseURL)
	assert.Equal(t, "sk-super-secret", cfg.CustomAPIKey)
}

func TestBotSecrets_prepareForCreate_EncryptsPrefixedPlaintext(t *testing.T) {
	enc := newBotSecretsEncryptor(t)
	plaintext := "enc:v1:not-really-ciphertext"

	saved, err := prepareBotSecretsForCreate(enc, entity.BotConfig{CustomAPIKey: plaintext})
	require.NoError(t, err)

	assert.True(t, crypto.IsEncrypted(saved.CustomAPIKey))
	assert.NotEqual(t, plaintext, saved.CustomAPIKey)

	cfg := entity.BotConfig{CustomAPIKey: saved.CustomAPIKey}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Equal(t, plaintext, cfg.CustomAPIKey)
}

func TestBotSecrets_prepareForUpdate_PreservesOnEmptyAndRedacted(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	for _, incoming := range []string{"", entity.RedactedSecret} {
		out, preserve, clear, err := prepareBotSecretsForUpdate(enc, entity.BotConfig{CustomAPIKey: incoming})
		require.NoError(t, err)
		assert.True(t, preserve, "incoming %q should preserve", incoming)
		assert.False(t, clear)
		assert.Empty(t, out.CustomAPIKey)
	}
}

func TestBotSecrets_prepareForUpdate_ClearRemovesKey(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	// The tokenless flow sends an empty key with ClearCustomAPIKey; a stale
	// non-empty key is discarded the same way.
	for _, incoming := range []string{"sk-ignored", ""} {
		out, preserve, clear, err := prepareBotSecretsForUpdate(enc, entity.BotConfig{
			CustomAPIKey:      incoming,
			ClearCustomAPIKey: true,
		})
		require.NoError(t, err)
		assert.False(t, preserve, "incoming %q should not preserve", incoming)
		assert.True(t, clear)
		assert.Empty(t, out.CustomAPIKey)
		assert.False(t, out.ClearCustomAPIKey)
	}
}

func TestBotSecrets_prepareForUpdate_EncryptsNewKeyUnconditionally(t *testing.T) {
	enc := newBotSecretsEncryptor(t)
	plaintext := "enc:v1:caller-secret"

	out, preserve, clear, err := prepareBotSecretsForUpdate(enc, entity.BotConfig{CustomAPIKey: plaintext})
	require.NoError(t, err)
	assert.False(t, preserve)
	assert.False(t, clear)
	assert.True(t, crypto.IsEncrypted(out.CustomAPIKey))
	assert.NotEqual(t, plaintext, out.CustomAPIKey)

	cfg := entity.BotConfig{CustomAPIKey: out.CustomAPIKey}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Equal(t, plaintext, cfg.CustomAPIKey)
}

func TestBotSecrets_prepareForCreate_EncryptsProviderAPIKey(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	cfg := entity.BotConfig{ProviderAPIKey: "sk-plain"}

	saved, err := prepareBotSecretsForCreate(enc, cfg)
	require.NoError(t, err)

	assert.True(t, crypto.IsEncrypted(saved.ProviderAPIKey))
	assert.NotContains(t, saved.ProviderAPIKey, "sk-plain")
	assert.Equal(t, "sk-plain", cfg.ProviderAPIKey, "input must not be mutated")
}

func TestBotSecrets_prepareForCreate_EncryptsPrefixedProviderAPIKey(t *testing.T) {
	enc := newBotSecretsEncryptor(t)
	plaintext := "enc:v1:not-really-ciphertext"

	saved, err := prepareBotSecretsForCreate(enc, entity.BotConfig{ProviderAPIKey: plaintext})
	require.NoError(t, err)

	assert.True(t, crypto.IsEncrypted(saved.ProviderAPIKey))
	assert.NotEqual(t, plaintext, saved.ProviderAPIKey, "prefixed plaintext must become fresh ciphertext")

	cfg := entity.BotConfig{ProviderAPIKey: saved.ProviderAPIKey}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Equal(t, plaintext, cfg.ProviderAPIKey)
}

func TestProviderAPIKeyUpdate_Clear(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	// The tokenless flow sends an empty key with ClearProviderAPIKey; a stale
	// non-empty key is discarded the same way.
	for _, incoming := range []string{"sk-ignored", ""} {
		saved, preserve, clear, err := prepareProviderAPIKeyForUpdate(enc, entity.BotConfig{
			ProviderAPIKey:      incoming,
			ClearProviderAPIKey: true,
		})
		require.NoError(t, err)
		assert.False(t, preserve, "incoming %q should not preserve", incoming)
		assert.True(t, clear)
		assert.Empty(t, saved)
	}
}

func TestProviderAPIKeyUpdate_PreserveEmpty(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	saved, preserve, clear, err := prepareProviderAPIKeyForUpdate(enc, entity.BotConfig{})
	require.NoError(t, err)
	assert.True(t, preserve)
	assert.False(t, clear)
	assert.Empty(t, saved)
}

func TestProviderAPIKeyUpdate_PreserveRedacted(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	saved, preserve, clear, err := prepareProviderAPIKeyForUpdate(enc, entity.BotConfig{ProviderAPIKey: entity.RedactedSecret})
	require.NoError(t, err)
	assert.True(t, preserve)
	assert.False(t, clear)
	assert.Empty(t, saved)
}

func TestProviderAPIKeyUpdate_ReplaceEncrypts(t *testing.T) {
	enc := newBotSecretsEncryptor(t)
	plaintext := "enc:v1:caller-secret"

	saved, preserve, clear, err := prepareProviderAPIKeyForUpdate(enc, entity.BotConfig{ProviderAPIKey: plaintext})
	require.NoError(t, err)
	assert.False(t, preserve)
	assert.False(t, clear)
	assert.True(t, crypto.IsEncrypted(saved))
	assert.NotEqual(t, plaintext, saved)

	cfg := entity.BotConfig{ProviderAPIKey: saved}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Equal(t, plaintext, cfg.ProviderAPIKey)
}

func TestBotSecrets_restore_ProviderAPIKeyRoundTrip(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	saved, err := prepareBotSecretsForCreate(enc, entity.BotConfig{ProviderAPIKey: "sk-provider-round-trip"})
	require.NoError(t, err)
	require.NoError(t, restoreBotSecrets(enc, &saved))
	assert.Equal(t, "sk-provider-round-trip", saved.ProviderAPIKey)
	assert.False(t, saved.ProviderAPIKeyUnavailable)
}

func TestBotSecrets_restore_ProviderAPIKeyUndecryptable(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	cfg := entity.BotConfig{ProviderAPIKey: "enc:v1:lixo"}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Empty(t, cfg.ProviderAPIKey, "undecryptable ciphertext must not be served as a token or abort a listing")
	assert.True(t, cfg.ProviderAPIKeyUnavailable, "undecryptable ciphertext must be distinguished from tokenless")
}

func TestBotSecrets_restore_RoundTripAndLegacy(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	saved, err := prepareBotSecretsForCreate(enc, entity.BotConfig{CustomAPIKey: "sk-round-trip"})
	require.NoError(t, err)
	require.NoError(t, restoreBotSecrets(enc, &saved))
	assert.Equal(t, "sk-round-trip", saved.CustomAPIKey)
	assert.False(t, saved.CustomAPIKeyUnavailable)

	legacy := entity.BotConfig{CustomAPIKey: "legacy-plaintext"}
	require.NoError(t, restoreBotSecrets(enc, &legacy))
	assert.Equal(t, "legacy-plaintext", legacy.CustomAPIKey)
	assert.False(t, legacy.CustomAPIKeyUnavailable)
}

func TestBotSecrets_restore_CorruptCiphertextClearsAndFlagsUnavailable(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	cfg := entity.BotConfig{CustomAPIKey: "enc:v1:not-a-valid-ciphertext"}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Empty(t, cfg.CustomAPIKey, "undecryptable ciphertext must not be served as a token or abort a listing")
	assert.True(t, cfg.CustomAPIKeyUnavailable, "undecryptable ciphertext must be distinguished from tokenless")
}

func TestBotSecrets_NilEncryptorIsNoOp(t *testing.T) {
	cfg := entity.BotConfig{CustomAPIKey: "sk-plaintext"}

	saved, err := prepareBotSecretsForCreate(nil, cfg)
	require.NoError(t, err)
	assert.Equal(t, "sk-plaintext", saved.CustomAPIKey)

	updated, preserve, clear, err := prepareBotSecretsForUpdate(nil, entity.BotConfig{CustomAPIKey: "sk-new"})
	require.NoError(t, err)
	assert.False(t, preserve)
	assert.False(t, clear)
	assert.Equal(t, "sk-new", updated.CustomAPIKey)

	require.NoError(t, restoreBotSecrets(nil, &saved))
	assert.Equal(t, "sk-plaintext", saved.CustomAPIKey)
}
