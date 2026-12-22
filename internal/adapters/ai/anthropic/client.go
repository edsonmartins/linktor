package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/egress"
)

const (
	defaultBaseURL    = "https://api.anthropic.com/v1"
	defaultTimeout    = 120 * time.Second
	defaultMaxRetries = 3
	apiVersion        = "2023-06-01"
)

// Client is an Anthropic API client
type Client struct {
	httpClient  *http.Client
	baseURL     string
	apiKey      string
	rateLimiter *rate.Limiter
	mu          sync.RWMutex
}

// ClientConfig holds configuration for the Anthropic client
type ClientConfig struct {
	APIKey     string
	BaseURL    string
	Timeout    time.Duration
	MaxRetries int
	RateLimit  int // requests per minute
}

// NewClient creates a new Anthropic client
func NewClient(config *ClientConfig) *Client {
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}

	rateLimit := config.RateLimit
	if rateLimit == 0 {
		rateLimit = 60 // Default 60 requests per minute
	}

	return &Client{
		httpClient: &http.Client{
			Timeout: timeout,
			// A 307/308 replay of the POST (including media) must stay on the
			// configured origin; external hosts are rejected before sending.
			CheckRedirect: egress.SameOriginRedirect,
		},
		baseURL:     baseURL,
		apiKey:      config.APIKey,
		rateLimiter: rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
	}
}

// MessageRequest represents a messages API request
type MessageRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	MaxTokens   int       `json:"max_tokens"`
	Temperature float64   `json:"temperature,omitempty"`
	TopP        float64   `json:"top_p,omitempty"`
	TopK        int       `json:"top_k,omitempty"`
	System      string    `json:"system,omitempty"`
	StopSeq     []string  `json:"stop_sequences,omitempty"`
	Stream      bool      `json:"stream,omitempty"`
	Metadata    *Metadata `json:"metadata,omitempty"`
}

// Message represents a message in the conversation
type Message struct {
	Role    string         `json:"role"` // user, assistant
	Content []ContentBlock `json:"content"`
}

// ContentBlock represents a content block in a message
type ContentBlock struct {
	Type   string         `json:"type"` // text, image, document
	Text   string         `json:"text,omitempty"`
	Source *ContentSource `json:"source,omitempty"`
}

// ContentSource is the inline base64 source of an image or document block.
type ContentSource struct {
	Type      string `json:"type"` // base64
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// Metadata represents optional metadata
type Metadata struct {
	UserID string `json:"user_id,omitempty"`
}

// MessageResponse represents a messages API response
type MessageResponse struct {
	ID           string         `json:"id"`
	Type         string         `json:"type"`
	Role         string         `json:"role"`
	Content      []ContentBlock `json:"content"`
	Model        string         `json:"model"`
	StopReason   string         `json:"stop_reason"`
	StopSequence string         `json:"stop_sequence,omitempty"`
	Usage        Usage          `json:"usage"`
}

// Usage represents token usage
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// APIError represents an Anthropic API error
type APIError struct {
	Type  string      `json:"type"`
	Error ErrorDetail `json:"error"`
}

// ErrorDetail contains error details
type ErrorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// APIStatusError reports an Anthropic API failure by HTTP status and, only
// when the response carries one, a documented Anthropic error type: the
// upstream message and raw body never travel with it (m4/R9).
type APIStatusError struct {
	StatusCode int
	ErrorType  string
}

// knownErrorTypes is Anthropic's documented error-type vocabulary: only these
// fixed names may leave the client, so a hostile body cannot echo secrets or
// free text through the error type.
var knownErrorTypes = map[string]bool{
	"invalid_request_error": true,
	"authentication_error":  true,
	"permission_error":      true,
	"not_found_error":       true,
	"request_too_large":     true,
	"rate_limit_error":      true,
	"api_error":             true,
	"overloaded_error":      true,
}

// Error returns the sanitized status and, when known, the documented type.
func (e *APIStatusError) Error() string {
	if e.ErrorType != "" {
		return fmt.Sprintf("API error (%d): %s", e.StatusCode, e.ErrorType)
	}
	return fmt.Sprintf("API error (%d)", e.StatusCode)
}

// HTTPStatus implements mediamap.StatusError so RetryEligible classifies it.
func (e *APIStatusError) HTTPStatus() int { return e.StatusCode }

// newAPIStatusError builds the sanitized error of a non-200 response: the
// bounded read only extracts a documented error type, never the message or raw
// body; a truncated, oversized or non-JSON body yields the status-only error.
func newAPIStatusError(resp *http.Response) *APIStatusError {
	apiErr := &APIStatusError{StatusCode: resp.StatusCode}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, upstreamerr.MaxErrorBodyBytes))
	if err != nil {
		return apiErr
	}
	var envelope APIError
	if json.Unmarshal(raw, &envelope) == nil && knownErrorTypes[envelope.Error.Type] {
		apiErr.ErrorType = envelope.Error.Type
	}
	return apiErr
}

// CreateMessage creates a message completion
func (c *Client) CreateMessage(ctx context.Context, req *MessageRequest) (*MessageResponse, error) {
	// Wait for rate limiter
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		// Transport renders no URL/redirect Location (upstreamerr.Transport).
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, newAPIStatusError(resp)
	}

	respBody, err := upstreamerr.ReadSuccessBody(resp.Body)
	if err != nil {
		return nil, err
	}

	var result MessageResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, upstreamerr.InvalidResponse(err)
	}

	return &result, nil
}

// setHeaders sets the required headers for API requests
func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("anthropic-version", apiVersion)
}

// IsConfigured returns true if the client is configured with an API key
func (c *Client) IsConfigured() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.apiKey != ""
}

// Models returns a list of available models
func (c *Client) Models() []string {
	return []string{
		"claude-3-5-sonnet-20241022",
		"claude-3-5-haiku-20241022",
		"claude-3-opus-20240229",
		"claude-3-sonnet-20240229",
		"claude-3-haiku-20240307",
	}
}

// DefaultModel returns the default model
func (c *Client) DefaultModel() string {
	return "claude-3-5-sonnet-20241022"
}

// NewTextMessage creates a simple text message
func NewTextMessage(role, text string) Message {
	return Message{
		Role: role,
		Content: []ContentBlock{
			{Type: "text", Text: text},
		},
	}
}

// GetTextContent extracts text content from a message response
func GetTextContent(resp *MessageResponse) string {
	for _, block := range resp.Content {
		if block.Type == "text" {
			return block.Text
		}
	}
	return ""
}
