package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupUserService() (*UserService, *testutil.MockUserRepository, *testutil.MockTenantRepository) {
	userRepo := testutil.NewMockUserRepository()
	tenantRepo := testutil.NewMockTenantRepository()

	// Add a default tenant
	tenantRepo.Tenants["tenant-1"] = &entity.Tenant{
		ID:       "tenant-1",
		Name:     "Test Tenant",
		Plan:     entity.PlanProfessional,
		Settings: map[string]string{},
	}

	svc := NewUserService(userRepo, tenantRepo)
	return svc, userRepo, tenantRepo
}

func TestUserService_Create(t *testing.T) {
	svc, _, _ := setupUserService()

	user, err := svc.Create(context.Background(), &CreateUserInput{
		TenantID: "tenant-1",
		Email:    "user@example.com",
		Password: "password123",
		Name:     "Test User",
		Role:     entity.UserRoleAgent,
	})

	require.NoError(t, err)
	require.NotNil(t, user)
	assert.NotEmpty(t, user.ID)
	assert.Equal(t, "tenant-1", user.TenantID)
	assert.Equal(t, "user@example.com", user.Email)
	assert.Equal(t, "Test User", user.Name)
	assert.Equal(t, entity.UserRoleAgent, user.Role)
	assert.Equal(t, entity.UserStatusActive, user.Status)
}

func TestUserService_Create_DuplicateEmail(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	// Add existing user
	userRepo.Users["existing"] = &entity.User{
		ID:       "existing",
		TenantID: "tenant-1",
		Email:    "user@example.com",
	}

	_, err := svc.Create(context.Background(), &CreateUserInput{
		TenantID: "tenant-1",
		Email:    "user@example.com",
		Password: "password123",
		Name:     "Duplicate User",
		Role:     entity.UserRoleAgent,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "Email already in use")
}

func TestUserService_Create_TenantNotFound(t *testing.T) {
	svc, _, _ := setupUserService()

	_, err := svc.Create(context.Background(), &CreateUserInput{
		TenantID: "nonexistent",
		Email:    "user@example.com",
		Password: "password123",
		Name:     "Test User",
		Role:     entity.UserRoleAgent,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "Tenant not found")
}

func TestUserService_Create_QuotaExceeded(t *testing.T) {
	svc, userRepo, tenantRepo := setupUserService()

	// Set limits
	tenantRepo.Tenants["tenant-1"].Limits = &entity.TenantLimits{MaxUsers: 1}

	// Add existing user
	userRepo.Users["existing"] = &entity.User{
		ID:       "existing",
		TenantID: "tenant-1",
		Email:    "existing@example.com",
	}

	_, err := svc.Create(context.Background(), &CreateUserInput{
		TenantID: "tenant-1",
		Email:    "new@example.com",
		Password: "password123",
		Name:     "New User",
		Role:     entity.UserRoleAgent,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "Maximum number of users reached")
}

func TestUserService_GetByID(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Name:     "Test User",
	}

	user, err := svc.GetByID(context.Background(), "user-1")
	require.NoError(t, err)
	assert.Equal(t, "user-1", user.ID)
	assert.Equal(t, "Test User", user.Name)
}

func TestUserService_GetByID_NotFound(t *testing.T) {
	svc, _, _ := setupUserService()

	_, err := svc.GetByID(context.Background(), "nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "User not found")
}

func TestUserService_List(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	userRepo.Users["u1"] = &entity.User{ID: "u1", TenantID: "tenant-1", Name: "User 1"}
	userRepo.Users["u2"] = &entity.User{ID: "u2", TenantID: "tenant-1", Name: "User 2"}
	userRepo.Users["u3"] = &entity.User{ID: "u3", TenantID: "other", Name: "Other Tenant User"}

	users, count, err := svc.List(context.Background(), "tenant-1", nil)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
	assert.Len(t, users, 2)
}

func TestUserService_Update(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Name:     "Old Name",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	newName := "New Name"
	newRole := entity.UserRoleAdmin
	user, err := svc.Update(context.Background(), "user-1", &UpdateUserInput{
		Name: &newName,
		Role: &newRole,
	})

	require.NoError(t, err)
	assert.Equal(t, "New Name", user.Name)
	assert.Equal(t, entity.UserRoleAdmin, user.Role)
}

func TestUserService_Update_NotFound(t *testing.T) {
	svc, _, _ := setupUserService()

	name := "New"
	_, err := svc.Update(context.Background(), "nonexistent", &UpdateUserInput{Name: &name})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "User not found")
}

func TestUserService_Delete(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	userRepo.Users["user-1"] = &entity.User{ID: "user-1", TenantID: "tenant-1"}

	err := svc.Delete(context.Background(), "user-1", "tenant-1")
	require.NoError(t, err)
	assert.Empty(t, userRepo.Users)
}

func TestUserService_Delete_NotFound(t *testing.T) {
	svc, _, _ := setupUserService()

	err := svc.Delete(context.Background(), "nonexistent", "tenant-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "User not found")
}

func TestUserService_GetByTenantAndID_CrossTenant(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	// User belongs to tenant B
	userRepo.Users["user-b"] = &entity.User{
		ID:       "user-b",
		TenantID: "tenant-b",
		Name:     "Tenant B User",
	}

	// Admin of tenant A must not see it
	_, err := svc.GetByTenantAndID(context.Background(), "tenant-a", "user-b")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "User not found")
}

func TestUserService_UpdateForTenant_CrossTenantDenied(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	// User belongs to tenant B
	userRepo.Users["user-b"] = &entity.User{
		ID:       "user-b",
		TenantID: "tenant-b",
		Name:     "Tenant B User",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	newName := "Hacked"
	newRole := entity.UserRoleAdmin
	// Admin of tenant A tries to update / escalate a tenant B user
	_, err := svc.UpdateForTenant(context.Background(), "tenant-a", "user-b", &UpdateUserInput{
		Name: &newName,
		Role: &newRole,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "User not found")

	// Ensure the target user was not mutated
	assert.Equal(t, "Tenant B User", userRepo.Users["user-b"].Name)
	assert.Equal(t, entity.UserRoleAgent, userRepo.Users["user-b"].Role)
}

func TestUserService_DeleteForTenant_CrossTenantDenied(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	// User belongs to tenant B
	userRepo.Users["user-b"] = &entity.User{
		ID:       "user-b",
		TenantID: "tenant-b",
		Name:     "Tenant B User",
	}

	// Admin of tenant A tries to delete a tenant B user
	err := svc.DeleteForTenant(context.Background(), "tenant-a", "user-b")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "User not found")

	// Ensure the target user still exists
	assert.NotNil(t, userRepo.Users["user-b"])
}

func TestUserService_UpdateForTenant_SameTenant(t *testing.T) {
	svc, userRepo, _ := setupUserService()

	userRepo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Name:     "Old Name",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	newName := "New Name"
	user, err := svc.UpdateForTenant(context.Background(), "tenant-1", "user-1", &UpdateUserInput{
		Name: &newName,
	})
	require.NoError(t, err)
	assert.Equal(t, "New Name", user.Name)
}

// trackedUserRepo injects profile/status failures and records which write
// methods UserService.Update calls.
type trackedUserRepo struct {
	*testutil.MockUserRepository
	profileErr, statusErr error
	updates               int
	profileUpdates        int
	combinedUpdates       int
	statusCalls           []entity.UserStatus
}

func (r *trackedUserRepo) Update(ctx context.Context, user *entity.User) error {
	r.updates++
	return r.MockUserRepository.Update(ctx, user)
}

func (r *trackedUserRepo) UpdateProfile(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string) error {
	r.profileUpdates++
	return r.MockUserRepository.UpdateProfile(ctx, id, tenantID, name, role, avatarURL)
}

func (r *trackedUserRepo) UpdateProfileWithStatus(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string, status *entity.UserStatus) error {
	r.combinedUpdates++
	if r.profileErr != nil {
		return r.profileErr
	}
	return r.MockUserRepository.UpdateProfileWithStatus(ctx, id, tenantID, name, role, avatarURL, status)
}

func (r *trackedUserRepo) UpdateStatus(ctx context.Context, id, tenantID string, status entity.UserStatus) error {
	r.statusCalls = append(r.statusCalls, status)
	if r.statusErr != nil {
		return r.statusErr
	}
	return r.MockUserRepository.UpdateStatus(ctx, id, tenantID, status)
}

func newTrackedUserService() (*UserService, *trackedUserRepo, *testutil.MockTenantRepository) {
	base := testutil.NewMockUserRepository()
	repo := &trackedUserRepo{MockUserRepository: base}
	tenantRepo := testutil.NewMockTenantRepository()
	return NewUserService(repo, tenantRepo), repo, tenantRepo
}

func TestUserService_Update_FieldSpecificWrites(t *testing.T) {
	svc, repo, _ := newTrackedUserService()
	repo.Users["user-1"] = &entity.User{
		ID:           "user-1",
		TenantID:     "tenant-1",
		Email:        "alice@example.com",
		PasswordHash: "stored-hash",
		Name:         "Old Name",
		Role:         entity.UserRoleAgent,
		Status:       entity.UserStatusActive,
	}

	newName := "New Name"
	user, err := svc.Update(context.Background(), "user-1", &UpdateUserInput{Name: &newName})
	require.NoError(t, err)

	assert.Equal(t, 1, repo.profileUpdates)
	assert.Empty(t, repo.statusCalls)
	assert.Zero(t, repo.updates)
	assert.Equal(t, "New Name", user.Name)
	assert.Equal(t, "New Name", repo.Users["user-1"].Name)
	assert.Equal(t, entity.UserRoleAgent, repo.Users["user-1"].Role)
	assert.Equal(t, entity.UserStatusActive, repo.Users["user-1"].Status)
	assert.Equal(t, "stored-hash", repo.Users["user-1"].PasswordHash)
	assert.Equal(t, "alice@example.com", repo.Users["user-1"].Email)
}

func TestUserService_Update_StatusAndProfile(t *testing.T) {
	svc, repo, _ := newTrackedUserService()
	repo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Name:     "Old Name",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}

	newName := "New Name"
	newStatus := entity.UserStatusInactive
	user, err := svc.Update(context.Background(), "user-1", &UpdateUserInput{Name: &newName, Status: &newStatus})
	require.NoError(t, err)

	assert.Equal(t, 1, repo.combinedUpdates)
	assert.Empty(t, repo.statusCalls)
	assert.Zero(t, repo.profileUpdates)
	assert.Zero(t, repo.updates)
	assert.Equal(t, "New Name", user.Name)
	assert.Equal(t, entity.UserStatusInactive, user.Status)
	assert.Equal(t, "New Name", repo.Users["user-1"].Name)
	assert.Equal(t, entity.UserStatusInactive, repo.Users["user-1"].Status)
}

func TestUserService_Update_RejectedProfileLeavesStatusUnchanged(t *testing.T) {
	svc, repo, _ := newTrackedUserService()
	repo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Name:     "Old Name",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}
	repo.profileErr = errors.New(errors.ErrCodeInternal, "profile write failed")

	newName := "New Name"
	newStatus := entity.UserStatusInactive
	_, err := svc.Update(context.Background(), "user-1", &UpdateUserInput{Name: &newName, Status: &newStatus})
	require.Error(t, err)

	assert.Equal(t, 1, repo.combinedUpdates)
	assert.Empty(t, repo.statusCalls)
	assert.Zero(t, repo.profileUpdates)
	assert.Zero(t, repo.updates)
	assert.Equal(t, "Old Name", repo.Users["user-1"].Name)
	assert.Equal(t, entity.UserStatusActive, repo.Users["user-1"].Status)
}

func TestUserService_Update_StatusOnlyFailure(t *testing.T) {
	svc, repo, _ := newTrackedUserService()
	repo.Users["user-1"] = &entity.User{
		ID:       "user-1",
		TenantID: "tenant-1",
		Name:     "Old Name",
		Role:     entity.UserRoleAgent,
		Status:   entity.UserStatusActive,
	}
	repo.statusErr = errors.New(errors.ErrCodeInternal, "status write failed")

	newStatus := entity.UserStatusInactive
	_, err := svc.Update(context.Background(), "user-1", &UpdateUserInput{Status: &newStatus})
	require.Error(t, err)

	assert.Equal(t, []entity.UserStatus{newStatus}, repo.statusCalls)
	assert.Zero(t, repo.combinedUpdates)
	assert.Zero(t, repo.profileUpdates)
	assert.Equal(t, "Old Name", repo.Users["user-1"].Name)
	assert.Equal(t, entity.UserStatusActive, repo.Users["user-1"].Status)
}

type tenantCreateRepo struct {
	*testutil.MockUserRepository
	lookup string
	writes int
}

func (r *tenantCreateRepo) FindByEmail(ctx context.Context, email string) (*entity.User, error) {
	r.lookup = email
	return r.MockUserRepository.FindByEmail(ctx, email)
}

func (r *tenantCreateRepo) Create(context.Context, *entity.User) error {
	r.writes++
	return errors.New(errors.ErrCodeConflict, "Email already in use")
}

func TestUserService_Create_RepoConflictPropagates(t *testing.T) {
	_, base, tenants := setupUserService()
	repo := &tenantCreateRepo{MockUserRepository: base}
	svc := NewUserService(repo, tenants)
	in := &CreateUserInput{TenantID: "tenant-1", Email: " Taken@Test.Org ", Password: "password123", Name: "User", Role: "agent"}
	_, err := svc.Create(t.Context(), in)
	require.Equal(t, 1, repo.writes)
	require.Equal(t, "taken@test.org", repo.lookup)
	requireTenantError(t, err, errors.ErrCodeConflict, 409)
	repo.ReturnError = errors.New(errors.ErrCodeInternal, "lookup failed")
	_, err = svc.Create(t.Context(), in)
	requireTenantError(t, err, errors.ErrCodeInternal, 500)
	require.Equal(t, 1, repo.writes)
}

func requireTenantError(t *testing.T, err error, code errors.ErrorCode, status int) {
	t.Helper()
	var app *errors.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, code, app.Code)
	require.Equal(t, status, app.StatusCode)
}

func TestTenantLookup(t *testing.T) {
	svc, repo := newTestAuthService()
	u := createTestUser(t, "tenant-1", "Legacy@Test.Org", "password123")
	repo.Users[u.ID] = u
	_, err := repo.FindByEmail(t.Context(), "missing@test.org")
	requireTenantError(t, err, errors.ErrCodeUserNotFound, 404)
	result, err := svc.Login(t.Context(), " LEGACY@test.org ", "password123")
	require.NoError(t, err)
	require.Equal(t, u.ID, result.User.ID)
	require.Equal(t, "Legacy@Test.Org", repo.Users[u.ID].Email)
}

func TestTenantUserCreate(t *testing.T) {
	in := CreateUserInput{TenantID: "tenant-1", Email: " Person@Test.Org ", Password: "password123", Name: "Person", Role: "agent"}
	for _, role := range []entity.UserRole{"owner", "super_admin", "", "unknown"} {
		t.Run("deny-"+string(role), func(t *testing.T) {
			svc, repo, _ := setupUserService()
			bad := in
			bad.Role = role
			_, err := svc.Create(t.Context(), &bad)
			requireTenantError(t, err, errors.ErrCodeValidation, 400)
			require.Empty(t, repo.Users)
		})
	}
	for _, tenant := range []string{"tenant-1", "tenant-2", ""} {
		t.Run("taken-"+tenant, func(t *testing.T) {
			svc, repo, _ := setupUserService()
			role := entity.UserRoleAgent
			if tenant == "" {
				role = entity.UserRoleSuperAdmin
			}
			repo.Users["old"] = &entity.User{ID: "old", TenantID: tenant, Email: "PERSON@test.org", Role: role}
			_, err := svc.Create(t.Context(), &in)
			requireTenantError(t, err, errors.ErrCodeConflict, 409)
			require.Equal(t, "Email already in use", errors.GetAppError(err).Message)
			require.Len(t, repo.Users, 1)
			require.Equal(t, "PERSON@test.org", repo.Users["old"].Email)
		})
	}
	svc, repo, _ := setupUserService()
	u, err := svc.Create(t.Context(), &in)
	require.NoError(t, err)
	require.Equal(t, "person@test.org", repo.Users[u.ID].Email)
}

func TestTenantUserWrites(t *testing.T) {
	svc, repo, _ := newTrackedUserService()
	repo.Users["o"] = &entity.User{ID: "o", TenantID: "a", Role: "owner", Status: "active"}
	repo.Users["u"] = &entity.User{ID: "u", TenantID: "a", Role: "agent", Status: "active"}
	name, role, status := "Edited", entity.UserRoleAdmin, entity.UserStatusInactive
	for _, in := range []UpdateUserInput{{Name: &name}, {Role: &role}, {Status: &status}, {Name: &name, Status: &status}} {
		_, err := svc.UpdateForTenant(t.Context(), "a", "o", &in)
		requireTenantError(t, err, errors.ErrCodeForbidden, 403)
		require.Equal(t, "Owner account is managed by platform", errors.GetAppError(err).Message)
	}
	requireTenantError(t, svc.DeleteForTenant(t.Context(), "a", "o"), errors.ErrCodeForbidden, 403)
	require.Contains(t, repo.Users, "o")
	for _, bad := range []entity.UserRole{"owner", "super_admin", "", "unknown"} {
		_, err := svc.UpdateForTenant(t.Context(), "a", "u", &UpdateUserInput{Role: &bad})
		requireTenantError(t, err, errors.ErrCodeValidation, 400)
	}
	for _, bad := range []entity.UserStatus{"", "deleted"} {
		_, err := svc.UpdateForTenant(t.Context(), "a", "u", &UpdateUserInput{Status: &bad})
		requireTenantError(t, err, errors.ErrCodeValidation, 400)
	}
	require.Zero(t, repo.updates+repo.profileUpdates+repo.combinedUpdates+len(repo.statusCalls))
}
