package openrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/stretchr/testify/require"
)

// TestOpenRouterProvider_TextOnlyPayloadByteIdentical pins the text-only
// request wire: without attachments the body is byte-identical to the
// historical payload (content string) and the response Content string is
// returned intact, with no media GET.
func TestOpenRouterProvider_TextOnlyPayloadByteIdentical(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read chat completion body: %v", err)
			}
			mu.Lock()
			bodies = append(bodies, string(body))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	var req service.CompletionRequest
	require.NoError(t, json.Unmarshal([]byte(`{
		"model":"modelo-1","max_tokens":10,"temperature":0.2,"system_prompt":"sys",
		"messages":[{"role":"user","content":"hi"}]
	}`), &req))

	p := NewProvider(&ProviderConfig{APIKey: "sk-or-test", baseURL: srv.URL, DefaultModel: "modelo-1"})
	resp, err := p.Complete(context.Background(), &req)
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Content, "resposta Content string intacta")

	mu.Lock()
	got := append([]string(nil), bodies...)
	mu.Unlock()
	require.Len(t, got, 1, "expected exactly one POST /chat/completions call")
	require.Equal(t,
		`{"model":"modelo-1","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"max_tokens":10,"temperature":0.2}`,
		got[0])
}
