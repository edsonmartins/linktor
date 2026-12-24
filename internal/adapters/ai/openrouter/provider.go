// Package openrouter implements the AIProvider interface for the OpenRouter
// gateway, reusing the OpenAI-compatible client with normalized key redaction,
// attribution headers and a dynamic model catalog.
package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/adapters/ai/modelcatalog"
	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	defaultBaseURL       = "https://openrouter.ai/api/v1"
	defaultModelFallback = "openai/gpt-4o-mini"
	defaultTimeout       = 60 * time.Second
)

// Provider implements the AIProvider interface for OpenRouter.
type Provider struct {
	client             *openai.Client
	catalog            *modelcatalog.Catalog
	defaultModel       string
	apiKey             string
	baseURL            string            // effective base URL (test override in tests)
	keyClient          *http.Client      // GET /key credential validation
	attributionHeaders map[string]string // HTTP-Referer/X-Title; nil when unset
	allowLocal         bool              // media download egress policy (default restrictive)
}

// ProviderConfig holds configuration for the OpenRouter provider.
// baseURL is an unexported test override; production uses defaultBaseURL.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string // OPENROUTER_DEFAULT_MODEL; falls back to defaultModelFallback
	SiteURL      string // → HTTP-Referer (OpenRouter attribution ranking header)
	AppTitle     string // → X-Title (OpenRouter attribution ranking header)
	Timeout      time.Duration
	// AllowLocalEndpoints lets media downloads reach loopback/private
	// destinations (deployment opt-in); false keeps the restrictive default.
	AllowLocalEndpoints bool
	baseURL             string // test-only override (in-package)
}

// NewProvider creates a new OpenRouter provider. The API key is normalized once
// (net/http trims trailing spaces/tabs) and the effective value is reused for
// sending and for redaction. The model catalog is refreshed best-effort; a
// failure leaves the provider usable with an empty catalog.
func NewProvider(config *ProviderConfig) *Provider {
	baseURL := config.baseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	apiKey := egress.NormalizeAPIKey(config.APIKey)

	// Attribution headers are added only when set; a nil map keeps requests
	// byte-identical (no-op). Values are copied, never sharing a mutable map.
	var extraHeaders map[string]string
	if config.SiteURL != "" || config.AppTitle != "" {
		extraHeaders = make(map[string]string, 2)
		if config.SiteURL != "" {
			extraHeaders["HTTP-Referer"] = config.SiteURL
		}
		if config.AppTitle != "" {
			extraHeaders["X-Title"] = config.AppTitle
		}
	}

	client := openai.NewClient(&openai.ClientConfig{
		APIKey:             apiKey,
		BaseURL:            baseURL,
		Timeout:            config.Timeout,
		ExtraHeaders:       extraHeaders,
		ErrorBodyReadLimit: upstreamerr.MaxErrorBodyBytes,
		RestrictRedirects:  true,
		DecodeChoiceErrors: true,
	})

	defaultModel := config.DefaultModel
	if defaultModel == "" {
		defaultModel = defaultModelFallback
	}

	catalog := modelcatalog.NewCatalog(baseURL+"/models", "")
	if err := catalog.Refresh(context.Background()); err != nil {
		logger.Warn("openrouter: model catalog refresh failed; starting with an empty catalog: " + err.Error())
	}

	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}

	return &Provider{
		client:             client,
		catalog:            catalog,
		defaultModel:       defaultModel,
		apiKey:             apiKey,
		baseURL:            baseURL,
		keyClient:          &http.Client{Timeout: timeout, CheckRedirect: egress.SameOriginRedirect},
		attributionHeaders: extraHeaders,
		allowLocal:         config.AllowLocalEndpoints,
	}
}

// Name returns the provider name.
func (p *Provider) Name() entity.AIProviderType {
	return entity.AIProviderOpenRouter
}

// Models returns the models exposed by the gateway catalog.
func (p *Provider) Models() []string {
	return p.catalog.ModelsWithoutKey(p.apiKey)
}

// ListModels lists the model ids the credential can access via the OpenRouter
// API (service.ModelLister). The credential is validated first: GET /key with
// Bearer and the configured attribution headers; a non-2xx response rejects the
// token. The public /models catalog is then fetched through a fresh
// modelcatalog; ids echoing the credential (raw, JSON-escaped or URL-encoded)
// and ids longer than entity.MaxBotModelLength are dropped. Failures are
// returned as sanitized errors so the credential never appears in error text
// or logs.
func (p *Provider) ListModels(ctx context.Context) ([]string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/key", nil)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	for name, value := range p.attributionHeaders {
		httpReq.Header.Set(name, value)
	}

	resp, err := p.keyClient.Do(httpReq)
	if err != nil {
		return nil, upstreamerr.Transport(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, upstreamerr.ReadHTTPError(resp, upstreamerr.MaxErrorBodyBytes, false)
	}

	catalog := modelcatalog.NewCatalog(p.baseURL+"/models", "")
	if err := catalog.Refresh(ctx); err != nil {
		return nil, err
	}

	models := catalog.ModelsWithoutKey(p.apiKey)
	kept := make([]string, 0, len(models))
	for _, id := range models {
		if utf8.RuneCountInString(id) <= entity.MaxBotModelLength {
			kept = append(kept, id)
		}
	}
	return kept, nil
}

// DefaultModel returns the default model.
func (p *Provider) DefaultModel() string {
	return p.defaultModel
}

// IsAvailable reports whether the provider is configured with an API key.
func (p *Provider) IsAvailable() bool {
	return p.client.IsConfigured()
}

// Complete generates a completion from messages. The current (last) message
// attachments are sent inline through mediamap; when the message carries
// attachments, admission is acquired before the first GET and held (defer
// release) through the single text-only retry.
func (p *Provider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	startTime := time.Now()

	if len(currentAttachments(req)) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}

	requests, err := p.chatRequests(ctx, req)
	if err != nil {
		return nil, err
	}

	resp, err := p.completeChat(ctx, requests.first)
	if err != nil {
		var statusErr mediamap.StatusError
		if ctx.Err() != nil || requests.retry == nil || !mediamap.RetryEligible(err, requests.sent) || !errors.As(err, &statusErr) {
			return nil, err
		}
		mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), requests.sent)
		resp, err = p.completeChat(ctx, requests.retry)
		if err != nil {
			return nil, err
		}
	}

	choice := resp.Choices[0]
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

// currentAttachments returns the attachments of the current (last) message;
// only that message is mapped (history attachments are out of scope, as in the
// custom path).
func currentAttachments(req *service.CompletionRequest) []service.MediaAttachment {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].Attachments
}

// chatRequestsResult holds the first Chat Completions request and, when at
// least one attachment was actually sent, the text-only retry request and the
// sent attachment count.
type chatRequestsResult struct {
	first *openai.ChatCompletionRequest
	retry *openai.ChatCompletionRequest
	sent  int
}

// chatRequests maps the service request onto the Chat Completions wire. System
// prompt and history keep the original string content byte-identical; only the
// current (last) message maps its attachments through
// mediamap.PrepareChatMessage with the endpoint egress policy (SupportsAll:
// every kind is sent, no unsupported_media). With no attachment actually sent
// the content stays a string (original text plus any degradation notes); with
// sent parts it becomes the []mediamap.ChatPart array (text/notes part first,
// then media in attachment order). When at least one attachment was sent it
// also builds the text-only retry request from the same prepared result (no
// new download): the current message becomes a string with the original text,
// the degradation notes and RetryAttachmentNote per sent attachment.
func (p *Provider) chatRequests(ctx context.Context, req *service.CompletionRequest) (chatRequestsResult, error) {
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

	messages := make([]openai.ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		messages = append(messages, openai.ChatMessage{
			Role:    "system",
			Content: req.SystemPrompt,
		})
	}
	for _, msg := range req.Messages {
		messages = append(messages, openai.ChatMessage{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	var (
		retryMessages []openai.ChatMessage
		sent          int
	)
	if atts := currentAttachments(req); len(atts) > 0 {
		prepared, err := mediamap.PrepareChatMessage(ctx, req, atts, mediamap.NewBudget(),
			egress.Policy{AllowLocal: p.allowLocal}, mediamap.SupportsAll)
		if err != nil {
			return chatRequestsResult{}, err
		}
		sent = len(prepared.Sent)
		idx := len(messages) - 1
		text := req.Messages[len(req.Messages)-1].Content
		if sent == 0 {
			messages[idx].Content = mediamap.CombineTextNotes(text, prepared.Notes)
		} else {
			messages[idx].Content = mediamap.ChatContentParts(text, prepared.Notes, prepared.Parts)
			notes := make([]string, 0, len(prepared.Notes)+sent)
			notes = append(notes, prepared.Notes...)
			for _, att := range prepared.Sent {
				notes = append(notes, mediamap.RetryAttachmentNote(att))
			}
			retryMessages = make([]openai.ChatMessage, len(messages))
			copy(retryMessages, messages)
			retryMessages[idx].Content = mediamap.CombineTextNotes(text, notes)
		}
	}

	first := &openai.ChatCompletionRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}
	if retryMessages == nil {
		return chatRequestsResult{first: first, sent: sent}, nil
	}
	retry := *first
	retry.Messages = retryMessages
	return chatRequestsResult{first: first, retry: &retry, sent: sent}, nil
}

// completeChat performs one POST and validates the response: client errors are
// sanitized through upstreamerr.Wrap (a status inferred from legacy text is
// diagnostic-only and never enables retry), in-band top-level and choice
// errors become typed local diagnostics, empty choices and echoed API keys
// are rejected. The errors keep the historical "OpenRouter completion failed: "
// prefix (except "no choices in OpenRouter response") and expose the structured
// status/code used by the retry policy.
func (p *Provider) completeChat(ctx context.Context, chatReq *openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
	resp, err := p.client.CreateChatCompletion(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(err))
	}
	if inlineErr := p.inlineError(resp); inlineErr != nil {
		return nil, fmt.Errorf("OpenRouter completion failed: %w", inlineErr)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in OpenRouter response")
	}
	for _, choice := range resp.Choices {
		if choiceErr := p.choiceError(choice); choiceErr != nil {
			return nil, fmt.Errorf("OpenRouter completion failed: %w", choiceErr)
		}
	}
	if p.responseEchoesKey(resp.Choices[0].Message.Content, resp.Model, resp.Choices[0].FinishReason) {
		return nil, fmt.Errorf("OpenRouter completion failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}
	return resp, nil
}

// inlineError returns a local diagnostic when a 200 response carries a
// top-level in-band error object; the free-text message is withheld. The
// provider's structured code (resp.Error.Code) is passed unchanged to the
// envelope conversion, which preserves it in UpstreamError.Code (never
// rendered); HTTPStatus classifies only that structured field, so the retry
// tells a recognized 4xx from a 5xx without interpreting any text.
func (p *Provider) inlineError(resp *openai.ChatCompletionResponse) *upstreamerr.UpstreamError {
	if resp.Error == nil {
		return nil
	}
	return upstreamerr.Envelope(http.StatusOK, "", resp.Error.Code)
}

// choiceError returns a local diagnostic when a 200 response carries an
// in-band error inside a choice (OpenRouter reports some failures this way);
// the free-text message is withheld. As in inlineError, the original
// structured code is preserved for retry classification and free text is
// never read.
func (p *Provider) choiceError(choice openai.Choice) *upstreamerr.UpstreamError {
	if choice.FinishReason != "error" && choice.Error == nil {
		return nil
	}
	if choice.Error != nil {
		return upstreamerr.Envelope(0, "", choice.Error.Code)
	}
	return upstreamerr.New(0, "OpenRouter choice reported an error", p.apiKey)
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

// Embed generates embeddings for text. The model is delegated as-is (no default
// substitution) per spec decision 11.
func (p *Provider) Embed(ctx context.Context, req *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	embedReq := &openai.EmbeddingRequest{
		Model: req.Model,
		Input: req.Text,
	}

	resp, err := p.client.CreateEmbedding(ctx, embedReq)
	if err != nil {
		return nil, upstreamerr.Wrap(err)
	}

	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("no embedding data in response")
	}
	if p.responseEchoesKey(resp.Model) {
		return nil, fmt.Errorf("OpenRouter embedding failed: %w",
			upstreamerr.New(0, "response contains the API key", p.apiKey))
	}

	return &service.EmbeddingResponse{
		Embedding:  resp.Data[0].Embedding,
		Model:      resp.Model,
		TokensUsed: resp.Usage.TotalTokens,
	}, nil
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

	chatReq := &openai.ChatCompletionRequest{
		Model: model,
		Messages: []openai.ChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: req.Message},
		},
		MaxTokens:      256,
		Temperature:    0.3,
		ResponseFormat: &openai.ResponseFormat{Type: "json_object"},
	}

	resp, err := p.client.CreateChatCompletion(ctx, chatReq)
	if err != nil {
		return nil, upstreamerr.Wrap(err)
	}
	if inlineErr := p.inlineError(resp); inlineErr != nil {
		return nil, inlineErr
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}
	if choiceErr := p.choiceError(resp.Choices[0]); choiceErr != nil {
		return nil, choiceErr
	}
	if p.responseEchoesKey(resp.Choices[0].Message.Content) {
		return nil, upstreamerr.New(0, "response contains the API key", p.apiKey)
	}

	var result struct {
		Intent     string            `json:"intent"`
		Confidence float64           `json:"confidence"`
		Entities   map[string]string `json:"entities"`
	}

	if err := json.Unmarshal([]byte(resp.Choices[0].Message.Content), &result); err != nil {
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
		return nil, upstreamerr.New(0, "response contains the API key", p.apiKey)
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

	chatReq := &openai.ChatCompletionRequest{
		Model: model,
		Messages: []openai.ChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: req.Message},
		},
		MaxTokens:      128,
		Temperature:    0.3,
		ResponseFormat: &openai.ResponseFormat{Type: "json_object"},
	}

	resp, err := p.client.CreateChatCompletion(ctx, chatReq)
	if err != nil {
		return nil, upstreamerr.Wrap(err)
	}
	if inlineErr := p.inlineError(resp); inlineErr != nil {
		return nil, inlineErr
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}
	if choiceErr := p.choiceError(resp.Choices[0]); choiceErr != nil {
		return nil, choiceErr
	}
	if p.responseEchoesKey(resp.Choices[0].Message.Content) {
		return nil, upstreamerr.New(0, "response contains the API key", p.apiKey)
	}

	var result struct {
		Sentiment  string  `json:"sentiment"`
		Score      float64 `json:"score"`
		Confidence float64 `json:"confidence"`
	}

	if err := json.Unmarshal([]byte(resp.Choices[0].Message.Content), &result); err != nil {
		result.Sentiment = "neutral"
		result.Score = 0
		result.Confidence = 0.5
	}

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
