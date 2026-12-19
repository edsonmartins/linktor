package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvider_Complete_CustomEndpointWithAndWithoutToken(t *testing.T) {
	const model = "modelo-1"
	var gotPath, gotAuth string
	var gotAuthKeyPresent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		// Get cannot tell an absent header from a present-but-empty one.
		_, gotAuthKeyPresent = r.Header["Authorization"]
		requireRequestModel(t, r, model)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   model,
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
			Usage:   Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
		})
	}))
	defer srv.Close()

	// With token: sends Authorization and joins the path without doubling slashes.
	withToken := NewProvider(&ProviderConfig{
		APIKey:              "sk-custom",
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	resp, err := withToken.Complete(context.Background(), &service.CompletionRequest{
		Model:    model,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "/v1/chat/completions", gotPath)
	assert.Equal(t, "Bearer sk-custom", gotAuth)

	// Without token: no Authorization header at all.
	withoutToken := NewProvider(&ProviderConfig{
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err = withoutToken.Complete(context.Background(), &service.CompletionRequest{
		Model:    model,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "/v1/chat/completions", gotPath)
	assert.False(t, gotAuthKeyPresent, "a tokenless custom endpoint must not send Authorization")
	assert.Empty(t, gotAuth)
}

func TestProvider_Complete_IgnoresChoiceErrorWithoutOptIn(t *testing.T) {
	for _, tt := range []struct {
		name   string
		custom bool
	}{{"legacy OpenAI", false}, {"custom", true}} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"},"error":false}]}`))
			}))
			defer srv.Close()

			p := NewProvider(&ProviderConfig{
				APIKey: "sk-test", BaseURL: srv.URL, CustomEndpoint: tt.custom, AllowLocalEndpoints: true,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "test"})
			require.NoError(t, err)
			assert.Equal(t, "ok", resp.Content)
		})
	}
}

func TestProvider_Complete_IgnoresTopLevelErrorWithoutOptIn(t *testing.T) {
	for _, tt := range []struct {
		name   string
		custom bool
	}{{"legacy OpenAI", false}, {"custom", true}} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"error":{"code":402,"message":"boom"},"choices":[{"message":{"content":"ok"}}]}`))
			}))
			defer srv.Close()

			p := NewProvider(&ProviderConfig{
				APIKey: "sk-test", BaseURL: srv.URL, CustomEndpoint: tt.custom, AllowLocalEndpoints: true,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "test"})
			require.NoError(t, err)
			assert.Equal(t, "ok", resp.Content)
		})
	}
}

func TestProvider_Complete_UpstreamErrorNeverReflectsToken(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              secret,
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	// Exact text: the custom adapter must not surface the upstream body, only the status.
	require.EqualError(t, err, "OpenAI completion failed: API error (401)")
	assert.NotContains(t, err.Error(), secret)
}

func TestProvider_Complete_RejectsReflectedTokenOnSuccess(t *testing.T) {
	const secret = "sk-upstream-secret"
	for _, tt := range []struct{ name, body string }{
		{"content", `{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"\u0073k-upstream-secret"}}]}`},
		{"model", `{"model":"sk-upstream-secret","choices":[{"message":{"role":"assistant","content":"ok"}}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			p := NewProvider(&ProviderConfig{
				APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
			require.ErrorContains(t, err, "custom OpenAI response contains a credential")
			require.Nil(t, resp)
			require.NotContains(t, err.Error(), secret)
		})
	}
}

func TestProvider_Complete_AllowsTokenEqualToFieldName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"modelo-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: "id", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "ok", resp.Content)
}

func TestProvider_Complete_RejectsReflectedTokenWithTrailingWhitespaceKey(t *testing.T) {
	const secret = "sk-trailing-secret"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		// Reflect the credential actually received on the wire (trimmed by
		// net/http) into the response content.
		reflected := strings.TrimPrefix(gotAuth, "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": reflected},
			}},
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret + " \t", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.ErrorContains(t, err, "custom OpenAI response contains a credential")
	require.Nil(t, resp)
	assert.Equal(t, "Bearer "+secret, gotAuth)
	assert.NotContains(t, err.Error(), secret)
}
