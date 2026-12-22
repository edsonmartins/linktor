package testutil

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	app "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

// TestMockOwner specifies the owner-lookup contract of MockUserRepository:
// only the owner role counts (admin in tenant B is not found), an inactive
// owner still occupies the slot, the returned user is a detached copy, and
// ReturnError takes precedence over any lookup.
func TestMockOwner(t *testing.T) {
	m, ctx := NewMockUserRepository(), t.Context()
	m.Users["a"] = &entity.User{ID: "a", TenantID: "A", Role: entity.UserRoleOwner, Status: entity.UserStatusInactive}
	m.Users["b"] = &entity.User{ID: "b", TenantID: "B", Role: entity.UserRoleAdmin}
	_, err := m.FindOwnerByTenant(ctx, "B")
	require.Equal(t, app.ErrCodeUserNotFound, app.GetAppError(err).Code)
	u, err := m.FindOwnerByTenant(ctx, "A")
	require.NoError(t, err)
	require.Equal(t, "a", u.ID)
	u.Name = "changed"
	require.Empty(t, m.Users["a"].Name)
	m.ReturnError = context.Canceled
	_, err = m.FindOwnerByTenant(ctx, "A")
	require.ErrorIs(t, err, context.Canceled)
}
