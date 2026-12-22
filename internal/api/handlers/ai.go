package handlers

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/errors"
)

// maxCompletionTokens caps how many tokens a single /ai/complete call may
// request. The endpoint uses the server's global provider API keys, so an
// unbounded max_tokens is a cost/abuse vector.
const maxCompletionTokens = 4096

// customValidationTimeout bounds the bot lookup, GET /models, and probe
// below the server's 15s WriteTimeout, leaving time to serialize a response.
// Tests override it to exercise the timeout path.
var customValidationTimeout = 12 * time.Second

// validationCtxExpired mirrors validationCtx.Err() at the response gate. The
// wall-clock window between a fully-read valid probe and the post-read checks
// is CPU-only, so a black-box test cannot land the deadline there; tests
// override it (same pattern as customValidationTimeout) to prove that a late
// cancellation after a valid probe still yields a sanitized 502.
var validationCtxExpired = func(ctx context.Context) error { return ctx.Err() }

// allowedProviders is the allowlist of AI providers callable via /ai/complete.
// Anything outside this set is rejected so a caller cannot pivot to an
// unexpected provider using the server's global credentials.
var allowedProviders = map[string]bool{
	string(entity.AIProviderOpenAI):      true,
	string(entity.AIProviderAnthropic):   true,
	string(entity.AIProviderOllama):      true,
	string(entity.AIProviderOpenRouter):  true,
	string(entity.AIProviderOpenCodeGo):  true,
	string(entity.AIProviderOpenCodeZen): true,
}

// AIHandler handles AI-related endpoints
type AIHandler struct {
	aiFactory          *service.AIProviderFactory
	intentService      *service.IntentService
	generateResponseUC *usecase.GenerateAIResponseUseCase
	analyzeMessageUC   *usecase.AnalyzeMessageUseCase
	escalateUC         *usecase.EscalateConversationUseCase
	botService         *service.BotServiceImpl
	egressPolicy       egress.Policy
}

// NewAIHandler creates a new AI handler
func NewAIHandler(
	aiFactory *service.AIProviderFactory,
	intentService *service.IntentService,
	generateResponseUC *usecase.GenerateAIResponseUseCase,
	analyzeMessageUC *usecase.AnalyzeMessageUseCase,
	escalateUC *usecase.EscalateConversationUseCase,
	botService *service.BotServiceImpl,
	egressPolicy egress.Policy,
) *AIHandler {
	return &AIHandler{
		aiFactory:          aiFactory,
		intentService:      intentService,
		generateResponseUC: generateResponseUC,
		analyzeMessageUC:   analyzeMessageUC,
		escalateUC:         escalateUC,
		botService:         botService,
		egressPolicy:       egressPolicy,
	}
}

// CompletionRequest represents a completion request
type CompletionRequest struct {
	Provider    string           `json:"provider" binding:"required"` // openai, anthropic, ollama, openrouter, opencode-go, opencode-zen
	Model       string           `json:"model" binding:"required"`
	Messages    []MessageRequest `json:"messages" binding:"required"`
	MaxTokens   int              `json:"max_tokens"`
	Temperature float64          `json:"temperature"`
}

// MessageRequest represents a message in a completion request
type MessageRequest struct {
	Role    string `json:"role" binding:"required"` // system, user, assistant
	Content string `json:"content" binding:"required"`
}

// IntentClassifyRequest represents an intent classification request
type IntentClassifyRequest struct {
	Provider string   `json:"provider"` // openai, anthropic, ollama
	Message  string   `json:"message" binding:"required"`
	Intents  []string `json:"intents"` // optional list of intents to classify against
}

// SentimentAnalyzeRequest represents a sentiment analysis request
type SentimentAnalyzeRequest struct {
	Provider string `json:"provider"` // openai, anthropic, ollama
	Message  string `json:"message" binding:"required"`
}

// GenerateResponseRequest represents a generate response request
type GenerateResponseRequest struct {
	MessageID      string `json:"message_id" binding:"required"`
	ConversationID string `json:"conversation_id" binding:"required"`
	ChannelID      string `json:"channel_id" binding:"required"`
	Content        string `json:"content" binding:"required"`
	BotID          string `json:"bot_id"` // optional, will find from channel if not provided
}

// EscalateRequest represents an escalation request
type EscalateRequest struct {
	ConversationID string `json:"conversation_id" binding:"required"`
	ChannelID      string `json:"channel_id" binding:"required"`
	ContactID      string `json:"contact_id" binding:"required"`
	BotID          string `json:"bot_id"`
	Reason         string `json:"reason"`
	Priority       string `json:"priority"` // low, normal, high, urgent
}

// modelAllowed reports whether model is one the provider advertises via
// Models(). Dedicated providers (openrouter, opencode-go, opencode-zen) fail
// closed on an empty catalog: the fetch failed, so every model must be
// rejected. Legacy providers (e.g. a locally-managed Ollama with dynamic
// models) keep the escape hatch: an empty static list skips the check.
func modelAllowed(provider service.AIProvider, model string) bool {
	models := provider.Models()
	if len(models) == 0 {
		// Dedicated providers with a dedicated gateway catalog fail closed: an
		// empty catalog means the fetch failed, and every model must be rejected
		// rather than forwarded unvalidated.
		switch provider.Name() {
		case entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
			return false
		}
		return true
	}
	for _, m := range models {
		if m == model {
			return true
		}
	}
	return false
}

// ListProviders returns all available AI providers
func (h *AIHandler) ListProviders(c *gin.Context) {
	providers := h.aiFactory.ListProviders()
	RespondSuccess(c, gin.H{"providers": providers})
}

// Complete generates a completion from an AI provider
func (h *AIHandler) Complete(c *gin.Context) {
	var req CompletionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Validate provider against the allowlist before touching the factory. This
	// endpoint spends the server's global API keys, so callers must not be able
	// to reach an arbitrary/unexpected provider.
	if !allowedProviders[req.Provider] {
		RespondValidationError(c, "Provider not allowed: "+req.Provider, nil)
		return
	}

	// Get provider
	provider, err := h.aiFactory.Get(entity.AIProviderType(req.Provider))
	if err != nil {
		RespondValidationError(c, "Provider not available: "+req.Provider, nil)
		return
	}

	// Validate the requested model against what the provider actually exposes,
	// so an arbitrary model string can't be forwarded upstream.
	if !modelAllowed(provider, req.Model) {
		RespondValidationError(c, "Model not allowed: "+req.Model, nil)
		return
	}

	// TODO: enforce per-tenant rate limiting / quota here (needs tenant context
	// + a shared limiter store) before this endpoint is exposed to untrusted
	// tenants.

	// Convert messages
	messages := make([]service.Message, len(req.Messages))
	for i, m := range req.Messages {
		messages[i] = service.Message{
			Role:    m.Role,
			Content: m.Content,
		}
	}

	// Set defaults and cap max_tokens. An unbounded (or negative) value would let
	// a caller run up arbitrary cost on the server's global API keys.
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1024
	}
	if maxTokens > maxCompletionTokens {
		maxTokens = maxCompletionTokens
	}
	temperature := req.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	// Generate completion
	completionReq := &service.CompletionRequest{
		Messages:    messages,
		Model:       req.Model,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}

	response, err := provider.Complete(c.Request.Context(), completionReq)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, response)
}

// ClassifyIntent classifies the intent of a message
func (h *AIHandler) ClassifyIntent(c *gin.Context) {
	var req IntentClassifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Use default provider if not specified
	providerType := entity.AIProviderType(req.Provider)
	if providerType == "" {
		providerType = entity.AIProviderOpenAI
	}

	// Get available intents (use defaults if none provided)
	intents := req.Intents
	if len(intents) == 0 {
		intents = []string{
			"greeting", "farewell", "question", "complaint",
			"support_request", "sales_inquiry", "feedback",
			"escalation_request", "general",
		}
	}

	result, err := h.intentService.ClassifyIntent(c.Request.Context(), req.Message, providerType, intents)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, result)
}

// AnalyzeSentiment analyzes the sentiment of a message
func (h *AIHandler) AnalyzeSentiment(c *gin.Context) {
	var req SentimentAnalyzeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Use default provider if not specified
	providerType := entity.AIProviderType(req.Provider)
	if providerType == "" {
		providerType = entity.AIProviderOpenAI
	}

	result, err := h.intentService.AnalyzeSentiment(c.Request.Context(), req.Message, providerType)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, result)
}

// GenerateResponse generates an AI response for a message
func (h *AIHandler) GenerateResponse(c *gin.Context) {
	// The production wrapper already carries the deadline set before routing;
	// this cap is the fallback when the handler is mounted without it.
	ctx, cancel := context.WithTimeout(c.Request.Context(), httpGenerateResponseTimeout)
	defer cancel()
	respondTimeout := func() {
		// The expired read deadline can cancel the HTTP/1 connection context.
		if c.Request.ProtoMajor == 1 {
			c.Header("Connection", "close")
		}
		RespondError(c, errors.New(errors.ErrCodeBadGateway, "AI generation timed out or was canceled"))
	}
	// Context deadlines do not interrupt ShouldBindJSON's synchronous body
	// read: arm a cutoff that never extends the server's ReadTimeout (the
	// smaller of the budget and the remaining ReadTimeout prevails).
	if deadline, ok := ctx.Deadline(); ok {
		stopRead := armAIReadCutoff(c.Writer, deadline)
		// Join the timer without clearing a deadline needed during body drain.
		defer stopRead()
	}

	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req GenerateResponseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		if aiHTTPDeadlineExpired(ctx) {
			respondTimeout()
			return
		}
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	if aiHTTPDeadlineExpired(ctx) {
		respondTimeout()
		return
	}

	input := &usecase.GenerateAIResponseInput{
		MessageID:      req.MessageID,
		ConversationID: req.ConversationID,
		TenantID:       tenantID,
		ChannelID:      req.ChannelID,
		Content:        req.Content,
	}

	releasePending, ok := acquireAIGeneratePending()
	if !ok {
		RespondError(c, errors.New(errors.ErrCodeRateLimited, "AI generation is busy"))
		return
	}
	type generated struct {
		output *usecase.GenerateAIResponseOutput
		err    error
	}
	done := make(chan generated, 1)
	go func() {
		var res generated
		completed := false
		defer func() {
			if !completed {
				// Gin recovery cannot catch a panic in this goroutine.
				_ = recover()
				res = generated{err: errors.New(errors.ErrCodeInternal, "An unexpected error occurred")}
			}
			releasePending()
			done <- res
		}()
		res.output, res.err = h.generateResponseUC.Execute(ctx, input)
		completed = true
	}()
	respond := func(res generated) {
		if res.err != nil {
			if stderrors.Is(res.err, context.DeadlineExceeded) || stderrors.Is(res.err, context.Canceled) {
				respondTimeout()
				return
			}
			RespondError(c, res.err)
			return
		}
		RespondSuccess(c, h.generateResponseUC.HTTPOutput(res.output))
	}
	select {
	case res := <-done:
		respond(res)
	case <-ctx.Done():
		// Prefer a completed result; never wait for a dependency that ignores cancellation.
		select {
		case res := <-done:
			respond(res)
		default:
			respondTimeout()
		}
	}
}

// AnalyzeMessage analyzes a message for intent and sentiment
func (h *AIHandler) AnalyzeMessage(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req struct {
		ConversationID string `json:"conversation_id" binding:"required"`
		ChannelID      string `json:"channel_id" binding:"required"`
		Content        string `json:"content" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	input := &usecase.AnalyzeMessageInput{
		ConversationID: req.ConversationID,
		TenantID:       tenantID,
		ChannelID:      req.ChannelID,
		Content:        req.Content,
	}

	result, err := h.analyzeMessageUC.Execute(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, result)
}

// Escalate escalates a conversation to human agents
func (h *AIHandler) Escalate(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req EscalateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Set default reason
	reason := req.Reason
	if reason == "" {
		reason = "Manual escalation requested"
	}

	// Set default priority
	priority := req.Priority
	if priority == "" {
		priority = "normal"
	}

	input := &usecase.EscalateConversationInput{
		ConversationID: req.ConversationID,
		TenantID:       tenantID,
		ChannelID:      req.ChannelID,
		ContactID:      req.ContactID,
		BotID:          req.BotID,
		Reason:         reason,
		Priority:       priority,
		RequestedBy:    "api",
	}

	result, err := h.escalateUC.Execute(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, result)
}

// GetModels returns available models for a provider
func (h *AIHandler) GetModels(c *gin.Context) {
	providerName := c.Param("provider")
	if providerName == "" {
		RespondValidationError(c, "Provider is required", nil)
		return
	}

	provider, err := h.aiFactory.Get(entity.AIProviderType(providerName))
	if err != nil {
		RespondValidationError(c, "Provider not available: "+providerName, nil)
		return
	}

	models := provider.Models()
	RespondSuccess(c, gin.H{
		"provider": providerName,
		"models":   models,
	})
}

// ValidateProviderModelsRequest is the body of POST /ai/providers/:provider/validate.
// Same JSON fields as CustomModelsRequest (decision 9) but base_url is NOT
// required: only custom uses it, and only when there is no stored destination.
type ValidateProviderModelsRequest struct {
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	BotID     string `json:"bot_id"`
	Tokenless bool   `json:"tokenless"`
	// Keep explicit JSON null distinct from an omitted field (nil).
	APIStyle json.RawMessage `json:"api_style,omitempty"`
}

// ValidateProviderModels lists the models a provider exposes with the
// effective credential: typed api_key > the bot's stored override (same
// provider only) > global UI credential > env. The typed key is validated
// like a save but never persisted by this endpoint. The custom branch uses
// resolveCustomValidation: it always loads the authorized bot_id (even with a
// typed api_key or tokenless) for the stored style and empty-list model
// fallback, isolates the credential choice (same-destination token, tokenless,
// bots:read gate for API-key callers), and shares one validation-wide deadline
// across the bot lookup, GET /models, and the API style probe. The deadline is
// below the server WriteTimeout; timeout or cancellation returns 502.
// POST /ai/custom-models keeps resolveCustomDiscoveryWithBot,
// where an explicit api_key wins without loading the bot.
func (h *AIHandler) ValidateProviderModels(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req ValidateProviderModelsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	provider := entity.AIProviderType(c.Param("provider"))
	if _, ok := service.LookupProviderMeta(provider); !ok {
		RespondValidationError(c, "unknown provider: "+string(provider), nil)
		return
	}

	isCustom := provider == entity.AIProviderCustom

	// Decision 9: api_key and tokenless are mutually exclusive; tokenless and
	// base_url only make sense for the custom provider.
	if req.APIKey != "" && req.Tokenless {
		RespondValidationError(c, "api_key and tokenless are mutually exclusive", nil)
		return
	}
	if req.Tokenless && !isCustom {
		RespondValidationError(c, "tokenless is only supported by the custom provider", nil)
		return
	}
	if req.BaseURL != "" && !isCustom {
		RespondValidationError(c, "base_url is only supported by the custom provider", nil)
		return
	}
	if req.APIStyle != nil && !isCustom {
		RespondValidationError(c, "api_style is only supported by the custom provider", nil)
		return
	}
	var requestedStyle string
	if req.APIStyle != nil {
		// JSON null leaves the zero string, which is not a valid style.
		if err := json.Unmarshal(req.APIStyle, &requestedStyle); err != nil ||
			(requestedStyle != entity.CustomAPIStyleChatCompletions && requestedStyle != entity.CustomAPIStyleResponses) {
			RespondValidationError(c, "invalid api_style: must be chat_completions or responses", nil)
			return
		}
	}

	ctx := c.Request.Context()

	if isCustom {
		// Bound the authorized bot lookup, GET /models, and probe together
		// below the server's 15s WriteTimeout so we can still return a 502.
		validationCtx, cancel := context.WithTimeout(ctx, customValidationTimeout)
		defer cancel()
		respondValidationError := func(err error) bool {
			if ctxErr := validationCtxExpired(validationCtx); ctxErr != nil || stderrors.Is(err, context.DeadlineExceeded) || stderrors.Is(err, context.Canceled) {
				err = errors.New(errors.ErrCodeBadGateway, "custom validation timed out or was canceled")
			}
			if err == nil {
				return false
			}
			RespondError(c, err)
			return true
		}
		// resolveCustomValidation enforces the bots:read gate, loads the
		// authorized bot even with an explicit api_key/tokenless (model/style
		// fallback) while keeping the credential choice independent.
		normalizedURL, apiKey, bot, err := resolveCustomValidation(validationCtx, c, h.botService, tenantID, req.BaseURL, req.APIKey, req.BotID, req.Tokenless)
		if respondValidationError(err) {
			return
		}
		apiStyle := entity.CustomAPIStyleChatCompletions
		if req.APIStyle != nil {
			apiStyle = requestedStyle
		} else if bot != nil && bot.Provider == entity.AIProviderCustom {
			apiStyle = bot.Config.EffectiveCustomAPIStyle()
		}
		customModels, err := fetchCustomModels(validationCtx, h.egressPolicy, normalizedURL, apiKey)
		if respondValidationError(err) {
			return
		}
		// Empty model list: probe with the authorized custom bot's saved model
		// when available; without any model to probe the style cannot be
		// validated, so fail with 502 without calling the probe.
		probeModel := ""
		if len(customModels) > 0 {
			probeModel = customModels[0].ID
		} else if bot != nil && bot.Provider == entity.AIProviderCustom && strings.TrimSpace(bot.Model) != "" {
			probeModel = bot.Model
		} else {
			respondValidationError(errors.New(errors.ErrCodeBadGateway, "no model available to validate the custom endpoint"))
			return
		}
		err = probeCustomEndpoint(validationCtx, h.egressPolicy, normalizedURL, apiKey, apiStyle, probeModel)
		if respondValidationError(err) {
			return
		}
		models := make([]string, 0, len(customModels))
		for _, m := range customModels {
			models = append(models, m.ID)
		}
		if respondValidationError(nil) {
			return
		}
		RespondSuccess(c, gin.H{"provider": string(provider), "models": models})
		return
	}

	// An explicitly supplied key must satisfy the same contract as save.
	if req.APIKey != "" {
		if err := service.ValidateProviderAPIKeyInput(req.APIKey); err != nil {
			RespondError(c, err)
			return
		}
	}

	// Using a bot's stored credential requires bot authorization, not only the
	// /ai group's ai:use scope; the same gate applies whenever bot_id is
	// referenced, as in POST /ai/custom-models. Human/JWT callers are not
	// gated by scopes.
	if req.BotID != "" {
		if scopes, isAPIKey := middleware.GrantedScopes(c); isAPIKey && !middleware.HasScope(scopes, middleware.ScopeBotsRead) {
			RespondError(c, errors.New(errors.ErrCodeForbidden, "API key is missing the required scope: "+middleware.ScopeBotsRead))
			return
		}
	}

	// Precedence: typed api_key > the bot's stored override (same provider
	// only) > global UI credential > env.
	botToken := req.APIKey
	if botToken == "" && req.BotID != "" {
		bot, err := h.botService.GetByTenantAndID(ctx, tenantID, req.BotID)
		if err != nil {
			RespondError(c, err)
			return
		}
		if bot.Provider == provider {
			if bot.Config.ProviderAPIKeyUnavailable {
				RespondValidationError(c, "stored provider_api_key is unavailable; provide a new api_key", nil)
				return
			}
			botToken = bot.Config.ProviderAPIKey
		}
	}

	// ResolveCredential enforces the credential policy: a required provider
	// without a credential is a 400 before any upstream call. Only the
	// credential-policy sentinels map to 400; store failures and unknown
	// providers propagate unwrapped (sanitized 500).
	credential, _, err := h.aiFactory.ResolveCredential(ctx, provider, botToken)
	if err != nil {
		if stderrors.Is(err, service.ErrProviderCredentialRequired) || stderrors.Is(err, service.ErrProviderCredentialUnavailable) {
			RespondError(c, errors.New(errors.ErrCodeBadRequest, err.Error()))
			return
		}
		RespondError(c, err)
		return
	}

	models, err := h.aiFactory.ListModelsForValidation(ctx, provider, credential)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"provider": string(provider), "models": models})
}
