package entity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidCustomAPIStyle(t *testing.T) {
	assert.True(t, ValidCustomAPIStyle(""))
	assert.True(t, ValidCustomAPIStyle(CustomAPIStyleChatCompletions))
	assert.True(t, ValidCustomAPIStyle(CustomAPIStyleResponses))
	assert.False(t, ValidCustomAPIStyle("chat-completions"))
	assert.False(t, ValidCustomAPIStyle("Responses"))
}

func TestBotConfig_EffectiveCustomAPIStyle(t *testing.T) {
	cases := map[string]string{
		"":                            CustomAPIStyleChatCompletions,
		CustomAPIStyleChatCompletions: CustomAPIStyleChatCompletions,
		CustomAPIStyleResponses:       CustomAPIStyleResponses,
		"unknown":                     CustomAPIStyleChatCompletions,
	}
	for stored, want := range cases {
		assert.Equal(t, want, BotConfig{CustomAPIStyle: stored}.EffectiveCustomAPIStyle(), "stored=%q", stored)
	}
}
