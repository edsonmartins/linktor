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

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	s := string(raw)

	// The token never leaks; non-secret custom fields stay readable.
	assert.NotContains(t, s, "sk-super-secret")
	assert.Contains(t, s, RedactedSecret)
	assert.Contains(t, s, "https://api.exemplo.com/v1")
	assert.Contains(t, s, "meu endpoint")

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

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	assert.NotContains(t, string(raw), "clear_custom_api_key")
}
