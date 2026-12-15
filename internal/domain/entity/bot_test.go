package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBot_MarshalJSON_RedactsCustomAPIKey(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomModelAlias = "meu endpoint"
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

			// The token never leaks; non-secret custom fields stay readable.
			assert.NotContains(t, string(raw), "sk-super-secret")
			assert.Equal(t, RedactedSecret, got.Config["custom_api_key"])
			assert.Equal(t, "meu endpoint", got.Config["custom_model_alias"])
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
