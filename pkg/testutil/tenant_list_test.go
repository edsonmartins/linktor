package testutil

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestTenantMockMissing(t *testing.T) {
	r := NewMockTenantRepository()
	for _, find := range []func(context.Context, string) (*entity.Tenant, error){r.FindBySlug, r.FindByID} {
		_, err := find(t.Context(), "missing")
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app)
		require.Equal(t, apperrors.ErrCodeTenantNotFound, app.Code)
	}
}

func TestTenantMockList(t *testing.T) {
	r := NewMockTenantRepository()
	l, ok := any(r).(interface {
		List(context.Context, *repository.ListParams, entity.TenantStatus, string) ([]*entity.Tenant, int64, error)
	})
	require.True(t, ok, "List ausente")
	for _, x := range []*entity.Tenant{
		{ID: "b", Slug: "foo-b", Status: "active"},
		{ID: "a", Name: "Foo", Status: "active"},
		{ID: "c", Slug: "foo-c", Status: "suspended"},
		{ID: "d", Name: "other", Status: "active"},
	} {
		r.Tenants[x.ID] = x
	}
	p := &repository.ListParams{Page: 2, PageSize: 1}
	xs, n, err := l.List(t.Context(), p, "active", "FOO")
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	require.Equal(t, []*entity.Tenant{r.Tenants["b"]}, xs)
	r.ReturnError = apperrors.Internal("offline")
	_, _, err = l.List(t.Context(), p, "", "")
	require.ErrorIs(t, err, r.ReturnError)
}
