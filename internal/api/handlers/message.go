package handlers

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/repository"
)

// MessageHandler handles message endpoints
type MessageHandler struct {
	messageService *service.MessageService
}

// NewMessageHandler creates a new message handler
func NewMessageHandler(messageService *service.MessageService) *MessageHandler {
	return &MessageHandler{
		messageService: messageService,
	}
}

// SendMessageRequest represents a send message request
type SendMessageRequest struct {
	ContentType string                 `json:"content_type"`
	Content     string                 `json:"content"`
	Metadata    map[string]string      `json:"metadata"`
	Attachments []MessageAttachmentReq `json:"attachments"`
}

// MessageAttachmentReq is an already-uploaded attachment referenced when sending
// a message (see AttachmentHandler.Upload).
type MessageAttachmentReq struct {
	URL       string `json:"url" binding:"required"`
	Type      string `json:"type"`
	Filename  string `json:"filename"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
}

// SendReactionRequest represents a send reaction request
type SendReactionRequest struct {
	Emoji string `json:"emoji"` // Empty string to remove reaction
}

// EditMessageRequest represents an edit message request
type EditMessageRequest struct {
	Content string `json:"content" binding:"required"`
}

// MarkAsReadRequest represents a mark-as-read request
type MarkAsReadRequest struct {
	MessageIDs []string `json:"message_ids" binding:"required"`
}

// TypingIndicatorRequest represents a typing indicator request
type TypingIndicatorRequest struct {
	IsTyping bool `json:"is_typing"`
}

// List godoc
// @Summary      List messages
// @Description  Returns one page of the conversation, newest first. Pass the meta.next_cursor of a response as `before` to get the page of older messages that precedes it; meta.has_more says whether that page exists.
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        limit query int false "Messages per page (max 100)" default(30)
// @Param        before query string false "Cursor from a previous response's meta.next_cursor"
// @Success      200 {object} Response{data=[]entity.Message,meta=MetaResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /conversations/{id}/messages [get]
func (h *MessageHandler) List(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}

	limit := 0 // 0 deixa o serviço aplicar o padrão
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
			limit = l
		}
	}

	before, err := decodeMessageCursor(c.Query("before"))
	if err != nil {
		RespondError(c, err)
		return
	}

	page, err := h.messageService.ListPageByConversationForTenant(
		c.Request.Context(), tenantID, conversationID, before, limit)
	if err != nil {
		RespondError(c, err)
		return
	}

	meta := &MetaResponse{
		PageSize: len(page.Messages),
		HasNext:  page.HasMore,
		HasPrev:  before != nil,
	}
	// O cursor aponta para a mensagem mais antiga desta página: é dela que a
	// próxima continua. Sem mais nada atrás, não se emite cursor — assim o
	// cliente para de pedir pelo que a resposta diz, não por tentativa.
	if page.HasMore && len(page.Messages) > 0 {
		oldest := page.Messages[len(page.Messages)-1]
		meta.NextCursor = encodeMessageCursor(repository.MessageCursor{
			CreatedAt: oldest.CreatedAt,
			ID:        oldest.ID,
		})
	}

	RespondWithMeta(c, withSignedMediaList(page.Messages), meta)
}

// Send godoc
// @Summary      Send message
// @Description  Send a new message in a conversation
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        request body SendMessageRequest true "Message data"
// @Success      201 {object} Response{data=entity.Message}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Failure      409 {object} Response "CHANNEL_DISCONNECTED: the WhatsApp session is down; nothing was sent"
// @Router       /conversations/{id}/messages [post]
func (h *MessageHandler) Send(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}

	userID := middleware.MustGetUserID(c)
	if userID == "" {
		return
	}

	var req SendMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Same metadata contract as POST /messages/send: the caller's keys are
	// preserved verbatim, except the internal ones, which it may not set.
	if offending := validateClientMetadata(req.Metadata); len(offending) > 0 {
		respondReservedMetadata(c, offending)
		return
	}

	attachments := toAttachmentInputs(req.Attachments)

	input := &service.SendMessageInput{
		TenantID:       tenantID,
		ConversationID: conversationID,
		SenderID:       persistableSenderID(userID),
		SenderType:     "user",
		ContentType:    req.ContentType,
		Content:        req.Content,
		Metadata:       req.Metadata,
		Attachments:    attachments,

		RequireConnection: true,
	}

	message, err := h.messageService.Send(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	// Echo the agent-sent message to other agents on this tenant in real time so
	// an open conversation updates live for everyone, not just the sender.
	BroadcastNewMessage(tenantID, conversationID, message)

	RespondCreated(c, withSignedMedia(message))
}

// Get godoc
// @Summary      Get message
// @Description  Returns a message by ID
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Message ID"
// @Success      200 {object} Response{data=entity.Message}
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /messages/{id} [get]
func (h *MessageHandler) Get(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "Message ID is required", nil)
		return
	}

	message, err := h.messageService.GetByIDForTenant(c.Request.Context(), tenantID, id)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, withSignedMedia(message))
}

// SendReaction godoc
// @Summary      Send reaction
// @Description  Send a reaction (emoji) to a message. Send empty emoji to remove reaction.
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        messageId path string true "Message ID to react to"
// @Param        request body SendReactionRequest true "Reaction data"
// @Success      200 {object} Response{data=map[string]string}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      404 {object} Response
// @Router       /conversations/{id}/messages/{messageId}/reactions [post]
func (h *MessageHandler) SendReaction(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}

	messageID := c.Param("messageId")
	if messageID == "" {
		RespondValidationError(c, "Message ID is required", nil)
		return
	}

	userID := middleware.MustGetUserID(c)
	if userID == "" {
		return
	}

	var req SendReactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	// Send reaction using the message service
	err := h.messageService.SendReactionForTenant(c.Request.Context(), tenantID, conversationID, messageID, req.Emoji, userID)
	if err != nil {
		RespondError(c, err)
		return
	}

	action := "added"
	if req.Emoji == "" {
		action = "removed"
	}

	RespondSuccess(c, map[string]string{
		"message":    "Reaction " + action + " successfully",
		"message_id": messageID,
		"emoji":      req.Emoji,
	})
}

// EditMessage godoc
// @Summary      Edit message
// @Description  Edit the content of an existing message
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Message ID"
// @Param        request body EditMessageRequest true "New content"
// @Success      200 {object} Response{data=entity.Message}
// @Failure      400 {object} Response
// @Failure      404 {object} Response
// @Router       /messages/{id}/edit [put]
func (h *MessageHandler) EditMessage(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	messageID := c.Param("id")
	if messageID == "" {
		RespondValidationError(c, "Message ID is required", nil)
		return
	}

	var req EditMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	message, err := h.messageService.EditMessageForTenant(c.Request.Context(), tenantID, messageID, req.Content)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, message)
}

// DeleteMessage godoc
// @Summary      Delete message
// @Description  Delete/revoke a message
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Message ID"
// @Success      200 {object} Response
// @Failure      404 {object} Response
// @Router       /messages/{id} [delete]
func (h *MessageHandler) DeleteMessage(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	messageID := c.Param("id")
	if messageID == "" {
		RespondValidationError(c, "Message ID is required", nil)
		return
	}

	err := h.messageService.DeleteMessageForTenant(c.Request.Context(), tenantID, messageID)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, map[string]string{"message": "Message deleted successfully"})
}

// MarkAsRead godoc
// @Summary      Mark messages as read
// @Description  Mark one or more messages in a conversation as read
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        request body MarkAsReadRequest true "Message IDs to mark as read"
// @Success      200 {object} Response
// @Failure      400 {object} Response
// @Router       /conversations/{id}/messages/read [post]
func (h *MessageHandler) MarkAsRead(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}

	var req MarkAsReadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	err := h.messageService.MarkAsReadForTenant(c.Request.Context(), tenantID, conversationID, req.MessageIDs)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, map[string]string{"message": "Messages marked as read"})
}

// SendTypingIndicator godoc
// @Summary      Send typing indicator
// @Description  Send a typing/composing indicator for a conversation
// @Tags         messages
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        request body TypingIndicatorRequest true "Typing state"
// @Success      200 {object} Response
// @Failure      400 {object} Response
// @Router       /conversations/{id}/typing [post]
func (h *MessageHandler) SendTypingIndicator(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}

	var req TypingIndicatorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	err := h.messageService.SendTypingIndicatorForTenant(c.Request.Context(), tenantID, conversationID, req.IsTyping)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, map[string]string{"message": "Typing indicator sent"})
}
