-- +goose Up
-- Legacy duplicates must be resolved manually before retrying; never delete owners here.
-- SELECT tenant_id FROM users WHERE role='owner' AND tenant_id IS NOT NULL GROUP BY tenant_id HAVING count(*) > 1;
CREATE UNIQUE INDEX IF NOT EXISTS users_one_owner_per_tenant
ON users(tenant_id) WHERE role = 'owner' AND tenant_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS users_one_owner_per_tenant;