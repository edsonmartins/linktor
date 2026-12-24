package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// mapResponsesAttachment maps one input attachment onto its Responses inline
// part (R4): every kind is downloaded through mediamap.FetchWithBudget (valid
// URL, declared size, egress, empty download, 64 MiB balance and real-byte
// debit kept) and sent as a data URL — image as input_image.image_url, audio
// as input_audio.audio_url with the resolved MIME as format.type, any other
// kind (document, video, empty or unknown) as input_file.file_data with a safe
// filename. The only local cap is the audio encoded limit of
// media.ResponsesAudioMaxBytes (prefix included), checked against a declared
// size before the GET and against the resolved MIME and real length after the
// GET. It returns the part, the bytes debited (len(data)) and the closed
// degradation reason (empty on success), and the wire never carries the
// Linktor URL. No log is emitted here: the caller logs ai_attachment_degraded
// once per refusal (R9).
func (p *Provider) mapResponsesAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	policy := egress.Policy{AllowLocal: p.client.allowLocal}
	switch mediamap.InputKind(att) {
	case "image":
		data, reason := mediamap.FetchWithBudget(ctx, att, remaining, policy)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := mediamap.ResolveInlineMIME(att, data)
		return customResponsesPart{
			Type:     "input_image",
			ImageURL: mediamap.InlineDataURL(mimeType, data),
		}, len(data), ""
	case "audio":
		if reason := responsesAudioDeclaredReason(att); reason != "" {
			return nil, 0, reason
		}
		data, reason := mediamap.FetchWithBudget(ctx, att, remaining, policy)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := mediamap.ResolveInlineMIME(att, data)
		if len("data:"+mimeType+";base64,")+base64.StdEncoding.EncodedLen(len(data)) > media.ResponsesAudioMaxBytes {
			return nil, 0, mediamap.ReasonTooLarge
		}
		return customResponsesPart{
			Type:     "input_audio",
			AudioURL: mediamap.InlineDataURL(mimeType, data),
			Format:   &customAudioFormat{Type: mimeType},
		}, len(data), ""
	default:
		data, reason := mediamap.FetchWithBudget(ctx, att, remaining, policy)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := mediamap.ResolveInlineMIME(att, data)
		return customResponsesPart{
			Type:     "input_file",
			FileData: mediamap.InlineDataURL(mimeType, data),
			Filename: mediamap.InlineFilename(att, mimeType),
		}, len(data), ""
	}
}

// responsesAudioDeclaredReason applies the 50 MiB encoded audio cap to a
// declared SizeBytes before the GET. The raw int64 is guarded against
// media.ResponsesAudioMaxBytes before any int conversion, so a huge declared
// size never overflows. With a non-empty declared MIME the encoded length is
// computed with that MIME's data URL prefix; with an empty declared MIME the
// pre-GET check is conservative (raw size only) and the post-GET verdict uses
// the resolved MIME and the real length.
func responsesAudioDeclaredReason(att service.MediaAttachment) string {
	if att.SizeBytes <= 0 {
		return ""
	}
	if att.SizeBytes > int64(media.ResponsesAudioMaxBytes) {
		return mediamap.ReasonTooLarge
	}
	declared := media.NormalizeMIME(att.MimeType)
	if declared == "" {
		return ""
	}
	prefix := "data:" + declared + ";base64,"
	if len(prefix)+base64.StdEncoding.EncodedLen(int(att.SizeBytes)) > media.ResponsesAudioMaxBytes {
		return mediamap.ReasonTooLarge
	}
	return ""
}