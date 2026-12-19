package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotConfig_CustomAPIStyleJSON(t *testing.T) {
	var cfg BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"custom_api_style":"responses"}`), &cfg))
	assert.Equal(t, "responses", cfg.CustomAPIStyle)

	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"custom_api_style":"responses"`)

	// Empty (legacy) is omitted from serialization.
	raw, err = json.Marshal(BotConfig{})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "custom_api_style")

	// Legacy config without the field loads as empty.
	var legacy BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"system_prompt":"oi"}`), &legacy))
	assert.Empty(t, legacy.CustomAPIStyle)
}

func TestBotConfig_CustomAPIKeyRevisionJSON(t *testing.T) {
	var cfg BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"custom_api_key_revision":3}`), &cfg))
	assert.Equal(t, 3, cfg.CustomAPIKeyRevision)

	raw, err := json.Marshal(BotConfig{CustomAPIKeyRevision: 3})
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"custom_api_key_revision":3`)

	// Zero (no stored credential yet) is omitted.
	raw, err = json.Marshal(BotConfig{})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "custom_api_key_revision")
}
