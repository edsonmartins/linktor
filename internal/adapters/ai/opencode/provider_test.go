package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sessionHeader is the gateway routing header; the Go gateway requires it on
// every chat completion, Zen treats it as optional (issue #8).
const sessionHeader = "x-opencode-session"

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

// newOpencodeServer starts an httptest server routing GET /models to
// modelsHandler and every other path to apiHandler, keeping provider
// construction hermetic.
func newOpencodeServer(t *testing.T, modelsHandler, apiHandler http.HandlerFunc) *httptest.Server {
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
func chatCompletionJSON(content string) []byte {
	return chatCompletionJSONWithModel(content, "")
}

// chatCompletionJSONWithModel builds the same completion response with an
// explicit gateway model (empty string leaves the field blank).
func chatCompletionJSONWithModel(content, model string) []byte {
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
	return newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(chatCompletionJSON(content))
	})
}

// goProvider returns a Go provider pointed at baseURL (test override).
func goProvider(baseURL string) *Provider {
	return NewGoProvider(&ProviderConfig{APIKey: "sk-oc-test", baseURL: baseURL})
}

// zenProvider returns a Zen provider pointed at baseURL (test override).
func zenProvider(baseURL string) *Provider {
	return NewZenProvider(&ProviderConfig{APIKey: "sk-oc-test", baseURL: baseURL})
}

func TestVariantBaseURLs(t *testing.T) {
	assert.Equal(t, "https://opencode.ai/zen/go/v1", goBaseURL)
	assert.Equal(t, "https://opencode.ai/zen/v1", zenBaseURL)
}

func TestGoProvider_SessionPolicy(t *testing.T) {
	t.Run("stable session for a conversation", func(t *testing.T) {
		captured := make(chan http.Header, 2)
		srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
			captured <- r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(chatCompletionJSON("pong"))
		})

		p := goProvider(srv.URL)
		for i := 0; i < 2; i++ {
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:       []service.Message{{Role: "user", Content: "Hi"}},
				ConversationID: "conv-1",
			})
			require.NoError(t, err)
		}
		for i := 0; i < 2; i++ {
			h := <-captured
			assert.Equal(t, []string{"conv-1"}, h.Values(sessionHeader), "call %d must reuse the conversation session", i+1)
		}
	})

	t.Run("synthetic session per request without conversation", func(t *testing.T) {
		captured := make(chan http.Header, 2)
		srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
			captured <- r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(chatCompletionJSON("pong"))
		})

		p := goProvider(srv.URL)
		for i := 0; i < 2; i++ {
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages: []service.Message{{Role: "user", Content: "Hi"}},
			})
			require.NoError(t, err)
		}
		var sessions []string
		for i := 0; i < 2; i++ {
			h := <-captured
			vals := h.Values(sessionHeader)
			require.Len(t, vals, 1, "Go must send a session header on every request")
			_, err := uuid.Parse(vals[0])
			require.NoError(t, err, "session header %q must be a parseable UUID", vals[0])
			sessions = append(sessions, vals[0])
		}
		assert.NotEqual(t, sessions[0], sessions[1], "each conversation-less request is its own session")
	})
}

func TestZenProvider_SessionPolicy(t *testing.T) {
	t.Run("omits session without conversation", func(t *testing.T) {
		captured := make(chan http.Header, 1)
		srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
			captured <- r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(chatCompletionJSON("pong"))
		})

		p := zenProvider(srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Messages:       []service.Message{{Role: "user", Content: "Hi"}},
			ConversationID: "",
		})
		require.NoError(t, err) // issue #8: the gateway answers 200 without the header

		h := <-captured
		assert.Empty(t, h.Values(sessionHeader))
	})

	t.Run("sends session with conversation", func(t *testing.T) {
		captured := make(chan http.Header, 1)
		srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
			captured <- r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(chatCompletionJSON("pong"))
		})

		p := zenProvider(srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Messages:       []service.Message{{Role: "user", Content: "Hi"}},
			ConversationID: "conv-1",
		})
		require.NoError(t, err)

		h := <-captured
		assert.Equal(t, []string{"conv-1"}, h.Values(sessionHeader))
	})
}

func TestGoProvider_ClassifyIntent_SentimentSessionPolicy(t *testing.T) {
	tests := []struct {
		name        string
		build       func(baseURL string) *Provider
		wantSession bool
	}{
		{name: "Go sends a synthetic session", build: goProvider, wantSession: true},
		{name: "Zen omits the session", build: zenProvider, wantSession: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := make(chan http.Header, 2)
			srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				captured <- r.Header.Clone()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(chatCompletionJSON(`{"intent":"question","confidence":0.9}`))
			})

			p := tt.build(srv.URL)

			// Neither request carries a conversation: Go must still send a
			// synthetic session, Zen must omit the header.
			_, err := p.ClassifyIntent(context.Background(), &service.IntentClassificationRequest{
				Message: "How do I reset my password?",
				Intents: []string{"question", "greeting"},
			})
			require.NoError(t, err)
			_, err = p.AnalyzeSentiment(context.Background(), &service.SentimentAnalysisRequest{
				Message: "I love this product!",
			})
			require.NoError(t, err)

			for i := 0; i < 2; i++ {
				h := <-captured
				vals := h.Values(sessionHeader)
				if tt.wantSession {
					require.Len(t, vals, 1, "call %d must carry a session header", i+1)
					_, uuidErr := uuid.Parse(vals[0])
					require.NoError(t, uuidErr, "session header %q must be a parseable UUID", vals[0])
				} else {
					assert.Empty(t, vals, "call %d must omit the session header", i+1)
				}
			}
		})
	}
}

func TestOpencodeProvider_Complete_MapsResponseAndDefaults(t *testing.T) {
	tests := []struct {
		name      string
		build     func(baseURL string) *Provider
		wantModel string
	}{
		{name: "Go", build: goProvider, wantModel: "deepseek-v4.1-flash"},
		{name: "Zen", build: zenProvider, wantModel: "deepseek-v4.1-flash-free"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				var got chatRequestBody
				require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
				assert.Equal(t, tt.wantModel, got.Model)
				assert.Equal(t, 64000, got.MaxTokens)
				assert.Equal(t, 0.7, got.Temperature)
				require.Len(t, got.Messages, 2)
				assert.Equal(t, "system", got.Messages[0].Role)
				assert.Equal(t, "Be helpful", got.Messages[0].Content)
				assert.Equal(t, "user", got.Messages[1].Role)
				assert.Equal(t, "Hi", got.Messages[1].Content)
				w.Header().Set("Content-Type", "application/json")
				// The request carries no model (the provider sends the variant
				// default); the gateway answers with its own model, which
				// Complete must map to the result (openai/provider.go:146).
				_, _ = w.Write(chatCompletionJSONWithModel("pong", "modelo-real-do-gateway"))
			})

			p := tt.build(srv.URL)
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:     []service.Message{{Role: "user", Content: "Hi"}},
				SystemPrompt: "Be helpful",
			})
			require.NoError(t, err)
			require.NotNil(t, resp)
			assert.Equal(t, "pong", resp.Content)
			assert.Equal(t, "modelo-real-do-gateway", resp.Model)
			assert.Equal(t, 20, resp.TokensUsed)
			assert.Equal(t, 12, resp.PromptTokens)
			assert.Equal(t, 8, resp.CompTokens)
			assert.Equal(t, "stop", resp.FinishReason)
		})
	}
}

func TestOpencodeProvider_Complete_KeepsExplicitMaxTokens(t *testing.T) {
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: goProvider},
		{name: "Zen", build: zenProvider},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := make(chan chatRequestBody, 1)
			srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
				var got chatRequestBody
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
				captured <- got
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(chatCompletionJSON("pong"))
			})

			p := tt.build(srv.URL)
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Messages:  []service.Message{{Role: "user", Content: "Hi"}},
				MaxTokens: 512,
			})
			require.NoError(t, err)

			assert.Equal(t, 512, (<-captured).MaxTokens)
		})
	}
}

func TestOpencodeProvider_Complete_RejectsKeyEcho(t *testing.T) {
	const effectiveKey = "sk-oc-secret"
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{
			name: "Go",
			build: func(baseURL string) *Provider {
				return NewGoProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: baseURL})
			},
		},
		{
			name: "Zen",
			build: func(baseURL string) *Provider {
				return NewZenProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: baseURL})
			},
		},
	}
	echoFields := []string{"content", "model"}
	for _, tt := range tests {
		for _, field := range echoFields {
			t.Run(tt.name+"/"+field, func(t *testing.T) {
				srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, r *http.Request) {
					key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
					content, model := "pong", "modelo"
					if field == "content" {
						content = key
					} else {
						model = key
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(chatCompletionJSONWithModel(content, model))
				})

				p := tt.build(srv.URL)
				resp, err := p.Complete(context.Background(), &service.CompletionRequest{
					Messages: []service.Message{{Role: "user", Content: "Hi"}},
				})

				require.Error(t, err)
				assert.Nil(t, resp)
				assert.NotContains(t, err.Error(), effectiveKey)
				var diag interface{ SanitizedUpstreamDiagnostic() string }
				require.ErrorAs(t, err, &diag)
				assert.NotContains(t, diag.SanitizedUpstreamDiagnostic(), effectiveKey)
			})
		}
	}
}

func TestOpencodeProvider_Complete_RejectsURLEncodedKeyEcho(t *testing.T) {
	const effectiveKey = "sk-oc-secret"
	encodedForms := map[string]string{
		"percent dashes":      "sk%2Doc%2Dsecret",
		"percent first chars": "%73%6B-oc-secret",
		"double encoded":      "sk%252Doc%252Dsecret",
		"quadruple encoded":   "sk%2525252Doc%2525252Dsecret",
		"invalid escape":      "50% off sk%2Doc%2Dsecret",
	}
	builders := map[string]func(baseURL string) *Provider{
		"Go": func(baseURL string) *Provider {
			return NewGoProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: baseURL})
		},
		"Zen": func(baseURL string) *Provider {
			return NewZenProvider(&ProviderConfig{APIKey: effectiveKey + " \t ", baseURL: baseURL})
		},
	}
	for builderName, build := range builders {
		for encodingName, encoded := range encodedForms {
			for _, field := range []string{"content", "model"} {
				t.Run(builderName+"/"+encodingName+"/"+field, func(t *testing.T) {
					srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
						content, model := "pong", "modelo"
						if field == "content" {
							content = encoded
						} else {
							model = encoded
						}
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write(chatCompletionJSONWithModel(content, model))
					})

					p := build(srv.URL)
					resp, err := p.Complete(context.Background(), &service.CompletionRequest{
						Messages: []service.Message{{Role: "user", Content: "Hi"}},
					})

					require.Error(t, err)
					assert.Nil(t, resp)
					for _, forbidden := range []string{effectiveKey, encoded} {
						assert.NotContains(t, err.Error(), forbidden)
					}
					var diag interface{ SanitizedUpstreamDiagnostic() string }
					require.ErrorAs(t, err, &diag)
					assert.Equal(t, "response contains the API key", diag.SanitizedUpstreamDiagnostic())
				})
			}
		}
	}
}

func TestOpencodeProvider_ClassifyIntent_RejectsDecodedKey(t *testing.T) {
	const key = "sk-oc-test"
	for name, content := range map[string]string{
		"intent":                       `{"intent":"\u0073\u006b-oc-test"}`,
		"entity key":                   `{"intent":"question","entities":{"\u0073\u006b-oc-test":"value"}}`,
		"entity value":                 `{"intent":"question","entities":{"field":"\u0073\u006b-oc-test"}}`,
		"intent percent-encoded":       `{"intent":"%73k-oc-test"}`,
		"entity value percent-encoded": `{"intent":"question","entities":{"field":"sk%2Doc-test"}}`,
		"partial decode": `{"intent":"question","entities":{"field":"\u0073\u006b-oc-test"},` +
			`"confidence":"invalid"}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := goProvider(completionServer(t, content).URL)
			result, err := p.ClassifyIntent(context.Background(), &service.IntentClassificationRequest{})
			require.Error(t, err)
			assert.Nil(t, result)
			assert.NotContains(t, err.Error(), key)
			var diag interface{ SanitizedUpstreamDiagnostic() string }
			require.ErrorAs(t, err, &diag)
			assert.NotContains(t, diag.SanitizedUpstreamDiagnostic(), key)
		})
	}
}

func TestOpencodeProvider_ClassifyIntent_AnalyzeSentiment(t *testing.T) {
	t.Run("intent parsed", func(t *testing.T) {
		srv := completionServer(t, `{"intent":"question","confidence":0.9}`)

		p := goProvider(srv.URL)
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
		srv := completionServer(t, "the answer is 42")

		p := goProvider(srv.URL)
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
		srv := completionServer(t, `{"sentiment":"positive","score":0.8,"confidence":0.9}`)

		p := goProvider(srv.URL)
		result, err := p.AnalyzeSentiment(context.Background(), &service.SentimentAnalysisRequest{
			Message: "I love this product!",
		})
		require.NoError(t, err)
		assert.Equal(t, entity.SentimentPositive, result.Sentiment)
		assert.InDelta(t, 0.8, result.Score, 1e-9)
		assert.InDelta(t, 0.9, result.Confidence, 1e-9)
	})

	t.Run("sentiment fallback on invalid body", func(t *testing.T) {
		srv := completionServer(t, "not a json at all")

		p := goProvider(srv.URL)
		result, err := p.AnalyzeSentiment(context.Background(), &service.SentimentAnalysisRequest{
			Message: "I love this product!",
		})
		require.NoError(t, err)
		assert.Equal(t, entity.SentimentNeutral, result.Sentiment)
		assert.InDelta(t, 0, result.Score, 1e-9)
		assert.InDelta(t, 0.5, result.Confidence, 1e-9)
	})
}

func TestOpencodeProvider_Embed_NotSupported(t *testing.T) {
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: goProvider},
		{name: "Zen", build: zenProvider},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newOpencodeServer(t, emptyCatalogHandler, failHandler)

			p := tt.build(srv.URL)
			resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{Text: "Hi"})
			require.Error(t, err)
			assert.Nil(t, resp)
			assert.Contains(t, err.Error(), "embeddings are not supported")
		})
	}
}

func TestOpencodeProvider_ModelsFromCatalog(t *testing.T) {
	srv := newOpencodeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-v4.1-flash"},{"id":"glm-5.3"}]}`))
	}, failHandler)

	p := goProvider(srv.URL)
	assert.ElementsMatch(t, []string{"deepseek-v4.1-flash", "glm-5.3"}, p.Models())
}

func TestOpencodeProvider_ModelsOmitEffectiveKey(t *testing.T) {
	srv := newOpencodeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"sk-oc/fixture"},{"id":"prefix/sk-oc/fixture/suffix"},{"id":"sk-oc\\/fixture"},{"id":"public-model"}]}`)
	}, failHandler)

	p := NewGoProvider(&ProviderConfig{APIKey: "sk-oc/fixture \t", baseURL: srv.URL})
	assert.Equal(t, []string{"public-model"}, p.Models())
}

func TestOpencodeProvider_ModelsOmitURLEncodedKey(t *testing.T) {
	srv := newOpencodeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"sk-oc%2Ffixture"},{"id":"%73k-oc/fixture"},{"id":"sk%2Doc%2Ffixture"},
			{"id":"sk%252Doc%252Ffixture"},{"id":"sk-oc%2525252Ffixture"},{"id":"%zz/sk%2Doc%2Ffixture"},{"id":"public-model"}]}`)
	}, failHandler)

	builders := map[string]func(baseURL string) *Provider{
		"Go": func(baseURL string) *Provider {
			return NewGoProvider(&ProviderConfig{APIKey: "sk-oc/fixture \t", baseURL: baseURL})
		},
		"Zen": func(baseURL string) *Provider {
			return NewZenProvider(&ProviderConfig{APIKey: "sk-oc/fixture \t", baseURL: baseURL})
		},
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			p := build(srv.URL)
			assert.Equal(t, []string{"public-model"}, p.Models())
		})
	}
}

func TestOpencodeProvider_CatalogFailureKeepsProviderUsable(t *testing.T) {
	srv := newOpencodeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}, failHandler)

	// Construction must not panic when the catalog fetch fails.
	p := goProvider(srv.URL)
	assert.Empty(t, p.Models())
	assert.True(t, p.IsAvailable())
}

func TestOpencodeProvider_ListModels_RequestShape(t *testing.T) {
	type capturedRequest struct {
		method  string
		path    string
		headers http.Header
	}
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: goProvider},
		{name: "Zen", build: zenProvider},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := make(chan capturedRequest, 4)
			srv := newOpencodeServer(t, func(w http.ResponseWriter, r *http.Request) {
				captured <- capturedRequest{r.Method, r.URL.Path, r.Header.Clone()}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-v4.1-flash"}]}`))
			}, failHandler)

			p := tt.build(srv.URL)
			// Drain the construction-time catalog fetch (public, no credential).
			construction := <-captured
			assert.Empty(t, construction.headers.Values("Authorization"))

			models, err := p.ListModels(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []string{"deepseek-v4.1-flash"}, models)

			list := <-captured
			assert.Equal(t, http.MethodGet, list.method)
			assert.Equal(t, "/models", list.path)
			assert.Equal(t, "Bearer sk-oc-test", list.headers.Get("Authorization"))
			assert.Equal(t, "linktor/1.0", list.headers.Get("User-Agent"))
		})
	}
}

func TestOpencodeProvider_ListModels_ParsesAndFilters(t *testing.T) {
	const key = `sk-oc"key/`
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
		{ID: ""},
		{ID: strings.Repeat("x", entity.MaxBotModelLength+1)},
	}})
	require.NoError(t, err)

	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: func(baseURL string) *Provider {
			return NewGoProvider(&ProviderConfig{APIKey: key, baseURL: baseURL})
		}},
		{name: "Zen", build: func(baseURL string) *Provider {
			return NewZenProvider(&ProviderConfig{APIKey: key, baseURL: baseURL})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newOpencodeServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(body)
			}, failHandler)

			p := tt.build(srv.URL)
			models, err := p.ListModels(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []string{"keep-me"}, models)
		})
	}
}

func TestOpencodeProvider_ListModels_RejectsNon200(t *testing.T) {
	const apiKey = "sk-oc-secret"
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: func(baseURL string) *Provider {
			return NewGoProvider(&ProviderConfig{APIKey: apiKey, baseURL: baseURL})
		}},
		{name: "Zen", build: func(baseURL string) *Provider {
			return NewZenProvider(&ProviderConfig{APIKey: apiKey, baseURL: baseURL})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newOpencodeServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"type":"AuthError","message":"bad key sk-oc-secret leaked gtw-secret-detail"}}`))
			}, failHandler)

			p := tt.build(srv.URL)
			models, err := p.ListModels(context.Background())
			assert.Nil(t, models)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), apiKey)
			assert.NotContains(t, err.Error(), "gtw-secret-detail")
			var diag interface{ SanitizedUpstreamDiagnostic() string }
			require.ErrorAs(t, err, &diag)
			assert.Equal(t, "API error (401): AuthError: message withheld: free text not redactable", diag.SanitizedUpstreamDiagnostic())
		})
	}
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

	NewGoProvider(&ProviderConfig{APIKey: "sk-oc-test", baseURL: baseURL})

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

func TestProvider_CatalogFetchSendsUAWithoutAuth(t *testing.T) {
	tests := []struct {
		name  string
		build func(baseURL string) *Provider
	}{
		{name: "Go", build: goProvider},
		{name: "Zen", build: zenProvider},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := make(chan http.Header, 1)
			srv := newOpencodeServer(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				captured <- r.Header.Clone()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[]}`))
			}, failHandler)

			// The construction fetches the catalog; the fetch is public.
			tt.build(srv.URL)

			h := <-captured
			assert.Equal(t, "linktor/1.0", h.Get("User-Agent"))
			assert.Empty(t, h.Values("Authorization"), "the catalog is public: no credential may be sent")
		})
	}
}

func TestProvider_ChatTimeoutConfigurable(t *testing.T) {
	srv := newOpencodeServer(t, emptyCatalogHandler, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(okChatBody))
	})

	p := NewGoProvider(&ProviderConfig{APIKey: "sk", baseURL: srv.URL, Timeout: 20 * time.Millisecond})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Messages: []service.Message{{Role: "user", Content: "Hi"}},
	})

	require.Error(t, err)
	var urlErr *url.Error
	require.ErrorAs(t, err, &urlErr)
	assert.True(t, urlErr.Timeout(), "expected a timeout error, got %v", err)
}

func TestOpencodeProvider_IsAvailableUsesEffectiveKey(t *testing.T) {
	srv := newOpencodeServer(t, emptyCatalogHandler, failHandler)

	t.Run("whitespace-only key normalizes to empty", func(t *testing.T) {
		goP := NewGoProvider(&ProviderConfig{APIKey: " \t ", baseURL: srv.URL})
		assert.False(t, goP.IsAvailable(), "B5-1: effective key empty -> unavailable")
		zenP := NewZenProvider(&ProviderConfig{APIKey: " \t ", baseURL: srv.URL})
		assert.False(t, zenP.IsAvailable())
	})

	t.Run("effective key is available", func(t *testing.T) {
		goP := NewGoProvider(&ProviderConfig{APIKey: "sk-oc-test", baseURL: srv.URL})
		assert.True(t, goP.IsAvailable())
		zenP := NewZenProvider(&ProviderConfig{APIKey: "sk-oc-test", baseURL: srv.URL})
		assert.True(t, zenP.IsAvailable())
	})
}

func TestProvider_Name(t *testing.T) {
	srv := newOpencodeServer(t, emptyCatalogHandler, failHandler)

	goP := goProvider(srv.URL)
	assert.Equal(t, entity.AIProviderOpenCodeGo, goP.Name())
	zenP := zenProvider(srv.URL)
	assert.Equal(t, entity.AIProviderOpenCodeZen, zenP.Name())
}

// Both variants share one Provider type implementing service.AIProvider.
var _ service.AIProvider = (*Provider)(nil)
