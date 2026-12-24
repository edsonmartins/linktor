package entity

import (
	"encoding/json"
	"time"
)

// BotType represents the type of bot
type BotType string

const (
	BotTypeAI        BotType = "ai"
	BotTypeRuleBased BotType = "rule_based"
	BotTypeHybrid    BotType = "hybrid"
)

// MaxBotModelLength matches the bots.model column size (VARCHAR(100)).
const MaxBotModelLength = 100

// DefaultMaxOutputTokens is the default output token budget for bots when
// max_tokens is unset (zero). Explicit positive overrides are preserved.
const DefaultMaxOutputTokens = 64000

// AIProviderType represents the AI provider
type AIProviderType string

const (
	AIProviderOpenAI      AIProviderType = "openai"
	AIProviderAnthropic   AIProviderType = "anthropic"
	AIProviderOllama      AIProviderType = "ollama"
	AIProviderCustom      AIProviderType = "custom"       // OpenAI-compatible endpoint configured per bot
	AIProviderOpenRouter  AIProviderType = "openrouter"   // OpenRouter gateway (OpenAI-compatible, global key)
	AIProviderOpenCodeGo  AIProviderType = "opencode-go"  // Opencode Go gateway (x-opencode-session required)
	AIProviderOpenCodeZen AIProviderType = "opencode-zen" // Opencode Zen gateway (session optional)
)

// BotStatus represents the status of a bot
type BotStatus string

const (
	BotStatusActive   BotStatus = "active"
	BotStatusInactive BotStatus = "inactive"
	BotStatusTraining BotStatus = "training"
)

// EscalationCondition represents when to escalate
type EscalationCondition string

const (
	EscalationConditionLowConfidence EscalationCondition = "low_confidence"
	EscalationConditionKeyword       EscalationCondition = "keyword"
	EscalationConditionSentiment     EscalationCondition = "sentiment"
	EscalationConditionIntent        EscalationCondition = "intent"
	EscalationConditionUserRequest   EscalationCondition = "user_request"
)

// EscalationAction represents what to do on escalation
type EscalationAction string

const (
	EscalationActionEscalate EscalationAction = "escalate"
	EscalationActionNotify   EscalationAction = "notify"
	EscalationActionTag      EscalationAction = "tag"
)

// EscalationRule defines when and how to escalate a conversation
type EscalationRule struct {
	Condition EscalationCondition `json:"condition"` // low_confidence, keyword, sentiment, intent
	Value     string              `json:"value"`     // threshold value, keyword, sentiment type
	Action    EscalationAction    `json:"action"`    // escalate, notify, tag
	Priority  string              `json:"priority"`  // high, urgent, normal
}

// WorkingHours defines when the bot should be active
type WorkingHours struct {
	Enabled  bool          `json:"enabled"`
	Timezone string        `json:"timezone"`
	Schedule []DaySchedule `json:"schedule"`
}

// DaySchedule defines working hours for a specific day
type DaySchedule struct {
	Day       int    `json:"day"`        // 0 = Sunday, 6 = Saturday
	StartTime string `json:"start_time"` // "09:00"
	EndTime   string `json:"end_time"`   // "18:00"
}

// BotConfig holds the bot configuration
type BotConfig struct {
	SystemPrompt        string           `json:"system_prompt"`
	Temperature         float64          `json:"temperature"`
	MaxTokens           int              `json:"max_tokens"`
	ConfidenceThreshold float64          `json:"confidence_threshold"` // Min confidence for auto-response
	EscalationRules     []EscalationRule `json:"escalation_rules"`
	KnowledgeBaseID     *string          `json:"knowledge_base_id"`
	WelcomeMessage      *string          `json:"welcome_message"`
	FallbackMessage     string           `json:"fallback_message"`
	WorkingHours        *WorkingHours    `json:"working_hours"`
	ContextWindowSize   int              `json:"context_window_size"` // Number of messages to include
	EnabledIntents      []string         `json:"enabled_intents"`     // Intents the bot can handle
	MaxResponseLength   int              `json:"max_response_length"`
	Tools               []*Tool          `json:"tools,omitempty"`       // Custom tools available to the bot
	EnableVRETools      bool             `json:"enable_vre_tools"`      // Enable built-in VRE visual tools
	ToolChoice          string           `json:"tool_choice,omitempty"` // auto, none, required
	// Custom provider (AIProviderCustom): OpenAI-compatible endpoint configured
	// per bot. CustomAPIKey is encrypted at rest by BotRepository (when an
	// encryptor is configured) and redacted from API responses by Bot.MarshalJSON.
	CustomBaseURL string `json:"custom_base_url,omitempty"`
	CustomAPIKey  string `json:"custom_api_key,omitempty"`
	// CustomAPIStyle selects the custom endpoint API: "chat_completions" or
	// "responses". Empty means the legacy default chat_completions.
	CustomAPIStyle string `json:"custom_api_style,omitempty"`
	// OriginalCustomAPIStyle carries the previously stored custom_api_style
	// into BotRepository.Update so the UPDATE can reject a stale edit
	// atomically (same guard pattern as OriginalCustomBaseURL). The Set flag
	// distinguishes "snapshot supplied, stored style was empty" from "no
	// snapshot". Never serialized.
	OriginalCustomAPIStyle    string `json:"-"`
	OriginalCustomAPIStyleSet bool   `json:"-"`
	// OriginalProvider carries the previously stored provider into
	// BotRepository.Update so the UPDATE can reject a stale edit atomically
	// (e.g. a stale PUT /config restoring the old provider after a concurrent
	// conversion while URL and style stayed dormant). The Set flag
	// distinguishes "snapshot supplied" from "no snapshot". Never serialized.
	OriginalProvider    string `json:"-"`
	OriginalProviderSet bool   `json:"-"`
	// CustomAPIStyleSet marks that an UpdateConfig request carried the
	// custom_api_style key (even with the same stored value or empty), so the
	// custom-only guard can reject explicit presence on non-custom bots.
	// Never serialized.
	CustomAPIStyleSet bool `json:"-"`
	// OriginalCustomAPIKeyRevision carries the previously stored
	// custom_api_key_revision into BotRepository.Update so the UPDATE can
	// reject a save that assumes a credential another session already
	// replaced (the probe tested the old token, never the new one). The Set
	// flag distinguishes "snapshot supplied" from "no snapshot". Never
	// serialized.
	OriginalCustomAPIKeyRevision    int  `json:"-"`
	OriginalCustomAPIKeyRevisionSet bool `json:"-"`
	// CustomAPIKeyRevision is a non-secret counter advanced by the SQL UPDATE
	// whenever the stored custom credential changes. The admin echoes it back
	// on save so a cross-session token replacement cannot ride an old probe
	// success (the backend 409s instead). Never holds key material.
	CustomAPIKeyRevision int `json:"custom_api_key_revision,omitempty"`
	// ClearCustomAPIKey is a write-only instruction for BotRepository.Update:
	// when true the stored custom_api_key is removed instead of preserved.
	// It is never serialized.
	ClearCustomAPIKey bool `json:"-"`
	// CustomAPIKeyUnavailable is a transient marker set when a persisted
	// ciphertext cannot be decrypted. It distinguishes an unavailable stored
	// credential from a deliberately tokenless endpoint so inference and
	// discovery refuse to send unauthenticated requests until the key is
	// replaced. Never serialized.
	CustomAPIKeyUnavailable bool `json:"-"`
	// OriginalCustomBaseURL carries the previously stored custom_base_url into
	// BotRepository.Update so the UPDATE can verify the destination atomically
	// without duplicating NormalizeBaseURL in SQL.
	OriginalCustomBaseURL string `json:"-"`
	// OriginalCustomBaseURLSet tells whether OriginalCustomBaseURL carries a
	// snapshot loaded by the caller. It distinguishes "no snapshot supplied"
	// (false) from "previous custom_base_url was empty" (true, empty value).
	OriginalCustomBaseURLSet bool `json:"-"`
	// ProviderAPIKey is a per-bot credential override for the bot's provider,
	// encrypted at rest by BotRepository (when an encryptor is configured)
	// and redacted from API responses by Bot.MarshalJSON.
	ProviderAPIKey string `json:"provider_api_key,omitempty"`
	// ClearProviderAPIKey is a write-only instruction for BotRepository.Update:
	// when true the stored provider_api_key is removed instead of preserved.
	// It is never serialized.
	ClearProviderAPIKey bool `json:"-"`
	// ProviderAPIKeyUnavailable is a transient marker set when a persisted
	// ciphertext cannot be decrypted. It distinguishes an unavailable stored
	// credential from a deliberately tokenless provider so inference refuses
	// to send unauthenticated requests until the key is replaced. Never
	// serialized.
	ProviderAPIKeyUnavailable bool `json:"-"`
}

// Custom API styles for the custom provider (BotConfig.CustomAPIStyle).
const (
	CustomAPIStyleChatCompletions = "chat_completions"
	CustomAPIStyleResponses       = "responses"
)

// ValidCustomAPIStyle reports whether style is empty (legacy default) or one
// of the supported custom API styles.
func ValidCustomAPIStyle(style string) bool {
	switch style {
	case "", CustomAPIStyleChatCompletions, CustomAPIStyleResponses:
		return true
	}
	return false
}

// EffectiveCustomAPIStyle resolves the custom API style for runtime use:
// "responses" when configured, otherwise the legacy default chat_completions.
func (c BotConfig) EffectiveCustomAPIStyle() string {
	if c.CustomAPIStyle == CustomAPIStyleResponses {
		return CustomAPIStyleResponses
	}
	return CustomAPIStyleChatCompletions
}

// Bot represents an AI chatbot configuration
type Bot struct {
	ID        string         `json:"id"`
	TenantID  string         `json:"tenant_id"`
	Name      string         `json:"name"`
	Type      BotType        `json:"type"`     // ai, rule_based, hybrid
	Provider  AIProviderType `json:"provider"` // openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen
	Model     string         `json:"model"`    // gpt-4, claude-3, llama3
	Config    BotConfig      `json:"config"`
	Status    BotStatus      `json:"status"`   // active, inactive, training
	Channels  []string       `json:"channels"` // channel IDs assigned to this bot
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// MarshalJSON redacts Config.CustomAPIKey and Config.ProviderAPIKey from any
// serialized Bot so the tokens never leak through API responses. It operates
// on a copy: the in-memory struct keeps the real value, so inference
// (AIProviderFactory.GetForBot) and persistence (BotRepository marshals
// Config itself) are unaffected.
func (b Bot) MarshalJSON() ([]byte, error) {
	type botAlias Bot
	if b.Config.CustomAPIKey != "" {
		b.Config.CustomAPIKey = RedactedSecret
	}
	if b.Config.ProviderAPIKey != "" {
		b.Config.ProviderAPIKey = RedactedSecret
	}
	return json.Marshal(botAlias(b))
}

// NewBot creates a new bot with default configuration
func NewBot(tenantID, name string, botType BotType, provider AIProviderType, model string) *Bot {
	now := time.Now()
	return &Bot{
		TenantID: tenantID,
		Name:     name,
		Type:     botType,
		Provider: provider,
		Model:    model,
		Config: BotConfig{
			SystemPrompt:        "You are a helpful customer service assistant.",
			Temperature:         0.7,
			MaxTokens:           DefaultMaxOutputTokens,
			ConfidenceThreshold: 0.7,
			EscalationRules:     []EscalationRule{},
			FallbackMessage:     "I'm sorry, I couldn't understand your request. Let me connect you with a human agent.",
			ContextWindowSize:   10,
			MaxResponseLength:   500,
		},
		Status:    BotStatusInactive,
		Channels:  []string{},
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// IsActive returns true if the bot is active
func (b *Bot) IsActive() bool {
	return b.Status == BotStatusActive
}

// Activate activates the bot
func (b *Bot) Activate() {
	b.Status = BotStatusActive
	b.UpdatedAt = time.Now()
}

// Deactivate deactivates the bot
func (b *Bot) Deactivate() {
	b.Status = BotStatusInactive
	b.UpdatedAt = time.Now()
}

// AssignChannel assigns a channel to the bot
func (b *Bot) AssignChannel(channelID string) {
	// Check if already assigned
	for _, ch := range b.Channels {
		if ch == channelID {
			return
		}
	}
	b.Channels = append(b.Channels, channelID)
	b.UpdatedAt = time.Now()
}

// UnassignChannel removes a channel from the bot
func (b *Bot) UnassignChannel(channelID string) {
	for i, ch := range b.Channels {
		if ch == channelID {
			b.Channels = append(b.Channels[:i], b.Channels[i+1:]...)
			b.UpdatedAt = time.Now()
			return
		}
	}
}

// HasChannel returns true if the bot is assigned to the channel
func (b *Bot) HasChannel(channelID string) bool {
	for _, ch := range b.Channels {
		if ch == channelID {
			return true
		}
	}
	return false
}

// SetSystemPrompt updates the system prompt
func (b *Bot) SetSystemPrompt(prompt string) {
	b.Config.SystemPrompt = prompt
	b.UpdatedAt = time.Now()
}

// AddEscalationRule adds an escalation rule
func (b *Bot) AddEscalationRule(rule EscalationRule) {
	b.Config.EscalationRules = append(b.Config.EscalationRules, rule)
	b.UpdatedAt = time.Now()
}

// GetTools returns all tools available to the bot (custom + VRE if enabled)
func (b *Bot) GetTools() []*Tool {
	var tools []*Tool

	// Add custom tools
	if len(b.Config.Tools) > 0 {
		tools = append(tools, b.Config.Tools...)
	}

	// Add VRE tools if enabled
	if b.Config.EnableVRETools {
		tools = append(tools, BuiltInVRETools()...)
	}

	return tools
}

// GetToolByName returns a tool by name
func (b *Bot) GetToolByName(name string) *Tool {
	for _, tool := range b.GetTools() {
		if tool.Name == name {
			return tool
		}
	}
	return nil
}

// ShouldEscalate checks if a conversation should be escalated based on rules
func (b *Bot) ShouldEscalate(confidence float64, sentiment string, keywords []string) (bool, *EscalationRule) {
	for _, rule := range b.Config.EscalationRules {
		switch rule.Condition {
		case EscalationConditionLowConfidence:
			// Value should be a threshold like "0.5"
			// If confidence is below threshold, escalate
			// This is a simplified check - actual implementation would parse the value
			if confidence < b.Config.ConfidenceThreshold {
				return true, &rule
			}
		case EscalationConditionSentiment:
			if sentiment == rule.Value {
				return true, &rule
			}
		case EscalationConditionKeyword:
			for _, kw := range keywords {
				if kw == rule.Value {
					return true, &rule
				}
			}
		}
	}
	return false, nil
}

// AIResponse represents a response generated by the AI
type AIResponse struct {
	ID         string                 `json:"id"`
	MessageID  string                 `json:"message_id"`
	BotID      string                 `json:"bot_id"`
	Prompt     map[string]interface{} `json:"prompt"`
	Response   string                 `json:"response"`
	Confidence float64                `json:"confidence"`
	TokensUsed int                    `json:"tokens_used"`
	LatencyMs  int                    `json:"latency_ms"`
	Model      string                 `json:"model"`
	CreatedAt  time.Time              `json:"created_at"`
}

// NewAIResponse creates a new AI response record
func NewAIResponse(messageID, botID string, prompt map[string]interface{}, response string, confidence float64, tokensUsed, latencyMs int, model string) *AIResponse {
	return &AIResponse{
		MessageID:  messageID,
		BotID:      botID,
		Prompt:     prompt,
		Response:   response,
		Confidence: confidence,
		TokensUsed: tokensUsed,
		LatencyMs:  latencyMs,
		Model:      model,
		CreatedAt:  time.Now(),
	}
}
