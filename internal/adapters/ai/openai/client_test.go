package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClient(t *testing.T) {
	client := NewClient(&ClientConfig{
		APIKey: "sk-test",
	})

	require.NotNil(t, client)
	assert.Equal(t, defaultBaseURL, client.baseURL)
	assert.Equal(t, "sk-test", client.apiKey)
	assert.NotNil(t, client.httpClient)
	assert.NotNil(t, client.rateLimiter)
}

func TestNewClient_CustomConfig(t *testing.T) {
	client := NewClient(&ClientConfig{
		APIKey:  "sk-test",
		OrgID:   "org-123",
		BaseURL: "https://custom.openai.com/v1",
	})

	assert.Equal(t, "https://custom.openai.com/v1", client.baseURL)
	assert.Equal(t, "org-123", client.orgID)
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
	assert.Contains(t, models, "gpt-4-turbo-preview")
	assert.Contains(t, models, "gpt-3.5-turbo")
}

func TestClient_DefaultModel(t *testing.T) {
	client := NewClient(&ClientConfig{APIKey: "test"})
	assert.Equal(t, "gpt-4-turbo-preview", client.DefaultModel())
}

func TestClient_EmbeddingModels(t *testing.T) {
	client := NewClient(&ClientConfig{APIKey: "test"})
	models := client.EmbeddingModels()
	assert.NotEmpty(t, models)
	assert.Contains(t, models, "text-embedding-ada-002")
	assert.Contains(t, models, "text-embedding-3-small")
}

func TestClient_DefaultEmbeddingModel(t *testing.T) {
	client := NewClient(&ClientConfig{APIKey: "test"})
	assert.Equal(t, "text-embedding-ada-002", client.DefaultEmbeddingModel())
}

func TestClient_CreateChatCompletion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/chat/completions", r.URL.Path)
		assert.Equal(t, "Bearer sk-test-key", r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var req ChatCompletionRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "gpt-4-turbo-preview", req.Model)

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-123","object":"chat.completion","created":1700000000,"model":"gpt-4-turbo-preview","choices":[{"index":0,"message":{"role":"assistant","content":"Hello! How can I help you?"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "sk-test-key",
		BaseURL: server.URL,
	})

	resp, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "gpt-4-turbo-preview",
		Messages: []ChatMessage{
			{Role: "user", Content: "Hello"},
		},
		MaxTokens: 100,
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "chatcmpl-123", resp.ID)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "Hello! How can I help you?", resp.Choices[0].Message.Content)
	assert.Equal(t, "stop", resp.Choices[0].FinishReason)
	assert.Equal(t, 20, resp.Usage.TotalTokens)
}

func TestClient_CreateChatCompletion_WithOrgHeader(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "org-abc", r.Header.Get("OpenAI-Organization"))

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-org","object":"chat.completion","model":"gpt-4","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "sk-test",
		OrgID:   "org-abc",
		BaseURL: server.URL,
	})

	resp, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})

	require.NoError(t, err)
	assert.Equal(t, "chatcmpl-org", resp.ID)
}

func TestClient_CreateChatCompletion_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(APIError{
			Error: struct {
				Message string      `json:"message"`
				Type    string      `json:"type"`
				Param   interface{} `json:"param"`
				Code    interface{} `json:"code"`
			}{
				Message: "Invalid API key",
				Type:    "invalid_request_error",
			},
		})
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "bad-key",
		BaseURL: server.URL,
	})

	resp, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})

	assert.Nil(t, resp)
	require.Error(t, err)
	var statusErr *APIStatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusUnauthorized, statusErr.StatusCode, "status HTTP tipado")
	assert.EqualError(t, err, "API error (401)")
	assert.NotContains(t, err.Error(), "Invalid API key", "caminho Chat não carrega texto upstream")
}

func TestClient_CreateEmbedding(t *testing.T) {
	mockResp := EmbeddingResponse{
		Object: "list",
		Data: []EmbeddingData{
			{
				Object:    "embedding",
				Embedding: []float64{0.1, 0.2, 0.3, 0.4, 0.5},
				Index:     0,
			},
		},
		Model: "text-embedding-ada-002",
		Usage: Usage{
			PromptTokens: 5,
			TotalTokens:  5,
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/embeddings", r.URL.Path)
		assert.Equal(t, "Bearer sk-embed-key", r.Header.Get("Authorization"))

		var req EmbeddingRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "text-embedding-ada-002", req.Model)
		assert.Equal(t, "Hello world", req.Input)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockResp)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "sk-embed-key",
		BaseURL: server.URL,
	})

	resp, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{
		Model: "text-embedding-ada-002",
		Input: "Hello world",
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "text-embedding-ada-002", resp.Model)
	require.Len(t, resp.Data, 1)
	assert.Len(t, resp.Data[0].Embedding, 5)
	assert.Equal(t, 5, resp.Usage.TotalTokens)
}

func TestNewClient_GlobalProviderUsesDefaultTransport(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "sk-test"})
	require.Nil(t, p.client.httpClient.Transport, "default transport preserves ProxyFromEnvironment")
}

func requireRequestModel(t *testing.T, r *http.Request, want string) {
	t.Helper()
	var body ChatCompletionRequest
	if assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
		assert.Equal(t, want, body.Model)
	}
}

// newHeaderCaptureServer serves requests while capturing each request's
// headers (r.Header.Clone) and answering with a minimal valid completion.
func newHeaderCaptureServer(t *testing.T, captured chan<- http.Header) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-headers","object":"chat.completion","model":"gpt-4","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`)
	}))
}

func TestClient_CreateChatCompletion_ExtraHeadersApplied(t *testing.T) {
	captured := make(chan http.Header, 1)
	server := newHeaderCaptureServer(t, captured)
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
		ExtraHeaders: map[string]string{
			"HTTP-Referer": "https://app.example",
			"X-Title":      "Linktor",
		},
	})

	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)

	h := <-captured
	assert.Equal(t, "https://app.example", h.Get("HTTP-Referer"))
	assert.Equal(t, "Linktor", h.Get("X-Title"))
}

func TestClient_CreateChatCompletion_ExtraHeadersLoseToFixedHeaders(t *testing.T) {
	captured := make(chan http.Header, 1)
	server := newHeaderCaptureServer(t, captured)
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "sk-test",
		OrgID:   "org-real",
		BaseURL: server.URL,
		ExtraHeaders: map[string]string{
			"Content-Type":        "text/plain",
			"Authorization":       "Bearer evil",
			"OpenAI-Organization": "evil-org",
		},
	})

	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)

	h := <-captured
	assert.Equal(t, []string{"application/json"}, h.Values("Content-Type"))
	assert.Equal(t, []string{"Bearer sk-test"}, h.Values("Authorization"))
	assert.Equal(t, []string{"org-real"}, h.Values("OpenAI-Organization"))
}

func TestClient_CreateChatCompletion_ExtraHeadersCannotSetReservedHeaders(t *testing.T) {
	captured := make(chan http.Header, 1)
	server := newHeaderCaptureServer(t, captured)
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:  "sk-test",
		BaseURL: server.URL,
		ExtraHeaders: map[string]string{
			"Content-Type":        "text/plain",
			"Authorization":       "Bearer evil",
			"OpenAI-Organization": "evil-org",
		},
	})

	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)

	h := <-captured
	assert.Empty(t, h.Values("OpenAI-Organization"))
	assert.Equal(t, []string{"application/json"}, h.Values("Content-Type"))
	assert.Equal(t, []string{"Bearer sk-test"}, h.Values("Authorization"))
}

func TestClient_CreateChatCompletion_NilExtraHeadersUnchanged(t *testing.T) {
	captured := make(chan http.Header, 2)
	server := newHeaderCaptureServer(t, captured)
	defer server.Close()

	nilClient := NewClient(&ClientConfig{
		APIKey:       "sk-test",
		BaseURL:      server.URL,
		ExtraHeaders: nil,
	})
	baselineClient := NewClient(&ClientConfig{
		APIKey:       "sk-test",
		BaseURL:      server.URL,
		ExtraHeaders: map[string]string{},
	})

	req := &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	}
	_, err := nilClient.CreateChatCompletion(context.Background(), req)
	require.NoError(t, err)
	_, err = baselineClient.CreateChatCompletion(context.Background(), req)
	require.NoError(t, err)

	nilHeaders := <-captured
	baselineHeaders := <-captured
	assert.Equal(t, nilHeaders, baselineHeaders)
	assert.Equal(t, []string{"application/json"}, nilHeaders.Values("Content-Type"))
	assert.Equal(t, []string{"Bearer sk-test"}, nilHeaders.Values("Authorization"))
	assert.Empty(t, nilHeaders.Values("OpenAI-Organization"))
}

// interruptedBodyFragment is the body fragment written by the truncated-body
// servers below: it stays below the 64-byte test limit and is not valid JSON,
// so non-200 handling reports the raw bytes.
const interruptedBodyFragment = "upstream-error-body"

// newTruncatedBodyServer answers with status while declaring a Content-Length
// larger than the fragment it writes, so the client sees an interrupted body:
// the read fails with io.ErrUnexpectedEOF after the fragment.
func newTruncatedBodyServer(status int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(status)
		w.Write([]byte(interruptedBodyFragment))
	}))
}

// callChatCompletion and callEmbedding invoke the two endpoints that share
// the response-reading path, so the tests below vary only client config.
func callChatCompletion(client *Client) error {
	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model:    "gpt-4",
		Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	return err
}

func callEmbedding(client *Client) error {
	_, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{
		Model: "text-embedding-ada-002",
		Input: "Hi",
	})
	return err
}

func TestClient_OKDecodeErrorRespectsDedicatedOptIn(t *testing.T) {
	const value = "123456789012345678901234567890"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"usage":{"total_tokens":`+value+`}}`)
	}))
	defer server.Close()

	for _, tt := range []struct {
		name string
		call func(*Client) error
	}{
		{"chat", callChatCompletion},
		{"embedding", callEmbedding},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dedicated := NewClient(&ClientConfig{BaseURL: server.URL, DecodeChoiceErrors: true})
			err := tt.call(dedicated)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), value)
			var cause *json.UnmarshalTypeError
			require.ErrorAs(t, err, &cause)
			assert.Contains(t, cause.Value, value)

			legacy := NewClient(&ClientConfig{BaseURL: server.URL})
			legacyErr := tt.call(legacy)
			require.ErrorAs(t, legacyErr, &cause)
			assert.Contains(t, cause.Value, value)
			assert.EqualError(t, legacyErr, "unmarshal response: "+cause.Error())
		})
	}
}

func TestClient_OKOversizedBodyRespectsDedicatedOptIn(t *testing.T) {
	const limit = 8 << 20
	body := `{"choices":[]}` + strings.Repeat(" ", limit)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	var readBytes int64
	dedicated := NewClient(&ClientConfig{BaseURL: server.URL, DecodeChoiceErrors: true})
	dedicated.httpClient.Transport = &countingRoundTripper{base: http.DefaultTransport, readBytes: &readBytes}
	require.EqualError(t, callChatCompletion(dedicated), "gateway response exceeds size limit")
	assert.EqualValues(t, limit+1, readBytes)

	legacy := NewClient(&ClientConfig{BaseURL: server.URL})
	require.NoError(t, callChatCompletion(legacy))
}

// countingRoundTripper delegates to base and wraps the response body so every
// byte the client reads is accounted for. Reads happen in the caller's
// goroutine, so the counter needs no synchronization.
type countingRoundTripper struct {
	base      http.RoundTripper
	readBytes *int64
}

func (t *countingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &countingBody{ReadCloser: resp.Body, readBytes: t.readBytes}
	return resp, nil
}

type countingBody struct {
	io.ReadCloser
	readBytes *int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	*b.readBytes += int64(n)
	return n, err
}

// TestClient_NonOK_InterruptedBody covers a non-200 response whose declared
// Content-Length is larger than the fragment written (interrupted body):
// chat native (limit 0) returns the typed status without reading the body;
// chat with the read limit and embeddings keep their sanitized/legacy flows.
func TestClient_NonOK_InterruptedBody(t *testing.T) {
	tests := []struct {
		name   string
		status int
		limit  int64
		chat   bool
	}{
		{"chat legacy 502", http.StatusBadGateway, 0, true},
		{"chat legacy 401", http.StatusUnauthorized, 0, true},
		{"chat limited 502", http.StatusBadGateway, 64, true},
		{"chat limited 401", http.StatusUnauthorized, 64, true},
		{"embedding legacy 502", http.StatusBadGateway, 0, false},
		{"embedding legacy 401", http.StatusUnauthorized, 0, false},
		{"embedding limited 502", http.StatusBadGateway, 64, false},
		{"embedding limited 401", http.StatusUnauthorized, 64, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTruncatedBodyServer(tt.status)
			defer server.Close()

			// ExtraHeaders stays nil: the read limit is independent of it.
			client := NewClient(&ClientConfig{
				APIKey:             "sk-test",
				BaseURL:            server.URL,
				ErrorBodyReadLimit: tt.limit,
			})

			var err error
			if tt.chat {
				err = callChatCompletion(client)
			} else {
				err = callEmbedding(client)
			}
			require.Error(t, err)
			assert.NotContains(t, err.Error(), interruptedBodyFragment)
			switch {
			case tt.chat && tt.limit == 0:
				var statusErr *APIStatusError
				require.ErrorAs(t, err, &statusErr, "status tipado mesmo com corpo truncado")
				assert.Equal(t, tt.status, statusErr.StatusCode)
				assert.EqualError(t, err, "API error ("+strconv.Itoa(tt.status)+")")
				assert.NotContains(t, err.Error(), "read response")
			case tt.chat:
				assert.EqualError(t, err, "API error ("+strconv.Itoa(tt.status)+"): body unavailable: redaction not guaranteed")
			case tt.limit == 0:
				assert.True(t, strings.HasPrefix(err.Error(), "read response: "), "got %q", err.Error())
				assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
				assert.NotContains(t, err.Error(), "API error")
			default:
				assert.EqualError(t, err, "API error ("+strconv.Itoa(tt.status)+"): body unavailable: redaction not guaranteed")
			}
		})
	}
}

// TestClient_NonOK_OversizedBody covers a non-200 body far above the limit:
// the client must read only the limit bytes and not publish the prefix.
func TestClient_NonOK_OversizedBody(t *testing.T) {
	const limit = 64
	fullBody := strings.Repeat("A", 200) // well above the test limit

	tests := []struct {
		name string
		call func(*Client) error
	}{
		{"chat", callChatCompletion},
		{"embedding", callEmbedding},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusTooManyRequests)
				w.Write([]byte(fullBody))
			}))
			defer server.Close()

			client := NewClient(&ClientConfig{
				APIKey:             "sk-test",
				BaseURL:            server.URL,
				ErrorBodyReadLimit: limit,
			})
			var readBytes int64
			client.httpClient.Transport = &countingRoundTripper{base: http.DefaultTransport, readBytes: &readBytes}

			err := tt.call(client)
			require.Error(t, err)
			assert.EqualError(t, err, "API error (429): body unavailable: redaction not guaranteed")
			assert.Equal(t, int64(limit), readBytes, "only the limit bytes may be read from the body")
		})
	}
}

// TestClient_OK_InterruptedBodyStillReturnsReadError pins that the opt-in
// does not change the success path: a truncated 200 body still fails with
// the legacy read error even with a positive limit.
func TestClient_RestrictRedirects_CrossOrigin(t *testing.T) {
	tests := []struct {
		name       string
		restricted bool
		wantErr    bool
		wantHits   int32
	}{
		{name: "legacy default follows redirect", restricted: false, wantErr: false, wantHits: 1},
		{name: "opt-in blocks redirect", restricted: true, wantErr: true, wantHits: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var targetHits int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&targetHits, 1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"chatcmpl-headers","object":"chat.completion","model":"gpt-4","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`)
			}))
			defer target.Close()

			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/chat/completions", http.StatusTemporaryRedirect)
			}))
			defer origin.Close()

			client := NewClient(&ClientConfig{
				APIKey:            "sk-test",
				BaseURL:           origin.URL,
				RestrictRedirects: tt.restricted,
			})
			err := callChatCompletion(client)

			if tt.wantErr {
				require.Error(t, err)
				assert.EqualError(t, err, "transport error")
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantHits, atomic.LoadInt32(&targetHits))
		})
	}
}

func TestClient_NonOK_ChatTypedEmbeddingLegacy(t *testing.T) {
	const raw = `{"detail":"body containing \u0073\u006b-test"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(raw))
	}))
	defer server.Close()

	t.Run("chat_status_tipado_sem_conteudo_upstream", func(t *testing.T) {
		client := NewClient(&ClientConfig{APIKey: "sk-test", BaseURL: server.URL})
		err := callChatCompletion(client)
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusUnauthorized, statusErr.StatusCode)
		assert.EqualError(t, err, "API error (401)")
		assert.NotContains(t, err.Error(), raw, "caminho Chat não incorpora o corpo bruto")
		assert.NotContains(t, err.Error(), "detail")
	})

	t.Run("embedding_preserva_corpo_bruto_legacy", func(t *testing.T) {
		client := NewClient(&ClientConfig{APIKey: "sk-test", BaseURL: server.URL})
		assert.EqualError(t, callEmbedding(client), "API error (401): "+raw,
			"Embeddings mantém cobertura independente do comportamento legado")
	})
}

func TestClient_RestrictRedirects_AllowsSameOrigin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat/completions" {
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-headers","object":"chat.completion","model":"gpt-4","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	client := NewClient(&ClientConfig{
		APIKey:            "sk-test",
		BaseURL:           server.URL,
		RestrictRedirects: true,
	})
	require.NoError(t, callChatCompletion(client))
}

func TestClient_OK_InterruptedBodyStillReturnsReadError(t *testing.T) {
	tests := []struct {
		name string
		call func(*Client) error
	}{
		{"chat", callChatCompletion},
		{"embedding", callEmbedding},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTruncatedBodyServer(http.StatusOK)
			defer server.Close()

			client := NewClient(&ClientConfig{
				APIKey:             "sk-test",
				BaseURL:            server.URL,
				ErrorBodyReadLimit: 64,
			})

			err := tt.call(client)
			require.Error(t, err)
			assert.True(t, strings.HasPrefix(err.Error(), "read response: "), "got %q", err.Error())
			assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
		})
	}
}
