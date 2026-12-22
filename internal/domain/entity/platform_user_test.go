package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlatformRole(t *testing.T) {
	u := NewUser("", "root@example.test", "hash", "Root", UserRoleSuperAdmin)
	b, err := json.Marshal(u)
	require.NoError(t, err)
	require.Contains(t, string(b), `"role":"super_admin"`)
	require.Contains(t, string(b), `"tenant_id":""`)
	require.NotContains(t, SystemRoleNames(), string(u.Role))
	require.Empty(t, SystemRolePermissions(string(u.Role)))
	require.False(t, u.IsAdmin() || u.CanManageUsers() || u.CanManageChannels())
	owner := Role{Permissions: SystemRolePermissions(SystemRoleOwner)}
	require.Contains(t, owner.Permissions, Permission{Resource: "*", Action: ActionManage})
	require.True(t, owner.Has("any", ActionDelete))
}
