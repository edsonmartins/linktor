package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
)

// maxModelPages caps the /models pagination loop so a server that keeps
// reporting more pages cannot drive an unbounded request loop.
const maxModelPages = 50

// Provider implements the AIProvider interface for Anthropic Claude
type Provider struct {
	client       *Client
	defaultModel string
	allowLocal   bool
}

// ProviderConfig holds configuration for the Anthropic provider
type ProviderConfig struct {
	APIKey       string
	BaseURL      string
	DefaultModel string
	Timeout      time.Duration
	RateLimit    int
	// AllowLocalEndpoints permits loopback/private media fetch destinations;
	// false keeps the restrictive egress default (wired by the builder).
	AllowLocalEndpoints bool
}

// NewProvider creates a new Anthropic provider
func NewProvider(config *ProviderConfig) *Provider {
	clientConfig := &ClientConfig{
		APIKey:    config.APIKey,
		BaseURL:   config.BaseURL,
		Timeout:   config.Timeout,
		RateLimit: config.RateLimit,
	}

	defaultModel := config.DefaultModel
	if defaultModel == "" {
		defaultModel = "claude-3-5-sonnet-20241022"
	}

	return &Provider{
		client:       NewClient(clientConfig),
		defaultModel: defaultModel,
		allowLocal:   config.AllowLocalEndpoints,
	}
}

// Name returns the provider name
func (p *Provider) Name() entity.AIProviderType {
	return entity.AIProviderAnthropic
}

// Models returns available models
func (p *Provider) Models() []string {
	return p.client.Models()
}

// DefaultModel returns the default model
func (p *Provider) DefaultModel() string {
	return p.defaultModel
}

// IsAvailable checks if the provider is properly configured
func (p *Provider) IsAvailable() bool {
	return p.client.IsConfigured()
}

// ListModels lists the model ids the provider credential can access via the
// Anthropic /models endpoint, following has_more/last_id pagination with the
// after cursor up to maxModelPages (service.ModelLister). Empty ids, ids
// longer than entity.MaxBotModelLength and ids echoing the credential in raw,
// JSON-escaped or URL-encoded form are dropped; non-2xx, transport and
// invalid-JSON failures are returned as sanitized upstream errors so the
// credential never appears in error text or logs.
func (p *Provider) ListModels(ctx context.Context) ([]string, error) {
	keyForms := upstreamerr.NewKeyForms(p.client.apiKey)
	var models []string
	after := ""
	for page := 0; page < maxModelPages; page++ {
		modelsURL := p.client.baseURL + "/models"
		if after != "" {
			modelsURL += "?after=" + url.QueryEscape(after)
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
		if err != nil {
			return nil, upstreamerr.Transport(err)
		}
		p.client.setHeaders(httpReq)

		resp, err := p.client.httpClient.Do(httpReq)
		if err != nil {
			return nil, upstreamerr.Transport(err)
		}
		if resp.StatusCode != http.StatusOK {
			httpErr := upstreamerr.ReadHTTPError(resp, upstreamerr.MaxErrorBodyBytes, false)
			resp.Body.Close()
			return nil, httpErr
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, egress.MaxResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, upstreamerr.Transport(readErr)
		}

		var payload struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, upstreamerr.InvalidResponse(err)
		}

		for _, entry := range payload.Data {
			if entry.ID == "" || utf8.RuneCountInString(entry.ID) > entity.MaxBotModelLength || keyForms.Contains(entry.ID) {
				continue
			}
			models = append(models, entry.ID)
		}

		if !payload.HasMore {
			return models, nil
		}
		after = payload.LastID
	}
	return models, nil
}

// Complete generates a completion from messages
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	// Prepare the attachments of the current (last) message: only images
	// jpeg/png/gif/webp and PDF documents have an Anthropic block; any other
	// kind or MIME degrades locally with the provider-unsupported reason and no GET.
	attachments := currentAttachments(req)
	if len(attachments) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
		// Held across the preparation GETs and the whole text-only retry.
		defer release()
	}
	var prepared mediamap.Prepared[ContentBlock]
	if len(attachments) > 0 {
		var err error
		prepared, err = mediamap.Prepare(ctx, req, attachments, mediamap.NewBudget(),
			egress.Policy{AllowLocal: p.allowLocal}, mediamap.SupportsAnthropic, anthropicBlock)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
	}

	messages, systemPrompt := buildMessages(req, prepared, false)
	// Override with explicit system prompt if provided
	if req.SystemPrompt != "" {
		systemPrompt = req.SystemPrompt
	}

	// Determine model to use
	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	// Set defaults
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}

	temperature := req.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	// Build request
	msgReq := &MessageRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
		System:      systemPrompt,
	}

	// Call Anthropic API
	resp, err := p.client.CreateMessage(ctx, msgReq)
	if err != nil {
		// A rejection with attachments sent (4xx) retries exactly once as
		// text-only from the prepared pieces: no new GET and the text gains
		// the withdrawal note of each sent attachment (R5).
		if ctx.Err() != nil || !mediamap.RetryEligible(err, len(prepared.Sent)) {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
		var statusErr mediamap.StatusError
		if errors.As(err, &statusErr) {
			mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), len(prepared.Sent))
		}
		retryMessages, _ := buildMessages(req, prepared, true)
		msgReq.Messages = retryMessages
		resp, err = p.client.CreateMessage(ctx, msgReq)
		if err != nil {
			return nil, fmt.Errorf("Anthropic completion failed: %w", err)
		}
	}

	// Extract text content
	content := GetTextContent(resp)
	if content == "" {
		return nil, fmt.Errorf("no text content in Anthropic response")
	}

	latencyMs := time.Since(startTime).Milliseconds()

	// Map stop reason to finish reason
	finishReason := "stop"
	if resp.StopReason == "max_tokens" {
		finishReason = "length"
	} else if resp.StopReason == "stop_sequence" {
		finishReason = "stop"
	}

	return &service.CompletionResponse{
		Content:      content,
		Model:        resp.Model,
		TokensUsed:   resp.Usage.InputTokens + resp.Usage.OutputTokens,
		PromptTokens: resp.Usage.InputTokens,
		CompTokens:   resp.Usage.OutputTokens,
		FinishReason: finishReason,
		LatencyMs:    latencyMs,
	}, nil
}

// currentAttachments returns the attachments of the current (last) message:
// attachments of history messages are never sent.
func currentAttachments(req *service.CompletionRequest) []service.MediaAttachment {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].Attachments
}

// buildMessages maps the service messages to Anthropic messages: system
// messages fold into the system prompt, roles outside user and assistant
// become user, and only the current (last) message carries the prepared media
// blocks. Every message without attachments keeps the single text block
// representation of NewTextMessage (text-only representation unchanged). On
// the text-only retry the current message becomes the single text block with
// the degradation notes plus the withdrawal note of each sent attachment.
func buildMessages(req *service.CompletionRequest, prepared mediamap.Prepared[ContentBlock], retry bool) ([]Message, string) {
	messages := make([]Message, 0, len(req.Messages))
	var systemPrompt string
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		if msg.Role == "system" {
			systemPrompt = msg.Content
			continue
		}
		// Anthropic only accepts "user" and "assistant" roles
		role := msg.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		content := []ContentBlock{{Type: "text", Text: msg.Content}}
		if i == last && len(msg.Attachments) > 0 {
			content = attachmentContent(msg.Content, prepared, retry)
		}
		messages = append(messages, Message{Role: role, Content: content})
	}
	return messages, systemPrompt
}

// attachmentContent builds the current message content from the prepared
// attachments: the text block carries CombineTextNotes(text, notes) and comes
// first, followed by the media blocks in attachment order. When every
// attachment degraded, or on the text-only retry, the content is the single
// text block.
func attachmentContent(text string, prepared mediamap.Prepared[ContentBlock], retry bool) []ContentBlock {
	notes := prepared.Notes
	if retry {
		notes = make([]string, 0, len(prepared.Notes)+len(prepared.Sent))
		notes = append(notes, prepared.Notes...)
		for _, att := range prepared.Sent {
			notes = append(notes, mediamap.RetryAttachmentNote(att))
		}
	}
	combined := mediamap.CombineTextNotes(text, notes)
	if retry || len(prepared.Parts) == 0 {
		return []ContentBlock{{Type: "text", Text: combined}}
	}
	blocks := make([]ContentBlock, 0, len(prepared.Parts)+1)
	if combined != "" {
		blocks = append(blocks, ContentBlock{Type: "text", Text: combined})
	}
	return append(blocks, prepared.Parts...)
}

// anthropicBlock builds the Anthropic content block of one fetched attachment:
// jpeg/png/gif/webp images become image blocks and PDF documents become
// document blocks, both with an inline base64 source (pure standard base64,
// no data URL prefix). SupportsAnthropic already filtered kind and MIME; the
// image media type is the normalized MIME resolved by mediamap.
func anthropicBlock(att service.MediaAttachment, data []byte, mimeType string) (ContentBlock, int, string) {
	block := ContentBlock{
		Type: "image",
		Source: &ContentSource{
			Type:      "base64",
			MediaType: mimeType,
			Data:      base64.StdEncoding.EncodeToString(data),
		},
	}
	if mediamap.InputKind(att) == "document" {
		block.Type = "document"
		block.Source.MediaType = "application/pdf"
	}
	return block, len(data), ""
}

// Embed generates embeddings for text
// Note: Anthropic doesn't have a native embedding API, so we return an error
func (p *Provider) Embed(ctx context.Context, req *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	return nil, fmt.Errorf("Anthropic does not support embeddings; use OpenAI or another provider for embeddings")
}

// ClassifyIntent classifies message intent using Claude
func (p *Provider) ClassifyIntent(ctx context.Context, req *service.IntentClassificationRequest) (*entity.IntentResult, error) {
	// Build prompt for intent classification
	intentsJSON, _ := json.Marshal(req.Intents)
	systemPrompt := fmt.Sprintf(`You are an intent classifier. Given a user message, classify it into one of these intents: %s

Respond with a JSON object containing:
- "intent": the classified intent name (must be one from the list)
- "confidence": a number between 0 and 1 indicating confidence
- "entities": an object with any extracted entities

If the message doesn't clearly match any intent, use "unknown" as the intent.
Respond ONLY with the JSON object, no other text.`, string(intentsJSON))

	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	msgReq := &MessageRequest{
		Model:       model,
		Messages:    []Message{NewTextMessage("user", req.Message)},
		MaxTokens:   256,
		Temperature: 0.3, // Lower temperature for classification
		System:      systemPrompt,
	}

	resp, err := p.client.CreateMessage(ctx, msgReq)
	if err != nil {
		return nil, fmt.Errorf("intent classification failed: %w", err)
	}

	content := GetTextContent(resp)
	if content == "" {
		return nil, fmt.Errorf("no content in response")
	}

	// Parse the response
	var result struct {
		Intent     string            `json:"intent"`
		Confidence float64           `json:"confidence"`
		Entities   map[string]string `json:"entities"`
	}

	// Try to extract JSON from the response
	jsonContent := extractJSON(content)
	if err := json.Unmarshal([]byte(jsonContent), &result); err != nil {
		// Fallback: try to extract intent from text
		contentLower := strings.ToLower(content)
		for _, intent := range req.Intents {
			if strings.Contains(contentLower, strings.ToLower(intent)) {
				result.Intent = intent
				result.Confidence = 0.6
				break
			}
		}
		if result.Intent == "" {
			result.Intent = "unknown"
			result.Confidence = 0.3
		}
	}

	intent := entity.NewIntent(result.Intent, result.Confidence)
	if result.Entities != nil {
		for k, v := range result.Entities {
			intent.AddEntity(k, v)
		}
	}

	return &entity.IntentResult{
		Intent: intent,
	}, nil
}

// AnalyzeSentiment analyzes message sentiment using Claude
func (p *Provider) AnalyzeSentiment(ctx context.Context, req *service.SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	systemPrompt := `You are a sentiment analyzer. Given a message, analyze its sentiment.

Respond with a JSON object containing:
- "sentiment": one of "positive", "neutral", or "negative"
- "score": a number from -1 (very negative) to 1 (very positive)
- "confidence": a number between 0 and 1 indicating confidence

Respond ONLY with the JSON object, no other text.`

	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	msgReq := &MessageRequest{
		Model:       model,
		Messages:    []Message{NewTextMessage("user", req.Message)},
		MaxTokens:   128,
		Temperature: 0.3,
		System:      systemPrompt,
	}

	resp, err := p.client.CreateMessage(ctx, msgReq)
	if err != nil {
		return nil, fmt.Errorf("sentiment analysis failed: %w", err)
	}

	content := GetTextContent(resp)
	if content == "" {
		return nil, fmt.Errorf("no content in response")
	}

	var result struct {
		Sentiment  string  `json:"sentiment"`
		Score      float64 `json:"score"`
		Confidence float64 `json:"confidence"`
	}

	// Try to extract JSON from the response
	jsonContent := extractJSON(content)
	if err := json.Unmarshal([]byte(jsonContent), &result); err != nil {
		// Default to neutral if parsing fails
		result.Sentiment = "neutral"
		result.Score = 0
		result.Confidence = 0.5
	}

	// Map string sentiment to entity type
	var sentiment entity.Sentiment
	switch strings.ToLower(result.Sentiment) {
	case "positive":
		sentiment = entity.SentimentPositive
	case "negative":
		sentiment = entity.SentimentNegative
	default:
		sentiment = entity.SentimentNeutral
	}

	return &entity.SentimentResult{
		Sentiment:  sentiment,
		Score:      result.Score,
		Confidence: result.Confidence,
	}, nil
}

// extractJSON tries to extract JSON from a string that may contain extra text
func extractJSON(s string) string {
	// Find the first { and last }
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start != -1 && end != -1 && end > start {
		return s[start : end+1]
	}
	return s
}

// Ensure Provider implements AIProvider interface
var _ service.AIProvider = (*Provider)(nil)

// Ensure Provider implements service.ModelLister
var _ service.ModelLister = (*Provider)(nil)
