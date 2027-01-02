package handlers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
)

// publicaOficial passa o JSON do webhook pela mesma leitura da produção e
// devolve o que foi publicado na fila.
func publicaOficial(t *testing.T, value string) []*nats.InboundMessage {
	t.Helper()
	var payload WhatsAppWebhookPayload
	require.NoError(t, json.Unmarshal(
		[]byte(`{"entry":[{"changes":[{"field":"messages","value":`+value+`}]}]}`), &payload))

	producer := testutil.NewMockProducer()
	handler := &WebhookHandler{producer: producer}
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWhatsAppOfficial}
	change := payload.Entry[0].Changes[0].Value
	for _, msg := range change.Messages {
		require.NoError(t, handler.processWhatsAppMessage(context.Background(), channel, msg, change.Contacts))
	}
	return producer.InboundMessages
}

func TestProcessWhatsAppMessage_WithoutPhonePublishesTheUserID(t *testing.T) {
	published := publicaOficial(t, `{
		"contacts": [
			{"profile": {"name": "Ana", "username": "ana.silva"}, "user_id": "BR.111"},
			{"profile": {"name": "Bruno"}, "user_id": "BR.222"}],
		"messages": [
			{"id": "wamid.B", "from_user_id": "BR.222", "type": "text", "text": {"body": "oi"}},
			{"id": "wamid.A", "from_user_id": "BR.111", "type": "text", "text": {"body": "olá"}}]}`)

	require.Len(t, published, 2)
	assert.Equal(t, map[string]string{
		"sender_id": "BR.222", "wa_user_id": "BR.222", "sender_name": "Bruno",
	}, published[0].Metadata)
	assert.Equal(t, map[string]string{
		"sender_id": "BR.111", "wa_user_id": "BR.111", "sender_name": "Ana", "wa_username": "ana.silva",
	}, published[1].Metadata)
}

func TestProcessWhatsAppMessage_PhoneStaysAsSenderWhenItComes(t *testing.T) {
	published := publicaOficial(t, `{
		"contacts": [{"profile": {"name": "Ana"}, "wa_id": "5511999990000", "user_id": "BR.111"}],
		"messages": [{"id": "wamid.A", "from": "5511999990000", "from_user_id": "BR.111",
			"type": "text", "text": {"body": "oi"}}]}`)

	require.Len(t, published, 1)
	assert.Equal(t, map[string]string{
		"phone": "5511999990000", "sender_id": "5511999990000", "wa_user_id": "BR.111", "sender_name": "Ana",
	}, published[0].Metadata)
}

func TestProcessWhatsAppMessage_ChangedUserIDCarriesThePreviousOne(t *testing.T) {
	published := publicaOficial(t, `{"messages": [{"id": "wamid.S", "type": "system", "system": {
		"body": "Ana trocou de id", "type": "user_changed_user_id",
		"user_id": "BR.333", "previous_user_id": "BR.111"}}]}`)

	require.Len(t, published, 1)
	assert.Equal(t, "Ana trocou de id", published[0].Content)
	assert.Equal(t, "BR.333", published[0].Metadata["sender_id"])
	assert.Equal(t, "BR.111", published[0].Metadata["wa_previous_user_id"])
}

// No aviso de troca de número, from é o número antigo: vale para achar o contato,
// nunca como endereço de resposta.
func TestProcessWhatsAppMessage_ChangedNumberPublishesTheNewOne(t *testing.T) {
	published := publicaOficial(t, `{"messages": [
		{"id": "wamid.S1", "from": "5511999990000", "type": "system", "system": {
			"body": "trocou", "type": "user_changed_number", "wa_id": "5511988880000",
			"user_id": "BR.333", "previous_user_id": "BR.111"}},
		{"id": "wamid.S2", "from": "5511999990000", "type": "system", "system": {
			"body": "trocou", "type": "user_changed_number", "user_id": "BR.333"}},
		{"id": "wamid.S3", "from": "5511999990000", "type": "system", "system": {
			"body": "trocou", "type": "user_changed_number", "wa_id": "5511988880000"}}]}`)

	require.Len(t, published, 3)
	assert.Equal(t, "5511988880000", published[2].Metadata["sender_id"])
	assert.Equal(t, "5511988880000", published[0].Metadata["phone"])
	assert.Equal(t, "5511988880000", published[0].Metadata["sender_id"])
	assert.Equal(t, "5511999990000", published[0].Metadata["wa_previous_phone"])
	assert.NotContains(t, published[1].Metadata, "phone")
	assert.Equal(t, "BR.333", published[1].Metadata["sender_id"])
}
