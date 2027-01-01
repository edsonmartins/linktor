package whatsapp

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/pkg/plugin"
	"github.com/stretchr/testify/assert"
	"go.mau.fi/whatsmeow/types"
)

var (
	ownPN  = types.JID{User: "5544999990000", Device: 7, Server: types.DefaultUserServer}
	ownLID = types.JID{User: "123456789", Device: 7, Server: types.HiddenUserServer}
)

func group(id, name string, participants ...types.GroupParticipant) *types.GroupInfo {
	return &types.GroupInfo{
		JID:          types.NewJID(id, types.GroupServer),
		GroupName:    types.GroupName{Name: name},
		Participants: participants,
	}
}

func TestJoinedGroupsFrom_IDENome(t *testing.T) {
	got := joinedGroupsFrom([]*types.GroupInfo{group("120363000000000001", "Equipe Norte")}, ownPN, ownLID)
	assert.Equal(t, []plugin.JoinedGroup{{ID: "120363000000000001@g.us", Name: "Equipe Norte", CanSend: true}}, got)
	assert.NotNil(t, joinedGroupsFrom(nil, ownPN, ownLID), "sem grupo é lista vazia, e não null no JSON")
}

func TestCanSendToGroup(t *testing.T) {
	other := types.GroupParticipant{JID: types.NewJID("5544888880000", types.DefaultUserServer), IsAdmin: true}
	byPN := types.GroupParticipant{JID: ownPN.ToNonAD()}
	byLID := types.GroupParticipant{JID: ownLID.ToNonAD()}
	admin := func(p types.GroupParticipant) types.GroupParticipant { p.IsAdmin = true; return p }

	tests := []struct {
		name   string
		mutate func(*types.GroupInfo)
		people []types.GroupParticipant
		want   bool
	}{
		{"grupo comum", func(*types.GroupInfo) {}, []types.GroupParticipant{other, byPN}, true},
		{"só administradores, e o número não é", func(g *types.GroupInfo) { g.IsAnnounce = true }, []types.GroupParticipant{other, byPN}, false},
		{"só administradores, e o número é, por telefone", func(g *types.GroupInfo) { g.IsAnnounce = true }, []types.GroupParticipant{other, admin(byPN)}, true},
		{"só administradores, e o número é, por LID", func(g *types.GroupInfo) { g.IsAnnounce = true }, []types.GroupParticipant{other, admin(byLID)}, true},
		{"só administradores, e o número não está na lista", func(g *types.GroupInfo) { g.IsAnnounce = true }, []types.GroupParticipant{other}, false},
		{"comunidade", func(g *types.GroupInfo) { g.IsParent = true }, []types.GroupParticipant{admin(byPN)}, false},
		{"suspenso", func(g *types.GroupInfo) { g.Suspended = true }, []types.GroupParticipant{admin(byPN)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := group("1", "g", tt.people...)
			tt.mutate(g)
			assert.Equal(t, tt.want, canSendToGroup(g, ownPN, ownLID))
		})
	}
}

// Sem LID conhecido, o participante sem LID não pode passar por "é o número".
func TestCanSendToGroup_SemLIDProprio(t *testing.T) {
	g := group("1", "g", types.GroupParticipant{JID: types.NewJID("5544888880000", types.DefaultUserServer), IsAdmin: true})
	g.IsAnnounce = true
	assert.False(t, canSendToGroup(g, ownPN, types.EmptyJID))
}

func TestListJoinedGroups_SemSessao(t *testing.T) {
	_, err := NewAdapter().ListJoinedGroups(context.Background())
	assert.ErrorIs(t, err, plugin.ErrGroupsSessionUnavailable)
}
