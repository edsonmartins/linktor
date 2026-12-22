package openai

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// Closed degradation vocabulary (R4): the only reason values allowed in notes
// and in the ai_attachment_degraded log. Anything outside this set is omitted
// from logs and described generically in notes, so a hostile type/MIME/reason
// can never leak (R9).
const (
	degradeUnsupportedType  = "unsupported_type"
	degradeUnsupportedMIME  = "unsupported_mime"
	degradeInvalidURL       = "invalid_url"
	degradeTooLarge         = "too_large"
	degradeEmptyDownload    = "empty_download"
	degradeFetchFailed      = "fetch_failed"
	degradeProviderRejected = "provider_rejected"
)

// validMediaURL reports whether raw is syntactically fetchable as media: no
// surrounding whitespace, http/https scheme, hostname present, no embedded
// credentials and no fragment. Network policy (loopback, redirects) belongs to
// the egress layer, not to this syntactic gate.
func validMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && raw == strings.TrimSpace(raw) &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// inputKind normalizes the attachment kind with F0: a canonical declared type
// (image, audio, video, document) is preserved, an empty type is derived from
// the normalized MIME, and an explicitly unknown type stays unsupported ("")
// instead of being guessed as a document.
func inputKind(att service.MediaAttachment) string {
	switch kind := strings.ToLower(strings.TrimSpace(att.Type)); kind {
	case "image", "audio", "video", "document":
		return kind
	case "":
		return media.TypeForMIME(att.MimeType, "")
	default:
		return ""
	}
}

// fetchAttachmentMedia downloads one input attachment through the client egress
// policy (AllowLocal mirrors the endpoint configuration). The second return
// value is the closed degradation reason, empty on success. The declared
// SizeBytes is checked against the media cap and the remaining budget before
// any GET; the real size is checked after the download.
func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string) {
	if !validMediaURL(att.URL) {
		return nil, degradeInvalidURL
	}
	if att.SizeBytes > 0 && (att.SizeBytes > media.MaxMediaBytes || att.SizeBytes > int64(remaining)) {
		return nil, degradeTooLarge
	}
	data, _, err := media.FetchMediaWithPolicy(ctx, att.URL, att.Filename, egress.Policy{AllowLocal: p.client.allowLocal})
	if err != nil {
		return nil, media.ErrorReason(err)
	}
	if len(data) == 0 {
		return nil, degradeEmptyDownload
	}
	if len(data) > remaining {
		return nil, degradeTooLarge
	}
	return data, ""
}

// attachmentNote builds the degradation note for one attachment: safe kind,
// sanitized filename and the closed-reason detail. It never carries the URL,
// the raw type/MIME, local ids or byte counts (R9).
func attachmentNote(att service.MediaAttachment, reason string) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = "anexo"
	}
	kind := inputKind(att)
	if kind == "" {
		kind = "desconhecido"
	}
	return fmt.Sprintf("[Anexo %s %q não enviado ao modelo: %s.]", kind, name, degradeReasonDetail(reason))
}

// degradeReasonDetail maps a closed reason to a human-readable, URL-free detail.
// An unrecognized reason falls back to a generic label so hostile input cannot
// inject text into the note.
func degradeReasonDetail(reason string) string {
	switch reason {
	case degradeUnsupportedType:
		return "tipo não suportado"
	case degradeUnsupportedMIME:
		return "MIME não suportado"
	case degradeInvalidURL:
		return "URL inválida"
	case degradeTooLarge:
		return "tamanho acima do limite"
	case degradeEmptyDownload:
		return "arquivo vazio"
	case degradeFetchFailed:
		return "falha ao obter o arquivo"
	case degradeProviderRejected:
		return "o provedor rejeitou a solicitação com mídia"
	default:
		return "anexo não suportado"
	}
}

// combineTextNotes joins the message text with degradation notes by LF: the
// text is preserved verbatim (no trim), empty pieces are dropped, so the result
// never starts with an empty line.
func combineTextNotes(text string, notes []string) string {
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

// logAttachmentDegraded emits ai_attachment_degraded with only closed fields:
// the safe type, the closed reason and the canonical message_id from
// logMessageIDField. conversation_id and attachment_id never enter an adapter
// log (R9 revision 2); a non-canonical type or reason is omitted rather than
// sanitized into a new value, so nothing hostile is ever logged.
func logAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string) {
	fields := logMessageIDField(req.MessageID)
	if kind := inputKind(att); kind != "" {
		fields = append(fields, zap.String("type", kind))
	}
	if isClosedDegradeReason(reason) {
		fields = append(fields, zap.String("reason", reason))
	}
	logger.Warn("ai_attachment_degraded", fields...)
}

// isClosedDegradeReason reports whether reason belongs to the closed R4
// vocabulary. Only these values may reach the ai_attachment_degraded log.
func isClosedDegradeReason(reason string) bool {
	switch reason {
	case degradeUnsupportedType, degradeUnsupportedMIME, degradeInvalidURL,
		degradeTooLarge, degradeEmptyDownload, degradeFetchFailed,
		degradeProviderRejected:
		return true
	default:
		return false
	}
}
