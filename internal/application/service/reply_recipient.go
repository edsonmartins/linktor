package service

import (
	"context"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
)

// ReplyRecipient devolve o endereço da resposta numa conversa. As identidades do
// contato têm de vir carregadas.
//
// No WhatsApp oficial é o da última mensagem recebida nela, com dois cuidados para
// a resposta não sair para outra pessoa: se o contato trocou de número ou de BSUID
// depois da mensagem, vale a identidade atual; e um telefone em disputa dá lugar ao
// BSUID, que não muda de dono. Sem BSUID, o telefone em disputa só serve a quem
// escreveu por ele desde a disputa; senão não há endereço seguro e volta vazio.
func ReplyRecipient(ctx context.Context, messages repository.MessageRepository, contact *entity.Contact, channelType, conversationID string) string {
	recipient := findRecipientForChannel(contact, channelType)
	if channelType != string(entity.ChannelTypeWhatsAppOfficial) {
		return recipient
	}

	own := make(map[string]*entity.ContactIdentity)
	var newest *entity.ContactIdentity
	for _, identity := range contact.Identities {
		if identity.ChannelType != channelType {
			continue
		}
		own[identity.Identifier] = identity
		if entity.IsWhatsAppUserID(identity.Identifier) && (newest == nil || identity.CreatedAt.After(newest.CreatedAt)) {
			newest = identity
		}
	}
	userID := ""
	if newest != nil {
		userID = newest.Identifier
	}

	var lastAt time.Time
	if last, err := messages.FindLastInbound(ctx, conversationID); err == nil && last != nil {
		lastUserID := last.Metadata["wa_user_id"]
		if sender := last.Metadata["sender_id"]; sender != "" && (userID == "" || lastUserID == userID) {
			recipient, lastAt = sender, last.CreatedAt
		}
		if userID == "" {
			userID = lastUserID
			if changed := numberChangedAfter(own, last); changed != "" {
				recipient = changed
			}
		}
	}

	if entity.IsWhatsAppUserID(recipient) {
		return recipient
	}
	identity := own[recipient]
	if identity == nil {
		if userID != "" {
			return userID
		}
		return recipient
	}
	if sharedAt, shared := identity.PhoneSharedAt(); shared && (userID != "" || lastAt.Before(sharedAt)) {
		return userID
	}
	return recipient
}

// numberChangedAfter devolve o número que um aviso de troca ligou ao contato depois
// da mensagem. Só faz falta sem BSUID, que mostraria a troca sozinho.
func numberChangedAfter(own map[string]*entity.ContactIdentity, last *entity.Message) string {
	var newest *entity.ContactIdentity
	for _, identity := range own {
		if identity.Metadata["wa_previous_phone"] == "" || !identity.CreatedAt.After(last.CreatedAt) {
			continue
		}
		if newest == nil || identity.CreatedAt.After(newest.CreatedAt) {
			newest = identity
		}
	}
	if newest == nil {
		return ""
	}
	return newest.Identifier
}
