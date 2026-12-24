-- +goose Up
-- Múltiplos anexos ordenados + progresso durável por anexo.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS outbound_prelude JSONB;

ALTER TABLE message_attachments
    ADD COLUMN IF NOT EXISTS position INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS delivery_status TEXT NOT NULL DEFAULT 'pending',
    ADD COLUMN IF NOT EXISTS delivery_external_id TEXT,
    ADD COLUMN IF NOT EXISTS delivery_error TEXT,
    ADD COLUMN IF NOT EXISTS delivery_blocked_reason TEXT;

-- Backfill determinístico dos legados: mesma message_id ordena por
-- (created_at, id) e recebe position 0-based.
WITH numbered AS (
    SELECT id,
           ROW_NUMBER() OVER (PARTITION BY message_id ORDER BY created_at, id) - 1 AS position
    FROM message_attachments
)
UPDATE message_attachments AS a
SET position = numbered.position
FROM numbered
WHERE a.id = numbered.id;

CREATE INDEX IF NOT EXISTS idx_message_attachments_message_position
    ON message_attachments(message_id, position, created_at, id);

-- +goose Down
ALTER TABLE messages DROP COLUMN IF EXISTS outbound_prelude;
DROP INDEX IF EXISTS idx_message_attachments_message_position;
ALTER TABLE message_attachments
    DROP COLUMN IF EXISTS delivery_blocked_reason,
    DROP COLUMN IF EXISTS delivery_error,
    DROP COLUMN IF EXISTS delivery_external_id,
    DROP COLUMN IF EXISTS delivery_status,
    DROP COLUMN IF EXISTS position;