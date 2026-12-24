package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newOllamaTestServer(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/tags":
			json.NewEncoder(w).Encode(TagsResponse{
				Models: []ModelInfo{
					{Name: "llama3.1:8b", Size: 4000000000},
					{Name: "mistral:7b", Size: 3500000000},
				},
			})

		case "/chat":
			var req ChatRequest
			json.NewDecoder(r.Body).Decode(&req)
			json.NewEncoder(w).Encode(ChatResponse{
				Model:     req.Model,
				CreatedAt: "2024-01-01T00:00:00Z",
				Message: ChatMessage{
					Role:    "assistant",
					Content: "Test response from Ollama.",
				},
				Done:            true,
				TotalDuration:   300000000,
				PromptEvalCount: 12,
				EvalCount:       6,
			})

		case "/embeddings":
			json.NewEncoder(w).Encode(EmbeddingResponse{
				Embedding: []float64{0.1, 0.2, 0.3, 0.4, 0.5},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestNewProvider(t *testing.T) {
	server := newOllamaTestServer(t)
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		BaseURL: server.URL,
	})
	require.NotNil(t, p)
	assert.NotNil(t, p.client)
	assert.Equal(t, "llama3.1:8b", p.defaultModel)
	assert.Equal(t, "nomic-embed-text", p.embeddingModel)
}

func TestNewProvider_CustomModels(t *testing.T) {
	server := newOllamaTestServer(t)
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		BaseURL:        server.URL,
		DefaultModel:   "mistral:7b",
		EmbeddingModel: "mxbai-embed-large",
	})
	assert.Equal(t, "mistral:7b", p.defaultModel)
	assert.Equal(t, "mxbai-embed-large", p.embeddingModel)
}

func TestProvider_Name(t *testing.T) {
	server := newOllamaTestServer(t)
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	assert.Equal(t, entity.AIProviderOllama, p.Name())
}

func TestProvider_DefaultModel(t *testing.T) {
	server := newOllamaTestServer(t)
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	assert.Equal(t, "llama3.1:8b", p.DefaultModel())
}

func TestProvider_IsAvailable(t *testing.T) {
	t.Run("available when server responds at /api/tags", func(t *testing.T) {
		server := newOllamaTestServer(t)
		defer server.Close()

		p := NewProvider(&ProviderConfig{BaseURL: server.URL})
		// Wait for background availability check
		time.Sleep(200 * time.Millisecond)

		// IsAvailable calls RefreshAvailability which calls checkAvailability
		assert.True(t, p.IsAvailable())
	})

	t.Run("unavailable when server unreachable", func(t *testing.T) {
		p := NewProvider(&ProviderConfig{BaseURL: "http://127.0.0.1:1"})
		// IsAvailable refreshes and the unreachable server will fail
		assert.False(t, p.IsAvailable())
	})
}

func TestProvider_Models(t *testing.T) {
	server := newOllamaTestServer(t)
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	// Wait for background check to complete
	time.Sleep(200 * time.Millisecond)

	models := p.Models()
	assert.NotEmpty(t, models)
	// Should return models from the server
	assert.Contains(t, models, "llama3.1:8b")
	assert.Contains(t, models, "mistral:7b")
}

func TestProvider_Complete(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/tags":
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
		case "/chat":
			assert.Equal(t, "POST", r.Method)

			var req ChatRequest
			json.NewDecoder(r.Body).Decode(&req)
			assert.Equal(t, "llama3.1:8b", req.Model)
			assert.False(t, req.Stream)

			json.NewEncoder(w).Encode(ChatResponse{
				Model:     "llama3.1:8b",
				CreatedAt: "2024-01-01T00:00:00Z",
				Message: ChatMessage{
					Role:    "assistant",
					Content: "The answer is 42.",
				},
				Done:            true,
				TotalDuration:   400000000,
				PromptEvalCount: 15,
				EvalCount:       10,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{
			{Role: "user", Content: "What is the meaning of life?"},
		},
		MaxTokens:   100,
		Temperature: 0.5,
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "The answer is 42.", resp.Content)
	assert.Equal(t, "llama3.1:8b", resp.Model)
	assert.Equal(t, 25, resp.TokensUsed)
	assert.Equal(t, 15, resp.PromptTokens)
	assert.Equal(t, 10, resp.CompTokens)
	assert.Equal(t, "stop", resp.FinishReason)
	assert.Greater(t, resp.LatencyMs, int64(-1))
}

func TestProvider_Complete_MaxTokensDefaultAndOverride(t *testing.T) {
	cases := []struct {
		name      string
		maxTokens int
		want      int
	}{
		{name: "zero uses shared default", maxTokens: 0, want: 64000},
		{name: "positive override preserved", maxTokens: 512, want: 512},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captured := make(chan ChatRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/tags" {
					_ = json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
					return
				}
				var req ChatRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				captured <- req
				_ = json.NewEncoder(w).Encode(ChatResponse{
					Model:   req.Model,
					Message: ChatMessage{Role: "assistant", Content: "ok"},
					Done:    true,
				})
			}))
			defer server.Close()

			p := NewProvider(&ProviderConfig{BaseURL: server.URL})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:  []service.Message{{Role: "user", Content: "Hi"}},
				MaxTokens: tc.maxTokens,
			})
			require.NoError(t, err)

			got := <-captured
			require.NotNil(t, got.Options)
			assert.Equal(t, tc.want, got.Options.NumPredict)
		})
	}
}

func TestProvider_Complete_WithSystemPrompt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/tags" {
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}

		var req ChatRequest
		json.NewDecoder(r.Body).Decode(&req)

		// Verify system message is included
		require.NotEmpty(t, req.Messages)
		assert.Equal(t, "system", req.Messages[0].Role)
		assert.Equal(t, "Be concise.", req.Messages[0].Content)

		json.NewEncoder(w).Encode(ChatResponse{
			Model:   "llama3.1:8b",
			Message: ChatMessage{Role: "assistant", Content: "OK!"},
			Done:    true,
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages:     []service.Message{{Role: "user", Content: "Hi"}},
		SystemPrompt: "Be concise.",
	})

	require.NoError(t, err)
	assert.Equal(t, "OK!", resp.Content)
}

func TestProvider_Complete_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"model not loaded"}`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hello"}},
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ollama completion failed")
	assert.Contains(t, err.Error(), "API error (500)")
	assert.NotContains(t, err.Error(), "model not loaded")
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusInternalServerError, statusErr.HTTPStatus())
}

func TestProvider_Embed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/tags" {
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}

		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/embeddings", r.URL.Path)

		var req EmbeddingRequest
		json.NewDecoder(r.Body).Decode(&req)
		assert.Equal(t, "nomic-embed-text", req.Model)
		assert.Equal(t, "test embedding", req.Prompt)

		json.NewEncoder(w).Encode(EmbeddingResponse{
			Embedding: []float64{0.1, 0.2, 0.3},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{
		Text: "test embedding",
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Len(t, resp.Embedding, 3)
	assert.Equal(t, "nomic-embed-text", resp.Model)
	assert.Equal(t, 0, resp.TokensUsed) // Ollama doesn't report token usage for embeddings
}

func TestProvider_Embed_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"model not found"}`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{
		Text: "test",
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ollama embedding failed")
	assert.Contains(t, err.Error(), "API error (400)")
	assert.NotContains(t, err.Error(), "model not found")
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
}

func TestOllamaProvider_ListModels_TagsShape(t *testing.T) {
	rr := &recordedRequests{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr.record(r)
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"models":[{"name":"llama3.1:8b"},{"name":""}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL, APIKey: "test-key"})
	time.Sleep(100 * time.Millisecond)

	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"llama3.1:8b"}, models)

	requests := rr.snapshot()
	require.NotEmpty(t, requests)
	for _, req := range requests {
		assert.Equal(t, "/tags", req.path) // base URL already carries /api; never /api/tags
		assert.Equal(t, []string{"Bearer test-key"}, req.auth, "path %s", req.path)
	}
}

func TestOllamaProvider_ListModels_FiltersKeyForms(t *testing.T) {
	key := "sk-ollama/secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"models":[{"name":"llama3.1:8b"},{"name":"` + key + `"},{"name":"leak-` + url.PathEscape(key) + `"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL, APIKey: key})
	time.Sleep(100 * time.Millisecond)

	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"llama3.1:8b"}, models)
}

func TestOllamaProvider_ListModels_NoAuthHeaderWithoutToken(t *testing.T) {
	rr := &recordedRequests{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr.record(r)
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{{Name: "llama3.1:8b"}}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"llama3.1:8b"}, models)

	requests := rr.snapshot()
	require.NotEmpty(t, requests)
	for _, req := range requests {
		assert.Empty(t, req.auth, "path %s must not carry an Authorization header", req.path)
	}
}

func TestOllamaProvider_ListModels_ErrorOnUnreachable(t *testing.T) {
	key := "sk-secret-key"

	t.Run("server stopped", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{})
		}))
		baseURL := server.URL
		server.Close()

		p := NewProvider(&ProviderConfig{BaseURL: baseURL, APIKey: key})
		_, err := p.ListModels(context.Background())
		require.Error(t, err)
		assert.NotContains(t, err.Error(), key)
		assert.NotContains(t, strings.ToLower(err.Error()), "rejected")
	})

	t.Run("5xx echoing the token", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":"invalid token ` + key + `"}`))
		}))
		defer server.Close()

		p := NewProvider(&ProviderConfig{BaseURL: server.URL, APIKey: key})
		_, err := p.ListModels(context.Background())
		require.Error(t, err)
		assert.NotContains(t, err.Error(), key)
		assert.NotContains(t, err.Error(), "invalid token") // upstream free text withheld
		assert.Contains(t, err.Error(), "API error (500)")
	})
}
