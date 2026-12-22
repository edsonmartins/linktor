package ollama

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/logger"
)

const ollamaTestChatOK = `{"model":"llama3.1:8b","message":{"role":"assistant","content":"ok"},"done":true,"prompt_eval_count":10,"eval_count":5}`

// ollamaMediaServer serves fixed media payloads and counts GETs per path.
type ollamaMediaServer struct {
	mu   sync.Mutex
	gets map[string]int
	srv  *httptest.Server
}

func newOllamaMediaServer(t *testing.T, payloads map[string][]byte) *ollamaMediaServer {
	t.Helper()
	m := &ollamaMediaServer{gets: map[string]int{}}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.gets[r.URL.Path]++
		m.mu.Unlock()
		body, ok := payloads[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *ollamaMediaServer) count(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gets[path]
}

func (m *ollamaMediaServer) total() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	total := 0
	for _, n := range m.gets {
		total += n
	}
	return total
}

// ollamaChatServer answers /tags for the background availability check and
// records every POST /chat body; statuses/replies are indexed by attempt with
// the last entry repeating.
type ollamaChatServer struct {
	mu       sync.Mutex
	bodies   []string
	statuses []int
	replies  []string
	srv      *httptest.Server
}

func newOllamaChatServer(t *testing.T, statuses []int, replies []string) *ollamaChatServer {
	t.Helper()
	s := &ollamaChatServer{statuses: statuses, replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tags":
			_ = json.NewEncoder(w).Encode(TagsResponse{Models: []ModelInfo{}})
		case "/chat":
			raw, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			index := len(s.bodies)
			s.bodies = append(s.bodies, string(raw))
			status := http.StatusOK
			if len(s.statuses) > 0 {
				i := index
				if i >= len(s.statuses) {
					i = len(s.statuses) - 1
				}
				status = s.statuses[i]
			}
			reply := ollamaTestChatOK
			if len(s.replies) > 0 {
				i := index
				if i >= len(s.replies) {
					i = len(s.replies) - 1
				}
				reply = s.replies[i]
			}
			s.mu.Unlock()
			if status != http.StatusOK {
				w.WriteHeader(status)
			}
			_, _ = io.WriteString(w, reply)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ollamaChatServer) posts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bodies...)
}

func newTestOllamaProvider(baseURL string, allowLocal bool) *Provider {
	return NewProvider(&ProviderConfig{
		BaseURL:             baseURL,
		AllowLocalEndpoints: allowLocal,
		RateLimit:           100000,
	})
}

func ollamaImageAtt(url, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: name, URL: url}
}

func decodeOllamaRequest(t *testing.T, body string) ChatRequest {
	t.Helper()
	var req ChatRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	return req
}

func TestProvider_MultimodalImages(t *testing.T) {
	pngA := []byte("\x89PNG\r\n\x1a\nollama-a")
	pngB := []byte("\x89PNG\r\n\x1a\nollama-b")

	t.Run("uma_imagem", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": pngA})
		api := newOllamaChatServer(t, nil, nil)
		p := newTestOllamaProvider(api.srv.URL, true)

		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
			}},
		})
		require.NoError(t, err)
		posts := api.posts()
		require.Len(t, posts, 1)
		req := decodeOllamaRequest(t, posts[0])
		require.Len(t, req.Messages, 1)
		assert.Equal(t, "olha", req.Messages[0].Content)
		require.Len(t, req.Messages[0].Images, 1)
		assert.False(t, strings.HasPrefix(req.Messages[0].Images[0], "data:"), "sem prefixo data:")
		decoded, err := base64.StdEncoding.DecodeString(req.Messages[0].Images[0])
		require.NoError(t, err)
		assert.Equal(t, pngA, decoded)
		assert.Equal(t, 1, media.count("/a.png"))
		assert.Equal(t, 1, media.total())
	})

	t.Run("varias_imagens_ordem_preservada", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": pngA, "/b.png": pngB})
		api := newOllamaChatServer(t, nil, nil)
		p := newTestOllamaProvider(api.srv.URL, true)

		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			SystemPrompt: "seja breve",
			Messages: []service.Message{
				{Role: "assistant", Content: "historico"},
				{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{
					ollamaImageAtt(media.srv.URL+"/a.png", "a.png"),
					ollamaImageAtt(media.srv.URL+"/b.png", "b.png"),
				}},
			},
		})
		require.NoError(t, err)
		req := decodeOllamaRequest(t, api.posts()[0])
		require.Len(t, req.Messages, 3)
		assert.Equal(t, "system", req.Messages[0].Role)
		assert.Equal(t, "seja breve", req.Messages[0].Content)
		assert.Empty(t, req.Messages[0].Images)
		assert.Equal(t, "assistant", req.Messages[1].Role)
		assert.Equal(t, "historico", req.Messages[1].Content)
		assert.Empty(t, req.Messages[1].Images)
		assert.Equal(t, "user", req.Messages[2].Role)
		assert.Equal(t, "olha", req.Messages[2].Content)
		require.Len(t, req.Messages[2].Images, 2)
		assert.Equal(t, base64.StdEncoding.EncodeToString(pngA), req.Messages[2].Images[0])
		assert.Equal(t, base64.StdEncoding.EncodeToString(pngB), req.Messages[2].Images[1])
		for _, img := range req.Messages[2].Images {
			assert.False(t, strings.HasPrefix(img, "data:"), "sem prefixo data:")
		}
		assert.Equal(t, 1, media.count("/a.png"))
		assert.Equal(t, 1, media.count("/b.png"))
		assert.Equal(t, 2, media.total())
	})
}

func TestProvider_ImageMIMENotWhitelistedLocally(t *testing.T) {
	payload := []byte("BM-not-in-any-list")
	media := newOllamaMediaServer(t, map[string][]byte{"/x.bmp": payload})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, true)

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "oi",
			Attachments: []service.MediaAttachment{{
				Type: "image", MimeType: "image/bmp", Filename: "x.bmp",
				URL: media.srv.URL + "/x.bmp",
			}},
		}},
	})
	require.NoError(t, err)
	req := decodeOllamaRequest(t, api.posts()[0])
	require.Len(t, req.Messages, 1)
	assert.Equal(t, "oi", req.Messages[0].Content)
	require.Len(t, req.Messages[0].Images, 1)
	decoded, err := base64.StdEncoding.DecodeString(req.Messages[0].Images[0])
	require.NoError(t, err)
	assert.Equal(t, payload, decoded)
	assert.Equal(t, 1, media.total(), "imagem fora de whitelist local vai ao provider e ao GET")
}

func TestProvider_TextOnlyBodyUnchanged(t *testing.T) {
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, false)

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	posts := api.posts()
	require.Len(t, posts, 1)
	want := `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":false,"options":{"temperature":0.5,"num_predict":10}}`
	assert.Equal(t, want, posts[0], "corpo texto-only deve permanecer byte-idêntico")
	assert.NotContains(t, posts[0], `"images"`)
}

func TestProvider_UnsupportedMediaDegradesLocally(t *testing.T) {
	cases := []struct {
		name     string
		attType  string
		mime     string
		filename string
		kindNote string
	}{
		{"audio", "audio", "audio/wav", "a.wav", "audio"},
		{"video", "video", "video/mp4", "v.mp4", "video"},
		{"document", "document", "application/pdf", "d.pdf", "document"},
		{"desconhecido", "sticker", "image/png", "s.png", "desconhecido"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			media := newOllamaMediaServer(t, map[string][]byte{"/x": []byte("x")})
			api := newOllamaChatServer(t, nil, nil)
			p := newTestOllamaProvider(api.srv.URL, true)

			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model: "m", MaxTokens: 10, Temperature: 0.5,
				MessageID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8",
				Messages: []service.Message{{
					Role: "user", Content: "oi",
					Attachments: []service.MediaAttachment{{
						Type: tc.attType, MimeType: tc.mime, Filename: tc.filename,
						URL: media.srv.URL + "/x",
					}},
				}},
			})
			require.NoError(t, err)
			post := api.posts()[0]
			req := decodeOllamaRequest(t, post)
			require.Len(t, req.Messages, 1)
			wantNote := "oi\n[Anexo " + tc.kindNote + ` "` + tc.filename + `" não enviado ao modelo: tipo não suportado pelo provedor.]`
			assert.Equal(t, wantNote, req.Messages[0].Content)
			assert.Empty(t, req.Messages[0].Images)
			assert.NotContains(t, post, `"images"`)
			assert.Zero(t, media.total(), "tipo não suportado não pode fazer GET")
		})
	}
}

func TestOllamaDegradedLog(t *testing.T) {
	type logCase struct {
		name      string
		messageID string
		attType   string
		mime      string
		filename  string
		wantType  string // "" = campo type deve estar ausente no log
	}
	cases := []logCase{
		{"audio", "6ba7b810-9dad-11d1-80b4-00c04fd430c8", "audio", "audio/wav", "a.wav", "audio"},
		{"video", "6ba7b810-9dad-11d1-80b4-00c04fd430c9", "video", "video/mp4", "v.mp4", "video"},
		{"document", "6ba7b810-9dad-11d1-80b4-00c04fd430d0", "document", "application/pdf", "d.pdf", "document"},
		{"desconhecido", "6ba7b810-9dad-11d1-80b4-00c04fd430d1", "sticker", "image/png", "s.png", ""},
	}

	if os.Getenv("OLLAMA_DEGRADE_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOllamaDegradedLog$")
		cmd.Env = append(os.Environ(), "OLLAMA_DEGRADE_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		entries := map[string]map[string]any{}
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
			if entry["msg"] != "ai_attachment_degraded" {
				continue
			}
			msgID, _ := entry["message_id"].(string)
			entries[msgID] = entry
		}
		for _, tc := range cases {
			entry, ok := entries[tc.messageID]
			require.True(t, ok, "log ausente para %s: %s", tc.name, text)
			assert.Equal(t, "unsupported_media", entry["reason"], tc.name)
			if tc.wantType == "" {
				_, hasType := entry["type"]
				assert.False(t, hasType, "tipo desconhecido não pode emitir o campo type")
			} else {
				assert.Equal(t, tc.wantType, entry["type"], tc.name)
			}
			_, hasConversation := entry["conversation_id"]
			assert.False(t, hasConversation)
			_, hasAttachment := entry["attachment_id"]
			assert.False(t, hasAttachment)
		}
		for _, forbidden := range []string{
			"6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			"6ba7b812-9dad-11d1-80b4-00c04fd430c8",
			"v6o4_signed", "cdn.v6o4.example", "https://",
			"audio/wav", "video/mp4", "application/pdf", "image/png",
			"a.wav", "v.mp4", "d.pdf", "s.png",
			"attachment_id", "conversation_id",
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, false)
	for _, tc := range cases {
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			MessageID:      tc.messageID,
			ConversationID: "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			Messages: []service.Message{{
				Role: "user", Content: "oi",
				Attachments: []service.MediaAttachment{{
					ID:       "6ba7b812-9dad-11d1-80b4-00c04fd430c8",
					Type:     tc.attType,
					MimeType: tc.mime,
					Filename: tc.filename,
					URL:      "https://cdn.v6o4.example/" + tc.filename + "?sig=v6o4_signed",
				}},
			}},
		})
		require.NoError(t, err)
	}
}

func TestProvider_MediaFetchRespectsEgressPolicy(t *testing.T) {
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": []byte("\x89PNG\r\n\x1a\neg")})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, false) // default restritivo

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "oi",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
		}},
	})
	require.NoError(t, err)
	post := api.posts()[0]
	req := decodeOllamaRequest(t, post)
	require.Len(t, req.Messages, 1)
	assert.Contains(t, req.Messages[0].Content, "falha ao obter o arquivo")
	assert.Empty(t, req.Messages[0].Images)
	assert.NotContains(t, post, `"images"`)
	assert.Zero(t, media.total(), "default restritivo bloqueia loopback antes do GET")
}

func TestOllamaImagePartBudgetDebitsRealSize(t *testing.T) {
	payloadA := []byte("0123456789")
	payloadB := []byte("abcdefghij")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payloadA, "/b.png": payloadB})
	atts := []service.MediaAttachment{
		ollamaImageAtt(media.srv.URL+"/a.png", "a.png"),
		ollamaImageAtt(media.srv.URL+"/b.png", "b.png"),
	}

	part, cost, reason := buildImagePart(service.MediaAttachment{}, payloadA, "image/png")
	require.Empty(t, reason)
	assert.Equal(t, len(payloadA), cost, "débito é o tamanho real do anexo")
	assert.Equal(t, base64.StdEncoding.EncodeToString(payloadA), part)

	budget := &mediamap.Budget{Remaining: len(payloadA) + len(payloadB) - 1}
	prepared, err := mediamap.Prepare(context.Background(), &service.CompletionRequest{}, atts, budget,
		egress.Policy{AllowLocal: true}, mediamap.SupportsOllama, buildImagePart)
	require.NoError(t, err)
	require.Len(t, prepared.Parts, 1)
	assert.Equal(t, base64.StdEncoding.EncodeToString(payloadA), prepared.Parts[0])
	require.Len(t, prepared.Notes, 1)
	assert.Contains(t, prepared.Notes[0], "tamanho acima do limite")
	assert.Equal(t, len(payloadB)-1, budget.Remaining)
	assert.Equal(t, budget.Remaining, prepared.Remaining)
	assert.Equal(t, 1, media.count("/b.png"), "segundo anexo faz GET e excede o saldo restante")
}
