package usecase

import (
	"context"
	stderrors "errors"
	"strings"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

type preparedInput struct {
	auditMessages   []service.Message
	requestMessages []service.Message
	// Never attribute an audit to a missing or foreign message.
	messageLinkRejected bool
}

// logMessageIDField returns the message_id log field only for canonical UUIDs,
// the only format this service issues. A signed URL or credential sent as
// message_id must never reach the logs.
func logMessageIDField(raw string) []zap.Field {
	id, err := uuid.Parse(raw)
	if err != nil || id.String() != raw {
		return nil
	}
	return []zap.Field{zap.String("message_id", raw)}
}

// prepareInputMessages loads only the triggering message's attachments, checks
// ownership and media scope, and builds the signed request copy while keeping
// the audit slice with durable unsigned URLs.
func (uc *GenerateAIResponseUseCase) prepareInputMessages(
	ctx context.Context,
	input *GenerateAIResponseInput,
	conversation *entity.Conversation,
	channel *entity.Channel,
	bot *entity.Bot,
	messages []service.Message,
) (preparedInput, error) {
	messageLinkRejected := false
	// Until the V7 wiring installs the multimodal dependencies, custom bots keep
	// the existing text-only path: no repository means no attachments loaded.
	if input.MessageID != "" && uc.messageRepo == nil && bot.Provider == entity.AIProviderCustom {
		logger.Warn("ai_attachment_message_repo_unconfigured",
			append(logMessageIDField(input.MessageID), zap.String("conversation_id", conversation.ID))...)
	}
	var auditAttachments, requestAttachments []service.MediaAttachment
	var rejectedInputNotes []string
	if input.MessageID != "" && uc.messageRepo != nil {
		fields := append(logMessageIDField(input.MessageID), zap.String("conversation_id", conversation.ID))
		var appErr *errors.AppError
		unlinked := func() {
			messageLinkRejected = true
			logger.Warn("ai_attachment_message_unlinked", fields...)
			if bot.Provider == entity.AIProviderCustom {
				rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]")
			}
		}
		var msg *entity.Message
		convID, linkErr := uc.messageRepo.FindMessageConversationID(ctx, input.MessageID)
		switch {
		case linkErr != nil && stderrors.As(linkErr, &appErr) && appErr.Code == errors.ErrCodeMessageNotFound:
			messageLinkRejected = true
			logger.Warn("ai_attachment_message_missing", fields...)
		case linkErr != nil:
			logger.Error("ai_attachment_message_lookup_failed", append(fields, zap.String("reason", "link_lookup_failed"))...)
			return preparedInput{}, errors.Wrap(linkErr, errors.ErrCodeInternal, "failed to load inference message")
		case convID != conversation.ID:
			unlinked()
		default:
			var mErr error
			msg, mErr = uc.messageRepo.FindByID(ctx, input.MessageID)
			switch {
			case mErr != nil && (!stderrors.As(mErr, &appErr) || appErr.Code != errors.ErrCodeMessageNotFound):
				logger.Error("ai_attachment_message_lookup_failed", fields...)
				return preparedInput{}, errors.Wrap(mErr, errors.ErrCodeInternal, "failed to load inference message")
			case msg == nil || mErr != nil:
				messageLinkRejected = true
				logger.Warn("ai_attachment_message_missing", fields...)
				msg = nil
			case msg.ConversationID != conversation.ID:
				unlinked()
				msg = nil
			}
		}
		if msg != nil {
			if bot.Provider == entity.AIProviderCustom {
				for _, att := range msg.Attachments {
					if att == nil {
						continue
					}
					base := service.MediaAttachment{
						ID: att.ID, Type: att.Type, MimeType: att.MimeType, Filename: media.SafeFilename(att.Filename),
						SizeBytes: att.SizeBytes,
					}
					durable, allowed := media.ScopedInputURL(att.URL, uc.mediaBase, input.TenantID, string(channel.Type), channel.ID)
					if !allowed {
						rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]")
						logger.Warn("ai_attachment_degraded", append(fields,
							zap.String("reason", "media_out_of_scope"), zap.String("attachment_id", att.ID))...)
						continue
					}
					audit := base
					audit.URL = durable
					auditAttachments = append(auditAttachments, audit)
					signed := base
					signed.URL = uc.mediaSigner.SignURL(durable)
					requestAttachments = append(requestAttachments, signed)
				}
			} else if len(msg.Attachments) > 0 {
				logger.Warn("ai_attachment_not_forwarded_non_custom",
					append(logMessageIDField(input.MessageID),
						zap.String("provider", string(bot.Provider)),
						zap.String("conversation_id", conversation.ID),
						zap.Int("attachments", len(msg.Attachments)))...)
			}
		}
	}

	auditMessages := append([]service.Message(nil), messages...)
	if len(auditAttachments) > 0 && len(auditMessages) > 0 && auditMessages[len(auditMessages)-1].Role == "user" {
		auditMessages[len(auditMessages)-1].Attachments = auditAttachments
	}
	if len(rejectedInputNotes) > 0 && len(auditMessages) > 0 {
		last := &auditMessages[len(auditMessages)-1]
		last.Content = appendResponseNotes(last.Content, rejectedInputNotes)
	}
	requestMessages := append([]service.Message(nil), auditMessages...)
	if len(requestAttachments) > 0 && len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
		requestMessages[len(requestMessages)-1].Attachments = requestAttachments
	}
	return preparedInput{
		auditMessages:       auditMessages,
		requestMessages:     requestMessages,
		messageLinkRejected: messageLinkRejected,
	}, nil
}

func appendResponseNotes(base string, notes []string) string {
	if len(notes) == 0 {
		return base
	}
	joined := strings.Join(notes, "\n")
	if base == "" {
		return joined
	}
	return base + "\n" + joined
}
