package openai

import (
	"context"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
)

// nativeCurrentAttachments returns the attachments of the current message (the
// last of req.Messages), the only ones the native path maps: history keeps its
// text untouched, mirroring the custom path. It never allocates.
func nativeCurrentAttachments(req *service.CompletionRequest) []service.MediaAttachment {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].Attachments
}

// nativeMessages maps the service request onto the two message lists of one
// native Chat Completions completion: first is the multimodal attempt and
// retry is its text-only rebuild, both built from the same preparation (no new
// download on the retry). System prompt and history are text-only string
// contents, byte-identical to the previous representation. The current (last)
// message maps its attachments through mediamap.PrepareChatMessage with
// SupportsAll and the egress policy derived from AllowLocalEndpoints: with no
// really sent part it keeps string content (text plus degradation notes;
// identical to the original text when there are no notes); with sent parts it
// carries mediamap.ChatContentParts (text part first, media parts in order)
// and its retry content is the string text plus the degradation notes and one
// RetryAttachmentNote per sent attachment. sent is the number of attachments
// really sent (the retry gate). A canceled context aborts with its error and
// no message list.
func (p *Provider) nativeMessages(ctx context.Context, req *service.CompletionRequest) (first, retry []ChatMessage, sent int, err error) {
	first = make([]ChatMessage, 0, len(req.Messages)+1)
	retry = make([]ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		system := ChatMessage{Role: "system", Content: req.SystemPrompt}
		first = append(first, system)
		retry = append(retry, system)
	}
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		current := ChatMessage{Role: msg.Role, Content: msg.Content}
		rebuild := ChatMessage{Role: msg.Role, Content: msg.Content}
		if i == last && len(msg.Attachments) > 0 {
			prepared, prepErr := mediamap.PrepareChatMessage(ctx, req, msg.Attachments,
				mediamap.NewBudget(), egress.Policy{AllowLocal: p.client.allowLocal}, mediamap.SupportsAll)
			if prepErr != nil {
				return nil, nil, 0, prepErr
			}
			sent = len(prepared.Sent)
			textOnly := mediamap.CombineTextNotes(msg.Content, prepared.Notes)
			if sent == 0 {
				current.Content = textOnly
				rebuild.Content = textOnly
			} else {
				current.Content = mediamap.ChatContentParts(msg.Content, prepared.Notes, prepared.Parts)
				notes := make([]string, 0, len(prepared.Notes)+len(prepared.Sent))
				notes = append(notes, prepared.Notes...)
				for _, att := range prepared.Sent {
					notes = append(notes, mediamap.RetryAttachmentNote(att))
				}
				rebuild.Content = mediamap.CombineTextNotes(msg.Content, notes)
			}
		}
		first = append(first, current)
		retry = append(retry, rebuild)
	}
	return first, retry, sent, nil
}
