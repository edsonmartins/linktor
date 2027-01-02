package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
)

// SendMessageInput represents input for sending a message
type SendMessageInput struct {
	TenantID string
	// MessageID pre-allocates the id of the message row. Optional: empty means
	// Send mints one. The direct-send path sets it because it reserves the
	// idempotency key against that id *before* the message exists.
	MessageID      string
	ConversationID string
	// RecipientID pins the destination address instead of re-deriving it from the
	// contact. Optional: empty falls back to findRecipientForChannel. The direct
	// send sets it because the caller named an explicit `to`, and a contact can
	// hold several identities of the same channel type (the identity query has no
	// ORDER BY) — re-deriving could deliver to a different address than the one
	// the caller asked for.
	RecipientID string
	SenderID    string
	SenderType  string
	ContentType string
	Content     string
	Metadata    map[string]string
	Attachments []MessageAttachmentInput
	// RequireConnection refuses the send when the channel's WhatsApp device
	// session is down, instead of queueing a message that will only exhaust its
	// retries. Set by the interactive route, where someone is waiting for the
	// answer; automated senders leave it off and keep relying on the retries.
	RequireConnection bool
}

// MessageAttachmentInput describes an already-uploaded attachment to attach to
// an outgoing message (see AttachmentHandler.Upload for how the URL is produced).
type MessageAttachmentInput struct {
	URL       string
	Type      string
	Filename  string
	MimeType  string
	SizeBytes int64
}

// MessageService handles message operations
type MessageService struct {
	messageRepo      repository.MessageRepository
	conversationRepo repository.ConversationRepository
	channelRepo      repository.ChannelRepository
	contactRepo      repository.ContactRepository
	producer         nats.Publisher
	// sandboxAllowlist enables the synchronous sandbox recipient check in Send.
	// Optional (nil skips the fail-fast; the outbound guard still blocks).
	sandboxAllowlist repository.SandboxAllowlistRepository
	// idempotency backs metadata.idempotency_key on the direct-send route.
	// Optional (nil persists the key without collapsing repeats).
	idempotency repository.MessageIdempotencyRepository
	access      TenantAccess
}

// SetSandboxAllowlist wires the allowlist used for the synchronous sandbox
// recipient check in Send. Call at composition time.
func (s *MessageService) SetSandboxAllowlist(repo repository.SandboxAllowlistRepository) {
	s.sandboxAllowlist = repo
}

// checkSandboxRecipient rejects a send on a sandbox channel when the resolved
// recipient is not in the tenant's allowlist, mirroring the authoritative
// outbound guard so the API caller gets an immediate, explicit error. It fails
// closed on any uncertainty (no checker wired, non-phone recipient, lookup
// error) — never by letting the send through.
func (s *MessageService) checkSandboxRecipient(ctx context.Context, channel *entity.Channel, recipientID string) error {
	if s.sandboxAllowlist == nil {
		return errors.New(errors.ErrCodeInternal,
			"sandbox channel has no allowlist checker configured; refusing to send")
	}
	recipient, ok := entity.NormalizeE164(recipientID)
	if !ok {
		return errors.Validation("sandbox channel: recipient " + entity.MaskRecipient(recipientID) + " is not a valid E.164 number")
	}
	allowed, err := s.sandboxAllowlist.IsAllowed(ctx, channel.TenantID, channel.ID, recipient)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "sandbox allowlist check failed; send withheld")
	}
	if !allowed {
		return errors.Validation("sandbox channel: recipient " + entity.MaskRecipient(recipient) + " is not in the tenant's sandbox allowlist")
	}
	return nil
}

// NewMessageService creates a new message service
func NewMessageService(
	messageRepo repository.MessageRepository,
	conversationRepo repository.ConversationRepository,
	channelRepo repository.ChannelRepository,
	contactRepo repository.ContactRepository,
	producer nats.Publisher,
	tenants repository.TenantRepository,
) *MessageService {
	return &MessageService{
		messageRepo:      messageRepo,
		conversationRepo: conversationRepo,
		channelRepo:      channelRepo,
		contactRepo:      contactRepo,
		producer:         producer,
		access:           TenantAccess{Repo: tenants},
	}
}

// MessagePage is one window of a conversation's thread, newest first.
type MessagePage struct {
	Messages []*entity.Message
	// HasMore reports whether older messages exist before the last one here.
	HasMore bool
}

// maxMessagePageSize caps what a caller can ask for in one page.
const maxMessagePageSize = 100

// defaultMessagePageSize is what the chat screen loads per scroll — enough to
// fill a tall window without making the first paint wait on a long thread.
const defaultMessagePageSize = 30

// ListPageByConversationForTenant returns one page of a conversation, newest
// first, ending just before the cursor (nil = the newest messages).
//
// It asks the repository for one row beyond the page to learn whether older
// messages exist. The alternative — COUNT(*) on every scroll — costs a full
// index scan of the conversation to answer a question the client only needs as
// a yes or no.
func (s *MessageService) ListPageByConversationForTenant(
	ctx context.Context,
	tenantID, conversationID string,
	before *repository.MessageCursor,
	limit int,
) (*MessagePage, error) {
	if _, err := s.getConversationForTenant(ctx, tenantID, conversationID); err != nil {
		return nil, err
	}

	if limit <= 0 {
		limit = defaultMessagePageSize
	}
	if limit > maxMessagePageSize {
		limit = maxMessagePageSize
	}

	messages, err := s.messageRepo.FindPageByConversation(ctx, conversationID, before, limit+1)
	if err != nil {
		return nil, err
	}

	page := &MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.HasMore = true
	}

	return page, nil
}

// toOutboundAttachments maps persisted attachments to the NATS outbound shape so
// channel adapters can deliver the media.
func toOutboundAttachments(atts []*entity.MessageAttachment) []nats.AttachmentData {
	if len(atts) == 0 {
		return nil
	}
	out := make([]nats.AttachmentData, 0, len(atts))
	for _, a := range atts {
		out = append(out, nats.AttachmentData{
			ID:           a.ID,
			Type:         a.Type,
			URL:          a.URL,
			Filename:     a.Filename,
			MimeType:     a.MimeType,
			SizeBytes:    a.SizeBytes,
			ThumbnailURL: a.ThumbnailURL,
			Metadata:     a.Metadata,
		})
	}
	return out
}

// deviceSessionDown reports whether the channel depends on a paired WhatsApp
// device and that session is explicitly disconnected. Other channel types are
// left out: they send without a live session, so their connection_status says
// nothing about whether a message can go out.
func deviceSessionDown(channel *entity.Channel) bool {
	switch channel.Type {
	case entity.ChannelTypeWhatsApp, entity.ChannelTypeWhatsAppUnofficial:
		return channel.ConnectionStatus == entity.ConnectionStatusDisconnected
	default:
		return false
	}
}

// validateOutboundAttachments rejects synchronous sends whose attachments
// violate channel capabilities (URL/limit/MIME/type) before persistence/publish.
func validateOutboundAttachments(channelType string, atts []MessageAttachmentInput, body, html string) error {
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	if caps == nil {
		return nil
	}
	bodyBytes := plugin.DeliveryBodyBytes(channelType, body, html)
	for i, a := range atts {
		attBody := int64(0)
		if i == 0 {
			attBody = bodyBytes
		}
		if err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
			URL: a.URL, Type: a.Type, MimeType: a.MimeType, Filename: a.Filename,
			SizeBytes: a.SizeBytes, BodyBytes: attBody,
		}); err != nil {
			return errors.Validation(err.Error())
		}
	}
	return nil
}

// Send sends a new message
func (s *MessageService) Send(ctx context.Context, input *SendMessageInput) (*entity.Message, error) {
	if input.ConversationID == "" {
		return nil, errors.Validation("conversation_id is required")
	}
	if input.Content == "" && len(input.Attachments) == 0 {
		return nil, errors.Validation("content or an attachment is required")
	}

	// Get conversation
	conversation, err := s.conversationRepo.FindByID(ctx, input.ConversationID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeConversationNotFound, "conversation not found")
	}
	if input.TenantID != "" && conversation.TenantID != input.TenantID {
		return nil, errors.New(errors.ErrCodeConversationNotFound, "conversation not found")
	}

	// Get channel
	channel, err := s.channelRepo.FindByID(ctx, conversation.ChannelID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeChannelNotFound, "channel not found")
	}
	if channel.TenantID != conversation.TenantID {
		return nil, errors.New(errors.ErrCodeChannelNotFound, "channel not found")
	}

	// Block inactive tenants before any side effect: attachment validation,
	// contact load, persistence, publish and first-reply tracking.
	if err := s.access.Require(ctx, conversation.TenantID); err != nil {
		return nil, err
	}

	if input.RequireConnection && deviceSessionDown(channel) {
		return nil, errors.New(errors.ErrCodeChannelDisconnected, "channel is not connected")
	}
	if err := validateOutboundAttachments(string(channel.Type), input.Attachments, input.Content, input.Metadata["html_body"]); err != nil {
		return nil, err
	}

	// Get contact for recipient ID
	contact, err := s.contactRepo.FindByID(ctx, conversation.ContactID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeContactNotFound, "contact not found")
	}
	if contact.TenantID != conversation.TenantID {
		return nil, errors.New(errors.ErrCodeContactNotFound, "contact not found")
	}

	// Load identities for recipient lookup
	identities, idErr := s.contactRepo.FindIdentitiesByContact(ctx, contact.ID)
	if idErr == nil {
		contact.Identities = identities
	}

	// The address the message actually goes to: what the caller pinned, or the
	// contact's identity for this channel. Resolved before the sandbox check so
	// the check and the delivery can never disagree about the destination.
	recipientID := input.RecipientID
	if recipientID == "" {
		recipientID = ReplyRecipient(ctx, s.messageRepo, contact, string(channel.Type), conversation.ID)
	}

	// Sandbox fail-fast (UX only): give the API caller a synchronous error
	// instead of an async "failed" status. The authoritative guard lives in the
	// outbound delivery funnel (outbound.sandboxGuard) and still runs for every
	// path — this check must never be the only barrier.
	if channel.IsSandbox() {
		if err := s.checkSandboxRecipient(ctx, channel, recipientID); err != nil {
			return nil, err
		}
	}

	// Default the content type from the first attachment for attachment-only
	// messages (client may omit it).
	contentType := input.ContentType
	if contentType == "" && len(input.Attachments) > 0 {
		contentType = input.Attachments[0].Type
	}
	if contentType == "" {
		contentType = string(entity.ContentTypeText)
	}

	messageID := input.MessageID
	if messageID == "" {
		messageID = uuid.New().String()
	}

	now := time.Now()
	message := &entity.Message{
		ID:             messageID,
		ConversationID: input.ConversationID,
		SenderType:     entity.SenderType(input.SenderType),
		SenderID:       input.SenderID,
		ContentType:    entity.ContentType(contentType),
		Content:        input.Content,
		Metadata:       input.Metadata,
		Status:         entity.MessageStatusPending,
		Attachments:    make([]*entity.MessageAttachment, 0, len(input.Attachments)),
		CreatedAt:      now,
	}

	if message.Metadata == nil {
		message.Metadata = make(map[string]string)
	}
	// Resposta por email entra na thread do cliente: assunto e cabeçalhos de
	// correlação vêm da última mensagem que ele mandou nesta conversa.
	if channel.Type == entity.ChannelTypeEmail {
		if last, err := s.messageRepo.FindLastInbound(ctx, conversation.ID); err == nil && last != nil {
			emailReplyMetadata(last, message.Metadata)
		}
	}

	// Save message to database
	if err := s.messageRepo.Create(ctx, message); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to create message")
	}

	// Persist attachments (best-effort per row; a failure fails the send so the
	// caller can retry rather than silently dropping media).
	for i, in := range input.Attachments {
		att := &entity.MessageAttachment{
			ID:             uuid.New().String(),
			MessageID:      message.ID,
			Type:           in.Type,
			Filename:       in.Filename,
			MimeType:       in.MimeType,
			SizeBytes:      in.SizeBytes,
			URL:            in.URL,
			Position:       i,
			DeliveryStatus: "pending",
			CreatedAt:      now,
		}
		if err := s.messageRepo.CreateAttachment(ctx, att); err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to save attachment")
		}
		message.Attachments = append(message.Attachments, att)
	}

	// Publish to NATS for channel delivery (if producer is available)
	if s.producer != nil {
		outbound := &nats.OutboundMessage{
			ID:             message.ID,
			TenantID:       conversation.TenantID,
			ChannelID:      conversation.ChannelID,
			ChannelType:    string(channel.Type),
			Environment:    string(channel.Environment),
			ConversationID: conversation.ID,
			ContactID:      contact.ID,
			RecipientID:    recipientID,
			ContentType:    string(message.ContentType),
			Content:        message.Content,
			Metadata:       message.Metadata,
			Attachments:    toOutboundAttachments(message.Attachments),
			Timestamp:      now,
		}

		if err := s.producer.PublishOutbound(ctx, outbound); err != nil {
			s.messageRepo.UpdateStatus(ctx, message.ID, entity.MessageStatusFailed, err.Error())
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to publish message")
		}
	}

	// Track first reply if this is from a user/agent
	if entity.SenderType(input.SenderType) == entity.SenderTypeUser && conversation.FirstReplyAt == nil {
		conversation.FirstReplyAt = &now
		s.conversationRepo.Update(ctx, conversation)
	}

	return message, nil
}

// GetByID returns a message by ID
func (s *MessageService) GetByID(ctx context.Context, id string) (*entity.Message, error) {
	message, err := s.messageRepo.FindByID(ctx, id)
	if err != nil {
		return nil, errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}
	return message, nil
}

// GetByIDForTenant returns a message only if its conversation belongs to the tenant.
func (s *MessageService) GetByIDForTenant(ctx context.Context, tenantID, id string) (*entity.Message, error) {
	message, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.getConversationForTenant(ctx, tenantID, message.ConversationID); err != nil {
		return nil, errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}
	return message, nil
}

// UpdateStatus updates a message status
func (s *MessageService) UpdateStatus(ctx context.Context, id string, status entity.MessageStatus, errorMessage string) (*entity.Message, error) {
	if err := s.messageRepo.UpdateStatus(ctx, id, status, errorMessage); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to update message status")
	}

	message, err := s.messageRepo.FindByID(ctx, id)
	if err != nil {
		return nil, errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}

	return message, nil
}

// SendReaction sends a reaction to a message
// If emoji is empty, the reaction is removed
func (s *MessageService) SendReaction(ctx context.Context, conversationID, messageID, emoji, senderID string) error {
	// Get the original message to find external_id
	message, err := s.messageRepo.FindByID(ctx, messageID)
	if err != nil {
		return errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}
	if message.ConversationID != conversationID {
		return errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}

	// Get the conversation to find the channel
	conversation, err := s.conversationRepo.FindByID(ctx, conversationID)
	if err != nil {
		return errors.New(errors.ErrCodeConversationNotFound, "conversation not found")
	}

	// Persist the reaction so the UI reflects it after refetch. An empty emoji
	// removes the sender's existing reaction; otherwise it is added/replaced.
	if emoji == "" {
		message.RemoveReaction(senderID)
	} else {
		message.AddReaction(senderID, emoji)
	}
	if err := s.messageRepo.Update(ctx, message); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to persist reaction")
	}

	if s.producer == nil {
		return nil
	}

	// A ENTREGA vai pelo stream de OUTBOUND, como qualquer envio: é ele que tem worker, retry, DLQ
	// e resolução de sender por canal. Antes havia só o evento `message.reaction` publicado abaixo,
	// comentado como "for the adapter to send" — nenhum consumidor o lia, então a reação era
	// persistida, a API devolvia 200 e ela nunca chegava ao cliente.
	if message.ExternalID == "" {
		// Sem id do provedor não há o que reagir do lado dele (mensagem que nunca saiu ao canal).
		logger.Warn("reaction: mensagem " + messageID + " sem external_id; nada a entregar no canal")
	} else {
		channel, err := s.channelRepo.FindByID(ctx, conversation.ChannelID)
		if err != nil {
			return errors.New(errors.ErrCodeChannelNotFound, "channel not found")
		}
		contact, err := s.contactRepo.FindByID(ctx, conversation.ContactID)
		if err != nil {
			return errors.New(errors.ErrCodeContactNotFound, "contact not found")
		}
		// As identidades são onde mora o endereço por canal — o contato sozinho pode ter o telefone
		// vazio. Sem elas findRecipientForChannel devolve "" e o worker recusa a entrega com
		// "recipient is required", exatamente como acontecia com a reação (o Send já as carregava).
		if identities, idErr := s.contactRepo.FindIdentitiesByContact(ctx, contact.ID); idErr == nil {
			contact.Identities = identities
		}

		recipient := ReplyRecipient(ctx, s.messageRepo, contact, string(channel.Type), conversation.ID)
		if recipient == "" {
			return errors.Validation("contato sem endereço para o canal " + string(channel.Type))
		}

		outbound := &nats.OutboundMessage{
			ID:             uuid.New().String(),
			TenantID:       conversation.TenantID,
			ChannelID:      conversation.ChannelID,
			ChannelType:    string(channel.Type),
			Environment:    string(channel.Environment),
			ConversationID: conversationID,
			ContactID:      contact.ID,
			RecipientID:    recipient,
			ContentType:    "reaction",
			Content:        emoji, // vazio = remover a reação
			Metadata: map[string]string{
				"reaction_target_external_id": message.ExternalID,
				"reaction_target_message_id":  messageID,
			},
			Timestamp: time.Now(),
		}
		if err := s.producer.PublishOutbound(ctx, outbound); err != nil {
			return errors.Wrap(err, errors.ErrCodeInternal, "failed to publish reaction")
		}
	}

	// Evento de domínio: consumidores internos (dispatcher de webhook, automações) seguem vendo a
	// reação. Ao contrário da entrega acima, este não move nada para o provedor.
	event := &nats.Event{
		Type:     "message.reaction",
		TenantID: conversation.TenantID,
		Payload: map[string]interface{}{
			"channel_id":      conversation.ChannelID,
			"message_id":      messageID,
			"external_id":     message.ExternalID,
			"conversation_id": conversationID,
			"emoji":           emoji,
			"sender_id":       senderID,
		},
		Timestamp: time.Now(),
	}
	if err := s.producer.PublishEvent(ctx, event); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to publish reaction")
	}

	return nil
}

// SendReactionForTenant sends a reaction only if the conversation belongs to the tenant.
func (s *MessageService) SendReactionForTenant(ctx context.Context, tenantID, conversationID, messageID, emoji, senderID string) error {
	if _, err := s.getConversationForTenant(ctx, tenantID, conversationID); err != nil {
		return err
	}
	return s.SendReaction(ctx, conversationID, messageID, emoji, senderID)
}

// EditMessage edits an existing message's content
func (s *MessageService) EditMessage(ctx context.Context, messageID, newContent string) (*entity.Message, error) {
	if messageID == "" {
		return nil, errors.Validation("message_id is required")
	}
	if newContent == "" {
		return nil, errors.Validation("new content is required")
	}

	message, err := s.messageRepo.FindByID(ctx, messageID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}

	if message.IsDeleted {
		return nil, errors.Validation("cannot edit a deleted message")
	}

	message.Edit(newContent)

	if err := s.messageRepo.Update(ctx, message); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to update message")
	}

	// Publish edit event
	if s.producer != nil {
		conversation, _ := s.conversationRepo.FindByID(ctx, message.ConversationID)
		tenantID := ""
		if conversation != nil {
			tenantID = conversation.TenantID
		}
		event := &nats.Event{
			Type:     "message.edit",
			TenantID: tenantID,
			Payload: map[string]interface{}{
				"message_id":      messageID,
				"conversation_id": message.ConversationID,
				"new_content":     newContent,
			},
			Timestamp: time.Now(),
		}
		s.producer.PublishEvent(ctx, event)
	}

	return message, nil
}

// EditMessageForTenant edits a message only if its conversation belongs to the tenant.
func (s *MessageService) EditMessageForTenant(ctx context.Context, tenantID, messageID, newContent string) (*entity.Message, error) {
	message, err := s.GetByIDForTenant(ctx, tenantID, messageID)
	if err != nil {
		return nil, err
	}
	return s.EditMessage(ctx, message.ID, newContent)
}

// DeleteMessage marks a message as deleted/revoked
func (s *MessageService) DeleteMessage(ctx context.Context, messageID string) error {
	if messageID == "" {
		return errors.Validation("message_id is required")
	}

	message, err := s.messageRepo.FindByID(ctx, messageID)
	if err != nil {
		return errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}

	if message.IsDeleted {
		return nil // already deleted
	}

	message.Revoke()

	if err := s.messageRepo.Update(ctx, message); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to delete message")
	}

	// Publish revoke event
	if s.producer != nil {
		conversation, _ := s.conversationRepo.FindByID(ctx, message.ConversationID)
		tenantID := ""
		if conversation != nil {
			tenantID = conversation.TenantID
		}
		event := &nats.Event{
			Type:     "message.revoke",
			TenantID: tenantID,
			Payload: map[string]interface{}{
				"message_id":      messageID,
				"conversation_id": message.ConversationID,
				"external_id":     message.ExternalID,
			},
			Timestamp: time.Now(),
		}
		s.producer.PublishEvent(ctx, event)
	}

	return nil
}

// DeleteMessageForTenant deletes a message only if its conversation belongs to the tenant.
func (s *MessageService) DeleteMessageForTenant(ctx context.Context, tenantID, messageID string) error {
	message, err := s.GetByIDForTenant(ctx, tenantID, messageID)
	if err != nil {
		return err
	}
	return s.DeleteMessage(ctx, message.ID)
}

// MarkAsRead marks messages as read in a conversation
func (s *MessageService) MarkAsRead(ctx context.Context, conversationID string, messageIDs []string) error {
	if conversationID == "" {
		return errors.Validation("conversation_id is required")
	}
	if len(messageIDs) == 0 {
		return errors.Validation("at least one message_id is required")
	}

	for _, id := range messageIDs {
		message, err := s.messageRepo.FindByID(ctx, id)
		if err != nil {
			continue // skip messages that don't exist
		}
		if message.ConversationID != conversationID {
			continue // skip messages from other conversations
		}
		message.MarkAsRead()
		s.messageRepo.Update(ctx, message)
	}

	// Publish read event
	if s.producer != nil {
		conversation, _ := s.conversationRepo.FindByID(ctx, conversationID)
		tenantID := ""
		if conversation != nil {
			tenantID = conversation.TenantID
		}
		event := &nats.Event{
			Type:     "message.read",
			TenantID: tenantID,
			Payload: map[string]interface{}{
				"conversation_id": conversationID,
				"message_ids":     messageIDs,
			},
			Timestamp: time.Now(),
		}
		s.producer.PublishEvent(ctx, event)
	}

	return nil
}

// MarkAsReadForTenant marks messages as read only if the conversation belongs to the tenant.
func (s *MessageService) MarkAsReadForTenant(ctx context.Context, tenantID, conversationID string, messageIDs []string) error {
	if _, err := s.getConversationForTenant(ctx, tenantID, conversationID); err != nil {
		return err
	}
	return s.MarkAsRead(ctx, conversationID, messageIDs)
}

// SendTypingIndicator sends a typing indicator for a conversation
func (s *MessageService) SendTypingIndicator(ctx context.Context, conversationID string, isTyping bool) error {
	if conversationID == "" {
		return errors.Validation("conversation_id is required")
	}

	if s.producer != nil {
		conversation, err := s.conversationRepo.FindByID(ctx, conversationID)
		if err != nil {
			return errors.New(errors.ErrCodeConversationNotFound, "conversation not found")
		}

		state := "composing"
		if !isTyping {
			state = "paused"
		}

		event := &nats.Event{
			Type:     "presence.typing",
			TenantID: conversation.TenantID,
			Payload: map[string]interface{}{
				"conversation_id": conversationID,
				"channel_id":      conversation.ChannelID,
				"state":           state,
			},
			Timestamp: time.Now(),
		}
		return s.producer.PublishEvent(ctx, event)
	}

	return nil
}

// SendTypingIndicatorForTenant sends typing state only if the conversation belongs to the tenant.
func (s *MessageService) SendTypingIndicatorForTenant(ctx context.Context, tenantID, conversationID string, isTyping bool) error {
	if _, err := s.getConversationForTenant(ctx, tenantID, conversationID); err != nil {
		return err
	}
	return s.SendTypingIndicator(ctx, conversationID, isTyping)
}

func (s *MessageService) getConversationForTenant(ctx context.Context, tenantID, conversationID string) (*entity.Conversation, error) {
	conversation, err := s.conversationRepo.FindByID(ctx, conversationID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeConversationNotFound, "conversation not found")
	}
	if conversation.TenantID != tenantID {
		return nil, errors.New(errors.ErrCodeConversationNotFound, "conversation not found")
	}
	return conversation, nil
}

// findRecipientForChannel finds the recipient identifier for a given channel type
func findRecipientForChannel(contact *entity.Contact, channelType string) string {
	identity := contact.GetIdentityByChannel(channelType)
	if identity != nil {
		return identity.Identifier
	}
	if contact.Phone != "" {
		return contact.Phone
	}
	if contact.Email != "" {
		return contact.Email
	}
	return ""
}
