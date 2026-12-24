package openai

import (
	"context"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
)

// completeCustomMultimodal scopes one whole custom completion — input GET,
// POST and the single text-only retry — with the process-wide slot (R7 -> A4):
// the slot is acquired before any preparation, so no other custom provider
// touches the network while a completion holds it, the error is propagated
// as-is (errors.Is identifies context deadlines), and the release is
// registered with defer immediately after success, freeing the slot on every
// exit including errors and cancellation. Input media is always inline for
// both styles — there is no local refusal by type or MIME; a fetch or size
// failure degrades locally, while a provider rejection follows the text-only
// retry that lives inside each style's postWithRetry and never re-acquires the
// slot. Style selection ignores attachments (finding 7): only
// entity.CustomAPIStyleResponses goes to Responses; empty and every other
// style follow Chat.
func (p *Provider) completeCustomMultimodal(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, startTime time.Time) (*service.CompletionResponse, error) {
	release, err := acquireCustomCompletionSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	if p.customAPIStyle == entity.CustomAPIStyleResponses {
		return p.completeCustomResponses(ctx, req, model, maxTokens, temperature, startTime)
	}
	return p.completeCustomChat(ctx, req, model, maxTokens, temperature, startTime)
}
