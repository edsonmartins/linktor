package usecase

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
)

// ReceiveMessageOutput represents the result of receiving a message
type ReceiveMessageOutput struct {
	Message      *entity.Message
	Conversation *entity.Conversation
	Contact      *entity.Contact
	IsNew        bool
	// Edited is set when the inbound was an edit applied to an existing
	// message rather than a new one.
	Edited bool
}

// ReceiveMessageUseCase handles receiving messages from channels
type ReceiveMessageUseCase struct {
	messageRepo      repository.MessageRepository
	conversationRepo repository.ConversationRepository
	channelRepo      repository.ChannelRepository
	contactRepo      repository.ContactRepository
	producer         nats.Publisher
	normalizer       *service.MessageNormalizer
	assignmentSvc    *service.AssignmentService // optional; auto-routes new conversations
}

// SetAssignmentService enables automatic conversation assignment. Optional so
// existing constructors and tests are unaffected.
func (uc *ReceiveMessageUseCase) SetAssignmentService(s *service.AssignmentService) {
	uc.assignmentSvc = s
}

// NewReceiveMessageUseCase creates a new receive message use case
func NewReceiveMessageUseCase(
	messageRepo repository.MessageRepository,
	conversationRepo repository.ConversationRepository,
	channelRepo repository.ChannelRepository,
	contactRepo repository.ContactRepository,
	producer nats.Publisher,
	normalizer *service.MessageNormalizer,
) *ReceiveMessageUseCase {
	return &ReceiveMessageUseCase{
		messageRepo:      messageRepo,
		conversationRepo: conversationRepo,
		channelRepo:      channelRepo,
		contactRepo:      contactRepo,
		producer:         producer,
		normalizer:       normalizer,
	}
}

// Execute processes an incoming message from a channel
func (uc *ReceiveMessageUseCase) Execute(ctx context.Context, inbound *nats.InboundMessage) (*ReceiveMessageOutput, error) {
	if inbound == nil {
		return nil, errors.Validation("inbound message is required")
	}
	if inbound.ChannelID == "" {
		return nil, errors.Validation("channel_id is required")
	}
	if inbound.Metadata == nil {
		inbound.Metadata = make(map[string]string)
	}

	// Get channel first and treat it as the source of truth for tenant/type.
	channel, err := uc.channelRepo.FindByID(ctx, inbound.ChannelID)
	if err != nil {
		return nil, err
	}
	if inbound.TenantID != "" && inbound.TenantID != channel.TenantID {
		return nil, errors.Forbidden("inbound message tenant does not match channel")
	}
	if inbound.ChannelType != "" && inbound.ChannelType != string(channel.Type) {
		return nil, errors.Validation("inbound message channel_type does not match channel")
	}
	if !channel.IsActive() {
		return nil, errors.New(errors.ErrCodeChannelDisconnected, "channel is not active")
	}
	inbound.TenantID = channel.TenantID
	inbound.ChannelType = string(channel.Type)

	// Fast-path duplicate check to skip the contact/conversation work for an
	// obvious redelivery. This is an optimization only — CreateWithOutboxEvent
	// below is the authoritative dedup (ON CONFLICT), and the original delivery's
	// outbox event is durably queued, so a duplicate needs no re-publish here.
	if inbound.ExternalID != "" {
		existing, err := uc.messageRepo.FindByExternalID(ctx, inbound.ExternalID)
		if err == nil && existing != nil {
			existingConversation, convErr := uc.conversationRepo.FindByID(ctx, existing.ConversationID)
			sameChannel := convErr == nil && existingConversation.ChannelID == channel.ID
			// Providers keep the original id on an edit, so it lands here instead
			// of as a new message: apply it to what we stored.
			if sameChannel && inbound.Metadata["edited"] == "true" {
				return uc.applyEdit(ctx, existing, existingConversation, inbound)
			}
			if convErr != nil || sameChannel {
				return nil, errors.New(errors.ErrCodeConflict, "message already exists")
			}
		}
	}

	// Normalize the inbound message
	normalized := uc.normalizer.NormalizeInbound(inbound)

	// Get or create contact
	contact, _, err := uc.getOrCreateContact(ctx, inbound)
	if err != nil {
		return nil, err
	}
	normalized.ContactID = contact.ID

	// Get or create conversation
	conversation, isNewConversation, err := uc.getOrCreateConversation(ctx, channel, contact.ID)
	if err != nil {
		return nil, err
	}
	normalized.ConversationID = conversation.ID

	// Create message entity
	message := uc.normalizer.ToEntity(normalized)
	message.ID = uuid.New().String()

	// Set attachment message IDs
	for _, att := range message.Attachments {
		att.MessageID = message.ID
	}

	// Persist the message and enqueue its "received" event in ONE transaction
	// (transactional outbox): the event is durably queued iff the message
	// committed, and the relay publishes it — no dual-write window, no silent
	// loss. A duplicate delivery is the ON CONFLICT no-op (inserted=false), whose
	// original outbox event is already queued, so we just ack it as a conflict.
	outboxEvent, err := uc.buildMessageReceivedOutboxEvent(inbound.TenantID, channel, message, conversation, contact)
	if err != nil {
		return nil, err
	}
	inserted, err := uc.messageRepo.CreateWithOutboxEvent(ctx, message, outboxEvent)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, errors.New(errors.ErrCodeConflict, "message already exists")
	}

	// Save attachments
	for _, att := range message.Attachments {
		if err := uc.messageRepo.CreateAttachment(ctx, att); err != nil {
			return nil, err
		}
	}

	// Update conversation. Unread counts what is waiting on us to read, so a
	// message our own operator typed on the paired device does not raise it —
	// they were there, and marking their own words unread would send the
	// conversation back to the top of the queue for no reason.
	if message.IsFromContact() {
		if err := uc.conversationRepo.IncrementUnreadCount(ctx, conversation.ID); err != nil {
			// Log error but don't fail
		}
	}

	// Reopen conversation if it was resolved
	if conversation.Status == entity.ConversationStatusResolved || conversation.Status == entity.ConversationStatusClosed {
		conversation.Status = entity.ConversationStatusOpen
		conversation.ResolvedAt = nil
		uc.conversationRepo.Update(ctx, conversation)
	}

	return &ReceiveMessageOutput{
		Message:      message,
		Conversation: conversation,
		Contact:      contact,
		IsNew:        isNewConversation,
	}, nil
}

// applyEdit rewrites a stored message with the edited content. Without this an
// edit was dropped as a duplicate and the agent kept reading the old text.
func (uc *ReceiveMessageUseCase) applyEdit(ctx context.Context, message *entity.Message, conversation *entity.Conversation, inbound *nats.InboundMessage) (*ReceiveMessageOutput, error) {
	now := time.Now()
	message.Content = inbound.Content
	message.IsEdited = true
	message.EditedAt = &now
	// IsEdited/EditedAt have no column; metadata is what gets stored, so the
	// marker lives there too (the same key the adapters set on the inbound).
	if message.Metadata == nil {
		message.Metadata = map[string]string{}
	}
	message.Metadata["edited"] = "true"
	if err := uc.messageRepo.Update(ctx, message); err != nil {
		return nil, err
	}
	contact, err := uc.contactRepo.FindByID(ctx, conversation.ContactID)
	if err != nil {
		return nil, err
	}
	return &ReceiveMessageOutput{
		Message:      message,
		Conversation: conversation,
		Contact:      contact,
		Edited:       true,
	}, nil
}

// contactIdentifier devolve a chave que identifica quem escreveu: o telefone, o
// sender_id do canal ou, sem nenhum dos dois, o id da própria mensagem. Nunca
// devolve uma chave vazia enquanto houver outra: duas pessoas sem identificação
// com a mesma chave vazia viravam um contato só, na mesma conversa. Com o id da
// mensagem cada uma fica no seu contato e nenhuma mensagem se perde.
func contactIdentifier(inbound *nats.InboundMessage) string {
	for _, candidate := range []string{
		inbound.Metadata["phone"],
		inbound.Metadata["sender_id"],
		inbound.ExternalID,
		inbound.ID,
	} {
		if candidate = strings.TrimSpace(candidate); candidate != "" {
			return candidate
		}
	}
	return ""
}

// getOrCreateContact finds or creates a contact based on the inbound message
func (uc *ReceiveMessageUseCase) getOrCreateContact(ctx context.Context, inbound *nats.InboundMessage) (*entity.Contact, bool, error) {
	identifier := contactIdentifier(inbound)
	if identifier == "" {
		return nil, false, errors.Validation("inbound message has no sender identifier")
	}

	phone := strings.TrimSpace(inbound.Metadata["phone"])
	arrivedPhone := phone
	userID := officialMetadata(inbound.ChannelType, inbound.Metadata, "wa_user_id")
	previousPhone := officialMetadata(inbound.ChannelType, inbound.Metadata, "wa_previous_phone")

	if userID != "" {
		contact, phoneTaken := uc.findWhatsAppUser(ctx, inbound, phone, userID)
		if contact != nil {
			uc.backfillContactName(ctx, contact, inbound)
			uc.linkWhatsAppUser(ctx, contact, inbound, arrivedPhone, userID)
			return contact, false, nil
		}
		if phoneTaken {
			// O número leva ao contato de outra pessoa: esta nasce só com o BSUID.
			identifier, phone = userID, ""
		}
	} else {
		if previousPhone != "" {
			if contact := uc.findByNumberChange(ctx, inbound, previousPhone, identifier); contact != nil {
				uc.linkWhatsAppUser(ctx, contact, inbound, phone, "")
				return contact, false, nil
			}
		}

		// Try to find existing contact by identity
		contact, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, identifier)
		if err == nil && contact != nil {
			// The channel may now supply a profile name the contact was created
			// without (e.g. the first message arrived before WhatsApp had synced the
			// pushName). Backfill it so the contact stops showing as "Unknown".
			uc.backfillContactName(ctx, contact, inbound)
			return contact, false, nil
		}

		// Try to find by phone if available
		if phone != "" {
			contact, err = uc.contactRepo.FindByPhone(ctx, inbound.TenantID, phone)
			if err == nil && contact != nil {
				// Add identity for this channel
				identity := &entity.ContactIdentity{
					ID:          uuid.New().String(),
					ContactID:   contact.ID,
					TenantID:    inbound.TenantID,
					ChannelType: inbound.ChannelType,
					Identifier:  identifier,
					Metadata:    inbound.Metadata,
					CreatedAt:   time.Now(),
				}
				uc.contactRepo.AddIdentity(ctx, identity)
				uc.backfillContactName(ctx, contact, inbound)
				return contact, false, nil
			}
		}
	}

	// Create new contact. Leave the name empty when the channel supplied none —
	// the UI localizes an empty name to "Unknown Contact"; a hardcoded "Unknown"
	// string would both be un-localized and block the backfill above forever.
	now := time.Now()
	name := inboundName(inbound)

	// Por email o identificador é o próprio endereço; gravá-lo no contato é o
	// que faz o cabeçalho da conversa mostrar algo além do nome.
	email := ""
	if inbound.ChannelType == string(entity.ChannelTypeEmail) {
		email = identifier
	}

	contact := &entity.Contact{
		ID:           uuid.New().String(),
		TenantID:     inbound.TenantID,
		Name:         name,
		Phone:        phone,
		Email:        email,
		CustomFields: make(map[string]string),
		Tags:         []string{},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := uc.contactRepo.Create(ctx, contact); err != nil {
		return nil, false, err
	}

	winner, err := uc.claimIdentity(ctx, inbound, contact, identifier)
	if err != nil {
		return nil, false, err
	}
	if winner != nil && userID != "" && identifier != userID &&
		uc.belongsToSomeoneElse(ctx, winner, inbound.ChannelType, identifier, userID) {
		// Quem ficou com o telefone é outra pessoa: esta fica só com o BSUID.
		contact.Phone = ""
		if err := uc.contactRepo.Update(ctx, contact); err != nil {
			return nil, false, err
		}
		if winner, err = uc.claimIdentity(ctx, inbound, contact, userID); err != nil {
			return nil, false, err
		}
	}
	if winner != nil {
		if delErr := uc.contactRepo.Delete(ctx, contact.ID); delErr != nil {
			// Best effort: the identity insert already failed, so the
			// orphan carries no identity and will not be found again.
		}
		return winner, false, nil
	}

	if userID != "" {
		uc.linkWhatsAppUser(ctx, contact, inbound, arrivedPhone, userID)
	}
	return contact, true, nil
}

// claimIdentity adds the identity atomically. The tenant-scoped unique index on
// (tenant_id, channel_type, identifier) is the arbiter of the race: if a
// concurrent inbound webhook for the same brand-new contact already inserted
// this identity, our insert is a no-op and the winning contact is returned, so
// the caller discards the contact it just created and one person never ends up
// with two contact rows.
func (uc *ReceiveMessageUseCase) claimIdentity(ctx context.Context, inbound *nats.InboundMessage, contact *entity.Contact, identifier string) (*entity.Contact, error) {
	identity := &entity.ContactIdentity{
		ID:          uuid.New().String(),
		ContactID:   contact.ID,
		TenantID:    inbound.TenantID,
		ChannelType: inbound.ChannelType,
		Identifier:  identifier,
		Metadata:    inbound.Metadata,
		CreatedAt:   contact.CreatedAt,
	}
	// Enqueue the "contact created" event in the SAME transaction as the winning
	// identity insert: the event is durably queued iff we actually secured this
	// contact's identity. A caller that loses the race enqueues nothing.
	contactEvent, err := buildContactCreatedOutboxEvent(inbound.TenantID, inbound.ChannelID, string(inbound.ChannelType), contact)
	if err != nil {
		return nil, err
	}
	inserted, err := uc.contactRepo.CreateIdentityIfAbsentWithOutboxEvent(ctx, identity, contactEvent)
	if err != nil || inserted {
		return nil, err
	}
	winner, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, identifier)
	if err != nil {
		// Could not resolve the winner: keep our contact so the message is not
		// lost. The identity simply was not attached, and no ContactCreated event
		// was enqueued for this degenerate path.
		return nil, nil
	}
	return winner, nil
}

// officialMetadata lê uma chave que só o WhatsApp oficial preenche. Nos outros
// canais a metadata pode vir de quem chama (webhook genérico), e confiar nela
// levaria a mensagem ao contato de outra pessoa.
func officialMetadata(channelType string, metadata map[string]string, key string) string {
	if channelType != string(entity.ChannelTypeWhatsAppOfficial) {
		return ""
	}
	return metadata[key]
}

// findByNumberChange trata o aviso de troca que chega sem BSUID. Ele fica no contato
// do número antigo, se der para saber que é da mesma pessoa: o contato já tem o
// número novo (aviso repetido, por exemplo em dois canais) ou nada o diz de outra.
// Senão volta nil, e os dois números entram em disputa: o novo pode ser o de um
// contato antigo de outra pessoa, onde o aviso vai cair por falta de outra chave.
func (uc *ReceiveMessageUseCase) findByNumberChange(ctx context.Context, inbound *nats.InboundMessage, previousPhone, newPhone string) *entity.Contact {
	contact, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, previousPhone)
	if err != nil {
		contact = nil
	}
	newOwner, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, newPhone)
	if err != nil {
		newOwner = nil
	}
	if contact != nil {
		if newOwner != nil && newOwner.ID == contact.ID {
			return contact
		}
		if !uc.belongsToSomeoneElse(ctx, contact, inbound.ChannelType, previousPhone, "") {
			return contact
		}
		uc.markPhoneShared(ctx, contact, inbound, previousPhone)
	}
	if newOwner != nil {
		uc.markPhoneShared(ctx, newOwner, inbound, newPhone)
	}
	return nil
}

// findWhatsAppUser procura o contato de quem chegou com BSUID. O BSUID não muda de
// dono e por isso vence sempre. Sem contato para ele, vale o anterior e, por fim, o
// telefone, que liga ao histórico e ao cadastro de quem consome o Linktor, menos
// num aviso de troca: ali o número novo pode levar ao dono antigo dele. phoneTaken
// avisa que o telefone é de outro contato.
func (uc *ReceiveMessageUseCase) findWhatsAppUser(ctx context.Context, inbound *nats.InboundMessage, phone, userID string) (contact *entity.Contact, phoneTaken bool) {
	byIdentity := func(identifier string) *entity.Contact {
		if identifier == "" {
			return nil
		}
		found, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, identifier)
		if err != nil {
			return nil
		}
		return found
	}
	byPhone := func(number string) (found *entity.Contact, taken bool) {
		if number == "" {
			return nil, false
		}
		if found = byIdentity(number); found == nil {
			var err error
			if found, err = uc.contactRepo.FindByPhone(ctx, inbound.TenantID, number); err != nil || found == nil {
				return nil, false
			}
		}
		if uc.belongsToSomeoneElse(ctx, found, inbound.ChannelType, number, userID) {
			return nil, true
		}
		return found, false
	}

	previousUserID, previousPhone := inbound.Metadata["wa_previous_user_id"], inbound.Metadata["wa_previous_phone"]
	for _, id := range []string{userID, previousUserID} {
		if contact = byIdentity(id); contact != nil {
			return contact, false
		}
	}
	if contact, _ = byPhone(previousPhone); contact != nil {
		return contact, false
	}
	contact, phoneTaken = byPhone(phone)
	if contact != nil && (previousUserID != "" || previousPhone != "") {
		return nil, true
	}
	return contact, phoneTaken
}

// belongsToSomeoneElse diz se o contato a que o telefone leva é de outra pessoa:
// tem outro BSUID, ou o telefone está em disputa. Na dúvida responde que sim:
// separar a mesma pessoa em dois contatos é menos grave do que juntar duas.
func (uc *ReceiveMessageUseCase) belongsToSomeoneElse(ctx context.Context, contact *entity.Contact, channelType, phone, userID string) bool {
	identities, err := uc.contactRepo.FindIdentitiesByContact(ctx, contact.ID)
	if err != nil {
		return true
	}
	someoneElse := false
	for _, identity := range identities {
		if identity.ChannelType != channelType {
			continue
		}
		if identity.Identifier == userID {
			return false
		}
		_, shared := identity.PhoneSharedAt()
		if entity.IsWhatsAppUserID(identity.Identifier) || (identity.Identifier == phone && shared) {
			someoneElse = true
		}
	}
	return someoneElse
}

// linkWhatsAppUser guarda no mesmo contato o telefone e o BSUID que vieram na
// mesma mensagem, para reconhecer a pessoa quando só um dos dois vier. Se um
// deles já é de outro contato, só avisa: juntar dois históricos é decisão de
// gente. O telefone de outro contato, e o que o aviso de troca diz que a pessoa
// deixou, ficam marcados como em disputa. Falhar aqui não pode impedir a entrada da
// mensagem.
func (uc *ReceiveMessageUseCase) linkWhatsAppUser(ctx context.Context, contact *entity.Contact, inbound *nats.InboundMessage, phone, userID string) {
	if left := inbound.Metadata["wa_previous_phone"]; left != "" && left != phone {
		if owner, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, left); err == nil && owner != nil {
			uc.markPhoneShared(ctx, owner, inbound, left)
		}
	}
	for _, id := range []string{phone, userID} {
		if id == "" {
			continue
		}
		owner, err := uc.contactRepo.FindByIdentity(ctx, inbound.TenantID, inbound.ChannelType, id)
		if err == nil && owner != nil {
			if owner.ID != contact.ID {
				logger.Warn("contatos: telefone e BSUID da mesma mensagem em dois contatos (" +
					contact.ID + " e " + owner.ID + "); mensagem entregue no primeiro")
				if id == phone {
					phone = ""
					uc.markPhoneShared(ctx, owner, inbound, id)
				}
			}
			continue
		}
		if _, err := uc.contactRepo.CreateIdentityIfAbsent(ctx, &entity.ContactIdentity{
			ID:          uuid.New().String(),
			ContactID:   contact.ID,
			TenantID:    inbound.TenantID,
			ChannelType: inbound.ChannelType,
			Identifier:  id,
			Metadata:    inbound.Metadata,
			CreatedAt:   time.Now(),
		}); err != nil {
			logger.Warn("contatos: falha ao ligar identidade ao contato " + contact.ID + ": " + err.Error())
		}
	}
	if phone != "" && contact.Phone == "" {
		contact.Phone = phone
		if err := uc.contactRepo.Update(ctx, contact); err != nil {
			logger.Warn("contatos: falha ao gravar o telefone do contato " + contact.ID + ": " + err.Error())
		}
	}
}

// markPhoneShared usa a data da mensagem, e não a de agora: quem escreveu pelo
// telefone nela ou depois dela ainda pode ser respondido ali.
func (uc *ReceiveMessageUseCase) markPhoneShared(ctx context.Context, owner *entity.Contact, inbound *nats.InboundMessage, phone string) {
	at := inbound.Timestamp
	if at.IsZero() {
		at = time.Now()
	}
	if err := uc.contactRepo.MarkPhoneShared(ctx, owner.ID, inbound.ChannelType, phone, at); err != nil {
		logger.Warn("contatos: falha ao marcar o telefone do contato " + owner.ID + ": " + err.Error())
	}
}

// inboundName returns the display name the channel supplied for the sender
// (e.g. WhatsApp profile.name / pushName), or "" when none was provided.
func inboundName(inbound *nats.InboundMessage) string {
	// An explicit "name" takes precedence over the channel-derived "sender_name".
	if n, ok := inbound.Metadata["name"]; ok && n != "" {
		return n
	}
	if n, ok := inbound.Metadata["sender_name"]; ok && n != "" {
		return n
	}
	return ""
}

// nameIsPlaceholder reports whether a stored contact name is missing or the
// legacy hardcoded "Unknown" placeholder, and so should be backfilled from the
// channel-provided name when one becomes available.
func nameIsPlaceholder(name string) bool {
	return name == "" || name == "Unknown"
}

// backfillContactName upgrades an existing contact's name from the channel when
// the contact currently has no real name and the inbound message carries one.
// Best-effort: a failed persist must not block message ingestion, and the
// in-memory contact still carries the resolved name for this message.
func (uc *ReceiveMessageUseCase) backfillContactName(ctx context.Context, contact *entity.Contact, inbound *nats.InboundMessage) {
	if !nameIsPlaceholder(contact.Name) {
		return
	}
	name := inboundName(inbound)
	if name == "" {
		return
	}
	contact.Name = name
	contact.UpdatedAt = time.Now()
	_ = uc.contactRepo.Update(ctx, contact)
}

// getOrCreateConversation finds or creates a conversation. It takes the
// resolved channel so a new conversation is born carrying the channel's
// environment (INV-018) — the denormalization point for sandbox marking.
func (uc *ReceiveMessageUseCase) getOrCreateConversation(ctx context.Context, channel *entity.Channel, contactID string) (*entity.Conversation, bool, error) {
	tenantID := channel.TenantID
	// Try to find open conversation
	conversation, err := uc.conversationRepo.FindOpenByContactAndChannel(ctx, contactID, channel.ID)
	if err == nil && conversation != nil {
		if conversation.TenantID != tenantID {
			return nil, false, errors.Forbidden("conversation does not belong to tenant")
		}
		return conversation, false, nil
	}

	// Create new conversation
	now := time.Now()
	conversation = &entity.Conversation{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		ChannelID:   channel.ID,
		ContactID:   contactID,
		Environment: channel.Environment,
		Status:      entity.ConversationStatusOpen,
		Priority:    entity.ConversationPriorityNormal,
		UnreadCount: 0,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	// Persist the conversation and enqueue its "created" event atomically
	// (transactional outbox), so the event is published iff the conversation
	// committed and never depends on NATS being up at intake time.
	conversationEvent, err := buildConversationCreatedOutboxEvent(tenantID, conversation)
	if err != nil {
		return nil, false, err
	}
	if err := uc.conversationRepo.CreateWithOutboxEvent(ctx, conversation, conversationEvent); err != nil {
		return nil, false, err
	}

	// Auto-assign to an agent if the tenant enabled it (best-effort).
	if uc.assignmentSvc != nil {
		if _, err := uc.assignmentSvc.AutoAssign(ctx, conversation); err != nil {
			// Routing must never block message intake.
			_ = err
		}
	}

	return conversation, true, nil
}

// buildMessageReceivedOutboxEvent builds the durable outbox entry for the
// "message received" event. Its payload carries everything the outbound-webhook
// dispatcher needs to build the `linktor-channel-v1` envelope without extra DB
// reads. The idempotency key is stable per message so a relay re-publish is
// deduplicated by JetStream.
func (uc *ReceiveMessageUseCase) buildMessageReceivedOutboxEvent(tenantID string, channel *entity.Channel, message *entity.Message, conversation *entity.Conversation, contact *entity.Contact) (*entity.OutboxEvent, error) {
	payload := map[string]interface{}{
		"message_id":      message.ID,
		"conversation_id": conversation.ID,
		"contact_id":      contact.ID,
		"channel_id":      channel.ID,
		"channel_type":    string(channel.Type),
		"environment":     string(channel.Environment),
		"content_type":    string(message.ContentType),
		"content":         message.Content,
		"external_id":     message.ExternalID,
		"sender_id":       message.Metadata["sender_id"],
		"sender_name":     message.Metadata["sender_name"],
		// BSUID e nome de usuário do WhatsApp, quando a Meta manda. Sem telefone,
		// sender_id também é o BSUID; aqui ele vem declarado, para o consumidor não
		// precisar adivinhar pelo formato.
		"wa_user_id":  officialMetadata(string(channel.Type), message.Metadata, "wa_user_id"),
		"wa_username": officialMetadata(string(channel.Type), message.Metadata, "wa_username"),
		// Quem escreveu. Inbound quase sempre é o contato, mas num canal cujo
		// aparelho segue na mão do operador não é sempre, e o dispatcher não tem
		// como saber sozinho. Sem isto ele carimba "contact" em tudo, e o
		// integrador recebe a fala do operador como se fosse a do cliente.
		"sender_type": string(message.SenderType),
		// Grupo (quando o adaptador marca): o consumidor thread-eia pela conversa de
		// grupo; sender_id acima continua sendo o indivíduo que falou. Vazio em 1:1.
		"is_group": message.Metadata["is_group"],
		"chat_jid": message.Metadata["chat_jid"],
		// Menções (JIDs unidos por vírgula): em grupo, menção direta fura o debounce
		// do consumidor. Vazio/ausente quando não há menção.
		"mentions": message.Metadata["mentions"],
		// Id EXTERNO (do provedor) da mensagem citada, quando o inbound é uma
		// resposta. O adaptador já o registrava na metadata da mensagem, mas ele
		// parava ali: sem carregá-lo no evento durável, o dispatcher não tinha
		// como achar a mensagem citada e correlacionar a resposta.
		"reply_to_id": message.Metadata["reply_to_id"],
	}
	if atts := attachmentsPayload(message.Attachments); len(atts) > 0 {
		payload["attachments"] = atts
	}
	// Reação de canal (RFC-010): propaga o alvo/emoji ao consumidor (o bridge VendaX monta a
	// reação inbound). Sem isto a reação chega como texto solto (emoji) sem alvo.
	if message.Metadata["is_reaction"] == "true" {
		payload["is_reaction"] = "true"
		payload["reaction_message_id"] = message.Metadata["reaction_message_id"]
	}

	return newOutboxEvent(nats.EventMessageReceived, tenantID, "message", message.ID,
		"evt-message-received-"+message.ID, payload)
}

// attachmentsPayload flattens message attachments into the plain maps carried
// on the event payload (and later round-tripped through NATS as JSON).
func attachmentsPayload(attachments []*entity.MessageAttachment) []map[string]interface{} {
	if len(attachments) == 0 {
		return nil
	}
	out := make([]map[string]interface{}, 0, len(attachments))
	for _, att := range attachments {
		out = append(out, map[string]interface{}{
			"url":        att.URL,
			"type":       att.Type,
			"mime_type":  att.MimeType,
			"filename":   att.Filename,
			"size_bytes": att.SizeBytes,
		})
	}
	return out
}

// newOutboxEvent builds an outbox entry with a JSON-marshaled payload. All three
// inbound events (message received, contact created, conversation created) route
// through the transactional outbox so they are published iff their aggregate
// committed, and re-published safely (JetStream dedups on the idempotency key).
func newOutboxEvent(eventType, tenantID, aggregateType, aggregateID, idempotencyKey string, payload map[string]interface{}) (*entity.OutboxEvent, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal event payload")
	}
	return &entity.OutboxEvent{
		ID:             uuid.New().String(),
		EventType:      eventType,
		TenantID:       tenantID,
		AggregateType:  aggregateType,
		AggregateID:    aggregateID,
		Payload:        data,
		IdempotencyKey: idempotencyKey,
		CreatedAt:      time.Now(),
	}, nil
}

func buildContactCreatedOutboxEvent(tenantID, channelID, channelType string, contact *entity.Contact) (*entity.OutboxEvent, error) {
	return newOutboxEvent(nats.EventContactCreated, tenantID, "contact", contact.ID,
		"evt-contact-created-"+contact.ID, map[string]interface{}{
			"contact_id":   contact.ID,
			"name":         contact.Name,
			"phone":        contact.Phone,
			"email":        contact.Email,
			"channel_id":   channelID,
			"channel_type": channelType,
		})
}

func buildConversationCreatedOutboxEvent(tenantID string, conversation *entity.Conversation) (*entity.OutboxEvent, error) {
	return newOutboxEvent(nats.EventConversationCreated, tenantID, "conversation", conversation.ID,
		"evt-conversation-created-"+conversation.ID, map[string]interface{}{
			"conversation_id": conversation.ID,
			"channel_id":      conversation.ChannelID,
			"contact_id":      conversation.ContactID,
		})
}
