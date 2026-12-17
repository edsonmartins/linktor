package handlers

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
)

// AIProviderCredentialHandler manages deployment-level AI provider credentials
// (GET/PUT/DELETE /settings/ai-providers). Responses carry credential state
// only: the token is never returned, not even masked.
type AIProviderCredentialHandler struct {
	factory *service.AIProviderFactory
	creds   service.GlobalCredentialStore
	audit   *service.AuditService
}

// NewAIProviderCredentialHandler creates a new AIProviderCredentialHandler.
func NewAIProviderCredentialHandler(factory *service.AIProviderFactory, creds service.GlobalCredentialStore, audit *service.AuditService) *AIProviderCredentialHandler {
	return &AIProviderCredentialHandler{factory: factory, creds: creds, audit: audit}
}

// aiProviderCredentialStatus is the credential state of one provider — the
// fields decision 7 allows, never the token itself.
type aiProviderCredentialStatus struct {
	Name             entity.AIProviderType    `json:"name"`
	Label            string                   `json:"label"`
	CredentialPolicy service.CredentialPolicy `json:"credential_policy"`
	GlobalCredential bool                     `json:"global_credential"`
	Configured       bool                     `json:"configured"`
	Source           service.CredentialSource `json:"source"`
	HasStoredToken   bool                     `json:"has_stored_token"`
}

// List returns the credential status of every registered provider, in registry
// order. State comes from the factory (credential store + env snapshot only);
// provider instances are never built here, because building dedicated
// providers fetches their model catalog synchronously.
func (h *AIProviderCredentialHandler) List(c *gin.Context) {
	registry := service.AIProviderRegistry()
	items := make([]aiProviderCredentialStatus, 0, len(registry))
	for _, meta := range registry {
		items = append(items, h.statusFor(c.Request.Context(), meta))
	}
	RespondSuccess(c, gin.H{"providers": items})
}

// SetToken stores the deployment credential of a provider, invalidates the
// factory cache and audits the change without the token.
func (h *AIProviderCredentialHandler) SetToken(c *gin.Context) {
	var req struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	meta, ok := h.resolveGlobalProvider(c)
	if !ok {
		return
	}
	if strings.TrimSpace(req.Token) == "" {
		RespondValidationError(c, "Token is required", nil)
		return
	}

	ctx := c.Request.Context()
	provider := meta.Name
	actor := CurrentActor(c)
	if err := h.creds.SetGlobalCredential(ctx, provider, req.Token, actor.Email); err != nil {
		RespondError(c, err)
		return
	}
	h.factory.InvalidateProvider(provider)

	h.audit.Record(ctx, middleware.GetTenantID(c), actor, "ai_provider_credential.set", "ai_provider_credential", string(provider), map[string]interface{}{"provider": string(provider)})

	RespondSuccess(c, h.statusFor(ctx, meta))
}

// DeleteToken removes the deployment credential of a provider (idempotent),
// invalidates the factory cache and audits the change. The response carries
// the current status, so an env credential becomes visible again after the
// stored row is gone.
func (h *AIProviderCredentialHandler) DeleteToken(c *gin.Context) {
	meta, ok := h.resolveGlobalProvider(c)
	if !ok {
		return
	}

	ctx := c.Request.Context()
	provider := meta.Name
	if err := h.creds.DeleteGlobalCredential(ctx, provider); err != nil {
		RespondError(c, err)
		return
	}
	h.factory.InvalidateProvider(provider)

	h.audit.Record(ctx, middleware.GetTenantID(c), CurrentActor(c), "ai_provider_credential.delete", "ai_provider_credential", string(provider), map[string]interface{}{"provider": string(provider)})

	RespondSuccess(c, h.statusFor(ctx, meta))
}

// resolveGlobalProvider resolves the :provider param and rejects unknown
// providers and providers without a global credential (custom).
func (h *AIProviderCredentialHandler) resolveGlobalProvider(c *gin.Context) (service.ProviderMeta, bool) {
	name := entity.AIProviderType(c.Param("provider"))
	meta, ok := service.LookupProviderMeta(name)
	if !ok {
		RespondValidationError(c, "Unknown provider: "+string(name), nil)
		return service.ProviderMeta{}, false
	}
	if !meta.GlobalCredential {
		RespondValidationError(c, "Provider does not use a global credential: "+string(name), nil)
		return service.ProviderMeta{}, false
	}
	return meta, true
}

// statusFor resolves one provider's credential state without building the
// provider. custom has no global credential: fixed "none" status. Store or
// lookup failures degrade to an unconfigured status, mirroring the best-effort
// behavior of the factory listing.
func (h *AIProviderCredentialHandler) statusFor(ctx context.Context, meta service.ProviderMeta) aiProviderCredentialStatus {
	status := aiProviderCredentialStatus{
		Name:             meta.Name,
		Label:            meta.Label,
		CredentialPolicy: meta.CredentialPolicy,
		GlobalCredential: meta.GlobalCredential,
		Source:           service.CredentialSourceNone,
	}
	if meta.Name == entity.AIProviderCustom {
		return status
	}
	if source, configured, hasStoredToken, err := h.factory.ProviderCredentialStatus(ctx, meta.Name); err == nil {
		status.Source = source
		status.Configured = configured
		status.HasStoredToken = hasStoredToken
	}
	return status
}
