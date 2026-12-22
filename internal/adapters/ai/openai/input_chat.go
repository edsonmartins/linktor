package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// mapChatAttachment maps one input attachment onto its Chat Completions part
// (R4): an image travels by URL with no GET, audio is inlined as pure standard
// base64 in the canonical wav/mp3 format, and PDF is inlined as a prefixed data
// URL with a sanitized filename. It returns the part, the bytes debited (only
// for accepted inline parts) and the closed degradation reason (empty on
// success). Unsupported kinds are refused before any GET, and no log is emitted
// here: the caller logs ai_attachment_degraded once per refusal (R9).
func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	switch inputKind(att) {
	case "image":
		if !validMediaURL(att.URL) {
			return nil, 0, degradeInvalidURL
		}
		if att.SizeBytes > media.MaxMediaBytes {
			return nil, 0, degradeTooLarge
		}
		return customChatPart{
			Type:     "image_url",
			ImageURL: &customImageURL{URL: att.URL},
		}, 0, ""
	case "audio":
		format := chatAudioFormat(att.MimeType)
		if format == "" {
			return nil, 0, degradeUnsupportedMIME
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
		if reason != "" {
			return nil, 0, reason
		}
		return customChatPart{
			Type: "input_audio",
			InputAudio: &customInputAudio{
				Data:   base64.StdEncoding.EncodeToString(data),
				Format: format,
			},
		}, len(data), ""
	case "document":
		if media.NormalizeMIME(att.MimeType) != "application/pdf" {
			return nil, 0, degradeUnsupportedMIME
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
		if reason != "" {
			return nil, 0, reason
		}
		name := media.SafeFilename(att.Filename)
		if name == "" {
			name = "document.pdf"
		}
		return customChatPart{
			Type: "file",
			File: &customFile{
				FileData: "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data),
				Filename: name,
			},
		}, len(data), ""
	default:
		return nil, 0, degradeUnsupportedType
	}
}

// chatAudioFormat maps the declared audio MIME to the canonical input_audio
// format the Chat wire accepts (wav/mp3 only); "" refuses anything else, so an
// unsupported audio kind never reaches a GET.
func chatAudioFormat(mimeType string) string {
	switch media.NormalizeMIME(mimeType) {
	case "audio/wav":
		return "wav"
	case "audio/mpeg":
		return "mp3"
	default:
		return ""
	}
}
