package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/adapters/ai/modelcatalog"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	goBaseURL  = "https://opencode.ai/zen/go/v1"
	zenBaseURL = "https://opencode.ai/zen/v1"

	goDefaultModel  = "deepseek-v4.1-flash"      // overridden by OPENCODE_GO_DEFAULT_MODEL
	zenDefaultModel = "deepseek-v4.1-flash-free" // overridden by OPENCODE_ZEN_DEFAULT_MODEL
)

// ProviderConfig holds configuration for an Opencode provider.
// Timeout is the chat request timeout; 0 uses defaultTimeout (60s).
// baseURL is an unexported test override; production uses the variant constant.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string
	Timeout      time.Duration // chat timeout; 0 → 60s default
	baseURL      string        // test-only override (in-package)
}

// Provider implements the AIProvider interface for the Opencode gateway,
// shared by the Go and Zen variants.
type Provider struct {
	client         *client
	providerType   entity.AIProviderType
	requireSession bool
	defaultModel   string
	catalog        *modelcatalog.Catalog
	apiKey         string // effective key, already normalized with egress.NormalizeAPIKey
}

// NewGoProvider builds the Opencode Go provider. The gateway requires
// x-opencode-session on every chat completion: without a conversation, each
// call is its own session at the gateway (a random UUID per request).
func NewGoProvider(config *ProviderConfig) *Provider {
	return newProvider(config, entity.AIProviderOpenCodeGo, true, goBaseURL, goDefaultModel)
}

// NewZenProvider builds the Opencode Zen provider. The session header is
// optional: sent when a conversation exists (cache affinity), omitted otherwise.
func NewZenProvider(config *ProviderConfig) *Provider {
	return newProvider(config, entity.AIProviderOpenCodeZen, false, zenBaseURL, zenDefaultModel)
}

// newProvider builds a Provider for one gateway variant. The API key is
// normalized once and the effective value is reused for IsAvailable and passed
// to newClient (which normalizes again as defense). The model catalog is
// fetched best-effort: a failure leaves the provider usable with an empty
// catalog.
func newProvider(config *ProviderConfig, providerType entity.AIProviderType, requireSession bool, variantBaseURL, variantDefaultModel string) *Provider {
	baseURL := config.baseURL
	if baseURL == "" {
		baseURL = variantBaseURL
	}

	apiKey := egress.NormalizeAPIKey(config.APIKey)

	defaultModel := config.DefaultModel
	if defaultModel == "" {
		defaultModel = variantDefaultModel
	}

	client := newClient(baseURL, apiKey, config.Timeout)

	catalog := modelcatalog.NewCatalog(baseURL+"/models", userAgent)
	if err := catalog.Refresh(context.Background()); err != nil {
		logger.Warn("opencode: model catalog refresh failed; starting with an empty catalog: " + err.Error())
	}

	return &Provider{
		client:         client,
		providerType:   providerType,
		requireSession: requireSession,
		defaultModel:   defaultModel,
		catalog:        catalog,
		apiKey:         apiKey,
	}
}

// Name returns the provider name.
func (p *Provider) Name() entity.AIProviderType {
	return p.providerType
}

// Models returns the models exposed by the gateway catalog.
func (p *Provider) Models() []string {
	return p.catalog.ModelsWithoutKey(p.apiKey)
}

// ListModels lists the model ids the credential can access via the Opencode
// gateway (service.ModelLister). The gateway requires Authorization on every
// request, so modelcatalog (which never sends credentials) is not reused: the
// catalog is fetched directly with GET {baseURL}/models carrying Bearer and
// User-Agent linktor/1.0. Empty ids, ids longer than entity.MaxBotModelLength
// and ids echoing the credential (raw, JSON-escaped or URL-encoded) are
// dropped; non-200, transport and invalid-JSON failures are returned as
// sanitized upstream errors so the credential never appears in error text or
// logs.
func (p *Provider) ListModels(ctx context.Context) ([]string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.client.baseURL+"/models", nil)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpReq.Header.Set("User-Agent", userAgent)

	resp, err := p.client.httpClient.Do(httpReq)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, upstreamerr.ReadHTTPError(resp, upstreamerr.MaxErrorBodyBytes, true)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, egress.MaxResponseBytes))
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}

	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, upstreamerr.InvalidResponse(err)
	}

	keyForms := upstreamerr.NewKeyForms(p.apiKey)
	models := make([]string, 0, len(payload.Data))
	for _, entry := range payload.Data {
		if entry.ID == "" || utf8.RuneCountInString(entry.ID) > entity.MaxBotModelLength || keyForms.Contains(entry.ID) {
			continue
		}
		models = append(models, entry.ID)
	}
	return models, nil
}

// DefaultModel returns the default model.
func (p *Provider) DefaultModel() string {
	return p.defaultModel
}

// IsAvailable reports whether the provider is configured with an effective API key.
func (p *Provider) IsAvailable() bool {
	return p.apiKey != ""
}

// sessionFor resolves the x-opencode-session value: the conversation id when
// present; for Go, a random UUID per request when there is no conversation
// (each call is its own session at the gateway); for Zen, empty (omit).
func (p *Provider) sessionFor(conversationID string) string {
	if conversationID != "" {
		return conversationID
	}
	if p.requireSession {
		return uuid.NewString()
	}
	return ""
}

// Complete generates a completion from messages.
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	messages := make([]chatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		messages = append(messages, chatMessage{
			Role:    "system",
			Content: req.SystemPrompt,
		})
	}
	for _, msg := range req.Messages {
		messages = append(messages, chatMessage{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	model := req.Model
	if model == "" {
		model = p.defaultModel
	}

	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}

	temperature := req.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	chatReq := &chatRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}

	resp, err := p.client.chat(ctx, chatReq, p.sessionFor(req.ConversationID))
	if err != nil {
		return nil, fmt.Errorf("%s completion failed: %w", p.providerType, err)
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in opencode response")
	}

	choice := resp.Choices[0]
	if p.responseEchoesKey(choice.Message.Content, resp.Model, choice.FinishReason) {
		return nil, fmt.Errorf("%s completion failed: %w", p.providerType,
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}

	return &service.CompletionResponse{
		Content:      choice.Message.Content,
		Model:        resp.Model,
		TokensUsed:   resp.Usage.TotalTokens,
		PromptTokens: resp.Usage.PromptTokens,
		CompTokens:   resp.Usage.CompletionTokens,
		FinishReason: choice.FinishReason,
		LatencyMs:    time.Since(startTime).Milliseconds(),
	}, nil
}

// responseEchoesKey reports whether any caller-visible response value reflects
// the effective API key.
func (p *Provider) responseEchoesKey(values ...string) bool {
	if p.apiKey == "" {
		return false
	}
	keyForms := upstreamerr.NewKeyForms(p.apiKey)
	for _, value := range values {
		if keyForms.Contains(value) {
			return true
		}
	}
	return false
}

// Embed returns an error: the Opencode gateway exposes no embeddings endpoint.
func (p *Provider) Embed(ctx context.Context, req *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	return nil, fmt.Errorf("%s: embeddings are not supported", p.providerType)
}

// ClassifyIntent classifies message intent using the LLM.
func (p *Provider) ClassifyIntent(ctx context.Context, req *service.IntentClassificationRequest) (*entity.IntentResult, error) {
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

	chatReq := &chatRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: req.Message},
		},
		MaxTokens:      256,
		Temperature:    0.3,
		ResponseFormat: &chatResponseFormat{Type: "json_object"},
	}

	resp, err := p.client.chat(ctx, chatReq, p.sessionFor(""))
	if err != nil {
		return nil, fmt.Errorf("intent classification failed: %w", err)
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}
	if p.responseEchoesKey(resp.Choices[0].Message.Content) {
		return nil, fmt.Errorf("intent classification failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}

	var result struct {
		Intent     string            `json:"intent"`
		Confidence float64           `json:"confidence"`
		Entities   map[string]string `json:"entities"`
	}

	if err := json.Unmarshal([]byte(resp.Choices[0].Message.Content), &result); err != nil {
		// Fallback: try to extract intent from text
		content := strings.ToLower(resp.Choices[0].Message.Content)
		for _, intent := range req.Intents {
			if strings.Contains(content, strings.ToLower(intent)) {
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

	if upstreamerr.IntentEchoesKey(result.Intent, result.Entities, p.apiKey) {
		return nil, fmt.Errorf("intent classification failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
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

// AnalyzeSentiment analyzes message sentiment.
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

	chatReq := &chatRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: req.Message},
		},
		MaxTokens:      128,
		Temperature:    0.3,
		ResponseFormat: &chatResponseFormat{Type: "json_object"},
	}

	resp, err := p.client.chat(ctx, chatReq, p.sessionFor(""))
	if err != nil {
		return nil, fmt.Errorf("sentiment analysis failed: %w", err)
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}
	if p.responseEchoesKey(resp.Choices[0].Message.Content) {
		return nil, fmt.Errorf("sentiment analysis failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}

	var result struct {
		Sentiment  string  `json:"sentiment"`
		Score      float64 `json:"score"`
		Confidence float64 `json:"confidence"`
	}

	if err := json.Unmarshal([]byte(resp.Choices[0].Message.Content), &result); err != nil {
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

// Ensure Provider implements the AIProvider interface.
var _ service.AIProvider = (*Provider)(nil)

// Ensure Provider implements service.ModelLister
var _ service.ModelLister = (*Provider)(nil)
