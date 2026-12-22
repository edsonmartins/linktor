-- +goose Up
ALTER TABLE users ALTER COLUMN tenant_id DROP NOT NULL;

-- +goose Down
-- Destructive rollback: platform super admins are permanently deleted.
DELETE FROM users WHERE role = 'super_admin' AND tenant_id IS NULL;
ALTER TABLE users ALTER COLUMN tenant_id SET NOT NULL;