package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nativeWiringRewriteTransport sends every non-loopback request to the local
// stub so the adapters' fixed production origins stay offline. It affects only
// the API clients (default transport); media fetches use egress.NewHTTPClient's
// own transport and remain governed by AllowLocalEndpoints.
type nativeWiringRewriteTransport struct {
	base http.RoundTripper
	host string
}

func (t nativeWiringRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if host := clone.URL.Hostname(); host != "127.0.0.1" && host != "localhost" {
		u := *clone.URL
		u.Scheme = "http"
		u.Host = t.host
		clone.URL = &u
		clone.Host = ""
	}
	return t.base.RoundTrip(clone)
}

func TestNativeProviderBuilders_ForwardAllowLocalEndpoints(t *testing.T) {
	if os.Getenv("LINKTOR_NATIVE_WIRING_CHILD") != "1" {
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$",
			"-test.timeout=90s")
		cmd.Env = append(os.Environ(), "LINKTOR_NATIVE_WIRING_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	var mu sync.Mutex
	gets := 0
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(v7intPNG)
	}))
	t.Cleanup(mediaSrv.Close)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/tags"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[]}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(apiSrv.Close)

	// This child exits after the test. Never race Ollama's async probe by restoring the transport.
	http.DefaultTransport = nativeWiringRewriteTransport{base: http.DefaultTransport, host: strings.TrimPrefix(apiSrv.URL, "http://")}

	providers := []entity.AIProviderType{
		entity.AIProviderOpenAI,
		entity.AIProviderAnthropic,
		entity.AIProviderOpenRouter,
		entity.AIProviderOllama,
		entity.AIProviderOpenCodeGo,
		entity.AIProviderOpenCodeZen,
	}
	for _, providerType := range providers {
		for _, allowLocal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/allowLocal=%t", providerType, allowLocal), func(t *testing.T) {
				mu.Lock()
				gets = 0
				mu.Unlock()

				factory := service.NewAIProviderFactory()
				registerAIProviderBuilders(factory)
				factory.SetProviderEnvConfig(service.ProviderEnvConfig{
					OllamaBaseURL:       apiSrv.URL,
					AllowLocalEndpoints: allowLocal,
				})
				factory.SetEnvCredentials(map[entity.AIProviderType]string{
					entity.AIProviderOpenAI:      "sk-wiring-openai",
					entity.AIProviderAnthropic:   "sk-wiring-anthropic",
					entity.AIProviderOpenRouter:  "sk-wiring-openrouter",
					entity.AIProviderOpenCodeGo:  "sk-wiring-opencode",
					entity.AIProviderOpenCodeZen: "sk-wiring-opencode",
				})

				provider, err := factory.Get(providerType)
				require.NoError(t, err)
				_, _ = provider.Complete(context.Background(), &service.CompletionRequest{
					Model:          "m",
					MaxTokens:      16,
					Temperature:    0.1,
					MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
					ConversationID: "conv-wiring",
					Messages: []service.Message{{
						Role: "user", Content: "olha",
						Attachments: []service.MediaAttachment{{
							Type: "image", MimeType: "image/png", Filename: "a.png",
							URL: mediaSrv.URL + "/a.png",
						}},
					}},
				})

				want := 0
				if allowLocal {
					want = 1
				}
				mu.Lock()
				got := gets
				mu.Unlock()
				assert.Equal(t, want, got, "builder deve encaminhar AllowLocalEndpoints do snapshot ao adapter")
			})
		}
	}
}
