package types

import "time"

// ConversationStatus type
type ConversationStatus string

const (
	ConversationStatusOpen     ConversationStatus = "open"
	ConversationStatusPending  ConversationStatus = "pending"
	ConversationStatusResolved ConversationStatus = "resolved"
	ConversationStatusSnoozed  ConversationStatus = "snoozed"
)

// SenderType type
type SenderType string

const (
	SenderTypeContact SenderType = "contact"
	SenderTypeAgent   SenderType = "agent"
	SenderTypeBot     SenderType = "bot"
	SenderTypeSystem  SenderType = "system"
)

// MediaContent in messages
type MediaContent struct {
	URL          string `json:"url"`
	MimeType     string `json:"mimeType"`
	Filename     string `json:"filename,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Caption      string `json:"caption,omitempty"`
	ThumbnailURL string `json:"thumbnailUrl,omitempty"`
}

// LocationContent in messages
type LocationContent struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Name      string  `json:"name,omitempty"`
	Address   string  `json:"address,omitempty"`
}

// ButtonContent in messages
type ButtonContent struct {
	Type    string `json:"type"` // reply, url, call
	Text    string `json:"text"`
	Payload string `json:"payload,omitempty"`
	URL     string `json:"url,omitempty"`
	Phone   string `json:"phone,omitempty"`
}

// AttachmentContent is one ordered attachment in message content
// (webhook linktor-channel-v1 content.attachments[]).
type AttachmentContent struct {
	URL      string `json:"url"`
	Type     string `json:"type,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// AttachmentInput is one already-uploaded attachment accepted by the REST send
// routes under attachments[].
type AttachmentInput struct {
	URL       string `json:"url"`
	Type      string `json:"type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// MessageAttachment is one attachment in the REST message response
// (entity.MessageAttachment JSON), including persisted order and delivery state.
type MessageAttachment struct {
	ID                 string            `json:"id"`
	MessageID          string            `json:"message_id"`
	Type               string            `json:"type"`
	Filename           string            `json:"filename,omitempty"`
	MimeType           string            `json:"mime_type,omitempty"`
	SizeBytes          int64             `json:"size_bytes,omitempty"`
	URL                string            `json:"url"`
	ThumbnailURL       string            `json:"thumbnail_url,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	Position           int               `json:"position"`
	DeliveryStatus     string            `json:"delivery_status,omitempty"`
	DeliveryExternalID string            `json:"delivery_external_id,omitempty"`
	DeliveryError      string            `json:"delivery_error,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
}

// MessageContent is the content block of linktor-channel-v1 message events.
type MessageContent struct {
	Text        string              `json:"text,omitempty"`
	Attachments []AttachmentContent `json:"attachments,omitempty"`
	Location    *LocationContent    `json:"location,omitempty"`
	Buttons     []ButtonContent     `json:"buttons,omitempty"`
}

// Message is a message returned by the REST API: content is a string and
// attachments live at the root of the message.
type Message struct {
	ID             string              `json:"id"`
	ConversationID string              `json:"conversation_id"`
	SenderType     SenderType          `json:"sender_type"`
	SenderID       string              `json:"sender_id,omitempty"`
	ContentType    ContentType         `json:"content_type"`
	Content        string              `json:"content,omitempty"`
	Metadata       map[string]string   `json:"metadata,omitempty"`
	Status         MessageStatus       `json:"status"`
	ExternalID     string              `json:"external_id,omitempty"`
	ErrorMessage   string              `json:"error_message,omitempty"`
	Attachments    []MessageAttachment `json:"attachments,omitempty"`
	SentAt         *time.Time          `json:"sent_at,omitempty"`
	DeliveredAt    *time.Time          `json:"delivered_at,omitempty"`
	ReadAt         *time.Time          `json:"read_at,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
}

// Conversation model
type Conversation struct {
	ID            string                 `json:"id"`
	TenantID      string                 `json:"tenantId"`
	ChannelID     string                 `json:"channelId"`
	ChannelType   ChannelType            `json:"channelType"`
	ContactID     string                 `json:"contactId"`
	Status        ConversationStatus     `json:"status"`
	AssignedTo    string                 `json:"assignedTo,omitempty"`
	AssignedAt    *time.Time             `json:"assignedAt,omitempty"`
	LastMessage   *Message               `json:"lastMessage,omitempty"`
	LastMessageAt *time.Time             `json:"lastMessageAt,omitempty"`
	UnreadCount   int                    `json:"unreadCount"`
	Metadata      map[string]interface{} `json:"metadata,omitempty"`
	Tags          []string               `json:"tags,omitempty"`
	Timestamps
}

// ListConversationsParams for list request
type ListConversationsParams struct {
	PaginationParams
	Status      ConversationStatus `json:"status,omitempty"`
	ChannelID   string             `json:"channelId,omitempty"`
	ChannelType ChannelType        `json:"channelType,omitempty"`
	AssignedTo  string             `json:"assignedTo,omitempty"`
	ContactID   string             `json:"contactId,omitempty"`
	Tags        []string           `json:"tags,omitempty"`
	Search      string             `json:"search,omitempty"`
	SortBy      string             `json:"sortBy,omitempty"`
	SortOrder   string             `json:"sortOrder,omitempty"`
}

// SendMessageInput is the body of POST /conversations/{id}/messages.
type SendMessageInput struct {
	Text        string                 `json:"text,omitempty"` // Temporário: SendText legado até a migração do chamador.
	Content     string                 `json:"content,omitempty"`
	ContentType string                 `json:"content_type,omitempty"`
	Attachments []AttachmentInput      `json:"attachments,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
}

// UpdateConversationInput for updating conversations
type UpdateConversationInput struct {
	Status     ConversationStatus     `json:"status,omitempty"`
	AssignedTo *string                `json:"assignedTo,omitempty"`
	Tags       []string               `json:"tags,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}
