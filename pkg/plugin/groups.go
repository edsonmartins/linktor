package plugin

import (
	"context"
	"errors"
)

// ErrGroupsSessionUnavailable: não há sessão viva para perguntar os grupos.
var ErrGroupsSessionUnavailable = errors.New("no live session to list groups")

// JoinedGroup é um grupo de que o número do canal participa.
//
// CanSend é falso quando o WhatsApp recusaria a mensagem: só administradores
// escrevem e o número não é um deles, o grupo está suspenso, ou é a comunidade
// que só agrupa outros grupos.
type JoinedGroup struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	CanSend bool   `json:"can_send"`
}

// GroupLister é a capacidade de um adapter listar os grupos do número pareado.
type GroupLister interface {
	ListJoinedGroups(ctx context.Context) ([]JoinedGroup, error)
}
