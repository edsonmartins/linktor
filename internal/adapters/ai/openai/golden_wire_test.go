package openai

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
)

var updateWireGolden = flag.Bool("update", false, "regenerate testdata/wire_golden.json")

const (
	wireGoldenFile      = "testdata/wire_golden.json"
	wireGoldenMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"

	wireGoldenChatOK      = `{"id":"chatcmpl-golden","object":"chat.completion","created":1,"model":"golden-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	wireGoldenResponsesOK = `{"id":"resp-golden","model":"golden-model","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
)

var (
	wireGoldenPNG = []byte("\x89PNG\r\n\x1a\ngolden-png")
	wireGoldenWAV = []byte("RIFF\x18\x00\x00\x00WAVEgolden")
	wireGoldenPDF = []byte("%PDF-1.4\ngolden-pdf\n")
)

type wireGoldenScenario struct {
	message    service.Message
	wantPosts  int
	wantGets   int
	retryFirst bool
}

func wireGoldenScenarioByName(t *testing.T, name string, url func(string) string) wireGoldenScenario {
	t.Helper()
	image := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: url("/foto.png")}
	audio := service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: url("/audio.wav")}
	doc := service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "doc.pdf", URL: url("/doc.pdf")}
	tooLarge := service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: url("/doc.pdf"), SizeBytes: media.MaxMediaBytes + 1}
	invalid := service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "invalido.pdf", URL: "ftp://example.invalid/doc.pdf"}
	switch name {
	case "texto_vazio":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: ""}, wantPosts: 1}
	case "caracteres_escapados":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "ele disse \"olá\" e \\ barra <tag> & 漢字 🎧\nlinha2\ttab"}, wantPosts: 1}
	case "midia_isolada":
		return wireGoldenScenario{message: service.Message{Role: "user", Attachments: []service.MediaAttachment{image}}, wantPosts: 1, wantGets: 1}
	case "partes_mistas":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "olha os anexos", Attachments: []service.MediaAttachment{image, audio, doc}}, wantPosts: 1, wantGets: 3}
	case "degradacao_parcial":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{invalid, image, tooLarge}}, wantPosts: 1, wantGets: 1}
	case "retry":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{image, tooLarge}}, wantPosts: 2, wantGets: 1, retryFirst: true}
	default:
		t.Fatalf("cenário desconhecido: %s", name)
		return wireGoldenScenario{}
	}
}

func wireGoldenCapture(t *testing.T, style, name string) string {
	t.Helper()
	var mu sync.Mutex
	gets := 0
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		switch r.URL.Path {
		case "/foto.png":
			_, _ = w.Write(wireGoldenPNG)
		case "/audio.wav":
			_, _ = w.Write(wireGoldenWAV)
		case "/doc.pdf":
			_, _ = w.Write(wireGoldenPDF)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(mediaSrv.Close)
	sc := wireGoldenScenarioByName(t, name, func(path string) string { return mediaSrv.URL + path })

	var postMu sync.Mutex
	var bodies []string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		postMu.Lock()
		bodies = append(bodies, string(raw))
		attempt := len(bodies)
		postMu.Unlock()
		if sc.retryFirst && attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"golden-reject"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			_, _ = w.Write([]byte(wireGoldenResponsesOK))
		} else {
			_, _ = w.Write([]byte(wireGoldenChatOK))
		}
	}))
	t.Cleanup(apiSrv.Close)

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-golden-key",
		BaseURL:             apiSrv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		CustomAPIStyle:      style,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model:       "golden-model",
		MessageID:   wireGoldenMessageID,
		Messages:    []service.Message{sc.message},
		MaxTokens:   32,
		Temperature: 0.5,
	})
	require.NoError(t, err)

	postMu.Lock()
	defer postMu.Unlock()
	require.Len(t, bodies, sc.wantPosts, "POSTs do cenário %s", name)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, sc.wantGets, gets, "GETs do cenário %s", name)
	return bodies[len(bodies)-1]
}

func TestWireGolden(t *testing.T) {
	got := map[string]string{}
	for _, style := range []struct{ key, style string }{
		{"chat", ""},
		{"responses", entity.CustomAPIStyleResponses},
	} {
		for _, name := range []string{"texto_vazio", "caracteres_escapados", "midia_isolada", "partes_mistas", "degradacao_parcial", "retry"} {
			got[style.key+"/"+name] = wireGoldenCapture(t, style.style, name)
		}
	}
	if *updateWireGolden {
		raw, err := json.MarshalIndent(got, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(wireGoldenFile), 0o755))
		require.NoError(t, os.WriteFile(wireGoldenFile, append(raw, '\n'), 0o600))
	}
	raw, err := os.ReadFile(wireGoldenFile)
	require.NoError(t, err, "golden ausente: gere com -update antes da extração")
	var want map[string]string
	require.NoError(t, json.Unmarshal(raw, &want))
	require.Len(t, want, len(got))
	for key, body := range got {
		assert.Equal(t, want[key], body, "corpo HTTP congelado diverge: %s", key)
	}
}