package whatsapp_official

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Formato da documentação da Meta (referência de webhooks, 04/11/2026): sem
// telefone, wa_id e from somem; user_id e from_user_id continuam.
const payloadWithoutPhone = `{
  "object": "whatsapp_business_account",
  "entry": [{"id": "waba", "changes": [{"field": "messages", "value": {
    "messaging_product": "whatsapp",
    "metadata": {"display_phone_number": "551130000000", "phone_number_id": "pn-1"},
    "contacts": [
      {"profile": {"name": "Ana", "username": "ana.silva"}, "user_id": "BR.111"},
      {"profile": {"name": "Bruno"}, "user_id": "BR.222"}
    ],
    "messages": [
      {"id": "wamid.B", "from_user_id": "BR.222", "timestamp": "1767300000", "type": "text", "text": {"body": "oi"}},
      {"id": "wamid.A", "from_user_id": "BR.111", "timestamp": "1767300001", "type": "text", "text": {"body": "olá"}},
      {"id": "wamid.S", "timestamp": "1767300002", "type": "system", "system": {
        "body": "Ana trocou de id", "type": "user_changed_user_id",
        "user_id": "BR.333", "previous_user_id": "BR.111"}}
    ]}}]}]}`

func TestExtractMessages_WithoutPhoneUsesTheUserID(t *testing.T) {
	processor := NewWebhookProcessor(&Config{})
	payload, err := processor.ParseWebhook([]byte(payloadWithoutPhone))
	require.NoError(t, err)

	messages := processor.ExtractMessages(payload)
	require.Len(t, messages, 3)

	bruno, ana, changed := messages[0], messages[1], messages[2]
	assert.Equal(t, "BR.222", bruno.From)
	assert.Equal(t, "Bruno", bruno.SenderName)
	assert.Equal(t, "BR.222", bruno.Metadata["sender_id"])
	assert.NotContains(t, bruno.Metadata, "phone")
	assert.Equal(t, "Ana", ana.SenderName)
	assert.Equal(t, "ana.silva", ana.Metadata["wa_username"])
	assert.Equal(t, "BR.333", changed.Metadata["wa_user_id"])
	assert.Equal(t, "BR.111", changed.Metadata["wa_previous_user_id"])
	assert.Equal(t, "Ana trocou de id", changed.Content)
}

func TestSendMessage_UserIDGoesInRecipient(t *testing.T) {
	for to, want := range map[string]map[string]any{
		"BR.13491208655302741918": {"recipient": "BR.13491208655302741918"},
		"5511999990000":           {"to": "5511999990000"},
	} {
		got := map[string]any{}
		client, server := setupTestClient(func(w http.ResponseWriter, r *http.Request) {
			var sent map[string]any
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			for _, key := range []string{"to", "recipient"} {
				if value, ok := sent[key]; ok {
					got[key] = value
				}
			}
			_, _ = w.Write(sendMessageSuccessBody())
		})

		_, err := client.SendTextMessage(context.Background(), to, "oi", false)
		server.Close()

		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}
