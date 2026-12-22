package handlers

import (
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)

// VREHandler handles VRE endpoints
type VREHandler struct {
	vreService *service.VREService
	producer   nats.Publisher
	channels   repository.ChannelRepository
}

// NewVREHandler creates a new VRE handler
func NewVREHandler(vreService *service.VREService, producer nats.Publisher, channels repository.ChannelRepository) *VREHandler {
	return &VREHandler{
		vreService: vreService,
		producer:   producer,
		channels:   channels,
	}
}

// RenderRequest represents the API request for rendering
type RenderRequest struct {
	TenantID     string                 `json:"tenant_id"`
	ChannelID    string                 `json:"channel_id,omitempty"`
	TemplateID   string                 `json:"template_id,omitempty"`
	SVG          string                 `json:"svg,omitempty"`
	Data         map[string]interface{} `json:"data,omitempty"`
	Channel      string                 `json:"channel,omitempty"`
	Caption      string                 `json:"caption,omitempty"`
	FollowUpText string                 `json:"follow_up_text,omitempty"`
	SendTo       string                 `json:"send_to,omitempty"`
	Width        int                    `json:"width,omitempty"`
	Format       string                 `json:"format,omitempty"`
	Quality      int                    `json:"quality,omitempty"`
	Scale        float64                `json:"scale,omitempty"`
}

// Render handles POST /api/v1/vre/render
// @Summary Render visual template to image
// @Description Renders SVG content or a predefined SVG template to an image
// @Tags VRE
// @Accept json
// @Produce json
// @Param request body RenderRequest true "Render request"
// @Success 200 {object} entity.RenderResponse
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/render [post]
func (h *VREHandler) Render(c *gin.Context) {
	var req RenderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}
	if req.TenantID != "" && req.TenantID != tenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "tenant_id does not match authenticated tenant"})
		return
	}

	// Build entity request
	renderReq := &entity.RenderRequest{
		TenantID:     tenantID,
		TemplateID:   req.TemplateID,
		SVG:          req.SVG,
		Data:         req.Data,
		Channel:      entity.VREChannelType(req.Channel),
		Caption:      req.Caption,
		FollowUpText: req.FollowUpText,
		SendTo:       req.SendTo,
		Width:        req.Width,
		Quality:      req.Quality,
		Scale:        req.Scale,
	}

	if req.Format != "" {
		renderReq.Format = entity.OutputFormat(req.Format)
	}

	// Render
	response, err := h.vreService.Render(c.Request.Context(), renderReq)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, response)
}

// RenderAndSend handles POST /api/v1/vre/render-and-send
// @Summary Render and send to channel
// @Description Renders SVG and sends the image directly to a recipient
// @Tags VRE
// @Accept json
// @Produce json
// @Param request body RenderRequest true "Render request with send_to"
// @Success 200 {object} entity.RenderResponse
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/render-and-send [post]
func (h *VREHandler) RenderAndSend(c *gin.Context) {
	var req RenderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	if req.SendTo == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send_to is required"})
		return
	}

	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}
	if req.TenantID != "" && req.TenantID != tenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "tenant_id does not match authenticated tenant"})
		return
	}
	if req.Channel == "" || req.ChannelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "channel and channel_id are required"})
		return
	}

	channel, err := h.channels.FindByID(c.Request.Context(), req.ChannelID)
	if err != nil {
		if apperrors.IsNotFound(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load channel"})
		return
	}
	if channel == nil || channel.TenantID != tenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "channel_id does not belong to authenticated tenant"})
		return
	}

	// Build entity request
	renderReq := &entity.RenderRequest{
		TenantID:     tenantID,
		TemplateID:   req.TemplateID,
		SVG:          req.SVG,
		Data:         req.Data,
		Channel:      entity.VREChannelType(req.Channel),
		Caption:      req.Caption,
		FollowUpText: req.FollowUpText,
		SendTo:       req.SendTo,
		Width:        req.Width,
		Quality:      req.Quality,
		Scale:        req.Scale,
	}

	if req.Format != "" {
		renderReq.Format = entity.OutputFormat(req.Format)
	}

	// Render
	response, err := h.vreService.Render(c.Request.Context(), renderReq)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Send via NATS for channel delivery
	if h.producer != nil && req.SendTo != "" {
		outbound := &nats.OutboundMessage{
			ID:          uuid.New().String(),
			TenantID:    tenantID,
			ChannelID:   req.ChannelID,
			ChannelType: req.Channel,
			ContentType: "image",
			Content:     response.Caption,
			Metadata: map[string]string{
				"image_base64": response.ImageBase64,
				"format":       string(response.Format),
				"vre_template": req.TemplateID,
			},
			RecipientID: req.SendTo,
			Timestamp:   time.Now(),
		}

		if err := h.producer.PublishOutbound(c.Request.Context(), outbound); err != nil {
			response.Delivered = false
			c.JSON(http.StatusOK, response)
			return
		}
		response.Delivered = true
	} else {
		response.Delivered = false
	}

	c.JSON(http.StatusOK, response)
}

// ListTemplates handles GET /api/v1/vre/templates
// @Summary List available templates
// @Description Returns list of available template IDs for the tenant
// @Tags VRE
// @Produce json
// @Success 200 {object} map[string][]string
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/templates [get]
func (h *VREHandler) ListTemplates(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)

	templates, err := h.vreService.ListTemplates(c.Request.Context(), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"templates": templates})
}

// PreviewTemplate handles GET /api/v1/vre/templates/:id/preview
// @Summary Preview a template
// @Description Renders a template with sample data for preview
// @Tags VRE
// @Produce json
// @Param id path string true "Template ID"
// @Success 200 {object} entity.RenderResponse
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/templates/{id}/preview [get]
func (h *VREHandler) PreviewTemplate(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	templateID := c.Param("id")

	response, err := h.vreService.PreviewTemplate(c.Request.Context(), tenantID, templateID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, response)
}

// GetBrandConfig handles GET /api/v1/vre/config
// @Summary Get brand configuration
// @Description Returns the brand configuration for the tenant
// @Tags VRE
// @Produce json
// @Success 200 {object} entity.TenantBrandConfig
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/config [get]
func (h *VREHandler) GetBrandConfig(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)

	config, err := h.vreService.GetBrandConfig(c.Request.Context(), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, config)
}

// UpdateBrandConfig handles PUT /api/v1/vre/config
// @Summary Update brand configuration
// @Description Updates the brand configuration for the tenant
// @Tags VRE
// @Accept json
// @Produce json
// @Param config body entity.TenantBrandConfig true "Brand configuration"
// @Success 200 {object} entity.TenantBrandConfig
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/config [put]
func (h *VREHandler) UpdateBrandConfig(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)

	var config entity.TenantBrandConfig
	if err := c.ShouldBindJSON(&config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	config.TenantID = tenantID

	if err := h.vreService.SaveBrandConfig(c.Request.Context(), &config); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, config)
}

// UploadTemplate handles POST /api/v1/vre/templates/:id
// @Summary Upload custom template
// @Description Uploads a custom SVG template for the tenant
// @Tags VRE
// @Accept text/plain
// @Produce json
// @Param id path string true "Template ID"
// @Param template body string true "SVG template content"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/templates/{id} [post]
func (h *VREHandler) UploadTemplate(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	templateID := c.Param("id")

	// Read body as SVG
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read body: " + err.Error()})
		return
	}

	if err := h.vreService.SaveTemplate(c.Request.Context(), tenantID, templateID, string(body)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Template saved successfully", "template_id": templateID})
}

// InvalidateCache handles DELETE /api/v1/vre/cache
// @Summary Invalidate cache
// @Description Invalidates all cached renders for the tenant
// @Tags VRE
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Security BearerAuth
// @Router /vre/cache [delete]
func (h *VREHandler) InvalidateCache(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)

	if err := h.vreService.InvalidateCache(c.Request.Context(), tenantID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Cache invalidated"})
}
