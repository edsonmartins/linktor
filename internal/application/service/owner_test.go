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
	root := &entity.User{ID: "root", TenantID: "", Name: "Root", Email: "root@test.org", Role: entity.UserRoleSuperAdmin}
	users.Users[root.ID] = root
	code(users.UpdateProfileNameEmail(ctx, root.ID, "", "Hijack", "hijack@test.org"), app.ErrCodeUserNotFound)
	require.Equal(t, "Root", users.Users[root.ID].Name)
	require.Equal(t, "root@test.org", users.Users[root.ID].Email)
	require.Zero(t, users.Users[root.ID].UpdatedAt)

	users.Users["taken"] = &entity.User{ID: "taken", TenantID: b, Email: "taken@test.org", Role: entity.UserRoleAgent}
	_, err = s.UpdateOwnerForTenant(ctx, uuid.NewString(), "Ana", "ana@test.org")
	code(err, app.ErrCodeTenantNotFound)
	_, err = s.UpdateOwnerForTenant(ctx, b, "Ana", "ana@test.org")
	code(err, app.ErrCodeUserNotFound)
	_, err = s.UpdateOwnerForTenant(ctx, a, "   ", "ana@test.org")
	code(err, app.ErrCodeValidation)
	_, err = s.UpdateOwnerForTenant(ctx, a, "Ana", " TAKEN@test.org ")
	code(err, app.ErrCodeConflict)
	beforeHash := users.Users[u.ID].PasswordHash
	updated, err := s.UpdateOwnerForTenant(ctx, a, " Maria Editada ", " MARIA@test.org ")
	require.NoError(t, err)
	require.Equal(t, "Maria Editada", updated.Name)
	require.Equal(t, "maria@test.org", updated.Email)
	require.Equal(t, entity.UserRoleOwner, updated.Role)
	require.Equal(t, entity.UserStatusActive, updated.Status)
	require.Equal(t, beforeHash, updated.PasswordHash)

	// Duplicado legado: FindByEmail devolve o próprio owner, mas outro usuário
	// também usa o e-mail e o update deve ser recusado.
	users.Users["legacy"] = &entity.User{ID: "legacy", TenantID: "zzz", Email: "maria@test.org", Role: entity.UserRoleAgent}
	found, err := users.FindByEmail(ctx, "maria@test.org")
	require.NoError(t, err)
	require.Equal(t, u.ID, found.ID)
	_, err = s.UpdateOwnerForTenant(ctx, a, "Maria Editada", " MARIA@test.org ")
	code(err, app.ErrCodeConflict)

	updated, err = s.UpdateOwnerForTenant(ctx, a, "Ana", " ANA@Test.Org ")
	require.NoError(t, err)
	require.Equal(t, "Ana", updated.Name)
	require.Equal(t, "ana@test.org", updated.Email)
	require.Equal(t, beforeHash, updated.PasswordHash)
	require.Equal(t, "ana@test.org", users.Users[u.ID].Email)
	result, err := auth.Login(ctx, "ANA@test.org", "abcdefgh")
	require.NoError(t, err)
	require.Equal(t, a, result.User.TenantID)
	_, err = auth.Login(ctx, "maria@test.org", "abcdefgh")
	code(err, app.ErrCodeInvalidCredentials)
	users.ReturnError = app.Internal("db")
	_, err = create(b, "other@test.org", "12345678")
	code(err, app.ErrCodeInternal)
}
