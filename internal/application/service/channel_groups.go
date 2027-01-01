package service

import (
	"context"
	stderrors "errors"
	"sort"

	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)

// ListJoinedGroups devolve os grupos de que o número do canal participa, por
// nome. É a lista de destinos da rota de envio a grupo.
//
// Lista vazia só quer dizer "não está em grupo nenhum": canal sem sessão viva,
// ou de um tipo que não tem grupos, responde com conflito.
func (s *ChannelService) ListJoinedGroups(
	ctx context.Context, tenantID, channelID string,
) ([]plugin.JoinedGroup, error) {
	channel, err := s.repo.FindByID(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if channel == nil || channel.TenantID != tenantID {
		return nil, errors.New(errors.ErrCodeNotFound, "channel not found")
	}
	if s.registry == nil {
		return nil, errors.New(errors.ErrCodeInternal, "channel registry not configured")
	}

	pluginAdapter, err := s.registry.GetAdapterByChannelID(channelID)
	if err != nil || pluginAdapter == nil {
		return nil, errors.New(errors.ErrCodeConflict, "no live session for this channel; start the connection again")
	}
	lister, ok := pluginAdapter.(plugin.GroupLister)
	if !ok {
		return nil, errors.New(errors.ErrCodeConflict, "this channel type cannot list groups")
	}

	groups, err := lister.ListJoinedGroups(ctx)
	if stderrors.Is(err, plugin.ErrGroupsSessionUnavailable) {
		return nil, errors.Wrap(err, errors.ErrCodeConflict, "no live session for this channel; start the connection again")
	}
	if err != nil {
		logger.Warn("Group list lookup failed", zap.String("channel_id", channelID), zap.Error(err))
		return nil, errors.Wrap(err, errors.ErrCodeBadGateway, "WhatsApp did not answer the group list")
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups, nil
}
