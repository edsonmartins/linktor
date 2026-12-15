package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCustomModelsTest(t *testing.T) (*BotHandler, *mockBotRepository) {
	t.Helper()
	handler, botRepo, _ := setupBotTest(t)
	handler.egressPolicy = egress.Policy{AllowLocal: true}
	return handler, botRepo
}

func decodeCustomModels(t *testing.T, body []byte) []customModel {
	t.Helper()
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Models []customModel `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	require.True(t, resp.Success)
	return resp.Data.Models
}

func TestBotHandler_CustomModels_Success(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"},{"id":"modelo-2"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  "sk-test",
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/models", gotPath)
	assert.Equal(t, "Bearer sk-test", gotAuth)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 2)
	assert.Equal(t, "modelo-1", models[0].ID)
	assert.Equal(t, "modelo-2", models[1].ID)
}

func TestBotHandler_CustomModels_NoTokenSendsNoAuthHeader(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/v1/models", gotPath)
	assert.Empty(t, gotAuth)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.NotNil(t, models)
	assert.Empty(t, models)
}

func TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + secret + `"}}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, "custom endpoint returned an unexpected response", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
	assert.NotContains(t, w.Body.String(), "401")
	assert.NotContains(t, w.Body.String(), "bad key")
}

func TestBotHandler_CustomModels_FiltersTokenFromModelIDs(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"` + secret + `-model"},{"id":"modelo-1"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), secret)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 1)
	assert.Equal(t, "modelo-1", models[0].ID)
}

func TestBotHandler_CustomModels_InvalidURL(t *testing.T) {
	handler, _ := setupCustomModelsTest(t)
	invalid := []string{
		"not-a-url",
		"ftp://api.exemplo.com",
		"",
		"https://user:pass@api.exemplo.com/v1",
		"https://api.exemplo.com/v1?x=1",
		"https://api.exemplo.com/v1#frag",
	}
	for _, baseURL := range invalid {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{BaseURL: baseURL})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, "base_url %q should be rejected", baseURL)
	}
}

func TestBotHandler_CustomModels_BotIDUsesStoredTokenOnlyForSameDestination(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1",
			CustomAPIKey:  "sk-stored",
		},
	}

	// Same destination after normalization (trailing slash) uses the stored key.
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Bearer sk-stored", gotAuth)

	// A different destination without new credential is rejected without any call.
	var altHits atomic.Int32
	alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		altHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer alt.Close()
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: alt.URL + "/v1",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-stored")
	assert.Zero(t, altHits.Load())

	// Explicit tokenless on another destination sends no Authorization header.
	var otherAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m2"}]}`))
	}))
	defer other.Close()
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   other.URL + "/v1",
		BotID:     "bot-1",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, otherAuth)
}

func TestBotHandler_CustomModels_BotIDRequiresBotsScope(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL,
			CustomAPIKey:  "sk-stored",
		},
	}

	t.Run("ai:use alone is refused", func(t *testing.T) {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse})
		handler.CustomModels(c)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Zero(t, hits)
	})

	t.Run("bots:read allows stored token", func(t *testing.T) {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse, middleware.ScopeBotsRead})
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, 1, hits)
	})
}

func TestBotHandler_CustomModels_TokenlessAndAPIKeyConflict(t *testing.T) {
	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   "https://api.exemplo.com/v1",
		APIKey:    "sk-test",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestBotHandler_Create_CustomRedactsToken(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	body := CreateBotRequest{
		Name:             "Custom Bot",
		Type:             "ai",
		Provider:         "custom",
		Model:            "modelo-1",
		CustomModelAlias: "meu endpoint",
		CustomBaseURL:    "https://api.exemplo.com/v1/",
		CustomAPIKey:     "sk-super-secret",
	}

	w, c := newTestContext(http.MethodPost, "/bots", body)
	c.Set("tenant_id", "tenant-1")

	handler.Create(c)

	require.Equal(t, http.StatusCreated, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-super-secret")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)

	// The stored bot keeps the real token (redaction happens at serialization)
	// and the base URL is normalized.
	var stored *entity.Bot
	for _, b := range botRepo.Bots {
		stored = b
	}
	require.NotNil(t, stored)
	assert.Equal(t, "sk-super-secret", stored.Config.CustomAPIKey)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
}
