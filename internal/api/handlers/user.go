package handlers

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
)

// UserHandler handles user endpoints
type UserHandler struct {
	userService *service.UserService
}

// NewUserHandler creates a new user handler
func NewUserHandler(userService *service.UserService) *UserHandler {
	return &UserHandler{
		userService: userService,
	}
}

// UserResponse represents a user in API responses
type UserResponse struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	Email       string     `json:"email"`
	Name        string     `json:"name"`
	Role        string     `json:"role"`
	AvatarURL   *string    `json:"avatar_url,omitempty"`
	Status      string     `json:"status"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// toUserResponse converts entity to response
func toUserResponse(user *entity.User) *UserResponse {
	return &UserResponse{
		ID:          user.ID,
		TenantID:    user.TenantID,
		Email:       user.Email,
		Name:        user.Name,
		Role:        string(user.Role),
		AvatarURL:   user.AvatarURL,
		Status:      string(user.Status),
		LastLoginAt: user.LastLoginAt,
		CreatedAt:   user.CreatedAt,
		UpdatedAt:   user.UpdatedAt,
	}
}

// toUserResponses converts entities to responses
func toUserResponses(users []*entity.User) []*UserResponse {
	responses := make([]*UserResponse, len(users))
	for i, user := range users {
		responses[i] = toUserResponse(user)
	}
	return responses
}

// CreateUserRequest represents a create user request
type CreateUserRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=8"`
	Name     string `json:"name" binding:"required"`
	Role     string `json:"role" binding:"required,oneof=agent supervisor admin"`
}

// UnmarshalJSON trims the email before Gin validates it; lowercasing remains
// the service helper's responsibility. The local type avoids recursing here.
func (req *CreateUserRequest) UnmarshalJSON(data []byte) error {
	type payload CreateUserRequest
	if err := json.Unmarshal(data, (*payload)(req)); err != nil {
		return err
	}
	req.Email = strings.TrimSpace(req.Email)
	return nil
}

// UpdateUserRequest represents an update user request
type UpdateUserRequest struct {
	Name      *string `json:"name"`
	Role      *string `json:"role,omitempty" binding:"omitempty,oneof=agent supervisor admin"`
	AvatarURL *string `json:"avatar_url"`
	Status    *string `json:"status,omitempty" binding:"omitempty,oneof=active inactive suspended"`
}

// UnmarshalJSON distinguishes an absent role/status from an explicit null:
// encoding/json turns both into nil pointers, so null is rejected here, at the
// HTTP boundary, before the service writes anything.
func (req *UpdateUserRequest) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name      *string         `json:"name"`
		Role      json.RawMessage `json:"role"`
		AvatarURL *string         `json:"avatar_url"`
		Status    json.RawMessage `json:"status"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	req.Name = raw.Name
	req.AvatarURL = raw.AvatarURL
	var err error
	if req.Role, err = decodeOptionalString(raw.Role, "role"); err != nil {
		return err
	}
	req.Status, err = decodeOptionalString(raw.Status, "status")
	return err
}

func decodeOptionalString(raw json.RawMessage, field string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, fmt.Errorf("%s cannot be null", field)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

// List godoc
// @Summary      List users
// @Description  Returns all users for the current tenant with pagination
// @Tags         users
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        page query int false "Page number" default(1)
// @Param        page_size query int false "Page size" default(20)
// @Success      200 {object} Response{data=[]UserResponse,meta=MetaResponse}
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Router       /users [get]
func (h *UserHandler) List(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	params := repository.NewListParams()
	if s := c.Query("page"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			params.Page = n
		}
	}
	if s := c.Query("page_size"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n <= 250 {
			params.PageSize = n
		}
	}

	users, total, err := h.userService.List(c.Request.Context(), tenantID, params)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondWithMeta(c, toUserResponses(users), &MetaResponse{
		Page:       params.Page,
		PageSize:   params.PageSize,
		TotalItems: total,
		TotalPages: int((total + int64(params.PageSize) - 1) / int64(params.PageSize)),
		HasNext:    int64(params.Page*params.PageSize) < total,
		HasPrev:    params.Page > 1,
	})
}

// Create godoc
// @Summary      Create user
// @Description  Create a new user in the current tenant
// @Tags         users
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreateUserRequest true "User data"
// @Success      201 {object} Response{data=UserResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      409 {object} Response
// @Router       /users [post]
func (h *UserHandler) Create(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	input := &service.CreateUserInput{
		TenantID: tenantID,
		Email:    req.Email,
		Password: req.Password,
		Name:     req.Name,
		Role:     entity.UserRole(req.Role),
	}

	user, err := h.userService.Create(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondCreated(c, toUserResponse(user))
}

// Get godoc
// @Summary      Get user
// @Description  Returns a user by ID
// @Tags         users
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "User ID"
// @Success      200 {object} Response{data=UserResponse}
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Router       /users/{id} [get]
func (h *UserHandler) Get(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "User ID is required", nil)
		return
	}

	user, err := h.userService.GetByID(c.Request.Context(), id)
	if err != nil {
		RespondError(c, err)
		return
	}

	// Verify tenant access
	tenantID := middleware.MustGetTenantID(c)
	if tenantID != "" && user.TenantID != tenantID {
		RespondNotFound(c, "User")
		return
	}

	RespondSuccess(c, toUserResponse(user))
}

// Update godoc
// @Summary      Update user
// @Description  Update a user's information
// @Tags         users
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "User ID"
// @Param        request body UpdateUserRequest true "User update data"
// @Success      200 {object} Response{data=UserResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Router       /users/{id} [put]
func (h *UserHandler) Update(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "User ID is required", nil)
		return
	}

	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	input := &service.UpdateUserInput{
		Name:      req.Name,
		AvatarURL: req.AvatarURL,
	}

	if req.Role != nil {
		role := entity.UserRole(*req.Role)
		input.Role = &role
	}

	if req.Status != nil {
		status := entity.UserStatus(*req.Status)
		input.Status = &status
	}

	user, err := h.userService.UpdateForTenant(c.Request.Context(), tenantID, id, input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, toUserResponse(user))
}

// Delete godoc
// @Summary      Delete user
// @Description  Delete a user by ID
// @Tags         users
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "User ID"
// @Success      204 "No Content"
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Router       /users/{id} [delete]
func (h *UserHandler) Delete(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		RespondValidationError(c, "User ID is required", nil)
		return
	}

	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	// Self-deletion stays blocked, but the persisted role is consulted first so
	// an owner gets the 403 owner guard instead of the 400 self-delete error.
	currentUserID := middleware.GetUserID(c)
	if id == currentUserID {
		if _, err := h.userService.GetManageableTenantUser(c.Request.Context(), tenantID, id); err != nil {
			RespondError(c, err)
			return
		}
		RespondValidationError(c, "Cannot delete your own account", nil)
		return
	}

	if err := h.userService.DeleteForTenant(c.Request.Context(), tenantID, id); err != nil {
		RespondError(c, err)
		return
	}

	RespondNoContent(c)
}
