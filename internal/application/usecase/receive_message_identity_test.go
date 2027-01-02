package usecase

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
)

const officialType = string(entity.ChannelTypeWhatsAppOfficial)

// officialFixture monta um canal oficial ativo, que é onde o telefone pode faltar.
func officialFixture() *receiveMessageFixture {
	f := newReceiveMessageFixture()
	channel := makeChannel("ch-1", "tenant-1")
	channel.Type = entity.ChannelTypeWhatsAppOfficial
	f.channelRepo.Channels[channel.ID] = channel
	return f
}

// officialInbound monta a mensagem com a metadata que o webhook oficial publica.
func officialInbound(externalID, name string, metadata map[string]string) *nats.InboundMessage {
	inbound := makeInbound("ch-1", "tenant-1")
	inbound.ID = "inbound-" + externalID
	inbound.ChannelType = officialType
	inbound.ExternalID = externalID
	inbound.Metadata = map[string]string{"sender_name": name}
	for k, v := range metadata {
		inbound.Metadata[k] = v
	}
	return inbound
}

// assertNoEmptyIdentity falha se algum contato guardou uma chave vazia.
func assertNoEmptyIdentity(t *testing.T, f *receiveMessageFixture) {
	t.Helper()
	for _, contact := range f.contactRepo.Contacts {
		for _, identity := range contact.Identities {
			assert.NotEmpty(t, identity.Identifier)
		}
	}
}

// Duas pessoas que chegam sem telefone não podem cair no mesmo contato: a
// segunda veria, e responderia, a conversa da primeira.
func TestReceiveMessage_TwoSendersWithoutPhoneNeverShareAContact(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()
	semTelefone := map[string]string{"phone": "", "sender_id": ""}

	first, err := f.uc.Execute(ctx, officialInbound("wamid.A", "Ana", semTelefone))
	require.NoError(t, err)
	second, err := f.uc.Execute(ctx, officialInbound("wamid.B", "Bruno", semTelefone))
	require.NoError(t, err)

	assert.NotEqual(t, first.Contact.ID, second.Contact.ID)
	assert.NotEqual(t, first.Conversation.ID, second.Conversation.ID)
	assert.Len(t, f.messageRepo.Messages, 2, "nenhuma mensagem se perde")
	assertNoEmptyIdentity(t, f)
}

// Telefone só com espaço também é falta de telefone: gravado no contato, ele
// juntava a pessoa seguinte pela busca por telefone.
func TestReceiveMessage_BlankPhoneNeverJoinsTwoSenders(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()
	emBranco := map[string]string{"phone": " ", "sender_id": ""}

	first, err := f.uc.Execute(ctx, officialInbound("wamid.A", "Ana", emBranco))
	require.NoError(t, err)
	second, err := f.uc.Execute(ctx, officialInbound("wamid.B", "Bruno", emBranco))
	require.NoError(t, err)

	assert.NotEqual(t, first.Contact.ID, second.Contact.ID)
	assert.NotEqual(t, first.Conversation.ID, second.Conversation.ID)
	assert.Empty(t, first.Contact.Phone)
}

func TestReceiveMessage_WithoutAnyIdentifierIsRejected(t *testing.T) {
	f := officialFixture()
	inbound := officialInbound("", "Ana", map[string]string{"phone": " ", "sender_id": ""})
	inbound.ID = ""

	_, err := f.uc.Execute(context.Background(), inbound)

	require.Error(t, err)
	assert.Empty(t, f.contactRepo.Contacts)
}
