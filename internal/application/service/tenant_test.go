package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTenantService() (*TenantService, *testutil.MockTenantRepository, *testutil.MockUserRepository) {
	tenantRepo := testutil.NewMockTenantRepository()
	userRepo := testutil.NewMockUserRepository()
	channelRepo := testutil.NewMockChannelRepository()
	contactRepo := testutil.NewMockContactRepository()

	svc := NewTenantService(tenantRepo, userRepo, channelRepo, contactRepo)
	return svc, tenantRepo, userRepo
}

func TestTenantService_GetByID(t *testing.T) {
	svc, tenantRepo, _ := setupTenantService()

	tenantRepo.Tenants["t1"] = &entity.Tenant{
		ID:       "t1",
		Name:     "Acme Corp",
		Plan:     entity.PlanProfessional,
		Settings: map[string]string{},
	}

	tenant, err := svc.GetByID(context.Background(), "t1")
	require.NoError(t, err)
	assert.Equal(t, "t1", tenant.ID)
	assert.Equal(t, "Acme Corp", tenant.Name)
}

func TestTenantService_GetByID_NotFound(t *testing.T) {
	svc, _, _ := setupTenantService()

	_, err := svc.GetByID(context.Background(), "nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Tenant not found")
}

func TestTenantService_Update(t *testing.T) {
	svc, tenantRepo, _ := setupTenantService()

	tenantRepo.Tenants["t1"] = &entity.Tenant{
		ID:       "t1",
		Name:     "Old Name",
		Plan:     entity.PlanFree,
		Settings: map[string]string{"key": "value"},
	}

	newName := "New Name"
	newPlan := entity.PlanProfessional
	tenant, err := svc.Update(context.Background(), "t1", &UpdateTenantInput{
		Name:     &newName,
		Plan:     &newPlan,
		Settings: map[string]string{"extra": "data"},
	})

	require.NoError(t, err)
	assert.Equal(t, "New Name", tenant.Name)
	assert.Equal(t, entity.PlanProfessional, tenant.Plan)
	assert.NotNil(t, tenant.Limits) // Plan change sets limits
	assert.Equal(t, "value", tenant.Settings["key"])
	assert.Equal(t, "data", tenant.Settings["extra"])
}

func TestTenantService_Update_NotFound(t *testing.T) {
	svc, _, _ := setupTenantService()

	name := "New"
	_, err := svc.Update(context.Background(), "nonexistent", &UpdateTenantInput{Name: &name})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Tenant not found")
}

func TestTenantService_GetUsage(t *testing.T) {
	svc, tenantRepo, userRepo := setupTenantService()

	tenantRepo.Tenants["t1"] = &entity.Tenant{
		ID:       "t1",
		Name:     "Test",
		Plan:     entity.PlanProfessional,
		Limits:   entity.GetPlanLimits(entity.PlanProfessional),
		Settings: map[string]string{},
	}

	userRepo.Users["u1"] = &entity.User{ID: "u1", TenantID: "t1"}
	userRepo.Users["u2"] = &entity.User{ID: "u2", TenantID: "t1"}

	usage, err := svc.GetUsage(context.Background(), "t1")
	require.NoError(t, err)
	assert.Equal(t, int64(2), usage.Users)
	assert.NotNil(t, usage.Limits)
}

func TestTenantService_GetUsage_NotFound(t *testing.T) {
	svc, _, _ := setupTenantService()

	_, err := svc.GetUsage(context.Background(), "nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Tenant not found")
}

// tenantRaceRepo simula a corrida em que outra requisição ganha o INSERT do
// slug: o repositório devolve conflito tipado, que o serviço deve propagar.
type tenantRaceRepo struct {
	repository.TenantRepository
}

func (tenantRaceRepo) Create(context.Context, *entity.Tenant) error {
	return apperrors.Conflict("duplicate")
}

func TestTenantPlatform(t *testing.T) {
	s, r, _ := setupTenantService()
	ctx := t.Context()
	x, err := s.Create(ctx, " Acme ", "acme", nil)
	require.NoError(t, err)
	require.NoError(t, uuid.Validate(x.ID))
	require.Equal(t, "Acme", x.Name)
	require.Equal(t, entity.PlanFree, x.Plan)
	require.Equal(t, entity.TenantStatusActive, x.Status)
	require.Equal(t, entity.GetPlanLimits(entity.PlanFree), x.Limits)
	require.Equal(t, map[string]string{}, x.Settings)
	require.Equal(t, x, r.Tenants[x.ID])
	_, err = s.Create(ctx, "Dup", "acme", nil)
	require.Equal(t, apperrors.ErrCodeConflict, apperrors.GetAppError(err).Code)
	race := NewTenantService(tenantRaceRepo{r}, nil, nil, nil)
	_, err = race.Create(ctx, "Race", "race", nil)
	require.Equal(t, apperrors.ErrCodeConflict, apperrors.GetAppError(err).Code)
	xs, n, err := s.List(ctx, repository.NewListParams(), "active", "  ACME ")
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, []*entity.Tenant{x}, xs)
	x.Plan = entity.PlanProfessional
	x.Limits = &entity.TenantLimits{MaxUsers: 73}
	x.Settings = map[string]string{"old": "stay"}
	x.UpdatedAt = time.Unix(1, 0)
	for _, st := range []entity.TenantStatus{"suspended", "active", "cancelled"} {
		got, err := s.UpdatePlatform(ctx, x.ID, PlatformTenantInput{Status: &st})
		require.NoError(t, err)
		require.Equal(t, st, got.Status)
		require.Equal(t, "acme", got.Slug)
		require.Equal(t, entity.PlanProfessional, got.Plan)
		require.Equal(t, &entity.TenantLimits{MaxUsers: 73}, got.Limits)
		require.Equal(t, map[string]string{"old": "stay"}, got.Settings)
		require.True(t, got.UpdatedAt.After(time.Unix(1, 0)))
	}
	r.ReturnError = apperrors.Internal("offline")
	_, err = s.Create(ctx, "Busy", "busy", nil)
	require.ErrorIs(t, err, r.ReturnError)
	_, err = s.GetPlatform(ctx, x.ID)
	require.ErrorIs(t, err, r.ReturnError)
	_, err = s.UpdatePlatform(ctx, x.ID, PlatformTenantInput{})
	require.ErrorIs(t, err, r.ReturnError)
	_, _, err = s.List(ctx, repository.NewListParams(), "", "")
	require.ErrorIs(t, err, r.ReturnError)
}

func TestTenantPlatformValidation(t *testing.T) {
	s, r, _ := setupTenantService()
	for _, v := range [][2]string{
		{" ", "ok"},
		{strings.Repeat("é", 256), "ok"},
		{"X", ""},
		{"X", "UP"},
		{"X", "-a"},
		{"X", "a-"},
		{"X", "a--b"},
		{"X", "a_b"},
		{"X", " a "},
		{"X", strings.Repeat("a", 101)},
	} {
		_, err := s.Create(t.Context(), v[0], v[1], nil)
		require.True(t, apperrors.IsValidation(err), v)
	}
	require.Empty(t, r.Tenants)
	_, err := s.Create(t.Context(), strings.Repeat("é", 255), strings.Repeat("a", 100), nil)
	require.NoError(t, err)
}
