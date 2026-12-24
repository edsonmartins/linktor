package openrouter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

var (
	orTestPNG = []byte("\x89PNG\r\n\x1a\nopenrouter-png")
	orTestWAV = []byte("RIFF\x18\x00\x00\x00WAVEopenrouter-audio")
	orTestPDF = []byte("%PDF-1.4\nopenrouter-openrouter-pdf\n")
	orTestMP4 = []byte("\x00\x00\x00\x18ftypmp42openrouter-video")
	orChatOK  = chatCompletionJSON("ok", "openai/gpt-4o-mini")
)

type orMultimodalFixture struct {
	t        *testing.T
	mu       sync.Mutex
	gets     map[string]int
	totalGet int
	getsAuth int
	posts    []string
	mediaSrv *httptest.Server
	apiSrv   *httptest.Server
}

// newORMultimodalFixture starts a media server serving mediaPayloads by path
// and an API server whose /models answers an empty catalog; every POST is
// captured and delegated to api when non-nil, otherwise the server answers
// orChatOK.
func newORMultimodalFixture(t *testing.T, mediaPayloads map[string][]byte, api func(w http.ResponseWriter, r *http.Request, attempt int, body string)) *orMultimodalFixture {
	t.Helper()
	f := &orMultimodalFixture{t: t, gets: map[string]int{}}
	f.mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.totalGet++
		f.gets[r.URL.Path]++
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
		if r.Method == http.MethodGet && r.URL.Path == "/models" {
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
		f.posts = append(f.posts, string(raw))
		attempt := len(f.posts)
		f.mu.Unlock()
		if api != nil {
			api(w, r, attempt, string(raw))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	}))
	t.Cleanup(f.apiSrv.Close)
	return f
}

func (f *orMultimodalFixture) mediaURL(path string) string { return f.mediaSrv.URL + path }

func (f *orMultimodalFixture) provider(allowLocal bool) *Provider {
	f.t.Helper()
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-or-test",
		baseURL:             f.apiSrv.URL,
		AllowLocalEndpoints: allowLocal,
	})
}

func (f *orMultimodalFixture) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.totalGet
}

func (f *orMultimodalFixture) getCountFor(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[path]
}

func (f *orMultimodalFixture) getAuthCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.getsAuth
}

func (f *orMultimodalFixture) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *orMultimodalFixture) postBodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.posts))
	copy(out, f.posts)
	return out
}

type orWireMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func orDecodeMessages(t *testing.T, body string) []orWireMessage {
	t.Helper()
	var req struct {
		Messages []orWireMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req.Messages
}

func orContentString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	require.NoError(t, json.Unmarshal(raw, &s), "content deve ser string: %s", raw)
	return s
}

func orContentParts(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(raw, &parts), "content deve ser array de partes: %s", raw)
	return parts
}

func orRequestWithAttachments(content string, atts ...service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:       "openai/gpt-4o-mini",
		MessageID:   "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		Messages:    []service.Message{{Role: "user", Content: content, Attachments: atts}},
		MaxTokens:   64,
		Temperature: 0.5,
	}
}

func orImageAttachment(url, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: name, URL: url}
}

// orCaptureWarnLogs swaps the package logger for a JSON warn logger writing to
// a pipe and returns a stop function that restores the logger and returns the
// captured text. Tests in this package are sequential; do not mark tests that
// use it as parallel.
func orCaptureWarnLogs(t *testing.T) func() string {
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

func TestOpenRouterMultimodalPayloadByType(t *testing.T) {
	payloads := map[string][]byte{
		"/foto.png":  orTestPNG,
		"/audio.wav": orTestWAV,
		"/doc.pdf":   orTestPDF,
		"/video.mp4": orTestMP4,
		"/note.txt":  []byte("nota"),
	}
	f := newORMultimodalFixture(t, payloads, nil)
	req := orRequestWithAttachments("olha os anexos",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png"),
		service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: f.mediaURL("/audio.wav")},
		service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "pasta/doc.pdf", URL: f.mediaURL("/doc.pdf")},
		service.MediaAttachment{Type: "video", MimeType: "video/mp4", Filename: "video.mp4", URL: f.mediaURL("/video.mp4")},
		service.MediaAttachment{Type: "sticker", MimeType: "text/plain", Filename: "a/b.txt", URL: f.mediaURL("/note.txt")},
	)
	req.SystemPrompt = "Seja útil"
	req.Messages = append([]service.Message{{Role: "assistant", Content: "histórico"}}, req.Messages...)
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content, "resposta Content string intacta")
	assert.Equal(t, 5, f.getCount(), "um GET único por anexo")
	assert.Zero(t, f.getAuthCount(), "download de mídia não envia credencial")
	require.Equal(t, 1, f.postCount())

	body := f.postBodies()[0]
	messages := orDecodeMessages(t, body)
	require.Len(t, messages, 3)
	assert.Equal(t, "system", messages[0].Role)
	assert.Equal(t, "Seja útil", orContentString(t, messages[0].Content))
	assert.Equal(t, "assistant", messages[1].Role)
	assert.Equal(t, "histórico", orContentString(t, messages[1].Content), "histórico permanece string")
	assert.Equal(t, "user", messages[2].Role)
	want := []map[string]any{
		{"type": "text", "text": "olha os anexos"},
		{"type": "image_url", "image_url": map[string]any{
			"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(orTestPNG),
		}},
		{"type": "input_audio", "input_audio": map[string]any{
			"data":   base64.StdEncoding.EncodeToString(orTestWAV),
			"format": "wav",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(orTestPDF),
			"filename":  "pasta_doc.pdf",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(orTestMP4),
			"filename":  "video.mp4",
		}},
		{"type": "file", "file": map[string]any{
			"file_data": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("nota")),
			"filename":  "a_b.txt",
		}},
	}
	assert.Equal(t, want, orContentParts(t, messages[2].Content))
	assert.NotContains(t, body, f.mediaURL("/"))
	assert.NotContains(t, body, "pasta/doc.pdf")
	assert.NotContains(t, body, "a/b.txt")
}

func TestOpenRouterMultimodalMediaOnlyOmitsTextPart(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), orRequestWithAttachments("", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	require.Equal(t, 1, f.getCount())
	messages := orDecodeMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := orContentParts(t, messages[0].Content)
	require.Len(t, parts, 1)
	assert.Equal(t, "image_url", parts[0]["type"])
	_, hasText := parts[0]["text"]
	assert.False(t, hasText, "parte de mídia não carrega a chave text")
}

func TestOpenRouterMultimodalRealDebit(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nopenrouter-debit")
	f := newORMultimodalFixture(t, map[string][]byte{
		"/a.png": png,
		"/b.png": png,
		"/c.png": png,
	}, nil)
	first := orImageAttachment(f.mediaURL("/a.png"), "a.png")
	second := orImageAttachment(f.mediaURL("/b.png"), "b.png")
	second.SizeBytes = media.MaxMediaBytes - 5
	third := orImageAttachment(f.mediaURL("/c.png"), "c.png")
	p := f.provider(true)
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", first, second, third))
	require.NoError(t, err)

	assert.Equal(t, 2, f.getCount(), "o anexo acima do saldo restante (débito real) não faz GET")
	assert.Equal(t, 1, f.getCountFor("/a.png"))
	assert.Zero(t, f.getCountFor("/b.png"))
	assert.Equal(t, 1, f.getCountFor("/c.png"))
	require.Equal(t, 1, f.postCount())
	messages := orDecodeMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := orContentParts(t, messages[0].Content)
	require.Len(t, parts, 3, "texto com a nota do b.png + partes a.png e c.png")
	assert.Equal(t, "text", parts[0]["type"])
	text, _ := parts[0]["text"].(string)
	assert.Contains(t, text, "olha")
	assert.Contains(t, text, `[Anexo image "b.png" não enviado ao modelo: tamanho acima do limite.]`)
	assert.NotContains(t, text, "a.png")
	assert.Contains(t, f.postBodies()[0], base64.StdEncoding.EncodeToString(png))
}

func TestOpenRouterMultimodalDegradationReasons(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{
		"/vazio.bin": {},
		"/foto.png":  orTestPNG,
	}, nil)
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://cdn.invalid.example/invalido.png?sig=SEGREDO"}
	tooLarge := orImageAttachment(f.mediaURL("/foto.png"), "grande.png")
	tooLarge.SizeBytes = media.MaxMediaBytes + 1
	empty := orImageAttachment(f.mediaURL("/vazio.bin"), "vazio.bin")
	missing := orImageAttachment(f.mediaURL("/sumiu.png"), "sumiu.png")
	ok := orImageAttachment(f.mediaURL("/foto.png"), "foto.png")

	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", invalid, tooLarge, empty, missing, ok))
	require.NoError(t, err)
	logged := logs()

	assert.Equal(t, 1, f.postCount())
	assert.Equal(t, 1, f.getCountFor("/vazio.bin"))
	assert.Equal(t, 1, f.getCountFor("/sumiu.png"))
	assert.Equal(t, 1, f.getCountFor("/foto.png"), "só o anexo válido baixa a foto; too_large não faz GET")
	assert.Zero(t, f.getCountFor("/invalido.png"))

	messages := orDecodeMessages(t, f.postBodies()[0])
	require.Len(t, messages, 1)
	parts := orContentParts(t, messages[0].Content)
	require.Len(t, parts, 2, "parte text com notas + imagem enviada")
	assert.Equal(t, "text", parts[0]["type"])
	wantText := "olha\n" +
		`[Anexo image "invalido.png" não enviado ao modelo: URL inválida.]` + "\n" +
		`[Anexo image "grande.png" não enviado ao modelo: tamanho acima do limite.]` + "\n" +
		`[Anexo image "vazio.bin" não enviado ao modelo: arquivo vazio.]` + "\n" +
		`[Anexo image "sumiu.png" não enviado ao modelo: falha ao obter o arquivo.]`
	assert.Equal(t, wantText, parts[0]["text"])
	assert.Equal(t, "image_url", parts[1]["type"])

	body := f.postBodies()[0]
	for _, forbidden := range []string{"unsupported_media", "tipo não suportado", "SEGREDO", "ftp://", "cdn.invalid.example", "sk-or-test"} {
		assert.NotContains(t, body, forbidden)
	}
	for _, forbidden := range []string{"unsupported_media", "tipo não suportado", "SEGREDO", "ftp://", "cdn.invalid.example", "sk-or-test"} {
		assert.NotContains(t, logged, forbidden)
	}
	for _, reason := range []string{"invalid_url", "too_large", "empty_download", "fetch_failed"} {
		assert.Contains(t, logged, `"reason":"`+reason+`"`)
	}
	assert.Contains(t, logged, `"msg":"ai_attachment_degraded"`)
	assert.NotContains(t, logged, `"unsupported_media"`)
}

func TestOpenRouterMultimodalEgressDefaultRestrictive(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
	p := f.provider(false) // default restritivo: AllowLocalEndpoints false
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	assert.Zero(t, f.getCount(), "loopback bloqueado pelo egress default")
	assert.Equal(t, 1, f.postCount())
	body := f.postBodies()[0]
	messages := orDecodeMessages(t, body)
	require.Len(t, messages, 1)
	assert.Equal(t, "olha\n[Anexo image \"foto.png\" não enviado ao modelo: falha ao obter o arquivo.]",
		orContentString(t, messages[0].Content))
	assert.NotContains(t, body, "data:")
	assert.NotContains(t, body, "unsupported_media")
}

func TestOpenRouterMultimodalAdmission(t *testing.T) {
	t.Run("texto_only_nao_adquire", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		defer rel()
		f := newORMultimodalFixture(t, nil, nil)
		p := f.provider(true)
		resp, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model:    "openai/gpt-4o-mini",
			Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err, "texto-only não pode esperar a admissão")
		require.Equal(t, "ok", resp.Content)
		assert.Equal(t, 1, f.postCount())
		assert.Zero(t, f.getCount())
	})

	t.Run("limite_bloqueia_antes_do_get", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		defer rel()
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
		p := f.provider(true)
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err = p.Complete(ctx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded, "admissão bloqueia além do limite")
		assert.Zero(t, f.getCount(), "nenhum GET antes da admissão")
		assert.Zero(t, f.postCount(), "nenhum POST antes da admissão")
	})

	t.Run("cancelamento_na_espera", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		defer rel()
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
		p := f.provider(true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		started := make(chan struct{})
		go func() {
			close(started)
			_, err := p.Complete(ctx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			done <- err
		}()
		<-started
		cancel()
		select {
		case err := <-done:
			require.Error(t, err)
			assert.ErrorIs(t, err, context.Canceled, "cancelamento via ctx falha a admissão")
		case <-time.After(2 * time.Second):
			t.Fatal("Complete não retornou após cancelar o ctx")
		}
		assert.Zero(t, f.getCount())
		assert.Zero(t, f.postCount())
	})

	t.Run("release_libera", func(t *testing.T) {
		withAdmission(t, mediamap.NewAdmission(1))
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, nil)
		p := f.provider(true)
		waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		_, err = p.Complete(waitCtx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		cancel()
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Zero(t, f.getCount())
		rel()
		resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 1, f.getCount())
		assert.Equal(t, 1, f.postCount())
	})
}
