package mediamap

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// Closed degradation vocabulary (R4): the only reason values allowed in notes
// and in the ai_attachment_degraded log. Anything outside this set is omitted
// from logs and described generically in notes, so a hostile type/MIME/reason
// can never leak (R9).
const (
	ReasonInvalidURL       = "invalid_url"
	ReasonTooLarge         = "too_large"
	ReasonEmptyDownload    = "empty_download"
	ReasonFetchFailed      = "fetch_failed"
	ReasonProviderRejected = "provider_rejected"
	ReasonUnsupportedMedia = "unsupported_media"
)

// InputKind normalizes the attachment kind: a canonical declared type
// (image, audio, video, document) is preserved, an empty type is derived from
// the normalized MIME, and an explicitly unknown type stays unsupported ("")
// instead of being guessed as a document.
func InputKind(att service.MediaAttachment) string {
	switch kind := strings.ToLower(strings.TrimSpace(att.Type)); kind {
	case "image", "audio", "video", "document":
		return kind
	case "":
		return media.TypeForMIME(att.MimeType, "")
	default:
		return ""
	}
}

// AttachmentNote builds the degradation note for one attachment: safe kind,
// sanitized filename and the closed-reason detail. It never carries the URL,
// the raw type/MIME, local ids or byte counts (R9).
func AttachmentNote(att service.MediaAttachment, reason string) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = "anexo"
	}
	kind := InputKind(att)
	if kind == "" {
		kind = "desconhecido"
	}
	return fmt.Sprintf("[Anexo %s %q não enviado ao modelo: %s.]", kind, name, DegradeReasonDetail(reason))
}

// DegradeReasonDetail maps a closed reason to a human-readable, URL-free
// detail. An unrecognized reason falls back to a generic label so hostile
// input cannot inject text into the note.
func DegradeReasonDetail(reason string) string {
	switch reason {
	case ReasonInvalidURL:
		return "URL inválida"
	case ReasonTooLarge:
		return "tamanho acima do limite"
	case ReasonEmptyDownload:
		return "arquivo vazio"
	case ReasonFetchFailed:
		return "falha ao obter o arquivo"
	case ReasonProviderRejected:
		return "o provedor rejeitou a solicitação com mídia"
	case ReasonUnsupportedMedia:
		return "tipo não suportado pelo provedor"
	default:
		return "anexo não suportado"
	}
}

// CombineTextNotes joins the message text with degradation notes by LF: the
// text is preserved verbatim (no trim), empty pieces are dropped, so the
// result never starts with an empty line.
func CombineTextNotes(text string, notes []string) string {
	items := make([]string, 0, len(notes)+1)
	if text != "" {
		items = append(items, text)
	}
	for _, note := range notes {
		if note != "" {
			items = append(items, note)
		}
	}
	return strings.Join(items, "\n")
}

// LogAttachmentDegraded emits ai_attachment_degraded with only closed fields:
// the safe type, the closed reason and the canonical message_id from
// logMessageIDField. conversation_id and attachment_id never enter an adapter
// log (R9 revision 2); a non-canonical type or reason is omitted rather than
// sanitized into a new value, so nothing hostile is ever logged.
func LogAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string) {
	fields := logMessageIDField(req.MessageID)
	if kind := InputKind(att); kind != "" {
		fields = append(fields, zap.String("type", kind))
	}
	if IsClosedDegradeReason(reason) {
		fields = append(fields, zap.String("reason", reason))
	}
	logger.Warn("ai_attachment_degraded", fields...)
}

// IsClosedDegradeReason reports whether reason belongs to the closed R4
// vocabulary. Only these values may reach the ai_attachment_degraded log.
func IsClosedDegradeReason(reason string) bool {
	switch reason {
	case ReasonInvalidURL, ReasonTooLarge, ReasonEmptyDownload,
		ReasonFetchFailed, ReasonProviderRejected, ReasonUnsupportedMedia:
		return true
	default:
		return false
	}
}

// logMessageIDField exposes a message id as a correlation log field only when
// it is already a canonical lowercase UUID; anything else is dropped (R9).
func logMessageIDField(raw string) []zap.Field {
	id, err := uuid.Parse(raw)
	if err != nil || id.String() != raw {
		return nil
	}
	return []zap.Field{zap.String("message_id", raw)}
}
