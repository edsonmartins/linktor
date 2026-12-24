//go:build integration

package database

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	app "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

// TestOwnerRepository reproduz a corrida de forma determinística: dois owners
// distintos são inseridos diretamente pelo repo, sem timing de goroutines, e o
// índice users_one_owner_per_tenant (00024) rejeita o segundo no mesmo tenant.
// O owner inativo também ocupa a vaga, cobrindo a lacuna do teste da t1.
func TestOwnerRepository(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 24)
	r := NewUserRepository(db)
	a, b := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)
	add := func(id string, role entity.UserRole) (*entity.User, error) {
		u := entity.NewUser(id, uuid.NewString()+"@test.org", "hash", "Test", role)
		u.ID = uuid.NewString()
		return u, r.Create(ctx, u)
	}
	_, err := add(b, entity.UserRoleAdmin)
	require.NoError(t, err)
	u, err := add(a, entity.UserRoleOwner)
	require.NoError(t, err)
	require.NoError(t, r.UpdateStatus(ctx, u.ID, a, entity.UserStatusInactive))
	_, err = r.FindOwnerByTenant(ctx, b)
	require.Equal(t, app.ErrCodeUserNotFound, app.GetAppError(err).Code)
	_, err = add(b, entity.UserRoleOwner)
	require.NoError(t, err)
	_, err = add(a, entity.UserRoleOwner)
	var ae *app.AppError
	require.ErrorAs(t, err, &ae)
	require.Equal(t, 409, ae.StatusCode)
	require.Equal(t, app.ErrCodeConflict, ae.Code)
	require.Equal(t, "Tenant already has an owner", ae.Message)
	got, err := r.FindOwnerByTenant(ctx, a)
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	require.Equal(t, a, got.TenantID)
	require.Equal(t, entity.UserStatusInactive, got.Status)
}

func TestOwnerRepository_UpdateProfileNameEmail(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 24)
	r := NewUserRepository(db)
	a, b := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)
	if a > b {
		a, b = b, a
	}
	owner := entity.NewUser(a, "owner@test.org", "hash", "Owner", entity.UserRoleOwner)
	owner.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, owner))
	other := entity.NewUser(b, "other@test.org", "hash", "Other", entity.UserRoleOwner)
	other.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, other))
	platform := entity.NewUser("", "root@test.org", "hash", "Root", entity.UserRoleSuperAdmin)
	platform.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, platform))

	conflict := func(err error) {
		t.Helper()
		var ae *app.AppError
		require.ErrorAs(t, err, &ae)
		require.Equal(t, app.ErrCodeConflict, ae.Code)
		require.Equal(t, 409, ae.StatusCode)
		require.Equal(t, "Email already in use", ae.Message)
	}
	require.NoError(t, r.UpdateProfileNameEmail(ctx, owner.ID, a, "Owner", owner.Email))
	for _, email := range []string{"OTHER@test.org", " ROOT@test.org "} {
		conflict(r.UpdateProfileNameEmail(ctx, owner.ID, a, "Rejected", email))
	}

	_, err := db.Pool.Exec(ctx, `UPDATE users SET updated_at = now() - interval '1 hour' WHERE id = $1`, owner.ID)
	require.NoError(t, err)
	before, err := r.FindByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, "Owner", before.Name)
	require.Equal(t, owner.Email, before.Email)

	require.NoError(t, r.UpdateProfileNameEmail(ctx, owner.ID, a, "Renamed", "new@test.org"))
	got, err := r.FindByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, "Renamed", got.Name)
	require.Equal(t, "new@test.org", got.Email)
	require.True(t, got.UpdatedAt.After(before.UpdatedAt))
	require.Equal(t, before.PasswordHash, got.PasswordHash)
	require.Equal(t, before.Role, got.Role)
	require.Equal(t, before.Status, got.Status)

	otherGot, err := r.FindByID(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, "Other", otherGot.Name)
	require.Equal(t, "other@test.org", otherGot.Email)

	// FindByEmail escolhe o owner por a < b, mas o UPDATE deve detectar o outro ID.
	_, err = db.Pool.Exec(ctx, `INSERT INTO users(id, tenant_id, email, password_hash, name, role)
		VALUES ($1, $2, 'new@test.org', 'hash', 'Legacy', 'agent')`, uuid.NewString(), b)
	require.NoError(t, err)
	first, err := r.FindByEmail(ctx, "new@test.org")
	require.NoError(t, err)
	require.Equal(t, owner.ID, first.ID)
	conflict(r.UpdateProfileNameEmail(ctx, owner.ID, a, "Rejected", "NEW@test.org"))

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"wrong tenant", r.UpdateProfileNameEmail(ctx, owner.ID, b, "Hijack", "hijack@test.org")},
		{"missing id", r.UpdateProfileNameEmail(ctx, uuid.NewString(), a, "Hijack", "hijack@test.org")},
		{"platform user", r.UpdateProfileNameEmail(ctx, platform.ID, a, "Hijack", "hijack@test.org")},
		{"empty tenant", r.UpdateProfileNameEmail(ctx, platform.ID, "", "Hijack", "hijack@test.org")},
	} {
		var appErr *app.AppError
		require.ErrorAs(t, tc.err, &appErr, tc.name)
		require.Equal(t, app.ErrCodeUserNotFound, appErr.Code, tc.name)
	}
	after, err := r.FindByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, "Renamed", after.Name)
	require.Equal(t, "new@test.org", after.Email)
	pgot, err := r.FindByID(ctx, platform.ID)
	require.NoError(t, err)
	require.Equal(t, "Root", pgot.Name)
	require.Equal(t, "root@test.org", pgot.Email)

	tx, err := db.Pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	key, err := lockEmail(ctx, tx, " RACE@test.org ")
	require.NoError(t, err)
	results := make(chan error, 2)
	go func() { results <- r.UpdateProfileNameEmail(ctx, owner.ID, a, "First", key) }()
	go func() { results <- r.UpdateProfileNameEmail(ctx, other.ID, b, "Second", "RACE@test.org") }()
	require.Eventually(t, func() bool {
		var waiting int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks held
			JOIN pg_locks waiter USING (locktype, database, classid, objid, objsubid)
			WHERE held.pid = pg_backend_pid() AND held.locktype = 'advisory'
			  AND held.granted AND NOT waiter.granted`).Scan(&waiting)
		return err == nil && waiting == 2
	}, 5*time.Second, 10*time.Millisecond, "both updates must wait for the same email lock")
	require.NoError(t, tx.Commit(ctx))
	one, two := <-results, <-results
	if one != nil {
		one, two = two, one
	}
	require.NoError(t, one)
	conflict(two)
	var count int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE LOWER(email) = $1`, key).Scan(&count))
	require.Equal(t, 1, count)
}
