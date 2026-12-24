package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/errors"
)

// BotHandler handles bot endpoints
type BotHandler struct {
	botService   *service.BotServiceImpl
	egressPolicy egress.Policy
}

// NewBotHandler creates a new bot handler with the default egress policy
// (local/private destinations blocked).
func NewBotHandler(botService *service.BotServiceImpl) *BotHandler {
	return &BotHandler{
		botService: botService,
	}
}

// NewBotHandlerWithEgressPolicy creates a bot handler with the deployment's
// outbound egress policy (used by custom model discovery).
func NewBotHandlerWithEgressPolicy(botService *service.BotServiceImpl, policy egress.Policy) *BotHandler {
	return &BotHandler{
		botService:   botService,
		egressPolicy: policy,
	}
}

// CreateBotRequest represents a create bot request
type CreateBotRequest struct {
	Name         string  `json:"name" binding:"required"`
	Type         string  `json:"type" binding:"required"`     // customer_service, sales, faq
	Provider     string  `json:"provider" binding:"required"` // openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen
	Model        string  `json:"model" binding:"required"`
	SystemPrompt string  `json:"system_prompt"`
	Temperature  float64 `json:"temperature"`
	MaxTokens    int     `json:"max_tokens"`

	// Custom provider (provider == "custom")
	CustomBaseURL string `json:"custom_base_url"`
	CustomAPIKey  string `json:"custom_api_key"`
	// CustomAPIStyle selects the OpenAI-compatible request shape
	// ("chat_completions" | "responses"); empty = legacy chat_completions.
	CustomAPIStyle string `json:"custom_api_style"`

	// ProviderAPIKey is the optional per-bot credential override for the
	// bot's provider. Not accepted for custom, which authenticates with
	// custom_api_key.
	ProviderAPIKey string `json:"provider_api_key"`
}

// UpdateBotRequest represents an update bot request
type UpdateBotRequest struct {
	Name            *string  `json:"name"`
	Model           *string  `json:"model"`
	SystemPrompt    *string  `json:"system_prompt"`
	Temperature     *float64 `json:"temperature"`
	MaxTokens       *int     `json:"max_tokens"`
	WelcomeMessage  *string  `json:"welcome_message"`
	FallbackMessage *string  `json:"fallback_message"`
	Provider        *string  `json:"provider"`

	// Custom provider (provider == "custom")
	CustomBaseURL *string `json:"custom_base_url"`
	// CustomAPIKey: empty or "__redacted__" preserves the stored token.
	CustomAPIKey *string `json:"custom_api_key"`
	// CustomAPIStyle selects the OpenAI-compatible request shape
	// ("chat_completions" | "responses"); nil keeps the stored value.
	CustomAPIStyle *string `json:"custom_api_style"`
	// OriginalCustomBaseURL and OriginalCustomAPIStyle carry the raw loaded
	// endpoint settings the caller's probe was bound to. When present, a
	// concurrent stored URL/style change rejects the write with a conflict;
	// omitted, the guard stays off.
	OriginalCustomBaseURL  *string `json:"original_custom_base_url"`
	OriginalCustomAPIStyle *string `json:"original_custom_api_style"`
	// CustomAPIKeyRevision echoes the revision of the stored credential loaded
	// with the bot; when set, a mismatch rejects the write with a conflict.
	CustomAPIKeyRevision *int `json:"custom_api_key_revision"`
	// Tokenless explicitly configures the endpoint without a token (clears it).
	Tokenless bool `json:"tokenless"`

	// ProviderAPIKey: empty or "__redacted__" preserves the stored override.
	ProviderAPIKey *string `json:"provider_api_key"`
	// ClearProviderAPIKey explicitly removes the stored override.
	ClearProviderAPIKey bool `json:"clear_provider_api_key"`
}

// UpdateBotConfigRequest represents an update bot config request
type UpdateBotConfigRequest struct {
	SystemPrompt        *string                 `json:"system_prompt"`
	Temperature         *float64                `json:"temperature"`
	MaxTokens           *int                    `json:"max_tokens"`
	ContextWindowSize   *int                    `json:"context_window_size"`
	WelcomeMessage      *string                 `json:"welcome_message"`
	FallbackMessage     *string                 `json:"fallback_message"`
	ConfidenceThreshold *float64                `json:"confidence_threshold"`
	EscalationRules     []entity.EscalationRule `json:"escalation_rules"`
	WorkingHours        *entity.WorkingHours    `json:"working_hours"`
	KnowledgeBaseID     *string                 `json:"knowledge_base_id"`
	Model               *string                 `json:"model"`
	CustomBaseURL       *string                 `json:"custom_base_url"`
	// CustomAPIStyle selects the OpenAI-compatible request shape
	// ("chat_completions" | "responses"); nil keeps the stored value.
	CustomAPIStyle *string `json:"custom_api_style"`
	// CustomAPIKey: empty or "__redacted__" preserves the stored token.
	CustomAPIKey *string `json:"custom_api_key"`
	// Tokenless explicitly configures the endpoint without a token (clears it).
	Tokenless bool `json:"tokenless"`

	// ProviderAPIKey: empty or "__redacted__" preserves the stored override.
	ProviderAPIKey *string `json:"provider_api_key"`
	// ClearProviderAPIKey explicitly removes the stored override.
	ClearProviderAPIKey bool `json:"clear_provider_api_key"`
}

// AssignChannelRequest represents a channel assignment request
type AssignChannelRequest struct {
	ChannelID string `json:"channel_id" binding:"required"`
}

// AddEscalationRuleRequest represents an escalation rule request
type AddEscalationRuleRequest struct {
	Condition string `json:"condition" binding:"required"` // low_confidence, sentiment, keyword, intent, user_request
	Value     string `json:"value"`
	Priority  string `json:"priority"` // high, urgent, normal
}

// TestBotRequest represents a test bot request
type TestBotRequest struct {
	Message string `json:"message" binding:"required"`
}

// List godoc
// @Summary      List bots
// @Description  Returns all AI bots for the current tenant with pagination
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        page query int false "Page number" default(1)
// @Param        page_size query int false "Page size" default(20)
// @Param        sort_by query string false "Sort field" default(created_at)
// @Param        sort_dir query string false "Sort direction (asc, desc)" default(desc)
// @Param        status query string false "Filter by bot status (active, inactive, training). Empty omits the filter" Enums(active, inactive, training)
// @Success      200 {object} PaginatedResponse{data=[]entity.Bot}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Router       /bots [get]
func (h *BotHandler) List(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	// Parse pagination
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	status := c.Query("status")
	if status != "" && !validBotStatus(status) {
		RespondValidationError(c, "invalid status filter", nil)
		return
	}

	params := &repository.ListParams{
		Page:     page,
		PageSize: pageSize,
		SortBy:   c.DefaultQuery("sort_by", "created_at"),
		SortDir:  c.DefaultQuery("sort_dir", "desc"),
		Status:   status,
	}

	bots, total, err := h.botService.List(c.Request.Context(), tenantID, params)
	if err != nil {
		RespondError(c, err)
		return
	}
	if bots == nil {
		bots = []*entity.Bot{}
	}

	RespondPaginated(c, bots, total, params.Page, params.PageSize)
}

func validBotStatus(s string) bool {
	switch entity.BotStatus(s) {
	case entity.BotStatusActive, entity.BotStatusInactive, entity.BotStatusTraining:
		return true
	}
	return false
}

// Create godoc
// @Summary      Create bot
// @Description  Create a new AI bot
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreateBotRequest true "Bot data"
// @Success      201 {object} Response{data=entity.Bot}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Router       /bots [post]
func (h *BotHandler) Create(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req CreateBotRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	input := &service.CreateBotInput{
		TenantID:       tenantID,
		Name:           req.Name,
		Type:           entity.BotType(req.Type),
		Provider:       entity.AIProviderType(req.Provider),
		Model:          req.Model,
		SystemPrompt:   req.SystemPrompt,
		Temperature:    req.Temperature,
		MaxTokens:      req.MaxTokens,
		CustomBaseURL:  req.CustomBaseURL,
		CustomAPIKey:   req.CustomAPIKey,
		CustomAPIStyle: req.CustomAPIStyle,
		ProviderAPIKey: req.ProviderAPIKey,
	}

	bot, err := h.botService.Create(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondCreated(c, bot)
}

// Get godoc
// @Summary      Get bot
// @Description  Returns a bot by ID
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Success      200 {object} Response{data=entity.Bot}
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id} [get]
func (h *BotHandler) Get(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	bot, err := h.botService.GetByTenantAndID(c.Request.Context(), tenantID, id)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, bot)
}

// Update godoc
// @Summary      Update bot
// @Description  Update a bot's basic properties
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Param        request body UpdateBotRequest true "Bot update data"
// @Success      200 {object} Response{data=entity.Bot}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id} [put]
func (h *BotHandler) Update(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	var req UpdateBotRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	input := &service.UpdateBotInput{
		Name:                   req.Name,
		Model:                  req.Model,
		SystemPrompt:           req.SystemPrompt,
		Temperature:            req.Temperature,
		MaxTokens:              req.MaxTokens,
		WelcomeMessage:         req.WelcomeMessage,
		FallbackMessage:        req.FallbackMessage,
		CustomBaseURL:          req.CustomBaseURL,
		CustomAPIKey:           req.CustomAPIKey,
		CustomAPIStyle:         req.CustomAPIStyle,
		CustomAPIKeyRevision:   req.CustomAPIKeyRevision,
		OriginalCustomBaseURL:  req.OriginalCustomBaseURL,
		OriginalCustomAPIStyle: req.OriginalCustomAPIStyle,
		Tokenless:              req.Tokenless,

		ProviderAPIKey:      req.ProviderAPIKey,
		ClearProviderAPIKey: req.ClearProviderAPIKey,
	}
	if req.Provider != nil {
		provider := entity.AIProviderType(*req.Provider)
		input.Provider = &provider
	}

	bot, err := h.botService.UpdateForTenant(c.Request.Context(), tenantID, id, input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, bot)
}

// Delete godoc
// @Summary      Delete bot
// @Description  Delete a bot by ID
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Success      204 "No Content"
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id} [delete]
func (h *BotHandler) Delete(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	if err := h.botService.DeleteForTenant(c.Request.Context(), tenantID, id); err != nil {
		RespondError(c, err)
		return
	}

	RespondNoContent(c)
}

// Activate godoc
// @Summary      Activate bot
// @Description  Activate a bot to start responding to messages
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Success      200 {object} Response{data=object{message=string}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/activate [post]
func (h *BotHandler) Activate(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	if err := h.botService.ActivateForTenant(c.Request.Context(), tenantID, id); err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"message": "Bot activated"})
}

// Deactivate godoc
// @Summary      Deactivate bot
// @Description  Deactivate a bot to stop responding to messages
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Success      200 {object} Response{data=object{message=string}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/deactivate [post]
func (h *BotHandler) Deactivate(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	if err := h.botService.DeactivateForTenant(c.Request.Context(), tenantID, id); err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"message": "Bot deactivated"})
}

// AssignChannel godoc
// @Summary      Assign channel to bot
// @Description  Assign a channel to a bot so the bot responds to messages from that channel
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Param        request body AssignChannelRequest true "Channel assignment data"
// @Success      200 {object} Response{data=object{message=string}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/channels [post]
func (h *BotHandler) AssignChannel(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	var req AssignChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	if err := h.botService.AssignChannelForTenant(c.Request.Context(), tenantID, id, req.ChannelID); err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"message": "Channel assigned to bot"})
}

// UnassignChannel godoc
// @Summary      Unassign channel from bot
// @Description  Remove a channel assignment from a bot
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Param        channelId path string true "Channel ID"
// @Success      200 {object} Response{data=object{message=string}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/channels/{channelId} [delete]
func (h *BotHandler) UnassignChannel(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	botID := c.Param("id")
	channelID := c.Param("channelId")

	if botID == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}
	if channelID == "" {
		RespondValidationError(c, "Channel ID is required", nil)
		return
	}

	if err := h.botService.UnassignChannelForTenant(c.Request.Context(), tenantID, botID, channelID); err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"message": "Channel unassigned from bot"})
}

// UpdateConfig godoc
// @Summary      Update bot configuration
// @Description  Update a bot's advanced configuration including prompts, escalation rules, and working hours
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Param        request body UpdateBotConfigRequest true "Bot config data"
// @Success      200 {object} Response{data=entity.Bot}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/config [put]
func (h *BotHandler) UpdateConfig(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	var req UpdateBotConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Get existing bot to merge config
	bot, err := h.botService.GetByTenantAndID(c.Request.Context(), tenantID, id)
	if err != nil {
		RespondError(c, err)
		return
	}

	// Update config fields
	config := bot.Config
	// Never carry the decrypted stored token into the write: absent/empty/
	// redacted keeps it atomically in the repository; a new value or tokenless
	// is applied below.
	config.CustomAPIKey = ""
	config.ClearCustomAPIKey = false
	// Same rule for the per-bot provider override: the decrypted stored value
	// must never reach the write — absent/empty/redacted keeps it atomically
	// in the repository; a new value or an explicit clear is applied below.
	config.ProviderAPIKey = ""
	config.ClearProviderAPIKey = false
	// Carry the loaded URL so the service/repository can reject the write when
	// the destination rotated before it (a tokenless clear must not hit a new
	// endpoint). The service and repository enforce this atomically.
	// The Set flag distinguishes a loaded empty URL from an absent snapshot.
	config.OriginalCustomBaseURL = bot.Config.CustomBaseURL
	config.OriginalCustomBaseURLSet = true
	// Same snapshot rules for the request style and the provider: a rotation
	// committed after this handler's read must conflict instead of being
	// overwritten. The service compares them against freshly loaded values.
	config.OriginalCustomAPIStyle = bot.Config.CustomAPIStyle
	config.OriginalCustomAPIStyleSet = true
	config.OriginalProvider = string(bot.Provider)
	config.OriginalProviderSet = true
	var model *string
	if req.SystemPrompt != nil {
		config.SystemPrompt = *req.SystemPrompt
	}
	if req.Temperature != nil {
		config.Temperature = *req.Temperature
	}
	if req.MaxTokens != nil {
		config.MaxTokens = *req.MaxTokens
	}
	if req.ContextWindowSize != nil {
		config.ContextWindowSize = *req.ContextWindowSize
	}
	if req.WelcomeMessage != nil {
		config.WelcomeMessage = req.WelcomeMessage
	}
	if req.FallbackMessage != nil {
		config.FallbackMessage = *req.FallbackMessage
	}
	if req.ConfidenceThreshold != nil {
		config.ConfidenceThreshold = *req.ConfidenceThreshold
	}
	if req.EscalationRules != nil {
		config.EscalationRules = req.EscalationRules
	}
	if req.WorkingHours != nil {
		config.WorkingHours = req.WorkingHours
	}
	if req.KnowledgeBaseID != nil {
		config.KnowledgeBaseID = req.KnowledgeBaseID
	}
	if req.Model != nil {
		model = req.Model
	}
	if req.CustomBaseURL != nil {
		config.CustomBaseURL = *req.CustomBaseURL
	}
	// An explicit style replaces the stored one; omission keeps the dormant
	// stored style (CustomAPIStyleSet flags presence for the service).
	if req.CustomAPIStyle != nil {
		config.CustomAPIStyle = *req.CustomAPIStyle
	}
	config.CustomAPIStyleSet = req.CustomAPIStyle != nil
	// Empty or redacted token preserves the stored one (repo preserves
	// atomically); only a real value replaces it.
	if req.CustomAPIKey != nil && *req.CustomAPIKey != "" && *req.CustomAPIKey != entity.RedactedSecret {
		config.CustomAPIKey = *req.CustomAPIKey
	}
	if req.Tokenless {
		config.ClearCustomAPIKey = true
	}
	// Empty or redacted value preserves the stored override (the repository
	// keeps it atomically); only a real value replaces it.
	if req.ProviderAPIKey != nil && *req.ProviderAPIKey != "" && *req.ProviderAPIKey != entity.RedactedSecret {
		config.ProviderAPIKey = *req.ProviderAPIKey
	}
	if req.ClearProviderAPIKey {
		config.ClearProviderAPIKey = true
	}

	if err := h.botService.UpdateConfigForTenant(c.Request.Context(), tenantID, id, config, model); err != nil {
		RespondError(c, err)
		return
	}

	// Return updated bot
	updatedBot, err := h.botService.GetByTenantAndID(c.Request.Context(), tenantID, id)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, updatedBot)
}

// AddEscalationRule godoc
// @Summary      Add escalation rule
// @Description  Add an escalation rule to a bot that triggers handoff to human agents
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Param        request body AddEscalationRuleRequest true "Escalation rule data"
// @Success      200 {object} Response{data=object{message=string}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/escalation-rules [post]
func (h *BotHandler) AddEscalationRule(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	var req AddEscalationRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	rule := entity.EscalationRule{
		Condition: entity.EscalationCondition(req.Condition),
		Value:     req.Value,
		Priority:  req.Priority,
	}

	if err := h.botService.AddEscalationRuleForTenant(c.Request.Context(), tenantID, id, rule); err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"message": "Escalation rule added"})
}

// Test godoc
// @Summary      Test bot
// @Description  Test a bot by sending a message and getting a response
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Bot ID"
// @Param        request body TestBotRequest true "Test message"
// @Success      200 {object} Response{data=object}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /bots/{id}/test [post]
func (h *BotHandler) Test(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Bot ID is required", nil)
		return
	}

	var req TestBotRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	response, err := h.botService.TestBotForTenant(c.Request.Context(), tenantID, id, req.Message)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, response)
}

// CustomModelsRequest represents a request to list models from a custom
// OpenAI-compatible endpoint
type CustomModelsRequest struct {
	BaseURL string `json:"base_url" binding:"required"`
	APIKey  string `json:"api_key"`
	BotID   string `json:"bot_id"`
	// Tokenless explicitly requests discovery without any Authorization header.
	// Required when the base URL differs from the stored bot endpoint and no new
	// api_key is supplied.
	Tokenless bool `json:"tokenless"`
}

// customModel is one entry of the /ai/custom-models response.
type customModel struct {
	ID string `json:"id"`
}

// CustomModels godoc
// @Summary      List models from a custom OpenAI-compatible endpoint
// @Description  Calls GET {base_url}/models and returns the available model ids. When api_key is empty and bot_id is given, the stored token of that bot (tenant-scoped) is used only if base_url matches the bot's normalized stored endpoint; another destination requires api_key or tokenless. API-key callers need bots:read when bot_id is used.
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CustomModelsRequest true "Discovery request"
// @Success      200 {object} Response{data=object{models=[]customModel}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      502 {object} Response
// @Router       /ai/custom-models [post]
func (h *BotHandler) CustomModels(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req CustomModelsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	normalizedURL, apiKey, err := resolveCustomDiscoveryToken(c, h.botService, tenantID, req.BaseURL, req.APIKey, req.BotID, req.Tokenless)
	if err != nil {
		RespondError(c, err)
		return
	}

	models, err := fetchCustomModels(c.Request.Context(), h.egressPolicy, normalizedURL, apiKey)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"models": models})
}

// resolveCustomDiscoveryToken keeps the 3-value contract used by
// POST /ai/custom-models, delegating to resolveCustomDiscoveryWithBot.
// Validation does not use this path: POST /ai/providers/:provider/validate
// uses resolveCustomValidation, which always loads the authorized bot_id.
func resolveCustomDiscoveryToken(c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, err error) {
	normalizedURL, token, _, err = resolveCustomDiscoveryWithBot(c, botService, tenantID, baseURL, apiKey, botID, tokenless)
	return normalizedURL, token, err
}

// resolveCustomDiscoveryWithBot resolves the effective credential for custom
// model discovery (POST /ai/custom-models only): it normalizes baseURL, gates
// API-key callers on bots:read when bot_id is used, validates an explicitly
// supplied api_key with the same contract as save, and applies the
// same-destination/tokenless rule for a bot's stored custom token. An explicit
// api_key wins without loading the bot (bot is nil); otherwise the referenced
// bot is loaded once (tenant-scoped) and returned. Stored legacy tokens
// resolved via bot_id are intentionally not revalidated. Validation
// (POST /ai/providers/:provider/validate) uses resolveCustomValidation below.
func resolveCustomDiscoveryWithBot(c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, bot *entity.Bot, err error) {
	normalizedURL, err = egress.NormalizeBaseURL(baseURL)
	if err != nil {
		return "", "", nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url: "+err.Error())
	}

	// Using a bot's stored credential requires bot authorization, not only the
	// /ai group's ai:use scope. Human/JWT callers are not gated by scopes.
	if botID != "" {
		if scopes, isAPIKey := middleware.GrantedScopes(c); isAPIKey && !middleware.HasScope(scopes, middleware.ScopeBotsRead) {
			return "", "", nil, errors.New(errors.ErrCodeForbidden, "API key is missing the required scope: "+middleware.ScopeBotsRead)
		}
	}

	// An explicitly supplied key must satisfy the same contract as save.
	if apiKey != "" {
		if err := service.ValidateCustomAPIKeyInput(apiKey); err != nil {
			return "", "", nil, err
		}
	}

	if apiKey != "" && tokenless {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "api_key and tokenless are mutually exclusive")
	}

	// An explicit api_key takes precedence over the bot lookup: POST
	// /ai/custom-models stays unchanged (no bot read) when a key is supplied.
	if apiKey != "" {
		return normalizedURL, apiKey, nil, nil
	}
	if botID == "" {
		return normalizedURL, "", nil, nil
	}

	// No explicit key: load the referenced bot once (tenant-scoped) and apply
	// the stored-token destination/tokenless rules from this authorized record.
	loaded, loadErr := botService.GetByTenantAndID(c.Request.Context(), tenantID, botID)
	if loadErr != nil {
		return "", "", nil, loadErr
	}
	bot = loaded
	storedURL, normalizeErr := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
	sameDestination := normalizeErr == nil && storedURL == normalizedURL
	if !sameDestination && !tokenless {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "base_url differs from the bot's configured endpoint: provide api_key or set tokenless")
	}
	if sameDestination && !tokenless {
		if bot.Config.CustomAPIKeyUnavailable {
			return "", "", nil, errors.New(errors.ErrCodeValidation, "stored custom_api_key is unavailable; provide a new api_key or set tokenless")
		}
		return normalizedURL, bot.Config.CustomAPIKey, bot, nil
	}
	return normalizedURL, "", bot, nil
}

// resolveCustomValidation is the credential/bot resolution used by
// POST /ai/providers/:provider/validate (custom). Unlike
// resolveCustomDiscoveryWithBot (used by /ai/custom-models, which never loads
// the bot when an explicit api_key is supplied), it ALWAYS loads the authorized
// bot_id (tenant-scoped, after the bots:read gate) so validation can read the
// saved model for the empty-/models probe fallback and the stored style, while
// the credential choice stays independent: explicit api_key wins, tokenless
// sends no token, otherwise the stored-token destination rules apply.
// The database lookup uses ctx (the caller's validation deadline); c is
// only used to read the API-key scopes.
func resolveCustomValidation(ctx context.Context, c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, bot *entity.Bot, err error) {
	normalizedURL, err = egress.NormalizeBaseURL(baseURL)
	if err != nil {
		return "", "", nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url: "+err.Error())
	}
	if botID != "" {
		if scopes, isAPIKey := middleware.GrantedScopes(c); isAPIKey && !middleware.HasScope(scopes, middleware.ScopeBotsRead) {
			return "", "", nil, errors.New(errors.ErrCodeForbidden, "API key is missing the required scope: "+middleware.ScopeBotsRead)
		}
	}
	if apiKey != "" {
		// The PUT semantics treat the redaction marker as "keep the stored
		// token"; it must never pass as a literal probe credential.
		if egress.NormalizeAPIKey(apiKey) == entity.RedactedSecret {
			return "", "", nil, errors.New(errors.ErrCodeBadRequest, "custom_api_key must not be the reserved redaction marker")
		}
		if err := service.ValidateCustomAPIKeyInput(apiKey); err != nil {
			return "", "", nil, err
		}
	}
	if apiKey != "" && tokenless {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "api_key and tokenless are mutually exclusive")
	}
	if botID != "" {
		loaded, loadErr := botService.GetByTenantAndID(ctx, tenantID, botID)
		if loadErr != nil {
			return "", "", nil, loadErr
		}
		bot = loaded
	}
	switch {
	case apiKey != "":
		return normalizedURL, apiKey, bot, nil
	case tokenless:
		return normalizedURL, "", bot, nil
	case bot == nil:
		return normalizedURL, "", nil, nil
	}
	storedURL, normalizeErr := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
	sameDestination := normalizeErr == nil && storedURL == normalizedURL
	if !sameDestination {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "base_url differs from the bot's configured endpoint: provide api_key or set tokenless")
	}
	if bot.Config.CustomAPIKeyUnavailable {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "stored custom_api_key is unavailable; provide a new api_key or set tokenless")
	}
	return normalizedURL, bot.Config.CustomAPIKey, bot, nil
}

// fetchCustomModels calls GET {baseURL}/models on an OpenAI-compatible
// endpoint and returns the model ids. The token travels only as a Bearer
// header, never in error messages or model ids.
func fetchCustomModels(ctx context.Context, policy egress.Policy, baseURL, apiKey string) ([]customModel, error) {
	endpoint, err := egress.BuildEndpoint(baseURL, "/models")
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}
	// Use the effective credential that the HTTP transport actually sends:
	// trailing spaces/tabs are stripped from header values on the wire, so
	// filtering must match the trimmed key or a reflected key could leak.
	normalizedKey := egress.NormalizeAPIKey(apiKey)
	if apiKey != "" && normalizedKey == "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "api_key must not be blank")
	}
	apiKey = normalizedKey

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := egress.NewHTTPClient(policy, 10*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "failed to reach the custom endpoint")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		message := "custom endpoint returned HTTP " + strconv.Itoa(resp.StatusCode)
		if detail := customEndpointErrorDetail(resp, apiKey); detail != "" {
			message += ": " + detail
		}
		return nil, errors.New(errors.ErrCodeBadGateway, message)
	}

	body, err := egress.ReadLimited(resp.Body, egress.MaxResponseBytes)
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "failed to read the custom endpoint response")
	}

	var payload struct {
		Data *[]customModel `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "custom endpoint returned invalid JSON")
	}
	// data must be a present, non-null array; an empty [] is still valid.
	if payload.Data == nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid models payload")
	}

	models := make([]customModel, 0, len(*payload.Data))
	for _, m := range *payload.Data {
		if m.ID == "" || utf8.RuneCountInString(m.ID) > entity.MaxBotModelLength {
			continue
		}
		if apiKey != "" && strings.Contains(m.ID, apiKey) {
			continue
		}
		models = append(models, m)
	}
	return models, nil
}

// customEndpointErrorDetail extracts the upstream error message from a non-200
// /models response and sanitizes it: the effective token is redacted and the
// text is capped at upstreamerr.MaxDiagnosticRunes. An empty, blank,
// unreadable body, a body reaching upstreamerr.MaxErrorBodyBytes (possibly
// truncated), or a sanitized detail with invalid UTF-8 or the key (including
// URL/JSON-escape composed encodings in the raw fallback) yields "".
func customEndpointErrorDetail(resp *http.Response, apiKey string) string {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, upstreamerr.MaxErrorBodyBytes))
	if err != nil || len(raw) >= upstreamerr.MaxErrorBodyBytes {
		return ""
	}
	detail := jsonErrorDetail(raw, strings.TrimSpace(string(raw)))
	if detail == "" {
		return ""
	}
	redacted := upstreamerr.Redact(detail, apiKey)
	if redacted == "" || containsTokenVariant(redacted, apiKey) {
		return ""
	}
	sanitized := upstreamerr.New(resp.StatusCode, detail, apiKey).Body
	if sanitized == "" || !utf8.ValidString(sanitized) || containsTokenVariant(sanitized, apiKey) {
		return ""
	}
	return sanitized
}

// decodeJSONEscapes decodes JSON string escapes (\" \\ \/ \b \f \n \r \t and
// \uXXXX including surrogate pairs) and keeps unknown/incomplete escapes
// literal, so token detection covers partially escaped tokens.
func decodeJSONEscapes(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 >= len(text) {
			b.WriteByte(text[i])
			continue
		}
		switch text[i+1] {
		case '"', '\\', '/':
			b.WriteByte(text[i+1])
			i++
		case 'b':
			b.WriteByte('\b')
			i++
		case 'f':
			b.WriteByte('\f')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case 'u':
			if i+5 < len(text) {
				if code, err := strconv.ParseUint(text[i+2:i+6], 16, 16); err == nil {
					switch {
					case code >= 0xD800 && code <= 0xDBFF:
						if i+11 < len(text) && text[i+6] == '\\' && text[i+7] == 'u' {
							if low, err := strconv.ParseUint(text[i+8:i+12], 16, 16); err == nil && low >= 0xDC00 && low <= 0xDFFF {
								b.WriteRune(utf16.DecodeRune(rune(code), rune(low)))
								i += 11
								continue
							}
						}
						b.WriteString(text[i : i+6])
						i += 5
						continue
					case code >= 0xDC00 && code <= 0xDFFF:
						b.WriteString(text[i : i+6])
						i += 5
						continue
					default:
						b.WriteRune(rune(code))
						i += 5
						continue
					}
				}
			}
			b.WriteByte(text[i])
		default:
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

// lenientPercentDecode decodes every valid %XX and %uXXXX sequence (including
// UTF-16 surrogate pairs) and keeps an invalid percent sign literal, so one
// malformed escape cannot hide another encoded key fragment.
func lenientPercentDecode(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '%' {
			if i+2 < len(text) {
				if hi, ok := hexNibble(text[i+1]); ok {
					if lo, ok := hexNibble(text[i+2]); ok {
						b.WriteByte(hi<<4 | lo)
						i += 2
						continue
					}
				}
			}
			if code, ok := parsePercentUnicode(text[i:]); ok {
				switch {
				case code >= 0xD800 && code <= 0xDBFF:
					if low, ok := parsePercentUnicode(text[i+6:]); ok && low >= 0xDC00 && low <= 0xDFFF {
						b.WriteRune(utf16.DecodeRune(rune(code), rune(low)))
						i += 11
						continue
					}
					b.WriteString(text[i : i+6])
					i += 5
					continue
				case code >= 0xDC00 && code <= 0xDFFF:
					b.WriteString(text[i : i+6])
					i += 5
					continue
				default:
					b.WriteRune(rune(code))
					i += 5
					continue
				}
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// parsePercentUnicode parses a %uXXXX escape (4 hex digits, %u or %U) at the
// start of text and returns its 16-bit value.
func parsePercentUnicode(text string) (uint64, bool) {
	if len(text) < 6 || text[0] != '%' || (text[1] != 'u' && text[1] != 'U') {
		return 0, false
	}
	code, err := strconv.ParseUint(text[2:6], 16, 16)
	if err != nil {
		return 0, false
	}
	return code, true
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// containsTokenVariant reports whether text or a bounded composition of
// lenient percent decoding, HTML entity decoding and JSON escape decoding
// still contains the effective key (fail-closed).
func containsTokenVariant(text, apiKey string) bool {
	if apiKey == "" {
		return false
	}
	seen := map[string]struct{}{text: {}}
	queue := []string{text}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if upstreamerr.ContainsKey(current, apiKey) {
			return true
		}
		next := []string{decodeJSONEscapes(current), lenientPercentDecode(current), html.UnescapeString(current)}
		for _, candidate := range next {
			if _, ok := seen[candidate]; ok {
				continue
			}
			if len(seen) >= 64 {
				return true
			}
			seen[candidate] = struct{}{}
			queue = append(queue, candidate)
		}
	}
	return false
}

// jsonErrorDetail picks the message carried by a JSON error body: error.message
// (OpenAI envelope), error when it is a string, then top-level message or
// detail. Each field is decoded independently so an incompatible sibling field
// never discards a valid message. Any other body falls back to the trimmed raw
// text.
func jsonErrorDetail(raw []byte, fallback string) string {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fallback
	}
	if rawError, ok := payload["error"]; ok {
		if message := jsonStringValue(rawError); message != "" {
			return message
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(rawError, &envelope) == nil {
			if message := jsonStringValue(envelope["message"]); message != "" {
				return message
			}
		}
	}
	for _, key := range []string{"message", "detail"} {
		if message := jsonStringValue(payload[key]); message != "" {
			return message
		}
	}
	return fallback
}

// jsonStringValue returns the trimmed JSON string value in raw, or "" when raw
// is absent or not a JSON string.
func jsonStringValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

// probeCustomEndpoint sends a minimal request to the chosen custom endpoint
// using the selected model, so [Validar] fails on unsupported formats and
// errors even under HTTP 200. Chat Completions uses max_tokens: 1;
// the OpenAI Responses API rejects
// max_output_tokens below 16, so the Responses probe uses
// custombody.ResponsesMinOutputTokens and shares body validation with inference.
// The Chat probe uses the inference message type and adds probe-only checks.
func probeCustomEndpoint(ctx context.Context, policy egress.Policy, baseURL, apiKey, style, model string) error {
	normalizedKey := egress.NormalizeAPIKey(apiKey)
	if apiKey != "" && normalizedKey == "" {
		return errors.New(errors.ErrCodeBadRequest, "api_key must not be blank")
	}
	apiKey = normalizedKey

	path := "/chat/completions"
	var payload any
	if style == entity.CustomAPIStyleResponses {
		path = "/responses"
		payload = map[string]any{
			"model":             model,
			"input":             []map[string]string{{"role": "user", "content": "ping"}},
			"max_output_tokens": custombody.ResponsesMinOutputTokens,
			"store":             false,
		}
	} else {
		payload = map[string]any{
			"model":      model,
			"messages":   []map[string]string{{"role": "user", "content": "ping"}},
			"max_tokens": 1,
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid probe request")
	}
	endpoint, err := egress.BuildEndpoint(baseURL, path)
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}

	// The parent context may carry the validation-wide deadline; this only
	// caps a single probe request when called directly.
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := egress.NewHTTPClient(policy, 10*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(errors.ErrCodeBadGateway, "failed to reach the custom endpoint")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
	respBody, err := egress.ReadLimited(resp.Body, egress.MaxResponseBytes)
	if err != nil {
		return errors.New(errors.ErrCodeBadGateway, "failed to read the custom endpoint response")
	}
	if err := custombody.ScanJSON(respBody, apiKey); err != nil {
		return probeValidationError(err)
	}
	if style == entity.CustomAPIStyleResponses {
		var result custombody.ResponsesResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
		}
		if err := custombody.ValidateResponses(&result, apiKey); err != nil {
			return probeValidationError(err)
		}
		return nil
	}
	var result struct {
		Error   *json.RawMessage `json:"error"`
		Choices []struct {
			Error   *json.RawMessage            `json:"error"`
			Message *openai.ChatResponseMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
	}
	if result.Error != nil {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
	if len(result.Choices) == 0 {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
	}
	for _, choice := range result.Choices {
		if choice.Error != nil {
			return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
		}
	}
	if result.Choices[0].Message == nil {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
	}
	return nil
}

// probeValidationError maps shared custombody validation failures to the
// probe's sanitized 502 messages (failed/in-band error is "unexpected";
// invalid body or credential leak is "invalid" and never echoes the token).
func probeValidationError(err error) error {
	if stderrors.Is(err, custombody.ErrResponseFailed) {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
	return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
}

// RespondPaginated responds with paginated data
func RespondPaginated(c *gin.Context, data interface{}, total int64, page, pageSize int) {
	c.JSON(http.StatusOK, gin.H{
		"data": data,
		"pagination": gin.H{
			"total":     total,
			"page":      page,
			"page_size": pageSize,
			"pages":     (total + int64(pageSize) - 1) / int64(pageSize),
		},
	})
}
