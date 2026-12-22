package openai

import (
	"context"
	"fmt"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
)

// completeCustomResponses runs one completion against the custom Responses
// endpoint: every input attachment is sent inline — there is no local refusal
// by type or MIME; a fetch or size failure (or the 50 MiB encoded audio cap)
// degrades locally, while a provider rejection follows the text-only retry.
// completionBodies prepares the first body and the text-only retry closure
// once, the POST to /responses goes through postWithRetry with the completion
// scanner in strict mode, and the decoded body is validated once by
// ValidateResponsesAndMedia — never through CreateResponse, ValidateResponses
// or a second decode. The discards become 1-based issues: on failure they are
// logged before the error is returned, on success they travel to V4 through
// the response, and the attachment names number the accepted media in order,
// so discarded candidates never consume a name number. Every error leaves
// under the single completion prefix, wrapped once, keeping errors.As/Is
// intact.
func (p *Provider) completeCustomResponses(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, startTime time.Time) (*service.CompletionResponse, error) {
	body, rebuild, count, err := p.completionBodies(ctx, req, model, maxTokens, temperature, true)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}

	var result custombody.ResponsesResponse
	if err := p.client.postWithRetry(ctx, req, "/responses", body, rebuild, count, &result, true); err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}

	mediaItems, discards, err := custombody.ValidateResponsesAndMedia(&result, p.client.apiKey)
	issues := make([]service.OutputAttachmentIssue, 0, len(discards))
	for _, discard := range discards {
		issues = append(issues, service.OutputAttachmentIssue{Index: discard.Index, Reason: discard.Reason})
	}
	if err != nil {
		logOutputIssues(issues)
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}

	attachments := make([]service.MediaAttachment, 0, len(mediaItems))
	for i, item := range mediaItems {
		attachments = append(attachments, outputAttachment(item, i+1))
	}

	tokensUsed := result.Usage.TotalTokens
	if tokensUsed == 0 {
		tokensUsed = result.Usage.InputTokens + result.Usage.OutputTokens
	}
	finishReason := "stop"
	if result.Status == "incomplete" {
		finishReason = "length"
	}
	return &service.CompletionResponse{
		Content:          result.Text(),
		Model:            result.Model,
		TokensUsed:       tokensUsed,
		PromptTokens:     result.Usage.InputTokens,
		CompTokens:       result.Usage.OutputTokens,
		FinishReason:     finishReason,
		LatencyMs:        time.Since(startTime).Milliseconds(),
		Attachments:      attachments,
		AttachmentIssues: issues,
	}, nil
}
