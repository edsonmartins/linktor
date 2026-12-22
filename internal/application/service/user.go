package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/errors"
)

// CreateUserInput represents input for creating a user
type CreateUserInput struct {
	TenantID string
	Email    string
	Password string
	Name     string
	Role     entity.UserRole
}

// UpdateUserInput represents input for updating a user
type UpdateUserInput struct {
	Name      *string
	Role      *entity.UserRole
	AvatarURL *string
	Status    *entity.UserStatus
}

// UserService handles user operations
type UserService struct {
	userRepo   repository.UserRepository
	tenantRepo repository.TenantRepository
}

// NewUserService creates a new user service
func NewUserService(userRepo repository.UserRepository, tenantRepo repository.TenantRepository) *UserService {
	return &UserService{
		userRepo:   userRepo,
		tenantRepo: tenantRepo,
	}
}

// tenantRoleAllowed reports whether the role is delegable through tenant user
// management; owner and super_admin are not.
func tenantRoleAllowed(role entity.UserRole) bool {
	return role == entity.UserRoleAgent || role == entity.UserRoleSupervisor || role == entity.UserRoleAdmin
}

// ensureEmailAvailable normalizes raw and checks global uniqueness through
// FindByEmail, returning the normalized email when it is free.
func (s *UserService) ensureEmailAvailable(ctx context.Context, raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	_, err := s.userRepo.FindByEmail(ctx, email)
	if err == nil {
		return "", errors.New(errors.ErrCodeConflict, "Email already in use")
	}
	if app := errors.GetAppError(err); app != nil && app.Code == errors.ErrCodeUserNotFound {
		return email, nil
	}
	return "", errors.Wrap(err, errors.ErrCodeInternal, "Failed to check email")
}

// Create creates a new user
func (s *UserService) Create(ctx context.Context, input *CreateUserInput) (*entity.User, error) {
	if !tenantRoleAllowed(input.Role) {
		return nil, errors.Validation("Invalid role")
	}

	tenant, err := s.tenantRepo.FindByID(ctx, input.TenantID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}

	return s.createForTenant(ctx, tenant, input)
}

func (s *UserService) createForTenant(ctx context.Context, tenant *entity.Tenant, input *CreateUserInput) (*entity.User, error) {
	if tenant.Limits != nil && tenant.Limits.MaxUsers > 0 {
		count, err := s.userRepo.CountByTenant(ctx, tenant.ID)
		if err != nil {
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to count users")
		}
		if int(count) >= tenant.Limits.MaxUsers {
			return nil, errors.New(errors.ErrCodeQuotaExceeded, "Maximum number of users reached")
		}
	}

	email, err := s.ensureEmailAvailable(ctx, input.Email)
	if err != nil {
		return nil, err
	}

	passwordHash, err := HashPassword(input.Password)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to hash password")
	}

	user := entity.NewUser(tenant.ID, email, passwordHash, input.Name, input.Role)
	user.ID = uuid.New().String()

	if err := s.userRepo.Create(ctx, user); err != nil {
		if errors.IsAppError(err) {
			return nil, err
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to create user")
	}

	return user, nil
}

func (s *UserService) ownerTenant(ctx context.Context, id string) (*entity.Tenant, error) {
	if len(id) != 36 || uuid.Validate(id) != nil {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}
	tenant, err := s.tenantRepo.FindByID(ctx, id)
	if err != nil {
		if errors.IsAppError(err) {
			return nil, err
		}
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}
	return tenant, nil
}

// GetOwnerForTenant returns the tenant owner, including inactive owners.
func (s *UserService) GetOwnerForTenant(ctx context.Context, id string) (*entity.User, error) {
	tenant, err := s.ownerTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.userRepo.FindOwnerByTenant(ctx, tenant.ID)
}

func validateOwnerPassword(pass string) error {
	if utf8.RuneCountInString(pass) < 8 || len(pass) > 72 {
		return errors.Validation("Invalid password")
	}
	return nil
}

// CreateOwnerForTenant creates the platform-managed owner for a tenant.
func (s *UserService) CreateOwnerForTenant(ctx context.Context, id, name, email, pass string) (*entity.User, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.Validation("Name is required")
	}
	if err := validateOwnerPassword(pass); err != nil {
		return nil, err
	}
	tenant, err := s.ownerTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	_, err = s.userRepo.FindOwnerByTenant(ctx, tenant.ID)
	if err == nil {
		return nil, errors.New(errors.ErrCodeConflict, "Tenant already has an owner")
	}
	if e := errors.GetAppError(err); e == nil || e.Code != errors.ErrCodeUserNotFound {
		return nil, err
	}
	return s.createForTenant(ctx, tenant, &CreateUserInput{
		TenantID: tenant.ID,
		Name:     name,
		Email:    email,
		Password: pass,
		Role:     entity.UserRoleOwner,
	})
}

// ResetOwnerPassword updates only the owner password hash.
func (s *UserService) ResetOwnerPassword(ctx context.Context, id, pass string) error {
	if err := validateOwnerPassword(pass); err != nil {
		return err
	}
	u, err := s.GetOwnerForTenant(ctx, id)
	if err != nil {
		return err
	}
	hash, err := HashPassword(pass)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "Failed to hash password")
	}
	return s.userRepo.UpdatePassword(ctx, u.ID, u.TenantID, hash)
}

// SetOwnerStatus activates or deactivates the tenant owner.
func (s *UserService) SetOwnerStatus(ctx context.Context, id string, status entity.UserStatus) (*entity.User, error) {
	if status != entity.UserStatusActive && status != entity.UserStatusInactive {
		return nil, errors.Validation("Invalid status")
	}
	u, err := s.GetOwnerForTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.userRepo.UpdateStatus(ctx, u.ID, u.TenantID, status); err != nil {
		return nil, err
	}
	return s.userRepo.FindOwnerByTenant(ctx, u.TenantID)
}

// UpdateOwnerForTenant updates only the tenant owner name and email.
func (s *UserService) UpdateOwnerForTenant(ctx context.Context, id, name, email string) (*entity.User, error) {
	u, err := s.GetOwnerForTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.Validation("Name is required")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if err := s.userRepo.UpdateProfileNameEmail(ctx, u.ID, u.TenantID, name, email); err != nil {
		return nil, err
	}
	return s.userRepo.FindOwnerByTenant(ctx, u.TenantID)
}

// GetByID returns a user by ID
func (s *UserService) GetByID(ctx context.Context, id string) (*entity.User, error) {
	user, err := s.userRepo.FindByID(ctx, id)
	if err != nil {
		return nil, errors.New(errors.ErrCodeUserNotFound, "User not found")
	}
	return user, nil
}

// GetByTenantAndID returns a user only if it belongs to the tenant.
func (s *UserService) GetByTenantAndID(ctx context.Context, tenantID, id string) (*entity.User, error) {
	user, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if user.TenantID != tenantID {
		return nil, errors.New(errors.ErrCodeUserNotFound, "User not found")
	}
	return user, nil
}

// GetManageableTenantUser returns a user that tenant write operations may
// target: same tenant, not a platform account (super_admin or empty scope)
// and not the tenant owner, which is managed by the platform.
func (s *UserService) GetManageableTenantUser(ctx context.Context, tenantID, id string) (*entity.User, error) {
	user, err := s.GetByTenantAndID(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if tenantID == "" || user.Role == entity.UserRoleSuperAdmin {
		return nil, errors.New(errors.ErrCodeUserNotFound, "User not found")
	}
	if user.Role == entity.UserRoleOwner {
		return nil, errors.Forbidden("Owner account is managed by platform")
	}
	return user, nil
}

// List returns users for a tenant
func (s *UserService) List(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.User, int64, error) {
	if params == nil {
		params = repository.NewListParams()
	}
	return s.userRepo.FindByTenant(ctx, tenantID, params)
}

// Update writes the supplied fields atomically without restoring stale credentials.
func (s *UserService) Update(ctx context.Context, id string, input *UpdateUserInput) (*entity.User, error) {
	user, err := s.userRepo.FindByID(ctx, id)
	if err != nil {
		return nil, errors.New(errors.ErrCodeUserNotFound, "User not found")
	}
	return s.applyUserUpdate(ctx, user, input)
}

// applyUserUpdate performs the field-specific writes on an already-loaded
// user, so authorization and write share a single read.
func (s *UserService) applyUserUpdate(ctx context.Context, user *entity.User, input *UpdateUserInput) (*entity.User, error) {
	var err error
	hasProfile := input.Name != nil || input.Role != nil || input.AvatarURL != nil
	switch {
	case hasProfile && input.Status != nil:
		err = s.userRepo.UpdateProfileWithStatus(ctx, user.ID, user.TenantID, input.Name, input.Role, input.AvatarURL, input.Status)
	case hasProfile:
		err = s.userRepo.UpdateProfile(ctx, user.ID, user.TenantID, input.Name, input.Role, input.AvatarURL)
	case input.Status != nil:
		err = s.userRepo.UpdateStatus(ctx, user.ID, user.TenantID, *input.Status)
	}
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to update user")
	}

	if input.Status != nil {
		user.Status = *input.Status
	}
	if input.Name != nil {
		user.Name = *input.Name
	}
	if input.Role != nil {
		user.Role = *input.Role
	}
	if input.AvatarURL != nil {
		user.AvatarURL = input.AvatarURL
	}

	user.UpdatedAt = time.Now()

	return user, nil
}

// UpdateForTenant updates a user only if it belongs to the tenant.
func (s *UserService) UpdateForTenant(ctx context.Context, tenantID, id string, input *UpdateUserInput) (*entity.User, error) {
	user, err := s.GetManageableTenantUser(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if input.Role != nil && !tenantRoleAllowed(*input.Role) {
		return nil, errors.Validation("Invalid role")
	}
	if input.Status != nil {
		switch *input.Status {
		case entity.UserStatusActive, entity.UserStatusInactive, entity.UserStatusSuspended:
		default:
			return nil, errors.Validation("Invalid status")
		}
	}
	return s.applyUserUpdate(ctx, user, input)
}

// Delete deletes a user (tenant-scoped at the repo layer, INV-001)
func (s *UserService) Delete(ctx context.Context, id, tenantID string) error {
	_, err := s.userRepo.FindByID(ctx, id)
	if err != nil {
		return errors.New(errors.ErrCodeUserNotFound, "User not found")
	}

	return s.deleteUser(ctx, id, tenantID)
}

// deleteUser performs the repo delete shared by Delete and DeleteForTenant.
func (s *UserService) deleteUser(ctx context.Context, id, tenantID string) error {
	if err := s.userRepo.Delete(ctx, id, tenantID); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "Failed to delete user")
	}

	return nil
}

// DeleteForTenant deletes a user only if it belongs to the tenant. The repo
// Delete is scoped by the REQUEST tenantID (not the loaded row's own tenant):
// feeding back user.TenantID would make the SQL guard tautological, defeating
// the defense-in-depth — if GetManageableTenantUser ever returned a
// wrong-tenant row, the guard must still refuse. Consistent with
// BotService.DeleteForTenant.
func (s *UserService) DeleteForTenant(ctx context.Context, tenantID, id string) error {
	user, err := s.GetManageableTenantUser(ctx, tenantID, id)
	if err != nil {
		return err
	}
	return s.deleteUser(ctx, user.ID, tenantID)
}
