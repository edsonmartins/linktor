package nats

import (
	"context"
	"encoding/json"

	"fmt"
	"github.com/msgfy/linktor/internal/infrastructure/metrics"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Publisher defines the interface for publishing messages to NATS
type Publisher interface {
	PublishInbound(ctx context.Context, msg *InboundMessage) error
	PublishOutbound(ctx context.Context, msg *OutboundMessage) error
	PublishStatusUpdate(ctx context.Context, status *StatusUpdate) error
	PublishEvent(ctx context.Context, event *Event) error
	PublishWebhookDelivery(ctx context.Context, webhook *WebhookDelivery) error
}

// Producer publishes messages to NATS JetStream
type Producer struct {
	client *Client
}

// Ensure Producer implements Publisher
var _ Publisher = (*Producer)(nil)

// NewProducer creates a new message producer
func NewProducer(client *Client) *Producer {
	return &Producer{client: client}
}

func (p *Producer) ensureReady() error {
	if p == nil || p.client == nil || p.client.js == nil {
		return fmt.Errorf("nats producer is not connected")
	}
	return nil
}

// InboundMessage represents a message received from an external channel
type InboundMessage struct {
	ID             string `json:"id"`
	TenantID       string `json:"tenant_id"`
	ChannelID      string `json:"channel_id"`
	ChannelType    string `json:"channel_type"`
	ContactID      string `json:"contact_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	ExternalID     string `json:"external_id"`
	ContentType    string `json:"content_type"`
	Content        string `json:"content"`
	// Environment mirrors the channel's environment ("production"|"sandbox",
	// INV-018). Informational for consumers; empty means production (legacy
	// producers). The authoritative value is always the channel's.
	Environment string            `json:"environment,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	Attachments []AttachmentData  `json:"attachments,omitempty"`
	Timestamp   time.Time         `json:"timestamp"`
}

// OutboundMessage represents a message to be sent to an external channel
type OutboundMessage struct {
	ID             string `json:"id"`
	TenantID       string `json:"tenant_id"`
	ChannelID      string `json:"channel_id"`
	ChannelType    string `json:"channel_type"`
	ConversationID string `json:"conversation_id"`
	ContactID      string `json:"contact_id"`
	RecipientID    string `json:"recipient_id"` // External identifier (phone, email, etc.)
	// Environment mirrors the channel's environment (INV-018); see InboundMessage.
	Environment string            `json:"environment,omitempty"`
	ContentType string            `json:"content_type"`
	Content     string            `json:"content"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	Attachments []AttachmentData  `json:"attachments,omitempty"`
	Timestamp   time.Time         `json:"timestamp"`
}

// StatusUpdate represents a message status update
type StatusUpdate struct {
	MessageID    string `json:"message_id"`
	ExternalID   string `json:"external_id,omitempty"`
	ChannelType  string `json:"channel_type"`
	Status       string `json:"status"`
	ErrorMessage string `json:"error_message,omitempty"`
	// BlockedReason, when set, is the machine-readable reason a delivery guard
	// stopped the send locally (allowlist, window_24h, template_rejected) — as
	// opposed to a provider rejection. Persisted into the message so the console
	// can tell a local block from a remote failure without parsing the error
	// text (INV-014: no client-side inference). Empty for provider failures.
	BlockedReason string `json:"blocked_reason,omitempty"`
	// Pricing é o que a Meta diz, no status da Cloud API, sobre a cobrança da
	// mensagem. nil quando o provedor não mandou — "não sei", não "grátis".
	Pricing   *StatusPricing `json:"pricing,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

// StatusPricing é o objeto `pricing` do status da Meta, com os valores dela
// sem tradução (category: marketing, utility, authentication, service, …).
type StatusPricing struct {
	Billable     bool   `json:"billable"`
	PricingModel string `json:"pricing_model,omitempty"`
	Category     string `json:"category,omitempty"`
}

// AttachmentData represents attachment information
type AttachmentData struct {
	ID           string            `json:"id,omitempty"`
	Type         string            `json:"type"`
	URL          string            `json:"url"`
	Filename     string            `json:"filename,omitempty"`
	MimeType     string            `json:"mime_type,omitempty"`
	SizeBytes    int64             `json:"size_bytes,omitempty"`
	ThumbnailURL string            `json:"thumbnail_url,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// Event represents a system event
type Event struct {
	Type      string                 `json:"type"`
	TenantID  string                 `json:"tenant_id"`
	Payload   map[string]interface{} `json:"payload"`
	Timestamp time.Time              `json:"timestamp"`
	// IdempotencyKey, when set, is used as the JetStream message dedup id so a
	// deliberate re-publish (e.g. re-processing a redelivered inbound message)
	// is collapsed server-side within the stream's dedup window instead of
	// producing a duplicate downstream event. Not serialized to consumers.
	IdempotencyKey string `json:"-"`
}

// WebhookDelivery represents a webhook to be delivered
type WebhookDelivery struct {
	ID        string                 `json:"id"`
	TenantID  string                 `json:"tenant_id"`
	ChannelID string                 `json:"channel_id,omitempty"`
	URL       string                 `json:"url"`
	EventType string                 `json:"event_type"`
	Payload   map[string]interface{} `json:"payload,omitempty"`
	// Body carries the exact pre-serialized payload bytes to deliver. When set it
	// is sent verbatim (sign-what-you-send) instead of re-marshaling Payload, so
	// HMAC signatures stay valid across durable redelivery.
	Body       []byte            `json:"body,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	RetryCount int               `json:"retry_count"`
	MaxRetries int               `json:"max_retries"`
	Timestamp  time.Time         `json:"timestamp"`
}

// PublishInbound publishes an inbound message to the stream
func (p *Producer) PublishInbound(ctx context.Context, msg *InboundMessage) error {
	if err := p.ensureReady(); err != nil {
		return err
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal inbound message: %w", err)
	}

	subject := SubjectInbound(msg.ChannelType)
	_, err = p.client.js.Publish(ctx, subject, data,
		jetstream.WithMsgID(msg.ID),
	)
	if err != nil {
		metrics.IncPublishFailure("inbound")
		return fmt.Errorf("failed to publish inbound message: %w", err)
	}

	return nil
}

// PublishOutbound publishes an outbound message to the stream
func (p *Producer) PublishOutbound(ctx context.Context, msg *OutboundMessage) error {
	if err := p.ensureReady(); err != nil {
		return err
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal outbound message: %w", err)
	}

	subject := SubjectOutbound(msg.ChannelType)
	_, err = p.client.js.Publish(ctx, subject, data,
		jetstream.WithMsgID(msg.ID),
	)
	if err != nil {
		metrics.IncPublishFailure("outbound")
		return fmt.Errorf("failed to publish outbound message: %w", err)
	}

	return nil
}

// PublishStatusUpdate publishes a message status update
func (p *Producer) PublishStatusUpdate(ctx context.Context, status *StatusUpdate) error {
	if err := p.ensureReady(); err != nil {
		return err
	}
	data, err := json.Marshal(status)
	if err != nil {
		return fmt.Errorf("failed to marshal status update: %w", err)
	}

	subject := SubjectStatus(status.ChannelType)
	msgID := fmt.Sprintf("%s-%s-%d", status.MessageID, status.Status, status.Timestamp.UnixNano())
	_, err = p.client.js.Publish(ctx, subject, data,
		jetstream.WithMsgID(msgID),
	)
	if err != nil {
		metrics.IncPublishFailure("status")
		return fmt.Errorf("failed to publish status update: %w", err)
	}

	return nil
}

// PublishEvent publishes a system event
func (p *Producer) PublishEvent(ctx context.Context, event *Event) error {
	if err := p.ensureReady(); err != nil {
		return err
	}
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("failed to marshal event: %w", err)
	}

	subject := SubjectEvent(event.Type)
	msgID := event.IdempotencyKey
	if msgID == "" {
		msgID = fmt.Sprintf("%s-%s-%d", event.TenantID, event.Type, event.Timestamp.UnixNano())
	}
	_, err = p.client.js.Publish(ctx, subject, data,
		jetstream.WithMsgID(msgID),
	)
	if err != nil {
		metrics.IncPublishFailure("event")
		return fmt.Errorf("failed to publish event: %w", err)
	}

	return nil
}

// PublishWebhookDelivery publishes a webhook delivery request
func (p *Producer) PublishWebhookDelivery(ctx context.Context, webhook *WebhookDelivery) error {
	if err := p.ensureReady(); err != nil {
		return err
	}
	data, err := json.Marshal(webhook)
	if err != nil {
		return fmt.Errorf("failed to marshal webhook delivery: %w", err)
	}

	subject := SubjectWebhook(webhook.TenantID)
	_, err = p.client.js.Publish(ctx, subject, data,
		jetstream.WithMsgID(webhook.ID),
	)
	if err != nil {
		metrics.IncPublishFailure("webhook")
		return fmt.Errorf("failed to publish webhook delivery: %w", err)
	}

	return nil
}
