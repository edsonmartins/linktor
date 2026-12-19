package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validateSpy is the factory builder used by the validate endpoint tests: it
// records the credential of the last build and counts ListModels calls. The
// returned provider implements service.ModelLister with a fixed list.
type validateSpy struct {
	mu         sync.Mutex
	name       entity.AIProviderType
	credential string
	listCalls  atomic.Int32
}

func (s *validateSpy) build(in service.ProviderBuildInput) service.AIProvider {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credential = in.Credential
	return &validateSpyProvider{stubAIProvider: stubAIProvider{name: s.name}, spy: s}
}

func (s *validateSpy) lastCredential() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.credential
}

type validateSpyProvider struct {
	stubAIProvider
	spy *validateSpy
}

func (p *validateSpyProvider) ListModels(context.Context) ([]string, error) {
	p.spy.listCalls.Add(1)
	return []string{"modelo-1", "modelo-2"}, nil
}

// newValidateTest wires an AIHandler to a real factory (credential store spy +
// builder spy registered for openai and ollama) and a bot service over an
// in-memory repository. The egress policy allows loopback so custom tests can
// hit httptest servers.
func newValidateTest(t *testing.T) (*AIHandler, *service.AIProviderFactory, *credentialStoreSpy, *validateSpy, *mockBotRepository) {
	t.Helper()
	botRepo := newMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	botService := service.NewBotService(botRepo, channelRepo, contextRepo, contextService,
		service.NewAIProviderFactory(), service.NewFlowEngineService(newMockFlowRepository(), contextRepo))

	store := newCredentialStoreSpy()
	factory := service.NewAIProviderFactory()
	factory.SetCredentialStore(store)
	spy := &validateSpy{name: entity.AIProviderOpenAI}
	factory.RegisterBuilder(entity.AIProviderOpenAI, spy.build)
	factory.RegisterBuilder(entity.AIProviderOllama, spy.build)

	h := NewAIHandler(factory, nil, nil, nil, nil, botService, egress.Policy{AllowLocal: true})
	return h, factory, store, spy, botRepo
}

func callValidate(t *testing.T, h *AIHandler, provider string, req ValidateProviderModelsRequest) *httptest.ResponseRecorder {
	t.Helper()
	w, c := newTestContext(http.MethodPost, "/ai/providers/"+provider+"/validate", req)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "provider", Value: provider}}
	h.ValidateProviderModels(c)
	return w
}

func TestValidateProviderModels_UsesTypedKey(t *testing.T) {
	h, _, store, spy, _ := newValidateTest(t)

	w := callValidate(t, h, "openai", ValidateProviderModelsRequest{APIKey: "sk-typed-openai-key"})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "sk-typed-openai-key", spy.lastCredential())
	assert.Equal(t, int32(1), spy.listCalls.Load())
	assert.Zero(t, store.setCalls, "validate must never persist the typed key")
}

func TestValidateProviderModels_Precedence(t *testing.T) {
	const (
		storedBotToken = "sk-bot-override-token"
		globalToken    = "sk-global-stored-token"
		envToken       = "sk-env-openai-token"
		typedToken     = "sk-typed-openai-token"
	)

	withGlobalAndEnv := func(t *testing.T, factory *service.AIProviderFactory, store *credentialStoreSpy) {
		t.Helper()
		factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: envToken})
		store.put(service.GlobalCredential{Provider: entity.AIProviderOpenAI, Token: globalToken, HasStored: true})
	}

	t.Run("bot stored beats global and env", func(t *testing.T) {
		h, factory, store, spy, bots := newValidateTest(t)
		withGlobalAndEnv(t, factory, store)
		bots.Bots["bot-1"] = &entity.Bot{
			ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
			Config: entity.BotConfig{ProviderAPIKey: storedBotToken},
		}

		w := callValidate(t, h, "openai", ValidateProviderModelsRequest{BotID: "bot-1"})

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, storedBotToken, spy.lastCredential())
	})

	t.Run("global beats env", func(t *testing.T) {
		h, factory, store, spy, _ := newValidateTest(t)
		withGlobalAndEnv(t, factory, store)

		w := callValidate(t, h, "openai", ValidateProviderModelsRequest{})

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, globalToken, spy.lastCredential())
	})

	t.Run("env alone", func(t *testing.T) {
		h, factory, _, spy, _ := newValidateTest(t)
		factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: envToken})

		w := callValidate(t, h, "openai", ValidateProviderModelsRequest{})

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, envToken, spy.lastCredential())
	})

	t.Run("typed key beats everything", func(t *testing.T) {
		h, factory, store, spy, bots := newValidateTest(t)
		withGlobalAndEnv(t, factory, store)
		bots.Bots["bot-1"] = &entity.Bot{
			ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
			Config: entity.BotConfig{ProviderAPIKey: storedBotToken},
		}

		w := callValidate(t, h, "openai", ValidateProviderModelsRequest{APIKey: typedToken, BotID: "bot-1"})

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, typedToken, spy.lastCredential())
	})
}

func TestValidateProviderModels_RequiredWithoutCredential400NoUpstream(t *testing.T) {
	h, _, _, spy, _ := newValidateTest(t)

	// No store rows and no env credentials: openai is a required provider.
	w := callValidate(t, h, "openai", ValidateProviderModelsRequest{})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "AI provider openai requires an API token")
	assert.Zero(t, spy.listCalls.Load(), "required provider without credential must not reach upstream")
}

func TestValidateProviderModels_OptionalWithoutTokenCallsUpstream(t *testing.T) {
	h, _, _, spy, _ := newValidateTest(t)

	w := callValidate(t, h, "ollama", ValidateProviderModelsRequest{})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "", spy.lastCredential(), "optional provider lists without a token")
	assert.Equal(t, int32(1), spy.listCalls.Load())
}

func TestValidateProviderModels_BotIDOtherTenant404NoUpstream(t *testing.T) {
	h, _, _, spy, bots := newValidateTest(t)
	bots.Bots["bot-other"] = &entity.Bot{
		ID: "bot-other", TenantID: "tenant-2", Provider: entity.AIProviderOpenAI,
		Config: entity.BotConfig{ProviderAPIKey: "sk-other-tenant-token"},
	}

	w := callValidate(t, h, "openai", ValidateProviderModelsRequest{BotID: "bot-other"})

	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Zero(t, spy.listCalls.Load(), "another tenant's bot must not trigger a listing")
	assert.NotContains(t, w.Body.String(), "sk-other-tenant-token")
}

func TestValidateProviderModels_BotIDDifferentProviderIgnoresStoredToken(t *testing.T) {
	h, factory, _, spy, bots := newValidateTest(t)
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-env-openai"})
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderAnthropic,
		Config: entity.BotConfig{ProviderAPIKey: "sk-anthropic-bot-token"},
	}

	w := callValidate(t, h, "openai", ValidateProviderModelsRequest{BotID: "bot-1"})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "sk-env-openai", spy.lastCredential(), "a bot of another provider must not contribute its stored token")
	assert.NotContains(t, w.Body.String(), "sk-anthropic-bot-token")
}

func TestValidateProviderModels_BotStoredUnavailable400(t *testing.T) {
	h, _, _, spy, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
		Config: entity.BotConfig{ProviderAPIKeyUnavailable: true},
	}

	w := callValidate(t, h, "openai", ValidateProviderModelsRequest{BotID: "bot-1"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "stored provider_api_key is unavailable; provide a new api_key")
	assert.Zero(t, spy.listCalls.Load())
}

func TestValidateProviderModels_BotIDAPIKeyRequiresBotsRead(t *testing.T) {
	t.Run("non-custom branch", func(t *testing.T) {
		h, _, _, spy, bots := newValidateTest(t)
		bots.Bots["bot-1"] = &entity.Bot{
			ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
			Config: entity.BotConfig{ProviderAPIKey: "sk-stored-openai"},
		}

		w, c := newTestContext(http.MethodPost, "/ai/providers/openai/validate", ValidateProviderModelsRequest{BotID: "bot-1"})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "provider", Value: "openai"}}
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse})
		h.ValidateProviderModels(c)

		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Zero(t, spy.listCalls.Load())
	})

	t.Run("custom branch", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		}))
		defer srv.Close()

		h, _, _, _, bots := newValidateTest(t)
		bots.Bots["bot-1"] = &entity.Bot{
			ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
			Config: entity.BotConfig{CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom"},
		}

		w, c := newTestContext(http.MethodPost, "/ai/providers/custom/validate", ValidateProviderModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "provider", Value: "custom"}}
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse})
		h.ValidateProviderModels(c)

		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Zero(t, hits.Load())
	})
}

func TestValidateProviderModels_MutuallyExclusive(t *testing.T) {
	h, _, _, _, _ := newValidateTest(t)

	cases := []struct {
		name     string
		provider string
		req      ValidateProviderModelsRequest
	}{
		{"api_key + tokenless", "openai", ValidateProviderModelsRequest{APIKey: "sk-typed-openai-key", Tokenless: true}},
		{"tokenless on non-custom", "openai", ValidateProviderModelsRequest{Tokenless: true}},
		{"base_url on non-custom", "openai", ValidateProviderModelsRequest{BaseURL: "https://api.exemplo.com/v1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := callValidate(t, h, tc.provider, tc.req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}

func TestValidate_CustomSameDestinationRule(t *testing.T) {
	var hits atomic.Int32
	var mu sync.Mutex
	var getAuth, probeAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			mu.Lock()
			getAuth = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			mu.Lock()
			probeAuth = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":""}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{CustomBaseURL: srv.URL + "/v1", CustomAPIKey: "sk-stored-custom-key"},
	}

	// Same destination after normalization uses the stored token for BOTH the
	// model listing (GET /v1/models) and the probe (POST /v1/chat/completions,
	// the legacy style of a bot saved without api_style).
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL + "/v1/", BotID: "bot-1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mu.Lock()
	assert.Equal(t, "Bearer sk-stored-custom-key", getAuth)
	assert.Equal(t, "Bearer sk-stored-custom-key", probeAuth)
	mu.Unlock()
	require.Equal(t, int32(2), hits.Load(), "GET /models + probe")

	// A different destination without api_key/tokenless is rejected with no call.
	w = callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL + "/v2", BotID: "bot-1"})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "base_url differs from the bot's configured endpoint")
	assert.Equal(t, int32(2), hits.Load(), "rejected destination must not trigger an upstream call")
}

func TestValidate_UnknownProvider400(t *testing.T) {
	h, _, _, spy, _ := newValidateTest(t)

	w := callValidate(t, h, "mystery", ValidateProviderModelsRequest{})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "unknown provider: mystery")
	assert.Zero(t, spy.listCalls.Load())
}

func TestValidate_NoPersistence(t *testing.T) {
	h, factory, store, _, bots := newValidateTest(t)
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-env-openai"})
	store.put(service.GlobalCredential{Provider: entity.AIProviderOpenAI, Token: "sk-global-openai", HasStored: true})
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
		Config: entity.BotConfig{ProviderAPIKey: "sk-bot-override"},
	}

	// Every credential source flows through the endpoint at least once.
	require.Equal(t, http.StatusOK, callValidate(t, h, "openai", ValidateProviderModelsRequest{APIKey: "sk-typed-key-12345"}).Code)
	require.Equal(t, http.StatusOK, callValidate(t, h, "openai", ValidateProviderModelsRequest{BotID: "bot-1"}).Code)
	require.Equal(t, http.StatusOK, callValidate(t, h, "openai", ValidateProviderModelsRequest{}).Code)

	assert.Zero(t, store.setCalls, "validate must never write the global credential store")
	assert.Zero(t, store.deleteCalls)
	assert.Equal(t, "sk-bot-override", bots.Bots["bot-1"].Config.ProviderAPIKey, "validate must never rewrite the bot")
}

func TestValidate_ResponseShape(t *testing.T) {
	const typedToken = "sk-response-shape-secret-key"
	h, _, _, _, _ := newValidateTest(t)

	w := callValidate(t, h, "openai", ValidateProviderModelsRequest{APIKey: typedToken})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Provider string   `json:"provider"`
			Models   []string `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, "openai", resp.Data.Provider)
	assert.Equal(t, []string{"modelo-1", "modelo-2"}, resp.Data.Models)
	assert.NotContains(t, w.Body.String(), typedToken)
}
