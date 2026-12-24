package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvider_Complete_CustomResponsesStyle(t *testing.T) {
	var mu sync.Mutex
	var gotPath string
	var gotBody ResponsesRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var req ResponsesRequest
		assert.NoError(t, json.Unmarshal(raw, &req))
		var wire map[string]json.RawMessage
		assert.NoError(t, json.Unmarshal(raw, &wire))
		assert.Equal(t, json.RawMessage("false"), wire["store"], "store:false must be sent explicitly")
		mu.Lock()
		gotPath = r.URL.Path
		gotBody = req
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: "sk-custom-key", BaseURL: srv.URL + "/v1/", CustomEndpoint: true, AllowLocalEndpoints: true,
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", SystemPrompt: "sys",
		Messages: []service.Message{{Role: "user", Content: "hi"}}, MaxTokens: 32,
	})
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/v1/responses", gotPath)
	assert.Equal(t, "modelo-1", gotBody.Model)
	assert.Equal(t, 32, gotBody.MaxOutputTokens)
	require.Len(t, gotBody.Input, 2)
	assert.Equal(t, ChatMessage{Role: "system", Content: "sys"}, gotBody.Input[0])
	assert.Equal(t, ChatMessage{Role: "user", Content: "hi"}, gotBody.Input[1])
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "modelo-1", resp.Model)
	assert.Equal(t, 4, resp.TokensUsed)
	assert.Equal(t, 3, resp.PromptTokens)
	assert.Equal(t, 1, resp.CompTokens)
	assert.Equal(t, "stop", resp.FinishReason)
}

func TestProvider_Complete_CustomResponsesClampsMinOutputTokens(t *testing.T) {
	cases := []struct{ maxTokens, wantMaxOutput int }{
		{8, 16},
		{16, 16},
		{64, 64},
		{0, 64000},
	}
	for _, tc := range cases {
		var mu sync.Mutex
		var gotBody ResponsesRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req ResponsesRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			mu.Lock()
			gotBody = req
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"modelo-1","status":"completed","output_text":"ok"}`))
		}))
		p := NewProvider(&ProviderConfig{
			APIKey: "sk-custom-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		})
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1", MaxTokens: tc.maxTokens})
		require.NoError(t, err)
		mu.Lock()
		assert.Equal(t, tc.wantMaxOutput, gotBody.MaxOutputTokens, "MaxTokens=%d", tc.maxTokens)
		mu.Unlock()
		srv.Close()
	}
}

func TestProvider_Complete_CustomChatKeepsSmallMaxTokens(t *testing.T) {
	for _, style := range []string{"", entity.CustomAPIStyleChatCompletions} {
		t.Run("style="+style, func(t *testing.T) {
			var mu sync.Mutex
			var gotPath string
			var gotBody ChatCompletionRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req ChatCompletionRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				mu.Lock()
				gotPath = r.URL.Path
				gotBody = req
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
			}))
			defer srv.Close()
			p := NewProvider(&ProviderConfig{
				APIKey: "sk-custom-key", BaseURL: srv.URL + "/v1", CustomEndpoint: true, AllowLocalEndpoints: true,
				CustomAPIStyle: style,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1", MaxTokens: 8})
			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, "/v1/chat/completions", gotPath)
			assert.Equal(t, 8, gotBody.MaxTokens, "Chat Completions must keep the configured max_tokens")
			assert.Equal(t, "ok", resp.Content)
		})
	}
}

func TestProvider_Complete_CustomResponsesIncompleteMapsToLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"modelo-1","status":"incomplete","output_text":"parcial"}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: "sk-custom-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.NoError(t, err)
	assert.Equal(t, "parcial", resp.Content)
	assert.Equal(t, "length", resp.FinishReason)
}

func TestProvider_Complete_CustomResponsesHTTP200FailuresPropagate(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"failed status", `{"status":"failed","output_text":"x"}`, "OpenAI completion failed: custom OpenAI response failed"},
		{"in-band error", `{"error":{"message":"boom"}}`, "OpenAI completion failed: custom OpenAI response failed"},
		{"empty body", `{}`, "OpenAI completion failed: invalid custom OpenAI response"},
		{"duplicate keys", `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "OpenAI completion failed: invalid custom OpenAI response"},
		{"split token", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "OpenAI completion failed: custom OpenAI response contains a credential"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			p := NewProvider(&ProviderConfig{
				APIKey: "sk-test-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
				CustomAPIStyle: entity.CustomAPIStyleResponses,
			})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
			require.EqualError(t, err, tc.wantErr)
		})
	}
}

func TestProvider_Complete_CustomResponsesErrorSanitized(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401)")
	assert.NotContains(t, err.Error(), secret)
}
