//go:build integration

package database

import (
	"testing"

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
