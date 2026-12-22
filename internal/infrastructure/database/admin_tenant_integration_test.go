//go:build integration

package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

// TestAdminTenantSeed pins the demo tenant created by Seed: it must exist with
// the free plan and its limits. RED until seed.go creates the demo as free.
func TestAdminTenantSeed(t *testing.T) {
	db := platformDB(t, 23)
	t.Setenv("SEED_RESET_DESTRUCTIVE", "false")
	t.Setenv("SEED_SUPER_ADMIN_EMAIL", "")
	t.Setenv("SEED_SUPER_ADMIN_PASSWORD", "")
	t.Setenv("SEED_ADMIN_PASSWORD", uuid.NewString())
	require.NoError(t, db.Seed(t.Context()))
	x, err := NewTenantRepository(db).FindBySlug(t.Context(), "demo")
	require.NoError(t, err)
	require.Equal(t, entity.PlanFree, x.Plan)
	require.Equal(t, entity.GetPlanLimits(entity.PlanFree), x.Limits)
}

// TestAdminTenantDB pins slug uniqueness (409), the admin List contract
// (filter, case-insensitive search with LIKE-escaped wildcards, ordering and
// pagination) and the Update round-trip. RED until tenant_repo.go grows List
// and the conflict mapping.
func TestAdminTenantDB(t *testing.T) {
	ctx, r := t.Context(), NewTenantRepository(platformDB(t, 23))
	const a = "00000000-0000-4000-8000-000000000001"
	const b = "00000000-0000-4000-8000-000000000002"
	const c = "00000000-0000-4000-8000-000000000003"
	for _, v := range []struct {
		id, name, slug string
		sec            int64
		status         entity.TenantStatus
	}{
		{b, "Beta", "needle-b", 1, "active"}, {a, `Needle%_\`, "alpha", 1, "active"}, {c, "Needle", "gamma", 2, "suspended"},
	} {
		x := entity.NewTenant(v.name, v.slug, entity.PlanFree)
		x.ID, x.CreatedAt, x.Status = v.id, time.Unix(v.sec, 0), v.status
		x.Settings["k"] = "v"
		require.NoError(t, r.Create(ctx, x))
	}
	t.Run("conflict", func(t *testing.T) {
		x := entity.NewTenant("Dup", "alpha", entity.PlanFree)
		x.ID = uuid.NewString()
		err := r.Create(ctx, x)
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app)
		require.Equal(t, apperrors.ErrCodeConflict, app.Code)
	})
	t.Run("list", func(t *testing.T) {
		l, ok := any(r).(interface {
			List(context.Context, *repository.ListParams, entity.TenantStatus, string) ([]*entity.Tenant, int64, error)
		})
		require.True(t, ok, "List ausente")
		for _, v := range []struct {
			status     entity.TenantStatus
			q          string
			page, size int
			total      int
			ids        []string
		}{
			{"", "", 1, 2, 3, []string{c, a}}, {"", "", 2, 2, 3, []string{b}},
			{"active", "NeEdLe", 1, 20, 2, []string{a, b}}, {"suspended", "needle", 1, 20, 1, []string{c}},
			{"", "%", 1, 20, 1, []string{a}}, {"", "_", 1, 20, 1, []string{a}}, {"", `\`, 1, 20, 1, []string{a}},
			{"cancelled", "", 1, 20, 0, []string{}}, {"", "", 4, 1, 3, []string{}},
		} {
			xs, n, err := l.List(ctx, &repository.ListParams{Page: v.page, PageSize: v.size}, v.status, v.q)
			require.NoError(t, err)
			require.NotNil(t, xs)
			require.EqualValues(t, v.total, n)
			ids := []string{}
			for _, x := range xs {
				ids = append(ids, x.ID)
			}
			require.Equal(t, v.ids, ids, v.q)
		}
	})
	x, err := r.FindByID(ctx, a)
	require.NoError(t, err)
	original := *x
	for _, status := range []entity.TenantStatus{"suspended", "active"} {
		x.Status = status
		require.NoError(t, r.Update(ctx, x))
		got, err := r.FindByID(ctx, a)
		require.NoError(t, err)
		original.Status, original.UpdatedAt = status, got.UpdatedAt
		require.Equal(t, original, *got)
	}
}
