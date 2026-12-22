package main

import (
	"context"
	"os"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildAIProviderBuilders_ResolvesAllRegistered verifies that the
// production builders registered by registerAIProviderBuilders let the factory
// resolve every global provider once an env credential is installed through
// SetEnvCredentials, with DefaultModel coming from the non-secret env snapshot
// (SetProviderEnvConfig). ollama has an optional credential policy and resolves
// even without a credential.
func TestBuildAIProviderBuilders_ResolvesAllRegistered(t *testing.T) {
	t.Setenv("OPENAI_DEFAULT_MODEL", "oai-model")
	t.Setenv("ANTHROPIC_DEFAULT_MODEL", "ant-model")
	t.Setenv("OLLAMA_BASE_URL", "http://localhost:11434")
	t.Setenv("OLLAMA_DEFAULT_MODEL", "ollama-model")
	t.Setenv("OPENROUTER_DEFAULT_MODEL", "or-model")
	t.Setenv("OPENROUTER_SITE_URL", "https://linktor.example.com")
	t.Setenv("OPENROUTER_APP_TITLE", "Linktor Test")
	t.Setenv("OPENCODE_GO_DEFAULT_MODEL", "go-model")
	t.Setenv("OPENCODE_ZEN_DEFAULT_MODEL", "zen-model")

	factory := service.NewAIProviderFactory()
	registerAIProviderBuilders(factory)
	factory.SetProviderEnvConfig(service.ProviderEnvConfig{
		OpenAIDefaultModel:      os.Getenv("OPENAI_DEFAULT_MODEL"),
		AnthropicDefaultModel:   os.Getenv("ANTHROPIC_DEFAULT_MODEL"),
		OllamaBaseURL:           os.Getenv("OLLAMA_BASE_URL"),
		OllamaDefaultModel:      os.Getenv("OLLAMA_DEFAULT_MODEL"),
		OpenRouterDefaultModel:  os.Getenv("OPENROUTER_DEFAULT_MODEL"),
		OpenRouterSiteURL:       os.Getenv("OPENROUTER_SITE_URL"),
		OpenRouterAppTitle:      os.Getenv("OPENROUTER_APP_TITLE"),
		OpenCodeGoDefaultModel:  os.Getenv("OPENCODE_GO_DEFAULT_MODEL"),
		OpenCodeZenDefaultModel: os.Getenv("OPENCODE_ZEN_DEFAULT_MODEL"),
	})
	factory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:      "sk-env-openai",
		entity.AIProviderAnthropic:   "sk-env-anthropic",
		entity.AIProviderOpenRouter:  "sk-env-openrouter",
		entity.AIProviderOpenCodeGo:  "sk-env-opencode",
		entity.AIProviderOpenCodeZen: "sk-env-opencode",
	})

	testCases := []struct {
		providerType entity.AIProviderType
		defaultModel string
	}{
		{entity.AIProviderOpenAI, "oai-model"},
		{entity.AIProviderAnthropic, "ant-model"},
		{entity.AIProviderOpenRouter, "or-model"},
		{entity.AIProviderOpenCodeGo, "go-model"},
		{entity.AIProviderOpenCodeZen, "zen-model"},
		{entity.AIProviderOllama, "ollama-model"},
	}
	for _, tc := range testCases {
		t.Run(string(tc.providerType), func(t *testing.T) {
			provider, err := factory.Get(tc.providerType)
			require.NoError(t, err, "provider %s must resolve with an env credential", tc.providerType)
			assert.Equal(t, tc.defaultModel, provider.DefaultModel())

			botProvider, err := factory.GetForBot(context.Background(), &entity.Bot{Provider: tc.providerType})
			require.NoError(t, err)
			assert.Same(t, provider, botProvider)
		})
	}
}

// TestBuildAIProviderBuilders_RequiredProvidersNeedCredential verifies that a
// required provider without any credential is blocked by the credential policy
// before the builder runs: Get and GetForBot fail with the policy error, never
// with a provider built from an empty key.
func TestBuildAIProviderBuilders_RequiredProvidersNeedCredential(t *testing.T) {
	for _, envKey := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "OPENROUTER_API_KEY", "OPENCODE_API_KEY"} {
		t.Setenv(envKey, "")
	}

	factory := service.NewAIProviderFactory()
	registerAIProviderBuilders(factory)

	for _, providerType := range []entity.AIProviderType{
		entity.AIProviderOpenAI,
		entity.AIProviderAnthropic,
		entity.AIProviderOpenRouter,
		entity.AIProviderOpenCodeGo,
		entity.AIProviderOpenCodeZen,
	} {
		_, err := factory.Get(providerType)
		require.Error(t, err, "required provider %s must be blocked without a credential", providerType)
		assert.Contains(t, err.Error(), "requires an API token")

		_, err = factory.GetForBot(context.Background(), &entity.Bot{Provider: providerType})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires an API token")
	}

	// ollama is optional: it resolves without any credential.
	provider, err := factory.Get(entity.AIProviderOllama)
	require.NoError(t, err)
	assert.Equal(t, entity.AIProviderOllama, provider.Name())
}

// TestBuildAIProviderBuilders_EnvSnapshot verifies that the non-secret env
// snapshot read at boot reaches the builders through SetProviderEnvConfig and
// that the builders use it for the provider configuration (DefaultModel).
func TestBuildAIProviderBuilders_EnvSnapshot(t *testing.T) {
	t.Setenv("OPENAI_ORG_ID", "org-1")
	t.Setenv("OPENAI_DEFAULT_MODEL", "oai-model")
	t.Setenv("ANTHROPIC_DEFAULT_MODEL", "ant-model")
	t.Setenv("OLLAMA_BASE_URL", "http://localhost:11434")
	t.Setenv("OLLAMA_DEFAULT_MODEL", "ollama-model")
	t.Setenv("OPENROUTER_DEFAULT_MODEL", "or-model")
	t.Setenv("OPENROUTER_SITE_URL", "https://linktor.example.com")
	t.Setenv("OPENROUTER_APP_TITLE", "Linktor Test")
	t.Setenv("OPENCODE_GO_DEFAULT_MODEL", "go-model")
	t.Setenv("OPENCODE_ZEN_DEFAULT_MODEL", "zen-model")

	factory := service.NewAIProviderFactory()
	registerAIProviderBuilders(factory)
	factory.SetProviderEnvConfig(service.ProviderEnvConfig{
		OpenAIOrgID:             os.Getenv("OPENAI_ORG_ID"),
		OpenAIDefaultModel:      os.Getenv("OPENAI_DEFAULT_MODEL"),
		AnthropicDefaultModel:   os.Getenv("ANTHROPIC_DEFAULT_MODEL"),
		OllamaBaseURL:           os.Getenv("OLLAMA_BASE_URL"),
		OllamaDefaultModel:      os.Getenv("OLLAMA_DEFAULT_MODEL"),
		OpenRouterDefaultModel:  os.Getenv("OPENROUTER_DEFAULT_MODEL"),
		OpenRouterSiteURL:       os.Getenv("OPENROUTER_SITE_URL"),
		OpenRouterAppTitle:      os.Getenv("OPENROUTER_APP_TITLE"),
		OpenCodeGoDefaultModel:  os.Getenv("OPENCODE_GO_DEFAULT_MODEL"),
		OpenCodeZenDefaultModel: os.Getenv("OPENCODE_ZEN_DEFAULT_MODEL"),
	})
	factory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:      "sk-env-openai",
		entity.AIProviderAnthropic:   "sk-env-anthropic",
		entity.AIProviderOpenRouter:  "sk-env-openrouter",
		entity.AIProviderOpenCodeGo:  "sk-env-opencode",
		entity.AIProviderOpenCodeZen: "sk-env-opencode",
	})

	provider, err := factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	assert.Equal(t, "oai-model", provider.DefaultModel())
}
