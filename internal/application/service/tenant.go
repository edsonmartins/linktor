package service

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/errors"
)

// UpdateTenantInput represents input for updating a tenant
type UpdateTenantInput struct {
	Name     *string
	Plan     *entity.Plan
	Settings map[string]string
}

// TenantUsage represents tenant usage statistics
type TenantUsage struct {
	Users             int64                `json:"users"`
	Channels          int64                `json:"channels"`
	Contacts          int64                `json:"contacts"`
	MessagesThisMonth int64                `json:"messages_this_month"`
	Limits            *entity.TenantLimits `json:"limits"`
}

// TenantService handles tenant operations
type TenantService struct {
	tenantRepo  repository.TenantRepository
	userRepo    repository.UserRepository
	channelRepo repository.ChannelRepository
	contactRepo repository.ContactRepository
}

// NewTenantService creates a new tenant service
func NewTenantService(
	tenantRepo repository.TenantRepository,
	userRepo repository.UserRepository,
	channelRepo repository.ChannelRepository,
	contactRepo repository.ContactRepository,
) *TenantService {
	return &TenantService{
		tenantRepo:  tenantRepo,
		userRepo:    userRepo,
		channelRepo: channelRepo,
		contactRepo: contactRepo,
	}
}

// GetByID returns a tenant by ID
func (s *TenantService) GetByID(ctx context.Context, id string) (*entity.Tenant, error) {
	tenant, err := s.tenantRepo.FindByID(ctx, id)
	if err != nil {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}
	return tenant, nil
}

// PlatformTenantInput represents input for a platform-level tenant update.
// Slug, plan and limits are immutable here; nil fields are left untouched.
type PlatformTenantInput struct {
	Name     *string
	Status   *entity.TenantStatus
	Settings map[string]string
}

var tenantSlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func validTenantName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 255
}

func validTenantStatus(st entity.TenantStatus) bool {
	return st == entity.TenantStatusActive || st == entity.TenantStatusSuspended || st == entity.TenantStatusCancelled
}

// Create creates a tenant with the free plan. The slug uniqueness check
// propagates the repository's typed conflict, so the race loser still gets a
// 409 without comparing messages.
func (s *TenantService) Create(ctx context.Context, name, slug string, settings map[string]string) (*entity.Tenant, error) {
	name = strings.TrimSpace(name)
	if !validTenantName(name) || len(slug) > 100 || !tenantSlugPattern.MatchString(slug) {
		return nil, errors.Validation("Invalid tenant name or slug")
	}
	_, err := s.tenantRepo.FindBySlug(ctx, slug)
	if err == nil {
		return nil, errors.Conflict("Tenant slug already exists")
	}
	if app := errors.GetAppError(err); app == nil || app.Code != errors.ErrCodeTenantNotFound {
		return nil, err
	}
	x := entity.NewTenant(name, slug, entity.PlanFree)
	x.ID = uuid.NewString()
	if settings != nil {
		x.Settings = settings
	}
	if err := s.tenantRepo.Create(ctx, x); err != nil {
		return nil, err
	}
	return x, nil
}

// List lists tenants filtered by status and search term, paginated.
func (s *TenantService) List(ctx context.Context, p *repository.ListParams, status entity.TenantStatus, q string) ([]*entity.Tenant, int64, error) {
	if status != "" && !validTenantStatus(status) {
		return nil, 0, errors.Validation("Invalid tenant status")
	}
	return s.tenantRepo.List(ctx, p, status, strings.TrimSpace(q))
}

// GetPlatform returns a tenant by its canonical UUID, without the legacy
// all-errors-are-404 conversion of GetByID.
func (s *TenantService) GetPlatform(ctx context.Context, id string) (*entity.Tenant, error) {
	if len(id) != 36 || uuid.Validate(id) != nil {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}
	return s.tenantRepo.FindByID(ctx, id)
}

// UpdatePlatform applies a platform-level update, preserving slug, plan,
// limits and settings unless replaced, and always advancing UpdatedAt.
func (s *TenantService) UpdatePlatform(ctx context.Context, id string, in PlatformTenantInput) (*entity.Tenant, error) {
	x, err := s.GetPlatform(ctx, id)
	if err != nil {
		return nil, err
	}
	next := *x
	if in.Name != nil {
		next.Name = strings.TrimSpace(*in.Name)
		if !validTenantName(next.Name) {
			return nil, errors.Validation("Invalid tenant name")
		}
	}
	if in.Status != nil {
		if !validTenantStatus(*in.Status) {
			return nil, errors.Validation("Invalid tenant status")
		}
		next.Status = *in.Status
	}
	if in.Settings != nil {
		next.Settings = in.Settings
	}
	next.UpdatedAt = time.Now()
	if err := s.tenantRepo.Update(ctx, &next); err != nil {
		return nil, err
	}
	return &next, nil
}

// Update updates a tenant
func (s *TenantService) Update(ctx context.Context, id string, input *UpdateTenantInput) (*entity.Tenant, error) {
	tenant, err := s.tenantRepo.FindByID(ctx, id)
	if err != nil {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}

	if input.Name != nil {
		tenant.Name = *input.Name
	}
	if input.Plan != nil {
		tenant.Plan = *input.Plan
		tenant.Limits = entity.GetPlanLimits(*input.Plan)
	}
	if input.Settings != nil {
		for k, v := range input.Settings {
			tenant.Settings[k] = v
		}
	}

	tenant.UpdatedAt = time.Now()

	if err := s.tenantRepo.Update(ctx, tenant); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to update tenant")
	}

	return tenant, nil
}

// GetUsage returns tenant usage statistics
func (s *TenantService) GetUsage(ctx context.Context, tenantID string) (*TenantUsage, error) {
	tenant, err := s.tenantRepo.FindByID(ctx, tenantID)
	if err != nil {
		return nil, errors.New(errors.ErrCodeTenantNotFound, "Tenant not found")
	}

	userCount, err := s.userRepo.CountByTenant(ctx, tenantID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "Failed to count users")
	}

	var channelCount, contactCount int64

	if s.channelRepo != nil {
		channelCount, _ = s.channelRepo.CountByTenant(ctx, tenantID)
	}
	if s.contactRepo != nil {
		contactCount, _ = s.contactRepo.CountByTenant(ctx, tenantID)
	}

	return &TenantUsage{
		Users:             userCount,
		Channels:          channelCount,
		Contacts:          contactCount,
		MessagesThisMonth: 0,
		Limits:            tenant.Limits,
	}, nil
}
