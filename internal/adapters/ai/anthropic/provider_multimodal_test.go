package anthropic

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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	anthMessageID     = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	anthConvID        = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
	anthAttachID      = "6ba7b812-9dad-11d1-80b4-00c04fd430c8"
	anthOtherAttachID = "6ba7b813-9dad-11d1-80b4-00c04fd430c8"
	anthLogEnv        = "ANTH_P3_LOG_CHILD"

	anthOKBody = `{"id":"msg_ok","type":"message","role":"assistant","model":"claude-3-5-sonnet-20241022","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}}`
)

// Fixture payloads served on GET by the media side of anthServer; the block
// data must decode back to these exact bytes.
var (
	anthJPEG = []byte("\xff\xd8\xff\xe0anthropic-jpeg")
	anthPNG  = []byte("\x89PNG\r\n\x1a\nanthropic-png")
	anthGIF  = []byte("GIF89aanthropic-gif")
	anthWebP = []byte("RIFF\x00\x00\x00\x00WEBPanthropic-webp")
	anthPDF  = []byte("%PDF-1.4\nanthropic-pdf\n")
)

// anthCall is one POST captured by anthServer.
type anthCall struct {
	method string
	path   string
	body   string
}

// anthReply is a scripted POST reply.
type anthReply struct {
	status int
	body   string
}

// anthServer is the scripted API + media server shared by the provider tests
// of this package: POST /messages answers with the next scripted reply (the
// last repeats) and records the body; GET serves the media map and counts each
// download per path, so a test proves which attachments were fetched and how
// many times.
type anthServer struct {
	mu        sync.Mutex
	calls     []anthCall
	replies   []anthReply
	postCount int
	media     map[string][]byte
	gets      map[string]int
	srv       *httptest.Server
}

func newAnthServer(t *testing.T, media map[string][]byte, replies ...anthReply) *anthServer {
	t.Helper()
	s := &anthServer{replies: replies, media: media, gets: map[string]int{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			payload, ok := s.media[r.URL.Path]
			s.gets[r.URL.Path]++
			s.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(payload)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, anthCall{method: r.Method, path: r.URL.Path, body: string(body)})
		index := s.postCount
		s.postCount++
		s.mu.Unlock()
		reply := anthReply{}
		if len(s.replies) > 0 {
			reply = s.replies[len(s.replies)-1]
			if index < len(s.replies) {
				reply = s.replies[index]
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.status != 0 && reply.status != http.StatusOK {
			w.WriteHeader(reply.status)
		}
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func newAnthProvider(serverURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "anth-test-key",
		BaseURL:             serverURL,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
	})
}

func (s *anthServer) url(path string) string { return s.srv.URL + path }

func (s *anthServer) posts() []anthCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]anthCall(nil), s.calls...)
}

func (s *anthServer) downloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

// anthWireRequest decodes a captured POST body keeping each message content as
// raw JSON, so tests assert the exact block wire shape.
type anthWireRequest struct {
	System   string `json:"system"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

func anthDecodeRequest(t *testing.T, body string) anthWireRequest {
	t.Helper()
	var req anthWireRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req
}

func anthContentBlocks(t *testing.T, raw json.RawMessage) []json.RawMessage {
	t.Helper()
	var blocks []json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &blocks), string(raw))
	return blocks
}

// anthLogEvents returns the JSON log lines of the subprocess output whose msg
// field equals msg.
func anthLogEvents(t *testing.T, output, msg string) []map[string]any {
	t.Helper()
	events := make([]map[string]any, 0)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		if event["msg"] == msg {
			events = append(events, event)
		}
	}
	return events
}

// anthLogChildOutput re-runs the named test in a subprocess with the JSON
// logger enabled and returns the combined output, so the parent test can
// assert on emitted log events (logger.Init is process-global).
func anthLogChildOutput(t *testing.T, testName, env string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$")
	cmd.Env = append(os.Environ(), env+"=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	return string(out)
}

func TestProviderMultimodalBlocks(t *testing.T) {
	cases := []struct {
		name      string
		typ       string
		declared  string
		path      string
		payload   []byte
		blockType string
		wantMIME  string
	}{
		{"jpeg", "image", "image/jpeg", "/foto.jpg", anthJPEG, "image", "image/jpeg"},
		{"png", "image", "image/png", "/foto.png", anthPNG, "image", "image/png"},
		{"gif", "image", "image/gif", "/foto.gif", anthGIF, "image", "image/gif"},
		{"webp", "image", "image/webp", "/foto.webp", anthWebP, "image", "image/webp"},
		{"jpg_alias_normalized", "image", "IMAGE/JPG; charset=binary", "/foto.jpg", anthJPEG, "image", "image/jpeg"},
		{"pdf", "document", "application/pdf", "/doc.pdf", anthPDF, "document", "application/pdf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthServer(t, map[string][]byte{tc.path: tc.payload},
				anthReply{status: http.StatusOK, body: anthOKBody})
			p := newAnthProvider(srv.srv.URL)
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model: "claude-3-5-sonnet-20241022",
				Messages: []service.Message{{
					Role:    "user",
					Content: "olha",
					Attachments: []service.MediaAttachment{{
						Type:     tc.typ,
						MimeType: tc.declared,
						Filename: "arquivo",
						URL:      srv.url(tc.path),
					}},
				}},
				MaxTokens: 32,
			})
			require.NoError(t, err)
			calls := srv.posts()
			require.Len(t, calls, 1)
			wire := anthDecodeRequest(t, calls[0].body)
			require.Len(t, wire.Messages, 1)
			blocks := anthContentBlocks(t, wire.Messages[0].Content)
			require.Len(t, blocks, 2, "text block plus media block")
			assert.Equal(t, `{"type":"text","text":"olha"}`, string(blocks[0]))

			want := `{"type":"` + tc.blockType + `","source":{"type":"base64","media_type":"` + tc.wantMIME + `","data":"` + base64.StdEncoding.EncodeToString(tc.payload) + `"}}`
			assert.Equal(t, want, string(blocks[1]))

			var block struct {
				Type   string `json:"type"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			}
			require.NoError(t, json.Unmarshal(blocks[1], &block))
			assert.Equal(t, tc.blockType, block.Type)
			assert.Equal(t, "base64", block.Source.Type)
			assert.Equal(t, tc.wantMIME, block.Source.MediaType)
			decoded, err := base64.StdEncoding.DecodeString(block.Source.Data)
			require.NoError(t, err)
			assert.Equal(t, tc.payload, decoded, "source data must decode to the GET bytes")
			assert.Equal(t, 1, srv.downloads(), "one GET for the supported attachment")
		})
	}
}

func TestProviderMultimodalUnsupportedMedia(t *testing.T) {
	if os.Getenv(anthLogEnv) == "1" {
		require.NoError(t, logger.Init("warn", "json"))
		anthRunUnsupportedMedia(t)
		return
	}
	anthRunUnsupportedMedia(t)

	text := anthLogChildOutput(t, "TestProviderMultimodalUnsupportedMedia", anthLogEnv)
	events := anthLogEvents(t, text, "ai_attachment_degraded")
	require.Len(t, events, 5, "one event per unsupported attachment")
	for _, ev := range events {
		assert.Equal(t, "unsupported_media", ev["reason"])
		assert.Equal(t, anthMessageID, ev["message_id"])
		assert.NotContains(t, ev, "conversation_id")
		assert.NotContains(t, ev, "attachment_id")
	}
	for _, forbidden := range []string{
		anthConvID, anthAttachID, anthOtherAttachID,
		"127.0.0.1", "https://", "image/bmp", "audio/wav", "application/zip", "pasta/", "anth-test-key",
	} {
		assert.NotContains(t, text, forbidden, "log must not carry URL, host, raw MIME or non-canonical ids")
	}
}

func anthRunUnsupportedMedia(t *testing.T) {
	t.Helper()
	srv := newAnthServer(t, map[string][]byte{
		"/foto.bmp":   []byte("BM-bmp"),
		"/scan.tiff":  []byte("II-tiff"),
		"/audio.wav":  []byte("RIFF-wav"),
		"/clipe.mp4":  []byte("ftypmp42"),
		"/pacote.zip": []byte("PK-zip"),
	}, anthReply{status: http.StatusOK, body: anthOKBody})
	atts := []service.MediaAttachment{
		{ID: anthAttachID, Type: "image", MimeType: "image/bmp", Filename: "pasta/foto.bmp", URL: srv.url("/foto.bmp")},
		{Type: "image", MimeType: "image/tiff", Filename: "pasta/scan.tiff", URL: srv.url("/scan.tiff")},
		{Type: "audio", MimeType: "audio/wav", Filename: "pasta/audio.wav", URL: srv.url("/audio.wav")},
		{Type: "video", MimeType: "video/mp4", Filename: "pasta/clipe.mp4", URL: srv.url("/clipe.mp4")},
		{Type: "document", MimeType: "application/zip", Filename: "pasta/pacote.zip", URL: srv.url("/pacote.zip")},
	}
	p := newAnthProvider(srv.srv.URL)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:     "claude-3-5-sonnet-20241022",
		MessageID: anthMessageID,
		Messages:  []service.Message{{Role: "user", Content: "olha", Attachments: atts}},
	})
	require.NoError(t, err)
	assert.Zero(t, srv.downloads(), "unsupported kind or MIME never triggers a GET")

	calls := srv.posts()
	require.Len(t, calls, 1)
	wire := anthDecodeRequest(t, calls[0].body)
	require.Len(t, wire.Messages, 1)
	blocks := anthContentBlocks(t, wire.Messages[0].Content)
	require.Len(t, blocks, 1, "all attachments degraded: a single text block")
	var text struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(blocks[0], &text))
	assert.Equal(t, "text", text.Type)
	assert.True(t, strings.HasPrefix(text.Text, "olha\n"), "message text preserved before the notes")
	for _, name := range []string{"pasta_foto.bmp", "pasta_scan.tiff", "pasta_audio.wav", "pasta_clipe.mp4", "pasta_pacote.zip"} {
		assert.Contains(t, text.Text, name, "note uses the sanitized filename")
	}
	assert.NotContains(t, text.Text, "pasta/", "raw path separators never reach the note")
	assert.Equal(t, 5, strings.Count(text.Text, "tipo não suportado pelo provedor"), "one provider-unsupported note per attachment")
	assert.NotContains(t, text.Text, "127.0.0.1")
}

func TestProviderMultimodalPartialDegradation(t *testing.T) {
	srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusOK, body: anthOKBody})
	p := newAnthProvider(srv.srv.URL)
	image := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png")}
	audio := service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: srv.url("/audio.wav")}
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "claude-3-5-sonnet-20241022",
		Messages: []service.Message{{
			Role:        "user",
			Content:     "olha",
			Attachments: []service.MediaAttachment{audio, image},
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, srv.downloads(), "only the supported attachment is fetched")
	calls := srv.posts()
	require.Len(t, calls, 1)
	wire := anthDecodeRequest(t, calls[0].body)
	blocks := anthContentBlocks(t, wire.Messages[0].Content)
	require.Len(t, blocks, 2, "text with the note first, media block after it")
	var text struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(blocks[0], &text))
	assert.Equal(t, "text", text.Type)
	assert.Equal(t, mediamap.CombineTextNotes("olha", []string{
		mediamap.AttachmentNote(audio, mediamap.ReasonUnsupportedMedia),
	}), text.Text)
	assert.Equal(t, `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+
		base64.StdEncoding.EncodeToString(anthPNG)+`"}}`, string(blocks[1]))
}

func TestProviderTextOnlyRepresentation(t *testing.T) {
	cases := []struct {
		name         string
		systemPrompt string
		wantSystem   string
	}{
		{"system_from_message", "", "sistema da mensagem"},
		{"explicit_system_override", "sistema explicito", "sistema explicito"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthServer(t, nil, anthReply{status: http.StatusOK, body: anthOKBody})
			p := newAnthProvider(srv.srv.URL)
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model:        "claude-3-5-sonnet-20241022",
				SystemPrompt: tc.systemPrompt,
				Messages: []service.Message{
					{Role: "system", Content: "sistema da mensagem"},
					{Role: "user", Content: "pergunta"},
					{Role: "assistant", Content: "resposta"},
					{Role: "user", Content: ""},
				},
			})
			require.NoError(t, err)
			calls := srv.posts()
			require.Len(t, calls, 1)
			wire := anthDecodeRequest(t, calls[0].body)
			assert.Equal(t, tc.wantSystem, wire.System)
			require.Len(t, wire.Messages, 3)
			assert.Equal(t, "user", wire.Messages[0].Role)
			assert.Equal(t, `[{"type":"text","text":"pergunta"}]`, string(wire.Messages[0].Content))
			assert.Equal(t, `[{"type":"text","text":"resposta"}]`, string(wire.Messages[1].Content))
			assert.Equal(t, `[{"type":"text"}]`, string(wire.Messages[2].Content), "empty content keeps the current block representation")
			assert.Zero(t, srv.downloads())
		})
	}
}
