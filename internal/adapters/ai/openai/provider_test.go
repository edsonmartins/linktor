package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewProvider(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		APIKey: "sk-test",
	})
	require.NotNil(t, p)
	assert.NotNil(t, p.client)
	assert.Equal(t, "gpt-4-turbo-preview", p.defaultModel)
	assert.Equal(t, "text-embedding-ada-002", p.embeddingModel)
}

func TestNewProvider_CustomModels(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		APIKey:         "sk-test",
		DefaultModel:   "gpt-4",
		EmbeddingModel: "text-embedding-3-large",
	})
	assert.Equal(t, "gpt-4", p.defaultModel)
	assert.Equal(t, "text-embedding-3-large", p.embeddingModel)
}

func TestProvider_Name(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})
	assert.Equal(t, entity.AIProviderOpenAI, p.Name())
}

func TestProvider_Models(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})
	models := p.Models()
	assert.NotEmpty(t, models)
	assert.Contains(t, models, "gpt-4-turbo-preview")
}

func TestProvider_DefaultModel(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})
	assert.Equal(t, "gpt-4-turbo-preview", p.DefaultModel())
}

func TestProvider_IsAvailable(t *testing.T) {
	t.Run("available with key", func(t *testing.T) {
		p := NewProvider(&ProviderConfig{APIKey: "sk-test"})
		assert.True(t, p.IsAvailable())
	})

	t.Run("unavailable without key", func(t *testing.T) {
		p := NewProvider(&ProviderConfig{APIKey: ""})
		assert.False(t, p.IsAvailable())
	})
}

func TestProvider_Complete(t *testing.T) {
	mockResp := ChatCompletionResponse{
		ID:      "chatcmpl-prov",
		Object:  "chat.completion",
		Created: 1700000000,
		Model:   "gpt-4-turbo-preview",
		Choices: []Choice{
			{
				Index: 0,
				Message: ChatMessage{
					Role:    "assistant",
					Content: "The answer is 42.",
				},
				FinishReason: "stop",
			},
		},
		Usage: Usage{
			PromptTokens:     15,
			CompletionTokens: 10,
			TotalTokens:      25,
		},
	}

	captured := make(chan ChatCompletionRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/chat/completions", r.URL.Path)

		var req ChatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			assert.NoError(t, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		captured <- req

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
	})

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
	assert.Equal(t, "gpt-4-turbo-preview", resp.Model)
	assert.Equal(t, 25, resp.TokensUsed)
	assert.Equal(t, 15, resp.PromptTokens)
	assert.Equal(t, 10, resp.CompTokens)
	assert.Equal(t, "stop", resp.FinishReason)
	assert.Greater(t, resp.LatencyMs, int64(-1))
	assert.Equal(t, 100, (<-captured).MaxTokens, "explicit max_tokens must be preserved")
}

func TestProvider_Complete_WithSystemPrompt(t *testing.T) {
	captured := make(chan ChatCompletionRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ChatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			assert.NoError(t, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		captured <- req

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-sys",
			Object:  "chat.completion",
			Model:   "gpt-4-turbo-preview",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "Sure!"}, FinishReason: "stop"}},
			Usage:   Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
	})

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages:     []service.Message{{Role: "user", Content: "Hi"}},
		SystemPrompt: "You are helpful.",
	})

	require.NoError(t, err)
	assert.Equal(t, "Sure!", resp.Content)

	got := <-captured
	require.NotEmpty(t, got.Messages)
	assert.Equal(t, "system", got.Messages[0].Role)
	assert.Equal(t, "You are helpful.", got.Messages[0].Content)
	assert.Equal(t, 64000, got.MaxTokens, "zero max_tokens must use the shared default")
}

func TestProvider_Complete_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(APIError{
			Error: struct {
				Message string      `json:"message"`
				Type    string      `json:"type"`
				Param   interface{} `json:"param"`
				Code    interface{} `json:"code"`
			}{
				Message: "Rate limit exceeded",
				Type:    "rate_limit_error",
			},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
	})

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hello"}},
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OpenAI completion failed")
}

func TestProvider_Embed(t *testing.T) {
	mockResp := EmbeddingResponse{
		Object: "list",
		Data: []EmbeddingData{
			{
				Object:    "embedding",
				Embedding: []float64{0.1, 0.2, 0.3},
				Index:     0,
			},
		},
		Model: "text-embedding-ada-002",
		Usage: Usage{
			PromptTokens: 3,
			TotalTokens:  3,
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/embeddings", r.URL.Path)

		var req EmbeddingRequest
		json.NewDecoder(r.Body).Decode(&req)
		assert.Equal(t, "test embedding text", req.Input)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
	})

	resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{
		Text: "test embedding text",
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Len(t, resp.Embedding, 3)
	assert.Equal(t, "text-embedding-ada-002", resp.Model)
	assert.Equal(t, 3, resp.TokensUsed)
}

func TestProvider_Embed_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIError{
			Error: struct {
				Message string      `json:"message"`
				Type    string      `json:"type"`
				Param   interface{} `json:"param"`
				Code    interface{} `json:"code"`
			}{
				Message: "Invalid input",
				Type:    "invalid_request_error",
			},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
	})

	resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{
		Text: "",
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OpenAI embedding failed")
}

func TestOpenAIProvider_ListModels_RequestShape(t *testing.T) {
	var (
		capturedMethod string
		capturedPath   string
		capturedHeader http.Header
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedMethod = r.Method
		capturedPath = r.URL.Path
		capturedHeader = r.Header.Clone()
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4"}]}`))
	}))
	defer server.Close()

	t.Run("sends org header when OrgID is set", func(t *testing.T) {
		p := NewProvider(&ProviderConfig{APIKey: "sk-test", OrgID: "org-123", BaseURL: server.URL})
		models, err := p.ListModels(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"gpt-4"}, models)
		assert.Equal(t, http.MethodGet, capturedMethod)
		assert.Equal(t, "/models", capturedPath)
		assert.Equal(t, "Bearer sk-test", capturedHeader.Get("Authorization"))
		assert.Equal(t, "org-123", capturedHeader.Get("OpenAI-Organization"))
	})

	t.Run("omits org header when OrgID is empty", func(t *testing.T) {
		p := NewProvider(&ProviderConfig{APIKey: "sk-test", BaseURL: server.URL})
		_, err := p.ListModels(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "Bearer sk-test", capturedHeader.Get("Authorization"))
		assert.Empty(t, capturedHeader.Get("OpenAI-Organization"))
	})
}

func TestOpenAIProvider_ListModels_ParsesDataIDs(t *testing.T) {
	longID := strings.Repeat("x", entity.MaxBotModelLength+1)
	payload := `{"data":[{"id":"a"},{"id":""},{"id":"` + longID + `"}]}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-test", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, models)
}

func TestOpenAIProvider_ListModels_FiltersKeyForms(t *testing.T) {
	const key = `sk-test"key/`
	jsonKey, err := json.Marshal(key)
	require.NoError(t, err)
	jsonForm := string(jsonKey[1 : len(jsonKey)-1])
	urlForm := url.PathEscape(key)

	type modelEntry struct {
		ID string `json:"id"`
	}
	body, err := json.Marshal(struct {
		Data []modelEntry `json:"data"`
	}{Data: []modelEntry{
		{ID: "keep-me"},
		{ID: "echo-" + key},
		{ID: "echo-" + jsonForm},
		{ID: "echo-" + urlForm},
	}})
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: key, BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"keep-me"}, models)
}

func TestOpenAIProvider_ListModels_ErrorOnNonOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: sk-secret-echo; backend detail gtw-secret-detail","type":"invalid_request_error","code":"invalid_api_key"}}`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-secret-echo", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	assert.Nil(t, models)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.NotContains(t, err.Error(), "sk-secret-echo")
	assert.NotContains(t, err.Error(), "gtw-secret-detail")
}

func TestOpenAIProvider_ListModels_ErrorOnInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data": [`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-test", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	assert.Nil(t, models)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "sk-test")
}
