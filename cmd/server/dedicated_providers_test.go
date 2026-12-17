package main

import (
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRegisterDedicatedAIProviders_RegistersWhenKeysSet verifies that with an
// effective API key, registerDedicatedAIProviders registers the three
// dedicated providers and the factory resolves them through Get and
// GetForBot, with DefaultModel matching the env values.
//
// Note (plan decision 5): constructing the providers performs a best-effort
// catalog GET against the public endpoints (no credentials sent); the
// assertions below do not depend on its result. Worst case ~15s (3 providers
// x 5s modelcatalog timeout) if an endpoint black-holes.
func TestRegisterDedicatedAIProviders_RegistersWhenKeysSet(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "sk-or-test")
	t.Setenv("OPENROUTER_DEFAULT_MODEL", "or-model")
	t.Setenv("OPENROUTER_SITE_URL", "https://linktor.example.com")
	t.Setenv("OPENROUTER_APP_TITLE", "Linktor Test")
	t.Setenv("OPENCODE_API_KEY", "sk-oc-test")
	t.Setenv("OPENCODE_GO_DEFAULT_MODEL", "go-model")
	t.Setenv("OPENCODE_ZEN_DEFAULT_MODEL", "zen-model")

	factory := service.NewAIProviderFactory()
	registerDedicatedAIProviders(factory)

	testCases := []struct {
		providerType entity.AIProviderType
		defaultModel string
	}{
		{entity.AIProviderOpenRouter, "or-model"},
		{entity.AIProviderOpenCodeGo, "go-model"},
		{entity.AIProviderOpenCodeZen, "zen-model"},
	}
	for _, tc := range testCases {
		t.Run(string(tc.providerType), func(t *testing.T) {
			provider, err := factory.Get(tc.providerType)
			require.NoError(t, err, "provider %s must be registered when the API key is set", tc.providerType)
			assert.Equal(t, tc.defaultModel, provider.DefaultModel())

			botProvider, err := factory.GetForBot(&entity.Bot{Provider: tc.providerType})
			require.NoError(t, err)
			assert.Same(t, provider, botProvider)
		})
	}
}

// TestRegisterDedicatedAIProviders_SkipsWithoutKeys verifies that a missing
// key or one that normalizes to empty (" \t " → egress.NormalizeAPIKey → "")
// registers nothing: Get and GetForBot fail with a clear
// "AI provider not found: <provider>" error for all three types (spec §6,
// critério 1, R6-4 — the helper must not register an unavailable provider
// nor announce success).
func TestRegisterDedicatedAIProviders_SkipsWithoutKeys(t *testing.T) {
	testCases := []struct {
		name string
		key  string
	}{
		{name: "empty", key: ""},
		{name: "whitespace-only", key: " \t "},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENROUTER_API_KEY", tc.key)
			t.Setenv("OPENCODE_API_KEY", tc.key)
			t.Setenv("OPENROUTER_DEFAULT_MODEL", "")
			t.Setenv("OPENROUTER_SITE_URL", "")
			t.Setenv("OPENROUTER_APP_TITLE", "")
			t.Setenv("OPENCODE_GO_DEFAULT_MODEL", "")
			t.Setenv("OPENCODE_ZEN_DEFAULT_MODEL", "")

			factory := service.NewAIProviderFactory()
			registerDedicatedAIProviders(factory)

			providerTypes := []entity.AIProviderType{
				entity.AIProviderOpenRouter,
				entity.AIProviderOpenCodeGo,
				entity.AIProviderOpenCodeZen,
			}
			for _, providerType := range providerTypes {
				_, err := factory.Get(providerType)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "AI provider not found: "+string(providerType))

				_, err = factory.GetForBot(&entity.Bot{Provider: providerType})
				require.Error(t, err)
				assert.Contains(t, err.Error(), "AI provider not found: "+string(providerType))
			}
		})
	}
}
