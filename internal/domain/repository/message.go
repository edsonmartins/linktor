package repository

import (
	"context"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
)

// MessageCursor marks a position in a conversation's thread. It carries the
// same pair the ordering uses — created_at plus id — because inbound messages
// inherit the provider timestamp at second precision and several can share one
// created_at; the id breaks the tie so a page boundary never lands inside a
// group of equal timestamps, dropping or repeating rows.
type MessageCursor struct {
	CreatedAt time.Time
	ID        string
}

// ConversationCursor marks a position in the conversation list. ActivityAt is
// coalesce(last_message_at, created_at) — a conversa sem mensagem nenhuma se
// ordena pela criação —, e o id desempata as que compartilham a marca.
type ConversationCursor struct {
	ActivityAt time.Time
	ID         string
}

// MessageRepository defines the interface for message persistence
type MessageRepository interface {
	// Create creates a new message
	Create(ctx context.Context, message *entity.Message) error

	// CreateWithOutboxEvent persists the message and enqueues an outbox event in
	// one transaction (transactional outbox). Returns inserted=false for a
	// duplicate delivery (no outbox row written). event may be nil.
	CreateWithOutboxEvent(ctx context.Context, message *entity.Message, event *entity.OutboxEvent) (bool, error)

	// FindByID finds a message by ID
	FindByID(ctx context.Context, id string) (*entity.Message, error)

	// FindByExternalID finds a message by external ID (from channel provider).
	//
	// External ids are not unique platform-wide — the same provider message is stored once per
	// channel that received it — so this may return any of them.
	FindByExternalID(ctx context.Context, externalID string) (*entity.Message, error)

	// FindByExternalIDInConversation finds a message by external ID inside one conversation, which
	// disambiguates the lookup above. Returns (nil, nil) when there is no match.
	FindByExternalIDInConversation(ctx context.Context, externalID, conversationID string) (*entity.Message, error)

	// FindByConversation finds messages for a conversation with pagination
	FindByConversation(ctx context.Context, conversationID string, params *ListParams) ([]*entity.Message, int64, error)

	// FindPageByConversation returns one page of the conversation, newest first,
	// starting just before the cursor (nil = the newest messages). Keyset
	// pagination: the thread is read from the bottom up and OFFSET would both
	// re-scan everything above each page and shift under messages arriving
	// mid-scroll.
	FindPageByConversation(ctx context.Context, conversationID string, before *MessageCursor, limit int) ([]*entity.Message, error)

	// LastInboundAt returns when the contact last messaged in the conversation
	// (max created_at with sender_type=contact), or nil if they never did. It
	// is the durable source of truth for the WhatsApp 24h customer-service
	// window (INV-015).
	LastInboundAt(ctx context.Context, conversationID string) (*time.Time, error)

	// FindLastInbound returns the contact's newest message in the conversation,
	// or (nil, nil) when they never wrote. An email reply threads under it.
	FindLastInbound(ctx context.Context, conversationID string) (*entity.Message, error)

	// Update updates a message
	Update(ctx context.Context, message *entity.Message) error

	// UpdateStatus updates only the message status
	UpdateStatus(ctx context.Context, id string, status entity.MessageStatus, errorMessage string) error

	// Delete deletes a message
	Delete(ctx context.Context, id string) error

	// CountByConversation counts messages in a conversation
	CountByConversation(ctx context.Context, conversationID string) (int64, error)

	// CountUnreadByConversation counts unread messages in a conversation
	CountUnreadByConversation(ctx context.Context, conversationID string) (int64, error)

	// MarkAsRead marks messages as read up to a given message ID
	MarkAsRead(ctx context.Context, conversationID string, upToMessageID string) error

	// CreateAttachment creates a message attachment
	CreateAttachment(ctx context.Context, attachment *entity.MessageAttachment) error

	// FindAttachmentsByMessage finds attachments for a message
	FindAttachmentsByMessage(ctx context.Context, messageID string) ([]*entity.MessageAttachment, error)
}

// ConversationRepository defines the interface for conversation persistence
type ConversationRepository interface {
	// Create creates a new conversation
	Create(ctx context.Context, conversation *entity.Conversation) error

	// CreateWithOutboxEvent persists the conversation and enqueues an outbox event
	// in one transaction (transactional outbox). event may be nil.
	CreateWithOutboxEvent(ctx context.Context, conversation *entity.Conversation, event *entity.OutboxEvent) error

	// FindByID finds a conversation by ID
	FindByID(ctx context.Context, id string) (*entity.Conversation, error)

	// FindByTenant finds conversations for a tenant with pagination
	FindByTenant(ctx context.Context, tenantID string, params *ListParams) ([]*entity.Conversation, int64, error)

	// FindByChannel finds conversations for a channel
	FindByChannel(ctx context.Context, channelID string, params *ListParams) ([]*entity.Conversation, int64, error)

	// FindByContact finds conversations for a contact
	FindByContact(ctx context.Context, contactID string, params *ListParams) ([]*entity.Conversation, int64, error)

	// FindByAssignee finds conversations assigned to a user
	FindByAssignee(ctx context.Context, assigneeID string, params *ListParams) ([]*entity.Conversation, int64, error)

	// FindOpenByContactAndChannel finds open conversation for a contact on a channel
	FindOpenByContactAndChannel(ctx context.Context, contactID, channelID string) (*entity.Conversation, error)

	// Update updates a conversation
	Update(ctx context.Context, conversation *entity.Conversation) error

	// UpdateStatus updates only the conversation status
	UpdateStatus(ctx context.Context, id string, status entity.ConversationStatus) error

	// UpdateAssignee updates the conversation assignee
	UpdateAssignee(ctx context.Context, id string, assigneeID *string) error

	// IncrementUnreadCount increments the unread message count
	IncrementUnreadCount(ctx context.Context, id string) error

	// ResetUnreadCount resets the unread message count to zero
	ResetUnreadCount(ctx context.Context, id string) error

	// FindPageByTenant returns one page of the tenant's conversations, most
	// recent activity first, starting just before the cursor (nil = the top).
	// Each conversation carries its last message as a preview.
	FindPageByTenant(ctx context.Context, tenantID string, before *ConversationCursor, limit int, filters map[string]interface{}) ([]*entity.Conversation, error)

	// CountByTenantFiltered counts what a listing with these filters returns.
	CountByTenantFiltered(ctx context.Context, tenantID string, filters map[string]interface{}) (int64, error)

	// Delete deletes a conversation
	Delete(ctx context.Context, id string) error

	// CountByTenant counts conversations for a tenant
	CountByTenant(ctx context.Context, tenantID string) (int64, error)

	// CountByStatus counts conversations by status for a tenant
	CountByStatus(ctx context.Context, tenantID string, status entity.ConversationStatus) (int64, error)

	// CountActiveByUser counts active conversations assigned to a user
	CountActiveByUser(ctx context.Context, userID string) (int64, error)

	// CountWaiting counts waiting conversations with given or higher priority
	CountWaiting(ctx context.Context, tenantID string, minPriority entity.ConversationPriority) (int64, error)
}

// ContactRepository defines the interface for contact persistence
type ContactRepository interface {
	// Create creates a new contact
	Create(ctx context.Context, contact *entity.Contact) error

	// FindByID finds a contact by ID
	FindByID(ctx context.Context, id string) (*entity.Contact, error)

	// FindByTenant finds contacts for a tenant with pagination
	FindByTenant(ctx context.Context, tenantID string, params *ListParams) ([]*entity.Contact, int64, error)

	// FindByEmail finds a contact by email within a tenant
	FindByEmail(ctx context.Context, tenantID, email string) (*entity.Contact, error)

	// FindByPhone finds a contact by phone within a tenant
	FindByPhone(ctx context.Context, tenantID, phone string) (*entity.Contact, error)

	// FindByIdentity finds a contact by channel identity
	FindByIdentity(ctx context.Context, tenantID, channelType, identifier string) (*entity.Contact, error)

	// Update updates a contact
	Update(ctx context.Context, contact *entity.Contact) error

	// Delete deletes a contact
	Delete(ctx context.Context, id string) error

	// CountByTenant counts contacts for a tenant
	CountByTenant(ctx context.Context, tenantID string) (int64, error)

	// AddIdentity adds a channel identity to a contact
	AddIdentity(ctx context.Context, identity *entity.ContactIdentity) error

	// CreateIdentityIfAbsent atomically inserts a channel identity scoped to a
	// tenant. It returns inserted=false (without error) when an identity for the
	// same (tenant_id, channel_type, identifier) already exists, letting the
	// caller resolve the race to the winning contact instead of duplicating it.
	CreateIdentityIfAbsent(ctx context.Context, identity *entity.ContactIdentity) (inserted bool, err error)

	// CreateIdentityIfAbsentWithOutboxEvent is CreateIdentityIfAbsent that, only
	// when it wins the insert, enqueues the given outbox event in the same
	// transaction — tying a "contact created" event to owning the identity. A
	// caller that loses the race (inserted=false) enqueues nothing. event may be nil.
	CreateIdentityIfAbsentWithOutboxEvent(ctx context.Context, identity *entity.ContactIdentity, event *entity.OutboxEvent) (inserted bool, err error)

	// MarkPhoneShared flags a phone identity whose number may belong to someone
	// else now, so it stops leading to this contact and being replied to. at is the
	// time of the message that showed it; an older one never replaces a newer mark.
	MarkPhoneShared(ctx context.Context, contactID, channelType, phone string, at time.Time) error

	// RemoveIdentity removes a channel identity from a contact
	RemoveIdentity(ctx context.Context, contactID, identityID string) error

	// FindIdentitiesByContact finds all identities for a contact
	FindIdentitiesByContact(ctx context.Context, contactID string) ([]*entity.ContactIdentity, error)
}

// ChannelRepository defines the interface for channel persistence
type ChannelRepository interface {
	// Create creates a new channel
	Create(ctx context.Context, channel *entity.Channel) error

	// FindByID finds a channel by ID
	FindByID(ctx context.Context, id string) (*entity.Channel, error)

	// FindByTenant finds channels for a tenant with pagination
	FindByTenant(ctx context.Context, tenantID string, params *ListParams) ([]*entity.Channel, int64, error)

	// FindByType finds channels of a specific type for a tenant
	FindByType(ctx context.Context, tenantID string, channelType entity.ChannelType) ([]*entity.Channel, error)

	// FindAllByType finds channels of a specific type across all tenants. Used by
	// shared inbound endpoints (e.g. a single Teams Bot Framework messaging
	// endpoint serving many tenants) that must resolve the channel from the
	// provider payload rather than from a per-channel URL.
	FindAllByType(ctx context.Context, channelType entity.ChannelType) ([]*entity.Channel, error)

	// FindEnabledByTenant finds enabled channels for a tenant
	FindEnabledByTenant(ctx context.Context, tenantID string) ([]*entity.Channel, error)

	// FindActiveByTenant finds channels that are both enabled AND connected
	FindActiveByTenant(ctx context.Context, tenantID string) ([]*entity.Channel, error)

	// Update updates a channel
	Update(ctx context.Context, channel *entity.Channel) error

	// UpdateEnabled updates only the channel enabled state
	UpdateEnabled(ctx context.Context, id string, enabled bool) error

	// UpdateConnectionStatus updates only the channel connection status
	UpdateConnectionStatus(ctx context.Context, id string, status entity.ConnectionStatus) error

	// UpdateStatus updates the channel status (deprecated, use UpdateEnabled or UpdateConnectionStatus)
	UpdateStatus(ctx context.Context, id string, status entity.ChannelStatus) error

	// Delete deletes a channel
	Delete(ctx context.Context, id string) error

	// CountByTenant counts channels for a tenant
	CountByTenant(ctx context.Context, tenantID string) (int64, error)

	// FindByTypes finds all channels of specific types across all tenants
	FindByTypes(ctx context.Context, types []entity.ChannelType) ([]*entity.Channel, error)

	// FindCoexistenceChannels finds all channels with coexistence enabled
	FindCoexistenceChannels(ctx context.Context) ([]*entity.Channel, error)
}
