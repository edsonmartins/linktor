package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/egress"
)

const (
	userAgent      = "linktor/1.0"
	defaultTimeout = 60 * time.Second
)

// client is a dedicated Opencode gateway HTTP client. It carries no rate
// limiter and no model catalog: the catalog is fetched separately by the
// provider layer.
type client struct {
	httpClient *http.Client
	baseURL    string
	apiKey     string // effective key, already normalized with egress.NormalizeAPIKey
}

// statusError adds the HTTP status of a gateway failure to the sanitized
// upstream diagnostic without changing its rendered text or unwrap targets, so
// mediamap.RetryEligible can classify 4xx failures.
type statusError struct {
	status int
	err    error
}

func (e statusError) Error() string   { return e.err.Error() }
func (e statusError) Unwrap() error   { return e.err }
func (e statusError) HTTPStatus() int { return e.status }

// bodyReadRecorder wraps a non-200 response body to keep the read error that
// upstreamerr.ReadHTTPError discards (its io.ReadAll error is lost and the
// diagnostic reports only "body unavailable"). Normal EOF is not a failure;
// any other read error (timeout, cancellation, interrupted body) means the
// response was not read completely.
type bodyReadRecorder struct {
	io.ReadCloser
	err error
}

func (b *bodyReadRecorder) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF && b.err == nil {
		b.err = err
	}
	return n, err
}

// bodyReadFailure exposes the sanitized diagnostic and the read cause of an
// incomplete non-200 body. It keeps the diagnostic as text and unwraps only
// the cause: *upstreamerr.UpstreamError implements HTTPStatus since P2, so
// wrapping it here would expose a retryable status on timeout or cancellation.
// The status is attached separately by statusError for non-context failures.
type bodyReadFailure struct {
	diag  string
	cause error
}

func (e bodyReadFailure) Error() string                       { return e.diag }
func (e bodyReadFailure) SanitizedUpstreamDiagnostic() string { return e.diag }
func (e bodyReadFailure) Unwrap() error                       { return e.cause }

// newClient returns a dedicated Opencode HTTP client. apiKey is normalized
// with egress.NormalizeAPIKey (trim trailing spaces/tabs) so the effective
// Authorization value is used both on the wire and for diagnostic redaction.
// timeout <= 0 uses defaultTimeout.
func newClient(baseURL, apiKey string, timeout time.Duration) *client {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &client{
		httpClient: &http.Client{Timeout: timeout, CheckRedirect: egress.SameOriginRedirect},
		baseURL:    baseURL,
		apiKey:     egress.NormalizeAPIKey(apiKey),
	}
}

// chatMessage is one input message of chatRequest.Messages. Content is a
// string on text-only requests (wire byte-identical to the previous typed
// string) or a []mediamap.ChatPart array when attachments are sent. Responses
// decode into chatResponseMessage; this input type is never used to decode a
// response.
type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// chatResponseMessage is one assistant message of chatResponse: response
// content is always text.
type chatResponseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequest is the OpenAI-compatible chat completion payload.
type chatRequest struct {
	Model          string              `json:"model,omitempty"`
	Messages       []chatMessage       `json:"messages"`
	MaxTokens      int                 `json:"max_tokens,omitempty"`
	Temperature    float64             `json:"temperature,omitempty"`
	ResponseFormat *chatResponseFormat `json:"response_format,omitempty"`
}

// chatResponseFormat selects the completion format (json_object).
type chatResponseFormat struct {
	Type string `json:"type"`
}

// chatResponse is one chat completion response.
type chatResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Model   string       `json:"model,omitempty"`
	Choices []chatChoice `json:"choices"`
	Usage   chatUsage    `json:"usage"`
}

// chatChoice is one completion choice.
type chatChoice struct {
	Index        int                 `json:"index"`
	Message      chatResponseMessage `json:"message"`
	FinishReason string              `json:"finish_reason"`
}

// chatUsage reports token usage.
type chatUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// chat posts to {baseURL}/chat/completions with Content-Type, Authorization:
// Bearer <effective key>, User-Agent linktor/1.0, and x-opencode-session only
// when sessionID is non-empty. Non-200 responses are read up to
// upstreamerr.MaxErrorBodyBytes and returned as a local *upstreamerr.UpstreamError
// diagnostic (status plus a known envelope error.type, free text withheld).
func (c *client) chat(ctx context.Context, req *chatRequest, sessionID string) (*chatResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("User-Agent", userAgent)
	if sessionID != "" {
		httpReq.Header.Set("x-opencode-session", sessionID)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body := &bodyReadRecorder{ReadCloser: resp.Body}
		resp.Body = body
		diag := upstreamerr.ReadHTTPError(resp, upstreamerr.MaxErrorBodyBytes, true)
		if body.err == nil {
			return nil, statusError{status: resp.StatusCode, err: diag}
		}
		failure := bodyReadFailure{diag: diag.Error(), cause: body.err}
		var timeout interface{ Timeout() bool }
		if errors.Is(body.err, context.Canceled) || errors.Is(body.err, context.DeadlineExceeded) ||
			(errors.As(body.err, &timeout) && timeout.Timeout()) {
			return nil, failure
		}
		return nil, statusError{status: resp.StatusCode, err: failure}
	}

	respBody, err := upstreamerr.ReadSuccessBody(resp.Body)
	if err != nil {
		return nil, err
	}
	var result chatResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, upstreamerr.InvalidResponse(err)
	}
	return &result, nil
}
