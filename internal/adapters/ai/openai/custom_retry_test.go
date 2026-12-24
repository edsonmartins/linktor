package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	v6prKey   = "sk-v6pr-key"
	v6prModel = "v6pr-modelo"

	// Sentinels: none of these may appear in final errors, logs or retry wire
	// bodies (R9).
	v6prSecret        = "v6pr-corpo-segredo"
	v6prTransportHost = "v6pr-transport.example"

	v6prSystem    = "v6pr system"
	v6prHistory   = "v6pr pergunta anterior"
	v6prAssistant = "v6pr resposta anterior"
	v6prQuestion  = "v6pr olá"

	// Canonical lowercase UUIDs of the revision-2 control case: only
	// message_id may reach a log, and only when the value is canonical.
	v6prMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	v6prConvID    = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
	v6prAttachID  = "6ba7b812-9dad-11d1-80b4-00c04fd430c8"

	v6prLogChild    = "V6_PUBLIC_RETRY_LOG_CHILD"
	v6prRetryLog    = "ai_multimodal_retry_text_only"
	v6prDegradedLog = "ai_attachment_degraded"

	v6prChatOK = `{"id":"chatcmpl-v6pr","object":"chat.completion","created":1,"model":"v6pr-modelo-resposta","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

	v6prResponsesOK = `{"id":"resp-v6pr","model":"v6pr-modelo-resposta","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

	v6prFailBody = `{"error":{"message":"` + v6prSecret + `"}}`

	// v6prBrokenBody is invalid JSON (truncated) and carries the secret: the
	// scan rejects it before decode and the error never echoes the body.
	v6prBrokenBody = `{"error":{"message":"` + v6prSecret + `"`

	// v6prNativeFailBody is the native 400 body: the native path is legacy and
	// untouched (R1), so it never enters the secret list.
	v6prNativeFailBody = `{"error":{"message":"native recusa"}}`
)

// Fixture payloads served on GET by newV6PRMediaServer: the video as file part
// and the two images, all sent inline.
var (
	v6prClipPayload  = []byte("\x00\x00\x00\x18ftypmp42v6pr-mp4")
	v6prFoto1Payload = []byte("\x89PNG\r\n\x1a\nv6pr-png-1")
	v6prFoto2Payload = []byte("\x89PNG\r\n\x1a\nv6pr-png-2")
)

// v6prCall records one POST request that reached the server.
type v6prCall struct {
	method string
	path   string
	body   string
}

// v6prReply is a scripted response.
type v6prReply struct {
	status int
	body   string
}

// v6prServer answers each POST with the next scripted reply (the last repeats)
// and records every POST; GET requests (attachment downloads) are served from
// the optional media map and counted separately, answering 404 when the path
// is absent, so a test can prove which attachments were fetched and how many
// times.
type v6prServer struct {
	mu        sync.Mutex
	calls     []v6prCall
	replies   []v6prReply
	postCount int
	media     map[string][]byte
	gets      map[string]int
	srv       *httptest.Server
}

func newV6PRServer(t *testing.T, replies ...v6prReply) *v6prServer {
	t.Helper()
	return newV6PRServerWithMedia(t, nil, replies...)
}

// newV6PRMediaServer serves the fixture attachments on GET.
func newV6PRMediaServer(t *testing.T, replies ...v6prReply) *v6prServer {
	t.Helper()
	return newV6PRServerWithMedia(t, map[string][]byte{
		"/clip.mp4":  v6prClipPayload,
		"/foto1.png": v6prFoto1Payload,
		"/foto2.png": v6prFoto2Payload,
	}, replies...)
}

func newV6PRServerWithMedia(t *testing.T, media map[string][]byte, replies ...v6prReply) *v6prServer {
	t.Helper()
	s := &v6prServer{replies: replies, media: media, gets: map[string]int{}}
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
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		s.calls = append(s.calls, v6prCall{method: r.Method, path: r.URL.Path, body: string(body)})
		index := s.postCount
		s.postCount++
		s.mu.Unlock()

		reply := s.replies[len(s.replies)-1]
		if index < len(s.replies) {
			reply = s.replies[index]
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.status != http.StatusOK {
			w.WriteHeader(reply.status)
		}
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6prServer) url(path string) string { return s.srv.URL + path }

func (s *v6prServer) posts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.postCount
}

func (s *v6prServer) downloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

func (s *v6prServer) downloadsPath(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets[path]
}

func (s *v6prServer) all() []v6prCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v6prCall(nil), s.calls...)
}

func v6prProvider(serverURL, style string, custom bool) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              v6prKey,
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      custom,
		AllowLocalEndpoints: custom,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		CustomAPIStyle:      style,
	})
}

// v6prRequest is the brief's fixture: system prompt, history and the current
// user message with text, one video and two images. Every attachment is inline
// (video as file part, two image parts), so three parts are really sent and
// the retry must carry three notes (one removed part each).
func v6prRequest(srv *v6prServer) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:          v6prModel,
		MessageID:      v6prMessageID,
		ConversationID: v6prConvID,
		SystemPrompt:   v6prSystem,
		Messages: []service.Message{
			{Role: "user", Content: v6prHistory},
			{Role: "assistant", Content: v6prAssistant},
			{Role: "user", Content: v6prQuestion, Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{ID: v6prAttachID, Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: srv.url("/foto1.png")},
				{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: srv.url("/foto2.png")},
			}},
		},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

// v6prEnvelope decodes a captured body into the fields the tests assert:
// model, options (every other top-level key), roles and raw contents.
type v6prEnvelope struct {
	model    string
	options  map[string]json.RawMessage
	roles    []string
	contents []json.RawMessage
}

func v6prDecode(t *testing.T, body string) v6prEnvelope {
	t.Helper()
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(body), &doc), body)
	env := v6prEnvelope{options: map[string]json.RawMessage{}}
	require.NoError(t, json.Unmarshal(doc["model"], &env.model), "model deve ser string")
	raw, ok := doc["messages"]
	if !ok {
		raw, ok = doc["input"]
	}
	require.True(t, ok, "o corpo deve traz messages ou input: %s", body)
	var msgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	require.NoError(t, json.Unmarshal(raw, &msgs), string(raw))
	for key, value := range doc {
		if key != "model" && key != "messages" && key != "input" {
			env.options[key] = value
		}
	}
	for _, m := range msgs {
		env.roles = append(env.roles, m.Role)
		env.contents = append(env.contents, m.Content)
	}
	return env
}

// v6prLines returns the non-empty lines of an LF-joined text.
func v6prLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func v6prPartsOf(t *testing.T, content json.RawMessage) []map[string]any {
	t.Helper()
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(content, &parts), string(content))
	return parts
}

// v6prDecodeDataURL checks a canonical base64 data URL with prefix and returns
// the decoded bytes.
func v6prDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	require.NotContains(t, dataURL, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, dataURL, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

// v6prAssertImagePart checks the inline image part: chat wraps the data URL in
// an object, responses carries it as a plain string.
func v6prAssertImagePart(t *testing.T, part map[string]any, payload []byte, responses bool) {
	t.Helper()
	const prefix = "data:image/png;base64,"
	var dataURL string
	if responses {
		assert.Equal(t, "input_image", part["type"])
		got, ok := part["image_url"].(string)
		require.True(t, ok, "image_url deve ser string no responses: %v", part)
		dataURL = got
	} else {
		assert.Equal(t, "image_url", part["type"])
		obj, ok := part["image_url"].(map[string]any)
		require.True(t, ok, "image_url deve ser objeto no chat: %v", part)
		got, ok := obj["url"].(string)
		require.True(t, ok, "image_url.url deve ser string: %v", obj)
		dataURL = got
	}
	assert.Equal(t, payload, v6prDecodeDataURL(t, dataURL, prefix), "imagem inline decodifica para os bytes do GET")
}

// v6prAssertFilePart checks the inline video file part: chat wraps file_data
// and filename in a file object, responses carries them as plain fields.
func v6prAssertFilePart(t *testing.T, part map[string]any, filename string, payload []byte, responses bool) {
	t.Helper()
	const prefix = "data:video/mp4;base64,"
	var dataURL, gotName string
	if responses {
		assert.Equal(t, "input_file", part["type"])
		got, ok := part["file_data"].(string)
		require.True(t, ok, "file_data deve ser string no responses: %v", part)
		dataURL = got
		name, ok := part["filename"].(string)
		require.True(t, ok, "filename deve ser string no responses: %v", part)
		gotName = name
	} else {
		assert.Equal(t, "file", part["type"])
		obj, ok := part["file"].(map[string]any)
		require.True(t, ok, "file deve ser objeto no chat: %v", part)
		got, ok := obj["file_data"].(string)
		require.True(t, ok, "file.file_data deve ser string: %v", obj)
		dataURL = got
		name, ok := obj["filename"].(string)
		require.True(t, ok, "file.filename deve ser string: %v", obj)
		gotName = name
	}
	assert.Equal(t, filename, gotName)
	assert.Equal(t, payload, v6prDecodeDataURL(t, dataURL, prefix), "arquivo inline decodifica para os bytes do GET")
}

// v6prAssertFirstBody pins the multimodal first attempt: text first with no
// degradation note, then the inline video file part and the two inline image
// parts in received order; no Linktor URL or file_url reaches the body.
func v6prAssertFirstBody(t *testing.T, env v6prEnvelope, body string, srv *v6prServer, responses bool) {
	t.Helper()
	last := env.contents[len(env.contents)-1]
	require.NotEmpty(t, last)
	require.Equal(t, byte('['), last[0], "com anexos o content é array de partes")
	parts := v6prPartsOf(t, last)
	require.Len(t, parts, 4, "texto + vídeo + duas imagens")

	text, ok := parts[0]["text"].(string)
	require.True(t, ok, "a primeira parte é a de texto: %v", parts[0])
	assert.Equal(t, v6prQuestion, text, "texto original sem nota de degradação")

	v6prAssertFilePart(t, parts[1], "clip.mp4", v6prClipPayload, responses)
	v6prAssertImagePart(t, parts[2], v6prFoto1Payload, responses)
	v6prAssertImagePart(t, parts[3], v6prFoto2Payload, responses)

	for _, attURL := range []string{srv.url("/clip.mp4"), srv.url("/foto1.png"), srv.url("/foto2.png")} {
		assert.NotContains(t, body, attURL, "primeiro POST nunca leva URL do Linktor")
	}
	assert.NotContains(t, body, "file_url", "wire de entrada nunca emite file_url")
	assert.NotContains(t, body, "127.0.0.1", "primeiro POST nunca leva host do Linktor")
}

// v6prAssertRetryBody pins the text-only retry: same model, options and
// history, string content with the original text first and three retry notes
// (one per removed part), each once.
func v6prAssertRetryBody(t *testing.T, first, second v6prEnvelope, responses bool) {
	t.Helper()
	assert.Equal(t, first.model, second.model, "mesmo modelo")
	assert.Equal(t, first.options, second.options, "mesmas opções")
	assert.Equal(t, first.roles, second.roles, "mesmo histórico de papéis")
	require.Len(t, second.contents, len(first.contents))
	for i := range first.contents[:len(first.contents)-1] {
		assert.Equal(t, first.contents[i], second.contents[i], "histórico idêntico")
	}
	last := second.contents[len(second.contents)-1]
	require.NotEmpty(t, last)
	require.Equal(t, byte('"'), last[0], "retry é texto-only: content string")
	var text string
	require.NoError(t, json.Unmarshal(last, &text), string(last))
	assert.True(t, strings.HasPrefix(text, v6prQuestion), "texto preservado: %q", text)
	lines := v6prLines(text)
	require.Len(t, lines, 4, "texto + três notas, cada uma uma vez: %q", text)
	assert.Equal(t, v6prQuestion, lines[0], "a primeira linha é o texto original")
	assert.NotEqual(t, lines[1], lines[2], "notas distintas")
	assert.NotEqual(t, lines[1], lines[3], "notas distintas")
	assert.NotEqual(t, lines[2], lines[3], "notas distintas")

	if responses {
		assert.Equal(t, `false`, string(second.options["store"]), "store:false vai explícito")
		assert.Equal(t, `16`, string(second.options["max_output_tokens"]), "clamp 3→16")
		_, hasTemp := second.options["temperature"]
		assert.False(t, hasTemp, "Responses nunca envia temperatura")
	} else {
		assert.Equal(t, `3`, string(second.options["max_tokens"]), "Chat não aplica clamp")
		assert.Equal(t, `0.9`, string(second.options["temperature"]))
	}
}

// v6prAssertNoMedia pins that the retry body carries no media and no URL:
// neither the attachment URLs nor the local ID of a sent image nor media part
// keys.
func v6prAssertNoMedia(t *testing.T, body string, srv *v6prServer) {
	t.Helper()
	for _, forbidden := range []string{
		srv.url("/clip.mp4"), srv.url("/foto1.png"), srv.url("/foto2.png"),
		v6prAttachID, "127.0.0.1",
		"image_url", "input_image", "file_url", "file_data", "input_file",
		"audio_url", "input_audio", "data:",
	} {
		assert.NotContains(t, body, forbidden, "retry sem mídia nem URL")
	}
}

// v6prAssertNoEcho checks the final error carries no body, credential or URL.
func v6prAssertNoEcho(t *testing.T, err error) {
	t.Helper()
	for _, forbidden := range []string{v6prSecret, v6prKey, "127.0.0.1"} {
		assert.NotContains(t, err.Error(), forbidden, "erro final sem eco de corpo, credencial ou URL (R9)")
	}
}

// v6prRoundTripper fails every attempt with a sentinel URL embedded in the raw
// transport error: the final error must stay sanitized and the attempt must
// not be repeated.
type v6prRoundTripper struct {
	mu    sync.Mutex
	calls int
}

func (rt *v6prRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	rt.mu.Lock()
	rt.calls++
	rt.mu.Unlock()
	return nil, errors.New("dial tcp https://" + v6prTransportHost + "/v1/chat/completions: i/o timeout")
}

func (rt *v6prRoundTripper) count() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.calls
}

// v6prLogEvents returns the JSON entries whose msg matches, in output order.
func v6prLogEvents(t *testing.T, output, msg string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
		if entry["msg"] == msg {
			events = append(events, entry)
		}
	}
	return events
}

// v6prAssertMessageID checks the message_id rule of the revision 2: present
// and canonical only when req.MessageID is a canonical lowercase UUID.
func v6prAssertMessageID(t *testing.T, entry map[string]any, want bool, label string) {
	t.Helper()
	value, ok := entry["message_id"]
	if want {
		assert.True(t, ok, "%s: message_id presente quando o UUID é canônico", label)
		assert.Equal(t, v6prMessageID, value, "%s: message_id canônico", label)
	} else {
		assert.False(t, ok, "%s: message_id omitido quando o ID não é UUID canônico", label)
	}
}

// v6prAssertIDKeys checks that conversation_id and attachment_id never enter
// an adapter log entry.
func v6prAssertIDKeys(t *testing.T, entry map[string]any, label string) {
	t.Helper()
	_, hasConversation := entry["conversation_id"]
	assert.False(t, hasConversation, "%s: conversation_id nunca entra no log do adapter", label)
	_, hasAttachment := entry["attachment_id"]
	assert.False(t, hasAttachment, "%s: attachment_id nunca entra no log do adapter", label)
}

// TestV6PublicRetry fixes the public retry and its negatives through
// p.Complete (R1/R5/R9 → A2): both styles retry a 4xx with really sent parts
// exactly once as text-only (two POSTs, three notes on the second, same
// history and options, no media or URL), the 429→401 final error is sanitized,
// media-only input still produces a non-empty retry, the revision-2 ID matrix
// applies to the retry and video degradation log events, and no negative
// retries or logs a retry. Native 400 with attachments never repeats (R1).
// GREEN: Task 30.
func TestV6PublicRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)

	for _, style := range []string{entity.CustomAPIStyleChatCompletions, entity.CustomAPIStyleResponses} {
		name := "chat"
		if style == entity.CustomAPIStyleResponses {
			name = "responses"
		}
		t.Run("400_para_200_"+name, func(t *testing.T) { v6prRetryTo200(t, ctx, style) })
		t.Run("429_para_401_"+name, func(t *testing.T) { v6prRetryTo401(t, ctx, style) })
		t.Run("somente_midia_"+name, func(t *testing.T) { v6prMediaOnlyRetry(t, ctx, style) })
	}
	t.Run("log_matriz", func(t *testing.T) { v6prLogMatrix(t, ctx) })
	t.Run("negativos", func(t *testing.T) { v6prNegatives(t, ctx) })
	t.Run("nativo_400_com_anexos", func(t *testing.T) { v6prNativeNoRetry(t, ctx) })
	t.Run("log_negativos", func(t *testing.T) { v6prNegativeLogs(t, ctx) })
}

// v6prRetryTo200 pins the positive: a 400 with parts really sent produces
// exactly one text-only retry and the 200 completes the call.
func v6prRetryTo200(t *testing.T, ctx context.Context, style string) {
	t.Helper()
	responses := style == entity.CustomAPIStyleResponses
	okBody := v6prChatOK
	if responses {
		okBody = v6prResponsesOK
	}

	srv := newV6PRMediaServer(t,
		v6prReply{http.StatusBadRequest, v6prFailBody},
		v6prReply{http.StatusOK, okBody},
	)
	p := v6prProvider(srv.srv.URL, style, true)

	resp, err := p.Complete(ctx, v6prRequest(srv))

	calls := srv.all()
	require.Len(t, calls, 2, "400 com parte enviada exige dois POSTs")
	require.NoError(t, err)
	assert.Equal(t, 2, srv.posts())
	for _, call := range calls {
		assert.Equal(t, http.MethodPost, call.method)
		if responses {
			assert.Equal(t, "/v1/responses", call.path)
		} else {
			assert.Equal(t, "/v1/chat/completions", call.path)
		}
	}
	assert.Equal(t, 3, srv.downloads(), "vídeo e duas imagens inline: três GETs")
	assert.Equal(t, 1, srv.downloadsPath("/clip.mp4"))
	assert.Equal(t, 1, srv.downloadsPath("/foto1.png"))
	assert.Equal(t, 1, srv.downloadsPath("/foto2.png"))

	first := v6prDecode(t, calls[0].body)
	second := v6prDecode(t, calls[1].body)
	v6prAssertFirstBody(t, first, calls[0].body, srv, responses)
	v6prAssertRetryBody(t, first, second, responses)
	v6prAssertNoMedia(t, calls[1].body, srv)

	require.NotNil(t, resp)
	assert.Equal(t, "ok", resp.Content)
}

// v6prRetryTo401 pins the second positive: the retry still happens, but the
// second attempt fails with 401 and the final error reports only that status,
// sanitized.
func v6prRetryTo401(t *testing.T, ctx context.Context, style string) {
	t.Helper()
	responses := style == entity.CustomAPIStyleResponses

	srv := newV6PRMediaServer(t,
		v6prReply{http.StatusTooManyRequests, v6prFailBody},
		v6prReply{http.StatusUnauthorized, v6prFailBody},
	)
	p := v6prProvider(srv.srv.URL, style, true)

	resp, err := p.Complete(ctx, v6prRequest(srv))

	calls := srv.all()
	require.Len(t, calls, 2, "429 com parte enviada permite o retry único; o segundo 401 encerra")
	require.Error(t, err)
	assert.Equal(t, 2, srv.posts())
	assert.Nil(t, resp)
	assert.EqualError(t, err, "OpenAI completion failed: API error (401)", "o erro final é o do segundo status, sanitizado")
	for _, forbidden := range []string{v6prSecret, v6prKey, "429", "127.0.0.1"} {
		assert.NotContains(t, err.Error(), forbidden, "erro final sem eco de corpo, credencial, primeiro status ou URL (R9)")
	}
	for _, call := range calls {
		assert.Equal(t, http.MethodPost, call.method)
		if responses {
			assert.Equal(t, "/v1/responses", call.path)
		} else {
			assert.Equal(t, "/v1/chat/completions", call.path)
		}
	}
	assert.Equal(t, 3, srv.downloads(), "vídeo e duas imagens inline: três GETs")

	first := v6prDecode(t, calls[0].body)
	second := v6prDecode(t, calls[1].body)
	v6prAssertFirstBody(t, first, calls[0].body, srv, responses)
	v6prAssertRetryBody(t, first, second, responses)
	v6prAssertNoMedia(t, calls[1].body, srv)
}

// v6prMediaOnlyRetry pins the media-only input: with no text the first body
// carries only the inline image parts (no empty text part) and the retry is
// still a non-empty text-only body.
func v6prMediaOnlyRetry(t *testing.T, ctx context.Context, style string) {
	t.Helper()
	responses := style == entity.CustomAPIStyleResponses
	okBody := v6prChatOK
	if responses {
		okBody = v6prResponsesOK
	}

	srv := newV6PRMediaServer(t,
		v6prReply{http.StatusBadRequest, v6prFailBody},
		v6prReply{http.StatusOK, okBody},
	)
	p := v6prProvider(srv.srv.URL, style, true)
	req := &service.CompletionRequest{
		Model: v6prModel,
		Messages: []service.Message{{
			Role: "user",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: srv.url("/foto1.png")},
				{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: srv.url("/foto2.png")},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}

	resp, err := p.Complete(ctx, req)

	calls := srv.all()
	require.Len(t, calls, 2, "apenas mídia também gera o retry único")
	require.NoError(t, err)
	assert.Equal(t, 2, srv.posts())
	assert.Equal(t, 2, srv.downloads(), "duas imagens inline: dois GETs")

	first := v6prDecode(t, calls[0].body)
	require.Len(t, first.contents, 1)
	last := first.contents[0]
	require.NotEmpty(t, last)
	require.Equal(t, byte('['), last[0], "sem texto não há parte de texto vazia: só as partes de imagem")
	parts := v6prPartsOf(t, last)
	require.Len(t, parts, 2)
	v6prAssertImagePart(t, parts[0], v6prFoto1Payload, responses)
	v6prAssertImagePart(t, parts[1], v6prFoto2Payload, responses)
	assert.NotContains(t, calls[0].body, "127.0.0.1", "primeiro POST nunca leva host do Linktor")

	second := v6prDecode(t, calls[1].body)
	require.Len(t, second.contents, 1)
	retryContent := second.contents[0]
	require.NotEmpty(t, retryContent)
	require.Equal(t, byte('"'), retryContent[0], "retry é texto-only: content string")
	var text string
	require.NoError(t, json.Unmarshal(retryContent, &text), string(retryContent))
	assert.NotEmpty(t, text, "apenas mídia gera retry não vazio")
	assert.NotContains(t, calls[1].body, "data:", "retry texto-only não leva mídia inline")
	v6prAssertNoMedia(t, calls[1].body, srv)

	require.NotNil(t, resp)
	assert.Equal(t, "ok", resp.Content)
}

// v6prNegatives pins the negatives: none of them may retry, and the final
// errors stay sanitized (R9).
func v6prNegatives(t *testing.T, ctx context.Context) {
	t.Helper()

	// Textual 4xx: no part really sent, the 400 stands.
	srv := newV6PRServer(t, v6prReply{http.StatusBadRequest, v6prFailBody})
	p := v6prProvider(srv.srv.URL, "", true)
	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model:    v6prModel,
		Messages: []service.Message{{Role: "user", Content: v6prQuestion}},
	})
	require.Error(t, err)
	assert.Equal(t, 1, srv.posts(), "4xx textual sem parte enviada não refaz")
	assert.Zero(t, srv.downloads())
	assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
	v6prAssertNoEcho(t, err)

	// Fully degraded input: 404 attachments fail to fetch, zero parts, no retry.
	srvDeg := newV6PRServer(t, v6prReply{http.StatusBadRequest, v6prFailBody})
	pDeg := v6prProvider(srvDeg.srv.URL, "", true)
	_, err = pDeg.Complete(ctx, &service.CompletionRequest{
		Model: v6prModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: v6prQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srvDeg.url("/clip.mp4")},
				{Type: "sticker", Filename: "figura.bin", URL: srvDeg.url("/figura.bin")},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	})
	require.Error(t, err)
	calls := srvDeg.all()
	require.Len(t, calls, 1, "tudo degradado não tem parte enviada: nenhum retry")
	assert.Equal(t, 1, srvDeg.posts())
	assert.Equal(t, 2, srvDeg.downloads(), "os dois anexos 404 são buscados")
	assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
	deg := v6prDecode(t, calls[0].body)
	degLast := deg.contents[len(deg.contents)-1]
	require.Equal(t, byte('"'), degLast[0], "tudo degradado mantém content string")
	var degText string
	require.NoError(t, json.Unmarshal(degLast, &degText), string(degLast))
	assert.True(t, strings.HasPrefix(degText, v6prQuestion), "texto preservado: %q", degText)
	assert.Len(t, v6prLines(degText), 3, "texto + duas notas fetch_failed")
	assert.Contains(t, degText, "falha ao obter o arquivo", "nota do motivo fetch_failed")
	assert.NotContains(t, calls[0].body, srvDeg.url("/clip.mp4"), "URL do vídeo não vai quando degradado")
	assert.NotContains(t, calls[0].body, srvDeg.url("/figura.bin"), "URL do anexo não vai quando degradado")
	assert.NotContains(t, calls[0].body, "data:", "tudo degradado não leva mídia inline")

	// 5xx: no retry even with parts really sent.
	srv5 := newV6PRMediaServer(t, v6prReply{http.StatusInternalServerError, v6prFailBody})
	p5 := v6prProvider(srv5.srv.URL, "", true)
	_, err = p5.Complete(ctx, v6prRequest(srv5))
	require.Error(t, err)
	assert.Equal(t, 1, srv5.posts(), "5xx não permite retry mesmo com parte enviada")
	assert.Equal(t, 3, srv5.downloads(), "as três partes inline são buscadas antes do POST")
	assert.EqualError(t, err, "OpenAI completion failed: API error (500)")
	v6prAssertNoEcho(t, err)

	// Invalid JSON in a 200: decode failure never redoes the POST.
	srvBad := newV6PRMediaServer(t, v6prReply{http.StatusOK, v6prBrokenBody})
	pBad := v6prProvider(srvBad.srv.URL, "", true)
	_, err = pBad.Complete(ctx, v6prRequest(srvBad))
	require.Error(t, err)
	assert.Equal(t, 1, srvBad.posts(), "200 com JSON inválido nunca refaz")
	assert.Equal(t, 3, srvBad.downloads(), "as três partes inline são buscadas antes do POST")
	assert.EqualError(t, err, "OpenAI completion failed: invalid custom OpenAI response")
	assert.NotContains(t, err.Error(), v6prSecret, "erro sem eco do corpo inválido")

	// Transport failure: the local RoundTripper counts and fails with a sentinel
	// URL; the attempt is never repeated and the error stays sanitized.
	srvT := newV6PRMediaServer(t, v6prReply{http.StatusOK, v6prChatOK})
	pT := v6prProvider(srvT.srv.URL, "", true)
	rt := &v6prRoundTripper{}
	pT.client.httpClient.Transport = rt
	_, err = pT.Complete(ctx, v6prRequest(srvT))
	require.Error(t, err)
	assert.Equal(t, 1, rt.count(), "erro de transporte não permite retry")
	assert.Zero(t, srvT.posts(), "a falha acontece antes do servidor")
	assert.Equal(t, 3, srvT.downloads(), "as três partes inline são buscadas antes do POST")
	for _, forbidden := range []string{v6prTransportHost, "dial", "127.0.0.1"} {
		assert.NotContains(t, err.Error(), forbidden, "erro de transporte sanitizado (R9)")
	}
}

// v6prNativeNoRetry pins R1: the native provider with attachments never maps
// them and never repeats a 400.
func v6prNativeNoRetry(t *testing.T, ctx context.Context) {
	t.Helper()
	srv := newV6PRServer(t, v6prReply{http.StatusBadRequest, v6prNativeFailBody})
	p := v6prProvider(srv.srv.URL, "", false)

	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model: v6prModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: v6prQuestion,
			Attachments: []service.MediaAttachment{{
				ID: v6prAttachID, Type: "image", MimeType: "image/png",
				Filename: "foto1.png", URL: srv.url("/foto1.png"),
			}},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	})
	require.Error(t, err)
	calls := srv.all()
	require.Len(t, calls, 1, "nativo nunca repete um 400 com anexos (R1)")
	assert.Equal(t, http.MethodPost, calls[0].method)
	assert.True(t, strings.HasSuffix(calls[0].path, "/chat/completions"))
	assert.Zero(t, srv.downloads(), "anexo de nativo não pode ser baixado")
	assert.NotContains(t, calls[0].body, srv.url("/foto1.png"), "nativo nunca mapeia anexos (R1)")
	assert.NotContains(t, calls[0].body, v6prAttachID)
}

// v6prLogMatrix applies the revision-2 ID matrix through the public Complete:
// the control case carries three canonical UUIDs (including the ID of a sent
// image) and each ID field separately receives a signed URL and a Bearer
// credential with distinct sentinels. The inline fixture degrades nothing, so
// no degradation event is emitted; the retry event JSON must carry only
// status, attachment count (three) and the canonical message_id.
func v6prLogMatrix(t *testing.T, ctx context.Context) {
	t.Helper()
	if os.Getenv(v6prLogChild) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6PublicRetry$/^log_matriz$")
		cmd.Env = append(os.Environ(), v6prLogChild+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)

		retries := v6prLogEvents(t, text, v6prRetryLog)
		require.Len(t, retries, 7, "um evento de retry por execução: controle + 6 mutações")
		assert.Empty(t, v6prLogEvents(t, text, v6prDegradedLog),
			"o fixture inline não degrada mais: nenhum evento de degradação")

		for i := range retries {
			// Runs 1 and 2 mutate req.MessageID: the field must be omitted.
			v6prAssertMessageID(t, retries[i], i != 1 && i != 2, "retry")
			v6prAssertIDKeys(t, retries[i], "retry")
			assert.EqualValues(t, http.StatusBadRequest, retries[i]["status"], "retry %d: status da primeira tentativa", i)
			assert.EqualValues(t, 3, retries[i]["attachment_count"], "retry %d: três partes enviadas", i)
		}
		assert.Contains(t, text, `"message_id":"`+v6prMessageID+`"`)

		for _, forbidden := range []string{
			"conversation_id", "attachment_id", v6prConvID, v6prAttachID,
			"v6pr_msg_sig", "v6pr_msg_token",
			"v6pr_conv_sig", "v6pr_conv_token",
			"v6pr_att_sig", "v6pr_att_token",
			"cdn.v6pr.example", "https://",
			v6prKey, v6prSecret, "127.0.0.1",
			"image/png", "video/mp4",
			"foto1.png", "foto2.png", "clip.mp4",
		} {
			assert.NotContains(t, text, forbidden, "log sem IDs proibidos, sentinelas, MIME ou credencial (R9)")
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	run := func(mutate func(*service.CompletionRequest)) {
		srv := newV6PRMediaServer(t,
			v6prReply{http.StatusBadRequest, v6prFailBody},
			v6prReply{http.StatusOK, v6prChatOK},
		)
		p := v6prProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions, true)
		req := v6prRequest(srv)
		if mutate != nil {
			mutate(req)
		}
		_, err := p.Complete(ctx, req)
		require.NoError(t, err, "400 com partes permite o retry; depois 200")
		require.Equal(t, 2, srv.posts(), "dois POSTs por execução")
		require.Equal(t, 3, srv.downloads(), "três GETs por execução")
	}

	run(nil) // controle: três UUIDs canônicos, incluindo o ID da imagem enviada
	for _, mutate := range []func(*service.CompletionRequest){
		func(r *service.CompletionRequest) {
			r.MessageID = "https://cdn.v6pr.example/a.png?sig=v6pr_msg_sig"
		},
		func(r *service.CompletionRequest) {
			r.MessageID = "Bearer v6pr_msg_token"
		},
		func(r *service.CompletionRequest) {
			r.ConversationID = "https://cdn.v6pr.example/a.png?sig=v6pr_conv_sig"
		},
		func(r *service.CompletionRequest) {
			r.ConversationID = "Bearer v6pr_conv_token"
		},
		func(r *service.CompletionRequest) {
			r.Messages[2].Attachments[1].ID = "https://cdn.v6pr.example/a.png?sig=v6pr_att_sig"
		},
		func(r *service.CompletionRequest) {
			r.Messages[2].Attachments[1].ID = "Bearer v6pr_att_token"
		},
	} {
		run(mutate)
	}
}

// v6prNegativeLogs runs every negative through the public Complete in a
// subprocess with the JSON logger and proves no retry event is ever emitted
// and no secret reaches the output.
func v6prNegativeLogs(t *testing.T, ctx context.Context) {
	t.Helper()
	if os.Getenv(v6prLogChild) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6PublicRetry$/^log_negativos$")
		cmd.Env = append(os.Environ(), v6prLogChild+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)

		assert.Empty(t, v6prLogEvents(t, text, v6prRetryLog), "nenhum log de retry nos negativos")
		for _, forbidden := range []string{
			v6prKey, v6prSecret, v6prTransportHost, "127.0.0.1", "https://", "dial",
			"conversation_id", "attachment_id",
			"foto1.png", "figura.bin", "clip.mp4", "image/png", "video/mp4",
		} {
			assert.NotContains(t, text, forbidden, "saída dos negativos sem segredos, URLs ou MIME bruto (R9)")
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	v6prNegatives(t, ctx)
	v6prNativeNoRetry(t, ctx)
}
