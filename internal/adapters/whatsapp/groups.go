package whatsapp

import (
	"context"
	stderrors "errors"

	"github.com/msgfy/linktor/pkg/plugin"
	"go.mau.fi/whatsmeow/types"
)

var _ plugin.GroupLister = (*Adapter)(nil)

// ListJoinedGroups implementa plugin.GroupLister sobre a sessão embutida.
func (a *Adapter) ListJoinedGroups(ctx context.Context) ([]plugin.JoinedGroup, error) {
	a.mu.RLock()
	client := a.client
	a.mu.RUnlock()

	if client == nil {
		return nil, plugin.ErrGroupsSessionUnavailable
	}
	groups, err := client.ListJoinedGroups(ctx)
	if stderrors.Is(err, ErrClientNotReady) {
		return nil, plugin.ErrGroupsSessionUnavailable
	}
	return groups, err
}

// ListJoinedGroups pergunta ao WhatsApp os grupos de que o número participa.
func (c *Client) ListJoinedGroups(ctx context.Context) ([]plugin.JoinedGroup, error) {
	c.mu.RLock()
	client := c.client
	c.mu.RUnlock()

	if client == nil || !client.IsConnected() {
		return nil, ErrClientNotReady
	}

	infos, err := client.GetJoinedGroups(ctx)
	if err != nil {
		return nil, err
	}
	return joinedGroupsFrom(infos, client.Store.GetJID(), client.Store.GetLID()), nil
}

func joinedGroupsFrom(infos []*types.GroupInfo, ownPN, ownLID types.JID) []plugin.JoinedGroup {
	groups := make([]plugin.JoinedGroup, 0, len(infos))
	for _, info := range infos {
		groups = append(groups, plugin.JoinedGroup{
			ID:      info.JID.String(),
			Name:    info.Name,
			CanSend: canSendToGroup(info, ownPN, ownLID),
		})
	}
	return groups
}

func canSendToGroup(info *types.GroupInfo, ownPN, ownLID types.JID) bool {
	if info.Suspended || info.IsParent {
		return false
	}
	if !info.IsAnnounce {
		return true
	}
	for _, p := range info.Participants {
		if isOwnJID(p, ownPN, ownLID) {
			return p.IsAdmin || p.IsSuperAdmin
		}
	}
	return false
}

// isOwnJID compara sem o aparelho: a sessão tem o JID do dispositivo
// (numero:7@…), e o participante, o da conta. O grupo endereça por telefone ou
// por LID, e o participante pode trazer os dois.
func isOwnJID(p types.GroupParticipant, ownPN, ownLID types.JID) bool {
	for _, jid := range []types.JID{p.JID, p.PhoneNumber, p.LID} {
		if jid.IsEmpty() {
			continue
		}
		if jid.ToNonAD() == ownPN.ToNonAD() || jid.ToNonAD() == ownLID.ToNonAD() {
			return true
		}
	}
	return false
}
