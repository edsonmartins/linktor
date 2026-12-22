package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotConfig_CustomAPIStyleTransientFieldsNotSerialized(t *testing.T) {
	cfg := BotConfig{
		CustomAPIStyle:                 "responses",
		OriginalCustomAPIStyle:         "chat_completions",
		OriginalCustomAPIStyleSet:      true,
		OriginalProvider:               "custom",
		OriginalProviderSet:            true,
		CustomAPIStyleSet:              true,
		OriginalCustomAPIKeyRevision:   5,
		OriginalCustomAPIKeyRevisionSet: true,
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "original_custom_api_style")
	assert.NotContains(t, string(raw), "original_custom_api_style_set")
	assert.NotContains(t, string(raw), "original_provider")
	assert.NotContains(t, string(raw), "original_provider_set")
	assert.NotContains(t, string(raw), "custom_api_style_set")
	assert.NotContains(t, string(raw), "original_custom_api_key_revision")
	assert.NotContains(t, string(raw), "original_custom_api_key_revision_set")
	assert.Contains(t, string(raw), `"custom_api_style":"responses"`)

	var parsed BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"original_custom_api_style":"responses","original_custom_api_style_set":true,"original_provider":"openai","original_provider_set":true,"custom_api_style_set":true,"original_custom_api_key_revision":9,"original_custom_api_key_revision_set":true}`), &parsed))
	assert.Empty(t, parsed.OriginalCustomAPIStyle)
	assert.False(t, parsed.OriginalCustomAPIStyleSet)
	assert.Empty(t, parsed.OriginalProvider)
	assert.False(t, parsed.OriginalProviderSet)
	assert.False(t, parsed.CustomAPIStyleSet)
	assert.Zero(t, parsed.OriginalCustomAPIKeyRevision)
	assert.False(t, parsed.OriginalCustomAPIKeyRevisionSet)
}
