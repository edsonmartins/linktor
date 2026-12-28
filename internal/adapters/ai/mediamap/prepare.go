package mediamap

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// Budget is the aggregate raw media balance of one message (bytes): the sum
// of the real sizes of the attachments actually sent never exceeds it.
type Budget struct{ Remaining int }

// NewBudget returns a Budget starting at media.MaxMediaBytes (64 MiB).
func NewBudget() *Budget {
	return &Budget{Remaining: media.MaxMediaBytes}
}

// Supports decides whether an attachment kind and its normalized declared MIME
// (media.NormalizeMIME(att.MimeType); empty when undeclared) have a slot in
// the adapter. A false result degrades locally with unsupported_media and
// performs no GET.
type Supports func(kind, mime string) bool

// SupportsAll is the OpenAI-family predicate: every kind and MIME is sent and
// left to the provider (a provider rejection follows the text-only retry).
func SupportsAll(kind, mime string) bool { return true }

// SupportsAnthropic is the Anthropic matrix: image jpeg/png/gif/webp and PDF
// documents.
func SupportsAnthropic(kind, mime string) bool {
	switch kind {
	case "image":
		switch mime {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
			return true
		}
	case "document":
		return mime == "application/pdf"
	}
	return false
}

// SupportsOllama is the Ollama matrix: images only.
func SupportsOllama(kind, mime string) bool { return kind == "image" }

// BuildPart turns one downloaded attachment into the adapter part and returns
// the budget debit (normally len(data)) plus a closed degradation reason: a
// non-empty reason degrades the attachment with zero debit.
type BuildPart[T any] func(att service.MediaAttachment, data []byte, mimeType string) (part T, cost int, reason string)

// Prepared is the ordered outcome of preparing the attachments of one message.
// Parts follows the attachment order; Sent holds the attachments actually sent
// in the same order (its count is the sent-part count); Notes holds one
// degradation note per refused attachment.
type Prepared[T any] struct {
	Parts     []T
	Notes     []string
	Sent      []service.MediaAttachment
	Remaining int
}

// Prepare runs the shared preparation rules over the attachments of one
// message: ordering, Supports (unsupported_media without GET), FetchWithBudget
// with budget balance and debit, one degradation note + log per refusal, and
// ctx cancellation (checked on entry, after every fetch and after every build;
// a canceled context aborts with ctx.Err() and no part, note, log or debit for
// the interrupted attachment).
func Prepare[T any](ctx context.Context, req *service.CompletionRequest, atts []service.MediaAttachment,
	budget *Budget, policy egress.Policy, supports Supports, build BuildPart[T]) (Prepared[T], error) {
	if err := ctx.Err(); err != nil {
		return Prepared[T]{}, err
	}
	out := Prepared[T]{Remaining: budget.Remaining}
	for _, att := range atts {
		var (
			part   T
			cost   int
			reason string
		)
		if !supports(InputKind(att), media.NormalizeMIME(att.MimeType)) {
			reason = ReasonUnsupportedMedia
		} else {
			data, fetchReason := FetchWithBudget(ctx, att, budget.Remaining, policy)
			if err := ctx.Err(); err != nil {
				return Prepared[T]{}, err
			}
			if fetchReason != "" {
				reason = fetchReason
			} else {
				part, cost, reason = build(att, data, ResolveInlineMIME(att, data))
				if err := ctx.Err(); err != nil {
					return Prepared[T]{}, err
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return Prepared[T]{}, err
		}
		if reason != "" {
			out.Notes = append(out.Notes, AttachmentNote(att, reason))
			LogAttachmentDegraded(req, att, reason)
			continue
		}
		out.Parts = append(out.Parts, part)
		out.Sent = append(out.Sent, att)
		budget.Remaining -= cost
		out.Remaining = budget.Remaining
	}
	return out, nil
}

// chatPart builds the Chat Completions part of one fetched attachment: image
// is a data URL in image_url, audio is pure standard base64 with the format
// from InlineAudioFormat, and any other kind (document, video, empty or
// unknown type) is a file data URL with the filename from InlineFilename.
func chatPart(att service.MediaAttachment, data []byte, mimeType string) (ChatPart, int, string) {
	switch InputKind(att) {
	case "image":
		return ChatPart{
			Type:     "image_url",
			ImageURL: &ImageURL{URL: InlineDataURL(mimeType, data)},
		}, len(data), ""
	case "audio":
		return ChatPart{
			Type: "input_audio",
			InputAudio: &InputAudio{
				Data:   base64.StdEncoding.EncodeToString(data),
				Format: InlineAudioFormat(mimeType),
			},
		}, len(data), ""
	default:
		return ChatPart{
			Type: "file",
			File: &File{
				FileData: InlineDataURL(mimeType, data),
				Filename: InlineFilename(att, mimeType),
			},
		}, len(data), ""
	}
}

// PrepareChatMessage runs Prepare with the Chat Completions builder and
// returns only the media parts (in attachment order), the degradation notes,
// the sent attachments and the remaining budget. ChatContentParts assembles
// the Chat content array (text part first, media parts next); callers emit
// their text-only representation when len(Prepared.Sent) == 0.
func PrepareChatMessage(ctx context.Context, req *service.CompletionRequest,
	atts []service.MediaAttachment, budget *Budget, policy egress.Policy, supports Supports) (Prepared[ChatPart], error) {
	return Prepare(ctx, req, atts, budget, policy, supports, chatPart)
}

// ChatContentParts assembles the Chat Completions content parts: the text part
// carrying CombineTextNotes(text, notes) comes first when text is non-empty or
// notes exist, followed by the media parts in attachment order.
func ChatContentParts(text string, notes []string, media []ChatPart) []ChatPart {
	parts := make([]ChatPart, 0, len(media)+1)
	if text != "" || len(notes) > 0 {
		parts = append(parts, ChatPart{Type: "text", Text: CombineTextNotes(text, notes)})
	}
	return append(parts, media...)
}

// RetryAttachmentNote builds the note appended for one sent attachment on the
// text-only retry (R5): it identifies the attachment by safe kind and
// sanitized filename and appends its signed media-proxy download URL when
// present (R9 revision: the attachment's own signed URL is allowed; id and
// byte count stay forbidden and logs never carry URLs). It is a single line so
// the retry text keeps one note per line.
func RetryAttachmentNote(att service.MediaAttachment) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = "anexo"
	}
	kind := InputKind(att)
	if kind == "" {
		kind = "desconhecido"
	}
	note := fmt.Sprintf("[Anexo %s %q retirado nesta tentativa somente texto.", kind, name)
	if media.IsSignedProxyURL(att.URL) {
		note += " Disponível para download em: " + att.URL
	}
	return note + "]"
}
