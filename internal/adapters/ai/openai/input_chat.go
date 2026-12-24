package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
)

// mapChatAttachment maps one input attachment onto its Chat Completions part
// (R4) with inline media: every attachment is downloaded through the endpoint
// egress policy, then image is a data URL in image_url, audio is pure standard
// base64 with the format from inlineAudioFormat, and any other kind
// (document, video, empty or unknown type) is a file data URL with the
// filename from inlineFilename. The MIME is resolved by resolveInlineMIME and
// no attachment URL ever enters the body. It returns the part, the bytes
// debited (the real downloaded size) and the closed degradation reason (empty
// on success). The URL, declared size and egress checks live in
// fetchAttachmentMedia, so a failed fetch debits nothing and remains a closed
// reason; no log is emitted here: the caller logs ai_attachment_degraded once
// per refusal (R9).
func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
	if reason != "" {
		return nil, 0, reason
	}
	mime := resolveInlineMIME(att, data)
	switch inputKind(att) {
	case "image":
		return customChatPart{
			Type:     "image_url",
			ImageURL: &customImageURL{URL: inlineDataURL(mime, data)},
		}, len(data), ""
	case "audio":
		return customChatPart{
			Type: "input_audio",
			InputAudio: &customInputAudio{
				Data:   base64.StdEncoding.EncodeToString(data),
				Format: inlineAudioFormat(mime),
			},
		}, len(data), ""
	default:
		return customChatPart{
			Type: "file",
			File: &customFile{
				FileData: inlineDataURL(mime, data),
				Filename: inlineFilename(att, mime),
			},
		}, len(data), ""
	}
}
