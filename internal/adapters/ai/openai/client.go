package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/egress"
	"go.uber.org/zap"
	"golang.org/x/time/rate"
)

const (
	defaultBaseURL    = "https://api.openai.com/v1"
	defaultTimeout    = 60 * time.Second
	defaultMaxRetries = 3
)

// Client is an OpenAI API client
type Client struct {
	httpClient         *http.Client
	baseURL            string
	apiKey             string
	orgID              string
	rateLimiter        *rate.Limiter
	customEndpoint     bool
	allowLocal         bool
	extraHeaders       map[string]string
	errorBodyReadLimit int64
	restrictRedirects  bool
	decodeChoiceErrors bool
	mu                 sync.RWMutex
}

// ClientConfig holds configuration for the OpenAI client
type ClientConfig struct {
	APIKey              string
	OrgID               string
	BaseURL             string
	Timeout             time.Duration
	MaxRetries          int
	RateLimit           int // requests per minute
	CustomEndpoint      bool
	AllowLocalEndpoints bool
	// ExtraHeaders are applied before the fixed headers in setHeaders; the
	// fixed header names (Content-Type, Authorization, OpenAI-Organization)
	// are reserved and win any collision even when their fixed value is
	// omitted. nil is a no-op: requests stay byte-identical.
	ExtraHeaders map[string]string
	// ErrorBodyReadLimit, when positive, caps non-200 response body reads
	// and exposes only sanitized messages from complete error envelopes.
	// A non-positive value preserves legacy reads and diagnostics.
	ErrorBodyReadLimit int64
	// RestrictRedirects, when true, refuses redirects that leave the original
	// origin (same scheme and host) instead of the legacy default policy. A
	// false value preserves the legacy redirect behavior.
	RestrictRedirects bool
	// DecodeChoiceErrors opts into OpenRouter's in-band choice errors and
	// bounded, sanitized handling of successful HTTP responses.
	DecodeChoiceErrors bool
}

// NewClient creates a new OpenAI client
func NewClient(config *ClientConfig) *Client {
	baseURL := config.BaseURL
	if baseURL == "" && !config.CustomEndpoint {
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

	httpClient := &http.Client{Timeout: timeout}
	if config.RestrictRedirects {
		httpClient.CheckRedirect = egress.SameOriginRedirect
	}
	apiKey := config.APIKey
	if config.CustomEndpoint {
		// net/http trims trailing spaces/tabs from header values; use the same
		// effective credential for the Authorization header and response
		// filtering. Built-in providers keep the raw key unchanged.
		httpClient = egress.NewHTTPClient(egress.Policy{AllowLocal: config.AllowLocalEndpoints}, timeout)
		apiKey = egress.NormalizeAPIKey(apiKey)
	}
	return &Client{
		httpClient:         httpClient,
		baseURL:            baseURL,
		apiKey:             apiKey,
		orgID:              config.OrgID,
		rateLimiter:        rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
		customEndpoint:     config.CustomEndpoint,
		allowLocal:         config.AllowLocalEndpoints,
		extraHeaders:       config.ExtraHeaders,
		errorBodyReadLimit: config.ErrorBodyReadLimit,
		restrictRedirects:  config.RestrictRedirects,
		decodeChoiceErrors: config.DecodeChoiceErrors,
	}
}

// ChatCompletionRequest represents a chat completion request
type ChatCompletionRequest struct {
	Model            string          `json:"model"`
	Messages         []ChatMessage   `json:"messages"`
	MaxTokens        int             `json:"max_tokens,omitempty"`
	Temperature      float64         `json:"temperature,omitempty"`
	TopP             float64         `json:"top_p,omitempty"`
	N                int             `json:"n,omitempty"`
	Stream           bool            `json:"stream,omitempty"`
	Stop             []string        `json:"stop,omitempty"`
	PresencePenalty  float64         `json:"presence_penalty,omitempty"`
	FrequencyPenalty float64         `json:"frequency_penalty,omitempty"`
	User             string          `json:"user,omitempty"`
	ResponseFormat   *ResponseFormat `json:"response_format,omitempty"`
}

// ChatMessage is one input message of ChatCompletionRequest.Messages or
// ResponsesRequest.Input. Content is a string on text-only requests (wire
// byte-identical to the previous typed string) or a parts array (for Chat:
// []mediamap.ChatPart) when attachments are sent. Responses decode into
// ChatResponseMessage; this input type is never used to decode a response.
type ChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
	Name    string `json:"name,omitempty"`
}

// ChatResponseMessage is one assistant message of ChatCompletionResponse:
// response content is always text. Decoded from responses once Choice.Message
// switches to it (Task 30); the probe handler (Task 29) already consumes it.
type ChatResponseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}

// ResponseFormat specifies the format of the response
type ResponseFormat struct {
	Type string `json:"type"` // text, json_object
}

// ChatCompletionResponse represents a chat completion response
type ChatCompletionResponse struct {
	ID                string   `json:"id"`
	Object            string   `json:"object"`
	Created           int64    `json:"created"`
	Model             string   `json:"model"`
	Choices           []Choice `json:"choices"`
	Usage             Usage    `json:"usage"`
	SystemFingerprint string   `json:"system_fingerprint,omitempty"`
	// Error carries a top-level in-band error some gateways (OpenRouter) report
	// in an HTTP 200 response; ignored unless DecodeChoiceErrors is set.
	Error *ChoiceError `json:"-"`
}

// Choice represents a completion choice
type Choice struct {
	Index        int                 `json:"index"`
	Message      ChatResponseMessage `json:"message"`
	FinishReason string              `json:"finish_reason"`
	// Error carries an in-band error some gateways (OpenRouter) report inside
	// a choice of an HTTP 200 response.
	Error *ChoiceError `json:"-"`
}

// ChoiceError is an in-band error object inside a chat choice or at the top
// level of an HTTP 200 response.
type ChoiceError struct {
	Code    interface{} `json:"code"`
	Message string      `json:"message"`
}

// UnmarshalJSON accepts either an error object or a plain error string.
func (e *ChoiceError) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		e.Message = text
		return nil
	}
	type alias ChoiceError
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*e = ChoiceError(decoded)
	return nil
}

// Usage represents token usage
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// EmbeddingRequest represents an embedding request
type EmbeddingRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
	User  string `json:"user,omitempty"`
}

// EmbeddingResponse represents an embedding response
type EmbeddingResponse struct {
	Object string          `json:"object"`
	Data   []EmbeddingData `json:"data"`
	Model  string          `json:"model"`
	Usage  Usage           `json:"usage"`
}

// EmbeddingData represents embedding data
type EmbeddingData struct {
	Object    string    `json:"object"`
	Embedding []float64 `json:"embedding"`
	Index     int       `json:"index"`
}

// APIError represents an OpenAI API error
type APIError struct {
	Error struct {
		Message string      `json:"message"`
		Type    string      `json:"type"`
		Param   interface{} `json:"param"`
		Code    interface{} `json:"code"`
	} `json:"error"`
}

// APIStatusError reports an OpenAI failure by HTTP status only: the response
// body is never read or included, so no upstream content can travel with it
// (R9). Used by the custom endpoint path and the native Chat path.
type APIStatusError struct {
	StatusCode int
}

// Error returns the sanitized status message shared with the legacy routes.
func (e *APIStatusError) Error() string {
	return fmt.Sprintf("API error (%d)", e.StatusCode)
}

// HTTPStatus implements mediamap.StatusError so RetryEligible classifies it.
func (e *APIStatusError) HTTPStatus() int { return e.StatusCode }

// CreateChatCompletion creates a chat completion
func (c *Client) CreateChatCompletion(ctx context.Context, req *ChatCompletionRequest) (*ChatCompletionResponse, error) {
	// Wait for rate limiter
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	if c.customEndpoint {
		var result ChatCompletionResponse
		if err := c.postCustom(ctx, "/chat/completions", body, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, c.transportError("create request", err)
	}

	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, c.transportError("execute request", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if c.errorBodyReadLimit > 0 {
			// Dedicated gateways keep their bounded, sanitized read
			// (upstreamerr.ReadHTTPError via readResponseBody).
			_, err := c.readResponseBody(resp)
			return nil, err
		}
		// Native path: status only; the body is never read, so a truncated or
		// huge body can neither become a read error nor leak upstream content.
		return nil, &APIStatusError{StatusCode: resp.StatusCode}
	}

	respBody, err := c.readResponseBody(resp)
	if err != nil {
		return nil, err
	}

	var result ChatCompletionResponse
	if err := c.decodeCompletion(respBody, &result); err != nil {
		return nil, c.responseDecodeError(err)
	}

	return &result, nil
}

// ResponsesRequest is the request body of the OpenAI Responses API for a
// custom endpoint.
type ResponsesRequest struct {
	Model           string        `json:"model"`
	Input           []ChatMessage `json:"input"`
	MaxOutputTokens int           `json:"max_output_tokens,omitempty"`
	// Store is always serialized as false: the adapter never reads stored
	// responses, and OpenAI-compatible endpoints default to retaining them.
	Store bool `json:"store"`
}

// Responses API payload types live in custombody so the validation probe and
// the authenticated client share one definition and one validator.
type (
	ResponsesResponse    = custombody.ResponsesResponse
	ResponsesOutputItem  = custombody.ResponsesOutputItem
	ResponsesContentItem = custombody.ResponsesContentItem
	ResponsesUsage       = custombody.ResponsesUsage
)

// CreateResponse calls POST {baseURL}/responses for a custom endpoint. It goes
// through postCustomWithScan (custom egress policy, ScanJSON duplicate-key/
// credential scan even for tokenless Responses and sanitized status errors) and
// then applies the shared Responses body validation (failed/error in HTTP 200,
// missing output text, credential in the final concatenated text).
func (c *Client) CreateResponse(ctx context.Context, req *ResponsesRequest) (*ResponsesResponse, error) {
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	// Never let a custom endpoint retain responses as application state.
	payload := *req
	payload.Store = false
	body, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	var result ResponsesResponse
	if err := c.postCustomWithScan(ctx, "/responses", body, &result, true); err != nil {
		return nil, err
	}
	if err := custombody.ValidateResponses(&result, c.apiKey); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) decodeCompletion(body []byte, result *ChatCompletionResponse) error {
	if !c.decodeChoiceErrors {
		return json.Unmarshal(body, result)
	}
	wire := struct {
		*ChatCompletionResponse
		Choices []struct {
			Choice
			Error *ChoiceError `json:"error"`
		} `json:"choices"`
		Error *ChoiceError `json:"error"`
	}{ChatCompletionResponse: result}
	if err := json.Unmarshal(body, &wire); err != nil {
		return err
	}
	result.Error = wire.Error
	if wire.Choices != nil {
		result.Choices = make([]Choice, len(wire.Choices))
		for i, choice := range wire.Choices {
			result.Choices[i] = choice.Choice
			result.Choices[i].Error = choice.Error
		}
	}
	return nil
}

// CreateEmbedding creates an embedding
func (c *Client) CreateEmbedding(ctx context.Context, req *EmbeddingRequest) (*EmbeddingResponse, error) {
	// Wait for rate limiter
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	if c.customEndpoint {
		var result EmbeddingResponse
		if err := c.postCustom(ctx, "/embeddings", body, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, c.transportError("create request", err)
	}

	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, c.transportError("execute request", err)
	}
	defer resp.Body.Close()

	respBody, err := c.readResponseBody(resp)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr APIError
		if err := json.Unmarshal(respBody, &apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, apiErr.Error.Message)
		}
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(respBody))
	}

	var result EmbeddingResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, c.responseDecodeError(err)
	}

	return &result, nil
}

func (c *Client) readResponseBody(resp *http.Response) ([]byte, error) {
	if resp.StatusCode == http.StatusOK && c.decodeChoiceErrors {
		return upstreamerr.ReadSuccessBody(resp.Body)
	}
	if resp.StatusCode != http.StatusOK && c.errorBodyReadLimit > 0 {
		return nil, upstreamerr.ReadHTTPError(resp, c.errorBodyReadLimit, false)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, c.transportError("read response", err)
	}
	return body, nil
}

func (c *Client) responseDecodeError(cause error) error {
	if c.decodeChoiceErrors {
		return upstreamerr.InvalidResponse(cause)
	}
	return fmt.Errorf("unmarshal response: %w", cause)
}

func (c *Client) transportError(action string, cause error) error {
	if c.restrictRedirects {
		return upstreamerr.Transport(cause)
	}
	return fmt.Errorf("%s: %w", action, cause)
}

// postCustom runs the legacy key-gated scan (Chat Completions/Embeddings keep
// their historical tokenless behavior).
func (c *Client) postCustom(ctx context.Context, path string, body []byte, result any) error {
	return c.postCustomWithScan(ctx, path, body, result, false)
}

func (c *Client) postCustomWithScan(ctx context.Context, path string, body []byte, result any, strictScan bool) error {
	return c.postCustomBounded(ctx, path, body, result, egress.MaxResponseBytes, func(respBody []byte) error {
		switch {
		case strictScan:
			return custombody.ScanJSON(respBody, c.apiKey)
		case c.apiKey != "":
			return custombody.ScanLegacyJSON(respBody, c.apiKey)
		}
		return nil
	})
}

// completionBodyLimit is the custom completion JSON budget per direction (R8):
// 88 MiB, enforced on the request before POST and on the response read.
const completionBodyLimit = 88 << 20

// postCompletion posts one completion to a custom endpoint: the request is
// rejected before it is sent when it exceeds the budget, the response read is
// capped at the same budget and the body is always scanned with the completion
// scanner (strict only for Responses, tokenless included) before decoding.
func (c *Client) postCompletion(ctx context.Context, path string, body []byte, result any, strict bool) error {
	if len(body) > completionBodyLimit {
		return fmt.Errorf("custom OpenAI request exceeds the size limit")
	}
	return c.postCustomBounded(ctx, path, body, result, completionBodyLimit, func(respBody []byte) error {
		return custombody.ScanCompletionJSON(respBody, c.apiKey, strict)
	})
}

// postCustomBounded carries the custom transport shared by the legacy routes
// and completions: endpoint building, headers, request, close and decode are
// identical; only the read budget and the scanner differ, never the path.
func (c *Client) postCustomBounded(ctx context.Context, path string, body []byte, result any, readLimit int64, scan func([]byte) error) error {
	endpoint, err := egress.BuildEndpoint(c.baseURL, path)
	if err != nil {
		return fmt.Errorf("invalid custom OpenAI endpoint")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("could not create custom OpenAI request")
	}
	c.setHeaders(httpReq)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("custom OpenAI request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The body is never read: only the status reaches the caller.
		return &APIStatusError{StatusCode: resp.StatusCode}
	}
	respBody, err := egress.ReadLimited(resp.Body, readLimit)
	if err != nil {
		return fmt.Errorf("could not read custom OpenAI response")
	}
	if err := scan(respBody); err != nil {
		return err
	}
	if err := json.Unmarshal(respBody, result); err != nil {
		return fmt.Errorf("invalid custom OpenAI response")
	}
	return nil
}

// logMessageIDField exposes a message id as a correlation log field only when
// it is already a canonical lowercase UUID; anything else is dropped (R9).
func logMessageIDField(raw string) []zap.Field {
	id, err := uuid.Parse(raw)
	if err != nil || id.String() != raw {
		return nil
	}
	return []zap.Field{zap.String("message_id", raw)}
}

// setHeaders sets the required headers for API requests
func (c *Client) setHeaders(req *http.Request) {
	// Extras go first; the fixed header names stay reserved even when the
	// fixed value itself is omitted (e.g. OpenAI-Organization without OrgID).
	for k, v := range c.extraHeaders {
		switch http.CanonicalHeaderKey(k) {
		case "Content-Type", "Authorization", "Openai-Organization":
			continue
		}
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	if !c.customEndpoint || c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if c.orgID != "" {
		req.Header.Set("OpenAI-Organization", c.orgID)
	}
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
		"gpt-4-turbo-preview",
		"gpt-4-turbo",
		"gpt-4",
		"gpt-4-0125-preview",
		"gpt-4-1106-preview",
		"gpt-3.5-turbo",
		"gpt-3.5-turbo-0125",
		"gpt-3.5-turbo-1106",
	}
}

// EmbeddingModels returns a list of available embedding models
func (c *Client) EmbeddingModels() []string {
	return []string{
		"text-embedding-ada-002",
		"text-embedding-3-small",
		"text-embedding-3-large",
	}
}

// DefaultModel returns the default chat model
func (c *Client) DefaultModel() string {
	return "gpt-4-turbo-preview"
}

// DefaultEmbeddingModel returns the default embedding model
func (c *Client) DefaultEmbeddingModel() string {
	return "text-embedding-ada-002"
}
