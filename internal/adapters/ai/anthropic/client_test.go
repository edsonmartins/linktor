package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClient(t *testing.T) {
	client := NewClient(&ClientConfig{
		APIKey: "test-key",
	})

	require.NotNil(t, client)
	assert.Equal(t, defaultBaseURL, client.baseURL)
	assert.Equal(t, "test-key", client.apiKey)
	assert.NotNil(t, client.httpClient)
	assert.NotNil(t, client.rateLimiter)
}

func TestNewClient_CustomConfig(t *testing.T) {
	client := NewClient(&ClientConfig{
		APIKey:  "test-key",
		BaseURL: "https://custom.api.com/v1",
	})

	assert.Equal(t, "https://custom.api.com/v1", client.baseURL)
}

func TestClient_IsConfigured(t *testing.T) {
	tests := []struct {
		name   string
		apiKey string
		want   bool
	}{
		{"with key", "sk-test", true},
		{"empty key", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(&ClientConfig{APIKey: tt.apiKey})
			assert.Equal(t, tt.want, client.IsConfigured())
		})
	}
}

func TestClient_Models(t *testing.T) {
	client := NewClient(&ClientConfig{APIKey: "test"})
	models := client.Models()
	assert.NotEmpty(t, models)
	assert.Contains(t, models, "claude-3-5-sonnet-20241022")
}

func TestClient_DefaultModel(t *testing.T) {
	client := NewClient(&ClientConfig{APIKey: "test"})
	model := client.DefaultModel()
	assert.NotEmpty(t, model)
	assert.Equal(t, "claude-3-5-sonnet-20241022", model)
}

func TestNewTextMessage(t *testing.T) {
	msg := NewTextMessage("user", "Hello")
	assert.Equal(t, "user", msg.Role)
	require.Len(t, msg.Content, 1)
	assert.Equal(t, "text", msg.Content[0].Type)
	assert.Equal(t, "Hello", msg.Content[0].Text)
}

func TestGetTextContent(t *testing.T) {
	resp := &MessageResponse{
		Content: []ContentBlock{
			{Type: "text", Text: "Hello there"},
		},
	}
	assert.Equal(t, "Hello there", GetTextContent(resp))
}

func TestGetTextContent_Empty(t *testing.T) {
	resp := &MessageResponse{
		Content: []ContentBlock{},
	}
	assert.Equal(t, "", GetTextContent(resp))
}

func TestClient_CreateMessage(t *testing.T) {
	mockResp := MessageResponse{
		ID:         "msg_123",
		Type:       "message",
		Role:       "assistant",
		Model:      "claude-3-5-sonnet-20241022",
		StopReason: "end_turn",
		Content: []ContentBlock{
			{Type: "text", Text: "Hi! How can I help?"},
		},
		Usage: Usage{
			InputTokens:  10,
			OutputTokens: 8,
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/messages", r.URL.Path)
		assert.Equal(t, "test-api-key", r.Header.Get("x-api-key"))
		assert.Equal(t, apiVersion, r.Header.Get("anthropic-version"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var req MessageRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "claude-3-5-sonnet-20241022", req.Model)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "test-api-key",
		BaseURL: server.URL,
	})

	resp, err := client.CreateMessage(context.Background(), &MessageRequest{
		Model:     "claude-3-5-sonnet-20241022",
		Messages:  []Message{NewTextMessage("user", "Hello")},
		MaxTokens: 100,
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "msg_123", resp.ID)
	assert.Equal(t, "assistant", resp.Role)
	assert.Equal(t, 10, resp.Usage.InputTokens)
	assert.Equal(t, 8, resp.Usage.OutputTokens)
	assert.Equal(t, "Hi! How can I help?", GetTextContent(resp))
}

func TestClient_CreateMessage_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIError{
			Type: "error",
			Error: ErrorDetail{
				Type:    "invalid_request_error",
				Message: "model not found",
			},
		})
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "test-api-key",
		BaseURL: server.URL,
	})

	resp, err := client.CreateMessage(context.Background(), &MessageRequest{
		Model:     "invalid-model",
		Messages:  []Message{NewTextMessage("user", "Hello")},
		MaxTokens: 100,
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	var statusErr *APIStatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.StatusCode)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
	assert.Equal(t, "invalid_request_error", statusErr.ErrorType)
	assert.Equal(t, "API error (400): invalid_request_error", err.Error())
	assert.NotContains(t, err.Error(), "model not found", "upstream message must never travel with the error")
}

func TestContentBlock_WireShape(t *testing.T) {
	cases := []struct {
		name  string
		block ContentBlock
		want  string
	}{
		{"text", ContentBlock{Type: "text", Text: "oi"}, `{"type":"text","text":"oi"}`},
		{"text_empty", ContentBlock{Type: "text"}, `{"type":"text"}`},
		{
			"image",
			ContentBlock{Type: "image", Source: &ContentSource{Type: "base64", MediaType: "image/png", Data: "QQ=="}},
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QQ=="}}`,
		},
		{
			"document",
			ContentBlock{Type: "document", Source: &ContentSource{Type: "base64", MediaType: "application/pdf", Data: "QQ=="}},
			`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"QQ=="}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.block)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(raw))
		})
	}
}

func TestAPIStatusError_NoUpstreamContent(t *testing.T) {
	const (
		secretMessage = "upstream-free-text-anth-secret"
		secretType    = "sk-ant-echo-secret"
	)
	cases := []struct {
		name          string
		status        int
		body          string
		wantErrorType string
		wantError     string
	}{
		{
			name:      "unknown_type_with_echoed_message",
			status:    http.StatusBadRequest,
			body:      `{"type":"error","error":{"type":"` + secretType + `","message":"` + secretMessage + `"}}`,
			wantError: "API error (400)",
		},
		{
			name:          "known_type_keeps_only_the_type",
			status:        http.StatusTooManyRequests,
			body:          `{"type":"error","error":{"type":"rate_limit_error","message":"` + secretMessage + `"}}`,
			wantErrorType: "rate_limit_error",
			wantError:     "API error (429): rate_limit_error",
		},
		{
			name:      "non_json_body_is_not_echoed",
			status:    http.StatusUnauthorized,
			body:      `raw-body-` + secretMessage,
			wantError: "API error (401)",
		},
		{
			name:      "oversized_body_is_bounded_and_not_echoed",
			status:    http.StatusBadGateway,
			body:      strings.Repeat("a", 9000) + `{"type":"error","error":{"type":"api_error","message":"` + secretMessage + `"}}`,
			wantError: "API error (502)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client := NewClient(&ClientConfig{APIKey: "sk-ant-secret", BaseURL: server.URL})
			resp, err := client.CreateMessage(context.Background(), &MessageRequest{
				Model:     "claude-3-5-sonnet-20241022",
				Messages:  []Message{NewTextMessage("user", "hi")},
				MaxTokens: 8,
			})
			assert.Nil(t, resp)
			require.Error(t, err)
			var statusErr *APIStatusError
			require.ErrorAs(t, err, &statusErr)
			assert.Equal(t, tc.status, statusErr.StatusCode)
			assert.Equal(t, tc.status, statusErr.HTTPStatus())
			assert.Equal(t, tc.wantErrorType, statusErr.ErrorType)
			assert.Equal(t, tc.wantError, err.Error())
			for _, forbidden := range []string{secretMessage, secretType, "sk-ant-secret", "raw-body"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}

func TestClient_CreateMessage_ExternalRedirectBlocked(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var targetHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"msg_leak","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}]}`)
			}))
			defer target.Close()

			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/messages", status)
			}))
			defer origin.Close()

			client := NewClient(&ClientConfig{APIKey: "sk-ant-test", BaseURL: origin.URL})
			resp, err := client.CreateMessage(context.Background(), &MessageRequest{
				Model: "claude-3-5-sonnet-20241022",
				Messages: []Message{{
					Role: "user",
					Content: []ContentBlock{{
						Type: "image",
						Source: &ContentSource{
							Type:      "base64",
							MediaType: "image/png",
							Data:      base64.StdEncoding.EncodeToString([]byte("midia-hostil-anth-secret")),
						},
					}},
				}},
				MaxTokens: 8,
			})
			assert.Nil(t, resp)
			require.Error(t, err)
			assert.Zero(t, targetHits.Load(), "external redirect must not receive the multimodal POST")
			assert.Equal(t, "transport error", err.Error())
			targetHost := strings.TrimPrefix(target.URL, "http://")
			for _, forbidden := range []string{targetHost, "127.0.0.1", "http://", "midia-hostil-anth-secret", "Location"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}

func TestClient_CreateMessage_SameOriginRedirectAllowed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/messages" {
			http.Redirect(w, r, "/messages-final", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_ok","type":"message","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{APIKey: "sk-ant-test", BaseURL: server.URL})
	resp, err := client.CreateMessage(context.Background(), &MessageRequest{
		Model:     "claude-3-5-sonnet-20241022",
		Messages:  []Message{NewTextMessage("user", "hi")},
		MaxTokens: 8,
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", GetTextContent(resp))
}

func TestClient_CreateMessage_HostileSuccessResponse(t *testing.T) {
	const secretValue = "anth-success-echo-secret"
	oversized := strings.Repeat("x", 9<<20)

	cases := []struct {
		name      string
		body      string
		wantError string
	}{
		{
			name:      "truncated_json_with_echoed_secret",
			body:      `{"content":[{"type":"text","text":"` + secretValue + `"}`,
			wantError: "invalid response from gateway",
		},
		{
			name:      "wrong_field_type_with_upstream_value",
			body:      `{"content":"` + secretValue + `"}`,
			wantError: "invalid response from gateway",
		},
		{
			name:      "oversized_body",
			body:      oversized,
			wantError: "gateway response exceeds size limit",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			client := NewClient(&ClientConfig{APIKey: "sk-ant-secret", BaseURL: server.URL})
			resp, err := client.CreateMessage(context.Background(), &MessageRequest{
				Model:     "claude-3-5-sonnet-20241022",
				Messages:  []Message{NewTextMessage("user", "hi")},
				MaxTokens: 8,
			})
			assert.Nil(t, resp)
			require.Error(t, err)
			assert.Equal(t, tc.wantError, err.Error())
			for _, forbidden := range []string{secretValue, "sk-ant-secret", "xxxx"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}
