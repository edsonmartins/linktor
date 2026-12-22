package handlers

import (
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
)

// CreatePlatformOwnerRequest defines the initial owner credentials.
type CreatePlatformOwnerRequest struct {
	Name     string `json:"name" binding:"required"`
	Email    string `json:"email" binding:"required,email" format:"email"`
	Password string `json:"password" binding:"required,min=8" minLength:"8"`
}

// UpdatePlatformOwnerRequest updates the owner display name and login email.
type UpdatePlatformOwnerRequest struct {
	Name  string `json:"name" binding:"required"`
	Email string `json:"email" binding:"required,email" format:"email"`
}

// OwnerPasswordRequest sets a new password without the current one.
type OwnerPasswordRequest struct {
	Password string `json:"password" binding:"required,min=8" minLength:"8"`
}

// OwnerStatusRequest controls tenant owner login.
type OwnerStatusRequest struct {
	Status entity.UserStatus `json:"status" binding:"required,oneof=active inactive" enums:"active,inactive"`
}

// OwnerPasswordResponse confirms the password change.
type OwnerPasswordResponse struct {
	Message string `json:"message"`
}

// PlatformOwnerHandler manages the platform-managed owner of a tenant.
type PlatformOwnerHandler struct {
	users *service.UserService
}

// NewPlatformOwnerHandler creates a new platform owner handler.
func NewPlatformOwnerHandler(s *service.UserService) *PlatformOwnerHandler {
	return &PlatformOwnerHandler{users: s}
}

// Register mounts the platform owner routes on the platform router group.
func (h *PlatformOwnerHandler) Register(platform *gin.RouterGroup) {
	g := platform.Group("/admin/tenants/:id/owner")
	g.GET("", h.Get)
	g.POST("", h.Create)
	g.PUT("", h.Update)
	g.PUT("/password", h.ResetPassword)
	g.PUT("/status", h.SetStatus)
}

// Get godoc
// @Summary      Get tenant owner
// @Description  Returns the owner of a tenant, including inactive owners
// @Tags         platform
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Tenant UUID"
// @Success      200 {object} Response{data=UserResponse}
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Failure      500 {object} Response
// @Router       /admin/tenants/{id}/owner [get]
func (h *PlatformOwnerHandler) Get(c *gin.Context) {
	u, err := h.users.GetOwnerForTenant(c.Request.Context(), c.Param("id"))
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, toUserResponse(u))
}

// Create godoc
// @Summary      Create tenant owner
// @Description  Creates the initial owner for a tenant; tenant_id and role in the body are ignored
// @Tags         platform
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Tenant UUID"
// @Param        request body CreatePlatformOwnerRequest true "Initial owner"
// @Success      201 {object} Response{data=UserResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      402 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Failure      409 {object} Response
// @Failure      500 {object} Response
// @Router       /admin/tenants/{id}/owner [post]
func (h *PlatformOwnerHandler) Create(c *gin.Context) {
	var req CreatePlatformOwnerRequest
	raw, err := c.GetRawData()
	if err != nil || json.Unmarshal(raw, &req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(req.Email)
	if binding.Validator.ValidateStruct(&req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	u, err := h.users.CreateOwnerForTenant(c.Request.Context(), c.Param("id"), req.Name, req.Email, req.Password)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondCreated(c, toUserResponse(u))
}

// Update godoc
// @Summary      Update tenant owner
// @Description  Updates the owner name and email; role, status and password are unchanged
// @Tags         platform
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Tenant UUID"
// @Param        request body UpdatePlatformOwnerRequest true "Owner name and email"
// @Success      200 {object} Response{data=UserResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Failure      409 {object} Response
// @Failure      500 {object} Response
// @Router       /admin/tenants/{id}/owner [put]
func (h *PlatformOwnerHandler) Update(c *gin.Context) {
	var req UpdatePlatformOwnerRequest
	raw, err := c.GetRawData()
	if err != nil || json.Unmarshal(raw, &req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(req.Email)
	if binding.Validator.ValidateStruct(&req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	u, err := h.users.UpdateOwnerForTenant(c.Request.Context(), c.Param("id"), req.Name, req.Email)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, toUserResponse(u))
}

// ResetPassword godoc
// @Summary      Reset tenant owner password
// @Description  Sets a new owner password without the current one
// @Tags         platform
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Tenant UUID"
// @Param        request body OwnerPasswordRequest true "New password"
// @Success      200 {object} Response{data=OwnerPasswordResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Failure      500 {object} Response
// @Router       /admin/tenants/{id}/owner/password [put]
func (h *PlatformOwnerHandler) ResetPassword(c *gin.Context) {
	var req OwnerPasswordRequest
	if c.ShouldBindJSON(&req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	if err := h.users.ResetOwnerPassword(c.Request.Context(), c.Param("id"), req.Password); err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, OwnerPasswordResponse{Message: "Owner password updated"})
}

// SetStatus godoc
// @Summary      Activate or deactivate tenant owner
// @Description  Toggles the owner login status; role in the body is ignored
// @Tags         platform
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Tenant UUID"
// @Param        request body OwnerStatusRequest true "Owner status"
// @Success      200 {object} Response{data=UserResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Failure      500 {object} Response
// @Router       /admin/tenants/{id}/owner/status [put]
func (h *PlatformOwnerHandler) SetStatus(c *gin.Context) {
	var req OwnerStatusRequest
	if c.ShouldBindJSON(&req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	u, err := h.users.SetOwnerStatus(c.Request.Context(), c.Param("id"), req.Status)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, toUserResponse(u))
}
