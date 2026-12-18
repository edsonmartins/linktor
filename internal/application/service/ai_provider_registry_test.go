package service

import (
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAIProviderRegistry_Matrix(t *testing.T) {
	want := []ProviderMeta{
		{Name: entity.AIProviderOpenAI, Label: "OpenAI", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY", DefaultModel: "gpt-4-turbo-preview"},
		{Name: entity.AIProviderAnthropic, Label: "Anthropic", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "ANTHROPIC_API_KEY", DefaultModel: "claude-3-5-sonnet-20241022"},
		{Name: entity.AIProviderOpenRouter, Label: "OpenRouter", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENROUTER_API_KEY", DefaultModel: "openai/gpt-4o-mini"},
		{Name: entity.AIProviderOpenCodeGo, Label: "Opencode Go", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENCODE_API_KEY", DefaultModel: "deepseek-v4.1-flash"},
		{Name: entity.AIProviderOpenCodeZen, Label: "Opencode Zen", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENCODE_API_KEY", DefaultModel: "deepseek-v4.1-flash-free"},
		{Name: entity.AIProviderOllama, Label: "Ollama", CredentialPolicy: CredentialPolicyOptional, GlobalCredential: true, EnvKey: "", DefaultModel: "llama3.1:8b"},
		{Name: entity.AIProviderCustom, Label: "Custom", CredentialPolicy: CredentialPolicyOptional, GlobalCredential: false, EnvKey: "", DefaultModel: ""},
	}

	got := AIProviderRegistry()
	require.Len(t, got, 7, "registry must contain exactly the 7 providers in fixed order")
	assert.Equal(t, want, got)
}

func TestAIProviderRegistry_Lookup(t *testing.T) {
	for _, meta := range AIProviderRegistry() {
		got, ok := LookupProviderMeta(meta.Name)
		require.True(t, ok, "provider %q must be found", meta.Name)
		assert.Equal(t, meta, got)
	}

	_, ok := LookupProviderMeta(entity.AIProviderType("nope"))
	assert.False(t, ok, "unknown provider must not be found")
}

func TestAIProviderRegistry_PolicyCoverage(t *testing.T) {
	registry := AIProviderRegistry()

	requiredCount := 0
	for _, meta := range registry {
		switch meta.Name {
		case entity.AIProviderOpenAI, entity.AIProviderAnthropic, entity.AIProviderOpenRouter,
			entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
			assert.Equal(t, CredentialPolicyRequired, meta.CredentialPolicy, "provider %q must be required", meta.Name)
			requiredCount++
		case entity.AIProviderOllama, entity.AIProviderCustom:
			assert.Equal(t, CredentialPolicyOptional, meta.CredentialPolicy, "provider %q must be optional", meta.Name)
		default:
			t.Errorf("unexpected provider %q in registry", meta.Name)
		}
		assert.NotEqual(t, CredentialPolicyNone, meta.CredentialPolicy, "no provider uses 'none' today")
	}
	assert.Equal(t, 5, requiredCount)
}
