package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	storageLib "github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// GenerateAIResponseInput represents input for AI response generation
type GenerateAIResponseInput struct {
	MessageID      string
	ConversationID string
	TenantID       string
	ChannelID      string
	Content        string
	Bot            *entity.Bot
}

// GenerateAIResponseOutput represents the result of AI response generation
type GenerateAIResponseOutput struct {
	Response       string              `json:"response"`
	Confidence     float64             `json:"confidence"`
	TokensUsed     int                 `json:"tokens_used"`
	LatencyMs      int64               `json:"latency_ms"`
	Model          string              `json:"model"`
	ShouldEscalate bool                `json:"should_escalate"`
	EscalateReason string              `json:"escalate_reason,omitempty"`
	QuickReplies   []entity.QuickReply `json:"quick_replies,omitempty"` // Interactive buttons
	FlowID         string              `json:"flow_id,omitempty"`       // Active flow if any
	FlowEnded      bool                `json:"flow_ended,omitempty"`    // True if flow just ended
	Attachments    []*AttachmentInput  `json:"attachments,omitempty"`
}

// KnowledgeSearchService interface for knowledge base search (optional)
type KnowledgeSearchService interface {
	Search(ctx context.Context, knowledgeBaseID, query string, limit int) ([]entity.SearchResult, error)
}

// GenerateAIResponseUseCase handles AI response generation
type GenerateAIResponseUseCase struct {
	aiFactory        *service.AIProviderFactory
	botRepo          repository.BotRepository
	aiResponseRepo   repository.AIResponseRepository
	contextService   *service.ConversationContextService
	knowledgeService KnowledgeSearchService
	producer         nats.Publisher
	channelRepo      repository.ChannelRepository
	conversationRepo repository.ConversationRepository
	messageRepo      messageLinkReader
	mediaStore       storageLib.Client
	mediaSigner      *storageLib.MediaSigner
	egressPolicy     egress.Policy
	mediaBase        string
}

// NewGenerateAIResponseUseCase creates a new generate AI response use case
func NewGenerateAIResponseUseCase(
	aiFactory *service.AIProviderFactory,
	botRepo repository.BotRepository,
	aiResponseRepo repository.AIResponseRepository,
	contextService *service.ConversationContextService,
	knowledgeService KnowledgeSearchService,
	producer nats.Publisher,
	channelRepo repository.ChannelRepository,
	conversationRepo repository.ConversationRepository,
) *GenerateAIResponseUseCase {
	return &GenerateAIResponseUseCase{
		aiFactory:        aiFactory,
		botRepo:          botRepo,
		aiResponseRepo:   aiResponseRepo,
		contextService:   contextService,
		knowledgeService: knowledgeService,
		producer:         producer,
		channelRepo:      channelRepo,
		conversationRepo: conversationRepo,
	}
}

// FindByID loads attachments, so ownership must be checked separately first.
type messageLinkReader interface {
	repository.MessageRepository
	FindMessageConversationID(ctx context.Context, messageID string) (string, error)
}

// SetMultimodalDeps configures production multimodal inference before work is
// accepted. The constructor signature stays unchanged for existing callers.
func (uc *GenerateAIResponseUseCase) SetMultimodalDeps(
	messageRepo repository.MessageRepository,
	mediaStore storageLib.Client,
	mediaSigner *storageLib.MediaSigner,
	egressPolicy egress.Policy,
	mediaBase string,
) error {
	if messageRepo == nil {
		return fmt.Errorf("multimodal message repository is required")
	}
	linked, ok := messageRepo.(messageLinkReader)
	if !ok {
		return fmt.Errorf("multimodal message link lookup is required")
	}
	uc.messageRepo = linked
	uc.mediaStore = mediaStore
	uc.mediaSigner = mediaSigner
	uc.egressPolicy = egressPolicy
	uc.mediaBase = mediaBase
	return nil
}

// Execute generates an AI response for a message
func (uc *GenerateAIResponseUseCase) Execute(ctx context.Context, input *GenerateAIResponseInput) (*GenerateAIResponseOutput, error) {
	output := &GenerateAIResponseOutput{}
	callerCtx := ctx

	if input.TenantID == "" || input.ChannelID == "" || input.ConversationID == "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "tenant, channel and conversation are required")
	}
	channel, err := uc.channelRepo.FindByID(ctx, input.ChannelID)
	if err != nil || channel == nil || channel.TenantID != input.TenantID {
		return nil, errors.New(errors.ErrCodeNotFound, "channel not found")
	}
	conversation, err := uc.conversationRepo.FindByID(ctx, input.ConversationID)
	if err != nil || conversation == nil || conversation.TenantID != input.TenantID ||
		conversation.ChannelID != input.ChannelID {
		return nil, errors.New(errors.ErrCodeNotFound, "conversation not found")
	}

	// Get bot if not provided
	bot := input.Bot
	if bot == nil {
		var err error
		bot, err = uc.botRepo.FindByChannel(ctx, input.ChannelID)
		if err != nil {
			return nil, errors.New(errors.ErrCodeNotFound, "no bot found for channel")
		}
	}

	if bot == nil || bot.TenantID != input.TenantID || !bot.HasChannel(input.ChannelID) {
		return nil, errors.New(errors.ErrCodeNotFound, "no bot found for channel")
	}

	if !bot.IsActive() {
		return nil, errors.New(errors.ErrCodeBadRequest, "bot is not active")
	}

	callCtx := ctx
	var callDeadline time.Time
	var reserve time.Duration
	if bot.Provider == entity.AIProviderCustom {
		var cancelCall context.CancelFunc
		callCtx, cancelCall = context.WithTimeout(ctx, customGenerationTimeout+postGenerationReserve)
		defer cancelCall()
		callDeadline, _ = callCtx.Deadline()
		reserve = min(postGenerationReserve, time.Until(callDeadline)/2)
		genParent, cancelGen := context.WithDeadline(callCtx, callDeadline.Add(-reserve))
		defer cancelGen()
		genCtx, release, slotErr := withCustomGenerationSlot(genParent)
		if slotErr != nil {
			return nil, slotErr
		}
		defer release()
		ctx = genCtx
	}

	// Get AI provider (custom bots resolve to their own endpoint)
	provider, err := uc.aiFactory.GetForBot(ctx, bot)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to get AI provider")
	}

	// Build system prompt with knowledge base context
	systemPrompt := bot.Config.SystemPrompt
	if bot.Config.KnowledgeBaseID != nil && uc.knowledgeService != nil {
		// Search knowledge base for relevant context
		results, err := uc.knowledgeService.Search(ctx, *bot.Config.KnowledgeBaseID, input.Content, 3)
		if err == nil && len(results) > 0 {
			systemPrompt = uc.buildPromptWithKnowledge(systemPrompt, results)
		}
	}

	// Build messages from context
	contextSize := bot.Config.ContextWindowSize
	if contextSize == 0 {
		contextSize = 10
	}

	messages, err := uc.contextService.BuildMessagesForAI(
		ctx,
		input.ConversationID,
		systemPrompt,
		input.Content,
		contextSize,
	)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to build context messages")
	}

	prepared, err := uc.prepareInputMessages(ctx, input, conversation, channel, bot, messages)
	if err != nil {
		return nil, err
	}
	messages = prepared.auditMessages

	// Prepare completion request
	maxTokens := bot.Config.MaxTokens
	if maxTokens == 0 {
		maxTokens = entity.DefaultMaxOutputTokens
	}

	temperature := bot.Config.Temperature
	if temperature == 0 {
		temperature = 0.7
	}

	completionReq := &service.CompletionRequest{
		Messages:       prepared.requestMessages,
		Model:          bot.Model,
		MaxTokens:      maxTokens,
		Temperature:    temperature,
		ConversationID: input.ConversationID,
		MessageID:      input.MessageID,
	}

	// Generate completion
	startTime := time.Now()
	completion, err := provider.Complete(ctx, completionReq)
	if err != nil {
		// Use fallback message if AI fails
		output.Response = bot.Config.FallbackMessage
		output.Confidence = 0.0
		output.ShouldEscalate = true
		output.EscalateReason = "AI generation failed"
		if bot.Provider != entity.AIProviderCustom {
			output.EscalateReason += ": " + err.Error()
		}
		return output, nil
	}

	latencyMs := time.Since(startTime).Milliseconds()

	// Build output
	output.Response = completion.Content
	output.TokensUsed = completion.TokensUsed
	output.LatencyMs = latencyMs
	output.Model = completion.Model

	// Calculate confidence
	output.Confidence = uc.calculateConfidence(completion)

	// Check if confidence is too low
	if output.Confidence < bot.Config.ConfidenceThreshold {
		output.ShouldEscalate = true
		output.EscalateReason = "Low confidence response"
	}

	// Escalated results are discarded by the NATS callback; do not store output
	// media for them. Only custom bots process output media, and only once the
	// multimodal dependencies are wired (same marker as the input path): without
	// the setter, keep the text-only response and never fetch output URLs.
	custom := bot.Provider == entity.AIProviderCustom
	outputInput := *input
	outputInput.ConversationID = conversation.ID
	var uploadedOutput []outputCandidate
	if !output.ShouldEscalate && custom && uc.messageRepo != nil {
		cleanupParent := callCtx
		var cancelCleanup context.CancelFunc
		cleanupParent, cancelCleanup = context.WithDeadline(callCtx, callDeadline.Add(-2*reserve/5))
		defer cancelCleanup()
		outputAttachments, outputNotes, uploaded := uc.processOutputAttachments(
			ctx, cleanupParent, &outputInput, channel, completion.Content, completion.Attachments, completion.AttachmentIssues,
		)
		uploadedOutput = uploaded
		output.Attachments = outputAttachments
		output.Response = appendResponseNotes(completion.Content, outputNotes)
	}

	if custom {
		var cancelFinalize context.CancelFunc
		ctx, cancelFinalize = context.WithDeadline(callCtx, callDeadline.Add(-reserve/5))
		defer cancelFinalize()
	}
	var auditID string
	var auditErr error
	auditAttempted := false
	saveAudit := func() {
		// FindByMessage filters only by message ID, even for text-only prompts.
		if prepared.messageLinkRejected {
			return
		}
		auditErr = ctx.Err()
		if auditErr == nil {
			auditAttempted = true
			auditID, auditErr = uc.saveAIResponse(ctx, input, output, bot, messages)
		}
		if auditErr != nil {
			logger.Warn("ai_response_audit_failed",
				append(logMessageIDField(input.MessageID),
					zap.String("conversation_id", conversation.ID),
					zap.String("channel_type", string(channel.Type)),
					zap.String("reason", "audit_write_failed"))...)
		}
	}
	if custom {
		saveAudit()
	}
	_ = uc.contextService.AddAssistantMessage(ctx, input.ConversationID, output.Response, "")
	if !custom {
		saveAudit()
	}
	if len(uploadedOutput) > 0 && callerCtx.Err() != nil && uc.outputUnreferenced(callCtx, auditID, auditErr, auditAttempted) {
		for _, c := range uploadedOutput {
			uc.deleteOutputDetached(callCtx, &outputInput, string(channel.Type), c.index, c.input.Type, c.input.MimeType, c.key)
		}
		output.Attachments = nil
	}
	uc.publishResponseEvent(ctx, input, output, bot)

	return output, nil
}

// buildPromptWithKnowledge enhances the system prompt with knowledge base context
func (uc *GenerateAIResponseUseCase) buildPromptWithKnowledge(basePrompt string, results []entity.SearchResult) string {
	if len(results) == 0 {
		return basePrompt
	}

	knowledgeContext := "\n\nRelevant information from the knowledge base:\n"
	for i, result := range results {
		if result.Item != nil {
			knowledgeContext += "\n---\n"
			knowledgeContext += "Q: " + result.Item.Question + "\n"
			knowledgeContext += "A: " + result.Item.Answer + "\n"
			if i >= 2 {
				break
			}
		}
	}
	knowledgeContext += "\n---\n\nUse the above information to help answer the user's question if relevant."

	return basePrompt + knowledgeContext
}

// calculateConfidence calculates a confidence score for the response
func (uc *GenerateAIResponseUseCase) calculateConfidence(completion *service.CompletionResponse) float64 {
	confidence := 0.8 // Base confidence

	// Adjust based on finish reason
	switch completion.FinishReason {
	case "stop":
		// Normal completion
		confidence = 0.85
	case "length":
		// Response was cut off
		confidence = 0.6
	case "content_filter":
		// Content was filtered
		confidence = 0.4
	}

	// Use pre-calculated confidence if available
	if completion.Confidence > 0 {
		confidence = completion.Confidence
	}

	return confidence
}

// With uploaded output, a skipped audit has no references and a successful
// insert references every upload. A lost acknowledgement requires a readback.
func (uc *GenerateAIResponseUseCase) outputUnreferenced(parent context.Context, auditID string, writeErr error, attempted bool) bool {
	if !attempted {
		return true
	}
	if auditID == "" || writeErr == nil {
		return false
	}
	ctx, cancel := cleanupDeadlineContext(parent, 3*time.Second)
	defer cancel()
	saved, err := uc.aiResponseRepo.FindByID(ctx, auditID)
	// An empty read can precede a late commit of the canceled INSERT.
	return err == nil && saved != nil && saved.Prompt["output_attachments"] == nil
}

// Return the attempted ID even if the database acknowledgement was lost.
func (uc *GenerateAIResponseUseCase) saveAIResponse(
	ctx context.Context,
	input *GenerateAIResponseInput,
	output *GenerateAIResponseOutput,
	bot *entity.Bot,
	messages []service.Message,
) (string, error) {
	// Convert messages to map for storage
	promptData := make(map[string]interface{})
	promptData["messages"] = messages
	promptData["model"] = bot.Model
	promptData["temperature"] = bot.Config.Temperature
	promptData["max_tokens"] = bot.Config.MaxTokens
	if len(output.Attachments) > 0 {
		refs := make([]map[string]interface{}, 0, len(output.Attachments))
		for _, att := range output.Attachments {
			refs = append(refs, map[string]interface{}{
				"type": att.Type, "url": att.URL, "filename": att.Filename,
				"mime_type": att.MimeType, "size_bytes": att.SizeBytes,
			})
		}
		promptData["output_attachments"] = refs
	}

	aiResponse := entity.NewAIResponse(
		input.MessageID,
		bot.ID,
		promptData,
		output.Response,
		output.Confidence,
		output.TokensUsed,
		int(output.LatencyMs),
		output.Model,
	)
	aiResponse.ID = uuid.New().String()

	return aiResponse.ID, uc.aiResponseRepo.Create(ctx, aiResponse)
}

// publishResponseEvent publishes the AI response event
func (uc *GenerateAIResponseUseCase) publishResponseEvent(
	ctx context.Context,
	input *GenerateAIResponseInput,
	output *GenerateAIResponseOutput,
	bot *entity.Bot,
) {
	event := &nats.Event{
		Type:     nats.EventBotResponse,
		TenantID: input.TenantID,
		Payload: map[string]interface{}{
			"message_id":      input.MessageID,
			"conversation_id": input.ConversationID,
			"bot_id":          bot.ID,
			"response":        output.Response,
			"confidence":      output.Confidence,
			"tokens_used":     output.TokensUsed,
			"latency_ms":      output.LatencyMs,
			"model":           output.Model,
			"should_escalate": output.ShouldEscalate,
		},
		Timestamp: time.Now(),
	}

	uc.producer.PublishEvent(ctx, event)
}
