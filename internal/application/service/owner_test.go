package service

import (
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	app "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestOwnerService(t *testing.T) {
	ctx := t.Context()
	users, tenants := testutil.NewMockUserRepository(), testutil.NewMockTenantRepository()
	s := NewUserService(users, tenants)
	a, b := uuid.NewString(), uuid.NewString()
	for _, id := range []string{a, b} {
		x := entity.NewTenant("Test", id, entity.PlanFree)
		x.ID = id
		require.NoError(t, tenants.Create(ctx, x))
	}
	code := func(err error, want app.ErrorCode) {
		t.Helper()
		var e *app.AppError
		require.ErrorAs(t, err, &e)
		require.Equal(t, want, e.Code)
	}
	create := func(id, email, pass string) (*entity.User, error) {
		return s.CreateOwnerForTenant(ctx, id, " Maria ", email, pass)
	}
	_, err := create(uuid.NewString(), "x@test.org", "12345678")
	code(err, app.ErrCodeTenantNotFound)
	_, err = create(a, "x@test.org", "1234567")
	code(err, app.ErrCodeValidation)
	code(s.ResetOwnerPassword(ctx, a, "12345678"), app.ErrCodeUserNotFound)
	_, err = s.SetOwnerStatus(ctx, a, entity.UserStatusActive)
	code(err, app.ErrCodeUserNotFound)
	u, err := create(a, " Maria@Test.org ", "12345678")
	require.NoError(t, err)
	require.Equal(t, "maria@test.org", u.Email)
	require.Equal(t, "Maria", u.Name)
	require.Equal(t, a, u.TenantID)
	require.Equal(t, entity.UserRoleOwner, u.Role)
	require.Equal(t, entity.UserStatusActive, u.Status)
	n, err := users.CountByTenant(ctx, a)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	initial := u.PasswordHash
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(initial), []byte("12345678")))
	auth := NewAuthService(users, &config.JWTConfig{Secret: uuid.NewString(), Issuer: "test", AccessTokenTTL: 15, RefreshTokenTTL: 168}, tenants)
	login := func(pass string, ok bool) {
		t.Helper()
		result, err := auth.Login(ctx, "MARIA@test.org", pass)
		if !ok {
			code(err, app.ErrCodeInvalidCredentials)
			return
		}
		require.NoError(t, err)
		require.NotEmpty(t, result.AccessToken)
		require.Equal(t, a, result.User.TenantID)
		require.Equal(t, entity.UserRoleOwner, result.User.Role)
		role := entity.Role{Permissions: entity.SystemRolePermissions(string(result.User.Role))}
		require.Contains(t, role.Permissions, entity.Permission{Resource: "*", Action: "manage"})
		require.True(t, role.Has("any-resource", "delete"))
	}
	login("12345678", true)
	_, err = create(b, " MARIA@test.org ", "12345678")
	code(err, app.ErrCodeConflict)
	code(s.ResetOwnerPassword(ctx, a, "1234567"), app.ErrCodeValidation)
	require.NoError(t, s.ResetOwnerPassword(ctx, a, "abcdefgh"))
	require.NotEqual(t, initial, users.Users[u.ID].PasswordHash)
	login("12345678", false)
	login("abcdefgh", true)
	_, err = s.SetOwnerStatus(ctx, a, "suspended")
	code(err, app.ErrCodeValidation)
	_, err = s.SetOwnerStatus(ctx, a, entity.UserStatusInactive)
	require.NoError(t, err)
	login("abcdefgh", false)
	_, err = create(a, "new@test.org", "12345678")
	code(err, app.ErrCodeConflict)
	_, err = s.SetOwnerStatus(ctx, a, entity.UserStatusActive)
	require.NoError(t, err)
	login("abcdefgh", true)
	for i := 0; i < tenants.Tenants[b].Limits.MaxUsers; i++ {
		id := uuid.NewString()
		users.Users[id] = &entity.User{ID: id, TenantID: b, Role: entity.UserRoleAgent}
	}
	_, err = create(b, "other@test.org", "12345678")
	code(err, app.ErrCodeQuotaExceeded)
	users.ReturnError = app.Internal("db")
	_, err = create(b, "other@test.org", "12345678")
	code(err, app.ErrCodeInternal)
}
