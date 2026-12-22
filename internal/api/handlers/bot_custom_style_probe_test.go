package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProbeCustomEndpoint_RequestShapeAndAuth(t *testing.T) {
	type capture struct {
		method, path, auth string
		authPresent        bool
		body               map[string]any
	}
	cases := []struct {
		name, style, wantPath, wantMaxKey, apiKey, responseBody string
		wantMax                                                 int
	}{
		{"chat_completions", entity.CustomAPIStyleChatCompletions, "/v1/chat/completions", "max_tokens", "sk-test-key", `{"choices":[{"message":{"role":"assistant","content":""}}]}`, 1},
		{"responses", entity.CustomAPIStyleResponses, "/v1/responses", "max_output_tokens", "sk-test-key", `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`, 16},
		{"tokenless", entity.CustomAPIStyleChatCompletions, "/v1/chat/completions", "max_tokens", "", `{"choices":[{"message":{"role":"assistant","content":""}}]}`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var got capture
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				_, authPresent := r.Header["Authorization"]
				mu.Lock()
				got = capture{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), authPresent: authPresent, body: body}
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.responseBody))
			}))
			defer srv.Close()

			err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL+"/v1/", tc.apiKey, tc.style, "modelo-1")
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, http.MethodPost, got.method)
			assert.Equal(t, tc.wantPath, got.path)
			assert.Equal(t, "modelo-1", got.body["model"])
			assert.Equal(t, float64(tc.wantMax), got.body[tc.wantMaxKey])
			if tc.wantPath == "/v1/responses" {
				store, present := got.body["store"]
				require.True(t, present, "store must be sent explicitly")
				assert.Equal(t, false, store, "responses probe must send store:false")
				input, ok := got.body["input"].([]any)
				require.True(t, ok)
				require.Len(t, input, 1)
				assert.Equal(t, "ping", input[0].(map[string]any)["content"])
			} else {
				_, present := got.body["store"]
				assert.False(t, present, "chat probe must not send store")
				messages, ok := got.body["messages"].([]any)
				require.True(t, ok)
				require.Len(t, messages, 1)
				assert.Equal(t, "ping", messages[0].(map[string]any)["content"])
			}
			if tc.apiKey == "" {
				assert.False(t, got.authPresent, "tokenless probe must not send Authorization")
			} else {
				assert.Equal(t, "Bearer "+tc.apiKey, got.auth)
			}
		})
	}
}

func TestProbeCustomEndpoint_RejectsInvalidBodyInHTTP200(t *testing.T) {
	const apiKey = "sk-test-key"
	cases := []struct {
		name, style, body, wantMessage string
	}{
		{"chat empty object", entity.CustomAPIStyleChatCompletions, `{}`, "custom endpoint returned an invalid response"},
		{"chat empty choices", entity.CustomAPIStyleChatCompletions, `{"choices":[]}`, "custom endpoint returned an invalid response"},
		{"chat null message", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":null}]}`, "custom endpoint returned an invalid response"},
		{"chat duplicate keys", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":"a"},"message":{"content":"b"}}]}`, "custom endpoint returned an invalid response"},
		{"chat scalar message", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":"text"}]}`, "custom endpoint returned an invalid response"},
		{"chat numeric content", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":42}}]}`, "custom endpoint returned an invalid response"},
		{"chat numeric content in later choice", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":"ok"}},{"message":{"content":42}}]}`, "custom endpoint returned an invalid response"},
		{"chat top-level error", entity.CustomAPIStyleChatCompletions, `{"error":{"message":"boom"},"choices":[{"message":{"role":"assistant","content":""}}]}`, "custom endpoint returned an unexpected response"},
		{"chat choice error", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"role":"assistant","content":""},"error":{"message":"boom"}}]}`, "custom endpoint returned an unexpected response"},
		{"responses empty object", entity.CustomAPIStyleResponses, `{}`, "custom endpoint returned an invalid response"},
		{"responses no output text", entity.CustomAPIStyleResponses, `{"status":"completed","output":[]}`, "custom endpoint returned an invalid response"},
		{"responses output_text missing text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text"}]}]}`, "custom endpoint returned an invalid response"},
		{"responses output_text null text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`, "custom endpoint returned an invalid response"},
		{"responses null output_text", entity.CustomAPIStyleResponses, `{"output_text":null}`, "custom endpoint returned an invalid response"},
		{"responses failed status", entity.CustomAPIStyleResponses, `{"status":"failed","output_text":"x"}`, "custom endpoint returned an unexpected response"},
		{"responses in-band error", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"}}`, "custom endpoint returned an unexpected response"},
		{"responses duplicate error key", entity.CustomAPIStyleResponses, `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "custom endpoint returned an invalid response"},
		{"responses case-variant duplicate error key", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, "custom endpoint returned an invalid response"},
		{"responses split token", entity.CustomAPIStyleResponses, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "custom endpoint returned an invalid response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, apiKey, tc.style, "modelo-1")
			require.Error(t, err)
			appErr := apperrors.GetAppError(err)
			require.NotNil(t, appErr)
			assert.Equal(t, apperrors.ErrCodeBadGateway, appErr.Code)
			assert.Equal(t, http.StatusBadGateway, appErr.StatusCode)
			assert.Equal(t, tc.wantMessage, appErr.Message)
			assert.NotContains(t, err.Error(), apiKey)
		})
	}
}

func TestProbeCustomEndpoint_AcceptsValidPartialResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"par"}]}]}`))
	}))
	defer srv.Close()
	require.NoError(t, probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "sk-test-key", entity.CustomAPIStyleResponses, "modelo-1"))
}

func TestProbeCustomEndpoint_TokenlessRejectsDuplicateKeys(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"ok","output_text":"b"}`))
	}))
	defer srv.Close()
	err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "", entity.CustomAPIStyleResponses, "modelo-1")
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeBadGateway, appErr.Code)
	assert.Equal(t, "custom endpoint returned an invalid response", appErr.Message)
}

func TestProbeCustomEndpoint_Non200MapsToSanitized502(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"sk-test-key leaked"}`))
	}))
	defer srv.Close()
	err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "sk-test-key", entity.CustomAPIStyleResponses, "modelo-1")
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeBadGateway, appErr.Code)
	assert.Equal(t, "custom endpoint returned an unexpected response", appErr.Message)
	assert.NotContains(t, err.Error(), "sk-test-key")
}
