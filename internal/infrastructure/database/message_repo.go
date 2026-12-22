package database

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/errors"
)

// MessageRepository implements repository.MessageRepository with PostgreSQL
type MessageRepository struct {
	db *PostgresDB
}

// NewMessageRepository creates a new PostgreSQL message repository
func NewMessageRepository(db *PostgresDB) *MessageRepository {
	return &MessageRepository{db: db}
}

// Create creates a new message
func (r *MessageRepository) Create(ctx context.Context, message *entity.Message) error {
	metadata, err := json.Marshal(message.Metadata)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal metadata")
	}

	reactions, err := marshalReactions(message.Reactions)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal reactions")
	}

	// ON CONFLICT drops a redelivered inbound message atomically (see the
	// uq_messages_conversation_external_id partial index). The predicate must
	// match the index exactly for arbiter inference; outbound rows insert a NULL
	// external_id and never conflict.
	query := `
		INSERT INTO messages (
			id, conversation_id, sender_type, sender_id, content_type, content,
			metadata, status, external_id, error_message, sent_at, delivered_at,
			read_at, created_at, reactions
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (conversation_id, external_id) WHERE external_id IS NOT NULL DO NOTHING
	`

	var senderID *string
	if message.SenderID != "" {
		senderID = &message.SenderID
	}

	tag, err := r.db.Pool.Exec(ctx, query,
		message.ID,
		message.ConversationID,
		string(message.SenderType),
		senderID,
		string(message.ContentType),
		message.Content,
		metadata,
		string(message.Status),
		nullString(message.ExternalID),
		nullString(message.ErrorMessage),
		message.SentAt,
		message.DeliveredAt,
		message.ReadAt,
		message.CreatedAt,
		reactions,
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create message")
	}

	// A zero row count with a provider id means the message was already stored
	// (duplicate delivery). Surface a conflict so callers skip re-processing; the
	// inbound consumer treats it as non-retryable and acks without firing the bot.
	if tag.RowsAffected() == 0 && message.ExternalID != "" {
		return errors.New(errors.ErrCodeConflict, "duplicate message: external_id already exists for conversation")
	}

	return nil
}

const insertMessageQuery = `
	INSERT INTO messages (
		id, conversation_id, sender_type, sender_id, content_type, content,
		metadata, status, external_id, error_message, sent_at, delivered_at,
		read_at, created_at, reactions
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	ON CONFLICT (conversation_id, external_id) WHERE external_id IS NOT NULL DO NOTHING
`

// CreateWithOutboxEvent persists the message and enqueues an outbox event in a
// single transaction — the event exists iff the message committed (transactional
// outbox; a relay publishes it durably). Returns inserted=false for a duplicate
// delivery (the ON CONFLICT no-op), in which case no outbox row is written since
// the original delivery already enqueued one. The event may be nil to persist the
// message without an outbox entry.
func (r *MessageRepository) CreateWithOutboxEvent(ctx context.Context, message *entity.Message, event *entity.OutboxEvent) (bool, error) {
	metadata, err := json.Marshal(message.Metadata)
	if err != nil {
		return false, errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal metadata")
	}

	reactions, err := marshalReactions(message.Reactions)
	if err != nil {
		return false, errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal reactions")
	}

	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return false, errors.Wrap(err, errors.ErrCodeInternal, "failed to begin transaction")
	}
	defer tx.Rollback(ctx)

	var senderID *string
	if message.SenderID != "" {
		senderID = &message.SenderID
	}

	tag, err := tx.Exec(ctx, insertMessageQuery,
		message.ID, message.ConversationID, string(message.SenderType), senderID,
		string(message.ContentType), message.Content, metadata, string(message.Status),
		nullString(message.ExternalID), nullString(message.ErrorMessage),
		message.SentAt, message.DeliveredAt, message.ReadAt, message.CreatedAt, reactions,
	)
	if err != nil {
		return false, errors.Wrap(err, errors.ErrCodeInternal, "failed to create message")
	}

	// Duplicate delivery: the message already exists, so its outbox event was
	// enqueued by the original delivery — nothing more to do.
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	if err := insertOutboxEventTx(ctx, tx, event); err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, errors.Wrap(err, errors.ErrCodeInternal, "failed to commit message transaction")
	}
	return true, nil
}

func (r *MessageRepository) FindMessageConversationID(ctx context.Context, messageID string) (string, error) {
	var id string
	err := r.db.Pool.QueryRow(ctx, `SELECT conversation_id FROM messages WHERE id = $1`, messageID).Scan(&id)
	if err == pgx.ErrNoRows {
		return "", errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}
	if err != nil {
		return "", errors.Wrap(err, errors.ErrCodeInternal, "failed to find message conversation")
	}
	return id, nil
}

// FindByID finds a message by ID
func (r *MessageRepository) FindByID(ctx context.Context, id string) (*entity.Message, error) {
	query := `
		SELECT id, conversation_id, sender_type, sender_id, content_type, content,
		       metadata, status, external_id, error_message, sent_at, delivered_at,
		       read_at, created_at, reactions
		FROM messages
		WHERE id = $1
	`

	message, err := r.scanMessage(r.db.Pool.QueryRow(ctx, query, id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeMessageNotFound, "message not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find message")
	}

	// Load attachments
	attachments, err := r.FindAttachmentsByMessage(ctx, id)
	if err != nil {
		return nil, err
	}
	message.Attachments = attachments

	return message, nil
}

// FindByExternalID finds a message by external ID.
//
// An external id is NOT unique across the platform: the same provider message is stored once per
// channel that received it (two channels paired to the same WhatsApp number, which multi-device
// allows, is the common case). This returns an arbitrary one of them — prefer
// FindByExternalIDInConversation whenever the caller knows which conversation it means.
func (r *MessageRepository) FindByExternalID(ctx context.Context, externalID string) (*entity.Message, error) {
	query := `
		SELECT id, conversation_id, sender_type, sender_id, content_type, content,
		       metadata, status, external_id, error_message, sent_at, delivered_at,
		       read_at, created_at, reactions
		FROM messages
		WHERE external_id = $1
		LIMIT 1
	`

	message, err := r.scanMessage(r.db.Pool.QueryRow(ctx, query, externalID))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeMessageNotFound, "message not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find message")
	}

	return message, nil
}

// FindByExternalIDInConversation finds a message by external ID within one conversation, which is
// what makes the lookup unambiguous when the same provider message exists on several channels.
//
// Returns (nil, nil) when there is no such message: a miss is an ordinary outcome here — a reaction
// may point at a message older than the integration — not an error worth propagating.
func (r *MessageRepository) FindByExternalIDInConversation(
	ctx context.Context, externalID, conversationID string,
) (*entity.Message, error) {
	query := `
		SELECT id, conversation_id, sender_type, sender_id, content_type, content,
		       metadata, status, external_id, error_message, sent_at, delivered_at,
		       read_at, created_at, reactions
		FROM messages
		WHERE external_id = $1 AND conversation_id = $2
		LIMIT 1
	`

	message, err := r.scanMessage(r.db.Pool.QueryRow(ctx, query, externalID, conversationID))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find message")
	}

	return message, nil
}

// FindByConversation finds messages for a conversation with pagination
// LastInboundAt returns when the contact last messaged in the conversation, or
// nil if they never did. Durable source for the 24h-window policy (INV-015).
func (r *MessageRepository) LastInboundAt(ctx context.Context, conversationID string) (*time.Time, error) {
	var last *time.Time
	err := r.db.Pool.QueryRow(ctx,
		`SELECT MAX(created_at) FROM messages WHERE conversation_id = $1 AND sender_type = $2`,
		conversationID, string(entity.SenderTypeContact),
	).Scan(&last)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query last inbound message time")
	}
	return last, nil
}

func (r *MessageRepository) FindLastInbound(ctx context.Context, conversationID string) (*entity.Message, error) {
	query := `
		SELECT id, conversation_id, sender_type, sender_id, content_type, content,
		       metadata, status, external_id, error_message, sent_at, delivered_at,
		       read_at, created_at, reactions
		FROM messages
		WHERE conversation_id = $1 AND sender_type = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`

	message, err := r.scanMessage(r.db.Pool.QueryRow(ctx, query, conversationID, string(entity.SenderTypeContact)))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find last inbound message")
	}
	return message, nil
}

func (r *MessageRepository) FindByConversation(ctx context.Context, conversationID string, params *repository.ListParams) ([]*entity.Message, int64, error) {
	// Count total
	countQuery := `SELECT COUNT(*) FROM messages WHERE conversation_id = $1`
	var total int64
	if err := r.db.Pool.QueryRow(ctx, countQuery, conversationID).Scan(&total); err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count messages")
	}

	// Get messages. The `id` tiebreaker is essential: inbound messages inherit
	// the provider timestamp at second precision, so several messages sent in the
	// same second share an identical created_at. Without a deterministic secondary
	// key Postgres returns tied rows in an arbitrary order that can change between
	// refetches — which made the same message jump around the thread on every
	// realtime refetch. Ordering by id (same direction) makes the order stable.
	dir := sanitizeDirection(params.SortDir)
	query := fmt.Sprintf(`
		SELECT id, conversation_id, sender_type, sender_id, content_type, content,
		       metadata, status, external_id, error_message, sent_at, delivered_at,
		       read_at, created_at, reactions
		FROM messages
		WHERE conversation_id = $1
		ORDER BY %s %s, id %s
		LIMIT $2 OFFSET $3
	`, sanitizeColumn(params.SortBy, "created_at"), dir, dir)

	rows, err := r.db.Pool.Query(ctx, query, conversationID, params.Limit(), params.Offset())
	if err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to query messages")
	}
	defer rows.Close()

	var messages []*entity.Message
	for rows.Next() {
		message, err := r.scanMessageFromRows(rows)
		if err != nil {
			return nil, 0, err
		}
		messages = append(messages, message)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate messages")
	}

	// Load attachments for the whole page in one round trip. Without this the
	// chat list came back with empty Attachments, so image/file messages
	// rendered as nothing (FindByID loads them, but the list query didn't).
	if err := r.attachAttachments(ctx, messages); err != nil {
		return nil, 0, err
	}

	return messages, total, nil
}

// FindPageByConversation returns one page of the conversation, newest first,
// starting just before the cursor (nil = the newest messages).
//
// Keyset, not OFFSET: the thread is read from the bottom up, page after page,
// and OFFSET would make each page re-scan everything above it — the deepest
// scroll paying the highest price, on the biggest conversations. It also skips
// or repeats rows when a message arrives mid-scroll, which is exactly what
// happens in a live chat. The `(created_at, id)` pair is the same one the
// ordering uses, so the cursor lands between two rows and never on a tie.
func (r *MessageRepository) FindPageByConversation(ctx context.Context, conversationID string, before *repository.MessageCursor, limit int) ([]*entity.Message, error) {
	if limit <= 0 {
		limit = 30
	}

	var cursorAt any
	var cursorID any
	if before != nil {
		cursorAt = before.CreatedAt
		cursorID = before.ID
	}

	query := `
		SELECT id, conversation_id, sender_type, sender_id, content_type, content,
		       metadata, status, external_id, error_message, sent_at, delivered_at,
		       read_at, created_at, reactions
		FROM messages
		WHERE conversation_id = $1
		  AND ($2::timestamptz IS NULL OR (created_at, id) < ($2::timestamptz, $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4
	`

	rows, err := r.db.Pool.Query(ctx, query, conversationID, cursorAt, cursorID, limit)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query messages")
	}
	defer rows.Close()

	var messages []*entity.Message
	for rows.Next() {
		message, err := r.scanMessageFromRows(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}

	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate messages")
	}

	if err := r.attachAttachments(ctx, messages); err != nil {
		return nil, err
	}

	return messages, nil
}

// attachAttachments loads attachments for every message in one query (ANY($1))
// and assigns them, avoiding an N+1 per-message lookup.
func (r *MessageRepository) attachAttachments(ctx context.Context, messages []*entity.Message) error {
	if len(messages) == 0 {
		return nil
	}

	ids := make([]string, len(messages))
	byID := make(map[string]*entity.Message, len(messages))
	for i, m := range messages {
		ids[i] = m.ID
		byID[m.ID] = m
	}

	query := `
		SELECT id, message_id, type, filename, mime_type, size_bytes,
		       url, thumbnail_url, metadata, created_at,
		       position, delivery_status, delivery_external_id, delivery_error
		FROM message_attachments
		WHERE message_id = ANY($1)
		ORDER BY message_id, position, created_at, id
	`

	rows, err := r.db.Pool.Query(ctx, query, ids)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to query attachments")
	}
	defer rows.Close()

	for rows.Next() {
		var a entity.MessageAttachment
		var metadata []byte
		var sizeBytes *int64
		var filename, mimeType, thumbnailURL, deliveryExternalID, deliveryError *string

		if err := rows.Scan(
			&a.ID, &a.MessageID, &a.Type, &filename, &mimeType,
			&sizeBytes, &a.URL, &thumbnailURL, &metadata, &a.CreatedAt,
			&a.Position, &a.DeliveryStatus, &deliveryExternalID, &deliveryError,
		); err != nil {
			return errors.Wrap(err, errors.ErrCodeInternal, "failed to scan attachment")
		}

		if sizeBytes != nil {
			a.SizeBytes = *sizeBytes
		}
		if filename != nil {
			a.Filename = *filename
		}
		if mimeType != nil {
			a.MimeType = *mimeType
		}
		if thumbnailURL != nil {
			a.ThumbnailURL = *thumbnailURL
		}
		if deliveryExternalID != nil {
			a.DeliveryExternalID = *deliveryExternalID
		}
		if deliveryError != nil {
			a.DeliveryError = *deliveryError
		}
		if err := json.Unmarshal(metadata, &a.Metadata); err != nil {
			a.Metadata = make(map[string]string)
		}

		if m := byID[a.MessageID]; m != nil {
			att := a
			m.Attachments = append(m.Attachments, &att)
		}
	}

	if err := rows.Err(); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate attachments")
	}

	return nil
}

// Update updates a message
func (r *MessageRepository) Update(ctx context.Context, message *entity.Message) error {
	metadata, err := json.Marshal(message.Metadata)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal metadata")
	}

	reactions, err := marshalReactions(message.Reactions)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal reactions")
	}

	query := `
		UPDATE messages SET
			content_type = $1,
			content = $2,
			metadata = $3,
			status = $4,
			external_id = $5,
			error_message = $6,
			sent_at = $7,
			delivered_at = $8,
			read_at = $9,
			reactions = $10
		WHERE id = $11
	`

	result, err := r.db.Pool.Exec(ctx, query,
		string(message.ContentType),
		message.Content,
		metadata,
		string(message.Status),
		nullString(message.ExternalID),
		nullString(message.ErrorMessage),
		message.SentAt,
		message.DeliveredAt,
		message.ReadAt,
		reactions,
		message.ID,
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update message")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}

	return nil
}

// messageStatusRank returns the monotonic delivery rank of a status. A status
// may only advance to a rank equal to or higher than the one already stored, so
// an out-of-order (redelivered) event cannot regress a message's status. "failed"
// is treated as recoverable (same rank as "sent") so a later successful delivery
// receipt can still advance the message.
func messageStatusRank(status entity.MessageStatus) int {
	switch status {
	case entity.MessageStatusRead:
		return 4
	case entity.MessageStatusDelivered:
		return 3
	case entity.MessageStatusSent, entity.MessageStatusFailed:
		return 2
	case entity.MessageStatusPending:
		return 1
	default:
		return 0
	}
}

// sqlMessageStatusRank is the SQL CASE expression equivalent of messageStatusRank,
// used to compute the rank of the currently stored status inside the guard clause.
const sqlMessageStatusRank = `CASE status
	WHEN 'read' THEN 4
	WHEN 'delivered' THEN 3
	WHEN 'sent' THEN 2
	WHEN 'failed' THEN 2
	WHEN 'pending' THEN 1
	ELSE 0 END`

// UpdateStatus updates only the message status, advancing it monotonically.
// MarkFailedWithBlockedReason marks a message failed and records the
// machine-readable guard-block reason in metadata.blocked_by, so the console
// can distinguish a local delivery-guard block from a provider rejection
// without parsing the error text. "failed" is always writable (a delivery
// failure is never lost). blockedReason must be non-empty.
func (r *MessageRepository) MarkFailedWithBlockedReason(ctx context.Context, id, errorMessage, blockedReason string) error {
	result, err := r.db.Pool.Exec(ctx,
		`UPDATE messages
		 SET status = 'failed',
		     error_message = $2,
		     metadata = jsonb_set(COALESCE(metadata, '{}'::jsonb), '{blocked_by}', to_jsonb($3::text), true)
		 WHERE id = $1`,
		id, errorMessage, blockedReason)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark message blocked")
	}
	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}
	return nil
}

func (r *MessageRepository) UpdateStatus(ctx context.Context, id string, status entity.MessageStatus, errorMessage string) error {
	now := time.Now()

	// "failed" is always writable so a delivery failure is never lost.
	if status == entity.MessageStatusFailed {
		result, err := r.db.Pool.Exec(ctx,
			`UPDATE messages SET status = $1, error_message = $2 WHERE id = $3`,
			string(status), errorMessage, id)
		if err != nil {
			return errors.Wrap(err, errors.ErrCodeInternal, "failed to update message status")
		}
		if result.RowsAffected() == 0 {
			return errors.New(errors.ErrCodeMessageNotFound, "message not found")
		}
		return nil
	}

	// Only advance forward: block writes whose target rank is lower than the
	// rank already persisted (e.g. a redelivered "sent" after "delivered"/"read").
	newRank := messageStatusRank(status)

	var query string
	var args []interface{}
	switch status {
	case entity.MessageStatusSent:
		query = fmt.Sprintf(`UPDATE messages SET status = $1, sent_at = $2 WHERE id = $3 AND (%s) <= $4`, sqlMessageStatusRank)
		args = []interface{}{string(status), now, id, newRank}
	case entity.MessageStatusDelivered:
		query = fmt.Sprintf(`UPDATE messages SET status = $1, delivered_at = $2 WHERE id = $3 AND (%s) <= $4`, sqlMessageStatusRank)
		args = []interface{}{string(status), now, id, newRank}
	case entity.MessageStatusRead:
		query = fmt.Sprintf(`UPDATE messages SET status = $1, read_at = $2 WHERE id = $3 AND (%s) <= $4`, sqlMessageStatusRank)
		args = []interface{}{string(status), now, id, newRank}
	default:
		query = fmt.Sprintf(`UPDATE messages SET status = $1 WHERE id = $2 AND (%s) <= $3`, sqlMessageStatusRank)
		args = []interface{}{string(status), id, newRank}
	}

	// A zero RowsAffected here is expected when the monotonic guard blocks a stale
	// out-of-order event; that is a benign no-op, not a "not found" error.
	if _, err := r.db.Pool.Exec(ctx, query, args...); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update message status")
	}

	return nil
}

// Delete deletes a message
func (r *MessageRepository) Delete(ctx context.Context, id string) error {
	result, err := r.db.Pool.Exec(ctx, "DELETE FROM messages WHERE id = $1", id)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to delete message")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}

	return nil
}

// CountByConversation counts messages in a conversation
func (r *MessageRepository) CountByConversation(ctx context.Context, conversationID string) (int64, error) {
	var count int64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM messages WHERE conversation_id = $1",
		conversationID,
	).Scan(&count)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count messages")
	}

	return count, nil
}

// CountUnreadByConversation counts unread messages in a conversation
func (r *MessageRepository) CountUnreadByConversation(ctx context.Context, conversationID string) (int64, error) {
	var count int64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM messages WHERE conversation_id = $1 AND status != 'read' AND sender_type = 'contact'",
		conversationID,
	).Scan(&count)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count unread messages")
	}

	return count, nil
}

// MarkAsRead marks messages as read up to a given message ID
func (r *MessageRepository) MarkAsRead(ctx context.Context, conversationID string, upToMessageID string) error {
	now := time.Now()
	query := `
		UPDATE messages
		SET status = 'read', read_at = $1
		WHERE conversation_id = $2
		  AND status != 'read'
		  AND sender_type = 'contact'
		  AND created_at <= (SELECT created_at FROM messages WHERE id = $3)
	`

	_, err := r.db.Pool.Exec(ctx, query, now, conversationID, upToMessageID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark messages as read")
	}

	return nil
}

// CreateAttachment creates a message attachment
func (r *MessageRepository) CreateAttachment(ctx context.Context, attachment *entity.MessageAttachment) error {
	metadata, err := json.Marshal(attachment.Metadata)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal metadata")
	}
	status := attachment.DeliveryStatus
	if status == "" {
		status = "pending"
	}

	query := `
		INSERT INTO message_attachments (
			id, message_id, type, filename, mime_type, size_bytes,
			url, thumbnail_url, metadata, created_at,
			position, delivery_status, delivery_external_id, delivery_error
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	`

	_, err = r.db.Pool.Exec(ctx, query,
		attachment.ID,
		attachment.MessageID,
		attachment.Type,
		nullString(attachment.Filename),
		nullString(attachment.MimeType),
		attachment.SizeBytes,
		attachment.URL,
		nullString(attachment.ThumbnailURL),
		metadata,
		attachment.CreatedAt,
		attachment.Position,
		status,
		nullString(attachment.DeliveryExternalID),
		nullString(attachment.DeliveryError),
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create attachment")
	}

	return nil
}

// FindAttachmentsByMessage finds attachments for a message in persisted order.
func (r *MessageRepository) FindAttachmentsByMessage(ctx context.Context, messageID string) ([]*entity.MessageAttachment, error) {
	query := `
		SELECT id, message_id, type, filename, mime_type, size_bytes,
		       url, thumbnail_url, metadata, created_at,
		       position, delivery_status, delivery_external_id, delivery_error
		FROM message_attachments
		WHERE message_id = $1
		ORDER BY position, created_at, id
	`

	rows, err := r.db.Pool.Query(ctx, query, messageID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query attachments")
	}
	defer rows.Close()

	var attachments []*entity.MessageAttachment
	for rows.Next() {
		var a entity.MessageAttachment
		var metadata []byte
		var sizeBytes *int64
		var filename, mimeType, thumbnailURL, deliveryExternalID, deliveryError *string

		err := rows.Scan(
			&a.ID, &a.MessageID, &a.Type, &filename, &mimeType,
			&sizeBytes, &a.URL, &thumbnailURL, &metadata, &a.CreatedAt,
			&a.Position, &a.DeliveryStatus, &deliveryExternalID, &deliveryError,
		)
		if err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan attachment")
		}

		if sizeBytes != nil {
			a.SizeBytes = *sizeBytes
		}
		if filename != nil {
			a.Filename = *filename
		}
		if mimeType != nil {
			a.MimeType = *mimeType
		}
		if thumbnailURL != nil {
			a.ThumbnailURL = *thumbnailURL
		}
		if deliveryExternalID != nil {
			a.DeliveryExternalID = *deliveryExternalID
		}
		if deliveryError != nil {
			a.DeliveryError = *deliveryError
		}

		if err := json.Unmarshal(metadata, &a.Metadata); err != nil {
			a.Metadata = make(map[string]string)
		}

		attachments = append(attachments, &a)
	}

	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate attachments")
	}

	return attachments, nil
}

// scanMessage scans a single message row
func (r *MessageRepository) scanMessage(row pgx.Row) (*entity.Message, error) {
	var m entity.Message
	var senderID, externalID, errorMessage *string
	var metadata, reactions []byte
	var senderType, contentType, status string

	err := row.Scan(
		&m.ID, &m.ConversationID, &senderType, &senderID, &contentType, &m.Content,
		&metadata, &status, &externalID, &errorMessage, &m.SentAt, &m.DeliveredAt,
		&m.ReadAt, &m.CreatedAt, &reactions,
	)
	if err != nil {
		return nil, err
	}

	m.SenderType = entity.SenderType(senderType)
	m.ContentType = entity.ContentType(contentType)
	m.Status = entity.MessageStatus(status)

	if senderID != nil {
		m.SenderID = *senderID
	}
	if externalID != nil {
		m.ExternalID = *externalID
	}
	if errorMessage != nil {
		m.ErrorMessage = *errorMessage
	}

	if err := json.Unmarshal(metadata, &m.Metadata); err != nil {
		m.Metadata = make(map[string]string)
	}

	if err := json.Unmarshal(reactions, &m.Reactions); err != nil {
		m.Reactions = nil
	}

	return &m, nil
}

// scanMessageFromRows scans a message from rows
func (r *MessageRepository) scanMessageFromRows(rows pgx.Rows) (*entity.Message, error) {
	var m entity.Message
	var senderID, externalID, errorMessage *string
	var metadata, reactions []byte
	var senderType, contentType, status string

	err := rows.Scan(
		&m.ID, &m.ConversationID, &senderType, &senderID, &contentType, &m.Content,
		&metadata, &status, &externalID, &errorMessage, &m.SentAt, &m.DeliveredAt,
		&m.ReadAt, &m.CreatedAt, &reactions,
	)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan message")
	}

	m.SenderType = entity.SenderType(senderType)
	m.ContentType = entity.ContentType(contentType)
	m.Status = entity.MessageStatus(status)

	if senderID != nil {
		m.SenderID = *senderID
	}
	if externalID != nil {
		m.ExternalID = *externalID
	}
	if errorMessage != nil {
		m.ErrorMessage = *errorMessage
	}

	if err := json.Unmarshal(metadata, &m.Metadata); err != nil {
		m.Metadata = make(map[string]string)
	}

	if err := json.Unmarshal(reactions, &m.Reactions); err != nil {
		m.Reactions = nil
	}

	return &m, nil
}

// Helper functions

// marshalReactions serializes a message's reactions into a JSONB payload. A nil
// slice is stored as an empty JSON array ("[]") so the column's NOT NULL
// DEFAULT '[]' contract holds and reads never see a SQL NULL.
func marshalReactions(reactions []entity.Reaction) ([]byte, error) {
	if reactions == nil {
		reactions = []entity.Reaction{}
	}
	return json.Marshal(reactions)
}

func nullString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func sanitizeColumn(col, defaultCol string) string {
	allowed := map[string]bool{
		"created_at":   true,
		"updated_at":   true,
		"sent_at":      true,
		"delivered_at": true,
		"read_at":      true,
		"status":       true,
	}
	if allowed[col] {
		return col
	}
	return defaultCol
}

func sanitizeDirection(dir string) string {
	if dir == "asc" || dir == "ASC" {
		return "ASC"
	}
	return "DESC"
}
