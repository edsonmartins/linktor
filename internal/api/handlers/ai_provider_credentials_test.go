package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Credential fixtures. None of these values may ever appear in a response.
const (
	fixturePlainToken   = "sk-fixture-plain-openai-token"
	fixtureCipherToken  = "enc:v1:Zml4dHVyZWNpcGhlci10b2tlbg=="
	fixtureEnvToken     = "sk-fixture-env-anthropic-token"
	fixtureStoredOpenAI = "sk-fixture-stored-openai-token"
	fixtureNewToken     = "sk-fixture-new-token"
)

// credentialStoreSpy is an in-memory service.GlobalCredentialStore that counts
// Set/Delete calls and records the last Set arguments.
type credentialStoreSpy struct {
	mu          sync.Mutex
	creds       map[entity.AIProviderType]service.GlobalCredential
	setCalls    int
	setProvider entity.AIProviderType
	setToken    string
	setBy       string
	deleteCalls int
}

func newCredentialStoreSpy() *credentialStoreSpy {
	return &credentialStoreSpy{creds: make(map[entity.AIProviderType]service.GlobalCredential)}
}

func (s *credentialStoreSpy) GetGlobalCredential(_ context.Context, provider entity.AIProviderType) (service.GlobalCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creds[provider], nil
}

func (s *credentialStoreSpy) SetGlobalCredential(_ context.Context, provider entity.AIProviderType, token, updatedBy string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setCalls++
	s.setProvider = provider
	s.setToken = token
	s.setBy = updatedBy
	s.creds[provider] = service.GlobalCredential{Provider: provider, Token: token, HasStored: true, UpdatedBy: updatedBy}
	return nil
}

func (s *credentialStoreSpy) DeleteGlobalCredential(_ context.Context, provider entity.AIProviderType) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteCalls++
	delete(s.creds, provider)
	return nil
}

// put injects a credential row directly (e.g. an undecryptable stored row).
func (s *credentialStoreSpy) put(cred service.GlobalCredential) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creds[cred.Provider] = cred
}

// stubAIProvider is the minimal service.AIProvider returned by the builder spy.
type stubAIProvider struct{ name entity.AIProviderType }

func (p stubAIProvider) Name() entity.AIProviderType { return p.name }
func (p stubAIProvider) Models() []string            { return []string{"model-1"} }
func (p stubAIProvider) DefaultModel() string        { return "model-1" }
func (p stubAIProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return nil, nil
}
func (p stubAIProvider) Embed(context.Context, *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	return nil, nil
}
func (p stubAIProvider) ClassifyIntent(context.Context, *service.IntentClassificationRequest) (*entity.IntentResult, error) {
	return nil, nil
}
func (p stubAIProvider) AnalyzeSentiment(context.Context, *service.SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return nil, nil
}
func (p stubAIProvider) IsAvailable() bool { return true }

// builderSpy counts how many times the factory builds the provider: a rebuild
// after a credential change proves InvalidateProvider dropped the cached
// instance.
type builderSpy struct {
	mu    sync.Mutex
	calls int
	name  entity.AIProviderType
}

func (b *builderSpy) build(_ service.ProviderBuildInput) service.AIProvider {
	b.mu.Lock()
	b.calls++
	b.mu.Unlock()
	return stubAIProvider{name: b.name}
}

// providerStatusItem mirrors the wire shape of one status item (decision 7):
// credential state only, never the token.
type providerStatusItem struct {
	Name             string `json:"name"`
	Label            string `json:"label"`
	CredentialPolicy string `json:"credential_policy"`
	GlobalCredential bool   `json:"global_credential"`
	Configured       bool   `json:"configured"`
	Source           string `json:"source"`
	HasStoredToken   bool   `json:"has_stored_token"`
}

type credentialListEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Providers []providerStatusItem `json:"providers"`
	} `json:"data"`
}

type credentialStatusEnvelope struct {
	Success bool               `json:"success"`
	Data    providerStatusItem `json:"data"`
}

func newCredentialHandlerRouter() (*gin.Engine, *credentialStoreSpy, *captureAuditRepo, *service.AIProviderFactory) {
	gin.SetMode(gin.TestMode)
	store := newCredentialStoreSpy()
	factory := service.NewAIProviderFactory()
	factory.SetCredentialStore(store)
	auditRepo := &captureAuditRepo{}
	h := NewAIProviderCredentialHandler(factory, store, service.NewAuditService(auditRepo))

	router := gin.New()
	group := router.Group("/settings/ai-providers")
	group.Use(func(c *gin.Context) {
		c.Set(middleware.TenantIDKey, "tenant1")
		c.Set(middleware.UserIDKey, "user1")
		c.Set(middleware.UserEmailKey, "admin@example.com")
	})
	group.GET("", h.List)
	group.PUT("/:provider/token", h.SetToken)
	group.DELETE("/:provider/token", h.DeleteToken)
	return router, store, auditRepo, factory
}

func doCredentialRequest(router *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reader = bytes.NewReader(raw)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	return w
}

func TestAIProviderCredentialHandler_List_SevenProvidersNoToken(t *testing.T) {
	router, store, _, factory := newCredentialHandlerRouter()
	store.put(service.GlobalCredential{Provider: entity.AIProviderOpenAI, Token: fixturePlainToken, HasStored: true})
	store.put(service.GlobalCredential{Provider: entity.AIProviderAnthropic, Token: fixtureCipherToken, HasStored: true})
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenRouter: fixtureEnvToken})

	w := doCredentialRequest(router, http.MethodGet, "/settings/ai-providers", nil)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var envelope credentialListEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	require.Len(t, envelope.Data.Providers, 7)

	names := make([]string, 0, len(envelope.Data.Providers))
	for _, item := range envelope.Data.Providers {
		names = append(names, item.Name)
	}
	assert.Equal(t, []string{"openai", "anthropic", "openrouter", "opencode-go", "opencode-zen", "ollama", "custom"}, names)

	for _, secret := range []string{fixturePlainToken, fixtureCipherToken, fixtureEnvToken} {
		assert.NotContains(t, w.Body.String(), secret, "responses must never contain tokens, even masked")
	}

	custom := envelope.Data.Providers[6]
	assert.False(t, custom.GlobalCredential)
	assert.Equal(t, "none", custom.Source)
	assert.False(t, custom.HasStoredToken)
}

func TestAIProviderCredentialHandler_List_Sources(t *testing.T) {
	router, store, _, factory := newCredentialHandlerRouter()
	store.put(service.GlobalCredential{Provider: entity.AIProviderOpenAI, Token: fixtureStoredOpenAI, HasStored: true})
	store.put(service.GlobalCredential{Provider: entity.AIProviderOpenCodeGo, HasStored: true, Unavailable: true})
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderAnthropic: fixtureEnvToken})

	w := doCredentialRequest(router, http.MethodGet, "/settings/ai-providers", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var envelope credentialListEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	byName := make(map[string]providerStatusItem, len(envelope.Data.Providers))
	for _, item := range envelope.Data.Providers {
		byName[item.Name] = item
	}

	stored := byName["openai"]
	assert.Equal(t, "ui", stored.Source)
	assert.True(t, stored.Configured)
	assert.True(t, stored.HasStoredToken)

	env := byName["anthropic"]
	assert.Equal(t, "env", env.Source)
	assert.True(t, env.Configured)
	assert.False(t, env.HasStoredToken)

	none := byName["openrouter"]
	assert.Equal(t, "none", none.Source)
	assert.False(t, none.Configured)
	assert.False(t, none.HasStoredToken)

	unavailable := byName["opencode-go"]
	assert.False(t, unavailable.Configured)
	assert.True(t, unavailable.HasStoredToken)
}

func TestAIProviderCredentialHandler_SetToken_RejectsCustomUnknownBlank(t *testing.T) {
	router, store, _, _ := newCredentialHandlerRouter()

	cases := []struct{ name, provider, token string }{
		{"custom", "custom", "sk-anything"},
		{"unknown", "not-a-provider", "sk-anything"},
		{"empty", "openai", ""},
		{"blank", "openai", "   "},
	}
	for _, tc := range cases {
		w := doCredentialRequest(router, http.MethodPut, "/settings/ai-providers/"+tc.provider+"/token", map[string]string{"token": tc.token})
		assert.Equal(t, http.StatusBadRequest, w.Code, tc.name)
	}
	assert.Zero(t, store.setCalls, "no rejected request may reach the store")
}

func TestAIProviderCredentialHandler_SetToken_StoredAuditedWithoutToken(t *testing.T) {
	router, store, audit, _ := newCredentialHandlerRouter()

	w := doCredentialRequest(router, http.MethodPut, "/settings/ai-providers/openai/token", map[string]string{"token": fixtureNewToken})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), fixtureNewToken)

	var envelope credentialStatusEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	assert.Equal(t, "openai", envelope.Data.Name)
	assert.Equal(t, "ui", envelope.Data.Source)
	assert.True(t, envelope.Data.Configured)
	assert.True(t, envelope.Data.HasStoredToken)

	assert.Equal(t, 1, store.setCalls)
	assert.Equal(t, entity.AIProviderOpenAI, store.setProvider)
	assert.Equal(t, fixtureNewToken, store.setToken)
	assert.Equal(t, "admin@example.com", store.setBy)

	require.Len(t, audit.logs, 1)
	log := audit.logs[0]
	assert.Equal(t, "ai_provider_credential.set", log.Action)
	assert.Equal(t, "ai_provider_credential", log.ResourceType)
	assert.Equal(t, "openai", log.ResourceID)
	assert.Equal(t, map[string]interface{}{"provider": "openai"}, log.Changes)
	assert.NotContains(t, fmt.Sprintf("%v", log.Changes), fixtureNewToken)
}

func TestAIProviderCredentialHandler_DeleteToken_IdempotentAndEnvFallback(t *testing.T) {
	router, store, audit, factory := newCredentialHandlerRouter()

	// DELETE without a stored row is idempotent and reports the current status.
	w := doCredentialRequest(router, http.MethodDelete, "/settings/ai-providers/openai/token", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var envelope credentialStatusEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	assert.Equal(t, "none", envelope.Data.Source)
	assert.Equal(t, 1, store.deleteCalls)

	// With env present, deleting the stored row falls back to source "env". The
	// env token equals the stored one on purpose: the post-DELETE resolution
	// yields the same credential fingerprint as the cached instance, so the
	// rebuild asserted below can only happen if the handler invalidated the
	// cache — without InvalidateProvider the second Get is a cache hit.
	spy := &builderSpy{name: entity.AIProviderOpenAI}
	factory.RegisterBuilder(entity.AIProviderOpenAI, spy.build)
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: fixtureStoredOpenAI})
	store.put(service.GlobalCredential{Provider: entity.AIProviderOpenAI, Token: fixtureStoredOpenAI, HasStored: true})

	_, err := factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	_, err = factory.Get(entity.AIProviderOpenAI) // cached: no rebuild
	require.NoError(t, err)
	require.Equal(t, 1, spy.calls)

	w = doCredentialRequest(router, http.MethodDelete, "/settings/ai-providers/openai/token", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var after credentialStatusEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &after))
	assert.Equal(t, "env", after.Data.Source)
	assert.True(t, after.Data.Configured)
	assert.False(t, after.Data.HasStoredToken)

	_, err = factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	assert.Equal(t, 2, spy.calls, "InvalidateProvider must drop the cached instance")

	require.Len(t, audit.logs, 2)
	assert.Equal(t, "ai_provider_credential.delete", audit.logs[0].Action)
	assert.Equal(t, "ai_provider_credential.delete", audit.logs[1].Action)
	assert.Equal(t, map[string]interface{}{"provider": "openai"}, audit.logs[1].Changes)
}
