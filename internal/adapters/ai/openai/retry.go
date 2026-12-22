package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// postWithRetry sends one completion to a custom endpoint and, when the
// endpoint rejects a request that really carried parts with a 4xx, rebuilds
// the body as text-only and retries exactly once (R5). The retry log carries
// only the status, the part count and the canonical message id (R9).
func (c *Client) postWithRetry(ctx context.Context, req *service.CompletionRequest, path string, body []byte, rebuild func() ([]byte, error), count int, dest any, strict bool) error {
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return fmt.Errorf("rate limit wait: %w", err)
	}

	err := c.postCompletion(ctx, path, body, dest, strict)
	if err == nil {
		return nil
	}

	var statusErr *APIStatusError
	if !errors.As(err, &statusErr) {
		return err
	}
	if statusErr.StatusCode < http.StatusBadRequest || statusErr.StatusCode > 499 || count <= 0 || ctx.Err() != nil {
		return err
	}

	textBody, err := rebuild()
	if err != nil {
		return err
	}

	logger.Warn("ai_multimodal_retry_text_only", append(logMessageIDField(req.MessageID),
		zap.Int("status", statusErr.StatusCode),
		zap.Int("attachment_count", count),
	)...)

	if err := c.rateLimiter.Wait(ctx); err != nil {
		return fmt.Errorf("rate limit wait: %w", err)
	}
	return c.postCompletion(ctx, path, textBody, dest, strict)
}
