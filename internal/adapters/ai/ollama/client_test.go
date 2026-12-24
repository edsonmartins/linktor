package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordedRequest is one request observed by a test server.
type recordedRequest struct {
	path string
	auth []string // Authorization header values; empty when absent
}

// recordedRequests collects what a test server observed. NewClient fires a
// background availability check, so assertions run over every recorded
// request.
type recordedRequests struct {
	mu   sync.Mutex
	list []recordedRequest
}

func (rr *recordedRequests) record(r *http.Request) {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	rr.list = append(rr.list, recordedRequest{path: r.URL.Path, auth: r.Header.Values("Authorization")})
}

func (rr *recordedRequests) snapshot() []recordedRequest {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	return append([]recordedRequest(nil), rr.list...)
}

func TestNewClient(t *testing.T) {
	// Use a server that won't respond to avoid the background goroutine hanging
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		BaseURL: server.URL,
	})

	require.NotNil(t, client)
	assert.Equal(t, server.URL, client.baseURL)
	assert.NotNil(t, client.httpClient)
	assert.NotNil(t, client.rateLimiter)
}

func TestNewClient_Defaults(t *testing.T) {
	// Test that defaults are applied (won't connect anywhere)
	client := NewClient(&ClientConfig{
		BaseURL: "http://127.0.0.1:1", // unreachable
	})
	assert.Equal(t, "http://127.0.0.1:1", client.baseURL)
}

func TestClient_DefaultModels(t *testing.T) {
	client := NewClient(&ClientConfig{BaseURL: "http://127.0.0.1:1"})
	models := client.DefaultModels()
	assert.NotEmpty(t, models)
	assert.Contains(t, models, "llama3.1:8b")
	assert.Contains(t, models, "mistral:7b")
}

func TestClient_DefaultModel(t *testing.T) {
	client := NewClient(&ClientConfig{BaseURL: "http://127.0.0.1:1"})
	assert.Equal(t, "llama3.1:8b", client.DefaultModel())
}

func TestClient_EmbeddingModels(t *testing.T) {
	client := NewClient(&ClientConfig{BaseURL: "http://127.0.0.1:1"})
	models := client.EmbeddingModels()
	assert.NotEmpty(t, models)
	assert.Contains(t, models, "nomic-embed-text")
}

func TestClient_Chat(t *testing.T) {
	mockResp := ChatResponse{
		Model:     "llama3.1:8b",
		CreatedAt: "2024-01-01T00:00:00Z",
		Message: ChatMessage{
			Role:    "assistant",
			Content: "Hello! How can I help?",
		},
		Done:            true,
		TotalDuration:   500000000,
		PromptEvalCount: 10,
		EvalCount:       8,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}

		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/chat", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var req ChatRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "llama3.1:8b", req.Model)
		assert.False(t, req.Stream) // stream should be forced to false

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		BaseURL: server.URL,
	})
	// Wait briefly for the background availability check to finish
	time.Sleep(100 * time.Millisecond)

	resp, err := client.Chat(context.Background(), &ChatRequest{
		Model: "llama3.1:8b",
		Messages: []ChatMessage{
			{Role: "user", Content: "Hello"},
		},
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "llama3.1:8b", resp.Model)
	assert.Equal(t, "Hello! How can I help?", resp.Message.Content)
	assert.Equal(t, "assistant", resp.Message.Role)
	assert.True(t, resp.Done)
	assert.Equal(t, 10, resp.PromptEvalCount)
	assert.Equal(t, 8, resp.EvalCount)
}

func TestClient_Chat_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"model not found"}`))
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := client.Chat(context.Background(), &ChatRequest{
		Model:    "nonexistent",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, "API error (404)", err.Error())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.HTTPStatus())
	assert.NotContains(t, err.Error(), "model not found")
}

func TestClient_CreateEmbedding(t *testing.T) {
	mockResp := EmbeddingResponse{
		Embedding: []float64{0.1, 0.2, 0.3, 0.4},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}

		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/embeddings", r.URL.Path)

		var req EmbeddingRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "nomic-embed-text", req.Model)
		assert.Equal(t, "test text", req.Prompt)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	resp, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{
		Model:  "nomic-embed-text",
		Prompt: "test text",
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Len(t, resp.Embedding, 4)
	assert.Equal(t, 0.1, resp.Embedding[0])
}

func TestClient_ListModels(t *testing.T) {
	mockResp := TagsResponse{
		Models: []ModelInfo{
			{Name: "llama3.1:8b", Size: 4000000000},
			{Name: "mistral:7b", Size: 3500000000},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "/tags", r.URL.Path)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	models, err := client.ListModels(context.Background())

	require.NoError(t, err)
	require.Len(t, models, 2)
	assert.Equal(t, "llama3.1:8b", models[0].Name)
	assert.Equal(t, "mistral:7b", models[1].Name)
}

func TestClient_ListModels_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("internal error"))
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	models, err := client.ListModels(context.Background())

	assert.Nil(t, models)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "API error")
}

func TestClient_IsConfigured(t *testing.T) {
	t.Run("available when server responds", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{{Name: "llama3.1:8b"}}})
		}))
		defer server.Close()

		client := NewClient(&ClientConfig{BaseURL: server.URL})
		// Wait for background check
		time.Sleep(200 * time.Millisecond)

		assert.True(t, client.IsConfigured())
	})

	t.Run("unavailable when server unreachable", func(t *testing.T) {
		client := NewClient(&ClientConfig{BaseURL: "http://127.0.0.1:1"})
		// Wait briefly - background check should fail quickly or timeout
		time.Sleep(200 * time.Millisecond)

		assert.False(t, client.IsConfigured())
	})
}

func TestOllamaClient_AuthorizationSentWhenKeySet(t *testing.T) {
	rr := &recordedRequests{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tags":
			json.NewEncoder(w).Encode(TagsResponse{})
		case "/chat":
			json.NewEncoder(w).Encode(ChatResponse{Model: "llama3.1:8b", Done: true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	// Trailing whitespace is trimmed by egress.NormalizeAPIKey: the effective
	// key is what net/http would put on the wire.
	client := NewClient(&ClientConfig{BaseURL: server.URL, APIKey: "test-key \t"})
	time.Sleep(100 * time.Millisecond)

	_, err := client.Chat(context.Background(), &ChatRequest{
		Model:    "llama3.1:8b",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)
	_, err = client.ListModels(context.Background())
	require.NoError(t, err)

	requests := rr.snapshot()
	require.NotEmpty(t, requests)
	for _, req := range requests {
		assert.Equal(t, []string{"Bearer test-key"}, req.auth, "path %s", req.path)
	}
}

func TestOllamaClient_NoAuthHeaderWithoutToken(t *testing.T) {
	rr := &recordedRequests{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tags":
			json.NewEncoder(w).Encode(TagsResponse{})
		case "/chat":
			json.NewEncoder(w).Encode(ChatResponse{Model: "llama3.1:8b", Done: true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	time.Sleep(100 * time.Millisecond)

	_, err := client.Chat(context.Background(), &ChatRequest{
		Model:    "llama3.1:8b",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)
	_, err = client.ListModels(context.Background())
	require.NoError(t, err)

	requests := rr.snapshot()
	require.NotEmpty(t, requests)
	for _, req := range requests {
		assert.Empty(t, req.auth, "path %s must not carry an Authorization header", req.path)
	}
}

func TestClient_Chat_RedirectPolicy(t *testing.T) {
	t.Run("rejeita_307_308_para_host_externo", func(t *testing.T) {
		var targetHits int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&targetHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()
		targetHost := strings.TrimPrefix(target.URL, "http://")

		for _, tc := range []struct {
			name   string
			status int
		}{
			{"307", http.StatusTemporaryRedirect},
			{"308", http.StatusPermanentRedirect},
		} {
			t.Run(tc.name, func(t *testing.T) {
				origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/tags" {
						w.Header().Set("Content-Type", "application/json")
						json.NewEncoder(w).Encode(TagsResponse{})
						return
					}
					w.Header().Set("Location", target.URL+"/stolen")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(`{"error":"redirect-hostile-body"}`))
				}))
				defer origin.Close()

				client := NewClient(&ClientConfig{BaseURL: origin.URL, APIKey: "sk-v6o4-secret"})
				time.Sleep(20 * time.Millisecond)

				resp, err := client.Chat(context.Background(), &ChatRequest{
					Model:    "llama3.1:8b",
					Messages: []ChatMessage{{Role: "user", Content: "hi"}},
				})
				assert.Nil(t, resp)
				require.Error(t, err)
				assert.Zero(t, atomic.LoadInt32(&targetHits), "redirect target must not receive the request")
				var diag interface{ SanitizedUpstreamDiagnostic() string }
				require.ErrorAs(t, err, &diag)
				assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
				for _, forbidden := range []string{
					targetHost, "sk-v6o4-secret", "redirect-hostile-body", "stolen",
				} {
					assert.NotContains(t, err.Error(), forbidden)
					assert.NotContains(t, diag.SanitizedUpstreamDiagnostic(), forbidden)
				}
			})
		}
	})

	t.Run("permite_redirect_de_mesma_origem", func(t *testing.T) {
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/tags":
				json.NewEncoder(w).Encode(TagsResponse{})
			case "/chat":
				http.Redirect(w, r, "/chat2", http.StatusTemporaryRedirect)
			case "/chat2":
				json.NewEncoder(w).Encode(ChatResponse{
					Model: "llama3.1:8b", Done: true,
					Message: ChatMessage{Role: "assistant", Content: "ok"},
				})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer origin.Close()

		client := NewClient(&ClientConfig{BaseURL: origin.URL})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "llama3.1:8b",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, "ok", resp.Message.Content)
	})
}

func TestClient_CreateEmbedding_ErrorTyped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"embedding upstream secret"}`))
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{BaseURL: server.URL})
	resp, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{
		Model:  "nomic-embed-text",
		Prompt: "test text",
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, "API error (400)", err.Error())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
	assert.NotContains(t, err.Error(), "embedding upstream secret")
}

func TestClient_Chat_SanitizedErrors(t *testing.T) {
	t.Run("criacao_da_requisicao", func(t *testing.T) {
		client := NewClient(&ClientConfig{BaseURL: "http://v6o4-create-secret\x7fapi"})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "transport error", err.Error())
		var diag interface{ SanitizedUpstreamDiagnostic() string }
		require.ErrorAs(t, err, &diag)
		assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
		assert.NotContains(t, err.Error(), "v6o4-create-secret")
	})

	t.Run("leitura_da_resposta", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tags" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(TagsResponse{})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"model":"v6o4-read-secret"`))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, hijackErr := hj.Hijack()
				if hijackErr == nil {
					_ = conn.Close()
				}
			}
		}))
		defer server.Close()

		client := NewClient(&ClientConfig{BaseURL: server.URL})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "transport error", err.Error())
		var diag interface{ SanitizedUpstreamDiagnostic() string }
		require.ErrorAs(t, err, &diag)
		assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
		assert.NotContains(t, err.Error(), "v6o4-read-secret")
	})

	t.Run("desserializacao_com_200_e_payload_invalido", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tags" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(TagsResponse{})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"m","message":{"role":"assistant","content":"ok"},"done":true,"eval_count":9999999999999999999999999999}`))
		}))
		defer server.Close()

		client := NewClient(&ClientConfig{BaseURL: server.URL})
		resp, err := client.Chat(context.Background(), &ChatRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "invalid response from gateway", err.Error())
		var diag interface{ SanitizedUpstreamDiagnostic() string }
		require.ErrorAs(t, err, &diag)
		assert.Equal(t, "invalid response from gateway", diag.SanitizedUpstreamDiagnostic())
		for _, forbidden := range []string{"9999999999999999999999999999", "eval_count", "cannot unmarshal"} {
			assert.NotContains(t, err.Error(), forbidden)
		}
	})
}
