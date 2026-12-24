package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// mapResponsesAttachment maps one input attachment onto its Responses part
// (R4): image and document travel by validated URL with no GET — the document
// carries a safe filename, falling back to the F0 extension when there is no
// usable name — and audio is downloaded and inlined as a data URL within
// media.ResponsesAudioMaxBytes encoded (prefix included), with the canonical
// format.type object. It returns the part, the bytes debited (only for
// accepted inline parts) and the closed degradation reason (empty on success).
// Unsupported kinds are refused before any GET, and no log is emitted here:
// the caller logs ai_attachment_degraded once per refusal (R9).
func (p *Provider) mapResponsesAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	switch inputKind(att) {
	case "image":
		if !validMediaURL(att.URL) {
			return nil, 0, degradeInvalidURL
		}
		if att.SizeBytes > media.MaxMediaBytes {
			return nil, 0, degradeTooLarge
		}
		return customResponsesPart{Type: "input_image", ImageURL: att.URL}, 0, ""
	case "document":
		if !validMediaURL(att.URL) {
			return nil, 0, degradeInvalidURL
		}
		if att.SizeBytes > media.MaxMediaBytes {
			return nil, 0, degradeTooLarge
		}
		name := media.SafeFilename(att.Filename)
		if name == "" {
			name = "document" + media.ExtensionForMIME(att.MimeType)
		}
		return customResponsesPart{Type: "input_file", FileURL: att.URL, Filename: name}, 0, ""
	case "audio":
		format := responsesAudioMIME(att.MimeType)
		if format == "" {
			return nil, 0, degradeUnsupportedMIME
		}
		prefix := "data:" + format + ";base64,"
		// A known declared size above the encoded cap is refused before the
		// GET; an unknown size (0) still checks the real length below.
		if att.SizeBytes > 0 && (att.SizeBytes > int64(media.ResponsesAudioMaxBytes) ||
			len(prefix)+base64.StdEncoding.EncodedLen(int(att.SizeBytes)) > media.ResponsesAudioMaxBytes) {
			return nil, 0, degradeTooLarge
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
		if reason != "" {
			return nil, 0, reason
		}
		if len(prefix)+base64.StdEncoding.EncodedLen(len(data)) > media.ResponsesAudioMaxBytes {
			return nil, 0, degradeTooLarge
		}
		return customResponsesPart{
			Type:     "input_audio",
			AudioURL: prefix + base64.StdEncoding.EncodeToString(data),
			Format:   &customAudioFormat{Type: format},
		}, len(data), ""
	default:
		return nil, 0, degradeUnsupportedType
	}
}

// responsesAudioMIME maps the declared audio MIME to the canonical format.type
// the Responses wire accepts (the normalized list F0); "" refuses anything
// else, so an unsupported audio kind never reaches a GET.
func responsesAudioMIME(mimeType string) string {
	mime := media.NormalizeMIME(mimeType)
	switch mime {
	case "audio/wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/webm":
		return mime
	default:
		return ""
	}
}
