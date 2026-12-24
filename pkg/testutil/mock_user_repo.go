package testutil

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/errors"
)

// cloneUser returns a detached copy so callers never alias the stored snapshot.
func cloneUser(u *entity.User) *entity.User {
	if u == nil {
		return nil
	}
	v := *u
	if u.AvatarURL != nil {
		s := *u.AvatarURL
		v.AvatarURL = &s
	}
	if u.LastLoginAt != nil {
		t := *u.LastLoginAt
		v.LastLoginAt = &t
	}
	return &v
}

// MockUserRepository is a mock implementation of repository.UserRepository
type MockUserRepository struct {
	Users       map[string]*entity.User
	ReturnError error
}

// NewMockUserRepository creates a new MockUserRepository
func NewMockUserRepository() *MockUserRepository {
	return &MockUserRepository{
		Users: make(map[string]*entity.User),
	}
}

func (m *MockUserRepository) Create(ctx context.Context, user *entity.User) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Users[user.ID] = cloneUser(user)
	return nil
}

func (m *MockUserRepository) FindByID(ctx context.Context, id string) (*entity.User, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	user, ok := m.Users[id]
	if !ok {
		return nil, fmt.Errorf("user not found: %s", id)
	}
	return cloneUser(user), nil
}

func (m *MockUserRepository) FindByEmail(ctx context.Context, email string) (*entity.User, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	email = strings.TrimSpace(email)
	var found *entity.User
	for _, u := range m.Users {
		if !strings.EqualFold(u.Email, email) {
			continue
		}
		if found == nil || u.TenantID < found.TenantID ||
			(u.TenantID == found.TenantID && u.CreatedAt.Before(found.CreatedAt)) {
			found = u
		}
	}
	if found == nil {
		return nil, errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	return cloneUser(found), nil
}

func (m *MockUserRepository) FindByTenantAndEmail(ctx context.Context, tenantID, email string) (*entity.User, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	for _, u := range m.Users {
		if u.TenantID == tenantID && u.Email == email {
			return cloneUser(u), nil
		}
	}
	return nil, fmt.Errorf("user not found: %s/%s", tenantID, email)
}

func (m *MockUserRepository) FindByTenant(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.User, int64, error) {
	if m.ReturnError != nil {
		return nil, 0, m.ReturnError
	}
	var result []*entity.User
	for _, u := range m.Users {
		if u.TenantID == tenantID {
			result = append(result, cloneUser(u))
		}
	}
	return result, int64(len(result)), nil
}

// Update mirrors the compatibility wrapper over UpdateProfile.
func (m *MockUserRepository) Update(ctx context.Context, user *entity.User) error {
	return m.UpdateProfile(ctx, user.ID, user.TenantID, &user.Name, &user.Role, user.AvatarURL)
}

func (m *MockUserRepository) UpdateProfile(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string) error {
	return m.UpdateProfileWithStatus(ctx, id, tenantID, name, role, avatarURL, nil)
}

func (m *MockUserRepository) UpdateProfileWithStatus(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string, status *entity.UserStatus) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	user, ok := m.Users[id]
	if !ok || user.TenantID != tenantID {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	if name != nil {
		user.Name = *name
	}
	if role != nil {
		user.Role = *role
	}
	if avatarURL != nil {
		s := *avatarURL
		user.AvatarURL = &s
	}
	if status != nil {
		user.Status = *status
	}
	user.UpdatedAt = time.Now()
	return nil
}

func (m *MockUserRepository) UpdatePassword(ctx context.Context, id, tenantID, passwordHash string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	user, ok := m.Users[id]
	if !ok || user.TenantID != tenantID {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	user.PasswordHash = passwordHash
	user.UpdatedAt = time.Now()
	return nil
}

func (m *MockUserRepository) UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	user, ok := m.Users[id]
	if tenantID == "" || !ok || user.TenantID != tenantID {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	for _, u := range m.Users {
		if u.ID != id && strings.EqualFold(u.Email, email) {
			return errors.New(errors.ErrCodeConflict, "Email already in use")
		}
	}
	user.Name = name
	user.Email = email
	user.UpdatedAt = time.Now()
	return nil
}

func (m *MockUserRepository) UpdateStatus(ctx context.Context, id, tenantID string, status entity.UserStatus) error {
	return m.UpdateProfileWithStatus(ctx, id, tenantID, nil, nil, nil, &status)
}

func (m *MockUserRepository) UpdateLastLogin(ctx context.Context, id string, lastLoginAt time.Time) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	user, ok := m.Users[id]
	if !ok {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	t := lastLoginAt
	user.LastLoginAt = &t
	user.UpdatedAt = time.Now()
	return nil
}

func (m *MockUserRepository) Delete(ctx context.Context, id, tenantID string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	delete(m.Users, id)
	return nil
}

func (m *MockUserRepository) CountByTenant(ctx context.Context, tenantID string) (int64, error) {
	if m.ReturnError != nil {
		return 0, m.ReturnError
	}
	var count int64
	for _, u := range m.Users {
		if u.TenantID == tenantID {
			count++
		}
	}
	return count, nil
}

func (m *MockUserRepository) FindAvailableAgents(ctx context.Context, tenantID, channelID string) ([]*entity.User, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	var result []*entity.User
	for _, u := range m.Users {
		if u.TenantID == tenantID && u.Role == entity.UserRoleAgent {
			result = append(result, cloneUser(u))
		}
	}
	return result, nil
}

// MockTenantRepository is a mock implementation of repository.TenantRepository
type MockTenantRepository struct {
	Tenants     map[string]*entity.Tenant
	ReturnError error
}

// NewMockTenantRepository creates a new MockTenantRepository
func NewMockTenantRepository() *MockTenantRepository {
	return &MockTenantRepository{
		Tenants: make(map[string]*entity.Tenant),
	}
}

func (m *MockTenantRepository) Create(ctx context.Context, tenant *entity.Tenant) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Tenants[tenant.ID] = tenant
	return nil
}

func (m *MockTenantRepository) FindByID(ctx context.Context, id string) (*entity.Tenant, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	tenant, ok := m.Tenants[id]
	if !ok {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "tenant not found")
	}
	return tenant, nil
}

func (m *MockTenantRepository) FindBySlug(ctx context.Context, slug string) (*entity.Tenant, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	for _, t := range m.Tenants {
		if t.Slug == slug {
			return t, nil
		}
	}
	return nil, errors.New(errors.ErrCodeTenantNotFound, "tenant not found")
}

func (m *MockTenantRepository) Update(ctx context.Context, tenant *entity.Tenant) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Tenants[tenant.ID] = tenant
	return nil
}

func (m *MockTenantRepository) Delete(ctx context.Context, id string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	delete(m.Tenants, id)
	return nil
}
