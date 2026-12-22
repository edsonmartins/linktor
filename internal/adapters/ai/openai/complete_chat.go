package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
)

// completeCustomChat runs one custom Chat Completions completion (R3–R6/R8/R9 ->
// A1–A3): every input attachment is sent inline — there is no local refusal by
// type or MIME; a fetch or size failure degrades locally, while a provider
// rejection follows the text-only retry. completionBodies maps the request once
// into the first body and the text-only rebuild closure of R5; the first body
// goes to /chat/completions through the completion transport with the
// completion scanner in non-strict mode and a raw destination, and the single
// retry is postWithRetry's text-only rebuild gated on the sent-part count.
// After a successful 200 the raw body is extracted exactly once by extractChat
// against the normalized client credential — no decode or validation retry —
// and every failure leaves the function exactly once through the shared
// "OpenAI completion failed: " wrapper, preserving errors.As (R9). LatencyMs
// covers the whole call, including wait, download and retry.
func (p *Provider) completeCustomChat(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, startTime time.Time) (*service.CompletionResponse, error) {
	body, rebuild, count, err := p.completionBodies(ctx, req, model, maxTokens, temperature, false)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	var raw json.RawMessage
	if err := p.client.postWithRetry(ctx, req, "/chat/completions", body, rebuild, count, &raw, false); err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	resp, err := extractChat(raw, p.client.apiKey)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
	resp.LatencyMs = time.Since(startTime).Milliseconds()
	return resp, nil
}
