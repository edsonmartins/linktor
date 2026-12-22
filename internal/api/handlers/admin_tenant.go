package handlers

import (
	"encoding/json"
	"io"
	"math"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
)

// AdminTenantHandler handles the platform-level tenant admin endpoints.
type AdminTenantHandler struct {
	svc *service.TenantService
}

// NewAdminTenantHandler creates a new admin tenant handler
func NewAdminTenantHandler(s *service.TenantService) *AdminTenantHandler {
	return &AdminTenantHandler{svc: s}
}

// CreateAdminTenantRequest describes the public create body for Swagger.
// Runtime validation happens in adminTenantBody, which must distinguish
// absent fields from null ones; these tags document the contract only.
type CreateAdminTenantRequest struct {
	Name     string            `json:"name" binding:"required" maxLength:"255"`
	Slug     string            `json:"slug" binding:"required" maxLength:"100"`
	Settings map[string]string `json:"settings,omitempty"`
}

// UpdateAdminTenantRequest describes the public partial-update body for
// Swagger; see the comment on CreateAdminTenantRequest.
type UpdateAdminTenantRequest struct {
	Name     *string              `json:"name,omitempty" maxLength:"255"`
	Status   *entity.TenantStatus `json:"status,omitempty" enums:"active,suspended,cancelled"`
	Settings map[string]string    `json:"settings,omitempty"`
}

// adminTenantBody decodes exactly one JSON object from the request body and
// fills a PlatformTenantInput plus the create slug. It rejects plan always and
// slug/limits on update by presence (RawMessage sees null); settings values
// must be strings. Unknown fields such as tenant_id are ignored. The bool
// reports success; on failure a 400 was already sent.
func adminTenantBody(c *gin.Context, create bool) (service.PlatformTenantInput, string, bool) {
	var in service.PlatformTenantInput
	var fields map[string]json.RawMessage
	bad := func() (service.PlatformTenantInput, string, bool) {
		RespondValidationError(c, "Invalid tenant request", nil)
		return service.PlatformTenantInput{}, "", false
	}
	dec := json.NewDecoder(c.Request.Body)
	if dec.Decode(&fields) != nil || fields == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return bad()
	}
	if fields["plan"] != nil || (!create && (fields["slug"] != nil || fields["limits"] != nil)) {
		return bad()
	}
	if raw := fields["name"]; create || raw != nil {
		if json.Unmarshal(raw, &in.Name) != nil || in.Name == nil {
			return bad()
		}
	}
	var slug string
	if create {
		if json.Unmarshal(fields["slug"], &slug) != nil {
			return bad()
		}
	} else if raw := fields["status"]; raw != nil {
		if json.Unmarshal(raw, &in.Status) != nil || in.Status == nil {
			return bad()
		}
	}
	if raw := fields["settings"]; raw != nil {
		var settings map[string]*string
		if json.Unmarshal(raw, &settings) != nil || settings == nil {
			return bad()
		}
		in.Settings = make(map[string]string, len(settings))
		for k, v := range settings {
			if v == nil {
				return bad()
			}
			in.Settings[k] = *v
		}
	}
	return in, slug, true
}

// Create godoc
// @Summary      Create a free active tenant
// @Description  Platform super_admin only. Lowercase slug with single hyphens; plan is forbidden.
// @Tags         admin-tenants
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        request body CreateAdminTenantRequest true "Tenant"
// @Success      201 {object} Response{data=entity.Tenant}
// @Failure      400,401,403,409,500 {object} Response
// @Router       /admin/tenants [post]
func (h *AdminTenantHandler) Create(c *gin.Context) {
	in, slug, ok := adminTenantBody(c, true)
	if !ok {
		return
	}
	x, err := h.svc.Create(c.Request.Context(), *in.Name, slug, in.Settings)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondCreated(c, x)
}

// List godoc
// @Summary      List tenants for platform super_admin
// @Tags         admin-tenants
// @Security     BearerAuth
// @Produce      json
// @Param        page query int false "Page" minimum(1) default(1)
// @Param        page_size query int false "Page size" minimum(1) maximum(100) default(20)
// @Param        status query string false "Status" Enums(active,suspended,cancelled)
// @Param        q query string false "Literal case-insensitive name or slug"
// @Success      200 {object} Response{data=[]entity.Tenant,meta=MetaResponse}
// @Failure      400,401,403,500 {object} Response
// @Router       /admin/tenants [get]
func (h *AdminTenantHandler) List(c *gin.Context) {
	p := repository.NewListParams()
	if n, err := strconv.Atoi(c.Query("page_size")); err == nil && n >= 1 && n <= 100 {
		p.PageSize = n
	}
	if n, err := strconv.Atoi(c.Query("page")); err == nil && n >= 1 && n-1 <= math.MaxInt/p.PageSize {
		p.Page = n
	}
	xs, total, err := h.svc.List(c.Request.Context(), p, entity.TenantStatus(c.Query("status")), c.Query("q"))
	if err != nil {
		RespondError(c, err)
		return
	}
	if xs == nil {
		xs = []*entity.Tenant{}
	}
	pages := (int(total) + p.PageSize - 1) / p.PageSize
	RespondWithMeta(c, xs, &MetaResponse{
		Page:       p.Page,
		PageSize:   p.PageSize,
		TotalItems: total,
		TotalPages: pages,
		HasNext:    p.Page < pages,
		HasPrev:    p.Page > 1,
	})
}

// Get godoc
// @Summary      Get a tenant for platform super_admin
// @Tags         admin-tenants
// @Security     BearerAuth
// @Produce      json
// @Param        id path string true "Tenant UUID"
// @Success      200 {object} Response{data=entity.Tenant}
// @Failure      401,403,404,500 {object} Response
// @Router       /admin/tenants/{id} [get]
func (h *AdminTenantHandler) Get(c *gin.Context) {
	x, err := h.svc.GetPlatform(c.Request.Context(), c.Param("id"))
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, x)
}

// Update godoc
// @Summary      Update, suspend or reactivate a tenant as platform super_admin
// @Description  Omitted fields stay unchanged. Settings replace the entire map. Slug, plan and limits are forbidden.
// @Tags         admin-tenants
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id path string true "Tenant UUID"
// @Param        request body UpdateAdminTenantRequest true "Partial update"
// @Success      200 {object} Response{data=entity.Tenant}
// @Failure      400,401,403,404,500 {object} Response
// @Router       /admin/tenants/{id} [put]
func (h *AdminTenantHandler) Update(c *gin.Context) {
	in, _, ok := adminTenantBody(c, false)
	if !ok {
		return
	}
	x, err := h.svc.UpdatePlatform(c.Request.Context(), c.Param("id"), in)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, x)
}
