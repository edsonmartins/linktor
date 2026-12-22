package database

import (
	"context"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
)

// MarkAttachmentsDelivered marks the given pending attachments of messageID
// as sent with the provider's id. Idempotent: non-pending rows are untouched.
func (r *MessageRepository) MarkAttachmentsDelivered(ctx context.Context, messageID string, attachmentIDs []string, externalID string) error {
	if len(attachmentIDs) == 1 && attachmentIDs[0] == entity.OutboundPreludeID {
		return r.markOutboundPrelude(ctx, messageID, "sent", externalID, "")
	}
	if len(attachmentIDs) == 0 {
		return nil
	}
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE message_attachments
		SET delivery_status = 'sent',
		    delivery_external_id = NULLIF($3, ''),
		    delivery_error = NULL
		WHERE message_id = $1 AND id = ANY($2) AND delivery_status = 'pending'
	`, messageID, attachmentIDs, externalID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark attachments delivered")
	}
	return nil
}

// MarkAttachmentsFailed marks the given pending attachments as failed with
// errMsg. Idempotent: non-pending rows are untouched.
func (r *MessageRepository) MarkAttachmentsFailed(ctx context.Context, messageID string, attachmentIDs []string, errMsg string) error {
	if len(attachmentIDs) == 1 && attachmentIDs[0] == entity.OutboundPreludeID {
		return r.markOutboundPrelude(ctx, messageID, "failed", "", errMsg)
	}
	if len(attachmentIDs) == 0 {
		return nil
	}
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE message_attachments
		SET delivery_status = 'failed',
		    delivery_error = NULLIF($3, '')
		WHERE message_id = $1 AND id = ANY($2) AND delivery_status = 'pending'
	`, messageID, attachmentIDs, errMsg)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark attachments failed")
	}
	return nil
}

// markOutboundPrelude keeps the first terminal outcome without inserting
// a synthetic row in the public attachments array.
func (r *MessageRepository) markOutboundPrelude(ctx context.Context, messageID, status, externalID, errMsg string) error {
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE messages
		SET outbound_prelude = jsonb_build_object(
			'status', $2::text, 'external_id', $3::text, 'error', $4::text)
		WHERE id = $1 AND outbound_prelude IS NULL
	`, messageID, status, externalID, errMsg)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to mark outbound prelude")
	}
	return nil
}

// AttachmentDeliveryProgress returns a recorded prelude, then every attachment
// in persisted order with its durable status, provider id and failure reason.
// A redelivery uses it to skip resolved items, keep the original caption owner
// and close the message outcome from the accumulated result.
func (r *MessageRepository) AttachmentDeliveryProgress(ctx context.Context, messageID string) ([]entity.AttachmentDeliveryProgress, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT id, status, external_id, error FROM (
			SELECT id::text AS id, delivery_status AS status,
			       COALESCE(delivery_external_id, '') AS external_id,
			       COALESCE(delivery_error, '') AS error, position, created_at
			FROM message_attachments WHERE message_id = $1
			UNION ALL
			SELECT $2::text, outbound_prelude->>'status',
			       outbound_prelude->>'external_id', outbound_prelude->>'error', -1, NULL
			FROM messages WHERE id = $1 AND outbound_prelude IS NOT NULL
		) AS progress
		ORDER BY position, created_at, id
	`, messageID, entity.OutboundPreludeID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query attachment progress")
	}
	defer rows.Close()

	var out []entity.AttachmentDeliveryProgress
	for rows.Next() {
		var p entity.AttachmentDeliveryProgress
		if err := rows.Scan(&p.ID, &p.Status, &p.ExternalID, &p.Error); err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan attachment progress")
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to iterate attachment progress")
	}
	return out, nil
}
