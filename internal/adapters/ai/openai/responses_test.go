package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_CreateResponse_PostsResponsesAndParsesOutputText(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotAuth string
	var gotReq ResponsesRequest
	var gotWire map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var req ResponsesRequest
		assert.NoError(t, json.Unmarshal(raw, &req))
		var wire map[string]json.RawMessage
		assert.NoError(t, json.Unmarshal(raw, &wire))
		mu.Lock()
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotReq = req
		gotWire = wire
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{
		APIKey: "sk-test-key", BaseURL: srv.URL + "/v1/", CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{
		Model: "modelo-1", Input: []ChatMessage{{Role: "user", Content: "ping"}}, MaxOutputTokens: 16,
	})
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/v1/responses", gotPath)
	assert.Equal(t, "Bearer sk-test-key", gotAuth)
	assert.Equal(t, "modelo-1", gotReq.Model)
	assert.Equal(t, 16, gotReq.MaxOutputTokens)
	assert.Equal(t, json.RawMessage("false"), gotWire["store"], "store:false must be sent explicitly")
	require.Len(t, gotReq.Input, 1)
	assert.Equal(t, "user", gotReq.Input[0].Role)
	assert.Equal(t, "ping", gotReq.Input[0].Content)
	assert.Equal(t, "ok", resp.Text())
	assert.Equal(t, "modelo-1", resp.Model)
	assert.Equal(t, 2, resp.Usage.TotalTokens)
}

func TestClient_CreateResponse_ParsesFallbackPartialAndRejectsInvalid(t *testing.T) {
	cases := []struct {
		name, body, wantText, wantErr string
	}{
		{"fallback output_text", `{"model":"modelo-1","output":[{"type":"reasoning","content":[{"type":"summary_text","text":"ignored"}]}],"output_text":"fallback"}`, "fallback", ""},
		{"partial valid", `{"model":"modelo-1","status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"parcial"}]}]}`, "parcial", ""},
		{"empty object", `{}`, "", "invalid custom OpenAI response"},
		{"no output text", `{"status":"completed","output":[]}`, "", "invalid custom OpenAI response"},
		{"failed status", `{"status":"failed","output_text":"x"}`, "", "custom OpenAI response failed"},
		{"in-band error", `{"error":{"message":"boom"}}`, "", "custom OpenAI response failed"},
		{"duplicate keys", `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "", "invalid custom OpenAI response"},
		{"split token", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "", "custom OpenAI response contains a credential"},
		{"reflected token", `{"output_text":"sk-test-key"}`, "", "custom OpenAI response contains a credential"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := NewClient(&ClientConfig{
				APIKey: "sk-test-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			})
			resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Nil(t, resp)
				assert.Equal(t, tc.wantErr, err.Error())
				assert.NotContains(t, err.Error(), "sk-test-key")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantText, resp.Text())
		})
	}
}

func TestClient_CreateResponse_TokenlessSendsNoAuthorization(t *testing.T) {
	var mu sync.Mutex
	var authPresent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, present := r.Header["Authorization"]
		mu.Lock()
		authPresent = present
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"ok"}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true})
	resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text())
	mu.Lock()
	defer mu.Unlock()
	assert.False(t, authPresent, "a tokenless custom endpoint must not send Authorization")
}

func TestClient_CreateResponse_NonOKErrorIsSanitized(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, "API error (401)", err.Error())
	assert.NotContains(t, err.Error(), secret)
}

func TestClient_CreateResponse_TokenlessRejectsDuplicateAndFailedBodies(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"duplicate keys", `{"output_text":"ok","output_text":"b"}`, "invalid custom OpenAI response"},
		{"case-variant duplicate hiding error", `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, "invalid custom OpenAI response"},
		{"failed status", `{"status":"failed","output_text":"x"}`, "custom OpenAI response failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := NewClient(&ClientConfig{BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true})
			resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
			require.Error(t, err)
			assert.Nil(t, resp)
			assert.Equal(t, tc.wantErr, err.Error())
		})
	}
}

func TestClient_ChatCompletion_TokenlessKeepsLegacyNoScan(t *testing.T) {
	// Chat Completions tokenless keeps the legacy key-gated scan: duplicate
	// keys are not rejected there (Responses tokenless no longer accepts them).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"a"},"message":{"role":"assistant","content":"b"}}]}`))
	}))
	defer srv.Close()
	client := NewClient(&ClientConfig{BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true})
	resp, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "modelo-1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "b", resp.Choices[0].Message.Content)
}

func TestClient_AuthenticatedChatAndEmbeddingsKeepLiteralKeyScan(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer sk-test-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"a","MODEL":"b"}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{
		APIKey: "sk-test-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	chat, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{Model: "m"})
	require.NoError(t, err)
	assert.Equal(t, "b", chat.Model)
	embedding, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{Model: "m"})
	require.NoError(t, err)
	assert.Equal(t, "b", embedding.Model)
}
