//go:build integration

package database

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestPlatformSeed(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	t.Setenv("SEED_RESET_DESTRUCTIVE", "false")
	r := NewUserRepository(db)
	u := entity.NewUser(seedBareTenant(t, ctx, db), "taken@test.org", "unchanged", "Member", entity.UserRoleAgent)
	u.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, u))
	const email = "root@test.org"
	pass := uuid.NewString()
	seed := func(e, p string) {
		t.Helper()
		t.Setenv("SEED_SUPER_ADMIN_EMAIL", e)
		t.Setenv("SEED_SUPER_ADMIN_PASSWORD", p)
		require.NoError(t, db.Seed(ctx))
	}
	count := func(want int) {
		t.Helper()
		var n int
		require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n))
		require.Equal(t, want, n)
	}
	for _, pair := range [][2]string{{"", ""}, {"", pass}, {email, ""}, {u.Email, pass}, {"TAKEN@test.org", pass}, {"not-an-email", pass}, {email, "12345"}} {
		seed(pair[0], pair[1])
		count(1)
	}
	original, err := r.FindByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, u.PasswordHash, original.PasswordHash)
	require.Equal(t, u.Role, original.Role)
	require.Equal(t, u.TenantID, original.TenantID)
	seed(email, pass)
	count(2)
	root := func(password string) *entity.User {
		t.Helper()
		p, err := r.FindByEmail(ctx, email)
		require.NoError(t, err)
		require.Empty(t, p.TenantID)
		require.Equal(t, entity.UserRoleSuperAdmin, p.Role)
		require.Equal(t, entity.UserStatusActive, p.Status)
		require.NoError(t, bcrypt.CompareHashAndPassword([]byte(p.PasswordHash), []byte(password)))
		return p
	}
	p := root(pass)
	seed(email, pass)
	count(2)
	again := root(pass)
	require.Equal(t, p.ID, again.ID)
	require.Equal(t, p.PasswordHash, again.PasswordHash)
	seed(" Root@TEST.org ", pass)
	count(2)
	require.Equal(t, p.ID, root(pass).ID)
	seed("not-an-email", uuid.NewString())
	seed(email, "12345")
	count(2)
	require.Equal(t, p.ID, root(pass).ID)
	require.NoError(t, r.UpdateStatus(ctx, p.ID, p.TenantID, entity.UserStatusInactive))
	stale, err := r.FindByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, entity.UserStatusInactive, stale.Status)
	next := uuid.NewString()
	seed(email, next)
	count(2)
	require.Equal(t, p.ID, root(next).ID)
	// Writes from the detached stale snapshot (login + profile) must not
	// overwrite the password hash and active status reconciled by bootstrap.
	require.NoError(t, r.UpdateLastLogin(ctx, stale.ID, time.Now()))
	staleName := "Stale Profile Write"
	require.NoError(t, r.UpdateProfile(ctx, stale.ID, stale.TenantID, &staleName, nil, nil))
	fresh, err := r.FindByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, entity.UserStatusActive, fresh.Status)
	require.Equal(t, "Stale Profile Write", fresh.Name)
	require.NotNil(t, fresh.LastLoginAt)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(fresh.PasswordHash), []byte(next)))
	seed("", "")
	count(2)
	require.Equal(t, p.ID, root(next).ID)
}

func TestPlatformSeedReservedDemoEmail(t *testing.T) {
	db := platformDB(t, 23)
	t.Setenv("SEED_RESET_DESTRUCTIVE", "false")
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "admin@demo.com")
	t.Setenv("SEED_SUPER_ADMIN_PASSWORD", uuid.NewString())
	require.NoError(t, db.Seed(t.Context()))
	var total, platform int
	require.NoError(t, db.Pool.QueryRow(t.Context(), `SELECT count(*),count(*) FILTER
		(WHERE tenant_id IS NULL AND role='super_admin') FROM users WHERE email='admin@demo.com'`).Scan(&total, &platform))
	require.Equal(t, 1, total)
	require.Equal(t, 1, platform)
}

func TestPlatformSeedResetPreservesPlatform(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	t.Setenv("SEED_RESET_DESTRUCTIVE", "true")
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "root@test.org")
	pass := uuid.NewString()
	t.Setenv("SEED_SUPER_ADMIN_PASSWORD", pass)
	require.NoError(t, db.SeedSuperAdmin(ctx))
	tenantID := seedBareTenant(t, ctx, db)
	r := NewUserRepository(db)
	u := entity.NewUser(tenantID, "member@test.org", "hash", "Member", entity.UserRoleAgent)
	u.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, u))
	tx, err := db.Pool.Begin(ctx)
	require.NoError(t, err)
	require.NoError(t, resetDemoData(ctx, tx))
	require.NoError(t, tx.Commit(ctx))
	root, err := r.FindByEmail(ctx, "root@test.org")
	require.NoError(t, err)
	require.Empty(t, root.TenantID)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(root.PasswordHash), []byte(pass)))
	_, err = r.FindByID(ctx, u.ID)
	var app *apperrors.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, apperrors.ErrCodeUserNotFound, app.Code)
	var tenants int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&tenants))
	require.Zero(t, tenants)
}

func TestPlatformSeedBootstrapVsTenantCreation(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	r := NewUserRepository(db)
	t.Setenv("SEED_RESET_DESTRUCTIVE", "false")

	countMatching := func(email string) int {
		t.Helper()
		var n int
		require.NoError(t, db.Pool.QueryRow(ctx,
			`SELECT count(*) FROM users WHERE LOWER(email)=LOWER($1)`,
			strings.ToLower(strings.TrimSpace(email))).Scan(&n))
		return n
	}
	seed := func(email, pass string) {
		t.Helper()
		t.Setenv("SEED_SUPER_ADMIN_EMAIL", email)
		t.Setenv("SEED_SUPER_ADMIN_PASSWORD", pass)
		require.NoError(t, db.SeedSuperAdmin(ctx))
	}

	t.Run("tenant first makes bootstrap skip", func(t *testing.T) {
		email := "tenant-first@test.org"
		tenantID := seedBareTenant(t, ctx, db)
		u := entity.NewUser(tenantID, email, "hash", "Member", entity.UserRoleAgent)
		u.ID = uuid.NewString()
		require.NoError(t, r.Create(ctx, u))

		seed(strings.ToUpper(email), uuid.NewString())
		require.Equal(t, 1, countMatching(email))
		got, err := r.FindByEmail(ctx, email)
		require.NoError(t, err)
		require.Equal(t, u.ID, got.ID)
		require.Equal(t, tenantID, got.TenantID)
		require.Equal(t, entity.UserRoleAgent, got.Role)
	})

	t.Run("bootstrap first makes tenant create conflict across case", func(t *testing.T) {
		email := "platform-first@test.org"
		pass := uuid.NewString()
		seed(email, pass)

		tenantID := seedBareTenant(t, ctx, db)
		u := entity.NewUser(tenantID, "  "+strings.ToUpper(email)+" ", "hash", "Member", entity.UserRoleAgent)
		u.ID = uuid.NewString()
		err := r.Create(ctx, u)
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app)
		require.Equal(t, apperrors.ErrCodeConflict, app.Code)

		require.Equal(t, 1, countMatching(email))
		got, err := r.FindByEmail(ctx, email)
		require.NoError(t, err)
		require.Equal(t, entity.UserRoleSuperAdmin, got.Role)
		require.Empty(t, got.TenantID)
		require.NoError(t, bcrypt.CompareHashAndPassword([]byte(got.PasswordHash), []byte(pass)))
	})

	t.Run("concurrent bootstrap and tenant create leave one row", func(t *testing.T) {
		email := "concurrent-bootstrap@test.org"
		pass := uuid.NewString()
		t.Setenv("SEED_SUPER_ADMIN_EMAIL", email)
		t.Setenv("SEED_SUPER_ADMIN_PASSWORD", pass)
		tenantID := seedBareTenant(t, ctx, db)
		u := entity.NewUser(tenantID, email, "hash", "Member", entity.UserRoleAgent)
		u.ID = uuid.NewString()

		start := make(chan struct{})
		var wg sync.WaitGroup
		var seedErr, createErr error
		wg.Add(2)
		go func() { defer wg.Done(); <-start; seedErr = db.SeedSuperAdmin(ctx) }()
		go func() { defer wg.Done(); <-start; createErr = r.Create(ctx, u) }()
		close(start)
		wg.Wait()

		require.NoError(t, seedErr)
		require.Equal(t, 1, countMatching(email))
		got, err := r.FindByEmail(ctx, email)
		require.NoError(t, err)
		if createErr == nil {
			// Tenant creation won the lock: bootstrap saw an ineligible row and skipped.
			require.Equal(t, u.ID, got.ID)
			require.Equal(t, tenantID, got.TenantID)
			require.Equal(t, entity.UserRoleAgent, got.Role)
			return
		}
		var app *apperrors.AppError
		require.ErrorAs(t, createErr, &app)
		require.Equal(t, apperrors.ErrCodeConflict, app.Code)
		require.Equal(t, entity.UserRoleSuperAdmin, got.Role)
		require.Empty(t, got.TenantID)
		require.NoError(t, bcrypt.CompareHashAndPassword([]byte(got.PasswordHash), []byte(pass)))
	})
}

func TestPlatformSeedConcurrentReset(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	pass := uuid.NewString()
	t.Setenv("SEED_RESET_DESTRUCTIVE", "true")
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "root@test.org")
	t.Setenv("SEED_SUPER_ADMIN_PASSWORD", pass)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- db.Seed(ctx) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var platform, demo, tenants int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE tenant_id IS NULL AND role='super_admin'),
		count(*) FILTER (WHERE tenant_id IS NOT NULL), count(DISTINCT tenant_id) FILTER (WHERE tenant_id IS NOT NULL)
		FROM users`).Scan(&platform, &demo, &tenants))
	require.Equal(t, 1, platform)
	require.Equal(t, 2, demo)
	require.Equal(t, 1, tenants)
	root, err := NewUserRepository(db).FindByEmail(ctx, "root@test.org")
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(root.PasswordHash), []byte(pass)))
}
