package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
)

// Só o WhatsApp oficial responde ao endereço da última mensagem; nos outros
// canais continua valendo a identidade do contato.
func TestReplyRecipient(t *testing.T) {
	for channelType, want := range map[string]string{
		string(entity.ChannelTypeWhatsAppOfficial): "BR.111",
		string(entity.ChannelTypeWhatsApp):         "5511999990000",
	} {
		messages := testutil.NewMockMessageRepository()
		contact := &entity.Contact{Identities: []*entity.ContactIdentity{
			{ChannelType: channelType, Identifier: "5511999990000"}}}
		recipient := func() string {
			return ReplyRecipient(context.Background(), messages, contact, channelType, "conv-1")
		}
		assert.Equal(t, "5511999990000", recipient(), "sem mensagem guardada")

		now := time.Now()
		for id, message := range map[string]*entity.Message{
			"antiga":   {SenderType: entity.SenderTypeContact, CreatedAt: now.Add(-time.Hour), Metadata: map[string]string{"sender_id": "BR.000"}},
			"última":   {SenderType: entity.SenderTypeContact, CreatedAt: now, Metadata: map[string]string{"sender_id": "BR.111"}},
			"resposta": {SenderType: entity.SenderTypeUser, CreatedAt: now.Add(time.Minute), Metadata: map[string]string{"sender_id": "BR.999"}},
		} {
			message.ID, message.ConversationID = id, "conv-1"
			messages.Messages[id] = message
		}
		assert.Equal(t, want, recipient(), channelType)
	}
}

// Envio e reação usam a mesma escolha: respondem ao BSUID da última mensagem, e
// não ao telefone do contato.
func TestMessageService_RepliesToTheLastAddress(t *testing.T) {
	ctx := context.Background()
	official := string(entity.ChannelTypeWhatsAppOfficial)
	messages := testutil.NewMockMessageRepository()
	conversations := testutil.NewMockConversationRepository()
	channels := testutil.NewMockChannelRepository()
	contacts := testutil.NewMockContactRepository()
	producer := testutil.NewMockProducer()
	svc := NewMessageService(messages, conversations, channels, contacts, producer, activeTenants("t1"))

	contacts.Contacts["c1"] = &entity.Contact{ID: "c1", TenantID: "t1", Phone: "5511999990000"}
	contacts.Identities["c1"] = []*entity.ContactIdentity{
		{ContactID: "c1", ChannelType: official, Identifier: "5511999990000", CreatedAt: time.Now()},
		{ContactID: "c1", ChannelType: official, Identifier: "BR.111", CreatedAt: time.Now().Add(-time.Hour)}}
	channels.Channels["ch"] = &entity.Channel{ID: "ch", TenantID: "t1", Type: entity.ChannelTypeWhatsAppOfficial, Enabled: true, ConnectionStatus: entity.ConnectionStatusConnected}
	conversations.Conversations["conv"] = &entity.Conversation{ID: "conv", TenantID: "t1", ContactID: "c1", ChannelID: "ch", Status: entity.ConversationStatusOpen}
	messages.Messages["m1"] = &entity.Message{ID: "m1", ConversationID: "conv", SenderType: entity.SenderTypeContact,
		ExternalID: "wamid.1", CreatedAt: time.Now(), Metadata: map[string]string{"sender_id": "BR.111", "wa_user_id": "BR.111"}}

	_, err := svc.Send(ctx, &SendMessageInput{ConversationID: "conv", SenderType: "user", ContentType: "text", Content: "oi"})
	require.NoError(t, err)
	require.NoError(t, svc.SendReaction(ctx, "conv", "m1", "👍", "user-1"))

	require.Len(t, producer.OutboundMessages, 2)
	for _, out := range producer.OutboundMessages {
		assert.Equal(t, "BR.111", out.RecipientID, out.ContentType)
	}
}

// Telefone em disputa: com BSUID, a resposta sai por ele mesmo que a mensagem seja
// mais nova; sem BSUID, só vale para quem escreveu desde a disputa.
func TestReplyRecipient_SharedPhone(t *testing.T) {
	const phone = "5511999990000"
	official := string(entity.ChannelTypeWhatsAppOfficial)
	now := time.Now()
	for name, tc := range map[string]struct {
		mark   string
		userID string
		want   string
	}{
		"com BSUID, mensagem mais nova":   {entity.FormatPhoneSharedAt(now.Add(-time.Hour)), "BR.111", "BR.111"},
		"sem BSUID, mensagem mais nova":   {entity.FormatPhoneSharedAt(now.Add(-time.Hour)), "", phone},
		"sem BSUID, a própria mensagem":   {entity.FormatPhoneSharedAt(now), "", phone},
		"sem BSUID, mensagem mais antiga": {entity.FormatPhoneSharedAt(now.Add(time.Hour)), "", ""},
		"sem BSUID, data ilegível":        {"true", "", ""},
	} {
		messages := testutil.NewMockMessageRepository()
		messages.Messages["m1"] = &entity.Message{ID: "m1", ConversationID: "conv-1", SenderType: entity.SenderTypeContact,
			CreatedAt: now, Metadata: map[string]string{"sender_id": phone, "wa_user_id": tc.userID}}
		contact := &entity.Contact{Identities: []*entity.ContactIdentity{{ChannelType: official, Identifier: phone,
			CreatedAt: now.Add(-2 * time.Hour), Metadata: map[string]string{entity.PhoneSharedKey: tc.mark}}}}
		if tc.userID != "" {
			contact.Identities = append(contact.Identities, &entity.ContactIdentity{ChannelType: official, Identifier: tc.userID,
				CreatedAt: now.Add(-2 * time.Hour), Metadata: map[string]string{"phone": phone}})
		}
		assert.Equal(t, tc.want, ReplyRecipient(context.Background(), messages, contact, official, "conv-1"), name)
	}
}
