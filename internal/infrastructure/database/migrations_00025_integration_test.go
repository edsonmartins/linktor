//go:build integration

package database

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// TestMigration00025ContactIdentityNotEmpty especifica a migração 00025: aplica
// com identidade vazia já gravada (sem apagar nem alterar a linha), recusa
// identidade vazia nova e o down remove a regra.
func TestMigration00025ContactIdentityNotEmpty(t *testing.T) {
	ctx := t.Context()
	db := platformDB(t, 24)
	p := newGooseProvider(t, db)
	tenant := seedBareTenant(t, ctx, db)

	insert := func(identifier string) error {
		contactID := uuid.NewString()
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO contacts(id, tenant_id) VALUES($1, $2)`, contactID, tenant); err != nil {
			return err
		}
		_, err := db.Pool.Exec(ctx,
			`INSERT INTO contact_identities(id, contact_id, tenant_id, channel_type, identifier)
			 VALUES($1, $2, $3, 'whatsapp_official', $4)`,
			uuid.NewString(), contactID, tenant, identifier)
		return err
	}

	require.NoError(t, insert(""))

	_, err := p.UpTo(ctx, 25)
	require.NoError(t, err)

	var legacy int
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM contact_identities WHERE identifier = ''`).Scan(&legacy))
	require.Equal(t, 1, legacy)

	var pe *pgconn.PgError
	require.ErrorAs(t, insert(" "), &pe)
	require.Equal(t, "23514", pe.Code)
	require.Equal(t, "contact_identities_identifier_not_empty", pe.ConstraintName)
	require.NoError(t, insert("BR.13491208655302741918"))

	_, err = p.DownTo(ctx, 24)
	require.NoError(t, err)
	require.NoError(t, insert(" "))
}
