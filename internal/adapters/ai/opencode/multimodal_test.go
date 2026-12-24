package opencode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

var (
	testPNG = []byte("\x89PNG\r\n\x1a\nopencode-png")
	testWAV = []byte("RIFF\x18\x00\x00\x00WAVEopencode-audio")
	testPDF = []byte("%PDF-1.4\nopencode-pdf\n")
	testMP4 = []byte("\x00\x00\x00\x18ftypmp42opencode-video")
)

type capturedChatPost struct {
	body   string
	header http.Header
}

type multimodalFixture struct {
	t        *testing.T
	mu       sync.Mutex
	gets     int
	getsAuth int
	posts    []capturedChatPost
	mediaSrv *httptest.Server
	apiSrv   *httptest.Server
}

// newMultimodalFixture starts a media server serving mediaPayloads by path and
// an API server whose /models answers an empty catalog; every other request is
// captured (body + headers) and delegated to api when non-nil, otherwise the
// server answers okChatBody.
func newMultimodalFixture(t *testing.T, mediaPayloads map[string][]byte, api func(http.ResponseWriter, *http.Request, int, string)) *multimodalFixture {
	t.Helper()
	f := &multimodalFixture{t: t}
	f.mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.gets++
		if r.Header.Get("Authorization") != "" {
			f.getsAuth++
		}
		f.mu.Unlock()
		body, ok := mediaPayloads[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(f.mediaSrv.Close)
	f.apiSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.posts = append(f.posts, capturedChatPost{body: string(raw), header: r.Header.Clone()})
		attempt := len(f.posts)
		f.mu.Unlock()
		if api != nil {
			api(w, r, attempt, string(raw))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	}))
	t.Cleanup(f.apiSrv.Close)
	return f
}

func (f *multimodalFixture) mediaURL(path string) string { return f.mediaSrv.URL + path }

func (f *multimodalFixture) provider(allowLocal bool) *Provider {
	f.t.Helper()
	return NewGoProvider(&ProviderConfig{
		APIKey:              "sk-oc-test",
		baseURL:             f.apiSrv.URL,
		AllowLocalEndpoints: allowLocal,
	})
}

func (f *multimodalFixture) providerWithTimeout(allowLocal bool, timeout time.Duration) *Provider {
	f.t.Helper()
	return NewGoProvider(&ProviderConfig{
		APIKey:              "sk-oc-test",
		baseURL:             f.apiSrv.URL,
		AllowLocalEndpoints: allowLocal,
		Timeout:             timeout,
	})
}

func (f *multimodalFixture) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func (f *multimodalFixture) getAuthCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.getsAuth
}

func (f *multimodalFixture) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *multimodalFixture) postBodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.posts))
	for i, p := range f.posts {
		out[i] = p.body
	}
	return out
}

func (f *multimodalFixture) postHeaders() []http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]http.Header, len(f.posts))
	for i, p := range f.posts {
		out[i] = p.header
	}
	return out
}

type wireChatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func decodeWireMessages(t *testing.T, body string) []wireChatMessage {
	t.Helper()
	var req struct {
		Messages []wireChatMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req.Messages
}

func contentString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	require.NoError(t, json.Unmarshal(raw, &s), "content deve ser string: %s", raw)
	return s
}

func contentParts(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(raw, &parts), "content deve ser array de partes: %s", raw)
	return parts
}

func requestWithAttachments(content string, atts ...service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:          "m",
		MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		ConversationID: "conv-1",
		Messages:       []service.Message{{Role: "user", Content: content, Attachments: atts}},
		MaxTokens:      64,
		Temperature:    0.5,
	}
}

func imageAttachment(url, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: name, URL: url}
}

// captureWarnLogs swaps the package logger for a JSON warn logger writing to a
// pipe and returns a stop function that restores the logger and returns the
// captured text. Tests in this package are sequential; do not mark tests that
// use it as parallel.
func captureWarnLogs(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	oldStderr := os.Stderr
	os.Stderr = w
	require.NoError(t, logger.Init("warn", "json"))
	stopped := false
	t.Cleanup(func() {
		if stopped {
			return
		}
		os.Stderr = oldStderr
		_ = w.Close()
		_ = r.Close()
		_ = logger.Init("error", "json")
	})
	return func() string {
		if stopped {
			return ""
		}
		stopped = true
		os.Stderr = oldStderr
		require.NoError(t, w.Close())
		_ = logger.Init("error", "json")
		out, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		return string(out)
	}
}

// withAdmission swaps the process-wide admission for the duration of one test
// (tests in this package are sequential) so limit and retry-hold checks are
// deterministic and independent from other media completions.
func withAdmission(t *testing.T, a *mediamap.Admission) {
	t.Helper()
	old := mediamap.DefaultAdmission
	mediamap.DefaultAdmission = a
	t.Cleanup(func() { mediamap.DefaultAdmission = old })
}

func TestOpencodeMultimodalPayloadByType(t *testing.T) {
	payloads := map[string][]byte{
		"/foto.png":  testPNG,
		"/audio.wav": testWAV,
		"/doc.pdf":   testPDF,
		"/video.mp4": testMP4,
		"/note.txt":  []byte("nota"),
	}
	f := newMultimodalFixture(t, payloads, nil)
	req := requestWithAttachments("olha os anexos",
		imageAttachment(f.mediaURL("/foto.png"), "foto.png"),
		service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: f.mediaURL("/audio.wav")},
		service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "doc.pdf", URL: f.mediaURL("/doc.pdf")},
		service.MediaAttachment{Type: "video", MimeType: "video/mp4", Filename: "video.mp4", URL: f.mediaURL("/video.mp4")},
		service.MediaAttachment{Type: "sticker", MimeType: "text/plain", Filename: "a/b.txt", URL: f.mediaURL("/note.txt")},
	)
	req.SystemPrompt = "Seja útil"
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	assert.Equal(t, 5, f.getCount(), "um GET único por anexo")
	assert.Zero(t, f.getAuthCount(), "download de mídia não envia credencial")
	require.Equal(t, 1, f.postCount())

	messages := decodeWireMessages(t, f.postBodies()[0])
	require.Len(t, messages, 2)
	assert.Equal(t, "system", messages[0].Role)
	assert.Equal(t, "Seja útil", contentString(t, messages[0].Content))
	assert.Equal(t, "user", messages[1].Role)
	want := []map[string]any{
		{"type": "text", "text": "olha os anexos"},
		{"type": "image_url", "image_url": map[string]any{
			"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG),
		}},
		{"type": "input_audio", "input_audio": map[string]any{
			"data":   base64.StdEncoding.EncodeToString(testWAV),
			"format": "wav",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(testPDF),
			"filename":  "doc.pdf",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(testMP4),
			"filename":  "video.mp4",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("nota")),
			"filename":  "a_b.txt",
		}},
	}
	assert.Equal(t, want, contentParts(t, messages[1].Content))
}

func TestOpencodeMultimodalMediaOnlyOmitsTextPart(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), requestWithAttachments("", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	require.Equal(t, 1, f.getCount())
	messages := decodeWireMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := contentParts(t, messages[0].Content)
	require.Len(t, parts, 1)
	assert.Equal(t, "image_url", parts[0]["type"])
}

func TestOpencodeMultimodalTextOnlyByteIdentical(t *testing.T) {
	f := newMultimodalFixture(t, nil, nil)
	req := &service.CompletionRequest{
		Model:          "m",
		MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		ConversationID: "conv-1",
		SystemPrompt:   "Seja útil",
		Messages: []service.Message{
			{Role: "user", Content: `olá "mundo" <tag> &`},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "final\nlinha2"},
		},
		MaxTokens:   512,
		Temperature: 0.25,
	}
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	require.Equal(t, 1, f.postCount())
	want := `{"model":"m","messages":[{"role":"system","content":"Seja útil"},{"role":"user","content":"olá \"mundo\" \u003ctag\u003e \u0026"},{"role":"assistant","content":"ok"},{"role":"user","content":"final\nlinha2"}],"max_tokens":512,"temperature":0.25}`
	assert.Equal(t, want, f.postBodies()[0], "texto-only preserva a representação original byte a byte")
	assert.Zero(t, f.getCount())
}

func TestOpencodeMultimodalSessionHeaders(t *testing.T) {
	buildProvider := func(f *multimodalFixture, goVariant bool) *Provider {
		cfg := &ProviderConfig{APIKey: "sk-oc-test", baseURL: f.apiSrv.URL, AllowLocalEndpoints: true}
		if goVariant {
			return NewGoProvider(cfg)
		}
		return NewZenProvider(cfg)
	}

	t.Run("Go com conversa reutiliza a sessão", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		assert.Equal(t, []string{"conv-1"}, headers[0].Values(sessionHeader))
	})

	t.Run("Zen com conversa envia a sessão", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, false)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		assert.Equal(t, []string{"conv-1"}, headers[0].Values(sessionHeader))
	})

	t.Run("Go sem conversa gera UUID por completion", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, true)
		req := requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png"))
		req.ConversationID = ""
		_, err := p.Complete(context.Background(), req)
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		vals := headers[0].Values(sessionHeader)
		require.Len(t, vals, 1, "Go envia sessão em toda completion")
		_, err = uuid.Parse(vals[0])
		require.NoError(t, err, "sessão %q deve ser UUID", vals[0])
	})

	t.Run("Zen sem conversa omite a sessão", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := buildProvider(f, false)
		req := requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png"))
		req.ConversationID = ""
		_, err := p.Complete(context.Background(), req)
		require.NoError(t, err)
		headers := f.postHeaders()
		require.Len(t, headers, 1)
		assert.Empty(t, headers[0].Values(sessionHeader))
	})
}

func TestOpencodeMultimodalDegradation(t *testing.T) {
	t.Run("motivos fechados, nota no prompt e log sem vazamento", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{
			"/ok.png":    testPNG,
			"/empty.wav": []byte{},
			"/doc.pdf":   testPDF,
		}, nil)
		atts := []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"},
			{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: f.mediaURL("/doc.pdf"), SizeBytes: media.MaxMediaBytes + 1},
			{Type: "audio", MimeType: "audio/wav", Filename: "vazio.wav", URL: f.mediaURL("/empty.wav")},
			{Type: "document", MimeType: "application/pdf", Filename: "sumido.pdf", URL: f.mediaURL("/sumido.pdf")},
			imageAttachment(f.mediaURL("/ok.png"), "ok.png"),
		}
		logs := captureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", atts...))
		require.NoError(t, err)
		logged := logs()

		assert.Equal(t, 3, f.getCount(), "URL inválida e SizeBytes acima do teto não fazem GET")
		require.Equal(t, 1, f.postCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		parts := contentParts(t, messages[0].Content)
		require.Len(t, parts, 2)
		wantText := "olha\n" +
			`[Anexo image "invalido.png" não enviado ao modelo: URL inválida.]` + "\n" +
			`[Anexo document "grande.pdf" não enviado ao modelo: tamanho acima do limite.]` + "\n" +
			`[Anexo audio "vazio.wav" não enviado ao modelo: arquivo vazio.]` + "\n" +
			`[Anexo document "sumido.pdf" não enviado ao modelo: falha ao obter o arquivo.]`
		assert.Equal(t, map[string]any{"type": "text", "text": wantText}, parts[0])
		assert.Equal(t, "image_url", parts[1]["type"])

		assert.Equal(t, 4, strings.Count(logged, `"msg":"ai_attachment_degraded"`))
		for _, want := range []string{
			`"reason":"invalid_url"`,
			`"reason":"too_large"`,
			`"reason":"empty_download"`,
			`"reason":"fetch_failed"`,
			`"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`,
		} {
			assert.Contains(t, logged, want)
		}
		for _, forbidden := range []string{
			"unsupported_media", "sk-oc-test", "ftp://", f.mediaSrv.URL,
			"invalido.png", "grande.pdf", "vazio.wav", "sumido.pdf", "ok.png",
			base64.StdEncoding.EncodeToString(testPNG), "data:",
		} {
			assert.NotContains(t, logged, forbidden)
		}
	})

	t.Run("todos degradados preservam content string", func(t *testing.T) {
		f := newMultimodalFixture(t, nil, nil)
		p := f.provider(true)
		invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"}
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", invalid))
		require.NoError(t, err)
		assert.Zero(t, f.getCount())
		require.Equal(t, 1, f.postCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		assert.Equal(t, "olha\n[Anexo image \"invalido.png\" não enviado ao modelo: URL inválida.]", contentString(t, messages[0].Content))
	})

	t.Run("tipo desconhecido é enviado como file sem unsupported_media", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/fig.png": testPNG}, nil)
		logs := captureWarnLogs(t)
		p := f.provider(true)
		att := service.MediaAttachment{Type: "sticker", MimeType: "image/png", Filename: "fig.png", URL: f.mediaURL("/fig.png")}
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", att))
		require.NoError(t, err)
		logged := logs()
		assert.Equal(t, 1, f.getCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		parts := contentParts(t, messages[0].Content)
		require.Len(t, parts, 2)
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{
				"file_data": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG),
				"filename":  "fig.png",
			},
		}, parts[1])
		assert.NotContains(t, logged, "unsupported_media")
		assert.NotContains(t, logged, `"msg":"ai_attachment_degraded"`)
	})
}

func TestOpencodeMultimodalEgressPolicy(t *testing.T) {
	t.Run("default restritivo bloqueia mídia local sem GET", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		logs := captureWarnLogs(t)
		p := f.provider(false)
		resp, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		assert.Equal(t, "pong", resp.Content)
		assert.Zero(t, f.getCount(), "AllowLocalEndpoints false bloqueia o dial antes do GET")
		require.Equal(t, 1, f.postCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		assert.Equal(t, "olha\n[Anexo image \"foto.png\" não enviado ao modelo: falha ao obter o arquivo.]", contentString(t, messages[0].Content))
		assert.Contains(t, logs(), `"reason":"fetch_failed"`)
	})

	t.Run("AllowLocalEndpoints habilita o GET de mídia local", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, nil)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		assert.Equal(t, 1, f.getCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		parts := contentParts(t, messages[0].Content)
		require.Len(t, parts, 2)
		assert.Equal(t, "image_url", parts[1]["type"])
	})
}

func TestOpencodeAdmissionBlocksBeyondLimitAndCancelsViaContext(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	f := newMultimodalFixture(t, map[string][]byte{"/a.png": testPNG}, nil)
	release, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	defer release()

	p := f.provider(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/a.png"), "a.png")))
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("Complete não podia prosseguir com a admissão cheia: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	err = <-done
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, f.getCount(), "nenhum GET antes da admissão")
	assert.Zero(t, f.postCount(), "nenhum POST antes da admissão")
}

func TestOpencodeAdmissionTextOnlyNeverAcquires(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	f := newMultimodalFixture(t, nil, nil)
	release, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	defer release()

	p := f.provider(true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := p.Complete(ctx, requestWithAttachments("oi"))
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	assert.Equal(t, 1, f.postCount())
	assert.Zero(t, f.getCount(), "texto-only não faz GET nem adquire admissão")
}

func TestOpencodeAdmissionTwoConversationsMediaConcurrent(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(2))
	arrived := make(chan struct{}, 2)
	unblock := make(chan struct{})
	f := newMultimodalFixture(t, map[string][]byte{"/a.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		arrived <- struct{}{}
		<-unblock
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	})
	var once sync.Once
	releaseResponses := func() { once.Do(func() { close(unblock) }) }
	t.Cleanup(releaseResponses)

	p := f.provider(true)
	errs := make(chan error, 2)
	for _, conv := range []string{"conv-1", "conv-2"} {
		req := requestWithAttachments("olha", imageAttachment(f.mediaURL("/a.png"), "a.png"))
		req.ConversationID = conv
		go func(r *service.CompletionRequest) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := p.Complete(ctx, r)
			errs <- err
		}(req)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("as duas conversas com mídia não foram admitidas em paralelo")
		}
	}
	releaseResponses()
	for i := 0; i < 2; i++ {
		require.NoError(t, <-errs)
	}
	assert.Equal(t, 2, f.getCount())
	assert.Equal(t, 2, f.postCount())
}
