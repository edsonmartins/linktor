package service

import (
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
)

func TestResolveEffectiveCredential_BotWins(t *testing.T) {
	meta := ProviderMeta{Name: entity.AIProviderOpenAI, CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY"}
	stored := GlobalCredential{Provider: entity.AIProviderOpenAI, Token: "sk-stored", HasStored: true, UpdatedBy: "admin@example.com"}

	token, _, unavailable := resolveEffectiveCredential(meta, "sk-bot", stored, "sk-env")

	assert.Equal(t, "sk-bot", token)
	assert.False(t, unavailable)
}

func TestResolveEffectiveCredential_UIGlobalBeatsEnv(t *testing.T) {
	meta := ProviderMeta{Name: entity.AIProviderOpenAI, CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY"}
	stored := GlobalCredential{Provider: entity.AIProviderOpenAI, Token: "sk-stored", HasStored: true}

	token, source, unavailable := resolveEffectiveCredential(meta, "", stored, "sk-env")

	assert.Equal(t, "sk-stored", token)
	assert.Equal(t, CredentialSourceUI, source)
	assert.False(t, unavailable)
}

func TestResolveEffectiveCredential_EnvFallbackWhenNoStored(t *testing.T) {
	meta := ProviderMeta{Name: entity.AIProviderOpenAI, CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY"}

	token, source, unavailable := resolveEffectiveCredential(meta, "", GlobalCredential{}, "sk-env")

	assert.Equal(t, "sk-env", token)
	assert.Equal(t, CredentialSourceEnv, source)
	assert.False(t, unavailable)
}

func TestResolveEffectiveCredential_BlankEnvCountsAbsent(t *testing.T) {
	meta := ProviderMeta{Name: entity.AIProviderOpenAI, CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY"}

	token, source, unavailable := resolveEffectiveCredential(meta, "", GlobalCredential{}, " \t ")

	assert.Equal(t, "", token)
	assert.Equal(t, CredentialSourceNone, source)
	assert.False(t, unavailable)
}

func TestResolveEffectiveCredential_UnavailableStored(t *testing.T) {
	meta := ProviderMeta{Name: entity.AIProviderOpenAI, CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY"}
	stored := GlobalCredential{Provider: entity.AIProviderOpenAI, Unavailable: true, HasStored: true}

	token, source, unavailable := resolveEffectiveCredential(meta, "", stored, "sk-env")

	assert.Equal(t, "", token)
	assert.Equal(t, CredentialSourceUI, source)
	assert.True(t, unavailable, "undecryptable credential must not silently fall back to env")
}

func TestResolveEffectiveCredential_CustomHasNoGlobal(t *testing.T) {
	meta := ProviderMeta{Name: entity.AIProviderCustom, CredentialPolicy: CredentialPolicyOptional}

	token, source, unavailable := resolveEffectiveCredential(meta, "", GlobalCredential{}, "")

	assert.Equal(t, "", token)
	assert.Equal(t, CredentialSourceNone, source)
	assert.False(t, unavailable)
}
