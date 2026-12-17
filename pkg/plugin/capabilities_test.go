package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCapabilitiesFor_CoversAllTableChannels(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		channel        string
		maxAttachments int
		maxTotal       int64
		groupRules     int
		maxMedia       int64
	}{
		{"whatsapp", 1, 0, 0, 64 * mib},
		{"whatsapp_unofficial", 1, 0, 0, 64 * mib},
		{"whatsapp_official", 1, 0, 0, 64 * mib},
		{"telegram", 1, 0, 3, 20 * mib},
		{"email", 10, 25 * mib, 0, 18 * mib},
		{"sms", 10, 5 * mib, 0, 5 * mib},
		{"rcs", 1, 64 * mib, 0, 64 * mib},
		{"facebook", 1, 0, 1, 25 * mib},
		{"instagram", 1, 0, 1, 25 * mib},
		{"webchat", 5, 0, 0, 10 * mib},
		{"teams", 10, 0, 0, 64 * mib},
		{"slack", 10, 0, 0, 64 * mib},
		{"mattermost", 10, 0, 0, 64 * mib},
		{"direto", 1, 0, 0, 25 * mib},
	}
	for _, tc := range cases {
		t.Run(tc.channel, func(t *testing.T) {
			caps := CapabilitiesFor(tc.channel)
			require.NotNil(t, caps)
			assert.Equal(t, tc.maxAttachments, caps.MaxAttachments)
			assert.Equal(t, tc.maxTotal, caps.MaxTotalMediaSize)
			assert.Len(t, caps.MediaGroupRules, tc.groupRules)
			assert.Equal(t, tc.maxMedia, caps.MaxMediaSize)
			assert.NotEmpty(t, caps.MediaRules)
		})
	}
}

func TestCapabilitiesFor_MediaRuleLimitsPinTable(t *testing.T) {
	const mib = int64(1 << 20)
	ruleSize := func(channel, attType string) int64 {
		caps := CapabilitiesFor(channel)
		require.NotNil(t, caps)
		for _, r := range caps.MediaRules {
			if string(r.Type) == attType {
				return r.MaxSizeBytes
			}
		}
		t.Fatalf("%s: missing MediaRule for %s", channel, attType)
		return 0
	}
	cases := []struct {
		channel string
		attType string
		want    int64
	}{
		{"whatsapp", "image", 16 * mib}, {"whatsapp", "video", 16 * mib},
		{"whatsapp", "audio", 16 * mib}, {"whatsapp", "document", 64 * mib},
		{"whatsapp_official", "image", 5 * mib}, {"whatsapp_official", "video", 16 * mib},
		{"whatsapp_official", "audio", 16 * mib}, {"whatsapp_official", "document", 64 * mib},
		{"telegram", "image", 5 * mib}, {"telegram", "video", 20 * mib},
		{"telegram", "audio", 20 * mib}, {"telegram", "document", 20 * mib},
		{"email", "image", 18 * mib}, {"email", "document", 18 * mib},
		{"sms", "image", 0},
		{"rcs", "image", 64 * mib}, {"rcs", "video", 64 * mib},
		{"rcs", "audio", 64 * mib}, {"rcs", "document", 64 * mib},
		{"facebook", "image", 8 * mib}, {"facebook", "video", 25 * mib},
		{"facebook", "audio", 25 * mib}, {"facebook", "document", 25 * mib},
		{"instagram", "image", 8 * mib}, {"instagram", "video", 25 * mib},
		{"instagram", "audio", 25 * mib}, {"instagram", "document", 25 * mib},
		{"webchat", "image", 10 * mib}, {"webchat", "document", 10 * mib},
		{"teams", "image", 64 * mib}, {"teams", "video", 64 * mib},
		{"teams", "audio", 64 * mib}, {"teams", "document", 64 * mib},
		{"slack", "image", 64 * mib}, {"slack", "video", 64 * mib},
		{"slack", "audio", 64 * mib}, {"slack", "document", 64 * mib},
		{"mattermost", "image", 64 * mib}, {"mattermost", "video", 64 * mib},
		{"mattermost", "audio", 64 * mib}, {"mattermost", "document", 64 * mib},
		{"direto", "image", 25 * mib}, {"direto", "video", 25 * mib},
		{"direto", "audio", 25 * mib}, {"direto", "document", 25 * mib},
	}
	for _, tc := range cases {
		if got := ruleSize(tc.channel, tc.attType); got != tc.want {
			t.Errorf("%s/%s = %d, want %d", tc.channel, tc.attType, got, tc.want)
		}
	}
	assert.Equal(t, CapabilitiesFor("whatsapp"), CapabilitiesFor("whatsapp_unofficial"))
}

func TestCapabilitiesFor_RuleCountsAndSummaries(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		channel  string
		rules    int
		maxMedia int64
	}{
		{"whatsapp", 4, 64 * mib},
		{"whatsapp_official", 4, 64 * mib},
		{"telegram", 4, 20 * mib},
		{"email", 2, 18 * mib},
		{"sms", 1, 5 * mib},
		{"rcs", 4, 64 * mib},
		{"facebook", 4, 25 * mib},
		{"instagram", 4, 25 * mib},
		{"webchat", 2, 10 * mib},
		{"teams", 4, 64 * mib},
		{"slack", 4, 64 * mib},
		{"mattermost", 4, 64 * mib},
		{"direto", 4, 25 * mib},
	}
	for _, tc := range cases {
		caps := CapabilitiesFor(tc.channel)
		require.NotNil(t, caps)
		assert.Len(t, caps.MediaRules, tc.rules, tc.channel)
		assert.Equal(t, tc.maxMedia, caps.MaxMediaSize, tc.channel)
	}
	// Instagram: documento genérico (regra com MimeTypes vazio, 25 MiB) também aparece no resumo.
	ig := CapabilitiesFor("instagram")
	assert.Contains(t, ig.SupportedMediaTypes, "*/*")
	// Canais sem endpoint de descoberta não anunciam flags não-mídia novas.
	for _, ch := range []string{"teams", "slack", "mattermost", "direto"} {
		assert.False(t, CapabilitiesFor(ch).SupportsReplies, ch)
	}
}

func TestBridgeCapabilitiesKnownButOutsideStaticTable(t *testing.T) {
	assert.Nil(t, CapabilitiesFor("whatsapp_remote"))
	bridge := BridgeCapabilities()
	require.NotNil(t, bridge)
	assert.Equal(t, 1, bridge.MaxAttachments)
	assert.Len(t, bridge.MediaRules, 4)
}

func TestCapabilitiesFor_MediaGroupRulesAndMimeTables(t *testing.T) {
	tg := CapabilitiesFor("telegram")
	require.Len(t, tg.MediaGroupRules, 3)
	assert.Equal(t, []ContentType{ContentTypeImage, ContentTypeVideo}, tg.MediaGroupRules[0].Types)
	assert.Equal(t, 10, tg.MediaGroupRules[0].MaxItems)
	assert.Equal(t, []ContentType{ContentTypeDocument}, tg.MediaGroupRules[1].Types)
	assert.Equal(t, 10, tg.MediaGroupRules[1].MaxItems)
	assert.Equal(t, []ContentType{ContentTypeAudio}, tg.MediaGroupRules[2].Types)
	assert.Equal(t, 10, tg.MediaGroupRules[2].MaxItems)

	fb := CapabilitiesFor("facebook")
	require.Len(t, fb.MediaGroupRules, 1)
	assert.Equal(t, []ContentType{ContentTypeImage}, fb.MediaGroupRules[0].Types)
	assert.Equal(t, 30, fb.MediaGroupRules[0].MaxItems)

	ig := CapabilitiesFor("instagram")
	require.Len(t, ig.MediaGroupRules, 1)
	assert.Equal(t, []ContentType{ContentTypeImage}, ig.MediaGroupRules[0].Types)
	assert.Equal(t, 10, ig.MediaGroupRules[0].MaxItems)

	for _, r := range CapabilitiesFor("slack").MediaRules {
		assert.Empty(t, r.MimeTypes)
	}
}

func TestCapabilitiesFor_UnknownReturnsNil(t *testing.T) {
	assert.Nil(t, CapabilitiesFor("whatsapp_remote"))
	assert.Nil(t, CapabilitiesFor("voice"))
	assert.Nil(t, CapabilitiesFor("does_not_exist"))
}
