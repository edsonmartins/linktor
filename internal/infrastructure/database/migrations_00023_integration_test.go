//go:build integration

package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// platformDB creates a fresh, uniquely named database on the local server and
// migrates it up to the given version. Each invocation owns its own database
// and drops it on cleanup, so no shared destructive schema reset is needed.
func platformDB(t *testing.T, version int64) *PostgresDB {
	t.Helper()
	cfg := testDBConfig(t)
	require.Contains(t, []string{"localhost", "127.0.0.1"}, cfg.Host)
	cfg.Host = "127.0.0.1"

	maintCfg := *cfg
	maintCfg.Database = "postgres"
	maint, err := NewPostgresDB(&maintCfg)
	require.NoError(t, err)
	// Registered first so it runs last (t.Cleanup is LIFO), keeping the
	// maintenance connection usable for dropping the database below.
	t.Cleanup(maint.Close)

	name := "linktor_track_a_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = maint.Pool.Exec(t.Context(), fmt.Sprintf("CREATE DATABASE %s", pgx.Identifier{name}.Sanitize()))
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := maint.Pool.Exec(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", pgx.Identifier{name}.Sanitize())); err != nil {
			t.Logf("cleanup: drop database %s: %v", name, err)
		}
	})

	cfg.Database = name
	db, err := NewPostgresDB(cfg)
	require.NoError(t, err)
	t.Cleanup(db.Close)
	_, err = newGooseProvider(t, db).UpTo(t.Context(), version)
	require.NoError(t, err)
	return db
}

func TestMigration00023Platform(t *testing.T) {
	ctx := t.Context()
	db := platformDB(t, 22)
	p := newGooseProvider(t, db)
	check := func(version int64, nullable string) {
		v, err := p.GetDBVersion(ctx)
		require.NoError(t, err)
		require.Equal(t, version, v)
		var got string
		require.NoError(t, db.Pool.QueryRow(ctx, `SELECT is_nullable FROM information_schema.columns
			WHERE table_schema='public' AND table_name='users' AND column_name='tenant_id'`).Scan(&got))
		require.Equal(t, nullable, got)
		t.Logf("version=%d nullable=%s", v, got)
	}
	check(22, "NO")
	a := seedBareTenant(t, ctx, db)
	_, err := db.Pool.Exec(ctx, `INSERT INTO users(tenant_id,email,password_hash,name,role)
		VALUES ($1,'member@test.org','h','A','agent'),($1,'legacy@test.org','h','B','super_admin')`, a)
	require.NoError(t, err)
	_, err = p.UpTo(ctx, 23)
	require.NoError(t, err)
	check(23, "YES")
	const insert = `INSERT INTO users(tenant_id,email,password_hash,name,role)
		VALUES (NULL,'platform@test.org','h','Root','super_admin')`
	_, err = db.Pool.Exec(ctx, insert)
	require.NoError(t, err)
	_, err = p.DownTo(ctx, 22)
	require.NoError(t, err)
	check(22, "NO")
	var total, kept int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE tenant_id=$1) FROM users`, a).Scan(&total, &kept))
	require.Equal(t, 2, total)
	require.Equal(t, 2, kept)
	_, err = db.Pool.Exec(ctx, insert)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23502", pgErr.Code)
}
