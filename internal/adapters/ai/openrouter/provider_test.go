package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chatRequestBody mirrors the OpenAI-shaped chat request on the wire for assertions.
type chatRequestBody struct {
	Model       string            `json:"model"`
	Messages    []chatMessageBody `json:"messages"`
	MaxTokens   int               `json:"max_tokens"`
	Temperature float64           `json:"temperature"`
}

type chatMessageBody struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type embeddingRequestBody struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

const embeddingResponseJSON = `{"object":"list","data":[{"object":"embedding","embedding":[0.1,0.2,0.3],"index":0}],"model":"openai/text-embedding-3-small","usage":{"prompt_tokens":5,"total_tokens":5}}`

// newOpenRouterServer starts an httptest server routing GET /models to
// modelsHandler and every other path to apiHandler, keeping provider
// construction hermetic.
func newOpenRouterServer(t *testing.T, modelsHandler, apiHandler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			modelsHandler(w, r)
			return
		}
		apiHandler(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

// emptyCatalogHandler answers the catalog fetch with an empty catalog.
func emptyCatalogHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"data":[]}`))
}

// failHandler answers any unexpected API request with a 500 so stray requests
// fail the calling test loudly.
func failHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusInternalServerError)
}

// chatCompletionJSON builds an OpenAI-shaped completion response carrying the
// given assistant content.
func chatCompletionJSON(content, model string) []byte {
	payload, err := json.Marshal(map[string]any{
		"id":     "gen-test",
		"object": "chat.completion",
		"model":  model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": content},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20},
	})
	if err != nil {
		panic(err)
	}
	return payload
}

// completionServer returns a server whose /chat/completions answers with a
// completion carrying the given assistant content.
func completionServer(t *testing.T, content string) *httptest.Server {
	t.Helper()
	return newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON(content, "openai/gpt-4o-mini"))
	})
}

// sanitizedDiagnostic extracts the sanitized upstream diagnostic from err;
// it fails the test when the error chain exposes none.
func sanitizedDiagnostic(t *testing.T, err error) string {
	t.Helper()
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.True(t, errors.As(err, &diag), "error chain must expose SanitizedUpstreamDiagnostic() string")
	return diag.SanitizedUpstreamDiagnostic()
}

func TestNewProvider_Defaults(t *testing.T) {
	server := newOpenRouterServer(t, emptyCatalogHandler, failHandler)
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
	assert.Equal(t, "openai/gpt-4o-mini", p.DefaultModel())
	assert.Equal(t, entity.AIProviderOpenRouter, p.Name())
	assert.True(t, p.IsAvailable())

	noKey := NewProvider(&ProviderConfig{baseURL: server.URL})
	assert.False(t, noKey.IsAvailable())

	// B5-1/R6-4: a key of only spaces/tabs normalizes to empty -> unavailable.
	blankKey := NewProvider(&ProviderConfig{APIKey: " \t ", baseURL: server.URL})
	assert.False(t, blankKey.IsAvailable())
}

func TestOpenRouterProvider_AttributionHeadersWhenConfigured(t *testing.T) {
	captured := make(chan http.Header, 1)
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/chat/completions", r.URL.Path)
		captured <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON("OK", "openai/gpt-4o-mini"))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:   "sk-or-test",
		SiteURL:  "https://linktor.example",
		AppTitle: "Linktor",
		baseURL:  server.URL,
	})

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)

	h := <-captured
	assert.Equal(t, "https://linktor.example", h.Get("HTTP-Referer"))
	assert.Equal(t, "Linktor", h.Get("X-Title"))
}

func TestOpenRouterProvider_AttributionHeadersAbsentWhenNotSet(t *testing.T) {
	captured := make(chan http.Header, 1)
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/chat/completions", r.URL.Path)
		captured <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON("OK", "openai/gpt-4o-mini"))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)

	h := <-captured
	assert.Empty(t, h.Values("HTTP-Referer"))
	assert.Empty(t, h.Values("X-Title"))
}

func TestOpenRouterProvider_WithholdsEchoedEffectiveKey(t *testing.T) {
	captured := make(chan string, 1)
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		captured <- auth
		// Echo the received key back in the 401 body, as a gateway echoing a
		// bad credential would.
		key := strings.TrimPrefix(auth, "Bearer ")
		payload, _ := json.Marshal(map[string]any{
			"error": map[string]any{"code": 401, "message": "bad key " + key},
		})
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(payload)
	})
	defer server.Close()

	// B5-1: trailing spaces/tabs are trimmed by net/http on the wire; the
	// effective key must be used both to send and to redact.
	p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret \t ", baseURL: server.URL})

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)

	assert.Equal(t, "Bearer sk-or-secret", <-captured)

	var ue *upstreamerr.UpstreamError
	require.ErrorAs(t, err, &ue)
	diag := ue.SanitizedUpstreamDiagnostic()
	assert.Equal(t, "API error (401): error code 401: message withheld: free text not redactable", diag)
	assert.NotContains(t, diag, "[redacted]")
	assert.NotContains(t, diag, "bad key")
	assert.NotContains(t, diag, "sk-or-secret")
}

func TestOpenRouterProvider_Complete_MapsResponseAndDefaults(t *testing.T) {
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/chat/completions", r.URL.Path)
		var got chatRequestBody
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		assert.Equal(t, "openai/gpt-4o-mini", got.Model)
		assert.Equal(t, 64000, got.MaxTokens)
		assert.Equal(t, 0.7, got.Temperature)
		require.Len(t, got.Messages, 2)
		assert.Equal(t, "system", got.Messages[0].Role)
		assert.Equal(t, "Be helpful", got.Messages[0].Content)
		assert.Equal(t, "user", got.Messages[1].Role)
		assert.Equal(t, "Hi", got.Messages[1].Content)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON("Hello from OpenRouter", "openai/gpt-4o-mini"))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})

	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages:     []service.Message{{Role: "user", Content: "Hi"}},
		SystemPrompt: "Be helpful",
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "Hello from OpenRouter", resp.Content)
	assert.Equal(t, "openai/gpt-4o-mini", resp.Model)
	assert.Equal(t, 20, resp.TokensUsed)
	assert.Equal(t, 12, resp.PromptTokens)
	assert.Equal(t, 8, resp.CompTokens)
	assert.Equal(t, "stop", resp.FinishReason)
}

func TestOpenRouterProvider_Complete_KeepsExplicitMaxTokens(t *testing.T) {
	captured := make(chan chatRequestBody, 1)
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		var got chatRequestBody
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		captured <- got
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON("OK", "openai/gpt-4o-mini"))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages:  []service.Message{{Role: "user", Content: "Hi"}},
		MaxTokens: 512,
	})
	require.NoError(t, err)

	assert.Equal(t, 512, (<-captured).MaxTokens)
}

func TestOpenRouterProvider_Complete_SanitizesUpstreamError(t *testing.T) {
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"credits exhausted for key sk-or-secret"}}`))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL})

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)

	diag := sanitizedDiagnostic(t, err)
	assert.Equal(t, "API error (402): error code 402: message withheld: free text not redactable", diag)
	assert.NotContains(t, diag, "[redacted]")
	assert.NotContains(t, diag, "credits exhausted")
	assert.NotContains(t, diag, "sk-or-secret")
}

func TestOpenRouterProvider_InterruptedBodyKeepsStatusWithoutPublishingBody(t *testing.T) {
	const (
		apiKey = "sk-or-secret"
		marker = "unauthorized key"
	)

	tests := []struct {
		name   string
		status int
		invoke func(p *Provider) error
	}{
		{
			name:   "chat completion",
			status: http.StatusPaymentRequired,
			invoke: func(p *Provider) error {
				_, err := p.Complete(context.Background(), &service.CompletionRequest{
					Messages: []service.Message{{Role: "user", Content: "Hi"}},
				})
				return err
			},
		},
		{
			name:   "embedding",
			status: http.StatusUnauthorized,
			invoke: func(p *Provider) error {
				_, err := p.Embed(context.Background(), &service.EmbeddingRequest{
					Text:  "Hi",
					Model: "openai/text-embedding-3-small",
				})
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A valid envelope is still untrustworthy if the HTTP read fails.
			partial := []byte(`{"error":{"message":"` + marker + ` \u0073\u006b-or-secret"}}`)
			require.Less(t, len(partial), upstreamerr.MaxErrorBodyBytes)

			captured := make(chan http.Header, 1)
			server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				captured <- r.Header.Clone()
				_, _ = io.Copy(io.Discard, r.Body) // drain so the abort closes cleanly
				w.Header().Set("Content-Length", strconv.Itoa(len(partial)+64))
				w.WriteHeader(tt.status)
				_, _ = w.Write(partial)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				panic(http.ErrAbortHandler)
			})
			defer server.Close()

			// No SiteURL/AppTitle: the read limit is opt-in even without
			// attribution headers.
			p := NewProvider(&ProviderConfig{APIKey: apiKey, baseURL: server.URL})
			err := tt.invoke(p)
			require.Error(t, err)

			h := <-captured
			assert.Empty(t, h.Values("HTTP-Referer"))
			assert.Empty(t, h.Values("X-Title"))

			diag := sanitizedDiagnostic(t, err)
			assert.Contains(t, diag, "API error ("+strconv.Itoa(tt.status)+")")
			assert.Contains(t, diag, "body unavailable")
			assert.NotContains(t, diag, marker)
			assert.NotContains(t, diag, apiKey)
		})
	}
}

func TestOpenRouterProvider_OversizedBodyKeepsStatusWithoutPublishingBody(t *testing.T) {
	const apiKey = "sk-or-secret"
	body := []byte(`{"error":{"code":429,"message":"rate limited for key ` + apiKey + ` ` +
		strings.Repeat("x", upstreamerr.MaxErrorBodyBytes+1024) + `"}}`)

	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write(body)
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: apiKey, baseURL: server.URL})

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)

	var ue *upstreamerr.UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, http.StatusTooManyRequests, ue.StatusCode)
	assert.Contains(t, ue.Body, "body unavailable")
	assert.NotContains(t, ue.Body, apiKey)
}

func TestOpenRouterProvider_ModelsFromCatalog(t *testing.T) {
	server := newOpenRouterServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"openai/gpt-4o-mini"},{"id":"deepseek/deepseek-v4.1-flash-1214"}]}`))
	}, failHandler)
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
	assert.ElementsMatch(t, []string{"openai/gpt-4o-mini", "deepseek/deepseek-v4.1-flash-1214"}, p.Models())
}

func TestOpenRouterProvider_ModelsOmitEffectiveKey(t *testing.T) {
	server := newOpenRouterServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"sk-or/fixture"},{"id":"prefix/sk-or/fixture/suffix"},{"id":"sk-or\\/fixture"},{"id":"public/model"}]}`)
	}, failHandler)
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or/fixture \t", baseURL: server.URL})
	assert.Equal(t, []string{"public/model"}, p.Models())
}

func TestOpenRouterProvider_ModelsOmitURLEncodedKey(t *testing.T) {
	server := newOpenRouterServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"sk-or%2Ffixture"},{"id":"%73k-or/fixture"},{"id":"sk%2Dor%2Ffixture"},
			{"id":"sk%252Dor%252Ffixture"},{"id":"sk-or%2525252Ffixture"},{"id":"%zz/sk%2Dor%2Ffixture"},{"id":"public/model"}]}`)
	}, failHandler)
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or/fixture \t", baseURL: server.URL})
	assert.Equal(t, []string{"public/model"}, p.Models())
}

func TestOpenRouterProvider_CatalogFailureKeepsProviderUsable(t *testing.T) {
	server := newOpenRouterServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}, failHandler)
	defer server.Close()

	// Construction must not panic when the catalog fetch fails.
	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
	assert.Empty(t, p.Models())
	assert.True(t, p.IsAvailable())
}

func TestOpenRouterProvider_ListModels_ValidatesKeyFirst(t *testing.T) {
	type recordedRequest struct {
		path    string
		headers http.Header
	}
	requests := make(chan recordedRequest, 4)
	server := newOpenRouterServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- recordedRequest{r.URL.Path, r.Header.Clone()}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"openai/gpt-4o-mini"}]}`))
	}, func(w http.ResponseWriter, r *http.Request) {
		requests <- recordedRequest{r.URL.Path, r.Header.Clone()}
		w.WriteHeader(http.StatusOK)
	})

	p := NewProvider(&ProviderConfig{
		APIKey:   "sk-or-test",
		SiteURL:  "https://linktor.example",
		AppTitle: "Linktor",
		baseURL:  server.URL,
	})

	// Drain the construction-time catalog fetch; ListModels must validate the
	// key (GET /key) before the public /models step.
	construction := <-requests
	require.Equal(t, "/models", construction.path)

	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"openai/gpt-4o-mini"}, models)

	keyReq := <-requests
	assert.Equal(t, "/key", keyReq.path)
	assert.Equal(t, "Bearer sk-or-test", keyReq.headers.Get("Authorization"))
	assert.Equal(t, "https://linktor.example", keyReq.headers.Get("HTTP-Referer"))
	assert.Equal(t, "Linktor", keyReq.headers.Get("X-Title"))

	modelsReq := <-requests
	assert.Equal(t, "/models", modelsReq.path)
	assert.Empty(t, modelsReq.headers.Values("Authorization"), "the /models step is public")
}

func TestOpenRouterProvider_ListModels_KeyRejected(t *testing.T) {
	const apiKey = "sk-or-secret"
	var modelsHits int32
	server := newOpenRouterServer(t, func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&modelsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"openai/gpt-4o-mini"}]}`))
	}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":401,"message":"bad key sk-or-secret leaked gtw-secret-detail"}}`))
	})

	p := NewProvider(&ProviderConfig{APIKey: apiKey, baseURL: server.URL})
	atomic.StoreInt32(&modelsHits, 0) // the construction-time catalog fetch already happened

	models, err := p.ListModels(context.Background())
	require.Error(t, err)
	assert.Nil(t, models)
	assert.Zero(t, atomic.LoadInt32(&modelsHits), "the public /models step must not run when the key is rejected")

	assert.NotContains(t, err.Error(), apiKey)
	assert.NotContains(t, err.Error(), "gtw-secret-detail")
	var ue *upstreamerr.UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, http.StatusUnauthorized, ue.StatusCode)
	assert.NotContains(t, ue.SanitizedUpstreamDiagnostic(), "gtw-secret-detail")
}

func TestOpenRouterProvider_ListModels_ParsesModels(t *testing.T) {
	const key = "sk-or/fixture"
	type modelEntry struct {
		ID string `json:"id"`
	}
	body, err := json.Marshal(struct {
		Data []modelEntry `json:"data"`
	}{Data: []modelEntry{
		{ID: "a"},
		{ID: ""},
		{ID: key},
		{ID: "prefix/" + key + "/suffix"},
		{ID: url.PathEscape(key)},
		{ID: strings.ReplaceAll(key, "/", `\/`)},
		{ID: strings.Repeat("x", entity.MaxBotModelLength+1)},
		{ID: strings.Repeat("y", entity.MaxBotModelLength)},
	}})
	require.NoError(t, err)

	server := newOpenRouterServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Trailing spaces/tabs normalize away: the effective key is filtered too.
	p := NewProvider(&ProviderConfig{APIKey: key + " \t", baseURL: server.URL})
	models, err := p.ListModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"a", strings.Repeat("y", entity.MaxBotModelLength)}, models)
}

func TestOpenRouterProvider_Embed_Delegates(t *testing.T) {
	t.Run("success maps the response", func(t *testing.T) {
		server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/embeddings", r.URL.Path)
			var got embeddingRequestBody
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			assert.Equal(t, "openai/text-embedding-3-small", got.Model) // delegated, no default substitution
			assert.Equal(t, "Hello world", got.Input)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(embeddingResponseJSON))
		})
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
		resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{
			Text:  "Hello world",
			Model: "openai/text-embedding-3-small",
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, []float64{0.1, 0.2, 0.3}, resp.Embedding)
		assert.Equal(t, "openai/text-embedding-3-small", resp.Model)
		assert.Equal(t, 5, resp.TokensUsed)
	})

	t.Run("401 with the key in the body is sanitized", func(t *testing.T) {
		server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":401,"message":"bad key sk-or-secret"}}`))
		})
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL})
		_, err := p.Embed(context.Background(), &service.EmbeddingRequest{Text: "Hi"})
		require.Error(t, err)

		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		diag := ue.SanitizedUpstreamDiagnostic()
		assert.Equal(t, "API error (401): error code 401: message withheld: free text not redactable", diag)
		assert.NotContains(t, diag, "[redacted]")
		assert.NotContains(t, diag, "bad key")
		assert.NotContains(t, diag, "sk-or-secret")
	})
}

func TestOpenRouterProvider_BlocksCrossOriginRedirect(t *testing.T) {
	const key = "sk-or-secret"
	var targetHits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON("OK", "openai/gpt-4o-mini"))
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			emptyCatalogHandler(w, r)
			return
		}
		http.Redirect(w, r, target.URL+"/chat/completions", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	p := NewProvider(&ProviderConfig{APIKey: key, baseURL: origin.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)
	assert.Zero(t, atomic.LoadInt32(&targetHits), "redirect target must not receive the request")
	assert.NotContains(t, err.Error(), key)
	diag := sanitizedDiagnostic(t, err)
	assert.Contains(t, diag, "transport error")
	assert.NotContains(t, diag, target.URL)
	assert.NotContains(t, diag, key)
}

func TestOpenRouterProvider_TransportDiagnosticOmitsLocation(t *testing.T) {
	const location = "http://%zz/%73%6b-or-secret?private=query#private-fragment"
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	})
	p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{})
	require.Error(t, err)
	var cause *url.Error
	require.ErrorAs(t, err, &cause)
	assert.Contains(t, cause.Error(), location)
	assert.Equal(t, "OpenRouter completion failed: transport error", err.Error())
	assert.Equal(t, "transport error", sanitizedDiagnostic(t, err))
}

func TestOpenRouterProvider_TransportDiagnosticPreservesTimeout(t *testing.T) {
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(75 * time.Millisecond)
	})
	p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL, Timeout: 20 * time.Millisecond})
	_, err := p.Embed(context.Background(), &service.EmbeddingRequest{})
	require.Error(t, err)
	var cause *url.Error
	require.ErrorAs(t, err, &cause)
	assert.True(t, cause.Timeout())
	assert.Equal(t, "transport error", err.Error())
	assert.Equal(t, "transport error", sanitizedDiagnostic(t, err))
}

func TestOpenRouterProvider_Complete_RejectsKeyEcho(t *testing.T) {
	const effectiveKey = "sk-or-secret"
	for _, field := range []string{"content", "model"} {
		t.Run(field, func(t *testing.T) {
			server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				content, model := "pong", "openai/gpt-4o-mini"
				if field == "content" {
					content = key
				} else {
					model = key
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(chatCompletionJSON(content, model))
			})
			defer server.Close()

			p := NewProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: server.URL})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages: []service.Message{{Role: "user", Content: "Hi"}},
			})

			require.Error(t, err)
			assert.Nil(t, resp)
			assert.NotContains(t, err.Error(), effectiveKey)
			assert.NotContains(t, sanitizedDiagnostic(t, err), effectiveKey)
		})
	}
}

func TestOpenRouterProvider_Complete_RejectsURLEncodedKeyEcho(t *testing.T) {
	const effectiveKey = "sk-or-secret"
	encodedForms := map[string]string{
		"percent dashes":      "sk%2Dor%2Dsecret",
		"percent first chars": "%73%6B-or-secret",
		"double encoded":      "sk%252Dor%252Dsecret",
		"quadruple encoded":   "sk%2525252Dor%2525252Dsecret",
		"invalid escape":      "50% off sk%2Dor%2Dsecret",
	}
	for encodingName, encoded := range encodedForms {
		for _, field := range []string{"content", "model"} {
			t.Run(encodingName+"/"+field, func(t *testing.T) {
				server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
					content, model := "pong", "openai/gpt-4o-mini"
					if field == "content" {
						content = encoded
					} else {
						model = encoded
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(chatCompletionJSON(content, model))
				})
				defer server.Close()

				p := NewProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: server.URL})
				resp, err := p.Complete(context.Background(), &service.CompletionRequest{
					Messages: []service.Message{{Role: "user", Content: "Hi"}},
				})

				require.Error(t, err)
				assert.Nil(t, resp)
				for _, forbidden := range []string{effectiveKey, encoded} {
					assert.NotContains(t, err.Error(), forbidden)
				}
				assert.Equal(t, "response contains the API key", sanitizedDiagnostic(t, err))
			})
		}
	}

	t.Run("embedding model", func(t *testing.T) {
		const encoded = "%73k-or-secret"
		server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","embedding":[0.1],"index":0}],"model":"` + encoded + `","usage":{"prompt_tokens":1,"total_tokens":1}}`))
		})
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: effectiveKey, baseURL: server.URL})
		resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{Text: "Hi"})

		require.Error(t, err)
		assert.Nil(t, resp)
		assert.NotContains(t, err.Error(), effectiveKey)
		assert.NotContains(t, err.Error(), encoded)
		assert.Equal(t, "response contains the API key", sanitizedDiagnostic(t, err))
	})
}

func TestOpenRouterProvider_Complete_RejectsChoiceError(t *testing.T) {
	tests := []struct {
		name         string
		buildChoices func(key string) []any
		wantDiag     string
		wantAbsent   []string
	}{
		{
			name: "choice error object",
			buildChoices: func(key string) []any {
				return []any{map[string]any{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "partial"},
					"finish_reason": "stop",
					"error":         map[string]any{"code": 502, "message": "upstream failed for key " + key},
				}}
			},
			wantDiag:   "error code 502: message withheld: free text not redactable",
			wantAbsent: []string{"upstream failed"},
		},
		{
			name: "choice error string",
			buildChoices: func(key string) []any {
				return []any{map[string]any{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "partial"},
					"finish_reason": "stop",
					"error":         "bad key " + key,
				}}
			},
			wantDiag:   "message withheld: free text not redactable",
			wantAbsent: []string{"bad key"},
		},
		{
			name: "finish reason error with error object",
			buildChoices: func(key string) []any {
				return []any{map[string]any{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "partial"},
					"finish_reason": "error",
					"error":         map[string]any{"code": 502, "message": "provider failed for key " + key},
				}}
			},
			wantDiag:   "error code 502: message withheld: free text not redactable",
			wantAbsent: []string{"provider failed"},
		},
		{
			name: "finish reason error only",
			buildChoices: func(_ string) []any {
				return []any{map[string]any{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "partial"},
					"finish_reason": "error",
				}}
			},
			wantDiag: "OpenRouter choice reported an error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const effectiveKey = "sk-or-secret"
			server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				payload, err := json.Marshal(map[string]any{
					"id":      "gen-test",
					"object":  "chat.completion",
					"model":   "openai/gpt-4o-mini",
					"choices": tt.buildChoices(key),
					"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
				})
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(payload)
			})
			defer server.Close()

			p := NewProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: server.URL})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages: []service.Message{{Role: "user", Content: "Hi"}},
			})

			require.Error(t, err)
			assert.Nil(t, resp)
			assert.NotContains(t, err.Error(), effectiveKey)
			diag := sanitizedDiagnostic(t, err)
			assert.Equal(t, tt.wantDiag, diag)
			assert.NotContains(t, diag, effectiveKey)
			for _, absent := range tt.wantAbsent {
				assert.NotContains(t, diag, absent)
				assert.NotContains(t, err.Error(), absent)
			}
		})
	}
}

func TestOpenRouterProvider_ParsedErrorWithholdsDecodedKey(t *testing.T) {
	const key = `sk-"esc"`
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		payload, err := json.Marshal(map[string]any{
			"error": map[string]any{"code": 401, "message": "bad key " + key},
		})
		require.NoError(t, err)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(payload)
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: key, baseURL: server.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), key)

	diag := sanitizedDiagnostic(t, err)
	assert.Equal(t, "API error (401): error code 401: message withheld: free text not redactable", diag)
	assert.NotContains(t, diag, "[redacted]")
	assert.NotContains(t, diag, "bad key")
	assert.NotContains(t, diag, key)
}

func TestOpenRouterProvider_EnvelopeWithholdsEncodedKeys(t *testing.T) {
	const key = `sk-"esc"`
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	escaped := string(encoded[1 : len(encoded)-1])

	tests := []struct {
		name     string
		status   int
		body     string
		wantDiag string
		absent   []string
	}{
		{
			name:     "known numeric code with raw key",
			status:   http.StatusPaymentRequired,
			body:     `{"error":{"code":402,"message":"credits exhausted for key sk-or-secret"}}`,
			wantDiag: "API error (402): error code 402: message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "credits exhausted"},
		},
		{
			name:     "known string code with JSON-escaped key",
			status:   http.StatusUnauthorized,
			body:     `{"error":{"code":"invalid_key","message":"bad key ` + escaped + `"}}`,
			wantDiag: "API error (401): error code invalid_key: message withheld: free text not redactable",
			absent:   []string{key, escaped, "bad key"},
		},
		{
			name:     "known numeric code with unicode-escaped key",
			status:   http.StatusTooManyRequests,
			body:     `{"error":{"code":429,"message":"rate limited for key \u0073\u006b-or-secret"}}`,
			wantDiag: "API error (429): error code 429: message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", `\u0073\u006b`, "rate limited"},
		},
		{
			name:     "known numeric code with percent-encoded key",
			status:   http.StatusForbidden,
			body:     `{"error":{"code":403,"message":"denied for key %73%6b-or-secret"}}`,
			wantDiag: "API error (403): error code 403: message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "%73%6b", "denied"},
		},
		{
			name:     "unknown code with key in code and message",
			status:   http.StatusBadRequest,
			body:     `{"error":{"code":"sk-or-secret","message":"leaked sk-or-secret"}}`,
			wantDiag: "API error (400): message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "leaked"},
		},
		{
			name:     "unknown numeric code and type",
			status:   http.StatusBadRequest,
			body:     `{"error":{"type":"sk-or-secret","code":999,"message":"internal details"}}`,
			wantDiag: "API error (400): message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "internal details"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			defer server.Close()

			p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages: []service.Message{{Role: "user", Content: "Hi"}},
			})
			require.Error(t, err)

			diag := sanitizedDiagnostic(t, err)
			assert.Equal(t, tt.wantDiag, diag)
			for _, absent := range tt.absent {
				assert.NotContains(t, diag, absent)
				assert.NotContains(t, err.Error(), absent)
			}
		})
	}
}

func TestOpenRouterProvider_Complete_TopLevelErrorEnvelope(t *testing.T) {
	const key = `sk-"esc"`
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	escaped := string(encoded[1 : len(encoded)-1])

	tests := []struct {
		name     string
		body     string
		wantDiag string
		absent   []string
	}{
		{
			name:     "known code with raw key",
			body:     `{"error":{"code":402,"message":"credits exhausted for key sk-or-secret"}}`,
			wantDiag: "API error (200): error code 402: message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "credits exhausted"},
		},
		{
			name:     "invalid_key with unicode-escaped key",
			body:     `{"error":{"code":"invalid_key","message":"bad key \u0073\u006b-or-secret"}}`,
			wantDiag: "API error (200): error code invalid_key: message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", `\u0073\u006b`, "bad key"},
		},
		{
			name:     "known code with JSON-escaped key",
			body:     `{"error":{"code":401,"message":"bad key ` + escaped + `"}}`,
			wantDiag: "API error (200): error code 401: message withheld: free text not redactable",
			absent:   []string{key, escaped, "bad key"},
		},
		{
			name:     "unknown code with percent-encoded key",
			body:     `{"error":{"code":"sk-or-secret","message":"leaked %73%6b-or-secret"}}`,
			wantDiag: "API error (200): message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "%73%6b", "leaked"},
		},
		{
			name:     "plain string error with key",
			body:     `{"error":"bad key sk-or-secret"}`,
			wantDiag: "API error (200): message withheld: free text not redactable",
			absent:   []string{"sk-or-secret", "bad key"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.body))
			})
			defer server.Close()

			p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages: []service.Message{{Role: "user", Content: "Hi"}},
			})
			require.Error(t, err)
			assert.Nil(t, resp)

			diag := sanitizedDiagnostic(t, err)
			assert.Equal(t, tt.wantDiag, diag)
			for _, absent := range tt.absent {
				assert.NotContains(t, diag, absent)
				assert.NotContains(t, err.Error(), absent)
			}
		})
	}
}

func TestOpenRouterProvider_ClassifyIntent_TopLevelErrorEnvelope(t *testing.T) {
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"rate limited for key sk-or-secret"}}`))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-secret", baseURL: server.URL})
	result, err := p.ClassifyIntent(context.Background(), &service.IntentClassificationRequest{Message: "Hi"})
	require.Error(t, err)
	assert.Nil(t, result)

	diag := sanitizedDiagnostic(t, err)
	assert.Equal(t, "API error (200): error code 429: message withheld: free text not redactable", diag)
	assert.NotContains(t, diag, "sk-or-secret")
	assert.NotContains(t, diag, "rate limited")
}

func TestNewProvider_CatalogFailureLogOmitsURLAndCause(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	baseURL := srv.URL + "/private-gateway-path"
	srv.Close() // connection refused: net/http's error carries the URL and cause

	r, w, err := os.Pipe()
	require.NoError(t, err)
	oldStderr := os.Stderr
	os.Stderr = w
	defer func() {
		os.Stderr = oldStderr
		_ = logger.Init("error", "json")
	}()
	require.NoError(t, logger.Init("warn", "json"))

	NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: baseURL})

	os.Stderr = oldStderr
	require.NoError(t, w.Close())
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	require.NoError(t, logger.Init("error", "json"))

	logged := string(out)
	assert.Contains(t, logged, "model catalog refresh failed")
	assert.Contains(t, logged, "model catalog fetch failed")
	for _, forbidden := range []string{srv.URL, "private-gateway-path", "http://", "refused", "dial", "connect"} {
		assert.NotContains(t, logged, forbidden)
	}
}

func TestOpenRouterProvider_UnrecognizedBodyDoesNotPublishUnicodeEscapes(t *testing.T) {
	const key = "sk-or-secret"
	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"bad key \u0073\u006b-or-secret"}`))
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: key, baseURL: server.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)

	diag := sanitizedDiagnostic(t, err)
	assert.Equal(t, "API error (401): body unavailable: redaction not guaranteed", diag)
	assert.NotContains(t, err.Error(), `\u0073\u006b-or-secret`)
	assert.NotContains(t, diag, key)
}

func TestOpenRouterProvider_InterruptedMidKeyOmitsPartialKey(t *testing.T) {
	const key = "sk-or-midsecret"
	const fragment = `\u0073\u006b-or-midse\u00`
	partial := []byte(`{"error":{"message":"bad key ` + fragment)

	server := newOpenRouterServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Length", strconv.Itoa(len(partial)+64))
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write(partial)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	})
	defer server.Close()

	p := NewProvider(&ProviderConfig{APIKey: key, baseURL: server.URL})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)

	diag := sanitizedDiagnostic(t, err)
	assert.Contains(t, diag, "API error (402)")
	assert.NotContains(t, diag, "bad key")
	assert.NotContains(t, diag, fragment)
}

func TestOpenRouterProvider_ClassifyIntent_RejectsDecodedKey(t *testing.T) {
	const key = "sk-or-test"
	for name, content := range map[string]string{
		"intent":                       `{"intent":"\u0073\u006b-or-test"}`,
		"entity key":                   `{"intent":"question","entities":{"\u0073\u006b-or-test":"value"}}`,
		"entity value":                 `{"intent":"question","entities":{"field":"\u0073\u006b-or-test"}}`,
		"intent percent-encoded":       `{"intent":"%73k-or-test"}`,
		"entity value percent-encoded": `{"intent":"question","entities":{"field":"sk%2Dor-test"}}`,
		"partial decode": `{"intent":"question","entities":{"field":"\u0073\u006b-or-test"},` +
			`"confidence":"invalid"}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := NewProvider(&ProviderConfig{APIKey: key, baseURL: completionServer(t, content).URL})
			result, err := p.ClassifyIntent(context.Background(), &service.IntentClassificationRequest{})
			require.Error(t, err)
			assert.Nil(t, result)
			assert.NotContains(t, err.Error(), key)
			assert.NotContains(t, sanitizedDiagnostic(t, err), key)
		})
	}
}

func TestOpenRouterProvider_ClassifyIntent_AnalyzeSentiment(t *testing.T) {
	t.Run("intent parsed", func(t *testing.T) {
		server := completionServer(t, `{"intent":"question","confidence":0.9}`)
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
		result, err := p.ClassifyIntent(context.Background(), &service.IntentClassificationRequest{
			Message: "How do I reset my password?",
			Intents: []string{"question", "greeting"},
		})
		require.NoError(t, err)
		require.NotNil(t, result.Intent)
		assert.Equal(t, "question", result.Intent.Name)
		assert.InDelta(t, 0.9, result.Intent.Confidence, 1e-9)
	})

	t.Run("intent fallback on invalid body", func(t *testing.T) {
		server := completionServer(t, "the answer is 42")
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
		result, err := p.ClassifyIntent(context.Background(), &service.IntentClassificationRequest{
			Message: "How do I reset my password?",
			Intents: []string{"question", "greeting"},
		})
		require.NoError(t, err)
		require.NotNil(t, result.Intent)
		assert.Equal(t, "unknown", result.Intent.Name)
		assert.InDelta(t, 0.3, result.Intent.Confidence, 1e-9)
	})

	t.Run("sentiment parsed", func(t *testing.T) {
		server := completionServer(t, `{"sentiment":"positive","score":0.8,"confidence":0.9}`)
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
		result, err := p.AnalyzeSentiment(context.Background(), &service.SentimentAnalysisRequest{
			Message: "I love this product!",
		})
		require.NoError(t, err)
		assert.Equal(t, entity.SentimentPositive, result.Sentiment)
		assert.InDelta(t, 0.8, result.Score, 1e-9)
		assert.InDelta(t, 0.9, result.Confidence, 1e-9)
	})

	t.Run("sentiment fallback on invalid body", func(t *testing.T) {
		server := completionServer(t, "not a json at all")
		defer server.Close()

		p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: server.URL})
		result, err := p.AnalyzeSentiment(context.Background(), &service.SentimentAnalysisRequest{
			Message: "I love this product!",
		})
		require.NoError(t, err)
		assert.Equal(t, entity.SentimentNeutral, result.Sentiment)
		assert.InDelta(t, 0, result.Score, 1e-9)
		assert.InDelta(t, 0.5, result.Confidence, 1e-9)
	})
}

var _ service.AIProvider = (*Provider)(nil)
