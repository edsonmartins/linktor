package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewProvider(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		APIKey: "test-key",
	})
	require.NotNil(t, p)
	assert.NotNil(t, p.client)
	assert.Equal(t, "claude-3-5-sonnet-20241022", p.defaultModel)
}

func TestNewProvider_CustomModel(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		APIKey:       "test-key",
		DefaultModel: "claude-3-opus-20240229",
	})
	assert.Equal(t, "claude-3-opus-20240229", p.defaultModel)
}

func TestProvider_Name(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})
	assert.Equal(t, entity.AIProviderAnthropic, p.Name())
}

func TestProvider_Models(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})
	models := p.Models()
	assert.NotEmpty(t, models)
	assert.Contains(t, models, "claude-3-5-sonnet-20241022")
}

func TestProvider_DefaultModel(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})
	assert.Equal(t, "claude-3-5-sonnet-20241022", p.DefaultModel())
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
	mockResp := MessageResponse{
		ID:         "msg_abc",
		Type:       "message",
		Role:       "assistant",
		Model:      "claude-3-5-sonnet-20241022",
		StopReason: "end_turn",
		Content: []ContentBlock{
			{Type: "text", Text: "The answer is 42."},
		},
		Usage: Usage{
			InputTokens:  15,
			OutputTokens: 10,
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/messages", r.URL.Path)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "test-key",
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
	assert.Equal(t, "claude-3-5-sonnet-20241022", resp.Model)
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
			captured := make(chan MessageRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req MessageRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				captured <- req
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(MessageResponse{
					ID:         "msg_tokens",
					Type:       "message",
					Role:       "assistant",
					Model:      "claude-3-5-sonnet-20241022",
					StopReason: "end_turn",
					Content:    []ContentBlock{{Type: "text", Text: "ok"}},
				})
			}))
			defer server.Close()

			p := NewProvider(&ProviderConfig{APIKey: "test-key", BaseURL: server.URL})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:  []service.Message{{Role: "user", Content: "Hi"}},
				MaxTokens: tc.maxTokens,
			})
			require.NoError(t, err)

			got := <-captured
			assert.Equal(t, tc.want, got.MaxTokens)
		})
	}
}

func TestProvider_Complete_WithSystemPrompt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req MessageRequest
		json.NewDecoder(r.Body).Decode(&req)
		assert.Equal(t, "You are a helpful assistant.", req.System)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(MessageResponse{
			ID:         "msg_sys",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet-20241022",
			StopReason: "end_turn",
			Content:    []ContentBlock{{Type: "text", Text: "Sure!"}},
			Usage:      Usage{InputTokens: 5, OutputTokens: 3},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "test-key",
		BaseURL: server.URL,
	})

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages:     []service.Message{{Role: "user", Content: "Hi"}},
		SystemPrompt: "You are a helpful assistant.",
	})

	require.NoError(t, err)
	assert.Equal(t, "Sure!", resp.Content)
}

func TestProvider_Complete_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(APIError{
			Type: "error",
			Error: ErrorDetail{
				Type:    "api_error",
				Message: "internal server error",
			},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "test-key",
		BaseURL: server.URL,
	})

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hello"}},
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Anthropic completion failed")
}

func TestProvider_Complete_MaxTokensFinishReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(MessageResponse{
			ID:         "msg_len",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet-20241022",
			StopReason: "max_tokens",
			Content:    []ContentBlock{{Type: "text", Text: "Partial response..."}},
			Usage:      Usage{InputTokens: 10, OutputTokens: 100},
		})
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:  "test-key",
		BaseURL: server.URL,
	})

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Tell me a long story"}},
	})

	require.NoError(t, err)
	assert.Equal(t, "length", resp.FinishReason)
}

func TestProvider_Embed(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "test"})

	resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{
		Text: "test text",
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not support embeddings")
}

func TestAnthropicProvider_ListModels_RequestShape(t *testing.T) {
	var (
		capturedMethod string
		capturedPath   string
		capturedHeader http.Header
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedMethod = r.Method
		capturedPath = r.URL.Path
		capturedHeader = r.Header.Clone()
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-test"}],"has_more":false}`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-ant-test", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"claude-test"}, models)
	assert.Equal(t, http.MethodGet, capturedMethod)
	assert.Equal(t, "/models", capturedPath)
	assert.Equal(t, "sk-ant-test", capturedHeader.Get("x-api-key"))
	assert.Equal(t, apiVersion, capturedHeader.Get("anthropic-version"))
}

func TestAnthropicProvider_ListModels_Paginates(t *testing.T) {
	var cursors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("after")
		cursors = append(cursors, after)
		switch after {
		case "":
			_, _ = w.Write([]byte(`{"data":[{"id":"a"}],"has_more":true,"last_id":"a"}`))
		case "a":
			_, _ = w.Write([]byte(`{"data":[{"id":"b"}],"has_more":false}`))
		default:
			t.Errorf("unexpected after cursor %q", after)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-ant-test", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, models)
	assert.Equal(t, []string{"", "a"}, cursors)
}

func TestAnthropicProvider_ListModels_PaginationCap(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}],"has_more":true,"last_id":"m"}`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-ant-test", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 50, requests)
	assert.Len(t, models, 50)
}

func TestAnthropicProvider_ListModels_ErrorOnNonOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key: sk-ant-echo-secret; backend detail gtw-secret-detail"}}`))
	}))
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-ant-echo-secret", BaseURL: server.URL})
	models, err := p.ListModels(context.Background())
	assert.Nil(t, models)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.NotContains(t, err.Error(), "sk-ant-echo-secret")
	assert.NotContains(t, err.Error(), "gtw-secret-detail")
}

func TestAnthropicProvider_ListModels_FiltersKeyForms(t *testing.T) {
	const key = `sk-ant"key/`
	jsonKey, err := json.Marshal(key)
	require.NoError(t, err)
	jsonForm := string(jsonKey[1 : len(jsonKey)-1])
	urlForm := url.PathEscape(key)

	type modelEntry struct {
		ID string `json:"id"`
	}
	body, err := json.Marshal(struct {
		Data    []modelEntry `json:"data"`
		HasMore bool         `json:"has_more"`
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
