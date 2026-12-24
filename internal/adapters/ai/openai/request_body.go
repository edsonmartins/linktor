package openai

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// errPartStyleMismatch reports a mapped part that is not a part of the target
// wire style: a programming error of the mapping chain, returned instead of
// panicking on a type assertion or dropping the part silently, which would
// desynchronize the sent-part count the retry gate of R5 relies on.
var errPartStyleMismatch = errors.New("mapped attachment part does not match the wire style")

// mapMessages maps the service request onto the intermediate messages of the
// custom wire: history keeps role and text untouched, and only the current
// (last) message maps its attachments, in received order, against the
// aggregate media balance starting at media.MaxMediaBytes (R1/R4). Every
// attachment is sent inline — there is no local refusal by type or MIME; a
// fetch or size failure degrades locally, while a provider rejection follows
// the text-only retry. Each accepted part adds the part, its retryNote and the
// cost debit; each local failure adds a note and exactly one
// ai_attachment_degraded log. A canceled context aborts the mapping with no
// part, note or log for the canceled attachment: the context is checked on
// entry and again after every mapping, including after a download (R4).
func (p *Provider) mapMessages(ctx context.Context, req *service.CompletionRequest, responses bool) ([]mappedMessage, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	msgs := make([]mappedMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, mappedMessage{role: "system", text: req.SystemPrompt})
	}
	count := 0
	last := len(req.Messages) - 1
	policy := egress.Policy{AllowLocal: p.client.allowLocal}
	for i, msg := range req.Messages {
		mapped := mappedMessage{role: msg.Role, text: msg.Content}
		if i == last {
			if responses {
				// Documented exception to the Prepare delegation: the Responses
				// shape needs a per-kind builder plus a pre-GET audio encoded
				// cap (media.ResponsesAudioMaxBytes) that BuildPart cannot
				// express — Prepare builds only after the fetch and maps
				// Supports=false to unsupported_media, not too_large. The
				// atomic rules are mediamap's (InputKind, FetchWithBudget,
				// ResolveInlineMIME, InlineDataURL, InlineFilename,
				// ReasonTooLarge); this loop only mirrors Prepare's ordering,
				// balance, count and cancellation contract and must follow it.
				remaining := media.MaxMediaBytes
				for _, att := range msg.Attachments {
					part, cost, reason := p.mapResponsesAttachment(ctx, req, att, remaining)
					if err := ctx.Err(); err != nil {
						return nil, 0, err
					}
					if reason != "" {
						mapped.notes = append(mapped.notes, mediamap.AttachmentNote(att, reason))
						mediamap.LogAttachmentDegraded(req, att, reason)
						continue
					}
					mapped.parts = append(mapped.parts, part)
					mapped.retryNotes = append(mapped.retryNotes, mediamap.RetryAttachmentNote(att))
					count++
					remaining -= cost
				}
			} else {
				prepared, err := mediamap.PrepareChatMessage(ctx, req, msg.Attachments,
					mediamap.NewBudget(), policy, mediamap.SupportsAll)
				if err != nil {
					return nil, 0, err
				}
				mapped.notes = prepared.Notes
				for _, part := range prepared.Parts {
					mapped.parts = append(mapped.parts, part)
				}
				for _, att := range prepared.Sent {
					mapped.retryNotes = append(mapped.retryNotes, mediamap.RetryAttachmentNote(att))
				}
				count += len(prepared.Sent)
			}
		}
		msgs = append(msgs, mapped)
	}
	return msgs, count, nil
}

// requestBody serializes the mapped messages into the JSON body of the custom
// endpoint of the requested style (R2/R3): every text-only message — and the
// whole text-only retry — carries content as a JSON string with bytes
// identical to the #16 marshal of the same string, while a message that sent
// parts carries the style-typed part array with the text/input_text part
// first, only when there is text or notes (R4). The Responses style clamps
// max_output_tokens to the API minimum and always sends store:false (#16). A
// marshal failure aborts the body: no partial body is ever returned.
func requestBody(msgs []mappedMessage, model string, maxTokens int, temperature float64, responses bool, retry bool) ([]byte, error) {
	wire := make([]customMessage, 0, len(msgs))
	for _, m := range msgs {
		content, err := messageContent(m, responses, retry)
		if err != nil {
			return nil, err
		}
		wire = append(wire, customMessage{Role: m.role, Content: content})
	}
	if responses {
		if maxTokens < custombody.ResponsesMinOutputTokens {
			maxTokens = custombody.ResponsesMinOutputTokens
		}
		return json.Marshal(customResponsesRequest{
			Model:           model,
			Input:           wire,
			MaxOutputTokens: maxTokens,
			Store:           false,
		})
	}
	return json.Marshal(customChatRequest{
		Model:       model,
		Messages:    wire,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	})
}

// messageContent builds one wire message: without parts — or on the text-only
// retry — content is textContent of text plus the notes, plus the retryNotes
// only on the retry, from a fresh slice so the mapped originals stay
// untouched (R5). With parts, content is the style-typed array prefixed with
// the text/input_text part only when there is text or notes (R4). The parts
// are converted with the comma-ok form: invalid data returns
// errPartStyleMismatch instead of panicking.
func messageContent(m mappedMessage, responses bool, retry bool) (customContent, error) {
	if retry || len(m.parts) == 0 {
		notes := m.notes
		if retry {
			notes = make([]string, 0, len(m.notes)+len(m.retryNotes))
			notes = append(notes, m.notes...)
			notes = append(notes, m.retryNotes...)
		}
		return textContent(mediamap.CombineTextNotes(m.text, notes)), nil
	}
	text := mediamap.CombineTextNotes(m.text, m.notes)
	hasText := m.text != "" || len(m.notes) > 0
	if responses {
		parts := make([]customResponsesPart, 0, len(m.parts)+1)
		if hasText {
			parts = append(parts, customResponsesPart{Type: "input_text", Text: text})
		}
		for _, part := range m.parts {
			typed, ok := part.(customResponsesPart)
			if !ok {
				return customContent{}, errPartStyleMismatch
			}
			parts = append(parts, typed)
		}
		return responsesPartsContent(parts), nil
	}
	parts := make([]customChatPart, 0, len(m.parts)+1)
	if hasText {
		parts = append(parts, customChatPart{Type: "text", Text: text})
	}
	for _, part := range m.parts {
		typed, ok := part.(customChatPart)
		if !ok {
			return customContent{}, errPartStyleMismatch
		}
		parts = append(parts, typed)
	}
	return chatPartsContent(parts), nil
}

// completionBodies maps the request once and returns the two bodies of the
// custom completion: the first JSON body and the rebuild closure that
// reconstructs the text-only retry from the same mapped messages, with no new
// download and no new log (R5). The count reports the parts really sent, the
// gate of the single retry. A marshal failure propagates: the caller never
// sends a partial body.
func (p *Provider) completionBodies(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, responses bool) ([]byte, func() ([]byte, error), int, error) {
	msgs, count, err := p.mapMessages(ctx, req, responses)
	if err != nil {
		return nil, nil, 0, err
	}
	body, err := requestBody(msgs, model, maxTokens, temperature, responses, false)
	if err != nil {
		return nil, nil, 0, err
	}
	rebuild := func() ([]byte, error) {
		return requestBody(msgs, model, maxTokens, temperature, responses, true)
	}
	return body, rebuild, count, nil
}
