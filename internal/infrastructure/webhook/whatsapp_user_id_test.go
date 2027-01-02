package webhook

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInboundMetadata_WhatsAppUserID(t *testing.T) {
	assert.Equal(t, map[string]string{"waUserId": "BR.111", "waUsername": "ana.silva"},
		inboundMetadata(eventPayload{"wa_user_id": "BR.111", "wa_username": "ana.silva"}))
	assert.NotContains(t, inboundMetadata(eventPayload{"sender_name": "Ana", "wa_user_id": ""}), "waUserId")
}
