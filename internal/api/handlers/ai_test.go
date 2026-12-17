package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAIProvider is a minimal service.AIProvider used to observe what the
// handler forwards to the provider (e.g. the capped max_tokens).
type fakeAIProvider struct {
	name    entity.AIProviderType
	models  []string
	lastReq *service.CompletionRequest
}

func (f *fakeAIProvider) Name() entity.AIProviderType { return f.name }
func (f *fakeAIProvider) Models() []string            { return f.models }
func (f *fakeAIProvider) DefaultModel() string        { return "" }
func (f *fakeAIProvider) IsAvailable() bool            { return true }

func (f *fakeAIProvider) Complete(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	f.lastReq = req
	return &service.CompletionResponse{Content: "ok", Model: req.Model}, nil
}

func (f *fakeAIProvider) Embed(context.Context, *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	return &service.EmbeddingResponse{}, nil
}

func (f *fakeAIProvider) ClassifyIntent(context.Context, *service.IntentClassificationRequest) (*entity.IntentResult, error) {
	return &entity.IntentResult{}, nil
}

func (f *fakeAIProvider) AnalyzeSentiment(context.Context, *service.SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return &entity.SentimentResult{}, nil
}

func newAITestHandler(provider *fakeAIProvider) *AIHandler {
	factory := service.NewAIProviderFactory()
	if provider != nil {
		factory.Register(provider)
	}
	return &AIHandler{aiFactory: factory}
}

func doComplete(h *AIHandler, body CompletionRequest) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	raw, _ := json.Marshal(body)
	c.Request = httptest.NewRequest(http.MethodPost, "/ai/complete", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	h.Complete(c)
	return w
}

func TestComplete_CapsMaxTokens(t *testing.T) {
	provider := &fakeAIProvider{name: entity.AIProviderOpenAI, models: []string{"gpt-4"}}
	h := newAITestHandler(provider)

	w := doComplete(h, CompletionRequest{
		Provider:  string(entity.AIProviderOpenAI),
		Model:     "gpt-4",
		Messages:  []MessageRequest{{Role: "user", Content: "hi"}},
		MaxTokens: 1_000_000, // absurd
	})

	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, provider.lastReq)
	assert.Equal(t, maxCompletionTokens, provider.lastReq.MaxTokens, "max_tokens must be capped")
}

func TestComplete_RejectsDisallowedProvider(t *testing.T) {
	h := newAITestHandler(&fakeAIProvider{name: entity.AIProviderOpenAI, models: []string{"gpt-4"}})

	w := doComplete(h, CompletionRequest{
		Provider: "evil-provider",
		Model:    "gpt-4",
		Messages: []MessageRequest{{Role: "user", Content: "hi"}},
	})

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestComplete_RejectsUnknownModel(t *testing.T) {
	h := newAITestHandler(&fakeAIProvider{name: entity.AIProviderOpenAI, models: []string{"gpt-4"}})

	w := doComplete(h, CompletionRequest{
		Provider: string(entity.AIProviderOpenAI),
		Model:    "gpt-99-superleak",
		Messages: []MessageRequest{{Role: "user", Content: "hi"}},
	})

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestComplete_AllowsValidRequest(t *testing.T) {
	provider := &fakeAIProvider{name: entity.AIProviderOpenAI, models: []string{"gpt-4"}}
	h := newAITestHandler(provider)

	w := doComplete(h, CompletionRequest{
		Provider:  string(entity.AIProviderOpenAI),
		Model:     "gpt-4",
		Messages:  []MessageRequest{{Role: "user", Content: "hi"}},
		MaxTokens: 512,
	})

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 512, provider.lastReq.MaxTokens)
}

// TestAllowedProviders_IncludesDedicatedProviders pins that the three
// dedicated providers are callable via /ai/complete (spec §6).
func TestAllowedProviders_IncludesDedicatedProviders(t *testing.T) {
	for _, p := range []entity.AIProviderType{
		entity.AIProviderOpenRouter,
		entity.AIProviderOpenCodeGo,
		entity.AIProviderOpenCodeZen,
	} {
		assert.True(t, allowedProviders[string(p)], "provider %q must be allowed", p)
	}
}

// TestComplete_DedicatedProviders_ModelMatrix covers each dedicated provider
// against the three model-authorization scenarios: valid model, unknown model
// and empty catalog (fail-closed for the dedicated providers).
func TestComplete_DedicatedProviders_ModelMatrix(t *testing.T) {
	for _, p := range []entity.AIProviderType{
		entity.AIProviderOpenRouter,
		entity.AIProviderOpenCodeGo,
		entity.AIProviderOpenCodeZen,
	} {
		t.Run(string(p)+"/valid_model", func(t *testing.T) {
			provider := &fakeAIProvider{name: p, models: []string{"m-1"}}
			h := newAITestHandler(provider)

			w := doComplete(h, CompletionRequest{
				Provider: string(p),
				Model:    "m-1",
				Messages: []MessageRequest{{Role: "user", Content: "hi"}},
			})

			require.Equal(t, http.StatusOK, w.Code)
			require.NotNil(t, provider.lastReq)
			assert.Equal(t, "m-1", provider.lastReq.Model)
		})

		t.Run(string(p)+"/unknown_model", func(t *testing.T) {
			provider := &fakeAIProvider{name: p, models: []string{"m-1"}}
			h := newAITestHandler(provider)

			w := doComplete(h, CompletionRequest{
				Provider: string(p),
				Model:    "m-desconhecido",
				Messages: []MessageRequest{{Role: "user", Content: "hi"}},
			})

			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), "Model not allowed")
		})

		t.Run(string(p)+"/empty_catalog", func(t *testing.T) {
			provider := &fakeAIProvider{name: p, models: []string{}}
			h := newAITestHandler(provider)

			w := doComplete(h, CompletionRequest{
				Provider: string(p),
				Model:    "m-1",
				Messages: []MessageRequest{{Role: "user", Content: "hi"}},
			})

			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), "Model not allowed")
		})
	}
}

// TestComplete_OllamaEmptyCatalogStillAllowed pins the legacy escape hatch:
// an empty Models() list skips the model check for Ollama (criterion 9).
func TestComplete_OllamaEmptyCatalogStillAllowed(t *testing.T) {
	provider := &fakeAIProvider{name: entity.AIProviderOllama, models: []string{}}
	h := newAITestHandler(provider)

	w := doComplete(h, CompletionRequest{
		Provider: string(entity.AIProviderOllama),
		Model:    "llama3",
		Messages: []MessageRequest{{Role: "user", Content: "hi"}},
	})

	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, provider.lastReq)
	assert.Equal(t, "llama3", provider.lastReq.Model)
}

// TestGetModels_RespondsForDedicatedProvider pins the existing contract of
// GET /ai/providers/:provider/models for the three dedicated providers: a 200
// whose body carries the provider name and its models (spec §Testes). This is
// a regression pin — no production code changes.
func TestGetModels_RespondsForDedicatedProvider(t *testing.T) {
	for _, p := range []entity.AIProviderType{
		entity.AIProviderOpenRouter,
		entity.AIProviderOpenCodeGo,
		entity.AIProviderOpenCodeZen,
	} {
		t.Run(string(p), func(t *testing.T) {
			provider := &fakeAIProvider{name: p, models: []string{"m-1"}}
			h := newAITestHandler(provider)

			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Params = gin.Params{{Key: "provider", Value: string(p)}}

			h.GetModels(c)

			require.Equal(t, http.StatusOK, w.Code)

			var resp struct {
				Success bool `json:"success"`
				Data    struct {
					Provider string   `json:"provider"`
					Models   []string `json:"models"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

			assert.True(t, resp.Success)
			assert.Equal(t, string(p), resp.Data.Provider)
			assert.Equal(t, []string{"m-1"}, resp.Data.Models)
		})
	}
}
