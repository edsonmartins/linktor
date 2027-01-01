package service

import (
	"context"
	stderrors "errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/plugin"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGroupAdapter struct {
	plugin.ChannelAdapter
	groups []plugin.JoinedGroup
	err    error
}

func (f *fakeGroupAdapter) ListJoinedGroups(context.Context) ([]plugin.JoinedGroup, error) {
	return f.groups, f.err
}

// adapterSemGrupos é um adapter registrado sem a capacidade de listar grupos.
type adapterSemGrupos struct{ plugin.ChannelAdapter }

func groupsFixture(adapter plugin.ChannelAdapter) *ChannelService {
	repo := testutil.NewMockChannelRepository()
	repo.Channels["ch-1"] = &entity.Channel{ID: "ch-1", TenantID: "t-1", Type: entity.ChannelTypeWhatsApp}
	registry := plugin.NewRegistry()
	if adapter != nil {
		registry.RegisterChannelAdapter("ch-1", adapter)
	}
	return NewChannelService(repo, registry, testutil.NewMockProducer())
}

func TestListJoinedGroups_PorNome(t *testing.T) {
	svc := groupsFixture(&fakeGroupAdapter{groups: []plugin.JoinedGroup{{ID: "2@g.us", Name: "Sul"}, {ID: "1@g.us", Name: "Norte", CanSend: true}}})
	got, err := svc.ListJoinedGroups(context.Background(), "t-1", "ch-1")
	require.NoError(t, err)
	assert.Equal(t, []plugin.JoinedGroup{{ID: "1@g.us", Name: "Norte", CanSend: true}, {ID: "2@g.us", Name: "Sul"}}, got)
}

func TestListJoinedGroups_Recusas(t *testing.T) {
	tests := []struct {
		name    string
		tenant  string
		adapter plugin.ChannelAdapter
		want    errors.ErrorCode
	}{
		{"canal de outra empresa", "t-2", &fakeGroupAdapter{}, errors.ErrCodeNotFound},
		{"sem sessão registrada", "t-1", nil, errors.ErrCodeConflict},
		{"tipo de canal sem grupos", "t-1", &adapterSemGrupos{}, errors.ErrCodeConflict},
		{"sessão caída", "t-1", &fakeGroupAdapter{err: plugin.ErrGroupsSessionUnavailable}, errors.ErrCodeConflict},
		{"WhatsApp não respondeu", "t-1", &fakeGroupAdapter{err: stderrors.New("iq timeout")}, errors.ErrCodeBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := groupsFixture(tt.adapter).ListJoinedGroups(context.Background(), tt.tenant, "ch-1")
			assert.Nil(t, got)
			assert.Equal(t, tt.want, appCode(t, err))
		})
	}
}
