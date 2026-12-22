package mediamap

import (
	"context"
	"errors"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// StatusError is implemented by adapter errors that carry the HTTP status of
// the failure: a real response status or a status the adapter recognized in an
// in-band gateway error.
type StatusError interface {
	error
	HTTPStatus() int
}

// RetryEligible reports whether a failed completion should be retried once as
// text-only: at least one attachment was actually sent, err carries a
// recognized 4xx status (400–499), and the failure is not a context
// cancellation.
func RetryEligible(err error, sentAttachments int) bool {
	if err == nil || sentAttachments <= 0 {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var statusErr StatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	status := statusErr.HTTPStatus()
	return status >= 400 && status <= 499
}

// LogRetryTextOnly emits ai_multimodal_retry_text_only with only the status,
// the sent attachment count and the canonical message id (dropped unless it is
// a canonical lowercase UUID).
func LogRetryTextOnly(req *service.CompletionRequest, status, sentAttachments int) {
	logger.Warn("ai_multimodal_retry_text_only", append(logMessageIDField(req.MessageID),
		zap.Int("status", status),
		zap.Int("attachment_count", sentAttachments),
	)...)
}
