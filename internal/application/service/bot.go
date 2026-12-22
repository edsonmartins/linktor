package service

import (
	"context"
	stderrors "errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// CreateBotInput represents input for creating a bot
type CreateBotInput struct {
	TenantID     string
	Name         string
	Type         entity.BotType
	Provider     entity.AIProviderType
	Model        string
	SystemPrompt string
	Temperature  float64
	MaxTokens    int
	// Custom provider (provider "custom")
	CustomBaseURL  string // OpenAI-compatible base URL
	CustomAPIKey   string // optional bearer token
	CustomAPIStyle string // "chat_completions" | "responses"; empty = legacy chat_completions
	// ProviderAPIKey is the optional per-bot credential override for the
	// bot's provider. Not accepted for custom, which authenticates with
	// CustomAPIKey.
	ProviderAPIKey string
}

// UpdateBotInput represents input for updating a bot
type UpdateBotInput struct {
	Name            *string
	Model           *string
	SystemPrompt    *string
	Temperature     *float64
	MaxTokens       *int
	WelcomeMessage  *string
	FallbackMessage *string
	Provider        *entity.AIProviderType
	CustomBaseURL   *string
	CustomAPIStyle  *string
	// OriginalCustomBaseURL/OriginalCustomAPIStyle are the raw stored endpoint
	// settings the caller's probe was bound to; when present, a concurrent
	// change rejects the write with a conflict (omitted: no guard).
	OriginalCustomBaseURL  *string
	OriginalCustomAPIStyle *string
	// CustomAPIKeyRevision echoes the revision of the stored credential
	// loaded with the bot (custom-only, consumed by Task 17 handlers).
	CustomAPIKeyRevision *int
	// CustomAPIKey: empty or entity.RedactedSecret preserves the stored token;
	// any other value replaces it.
	CustomAPIKey *string
	// Tokenless explicitly configures the custom endpoint without a token,
	// removing any stored token. Mutually exclusive with a new CustomAPIKey.
	Tokenless bool
	// ProviderAPIKey: empty or entity.RedactedSecret preserves the stored
	// override; any other value replaces it. Mutually exclusive with
	// ClearProviderAPIKey. Not accepted when the resulting provider is custom.
	ProviderAPIKey *string
	// ClearProviderAPIKey explicitly removes the stored override. A provider
	// switch without a new token clears it implicitly (the override is never
	// inherited across providers).
	ClearProviderAPIKey bool
}

// BotServiceImpl implements BotService interface
type BotServiceImpl struct {
	botRepo        repository.BotRepository
	channelRepo    repository.ChannelRepository
	contextRepo    repository.ConversationContextRepository
	contextService *ConversationContextService
	aiFactory      *AIProviderFactory
	flowEngine     *FlowEngineService
	vreService     *VREService // VRE for visual responses
	mediaSigner    *storage.MediaSigner
	mediaBase      string
}

// NewBotService creates a new bot service
func NewBotService(
	botRepo repository.BotRepository,
	channelRepo repository.ChannelRepository,
	contextRepo repository.ConversationContextRepository,
	contextService *ConversationContextService,
	aiFactory *AIProviderFactory,
	flowEngine *FlowEngineService,
) *BotServiceImpl {
	return &BotServiceImpl{
		botRepo:        botRepo,
		channelRepo:    channelRepo,
		contextRepo:    contextRepo,
		contextService: contextService,
		aiFactory:      aiFactory,
		flowEngine:     flowEngine,
	}
}

// SetVREService sets the VRE service for visual responses
func (s *BotServiceImpl) SetVREService(vreService *VREService) {
	s.vreService = vreService
}

// SetMediaSigner installs the optional media URL signer used for legacy
// processAIMessage input attachments (nil-safe). Must be called before the
// first ProcessMessage on a custom bot.
func (s *BotServiceImpl) SetMediaSigner(signer *storage.MediaSigner, mediaBase string) {
	s.mediaSigner = signer
	s.mediaBase = mediaBase
}

// Create creates a new bot
func (s *BotServiceImpl) Create(ctx context.Context, input *CreateBotInput) (*entity.Bot, error) {
	if err := validateProvider(input.Provider); err != nil {
		return nil, err
	}
	if err := validateModel(input.Model); err != nil {
		return nil, err
	}
	if input.Provider != entity.AIProviderCustom && input.CustomAPIStyle != "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_style is only supported by the custom provider")
	}
	if err := ValidateCustomAPIKeyInput(input.CustomAPIKey); err != nil {
		return nil, err
	}
	// provider_api_key overrides the deployment credential of non-custom
	// providers; custom endpoints authenticate with custom_api_key instead.
	if input.Provider == entity.AIProviderCustom && input.ProviderAPIKey != "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "provider_api_key is not accepted for the custom provider; use custom_api_key")
	}
	if err := ValidateProviderAPIKeyInput(input.ProviderAPIKey); err != nil {
		return nil, err
	}
	if err := s.requireProviderCredential(ctx, input.Provider, input.ProviderAPIKey); err != nil {
		return nil, err
	}
	bot := entity.NewBot(input.TenantID, input.Name, input.Type, input.Provider, input.Model)
	bot.ID = uuid.New().String()

	// Set optional config
	if input.SystemPrompt != "" {
		bot.Config.SystemPrompt = input.SystemPrompt
	}
	if input.Temperature > 0 {
		bot.Config.Temperature = input.Temperature
	}
	if input.MaxTokens > 0 {
		bot.Config.MaxTokens = input.MaxTokens
	}

	// Custom (OpenAI-compatible) provider config
	bot.Config.CustomBaseURL = input.CustomBaseURL
	bot.Config.CustomAPIKey = input.CustomAPIKey
	if input.Provider == entity.AIProviderCustom {
		bot.Config.CustomAPIStyle = input.CustomAPIStyle
	}
	// Start the non-secret credential revision at 1 when a token is stored;
	// the Task 23 SQL UPDATE advances it on later replacements.
	if input.CustomAPIKey != "" {
		bot.Config.CustomAPIKeyRevision = 1
	}
	// Per-bot credential override (encrypted by the repository, redacted by
	// Bot.MarshalJSON).
	bot.Config.ProviderAPIKey = input.ProviderAPIKey

	if err := normalizeCustomConfig(bot, input.CustomBaseURL != ""); err != nil {
		return nil, err
	}
	if err := validateCustomBotConfig(bot); err != nil {
		return nil, err
	}

	if err := s.botRepo.Create(ctx, bot); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to create bot")
	}

	return bot, nil
}

// GetByID gets a bot by ID
func (s *BotServiceImpl) GetByID(ctx context.Context, id string) (*entity.Bot, error) {
	return s.botRepo.FindByID(ctx, id)
}

// List lists bots for a tenant
func (s *BotServiceImpl) List(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.Bot, int64, error) {
	return s.botRepo.FindByTenant(ctx, tenantID, params)
}

// Update updates a bot
func (s *BotServiceImpl) Update(ctx context.Context, id string, input *UpdateBotInput) (*entity.Bot, error) {
	loaded, err := s.botRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// Copy so the repository can atomically preserve the stored token while
	// the previously loaded value stays available for comparison/redaction.
	bot := *loaded
	oldRawURL := bot.Config.CustomBaseURL
	oldToken := bot.Config.CustomAPIKey
	oldStyle := bot.Config.CustomAPIStyle
	oldProvider := loaded.Provider
	oldRevision := bot.Config.CustomAPIKeyRevision
	// Endpoint settings the caller probed must still match the stored row;
	// otherwise a newly typed token would ride unprobed settings. A request
	// without the snapshots keeps the legacy guard-free behavior.
	if input.OriginalCustomBaseURL != nil && *input.OriginalCustomBaseURL != oldRawURL {
		return nil, errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	if input.OriginalCustomAPIStyle != nil && *input.OriginalCustomAPIStyle != oldStyle {
		return nil, errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	// OriginalCustomBaseURL carries the pre-edit URL into the repository so the
	// UPDATE verifies the destination atomically while saving this edit's URL.
	// The flag marks the snapshot as present even when the URL is empty.
	// Style and provider snapshots guard the same way. The revision snapshot is
	// disarmed here and armed only by the echo check below (omission never
	// 409s); the SQL UPDATE recomputes the revision from the current row, so
	// the service never writes an absolute revision.
	bot.Config.OriginalCustomBaseURL = oldRawURL
	bot.Config.OriginalCustomBaseURLSet = true
	bot.Config.OriginalCustomAPIStyle = oldStyle
	bot.Config.OriginalCustomAPIStyleSet = true
	bot.Config.OriginalProvider = string(oldProvider)
	bot.Config.OriginalProviderSet = true
	bot.Config.OriginalCustomAPIKeyRevision = 0
	bot.Config.OriginalCustomAPIKeyRevisionSet = false

	if input.Name != nil {
		bot.Name = *input.Name
	}
	if input.Model != nil {
		bot.Model = *input.Model
	}
	if input.SystemPrompt != nil {
		bot.Config.SystemPrompt = *input.SystemPrompt
	}
	if input.Temperature != nil {
		bot.Config.Temperature = *input.Temperature
	}
	if input.MaxTokens != nil {
		bot.Config.MaxTokens = *input.MaxTokens
	}
	if input.WelcomeMessage != nil {
		bot.Config.WelcomeMessage = input.WelcomeMessage
	}
	if input.FallbackMessage != nil {
		bot.Config.FallbackMessage = *input.FallbackMessage
	}
	if input.Provider != nil {
		if err := validateProvider(*input.Provider); err != nil {
			return nil, err
		}
		bot.Provider = *input.Provider
	}
	if bot.Provider != entity.AIProviderCustom && input.CustomAPIStyle != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_style is only supported by the custom provider")
	}
	if bot.Provider == entity.AIProviderCustom && input.CustomAPIStyle != nil {
		bot.Config.CustomAPIStyle = *input.CustomAPIStyle
	}
	// custom_api_key_revision echoes the loaded credential revision so the
	// service can 409 a save whose probe assumed a credential another session
	// already replaced. Presence is custom-only and only meaningful while
	// preserving the stored credential.
	if bot.Provider != entity.AIProviderCustom && input.CustomAPIKeyRevision != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_key_revision is only supported by the custom provider")
	}
	newStoredKey := input.CustomAPIKey != nil && *input.CustomAPIKey != "" && *input.CustomAPIKey != entity.RedactedSecret
	if input.CustomAPIKeyRevision != nil && (newStoredKey || input.Tokenless) {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_key_revision is only valid when preserving the stored credential")
	}
	// Echo check: a revision the page no longer matches means the credential
	// was replaced since the read; 409 instead of letting a stale probe ride
	// the new one. An explicit revision arms the repository snapshot; omission
	// leaves it unarmed and the SQL UPDATE preserves the current pair.
	if input.CustomAPIKeyRevision != nil {
		if *input.CustomAPIKeyRevision != oldRevision {
			return nil, errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		bot.Config.OriginalCustomAPIKeyRevision = oldRevision
		bot.Config.OriginalCustomAPIKeyRevisionSet = true
	}
	if input.CustomBaseURL != nil {
		bot.Config.CustomBaseURL = *input.CustomBaseURL
	}

	newKey := ""
	if input.CustomAPIKey != nil {
		if err := ValidateCustomAPIKeyInput(*input.CustomAPIKey); err != nil {
			return nil, err
		}
		if *input.CustomAPIKey != "" && *input.CustomAPIKey != entity.RedactedSecret {
			newKey = *input.CustomAPIKey
		}
	}

	// Provider override: validated like the create input. A provider switch
	// never inherits the stored override (decision 5).
	newProviderKey := ""
	if input.ProviderAPIKey != nil {
		if err := ValidateProviderAPIKeyInput(*input.ProviderAPIKey); err != nil {
			return nil, err
		}
		if *input.ProviderAPIKey != "" && *input.ProviderAPIKey != entity.RedactedSecret {
			newProviderKey = *input.ProviderAPIKey
		}
	}
	if input.ClearProviderAPIKey && newProviderKey != "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "provider_api_key and clear_provider_api_key are mutually exclusive")
	}
	if bot.Provider == entity.AIProviderCustom && (newProviderKey != "" || input.ClearProviderAPIKey) {
		return nil, errors.New(errors.ErrCodeBadRequest, "provider_api_key is not accepted for the custom provider; use custom_api_key")
	}
	providerSwitched := input.Provider != nil && *input.Provider != loaded.Provider
	oldProviderKey := loaded.Config.ProviderAPIKey
	applyProviderAPIKey(&bot, oldProviderKey, newProviderKey, input.ClearProviderAPIKey || providerSwitched)

	// Legacy bots may carry an empty model; only a model supplied or changed by
	// the request (including conversion to custom) is validated.
	if input.Model != nil || (bot.Provider == entity.AIProviderCustom && loaded.Provider != entity.AIProviderCustom) {
		if err := validateModel(bot.Model); err != nil {
			return nil, err
		}
	}
	if err := normalizeCustomConfig(&bot, input.CustomBaseURL != nil); err != nil {
		return nil, err
	}
	if err := applyCustomToken(&bot, oldRawURL, oldToken, newKey, input.Tokenless); err != nil {
		return nil, err
	}
	if err := validateCustomBotConfig(&bot); err != nil {
		return nil, err
	}
	// Decision 6: the write is blocked when the resulting provider requires a
	// credential and none is effective. The preserved override counts.
	effectiveKey := bot.Config.ProviderAPIKey
	if effectiveKey == entity.RedactedSecret {
		effectiveKey = oldProviderKey
	}
	if err := s.requireProviderCredential(ctx, bot.Provider, effectiveKey); err != nil {
		return nil, err
	}

	bot.UpdatedAt = time.Now()

	if err := s.botRepo.Update(ctx, &bot); err != nil {
		return nil, err
	}

	return &bot, nil
}

// Delete deletes a bot (tenant-scoped at the repo layer, INV-001)
func (s *BotServiceImpl) Delete(ctx context.Context, id, tenantID string) error {
	return s.botRepo.Delete(ctx, id, tenantID)
}

// Activate activates a bot (tenant-scoped at the repo layer, INV-001)
func (s *BotServiceImpl) Activate(ctx context.Context, id, tenantID string) error {
	return s.botRepo.UpdateStatus(ctx, id, tenantID, entity.BotStatusActive)
}

// Deactivate deactivates a bot (tenant-scoped at the repo layer, INV-001)
func (s *BotServiceImpl) Deactivate(ctx context.Context, id, tenantID string) error {
	return s.botRepo.UpdateStatus(ctx, id, tenantID, entity.BotStatusInactive)
}

// AssignChannel assigns a channel to a bot
func (s *BotServiceImpl) AssignChannel(ctx context.Context, botID, tenantID, channelID string) error {
	// Verify bot exists
	bot, err := s.botRepo.FindByID(ctx, botID)
	if err != nil {
		return err
	}

	// Verify channel exists
	channel, err := s.channelRepo.FindByID(ctx, channelID)
	if err != nil {
		return err
	}

	// Verify same tenant
	if bot.TenantID != channel.TenantID {
		return errors.New(errors.ErrCodeForbidden, "bot and channel must belong to same tenant")
	}

	// Check if channel is already assigned to another bot
	existingBot, err := s.botRepo.FindByChannel(ctx, channelID)
	if err == nil && existingBot != nil && existingBot.ID != botID {
		// Unassign from existing bot first. The existing bot shares the tenant
		// (same channel, and AssignChannel already checked bot/channel tenant).
		if err := s.botRepo.UnassignChannel(ctx, existingBot.ID, existingBot.TenantID, channelID); err != nil {
			return errors.Wrap(err, errors.ErrCodeInternal, "failed to unassign channel from existing bot")
		}
	}

	return s.botRepo.AssignChannel(ctx, botID, tenantID, channelID)
}

// UnassignChannel unassigns a channel from a bot
func (s *BotServiceImpl) UnassignChannel(ctx context.Context, botID, tenantID, channelID string) error {
	return s.botRepo.UnassignChannel(ctx, botID, tenantID, channelID)
}

// GetBotForChannel returns the active bot assigned to a channel
func (s *BotServiceImpl) GetBotForChannel(ctx context.Context, channelID string) (*entity.Bot, error) {
	return s.botRepo.FindByChannel(ctx, channelID)
}

// ShouldBotHandle determines if a bot should handle a conversation
func (s *BotServiceImpl) ShouldBotHandle(ctx context.Context, conversation *entity.Conversation, bot *entity.Bot) (bool, error) {
	// Bot must be active
	if !bot.IsActive() {
		return false, nil
	}

	// Bot must be assigned to the channel
	if !bot.HasChannel(conversation.ChannelID) {
		return false, nil
	}

	// Check if conversation is already assigned to a human
	if conversation.AssignedUserID != nil {
		return false, nil
	}

	// Check working hours if configured
	if bot.Config.WorkingHours != nil && bot.Config.WorkingHours.Enabled {
		if !s.isWithinWorkingHours(bot.Config.WorkingHours) {
			return false, nil
		}
	}

	return true, nil
}

// ProcessMessage processes a message through the bot
func (s *BotServiceImpl) ProcessMessage(ctx context.Context, message *entity.Message, conversation *entity.Conversation, bot *entity.Bot) (*BotResponse, error) {
	// Get conversation context
	convContext, err := s.contextService.GetOrCreate(ctx, conversation.ID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to get conversation context")
	}

	// Check if there's an active flow
	if s.flowEngine != nil && s.flowEngine.HasActiveFlow(convContext) {
		return s.processFlowMessage(ctx, message, conversation, bot, convContext)
	}

	// Check if a flow should be triggered
	if s.flowEngine != nil {
		if flow, triggered := s.flowEngine.CheckTrigger(ctx, conversation.TenantID, message.Content, convContext); triggered {
			return s.startFlow(ctx, flow, message, conversation, bot, convContext)
		}
	}

	// Process with AI
	return s.processAIMessage(ctx, message, conversation, bot, convContext)
}

// processFlowMessage processes a message through an active flow
func (s *BotServiceImpl) processFlowMessage(ctx context.Context, message *entity.Message, conversation *entity.Conversation, bot *entity.Bot, convContext *entity.ConversationContext) (*BotResponse, error) {
	result, err := s.flowEngine.ContinueFlow(ctx, conversation.TenantID, message.Content, convContext)
	if err != nil {
		// Flow error, fall back to AI
		return s.processAIMessage(ctx, message, conversation, bot, convContext)
	}

	// Update context
	if err := s.contextRepo.Update(ctx, convContext); err != nil {
		// Log but don't fail
	}

	// Convert flow result to bot response
	response := &BotResponse{
		Content:      result.Message,
		QuickReplies: result.QuickReplies,
		Confidence:   1.0, // Flows are deterministic
		FlowID:       s.flowEngine.GetActiveFlowID(convContext),
		FlowEnded:    result.FlowEnded,
	}

	// Process flow actions
	if len(result.Actions) > 0 {
		for _, action := range result.Actions {
			switch action.Type {
			case entity.FlowActionEscalate:
				response.ShouldEscalate = true
				if priority, ok := action.Config["priority"].(string); ok {
					response.EscalateReason = "Flow escalation: " + priority
				} else {
					response.EscalateReason = "Flow triggered escalation"
				}
			case entity.FlowActionTag:
				// Add tag action to response
				response.Actions = append(response.Actions, BotAction{
					Type:       "add_tag",
					Parameters: action.Config,
				})
			case entity.FlowActionAssign:
				response.Actions = append(response.Actions, BotAction{
					Type:       "assign",
					Parameters: action.Config,
				})
			}
		}
	}

	return response, nil
}

// startFlow starts a new flow execution
func (s *BotServiceImpl) startFlow(ctx context.Context, flow *entity.Flow, message *entity.Message, conversation *entity.Conversation, bot *entity.Bot, convContext *entity.ConversationContext) (*BotResponse, error) {
	result, err := s.flowEngine.StartFlow(ctx, flow, convContext)
	if err != nil {
		// Flow start error, fall back to AI
		return s.processAIMessage(ctx, message, conversation, bot, convContext)
	}

	// Update context with flow state
	if err := s.contextRepo.Update(ctx, convContext); err != nil {
		// Log but don't fail
	}

	// Convert flow result to bot response
	response := &BotResponse{
		Content:      result.Message,
		QuickReplies: result.QuickReplies,
		Confidence:   1.0,
		FlowID:       flow.ID,
		FlowEnded:    result.FlowEnded,
	}

	return response, nil
}

// processAIMessage processes a message through the AI
func (s *BotServiceImpl) processAIMessage(ctx context.Context, message *entity.Message, conversation *entity.Conversation, bot *entity.Bot, convContext *entity.ConversationContext) (*BotResponse, error) {
	// Get AI provider (custom bots resolve to their own endpoint)
	provider, err := s.aiFactory.GetForBot(ctx, bot)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to get AI provider")
	}

	// Build messages for completion
	messages, err := s.contextService.BuildMessagesForAI(
		ctx,
		conversation.ID,
		bot.Config.SystemPrompt,
		message.Content,
		bot.Config.ContextWindowSize,
	)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to build messages")
	}

	// Get tools for the bot
	tools := bot.GetTools()

	// Map the current message's attachments onto the last user message only
	// for custom bots; unlinked messages and out-of-scope media degrade with
	// a visible note and warning instead of being signed or forwarded.
	requestMessages := append([]Message(nil), messages...)
	if message != nil && len(message.Attachments) > 0 {
		if bot.Provider != entity.AIProviderCustom {
			logger.Warn("ai_attachment_not_forwarded_non_custom",
				zap.String("provider", string(bot.Provider)),
				zap.String("message_id", message.ID),
				zap.String("conversation_id", conversation.ID),
				zap.Int("attachments", len(message.Attachments)))
		} else if len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
			linked := message.ConversationID == conversation.ID
			channelType := ""
			if linked && s.channelRepo != nil {
				if ch, err := s.channelRepo.FindByID(ctx, conversation.ChannelID); err == nil && ch != nil && ch.TenantID == conversation.TenantID {
					channelType = string(ch.Type)
				}
			}
			atts := make([]MediaAttachment, 0, len(message.Attachments))
			for _, att := range message.Attachments {
				if att == nil {
					continue
				}
				if !linked {
					requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: mensagem não vinculada à conversa.]"
					logger.Warn("ai_attachment_degraded",
						zap.String("reason", "message_unlinked"),
						zap.String("message_id", message.ID),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))
					continue
				}
				durable, allowed := media.ScopedInputURL(att.URL, s.mediaBase, conversation.TenantID, channelType, conversation.ChannelID)
				if !allowed {
					requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"
					logger.Warn("ai_attachment_degraded",
						zap.String("reason", "media_out_of_scope"),
						zap.String("message_id", message.ID),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))
					continue
				}
				atts = append(atts, MediaAttachment{
					ID:        att.ID,
					Type:      att.Type,
					MimeType:  att.MimeType,
					Filename:  media.SafeFilename(att.Filename),
					URL:       s.mediaSigner.SignURL(durable),
					SizeBytes: att.SizeBytes,
				})
			}
			requestMessages[len(requestMessages)-1].Attachments = atts
		}
	}

	// Generate completion
	startTime := time.Now()
	completion, err := provider.Complete(ctx, &CompletionRequest{
		Messages:       requestMessages,
		Model:          bot.Model,
		MaxTokens:      bot.Config.MaxTokens,
		Temperature:    bot.Config.Temperature,
		Tools:          tools,
		ToolChoice:     bot.Config.ToolChoice,
		ConversationID: conversation.ID,
		MessageID:      messageID(message),
	})
	if err != nil {
		// Use fallback message
		reason := "AI generation failed"
		if bot.Provider != entity.AIProviderCustom {
			reason += ": " + err.Error()
		}
		return &BotResponse{
			Content:        bot.Config.FallbackMessage,
			Confidence:     0,
			ShouldEscalate: true,
			EscalateReason: reason,
		}, nil
	}

	latencyMs := time.Since(startTime).Milliseconds()

	// Check if AI made tool calls
	if len(completion.ToolCalls) > 0 {
		return s.handleToolCalls(ctx, completion, conversation, bot, convContext, latencyMs)
	}

	// Calculate confidence
	confidence := CalculateConfidence(completion, convContext.Intent)

	// Check escalation rules
	shouldEscalate, rule := bot.ShouldEscalate(confidence, string(convContext.Sentiment), ExtractKeywords(message.Content))

	response := &BotResponse{
		Content:    completion.Content,
		Confidence: confidence,
		TokensUsed: completion.TokensUsed,
		LatencyMs:  latencyMs,
	}

	if convContext.Intent != nil {
		response.Intent = convContext.Intent
	}
	response.Sentiment = convContext.Sentiment

	if shouldEscalate && rule != nil {
		response.ShouldEscalate = true
		response.EscalateReason = formatEscalationReason(rule)
	}

	// Check confidence threshold
	if confidence < bot.Config.ConfidenceThreshold {
		response.ShouldEscalate = true
		if response.EscalateReason == "" {
			response.EscalateReason = "Low confidence response"
		}
	}

	return response, nil
}

// messageID returns the current message id for adapter log correlation.
func messageID(message *entity.Message) string {
	if message == nil {
		return ""
	}
	return message.ID
}

// handleToolCalls processes tool calls from the AI response
func (s *BotServiceImpl) handleToolCalls(ctx context.Context, completion *CompletionResponse, conversation *entity.Conversation, bot *entity.Bot, convContext *entity.ConversationContext, latencyMs int64) (*BotResponse, error) {
	// Process the first tool call (typically there's only one for visual tools)
	toolCall := completion.ToolCalls[0]

	// Find the tool definition
	tool := bot.GetToolByName(toolCall.Name)
	if tool == nil {
		// Tool not found, return text content if available
		return &BotResponse{
			Content:    completion.Content,
			Confidence: 0.5,
			TokensUsed: completion.TokensUsed,
			LatencyMs:  latencyMs,
		}, nil
	}

	// Check if it's a visual (VRE) tool
	if tool.IsVisual() && s.vreService != nil {
		return s.handleVisualToolCall(ctx, toolCall, tool, conversation, bot, completion.TokensUsed, latencyMs)
	}

	// For non-visual tools, return text content
	// Future: implement other tool types (data, text)
	return &BotResponse{
		Content:    completion.Content,
		Confidence: 0.9,
		TokensUsed: completion.TokensUsed,
		LatencyMs:  latencyMs,
	}, nil
}

// handleVisualToolCall processes a visual tool call using VRE
func (s *BotServiceImpl) handleVisualToolCall(ctx context.Context, toolCall *entity.ToolCall, tool *entity.Tool, conversation *entity.Conversation, bot *entity.Bot, tokensUsed int, latencyMs int64) (*BotResponse, error) {
	// Determine channel type from conversation
	channel := entity.VREChannelWhatsApp // default
	if ch, err := s.channelRepo.FindByID(ctx, conversation.ChannelID); err == nil {
		switch ch.Type {
		case entity.ChannelTypeTelegram:
			channel = entity.VREChannelTelegram
		case entity.ChannelTypeWebChat:
			channel = entity.VREChannelWeb
		default:
			channel = entity.VREChannelWhatsApp
		}
	}

	// Build render request
	renderReq := &entity.RenderRequest{
		TenantID:   conversation.TenantID,
		TemplateID: tool.GetLinktorTemplate(),
		Data:       toolCall.Arguments,
		Channel:    channel,
	}

	// Render the template
	renderResp, err := s.vreService.Render(ctx, renderReq)
	if err != nil {
		// Failed to render, return error message
		return &BotResponse{
			Content:        "Desculpe, não consegui gerar a visualização. Por favor, tente novamente.",
			Confidence:     0.5,
			ShouldEscalate: false,
			TokensUsed:     tokensUsed,
			LatencyMs:      latencyMs,
		}, nil
	}

	// Build visual response
	return &BotResponse{
		Content:      "", // No text content for visual responses
		IsVisual:     true,
		ImageBase64:  renderResp.ImageBase64,
		ImageURL:     renderResp.ImageURL,
		Caption:      renderResp.Caption,
		FollowUpText: renderResp.FollowUpText,
		TemplateID:   renderReq.TemplateID,
		Confidence:   1.0, // Visual responses are deterministic
		TokensUsed:   tokensUsed,
		LatencyMs:    latencyMs + int64(renderResp.RenderTime.Milliseconds()),
	}, nil
}

// ShouldEscalate checks if conversation should be escalated based on context
func (s *BotServiceImpl) ShouldEscalate(ctx context.Context, botCtx *entity.ConversationContext, bot *entity.Bot, response *BotResponse) (bool, string, error) {
	// Already marked for escalation
	if response != nil && response.ShouldEscalate {
		return true, response.EscalateReason, nil
	}

	// Check sentiment-based escalation
	if botCtx.Sentiment == entity.SentimentNegative {
		for _, rule := range bot.Config.EscalationRules {
			if rule.Condition == entity.EscalationConditionSentiment && rule.Value == "negative" {
				return true, "Negative sentiment detected", nil
			}
		}
	}

	// Check confidence
	if response != nil && response.Confidence < bot.Config.ConfidenceThreshold {
		return true, "Low confidence response", nil
	}

	return false, "", nil
}

// GetOrCreateContext gets or creates conversation context
func (s *BotServiceImpl) GetOrCreateContext(ctx context.Context, conversationID string) (*entity.ConversationContext, error) {
	return s.contextService.GetOrCreate(ctx, conversationID)
}

// AddEscalationRule adds an escalation rule to a bot
func (s *BotServiceImpl) AddEscalationRule(ctx context.Context, botID string, rule entity.EscalationRule) error {
	bot, err := s.botRepo.FindByID(ctx, botID)
	if err != nil {
		return err
	}

	updated := *bot
	updated.Config.CustomAPIKey = ""
	updated.Config.OriginalCustomBaseURL = bot.Config.CustomBaseURL
	updated.Config.OriginalCustomBaseURLSet = true
	updated.Config.OriginalCustomAPIStyle = bot.Config.CustomAPIStyle
	updated.Config.OriginalCustomAPIStyleSet = true
	updated.Config.OriginalProvider = string(bot.Provider)
	updated.Config.OriginalProviderSet = true
	updated.Config.OriginalCustomAPIKeyRevision = 0
	updated.Config.OriginalCustomAPIKeyRevisionSet = false
	updated.AddEscalationRule(rule)
	return s.botRepo.Update(ctx, &updated)
}

// UpdateConfig updates bot configuration. model, when non-nil, replaces the
// bot's model. The incoming config must not carry the stored token on a blank
// edit: empty/redacted keeps the stored value atomically in the repository. An
// OriginalCustomBaseURL snapshot (flagged by OriginalCustomBaseURLSet, even when
// the URL is empty) must match the stored destination or the update is rejected
// with a conflict.
func (s *BotServiceImpl) UpdateConfig(ctx context.Context, botID string, config entity.BotConfig, model *string) error {
	loaded, err := s.botRepo.FindByID(ctx, botID)
	if err != nil {
		return err
	}
	bot := *loaded
	oldRawURL := bot.Config.CustomBaseURL
	oldToken := bot.Config.CustomAPIKey
	oldStyle := bot.Config.CustomAPIStyle

	// The caller hands the URL it loaded in OriginalCustomBaseURL, flagged by
	// OriginalCustomBaseURLSet (a snapshot, not the incoming CustomBaseURL,
	// which may be blank). When the snapshot differs from the freshly loaded
	// destination the edit is stale: reject before writing, with the same
	// conflict semantics as the repository's atomic guard.
	if config.OriginalCustomBaseURLSet && config.OriginalCustomBaseURL != oldRawURL {
		return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	// Handler-forwarded style and provider snapshots are stale reads too; they
	// must win over any content validation against the freshly loaded bot (a
	// concurrent conversion would otherwise surface as 400 instead of 409).
	if config.OriginalCustomAPIStyleSet && config.OriginalCustomAPIStyle != oldStyle {
		return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	if config.OriginalProviderSet && config.OriginalProvider != string(loaded.Provider) {
		return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}

	if err := ValidateCustomAPIKeyInput(config.CustomAPIKey); err != nil {
		return err
	}
	newKey := ""
	if config.CustomAPIKey != "" && config.CustomAPIKey != entity.RedactedSecret {
		newKey = config.CustomAPIKey
	}
	tokenless := config.ClearCustomAPIKey
	config.ClearCustomAPIKey = false
	// Provider override: same rules as Update; the config never changes the
	// provider, so no switch-clear applies here.
	if err := ValidateProviderAPIKeyInput(config.ProviderAPIKey); err != nil {
		return err
	}
	newProviderKey := ""
	if config.ProviderAPIKey != "" && config.ProviderAPIKey != entity.RedactedSecret {
		newProviderKey = config.ProviderAPIKey
	}
	if config.ClearProviderAPIKey && newProviderKey != "" {
		return errors.New(errors.ErrCodeBadRequest, "provider_api_key and clear_provider_api_key are mutually exclusive")
	}
	if bot.Provider == entity.AIProviderCustom && (newProviderKey != "" || config.ClearProviderAPIKey) {
		return errors.New(errors.ErrCodeBadRequest, "provider_api_key is not accepted for the custom provider; use custom_api_key")
	}
	// custom_api_style is custom-provider-only: an explicit presence on a
	// non-custom bot is rejected; omission keeps the dormant stored style.
	if loaded.Provider != entity.AIProviderCustom && config.CustomAPIStyleSet {
		return errors.New(errors.ErrCodeBadRequest, "custom_api_style is only supported by the custom provider")
	}
	config.CustomAPIStyleSet = false
	clearProviderKey := config.ClearProviderAPIKey
	config.ClearProviderAPIKey = false
	oldProviderKey := loaded.Config.ProviderAPIKey
	// The URL counts as changed in this edit only when the incoming config
	// carries a different value than the stored one.
	urlChanged := config.CustomBaseURL != bot.Config.CustomBaseURL

	bot.Config = config
	applyProviderAPIKey(&bot, oldProviderKey, newProviderKey, clearProviderKey)
	// A legacy bot may carry an empty model; validate only an explicit change.
	if model != nil {
		bot.Model = *model
		if err := validateModel(bot.Model); err != nil {
			return err
		}
	}
	// bot.Config = config above replaced the transient field; carry the pre-edit
	// URL so the repository verifies the destination atomically, even when empty.
	bot.Config.OriginalCustomBaseURL = oldRawURL
	bot.Config.OriginalCustomBaseURLSet = true
	// Style and provider snapshots guard the same way, always from the freshly
	// loaded values. The revision snapshot stays disarmed on this path (no
	// echo) and the SQL UPDATE recomputes the revision from the current row.
	bot.Config.OriginalCustomAPIStyle = oldStyle
	bot.Config.OriginalCustomAPIStyleSet = true
	bot.Config.OriginalProvider = string(loaded.Provider)
	bot.Config.OriginalProviderSet = true
	bot.Config.OriginalCustomAPIKeyRevision = 0
	bot.Config.OriginalCustomAPIKeyRevisionSet = false
	if err := normalizeCustomConfig(&bot, urlChanged); err != nil {
		return err
	}
	if err := applyCustomToken(&bot, oldRawURL, oldToken, newKey, tokenless); err != nil {
		return err
	}
	if err := validateCustomBotConfig(&bot); err != nil {
		return err
	}
	// Decision 6: same policy check as Update — the preserved override counts
	// as an effective credential.
	effectiveKey := bot.Config.ProviderAPIKey
	if effectiveKey == entity.RedactedSecret {
		effectiveKey = oldProviderKey
	}
	if err := s.requireProviderCredential(ctx, bot.Provider, effectiveKey); err != nil {
		return err
	}
	bot.UpdatedAt = time.Now()
	return s.botRepo.Update(ctx, &bot)
}

// TestBot tests a bot with a message
func (s *BotServiceImpl) TestBot(ctx context.Context, botID, message string) (*BotResponse, error) {
	bot, err := s.botRepo.FindByID(ctx, botID)
	if err != nil {
		return nil, err
	}

	// Decision 6: a required provider without an effective credential is
	// blocked with 400 before the provider is called.
	if err := s.requireProviderCredential(ctx, bot.Provider, bot.Config.ProviderAPIKey); err != nil {
		return nil, err
	}

	// Get AI provider (custom bots resolve to their own endpoint)
	provider, err := s.aiFactory.GetForBot(ctx, bot)
	if err != nil {
		// Dedicated providers surface the clear GetForBot cause (spec §1);
		// legacy providers keep the historical public message.
		errMessage := "failed to get AI provider"
		switch bot.Provider {
		case entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
			errMessage += ": " + err.Error()
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, errMessage)
	}

	// Build simple message array
	messages := []Message{
		{Role: "system", Content: bot.Config.SystemPrompt},
		{Role: "user", Content: message},
	}

	// Generate completion
	startTime := time.Now()
	completion, err := provider.Complete(ctx, &CompletionRequest{
		Messages:    messages,
		Model:       bot.Model,
		MaxTokens:   bot.Config.MaxTokens,
		Temperature: bot.Config.Temperature,
	})
	if err != nil {
		// Dedicated providers (openrouter, opencode-go, opencode-zen) expose a
		// sanitized upstream diagnostic (credential redacted, truncated); generic
		// provider errors keep the generic message so internals stay hidden.
		var upstream interface{ SanitizedUpstreamDiagnostic() string }
		if stderrors.As(err, &upstream) {
			diagnostic := upstream.SanitizedUpstreamDiagnostic()
			logger.Error("AI provider request failed",
				zap.String("bot_id", bot.ID), zap.String("diagnostic", diagnostic))
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed: "+diagnostic)
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed")
	}

	latencyMs := time.Since(startTime).Milliseconds()

	return &BotResponse{
		Content:    completion.Content,
		Confidence: 0.8,
		TokensUsed: completion.TokensUsed,
		LatencyMs:  latencyMs,
	}, nil
}

// ============================================================================
// Tenant-scoped wrappers (IDOR protection)
//
// Each wrapper loads the bot, verifies it belongs to the caller's tenant, and
// returns a not-found error on mismatch to avoid leaking another tenant's data.
// ============================================================================

// GetByTenantAndID returns a bot only if it belongs to the tenant.
func (s *BotServiceImpl) GetByTenantAndID(ctx context.Context, tenantID, id string) (*entity.Bot, error) {
	bot, err := s.botRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if bot.TenantID != tenantID {
		return nil, errors.New(errors.ErrCodeNotFound, "bot not found")
	}
	return bot, nil
}

// UpdateForTenant updates a bot only if it belongs to the tenant.
func (s *BotServiceImpl) UpdateForTenant(ctx context.Context, tenantID, id string, input *UpdateBotInput) (*entity.Bot, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return s.Update(ctx, id, input)
}

// DeleteForTenant deletes a bot only if it belongs to the tenant.
func (s *BotServiceImpl) DeleteForTenant(ctx context.Context, tenantID, id string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return err
	}
	return s.Delete(ctx, id, tenantID)
}

// ActivateForTenant activates a bot only if it belongs to the tenant.
func (s *BotServiceImpl) ActivateForTenant(ctx context.Context, tenantID, id string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return err
	}
	return s.Activate(ctx, id, tenantID)
}

// DeactivateForTenant deactivates a bot only if it belongs to the tenant.
func (s *BotServiceImpl) DeactivateForTenant(ctx context.Context, tenantID, id string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return err
	}
	return s.Deactivate(ctx, id, tenantID)
}

// AssignChannelForTenant assigns a channel to a bot only if the bot belongs to
// the tenant. Channel-tenant validation is handled by AssignChannel itself.
func (s *BotServiceImpl) AssignChannelForTenant(ctx context.Context, tenantID, botID, channelID string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return err
	}
	return s.AssignChannel(ctx, botID, tenantID, channelID)
}

// UnassignChannelForTenant unassigns a channel from a bot only if the bot
// belongs to the tenant.
func (s *BotServiceImpl) UnassignChannelForTenant(ctx context.Context, tenantID, botID, channelID string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return err
	}
	return s.UnassignChannel(ctx, botID, tenantID, channelID)
}

// UpdateConfigForTenant updates a bot's config only if it belongs to the tenant.
func (s *BotServiceImpl) UpdateConfigForTenant(ctx context.Context, tenantID, botID string, config entity.BotConfig, model *string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return err
	}
	return s.UpdateConfig(ctx, botID, config, model)
}

// AddEscalationRuleForTenant adds an escalation rule only if the bot belongs to
// the tenant.
func (s *BotServiceImpl) AddEscalationRuleForTenant(ctx context.Context, tenantID, botID string, rule entity.EscalationRule) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return err
	}
	return s.AddEscalationRule(ctx, botID, rule)
}

// TestBotForTenant tests a bot only if it belongs to the tenant.
func (s *BotServiceImpl) TestBotForTenant(ctx context.Context, tenantID, botID, message string) (*BotResponse, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return nil, err
	}
	return s.TestBot(ctx, botID, message)
}

// Helper methods

func (s *BotServiceImpl) isWithinWorkingHours(wh *entity.WorkingHours) bool {
	if wh == nil || !wh.Enabled {
		return true
	}

	// Get current time in configured timezone
	loc, err := time.LoadLocation(wh.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now().In(loc)
	weekday := int(now.Weekday())
	currentTime := now.Format("15:04")

	// Find schedule for today
	for _, schedule := range wh.Schedule {
		if schedule.Day == weekday {
			if currentTime >= schedule.StartTime && currentTime <= schedule.EndTime {
				return true
			}
		}
	}

	return false
}

func formatEscalationReason(rule *entity.EscalationRule) string {
	switch rule.Condition {
	case entity.EscalationConditionLowConfidence:
		return "Low confidence in AI response"
	case entity.EscalationConditionSentiment:
		return "Negative sentiment detected"
	case entity.EscalationConditionKeyword:
		return "Escalation keyword detected: " + rule.Value
	case entity.EscalationConditionIntent:
		return "Escalation intent detected: " + rule.Value
	case entity.EscalationConditionUserRequest:
		return "User requested human assistance"
	default:
		return "Escalation rule triggered"
	}
}

// Note: ExtractKeywords is defined in intent.go

// minCustomAPIKeyLength is the shortest accepted custom API token. The
// reflection filter (openai checkCustomResponse, handler fetchCustomModels)
// rejects responses containing the token as a substring, so a short common
// token causes false positives that silently break discovery and inference.
const minCustomAPIKeyLength = 8

// ValidateCustomAPIKeyInput rejects a non-empty key that egress.NormalizeAPIKey
// turns into an empty credential (only spaces/tabs) and any key shorter than
// minCustomAPIKeyLength. An empty credential would count as a new key while the
// request carries no Authorization header. Discovery validates explicitly
// supplied keys with the same rule; stored legacy tokens are not revalidated.
func ValidateCustomAPIKeyInput(raw string) error {
	if raw == "" {
		return nil
	}
	normalized := egress.NormalizeAPIKey(raw)
	if normalized == "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_api_key must not be blank")
	}
	if len(normalized) < minCustomAPIKeyLength {
		return errors.New(errors.ErrCodeBadRequest, "custom_api_key must be at least 8 characters")
	}
	return nil
}

// ValidateProviderAPIKeyInput is the per-bot override mirror of
// ValidateCustomAPIKeyInput: a non-empty key that egress.NormalizeAPIKey
// turns into an empty credential is rejected, as is any key shorter than
// minCustomAPIKeyLength. An empty value means "no override" and is accepted.
func ValidateProviderAPIKeyInput(raw string) error {
	if raw == "" {
		return nil
	}
	normalized := egress.NormalizeAPIKey(raw)
	if normalized == "" {
		return errors.New(errors.ErrCodeBadRequest, "provider_api_key must not be blank")
	}
	if len(normalized) < minCustomAPIKeyLength {
		return errors.New(errors.ErrCodeBadRequest, "provider_api_key must be at least 8 characters")
	}
	return nil
}

// requireProviderCredential enforces the provider's credential policy before
// a write or a bot test: required providers block (400) without an effective
// credential — the candidate override, a stored global credential or the env
// snapshot; optional providers (ollama, custom) never block. Only the
// credential-policy sentinels map to 400; credential-store failures and
// unknown providers propagate unwrapped (internal class).
func (s *BotServiceImpl) requireProviderCredential(ctx context.Context, provider entity.AIProviderType, botToken string) error {
	meta, ok := LookupProviderMeta(provider)
	if !ok || meta.CredentialPolicy != CredentialPolicyRequired {
		return nil
	}
	if _, _, err := s.aiFactory.ResolveCredential(ctx, provider, botToken); err != nil {
		if stderrors.Is(err, ErrProviderCredentialRequired) || stderrors.Is(err, ErrProviderCredentialUnavailable) {
			return errors.New(errors.ErrCodeBadRequest, err.Error())
		}
		return err
	}
	return nil
}

func normalizedBaseURLOrEmpty(raw string) string {
	normalized, err := egress.NormalizeBaseURL(raw)
	if err != nil {
		return ""
	}
	return normalized
}

// normalizeCustomConfig validates and canonicalizes the custom base URL when it
// must be canonical: for the custom provider, or when this edit changes the
// value. Untouched values on non-custom bots are kept as-is so a legacy invalid
// config never blocks unrelated edits; applyCustomToken still decides
// destination changes on the normalized form.
func normalizeCustomConfig(bot *entity.Bot, urlChanged bool) error {
	if bot.Config.CustomBaseURL == "" || (bot.Provider != entity.AIProviderCustom && !urlChanged) {
		return nil
	}
	normalized, err := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid custom_base_url: "+err.Error())
	}
	bot.Config.CustomBaseURL = normalized
	return nil
}

// applyCustomToken enforces the token/destination binding. A changed endpoint
// cannot reuse a stored credential: the caller must provide a new key or
// explicitly configure a tokenless endpoint. Blank/redacted edits on the same
// destination preserve the stored token atomically in the repository; when the
// stored token was non-empty the in-memory marker is set to RedactedSecret so
// responses remain redacted. The saved URL is this edit's own result (canonical
// when it changed, empty when cleared, untouched otherwise); the pre-edit URL
// travels separately in OriginalCustomBaseURL for the repository's atomic
// destination check, so a legacy stored form is never resent as the new value.
func applyCustomToken(bot *entity.Bot, oldRawURL, oldToken, newKey string, tokenless bool) error {
	oldBaseURL := normalizedBaseURLOrEmpty(oldRawURL)
	newBaseURL := normalizedBaseURLOrEmpty(bot.Config.CustomBaseURL)
	destinationChanged := oldBaseURL != newBaseURL

	if tokenless && newKey != "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_api_key and tokenless are mutually exclusive")
	}
	if destinationChanged && newKey == "" && !tokenless {
		return errors.New(errors.ErrCodeBadRequest, "custom_base_url changed: provide a new custom_api_key or set tokenless")
	}

	switch {
	case tokenless:
		bot.Config.CustomAPIKey = ""
		bot.Config.ClearCustomAPIKey = true
		bot.Config.CustomAPIKeyUnavailable = false
	case newKey != "":
		bot.Config.CustomAPIKey = newKey
		bot.Config.ClearCustomAPIKey = false
		bot.Config.CustomAPIKeyUnavailable = false
	default:
		// Preserve the stored token. The URL written is this edit's own result
		// (canonical when it changed, empty when cleared, untouched otherwise);
		// OriginalCustomBaseURL already carries the pre-edit URL for the
		// repository's atomic check, so no legacy form is resent here.
		bot.Config.ClearCustomAPIKey = false
		if oldToken == "" {
			// Keep CustomAPIKeyUnavailable: a tokenless bot stays tokenless,
			// while an undecryptable credential stays blocked until replaced.
			bot.Config.CustomAPIKey = ""
		} else {
			bot.Config.CustomAPIKey = entity.RedactedSecret
			bot.Config.CustomAPIKeyUnavailable = false
		}
	}
	return nil
}

// applyProviderAPIKey writes the per-bot provider override following the
// custom-token pattern: a fresh key replaces the stored one; clear (explicit
// flag, or a provider switch which never inherits the old override) removes
// it through the write-only flag; otherwise the stored value is preserved —
// redacted in memory when readable, kept as-is (including the unavailable
// marker) when the stored credential is empty. The repository decides
// atomically between preserve, clear and replace from these fields.
func applyProviderAPIKey(bot *entity.Bot, oldKey, newKey string, clear bool) {
	switch {
	case newKey != "":
		bot.Config.ProviderAPIKey = newKey
		bot.Config.ClearProviderAPIKey = false
		bot.Config.ProviderAPIKeyUnavailable = false
	case clear:
		bot.Config.ProviderAPIKey = ""
		bot.Config.ClearProviderAPIKey = true
		bot.Config.ProviderAPIKeyUnavailable = false
	default:
		bot.Config.ClearProviderAPIKey = false
		if oldKey == "" {
			// Keep ProviderAPIKeyUnavailable: an undecryptable override stays
			// blocked until replaced.
			bot.Config.ProviderAPIKey = ""
		} else {
			bot.Config.ProviderAPIKey = entity.RedactedSecret
			bot.Config.ProviderAPIKeyUnavailable = false
		}
	}
}

func validateModel(model string) error {
	if strings.TrimSpace(model) == "" {
		return errors.New(errors.ErrCodeBadRequest, "model is required")
	}
	if utf8.RuneCountInString(model) > entity.MaxBotModelLength {
		return errors.New(errors.ErrCodeBadRequest, "model must be at most 100 characters")
	}
	return nil
}

func validateProvider(provider entity.AIProviderType) error {
	switch provider {
	case entity.AIProviderOpenAI, entity.AIProviderAnthropic, entity.AIProviderOllama, entity.AIProviderCustom,
		entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
		return nil
	default:
		return errors.New(errors.ErrCodeBadRequest, "unsupported provider: "+string(provider))
	}
}

// validateCustomBotConfig enforces the custom-provider base URL requirements.
// The model is validated by validateModel on create, explicit model changes and
// conversion to custom; the token stays optional.
func validateCustomBotConfig(bot *entity.Bot) error {
	if bot.Provider != entity.AIProviderCustom {
		return nil
	}
	if bot.Config.CustomBaseURL == "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_base_url is required when provider is custom")
	}
	if _, err := egress.NormalizeBaseURL(bot.Config.CustomBaseURL); err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid custom_base_url: "+err.Error())
	}
	if !entity.ValidCustomAPIStyle(bot.Config.CustomAPIStyle) {
		return errors.New(errors.ErrCodeBadRequest, "invalid custom_api_style: must be chat_completions or responses")
	}
	return nil
}
