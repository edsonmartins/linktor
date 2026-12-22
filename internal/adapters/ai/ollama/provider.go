package ollama

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
)

// Provider implements the AIProvider interface for Ollama
type Provider struct {
	client         *Client
	defaultModel   string
	embeddingModel string
	policy         egress.Policy
}

// ProviderConfig holds configuration for the Ollama provider
type ProviderConfig struct {
	APIKey              string
	BaseURL             string
	DefaultModel        string
	EmbeddingModel      string
	Timeout             time.Duration
	RateLimit           int
	AllowLocalEndpoints bool
}

// NewProvider creates a new Ollama provider
func NewProvider(config *ProviderConfig) *Provider {
	clientConfig := &ClientConfig{
		APIKey:    config.APIKey,
		BaseURL:   config.BaseURL,
		Timeout:   config.Timeout,
		RateLimit: config.RateLimit,
	}

	defaultModel := config.DefaultModel
	if defaultModel == "" {
		defaultModel = "llama3.1:8b"
	}

	embeddingModel := config.EmbeddingModel
	if embeddingModel == "" {
		embeddingModel = "nomic-embed-text"
	}

	return &Provider{
		client:         NewClient(clientConfig),
		defaultModel:   defaultModel,
		embeddingModel: embeddingModel,
		policy:         egress.Policy{AllowLocal: config.AllowLocalEndpoints},
	}
}

// Name returns the provider name
func (p *Provider) Name() entity.AIProviderType {
	return entity.AIProviderOllama
}

// Models returns available models
func (p *Provider) Models() []string {
	// Try to get actual models from Ollama
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	models, err := p.client.ListModels(ctx)
	if err != nil {
		// Return default models if we can't reach Ollama
		return p.client.DefaultModels()
	}

	modelNames := make([]string, len(models))
	for i, m := range models {
		modelNames[i] = m.Name
	}
	return modelNames
}

// DefaultModel returns the default model
func (p *Provider) DefaultModel() string {
	return p.defaultModel
}

// IsAvailable checks if the provider is properly configured
func (p *Provider) IsAvailable() bool {
	// Refresh availability
	p.client.RefreshAvailability()
	return p.client.IsConfigured()
}

// ListModels lists the model names the configured credential can access via
// the Ollama /tags endpoint (service.ModelLister). Empty names, names longer
// than entity.MaxBotModelLength and names echoing the credential in raw,
// JSON-escaped or URL-encoded form are dropped; client failures arrive as
// sanitized diagnostics without the credential in their text.
func (p *Provider) ListModels(ctx context.Context) ([]string, error) {
	models, err := p.client.ListModels(ctx)
	if err != nil {
		return nil, err
	}

	keyForms := upstreamerr.NewKeyForms(p.client.apiKey)
	names := make([]string, 0, len(models))
	for _, m := range models {
		if m.Name == "" || utf8.RuneCountInString(m.Name) > entity.MaxBotModelLength || keyForms.Contains(m.Name) {
			continue
		}
		names = append(names, m.Name)
	}
	return names, nil
}

// buildImagePart encodes one fetched image for Ollama's wire: standard base64
// with no data: prefix. The budget debit is the raw byte length.
func buildImagePart(_ service.MediaAttachment, data []byte, _ string) (string, int, string) {
	return base64.StdEncoding.EncodeToString(data), len(data), ""
}

// buildMessages maps req onto Ollama messages: the system prompt comes first,
// history keeps role and content untouched, and only the current (last) message
// carries the images and the combined text + notes. With no images and no notes
// the result is byte-identical to the historical text-only mapping (a nil
// Images slice is omitted by omitempty).
func buildMessages(req *service.CompletionRequest, images, notes []string) []ChatMessage {
	msgs := make([]ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, ChatMessage{Role: "system", Content: req.SystemPrompt})
	}
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		cm := ChatMessage{Role: msg.Role, Content: msg.Content}
		if i == last && (len(images) > 0 || len(notes) > 0) {
			cm.Content = mediamap.CombineTextNotes(msg.Content, notes)
			cm.Images = images
		}
		msgs = append(msgs, cm)
	}
	return msgs
}

// Complete generates a completion from messages
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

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

	// Only the current (last) message maps attachments; history keeps text.
	var atts []service.MediaAttachment
	if n := len(req.Messages); n > 0 {
		atts = req.Messages[n-1].Attachments
	}
	var images, notes, retryNotes []string
	sent := 0
	if len(atts) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, fmt.Errorf("Ollama completion failed: %w", err)
		}
		defer release()

		prepared, err := mediamap.Prepare(ctx, req, atts, mediamap.NewBudget(),
			p.policy, mediamap.SupportsOllama, buildImagePart)
		if err != nil {
			return nil, fmt.Errorf("Ollama completion failed: %w", err)
		}
		images = prepared.Parts
		notes = prepared.Notes
		sent = len(prepared.Sent)
		for _, att := range prepared.Sent {
			retryNotes = append(retryNotes, mediamap.RetryAttachmentNote(att))
		}
	}

	// Build request
	chatReq := &ChatRequest{
		Model:    model,
		Messages: buildMessages(req, images, notes),
		Options: &Options{
			Temperature: temperature,
			NumPredict:  maxTokens,
		},
	}

	// Call Ollama API
	resp, err := p.client.Chat(ctx, chatReq)
	var statusErr mediamap.StatusError
	if err != nil && errors.As(err, &statusErr) && mediamap.RetryEligible(err, sent) && ctx.Err() == nil {
		mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), sent)
		retryNotesAll := append(append([]string{}, notes...), retryNotes...)
		retryReq := &ChatRequest{
			Model:    model,
			Messages: buildMessages(req, nil, retryNotesAll),
			Options: &Options{
				Temperature: temperature,
				NumPredict:  maxTokens,
			},
		}
		resp, err = p.client.Chat(ctx, retryReq)
	}
	if err != nil {
		return nil, fmt.Errorf("Ollama completion failed: %w", err)
	}

	latencyMs := time.Since(startTime).Milliseconds()

	// Determine finish reason
	finishReason := "stop"
	if resp.EvalCount >= maxTokens {
		finishReason = "length"
	}

	return &service.CompletionResponse{
		Content:      resp.Message.Content,
		Model:        resp.Model,
		TokensUsed:   resp.PromptEvalCount + resp.EvalCount,
		PromptTokens: resp.PromptEvalCount,
		CompTokens:   resp.EvalCount,
		FinishReason: finishReason,
		LatencyMs:    latencyMs,
	}, nil
}

// Embed generates embeddings for text
func (p *Provider) Embed(ctx context.Context, req *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	model := req.Model
	if model == "" {
		model = p.embeddingModel
	}

	embedReq := &EmbeddingRequest{
		Model:  model,
		Prompt: req.Text,
	}

	resp, err := p.client.CreateEmbedding(ctx, embedReq)
	if err != nil {
		return nil, fmt.Errorf("Ollama embedding failed: %w", err)
	}

	return &service.EmbeddingResponse{
		Embedding:  resp.Embedding,
		Model:      model,
		TokensUsed: 0, // Ollama doesn't report token usage for embeddings
	}, nil
}

// ClassifyIntent classifies message intent using the LLM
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

	chatReq := &ChatRequest{
		Model: model,
		Messages: []ChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: req.Message},
		},
		Options: &Options{
			Temperature: 0.3, // Lower temperature for classification
			NumPredict:  256,
		},
		Format: "json",
	}

	resp, err := p.client.Chat(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("intent classification failed: %w", err)
	}

	// Parse the response
	var result struct {
		Intent     string            `json:"intent"`
		Confidence float64           `json:"confidence"`
		Entities   map[string]string `json:"entities"`
	}

	content := resp.Message.Content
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

// AnalyzeSentiment analyzes message sentiment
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

	chatReq := &ChatRequest{
		Model: model,
		Messages: []ChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: req.Message},
		},
		Options: &Options{
			Temperature: 0.3,
			NumPredict:  128,
		},
		Format: "json",
	}

	resp, err := p.client.Chat(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("sentiment analysis failed: %w", err)
	}

	var result struct {
		Sentiment  string  `json:"sentiment"`
		Score      float64 `json:"score"`
		Confidence float64 `json:"confidence"`
	}

	content := resp.Message.Content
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
