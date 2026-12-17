package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBot_MarshalJSON_RedactsCustomAPIKey(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-super-secret"

	// Both the value and the pointer must redact the token, keyed by the
	// exact JSON names, so a renamed key or a broken receiver cannot pass.
	tests := []struct {
		name  string
		input any
	}{
		{"Bot", *bot},
		{"*Bot", bot},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.input)
			require.NoError(t, err)

			var got struct {
				Config map[string]any `json:"config"`
			}
			require.NoError(t, json.Unmarshal(raw, &got))

			// The token never leaks; the removed alias key never comes back.
			assert.NotContains(t, string(raw), "sk-super-secret")
			assert.Equal(t, RedactedSecret, got.Config["custom_api_key"])
			assert.NotContains(t, string(raw), "custom_model_alias")
			assert.Equal(t, "https://api.exemplo.com/v1", got.Config["custom_base_url"])
		})
	}

	// The in-memory struct is untouched (redaction happens on a copy).
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)
}

func TestBot_MarshalJSON_EmptyTokenNotRedacted(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	s := string(raw)

	assert.NotContains(t, s, RedactedSecret)
	assert.NotContains(t, s, "custom_api_key")
}

func TestBot_MarshalJSON_ClearFlagNotSerialized(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.ClearCustomAPIKey = true
	bot.Config.CustomAPIKeyUnavailable = true

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	assert.NotContains(t, string(raw), "clear_custom_api_key")
	assert.NotContains(t, string(raw), "custom_api_key_unavailable")
}

func TestBot_MarshalJSON_RedactsProviderAPIKey(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")
	bot.Config.ProviderAPIKey = "sk-live-secret"

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	var got struct {
		Config map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))

	assert.NotContains(t, string(raw), "sk-live-secret")
	assert.Equal(t, RedactedSecret, got.Config["provider_api_key"])

	// The in-memory struct is untouched (redaction happens on a copy).
	assert.Equal(t, "sk-live-secret", bot.Config.ProviderAPIKey)
}

func TestBot_MarshalJSON_ProviderAPIKeyOmitted(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	var got struct {
		Config map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))

	_, present := got.Config["provider_api_key"]
	assert.False(t, present, "omitempty must drop an empty provider_api_key")
}

func TestBot_MarshalJSON_BothSecretsRedacted(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomAPIKey = "sk-custom-secret"
	bot.Config.ProviderAPIKey = "sk-live-secret"

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	var got struct {
		Config map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))

	assert.NotContains(t, string(raw), "sk-custom-secret")
	assert.NotContains(t, string(raw), "sk-live-secret")
	assert.Equal(t, RedactedSecret, got.Config["custom_api_key"])
	assert.Equal(t, RedactedSecret, got.Config["provider_api_key"])
}

func TestBotConfig_ProviderAPIKeyJSONRoundTrip(t *testing.T) {
	var cfg BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"provider_api_key":"x","clear_provider_api_key":true}`), &cfg))

	// provider_api_key binds; the write-only flag (json:"-") never binds.
	assert.Equal(t, "x", cfg.ProviderAPIKey)
	assert.False(t, cfg.ClearProviderAPIKey)

	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"provider_api_key":"x"`)
	assert.NotContains(t, string(raw), "clear_provider_api_key")
}

func TestBot_UnmarshalJSON_LegacyAliasKeyIgnoredAndAbsentFromResponse(t *testing.T) {
	legacy := `{"tenant_id":"tenant1","name":"Bot","type":"ai","provider":"custom","model":"modelo-1",` +
		`"config":{"system_prompt":"oi","custom_model_alias":"meu endpoint","custom_base_url":"https://api.exemplo.com/v1","custom_api_key":"sk-super-secret"}}`
	var bot Bot
	require.NoError(t, json.Unmarshal([]byte(legacy), &bot))

	// Reading legacy JSON ignores the unknown alias key and keeps the rest.
	assert.Equal(t, "oi", bot.Config.SystemPrompt)
	assert.Equal(t, "https://api.exemplo.com/v1", bot.Config.CustomBaseURL)
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "custom_base_url")
	assert.NotContains(t, string(raw), "custom_model_alias")
	assert.NotContains(t, string(raw), "meu endpoint")
	assert.NotContains(t, string(raw), "sk-super-secret")
}
