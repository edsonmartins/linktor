package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
)

// MediaAttachment describes an input or output attachment of AI inference.
// Data is only used on output (inline bytes); input uses URL.
type MediaAttachment struct {
	ID        string `json:"id,omitempty"` // input attachment id (MessageAttachment.ID)
	Type      string `json:"type"`         // image | video | audio | document
	MimeType  string `json:"mime_type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	URL       string `json:"url,omitempty"`
	Data      []byte `json:"-"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// OutputAttachmentIssue reports an output media item discarded by structural
// validation/extraction (index is 1-based in response order).
type OutputAttachmentIssue struct {
	Index  int
	Reason string
}

// Message represents a message in the completion request
type Message struct {
	Role        string            `json:"role"` // system, user, assistant
	Content     string            `json:"content"`
	Attachments []MediaAttachment `json:"attachments,omitempty"`
}

// CompletionRequest represents a request for AI completion
type CompletionRequest struct {
	Messages     []Message      `json:"messages"`
	Model        string         `json:"model"`
	MaxTokens    int            `json:"max_tokens"` // zero = use entity.DefaultMaxOutputTokens
	Temperature  float64        `json:"temperature"`
	SystemPrompt string         `json:"system_prompt,omitempty"`
	Tools        []*entity.Tool `json:"tools,omitempty"`       // Available tools for the AI
	ToolChoice   string         `json:"tool_choice,omitempty"` // auto, none, required, or specific tool name
	// MessageID correlates adapter logs with the triggering message; local only.
	MessageID string `json:"-"`

	// ConversationID is the stable id of the conversation driving this
	// completion (empty for conversation-less calls: bot test, intent/sentiment
	// analysis). Gateways that route by session (Opencode Go) consume it.
	ConversationID string `json:"conversation_id,omitempty"`
}

// CompletionResponse represents a response from AI completion
type CompletionResponse struct {
	Content          string                  `json:"content"`
	Model            string                  `json:"model"`
	TokensUsed       int                     `json:"tokens_used"`
	PromptTokens     int                     `json:"prompt_tokens"`
	CompTokens       int                     `json:"completion_tokens"`
	FinishReason     string                  `json:"finish_reason"` // stop, length, tool_calls, content_filter
	Confidence       float64                 `json:"confidence,omitempty"`
	LatencyMs        int64                   `json:"latency_ms"`
	ToolCalls        []*entity.ToolCall      `json:"tool_calls,omitempty"` // Tool calls made by the AI
	Attachments      []MediaAttachment       `json:"attachments,omitempty"`
	AttachmentIssues []OutputAttachmentIssue `json:"-"`
}

// EmbeddingRequest represents a request for embedding generation
type EmbeddingRequest struct {
	Text  string `json:"text"`
	Model string `json:"model,omitempty"`
}

// EmbeddingResponse represents an embedding response
type EmbeddingResponse struct {
	Embedding  []float64 `json:"embedding"`
	Model      string    `json:"model"`
	TokensUsed int       `json:"tokens_used"`
}

// IntentClassificationRequest represents an intent classification request
type IntentClassificationRequest struct {
	Message string   `json:"message"`
	Intents []string `json:"intents"`
	Model   string   `json:"model,omitempty"`
}

// SentimentAnalysisRequest represents a sentiment analysis request
type SentimentAnalysisRequest struct {
	Message string `json:"message"`
	Model   string `json:"model,omitempty"`
}

// AIProvider defines the interface for AI providers
type AIProvider interface {
	// Name returns the provider name (openai, anthropic, ollama)
	Name() entity.AIProviderType

	// Models returns available models for this provider
	Models() []string

	// DefaultModel returns the default model for this provider
	DefaultModel() string

	// Complete generates a completion from messages
	Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error)

	// Embed generates embeddings for text (for RAG)
	Embed(ctx context.Context, req *EmbeddingRequest) (*EmbeddingResponse, error)

	// ClassifyIntent classifies message intent
	ClassifyIntent(ctx context.Context, req *IntentClassificationRequest) (*entity.IntentResult, error)

	// AnalyzeSentiment analyzes message sentiment
	AnalyzeSentiment(ctx context.Context, req *SentimentAnalysisRequest) (*entity.SentimentResult, error)

	// IsAvailable checks if the provider is properly configured and available
	IsAvailable() bool
}

// AIProviderConfig holds common configuration for AI providers
type AIProviderConfig struct {
	APIKey       string  `json:"api_key"`
	BaseURL      string  `json:"base_url,omitempty"`
	OrgID        string  `json:"org_id,omitempty"`
	DefaultModel string  `json:"default_model,omitempty"`
	MaxRetries   int     `json:"max_retries,omitempty"`
	TimeoutSecs  int     `json:"timeout_secs,omitempty"`
	Temperature  float64 `json:"temperature,omitempty"`
	MaxTokens    int     `json:"max_tokens,omitempty"`
}

// ProviderBuildInput is the input the factory hands to a ProviderBuilder.
type ProviderBuildInput struct {
	Credential string            // effective credential ("" when none)
	Env        ProviderEnvConfig // non-secret env snapshot from boot
}

// ProviderBuilder constructs an AIProvider from the effective credential and
// the boot env snapshot.
type ProviderBuilder func(in ProviderBuildInput) AIProvider

// ModelLister is implemented by adapters that can list their models using the
// credential they were built with (decision 10).
type ModelLister interface {
	ListModels(ctx context.Context) ([]string, error)
}

// cacheKey identifies a built provider instance by provider and the SHA-256
// fingerprint of its effective credential; the credential itself is never
// used as a map key.
type cacheKey struct {
	provider entity.AIProviderType
	fp       string
}

// AIProviderFactory creates AI provider instances
type AIProviderFactory struct {
	mu        sync.RWMutex
	providers map[entity.AIProviderType]AIProvider
	store     GlobalCredentialStore
	envCreds  map[entity.AIProviderType]string
	envConfig ProviderEnvConfig
	builders  map[entity.AIProviderType]ProviderBuilder
	cache     map[cacheKey]AIProvider
}

// NewAIProviderFactory creates a new AI provider factory
func NewAIProviderFactory() *AIProviderFactory {
	return &AIProviderFactory{
		providers: make(map[entity.AIProviderType]AIProvider),
		builders:  make(map[entity.AIProviderType]ProviderBuilder),
		cache:     make(map[cacheKey]AIProvider),
	}
}

// Register registers an AI provider
func (f *AIProviderFactory) Register(provider AIProvider) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.providers[provider.Name()] = provider
}

// SetCredentialStore installs the deployment-level credential store used by
// the on-demand resolution paths.
func (f *AIProviderFactory) SetCredentialStore(store GlobalCredentialStore) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.store = store
}

// SetEnvCredentials stores the boot-time snapshot of per-provider environment
// credentials. Values are normalized on read (egress.NormalizeAPIKey through
// resolveEffectiveCredential).
func (f *AIProviderFactory) SetEnvCredentials(env map[entity.AIProviderType]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.envCreds = maps.Clone(env)
}

// SetProviderEnvConfig stores the non-secret env snapshot handed to every
// builder.
func (f *AIProviderFactory) SetProviderEnvConfig(cfg ProviderEnvConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.envConfig = cfg
}

// RegisterBuilder registers the builder that constructs the provider on
// demand when it is not registered through Register.
func (f *AIProviderFactory) RegisterBuilder(provider entity.AIProviderType, builder ProviderBuilder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.builders[provider] = builder
}

// InvalidateProvider drops every cached instance of the provider, forcing the
// next resolution to rebuild it (e.g. after the global credential changed).
func (f *AIProviderFactory) InvalidateProvider(provider entity.AIProviderType) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key := range f.cache {
		if key.provider == provider {
			delete(f.cache, key)
		}
	}
}

// Get returns an AI provider by type. Resolution order: the instance
// registered through Register; otherwise a builder registered through
// RegisterBuilder resolved with the deployment credential (global store, then
// env), with built instances cached per credential fingerprint.
func (f *AIProviderFactory) Get(providerType entity.AIProviderType) (AIProvider, error) {
	return f.get(context.Background(), providerType, "")
}

// get resolves a provider in the order legacy registration → builder →
// credential, caching built instances by (provider, credential fingerprint).
// The maps are snapshotted under RLock and released before the store query,
// the builder call and the cache write: RWMutex is not reentrant.
func (f *AIProviderFactory) get(ctx context.Context, providerType entity.AIProviderType, botToken string) (AIProvider, error) {
	f.mu.RLock()
	legacy, hasLegacy := f.providers[providerType]
	builder, hasBuilder := f.builders[providerType]
	envConfig := f.envConfig
	f.mu.RUnlock()

	if hasLegacy {
		if !legacy.IsAvailable() {
			return nil, fmt.Errorf("AI provider not available: %s", providerType)
		}
		return legacy, nil
	}
	if !hasBuilder {
		return nil, fmt.Errorf("AI provider not found: %s", providerType)
	}

	token, _, err := f.ResolveCredential(ctx, providerType, botToken)
	if err != nil {
		return nil, err
	}

	key := cacheKey{provider: providerType, fp: credentialFingerprint(token)}
	f.mu.RLock()
	cached, ok := f.cache[key]
	f.mu.RUnlock()
	if ok {
		return cached, nil
	}

	instance := builder(ProviderBuildInput{Credential: token, Env: envConfig})
	f.mu.Lock()
	f.cache[key] = instance
	f.mu.Unlock()
	return instance, nil
}

// credentialFingerprint hashes the effective credential so cache keys never
// hold the secret itself.
func credentialFingerprint(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:])
}

// customProviderBuilder builds the AIProvider for bots with Provider
// "custom". Injected at startup (cmd/server/main.go) because the OpenAI
// adapter imports this package — importing it back would be an import cycle.
var customProviderBuilder func(bot *entity.Bot) AIProvider

// SetCustomProviderBuilder registers the builder used by GetForBot for custom
// bots. Must be called before the first GetForBot on a custom bot.
func SetCustomProviderBuilder(builder func(bot *entity.Bot) AIProvider) {
	customProviderBuilder = builder
}

// GetForBot returns the appropriate AI provider for a bot. Custom bots run on
// their own OpenAI-compatible endpoint (base URL + optional token from the bot
// config); every other provider keeps the type lookup, with an optional
// per-bot credential override (BotConfig.ProviderAPIKey) taking precedence
// over the deployment credential. ctx bounds the credential lookup of native
// providers, so a canceled callback cannot block on the credential store.
func (f *AIProviderFactory) GetForBot(ctx context.Context, bot *entity.Bot) (AIProvider, error) {
	if bot.Provider == entity.AIProviderCustom {
		if bot.Config.CustomAPIKeyUnavailable {
			return nil, fmt.Errorf("custom AI provider credential is unavailable; re-enter the API key")
		}
		if customProviderBuilder == nil {
			return nil, fmt.Errorf("custom AI provider builder not configured")
		}
		if bot.Config.CustomBaseURL == "" {
			return nil, fmt.Errorf("custom AI provider requires a base URL")
		}
		return customProviderBuilder(bot), nil
	}
	if bot.Config.ProviderAPIKeyUnavailable {
		return nil, fmt.Errorf("AI provider %s credential is unavailable; re-enter the API key", bot.Provider)
	}
	return f.get(ctx, bot.Provider, bot.Config.ProviderAPIKey)
}

// credentialState is the raw outcome of loading the stored credential and the
// env snapshot for a provider, before any policy is applied.
type credentialState struct {
	meta        ProviderMeta
	stored      GlobalCredential
	token       string
	source      CredentialSource
	unavailable bool
}

// resolveCredentialState loads the provider metadata, the stored credential
// (when a store is configured) and the env snapshot, then applies the bot >
// UI > env precedence. It errors only for unknown providers or store failures;
// policy blocking is decided by the caller.
func (f *AIProviderFactory) resolveCredentialState(ctx context.Context, provider entity.AIProviderType, botToken string) (credentialState, error) {
	meta, ok := LookupProviderMeta(provider)
	if !ok {
		return credentialState{}, fmt.Errorf("unknown AI provider: %s", provider)
	}

	f.mu.RLock()
	envValue := f.envCreds[provider]
	store := f.store
	f.mu.RUnlock()

	var stored GlobalCredential
	if store != nil {
		var err error
		stored, err = store.GetGlobalCredential(ctx, provider)
		if err != nil {
			return credentialState{}, fmt.Errorf("failed to load credential for AI provider %s: %w", provider, err)
		}
	}

	token, source, unavailable := resolveEffectiveCredential(meta, botToken, stored, envValue)
	return credentialState{meta: meta, stored: stored, token: token, source: source, unavailable: unavailable}, nil
}

// Credential-policy sentinels raised by ResolveCredential. Their messages
// complete the "AI provider %s ..." template, so the wrapped errors render
// the historical messages verbatim. Callers map these sentinels to
// bad-request responses; unknown-provider and credential-store failures are
// deliberately NOT sentinels: they are internal-class errors.
var (
	// ErrProviderCredentialRequired marks a required provider without a credential.
	ErrProviderCredentialRequired = errors.New("requires an API token")
	// ErrProviderCredentialUnavailable marks an undecryptable stored credential blocking a required provider.
	ErrProviderCredentialUnavailable = errors.New("credential is unavailable; replace or remove it")
)

// ResolveCredential returns the effective credential for the provider
// (bot token > global UI credential > env) and its source. A required
// provider without a credential is an error; an undecryptable stored
// credential blocks required providers even when an env credential exists.
// Optional providers never block: they resolve without a token (an
// undecryptable stored credential is logged as a warning).
func (f *AIProviderFactory) ResolveCredential(ctx context.Context, provider entity.AIProviderType, botToken string) (string, CredentialSource, error) {
	state, err := f.resolveCredentialState(ctx, provider, botToken)
	if err != nil {
		return "", CredentialSourceNone, err
	}
	if state.token == "" {
		switch {
		case state.unavailable && state.meta.CredentialPolicy == CredentialPolicyRequired:
			return "", state.source, fmt.Errorf("AI provider %s %w", provider, ErrProviderCredentialUnavailable)
		case state.unavailable:
			logger.Warn(fmt.Sprintf("AI provider %s credential is unavailable; continuing without token", provider))
		case state.meta.CredentialPolicy == CredentialPolicyRequired:
			return "", state.source, fmt.Errorf("AI provider %s %w", provider, ErrProviderCredentialRequired)
		}
	}
	return state.token, state.source, nil
}

// ProviderCredentialStatus resolves ONLY the credential state of a provider
// (store + env, no builder, no instance construction) for the settings
// endpoints (Task 10).
func (f *AIProviderFactory) ProviderCredentialStatus(ctx context.Context, provider entity.AIProviderType) (source CredentialSource, configured bool, hasStoredToken bool, err error) {
	state, err := f.resolveCredentialState(ctx, provider, "")
	if err != nil {
		return CredentialSourceNone, false, false, err
	}
	return state.source, state.token != "", state.stored.HasStored, nil
}

// ListModelsForValidation builds the provider with exactly the given
// credential — outside the cache, since validation must use the credential
// being tested — and lists its models when the instance implements
// ModelLister.
func (f *AIProviderFactory) ListModelsForValidation(ctx context.Context, provider entity.AIProviderType, credential string) ([]string, error) {
	if provider == entity.AIProviderCustom {
		return nil, fmt.Errorf("custom provider uses its own discovery endpoint")
	}

	f.mu.RLock()
	builder, ok := f.builders[provider]
	envConfig := f.envConfig
	f.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("AI provider not found: %s", provider)
	}

	instance := builder(ProviderBuildInput{Credential: credential, Env: envConfig})
	lister, ok := instance.(ModelLister)
	if !ok {
		return nil, fmt.Errorf("AI provider %s does not support model listing", provider)
	}
	return lister.ListModels(ctx)
}

// List returns all registered providers
func (f *AIProviderFactory) List() []entity.AIProviderType {
	f.mu.RLock()
	defer f.mu.RUnlock()

	types := make([]entity.AIProviderType, 0, len(f.providers))
	for t := range f.providers {
		types = append(types, t)
	}
	return types
}

// ListAvailable returns only available providers
func (f *AIProviderFactory) ListAvailable() []entity.AIProviderType {
	f.mu.RLock()
	defer f.mu.RUnlock()

	types := make([]entity.AIProviderType, 0, len(f.providers))
	for t, p := range f.providers {
		if p.IsAvailable() {
			types = append(types, t)
		}
	}
	return types
}

// ProviderInfo contains information about an AI provider
type ProviderInfo struct {
	Name             entity.AIProviderType `json:"name"`
	Available        bool                  `json:"available"`
	DefaultModel     string                `json:"default_model"`
	Models           []string              `json:"models"`
	Label            string                `json:"label"`
	CredentialPolicy CredentialPolicy      `json:"credential_policy"`
	GlobalCredential bool                  `json:"global_credential"`
	Configured       bool                  `json:"configured"`
	Source           CredentialSource      `json:"source"`
	HasStoredToken   bool                  `json:"has_stored_token"`
}

// ListProviders returns information about every provider in the static
// registry, in registry order. Credential metadata comes from the credential
// store and the env snapshot; availability data comes from the instance
// registered through Register when present, otherwise the provider is built
// through its builder (best effort: providers without a builder or with a
// resolution error report Available=false and no models).
func (f *AIProviderFactory) ListProviders() []ProviderInfo {
	registry := AIProviderRegistry()

	f.mu.RLock()
	legacy := make(map[entity.AIProviderType]AIProvider, len(f.providers))
	for name, p := range f.providers {
		legacy[name] = p
	}
	f.mu.RUnlock()

	infos := make([]ProviderInfo, 0, len(registry))
	for _, meta := range registry {
		info := ProviderInfo{
			Name:             meta.Name,
			DefaultModel:     meta.DefaultModel,
			Label:            meta.Label,
			CredentialPolicy: meta.CredentialPolicy,
			GlobalCredential: meta.GlobalCredential,
			Source:           CredentialSourceNone,
		}
		if meta.Name == entity.AIProviderCustom {
			infos = append(infos, info)
			continue
		}

		if source, configured, hasStored, err := f.ProviderCredentialStatus(context.Background(), meta.Name); err == nil {
			info.Source = source
			info.Configured = configured
			info.HasStoredToken = hasStored
		}

		instance, ok := legacy[meta.Name]
		if !ok {
			instance, _ = f.get(context.Background(), meta.Name, "")
		}
		if instance != nil {
			info.Available = instance.IsAvailable()
			info.Models = instance.Models()
			info.DefaultModel = instance.DefaultModel()
		}

		infos = append(infos, info)
	}
	return infos
}

// BotResponse represents a response from the bot
type BotResponse struct {
	Content        string                 `json:"content"`
	Confidence     float64                `json:"confidence"`
	Intent         *entity.Intent         `json:"intent,omitempty"`
	Sentiment      entity.Sentiment       `json:"sentiment,omitempty"`
	Actions        []BotAction            `json:"actions,omitempty"`
	QuickReplies   []entity.QuickReply    `json:"quick_replies,omitempty"` // Interactive buttons
	ShouldEscalate bool                   `json:"should_escalate"`
	EscalateReason string                 `json:"escalate_reason,omitempty"`
	TokensUsed     int                    `json:"tokens_used"`
	LatencyMs      int64                  `json:"latency_ms"`
	Metadata       map[string]interface{} `json:"metadata,omitempty"`
	FlowID         string                 `json:"flow_id,omitempty"`    // Active flow if any
	FlowEnded      bool                   `json:"flow_ended,omitempty"` // True if flow just ended

	// VRE Visual Response fields
	IsVisual     bool   `json:"is_visual,omitempty"`      // True if response is a visual (image)
	ImageBase64  string `json:"image_base64,omitempty"`   // Base64 encoded image
	ImageURL     string `json:"image_url,omitempty"`      // URL to the image (if uploaded)
	Caption      string `json:"caption,omitempty"`        // Caption for the image
	FollowUpText string `json:"follow_up_text,omitempty"` // Text to send after the image
	TemplateID   string `json:"template_id,omitempty"`    // VRE template used
}

// BotAction represents an action the bot wants to perform
type BotAction struct {
	Type       string                 `json:"type"` // send_message, assign_tag, set_field, etc.
	Parameters map[string]interface{} `json:"parameters"`
}

// BotService defines the interface for bot operations
type BotService interface {
	// GetBotForChannel returns the bot assigned to a channel
	GetBotForChannel(ctx context.Context, channelID string) (*entity.Bot, error)

	// ShouldBotHandle determines if bot should handle this message
	ShouldBotHandle(ctx context.Context, conversation *entity.Conversation, bot *entity.Bot) (bool, error)

	// ProcessMessage processes a message through the bot
	ProcessMessage(ctx context.Context, message *entity.Message, conversation *entity.Conversation, bot *entity.Bot) (*BotResponse, error)

	// ShouldEscalate checks if conversation should be escalated
	ShouldEscalate(ctx context.Context, botCtx *entity.ConversationContext, bot *entity.Bot, response *BotResponse) (bool, string, error)

	// GetOrCreateContext gets or creates conversation context
	GetOrCreateContext(ctx context.Context, conversationID string) (*entity.ConversationContext, error)
}

// Global factory instance
var globalAIFactory *AIProviderFactory
var factoryOnce sync.Once

// GetAIProviderFactory returns the global AI provider factory
func GetAIProviderFactory() *AIProviderFactory {
	factoryOnce.Do(func() {
		globalAIFactory = NewAIProviderFactory()
	})
	return globalAIFactory
}

// BuildPromptFromContext builds the messages array from conversation context
func BuildPromptFromContext(systemPrompt string, context *entity.ConversationContext, currentMessage string) []Message {
	messages := make([]Message, 0, len(context.ContextWindow)+2)

	// Add system prompt
	if systemPrompt != "" {
		messages = append(messages, Message{
			Role:    "system",
			Content: systemPrompt,
		})
	}

	// Add context window messages
	for _, msg := range context.ContextWindow {
		messages = append(messages, Message{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	// Add current message
	messages = append(messages, Message{
		Role:    "user",
		Content: currentMessage,
	})

	return messages
}

// CalculateConfidence calculates a confidence score based on various factors
func CalculateConfidence(response *CompletionResponse, intent *entity.Intent) float64 {
	// Base confidence from intent if available
	confidence := 0.7 // default
	if intent != nil {
		confidence = intent.Confidence
	}

	// Adjust based on finish reason
	switch response.FinishReason {
	case "stop":
		// Normal completion, no adjustment
	case "length":
		// Response was cut off, lower confidence
		confidence *= 0.8
	case "content_filter":
		// Content was filtered, lower confidence
		confidence *= 0.5
	}

	return confidence
}
