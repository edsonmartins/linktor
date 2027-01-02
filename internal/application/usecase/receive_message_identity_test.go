package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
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

const (
	anaPhone  = "5511999990000"
	anaUserID = "BR.13491208655302741918"
	anaNewID  = "BR.99887766554433221100"
)

func TestReceiveMessage_WhatsAppUserIDIdentifiesWhoHasNoPhone(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()
	ana := map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID}
	bruno := map[string]string{"sender_id": "BR.222", "wa_user_id": "BR.222"}

	first, err := f.uc.Execute(ctx, officialInbound("wamid.A1", "Ana", ana))
	require.NoError(t, err)
	other, err := f.uc.Execute(ctx, officialInbound("wamid.B1", "Bruno", bruno))
	require.NoError(t, err)
	again, err := f.uc.Execute(ctx, officialInbound("wamid.A2", "Ana", ana))
	require.NoError(t, err)

	assert.Equal(t, first.Contact.ID, again.Contact.ID)
	assert.Equal(t, first.Conversation.ID, again.Conversation.ID)
	assert.NotEqual(t, first.Contact.ID, other.Contact.ID)
	assert.Empty(t, first.Contact.Phone, "o BSUID não é telefone")
	assert.Equal(t, anaUserID, first.Contact.GetIdentityByChannel(officialType).Identifier)
}

func TestReceiveMessage_PhoneThatShowsUpLaterJoinsTheSameContact(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()

	first, err := f.uc.Execute(ctx, officialInbound("wamid.1", "Ana",
		map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID}))
	require.NoError(t, err)
	withPhone, err := f.uc.Execute(ctx, officialInbound("wamid.2", "Ana",
		map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID}))
	require.NoError(t, err)

	assert.Equal(t, first.Contact.ID, withPhone.Contact.ID)
	assert.Equal(t, first.Conversation.ID, withPhone.Conversation.ID)
	assert.Equal(t, anaPhone, withPhone.Contact.Phone)
	assert.Equal(t, anaPhone, withPhone.Contact.GetIdentityByChannel(officialType).Identifier)
}

func TestReceiveMessage_KnownPhoneIsRecognizedAfterItDisappears(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()

	known, err := f.uc.Execute(ctx, officialInbound("wamid.1", "Ana",
		map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID}))
	require.NoError(t, err)
	hidden, err := f.uc.Execute(ctx, officialInbound("wamid.2", "Ana",
		map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID}))
	require.NoError(t, err)

	assert.Equal(t, known.Contact.ID, hidden.Contact.ID)
	assert.Equal(t, known.Conversation.ID, hidden.Conversation.ID)
	assert.Len(t, f.contactRepo.Contacts, 1)
	assert.Equal(t, anaPhone, hidden.Contact.GetIdentityByChannel(officialType).Identifier)
}

func TestReceiveMessage_ChangedUserIDStaysOnTheSameContact(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()

	first, err := f.uc.Execute(ctx, officialInbound("wamid.1", "Ana",
		map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID}))
	require.NoError(t, err)
	_, err = f.uc.Execute(ctx, officialInbound("wamid.2", "", map[string]string{
		"sender_id": anaNewID, "wa_user_id": anaNewID, "wa_previous_user_id": anaUserID}))
	require.NoError(t, err)
	after, err := f.uc.Execute(ctx, officialInbound("wamid.3", "Ana",
		map[string]string{"sender_id": anaNewID, "wa_user_id": anaNewID}))
	require.NoError(t, err)

	assert.Equal(t, first.Contact.ID, after.Contact.ID)
	assert.Equal(t, anaNewID, after.Contact.GetIdentityByChannel(officialType).Identifier)
}

// Telefone e BSUID que já estão em contatos diferentes não são unidos sozinhos: vale
// o do BSUID, que não muda de dono.
func TestReceiveMessage_TwoExistingContactsAreNotMerged(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()

	byPhone, err := f.uc.Execute(ctx, officialInbound("wamid.1", "Ana",
		map[string]string{"phone": anaPhone, "sender_id": anaPhone}))
	require.NoError(t, err)
	byUserID, err := f.uc.Execute(ctx, officialInbound("wamid.2", "Ana",
		map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID}))
	require.NoError(t, err)
	both, err := f.uc.Execute(ctx, officialInbound("wamid.3", "Ana",
		map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID}))
	require.NoError(t, err)

	assert.Equal(t, byUserID.Contact.ID, both.Contact.ID)
	assert.NotEqual(t, byPhone.Contact.ID, both.Contact.ID)
	assert.Len(t, f.contactRepo.Contacts, 2)
	assert.Len(t, byUserID.Contact.Identities, 1)
}

func TestReceiveMessage_EventDeclaresTheWhatsAppUserID(t *testing.T) {
	f := officialFixture()
	_, err := f.uc.Execute(context.Background(), officialInbound("wamid.1", "Ana",
		map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID, "wa_username": "ana.silva"}))
	require.NoError(t, err)

	require.Len(t, f.messageRepo.OutboxEvents, 1)
	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(f.messageRepo.OutboxEvents[0].Payload, &payload))
	assert.Equal(t, anaUserID, payload["sender_id"])
	assert.Equal(t, anaUserID, payload["wa_user_id"])
	assert.Equal(t, "ana.silva", payload["wa_username"])
}

// O webhook genérico repassa a metadata de quem chama: fora do canal oficial,
// wa_user_id não identifica ninguém e não leva ao contato de outra pessoa.
func TestReceiveMessage_UserIDIsIgnoredOutsideTheOfficialChannel(t *testing.T) {
	ctx := context.Background()
	f := newReceiveMessageFixture()
	f.channelRepo.Channels["ch-1"] = makeChannel("ch-1", "tenant-1")
	inbound := func(externalID string, metadata map[string]string) *nats.InboundMessage {
		msg := officialInbound(externalID, "", metadata)
		msg.ChannelType = string(entity.ChannelTypeWhatsApp)
		return msg
	}

	ana, err := f.uc.Execute(ctx, inbound("m1", map[string]string{"sender_id": "ana"}))
	require.NoError(t, err)
	bruno, err := f.uc.Execute(ctx, inbound("m2", map[string]string{
		"sender_id": "bruno", "wa_user_id": "ana", "wa_previous_user_id": "ana"}))
	require.NoError(t, err)

	assert.NotEqual(t, ana.Contact.ID, bruno.Contact.ID)
	assert.Len(t, bruno.Contact.Identities, 1)
	require.Len(t, f.messageRepo.OutboxEvents, 2)
	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(f.messageRepo.OutboxEvents[1].Payload, &payload))
	assert.Empty(t, payload["wa_user_id"])
}

// failingLinkRepo recusa ligar identidade nova a contato que já existe.
type failingLinkRepo struct {
	*testutil.MockContactRepository
}

func (failingLinkRepo) CreateIdentityIfAbsent(context.Context, *entity.ContactIdentity) (bool, error) {
	return false, errors.New("banco fora")
}

func TestReceiveMessage_FailureToLinkTheUserIDDoesNotBlockTheMessage(t *testing.T) {
	f := officialFixture()
	uc := NewReceiveMessageUseCase(f.messageRepo, f.conversationRepo, f.channelRepo,
		failingLinkRepo{f.contactRepo}, f.producer, f.normalizer)

	out, err := uc.Execute(context.Background(), officialInbound("wamid.1", "Ana",
		map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID}))

	require.NoError(t, err)
	assert.Equal(t, anaPhone, out.Contact.Phone)
	assert.Len(t, f.messageRepo.Messages, 1)
}

func TestReceiveMessage_UserIDIsLinkedToTheContactFoundByPhone(t *testing.T) {
	ctx := context.Background()
	f := officialFixture()
	require.NoError(t, f.contactRepo.Create(ctx,
		&entity.Contact{ID: "c-phone", TenantID: "tenant-1", Phone: anaPhone}))

	_, err := f.uc.Execute(ctx, officialInbound("wamid.1", "Ana",
		map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID}))
	require.NoError(t, err)
	hidden, err := f.uc.Execute(ctx, officialInbound("wamid.2", "Ana",
		map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID}))
	require.NoError(t, err)

	assert.Equal(t, "c-phone", hidden.Contact.ID)
}

const (
	anaNewPhone = "5511988880000"
	brunoUserID = "BR.55555555555555555555"
)

// replyTo devolve o endereço para onde sai a resposta do atendente.
func replyTo(t *testing.T, f *receiveMessageFixture, out *ReceiveMessageOutput) string {
	t.Helper()
	send := NewSendMessageUseCase(f.messageRepo, f.conversationRepo, f.channelRepo, f.contactRepo, f.producer)
	before := len(f.producer.OutboundMessages)
	_, err := send.Execute(context.Background(), &SendMessageInput{
		TenantID: "tenant-1", ConversationID: out.Conversation.ID,
		SenderType: entity.SenderTypeUser, SenderID: "user-1", ContentType: "text", Content: "oi"})
	require.NoError(t, err)
	require.Len(t, f.producer.OutboundMessages, before+1)
	return f.producer.OutboundMessages[before].RecipientID
}

// receive entrega a mensagem com horário crescente, para a última ser a última.
func receive(t *testing.T, f *receiveMessageFixture, externalID, name string, metadata map[string]string) *ReceiveMessageOutput {
	t.Helper()
	inbound := officialInbound(externalID, name, metadata)
	inbound.Timestamp = time.Now()
	out, err := f.uc.Execute(context.Background(), inbound)
	require.NoError(t, err)
	time.Sleep(time.Millisecond)
	return out
}

// Ana troca de número e o antigo passa para Bruno: ele não entra na conversa
// dela, e cada um recebe a própria resposta.
func TestReceiveMessage_RecycledPhoneDoesNotReachThePreviousOwner(t *testing.T) {
	f := officialFixture()
	ana := receive(t, f, "wamid.1", "Ana", map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID})
	receive(t, f, "wamid.2", "", map[string]string{"phone": anaNewPhone, "sender_id": anaNewPhone,
		"wa_user_id": anaNewID, "wa_previous_user_id": anaUserID, "wa_previous_phone": anaPhone})
	anaAgain := receive(t, f, "wamid.3", "Ana", map[string]string{"phone": anaNewPhone, "sender_id": anaNewPhone, "wa_user_id": anaNewID})
	bruno := receive(t, f, "wamid.4", "Bruno", map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": brunoUserID})
	brunoAgain := receive(t, f, "wamid.5", "Bruno", map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": brunoUserID})

	assert.Equal(t, ana.Contact.ID, anaAgain.Contact.ID)
	assert.NotEqual(t, ana.Contact.ID, bruno.Contact.ID)
	assert.NotEqual(t, ana.Conversation.ID, bruno.Conversation.ID)
	assert.Equal(t, bruno.Contact.ID, brunoAgain.Contact.ID)
	assert.Empty(t, brunoAgain.Contact.Phone, "o número ainda leva ao contato da Ana")
	assert.Equal(t, brunoUserID, replyTo(t, f, bruno), "número disputado: responde pelo BSUID")
	assert.Equal(t, anaNewPhone, replyTo(t, f, anaAgain))

	hidden := receive(t, f, "wamid.6", "Bruno", map[string]string{"sender_id": brunoUserID, "wa_user_id": brunoUserID})
	assert.Equal(t, bruno.Contact.ID, hidden.Contact.ID)
	assert.Equal(t, brunoUserID, replyTo(t, f, hidden))
}

// Quem troca de número e esconde o telefone não é respondido no número antigo,
// nem depois que as mensagens foram apagadas pela retenção.
func TestReceiveMessage_NumberChangeWithHiddenPhoneLeavesTheOldNumber(t *testing.T) {
	f := officialFixture()
	first := receive(t, f, "wamid.1", "Ana", map[string]string{"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": anaUserID})
	notice := receive(t, f, "wamid.2", "", map[string]string{"sender_id": anaNewID,
		"wa_user_id": anaNewID, "wa_previous_user_id": anaUserID, "wa_previous_phone": anaPhone})

	assert.Equal(t, first.Contact.ID, notice.Contact.ID)
	assert.Equal(t, anaNewID, replyTo(t, f, notice))

	f.messageRepo.Messages = map[string]*entity.Message{}
	assert.Equal(t, anaNewID, replyTo(t, f, notice))
}

// Sem BSUID anterior, o telefone anterior do aviso leva ao contato que ainda não
// tem BSUID nenhum, e não ao de quem tem outro.
func TestReceiveMessage_PreviousPhoneOnlyReachesAContactWithoutAnotherUserID(t *testing.T) {
	for name, known := range map[string]map[string]string{
		"sem BSUID":   {"phone": anaPhone, "sender_id": anaPhone},
		"outro BSUID": {"phone": anaPhone, "sender_id": anaPhone, "wa_user_id": brunoUserID},
	} {
		t.Run(name, func(t *testing.T) {
			f := officialFixture()
			before := receive(t, f, "wamid.1", "Ana", known)
			notice := receive(t, f, "wamid.2", "", map[string]string{"phone": anaNewPhone, "sender_id": anaNewPhone,
				"wa_user_id": anaNewID, "wa_previous_phone": anaPhone})
			assert.Equal(t, known["wa_user_id"] == "", before.Contact.ID == notice.Contact.ID)
		})
	}
}

// withPhone é a metadata de uma mensagem com telefone e BSUID; changedFrom a do
// aviso de troca.
func withPhone(phone, userID string) map[string]string {
	return map[string]string{"phone": phone, "sender_id": phone, "wa_user_id": userID}
}

func changedFrom(metadata map[string]string, phone, userID string) map[string]string {
	metadata["wa_previous_phone"], metadata["wa_previous_user_id"] = phone, userID
	return metadata
}

// A conversa de outro canal parou antes da troca de número: a resposta nela vai
// para o número novo, não para o antigo.
func TestReceiveMessage_OldConversationFollowsTheNumberChange(t *testing.T) {
	f := officialFixture()
	second := makeChannel("ch-2", "tenant-1")
	second.Type = entity.ChannelTypeWhatsAppOfficial
	f.channelRepo.Channels["ch-2"] = second
	inbound := officialInbound("wamid.1", "Ana", withPhone(anaPhone, anaUserID))
	inbound.ChannelID = "ch-2"
	old, err := f.uc.Execute(context.Background(), inbound)
	require.NoError(t, err)
	time.Sleep(time.Millisecond)

	receive(t, f, "wamid.2", "", changedFrom(withPhone(anaNewPhone, anaNewID), anaPhone, anaUserID))

	assert.Equal(t, anaNewPhone, replyTo(t, f, old))
}

// Sem aviso de troca: quando o número chega com outro BSUID, a conversa aberta de
// quem o tinha antes passa a ser respondida pelo BSUID.
func TestReceiveMessage_SharedPhoneIsNoLongerUsedToReply(t *testing.T) {
	f := officialFixture()
	ana := receive(t, f, "wamid.1", "Ana", withPhone(anaPhone, anaUserID))
	assert.Equal(t, anaPhone, replyTo(t, f, ana))
	// Bruno já era conhecido só pelo BSUID; o telefone aparece depois.
	bruno := receive(t, f, "wamid.2", "Bruno", map[string]string{"sender_id": brunoUserID, "wa_user_id": brunoUserID})
	again := receive(t, f, "wamid.3", "Bruno", withPhone(anaPhone, brunoUserID))

	assert.Equal(t, bruno.Contact.ID, again.Contact.ID)
	assert.Equal(t, anaUserID, replyTo(t, f, ana))
	assert.Equal(t, brunoUserID, replyTo(t, f, again))
}

// Ana passa a usar o número que era da Carla, contato antigo sem BSUID.
func TestReceiveMessage_NewNumberDoesNotLeadToItsOldOwner(t *testing.T) {
	for name, known := range map[string]bool{"Ana conhecida": true, "Ana desconhecida": false} {
		t.Run(name, func(t *testing.T) {
			f := officialFixture()
			carla := receive(t, f, "wamid.1", "Carla", map[string]string{"phone": anaNewPhone, "sender_id": anaNewPhone})
			if known {
				receive(t, f, "wamid.2", "Ana", withPhone(anaPhone, anaUserID))
			}
			notice := receive(t, f, "wamid.3", "", changedFrom(withPhone(anaNewPhone, anaNewID), anaPhone, anaUserID))
			assert.NotEqual(t, carla.Contact.ID, notice.Contact.ID)
			if known {
				after := receive(t, f, "wamid.4", "Ana", withPhone(anaNewPhone, anaNewID))
				assert.Equal(t, notice.Contact.ID, after.Contact.ID)
				assert.Equal(t, anaNewID, replyTo(t, f, after))
			}
			after := receive(t, f, "wamid.5", "Ana", withPhone(anaNewPhone, anaNewID))
			assert.Equal(t, notice.Contact.ID, after.Contact.ID)
			assert.Empty(t, replyTo(t, f, carla), "não há endereço seguro para a Carla")

			// Uma terceira pessoa no mesmo número também não entra no da Carla.
			bruno := receive(t, f, "wamid.6", "Bruno", withPhone(anaNewPhone, brunoUserID))
			assert.NotEqual(t, carla.Contact.ID, bruno.Contact.ID)
			assert.NotEqual(t, after.Contact.ID, bruno.Contact.ID)
		})
	}
}

// Conta sem BSUID habilitado: o aviso traz só o número novo.
func TestReceiveMessage_NumberChangeWithoutUserIDAnswersTheNewNumber(t *testing.T) {
	f := officialFixture()
	ana := receive(t, f, "wamid.1", "Ana", map[string]string{"phone": anaPhone, "sender_id": anaPhone})
	notice := receive(t, f, "wamid.2", "", map[string]string{
		"phone": anaNewPhone, "sender_id": anaNewPhone, "wa_previous_phone": anaPhone})

	assert.Equal(t, ana.Contact.ID, notice.Contact.ID)
	assert.Equal(t, anaNewPhone, replyTo(t, f, notice))

	// A conversa que parou antes do aviso também segue o número novo.
	f.messageRepo.Messages = map[string]*entity.Message{ana.Message.ID: ana.Message}
	assert.Equal(t, anaNewPhone, replyTo(t, f, ana))
}

// Quem perde a corrida pelo telefone para outro BSUID não entra no contato dele.
func TestReceiveMessage_LostRaceForThePhoneKeepsPeopleApart(t *testing.T) {
	f := officialFixture()
	f.contactRepo.CreateIdentityHook = func() {
		f.contactRepo.CreateIdentityHook = nil
		ana := &entity.Contact{ID: "ana", TenantID: "tenant-1", Phone: anaPhone}
		require.NoError(t, f.contactRepo.Create(context.Background(), ana))
		for _, id := range []string{anaPhone, anaUserID} {
			require.NoError(t, f.contactRepo.AddIdentity(context.Background(), &entity.ContactIdentity{
				ContactID: "ana", TenantID: "tenant-1", ChannelType: officialType, Identifier: id}))
		}
	}
	bruno := receive(t, f, "wamid.1", "Bruno", withPhone(anaPhone, brunoUserID))

	assert.NotEqual(t, "ana", bruno.Contact.ID)
	assert.Empty(t, bruno.Contact.Phone)
	assert.Equal(t, brunoUserID, replyTo(t, f, bruno))
}

// unreadableIdentitiesRepo não consegue dizer de quem é o contato.
type unreadableIdentitiesRepo struct {
	*testutil.MockContactRepository
}

func (unreadableIdentitiesRepo) FindIdentitiesByContact(context.Context, string) ([]*entity.ContactIdentity, error) {
	return nil, errors.New("banco fora")
}

func TestReceiveMessage_UnknownOwnerOfThePhoneIsTreatedAsSomeoneElse(t *testing.T) {
	f := officialFixture()
	ana := receive(t, f, "wamid.1", "Ana", withPhone(anaPhone, anaUserID))
	uc := NewReceiveMessageUseCase(f.messageRepo, f.conversationRepo, f.channelRepo,
		unreadableIdentitiesRepo{f.contactRepo}, f.producer, f.normalizer)

	bruno, err := uc.Execute(context.Background(), officialInbound("wamid.2", "Bruno", withPhone(anaPhone, brunoUserID)))

	require.NoError(t, err)
	assert.NotEqual(t, ana.Contact.ID, bruno.Contact.ID)
}

// Ana tem um contato antigo pelo telefone e outro pelo BSUID. Quem herda o número
// não entra em nenhum dos dois, com ou sem aviso de troca.
func TestReceiveMessage_NextOwnerStaysOutOfBothContacts(t *testing.T) {
	for name, notice := range map[string]bool{"com aviso": true, "sem aviso": false} {
		t.Run(name, func(t *testing.T) {
			f := officialFixture()
			byPhone := receive(t, f, "wamid.1", "Ana", map[string]string{"phone": anaPhone, "sender_id": anaPhone})
			byUserID := receive(t, f, "wamid.2", "Ana", map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID})
			receive(t, f, "wamid.3", "Ana", withPhone(anaPhone, anaUserID))
			if notice {
				receive(t, f, "wamid.4", "", changedFrom(withPhone(anaNewPhone, anaNewID), anaPhone, anaUserID))
			}
			bruno := receive(t, f, "wamid.5", "Bruno", withPhone(anaPhone, brunoUserID))

			assert.NotEqual(t, byPhone.Contact.ID, bruno.Contact.ID)
			assert.NotEqual(t, byUserID.Contact.ID, bruno.Contact.ID)
			assert.NotEqual(t, anaPhone, replyTo(t, f, byPhone))
		})
	}
}

// Duas trocas seguidas: a conversa em que a última mensagem é o primeiro aviso não
// responde ao número do meio.
func TestReceiveMessage_SecondNumberChangeSkipsTheMiddleNumber(t *testing.T) {
	const lastPhone, lastID = "5511977770000", "BR.77777777777777777777"
	f := officialFixture()
	first := receive(t, f, "wamid.1", "Ana", withPhone(anaPhone, anaUserID))
	receive(t, f, "wamid.2", "", changedFrom(withPhone(anaNewPhone, anaNewID), anaPhone, anaUserID))
	f.conversationRepo.Conversations[first.Conversation.ID].Status = entity.ConversationStatusResolved
	second := receive(t, f, "wamid.3", "", changedFrom(withPhone(lastPhone, lastID), anaNewPhone, anaNewID))

	require.NotEqual(t, first.Conversation.ID, second.Conversation.ID)
	assert.Equal(t, first.Contact.ID, second.Contact.ID)
	assert.Equal(t, lastPhone, replyTo(t, f, first))
}

// Bruno, pessoa nova, chega pelo número da Ana: a conversa dela passa ao BSUID.
func TestReceiveMessage_NewPersonOnAKnownPhoneMarksIt(t *testing.T) {
	f := officialFixture()
	ana := receive(t, f, "wamid.1", "Ana", withPhone(anaPhone, anaUserID))
	receive(t, f, "wamid.2", "Bruno", withPhone(anaPhone, brunoUserID))
	assert.Equal(t, anaUserID, replyTo(t, f, ana))
}

// onlyPhone é a metadata de uma conta sem BSUID habilitado.
func onlyPhone(phone string) map[string]string {
	return map[string]string{"phone": phone, "sender_id": phone}
}

// numberChange é o aviso de troca de uma conta sem BSUID habilitado.
func numberChange(from, to string) map[string]string {
	metadata := onlyPhone(to)
	metadata["wa_previous_phone"] = from
	return metadata
}

const thirdPhone = "5511977770000"

// Sem BSUID, quem escreve por um telefone em disputa depois da disputa é respondido
// nele; quem parou antes, não.
func TestReceiveMessage_WithoutUserIDWhoWritesLaterIsAnswered(t *testing.T) {
	t.Run("volta ao número antigo", func(t *testing.T) {
		f := officialFixture()
		receive(t, f, "wamid.1", "Ana", onlyPhone(anaPhone))
		receive(t, f, "wamid.2", "", numberChange(anaPhone, anaNewPhone))
		back := receive(t, f, "wamid.3", "", numberChange(anaNewPhone, anaPhone))
		assert.Equal(t, anaPhone, replyTo(t, f, back))
		assert.Equal(t, anaPhone, replyTo(t, f, receive(t, f, "wamid.4", "Ana", onlyPhone(anaPhone))))
	})
	t.Run("herda o número", func(t *testing.T) {
		f := officialFixture()
		receive(t, f, "wamid.1", "Ana", onlyPhone(anaPhone))
		receive(t, f, "wamid.2", "", numberChange(anaPhone, anaNewPhone))
		assert.Equal(t, anaPhone, replyTo(t, f, receive(t, f, "wamid.3", "Bruno", onlyPhone(anaPhone))))
	})
	t.Run("passa a um número de contato antigo", func(t *testing.T) {
		f := officialFixture()
		carla := receive(t, f, "wamid.1", "Carla", onlyPhone(anaNewPhone))
		receive(t, f, "wamid.2", "Ana", onlyPhone(anaPhone))
		receive(t, f, "wamid.3", "", numberChange(anaPhone, anaNewPhone))
		assert.Empty(t, replyTo(t, f, carla))
		assert.Equal(t, anaNewPhone, replyTo(t, f, receive(t, f, "wamid.4", "Ana", onlyPhone(anaNewPhone))))
	})
}

// O número da Ana já está em disputa: o aviso de quem o herdou não liga o número
// novo dele ao contato dela.
func TestReceiveMessage_NoticeWithoutUserIDDoesNotTrustASharedPhone(t *testing.T) {
	t.Run("conta sem BSUID", func(t *testing.T) {
		f := officialFixture()
		second := makeChannel("ch-2", "tenant-1")
		second.Type = entity.ChannelTypeWhatsAppOfficial
		f.channelRepo.Channels["ch-2"] = second
		inbound := officialInbound("wamid.1", "Ana", onlyPhone(anaPhone))
		inbound.ChannelID = "ch-2"
		ana, err := f.uc.Execute(context.Background(), inbound)
		require.NoError(t, err)
		time.Sleep(time.Millisecond)
		receive(t, f, "wamid.2", "", numberChange(anaPhone, anaNewPhone))
		bruno := receive(t, f, "wamid.3", "", numberChange(anaPhone, thirdPhone))

		assert.NotEqual(t, ana.Contact.ID, bruno.Contact.ID)
		assert.Equal(t, anaNewPhone, replyTo(t, f, ana))
	})
	t.Run("contato com BSUID", func(t *testing.T) {
		f := officialFixture()
		ana := receive(t, f, "wamid.1", "Ana", withPhone(anaPhone, anaUserID))
		notice := receive(t, f, "wamid.2", "", numberChange(anaPhone, thirdPhone))

		assert.NotEqual(t, ana.Contact.ID, notice.Contact.ID)
		assert.Equal(t, anaUserID, replyTo(t, f, ana), "o aviso diz que o número foi deixado")
	})
}

// O número que o aviso diz que a pessoa deixou entra em disputa mesmo quando é do
// contato antigo dela, e quem o herda não entra nele.
func TestReceiveMessage_NumberLeftBehindIsNotTrustedAgain(t *testing.T) {
	f := officialFixture()
	legacy := receive(t, f, "wamid.1", "Ana", onlyPhone(anaPhone))
	receive(t, f, "wamid.2", "Ana", map[string]string{"sender_id": anaUserID, "wa_user_id": anaUserID})
	receive(t, f, "wamid.3", "", changedFrom(withPhone(anaNewPhone, anaNewID), anaPhone, anaUserID))
	bruno := receive(t, f, "wamid.4", "Bruno", withPhone(anaPhone, brunoUserID))

	assert.NotEqual(t, legacy.Contact.ID, bruno.Contact.ID)
	assert.Empty(t, replyTo(t, f, legacy))
}

// Só o BSUID mudou: o telefone é o mesmo e continua valendo.
func TestReceiveMessage_ChangeThatKeepsThePhoneKeepsReplyingToIt(t *testing.T) {
	f := officialFixture()
	receive(t, f, "wamid.1", "Ana", withPhone(anaPhone, anaUserID))
	notice := receive(t, f, "wamid.2", "", changedFrom(withPhone(anaPhone, anaNewID), anaPhone, anaUserID))
	assert.Equal(t, anaPhone, replyTo(t, f, notice))
}

// O aviso sem BSUID cai no contato que já tinha o número novo. A dona antiga, parada
// em outra conversa, não pode mais ser respondida nele; quem trocou, sim.
func TestReceiveMessage_NoticeWithoutUserIDDisputesTheNewNumber(t *testing.T) {
	for name, tc := range map[string]struct {
		carla  map[string]string
		before map[string]string // aviso que já pôs o número antigo em disputa
		want   string
	}{
		"número antigo desconhecido": {carla: onlyPhone(thirdPhone)},
		"número antigo em disputa":   {carla: onlyPhone(thirdPhone), before: numberChange(anaPhone, anaNewPhone)},
		"dona antiga com BSUID":      {carla: withPhone(thirdPhone, anaUserID), want: anaUserID},
	} {
		t.Run(name, func(t *testing.T) {
			f := officialFixture()
			second := makeChannel("ch-2", "tenant-1")
			second.Type = entity.ChannelTypeWhatsAppOfficial
			f.channelRepo.Channels["ch-2"] = second
			inbound := officialInbound("wamid.1", "Carla", tc.carla)
			inbound.ChannelID, inbound.Timestamp = "ch-2", time.Now()
			carla, err := f.uc.Execute(context.Background(), inbound)
			require.NoError(t, err)
			time.Sleep(time.Millisecond)
			if tc.before != nil {
				receive(t, f, "wamid.2", "Ana", onlyPhone(anaPhone))
				receive(t, f, "wamid.3", "", tc.before)
			}
			notice := receive(t, f, "wamid.4", "", numberChange(anaPhone, thirdPhone))

			assert.Equal(t, tc.want, replyTo(t, f, carla))
			if tc.want == "" {
				assert.Equal(t, thirdPhone, replyTo(t, f, notice))
			}
		})
	}
}

// A mesma troca avisada em dois canais é da mesma pessoa: o número novo continua
// dela e é por ele que as duas conversas respondem.
func TestReceiveMessage_RepeatedNumberChangeIsTheSamePerson(t *testing.T) {
	f := officialFixture()
	second := makeChannel("ch-2", "tenant-1")
	second.Type = entity.ChannelTypeWhatsAppOfficial
	f.channelRepo.Channels["ch-2"] = second
	ana := receive(t, f, "wamid.1", "Ana", onlyPhone(anaPhone))
	receive(t, f, "wamid.2", "", numberChange(anaPhone, anaNewPhone))
	inbound := officialInbound("wamid.3", "", numberChange(anaPhone, anaNewPhone))
	inbound.ChannelID, inbound.Timestamp = "ch-2", time.Now()
	repeated, err := f.uc.Execute(context.Background(), inbound)
	require.NoError(t, err)

	assert.Equal(t, ana.Contact.ID, repeated.Contact.ID)
	assert.Equal(t, anaNewPhone, replyTo(t, f, ana))
	assert.Equal(t, anaNewPhone, replyTo(t, f, repeated))
}
