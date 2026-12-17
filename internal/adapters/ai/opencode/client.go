package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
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

// newClient returns a dedicated Opencode HTTP client. apiKey is normalized
// with egress.NormalizeAPIKey (trim trailing spaces/tabs) so the effective
// Authorization value is used both on the wire and for diagnostic redaction.
// timeout <= 0 uses defaultTimeout.
func newClient(baseURL, apiKey string, timeout time.Duration) *client {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &client{
		httpClient: &http.Client{Timeout: timeout, CheckRedirect: sameOriginRedirect},
		baseURL:    baseURL,
		apiKey:     egress.NormalizeAPIKey(apiKey),
	}
}

// sameOriginRedirect confines redirects to the original origin (same scheme
// and host) so the Authorization header is never replayed to another host or
// downgraded to HTTP.
func sameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("too many redirects")
	}
	if len(via) == 0 {
		return nil
	}
	original := via[0].URL
	if !strings.EqualFold(req.URL.Scheme, original.Scheme) ||
		!strings.EqualFold(req.URL.Host, original.Host) {
		return fmt.Errorf("redirect outside the original origin")
	}
	if req.URL.User != nil {
		return fmt.Errorf("redirect URL must not include credentials")
	}
	return nil
}

// chatMessage is one message of a chat completion exchange.
type chatMessage struct {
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
	Index        int         `json:"index"`
	Message      chatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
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
// upstreamerr.MaxErrorBodyBytes (best-effort) and returned as a sanitized
// *upstreamerr.UpstreamError retaining the envelope error.type when present.
func (c *client) chat(ctx context.Context, req *chatRequest, sessionID string) (*chatResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("User-Agent", userAgent)
	if sessionID != "" {
		httpReq.Header.Set("x-opencode-session", sessionID)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		// Transport errors (including an invalid redirect Location) can embed
		// upstream text; sanitize before it reaches logs or EscalateReason.
		return nil, upstreamerr.Wrap(fmt.Errorf("execute request: %w", err), c.apiKey)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, upstreamerr.MaxErrorBodyBytes))
		return nil, upstreamerr.New(resp.StatusCode, errorDiagnostic(raw), c.apiKey)
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	var result chatResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}
	return &result, nil
}

// errorDiagnostic builds the best-effort diagnostic of a non-200 body: the
// envelope error type and message when parseable, the raw bytes otherwise
// (including bodies interrupted or larger than the read budget).
func errorDiagnostic(raw []byte) string {
	var envelope struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) == nil {
		if envelope.Error.Type != "" && envelope.Error.Message != "" {
			return envelope.Error.Type + ": " + envelope.Error.Message
		}
		if envelope.Error.Message != "" {
			return envelope.Error.Message
		}
	}
	return string(raw)
}
