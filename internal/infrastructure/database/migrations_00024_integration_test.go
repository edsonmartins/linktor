//go:build integration

package database

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// TestMigration00024Owner especifica a migração 00024
// (users_one_owner_per_tenant): o up cria o índice parcial que rejeita um
// segundo owner no mesmo tenant, o down o remove, e re-aplicar com dados
// violadores deve falhar mantendo a versão 23.
func TestMigration00024Owner(t *testing.T) {
	ctx := t.Context()
	db := platformDB(t, 23)
	p := newGooseProvider(t, db)
	a, b := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)
	check := func(want int64, present bool) {
		v, err := p.GetDBVersion(ctx)
		require.NoError(t, err)
		require.Equal(t, want, v)
		var found bool
		require.NoError(t, db.Pool.QueryRow(ctx,
			`SELECT to_regclass('public.users_one_owner_per_tenant') IS NOT NULL`).Scan(&found))
		require.Equal(t, present, found)
		t.Log(v, found)
	}
	insert := func(id, role string) error {
		_, err := db.Pool.Exec(ctx,
			`INSERT INTO users(tenant_id,email,password_hash,name,role) VALUES($1,$2,'hash','Test',$3)`,
			id, uuid.NewString()+"@test.org", role)
		return err
	}
	check(23, false)
	require.NoError(t, insert(a, "owner"))
	_, err := p.UpTo(ctx, 24)
	require.NoError(t, err)
	check(24, true)
	require.NoError(t, insert(b, "owner"))
	for range 2 {
		require.NoError(t, insert(a, "agent"))
	}
	var pe *pgconn.PgError
	require.ErrorAs(t, insert(a, "owner"), &pe)
	require.Equal(t, "23505", pe.Code)
	require.Equal(t, "users_one_owner_per_tenant", pe.ConstraintName)
	t.Log(pe.Code, pe.ConstraintName)
	_, err = p.DownTo(ctx, 23)
	require.NoError(t, err)
	check(23, false)
	require.NoError(t, insert(a, "owner"))
	_, err = p.UpTo(ctx, 24)
	require.Error(t, err)
	check(23, false)
}
