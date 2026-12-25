package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	v6rbModel     = "v6rb-modelo"
	v6rbSystem    = "v6rb system"
	v6rbHistory   = "v6rb pergunta anterior"
	v6rbAssistant = "v6rb resposta anterior"
	v6rbQuestion  = "v6rb olá"

	// Canonical lowercase UUIDs: the degradation log may only carry message_id.
	v6rbMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	v6rbConvID    = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
)

// v6rbPNGPayload, v6rbMP4Payload and v6rbWAVPayload are the fetchable fixtures
// served by the test server for the three attachments of v6rbRequest.
var (
	v6rbPNGPayload = []byte("\x89PNG\r\n\x1a\nv6rb-png")
	v6rbMP4Payload = []byte("\x00\x00\x00\x18ftypmp42v6rb-mp4")
	v6rbWAVPayload = []byte("RIFF\x18\x00\x00\x00WAVEv6rb-wav")
)

// v6rbWAVPayloadN builds n bytes of the same WAV-shaped audio for the budget
// fixtures: the RIFF/WAVE header that media.DetectMIME recognizes, plus padding.
func v6rbWAVPayloadN(n int) []byte {
	data := make([]byte, n)
	copy(data, v6rbWAVPayload)
	for i := len(v6rbWAVPayload); i < n; i++ {
		data[i] = byte('a' + i%26)
	}
	return data
}

// v6rbStyle selects the wire style under test and the wire type names it uses.
type v6rbStyle struct {
	name      string
	responses bool
	textType  string
	imageType string
	fileType  string
}

var v6rbStyles = []v6rbStyle{
	{name: "chat", textType: "text", imageType: "image_url", fileType: "file"},
	{name: "responses", responses: true, textType: "input_text", imageType: "input_image", fileType: "input_file"},
}

// v6rbServer answers each path with its fixed payload and counts every GET, so
// a test can prove which attachment was downloaded and how many times.
type v6rbServer struct {
	mu      sync.Mutex
	gets    map[string]int
	payload map[string][]byte
	srv     *httptest.Server
}

func newV6RBServer(t *testing.T, payloads map[string][]byte) *v6rbServer {
	t.Helper()
	s := &v6rbServer{gets: map[string]int{}, payload: payloads}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets[r.URL.Path]++
		body := s.payload[r.URL.Path]
		s.mu.Unlock()
		if body == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6rbServer) url(path string) string { return s.srv.URL + path }

func (s *v6rbServer) baseURL() string { return s.srv.URL + "/v1/" }

func (s *v6rbServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

func (s *v6rbServer) countPath(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets[path]
}

func v6rbProvider(baseURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6rb-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
}

// v6rbRequest builds the brief's request: system, history with an attachment
// that must never leave, and the current user message with text, image, video
// and WAV audio. The history attachment is an audio, so a stray mapping would
// also show up as an extra GET.
func v6rbRequest(srv *v6rbServer) *service.CompletionRequest {
	return &service.CompletionRequest{
		MessageID:      v6rbMessageID,
		ConversationID: v6rbConvID,
		Messages: []service.Message{
			{Role: "system", Content: v6rbSystem},
			{Role: "user", Content: v6rbHistory, Attachments: []service.MediaAttachment{{
				Type:     "audio",
				MimeType: "audio/wav",
				Filename: "historico.wav",
				URL:      srv.url("/historico.wav"),
			}}},
			{Role: "assistant", Content: v6rbAssistant},
			{Role: "user", Content: v6rbQuestion, Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png")},
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: srv.url("/audio.wav")},
			}},
		},
	}
}

// v6rbCopyRequest deep-copies the request so the test can prove the mapping
// left the original untouched (R5: the retry rebuilds from the same messages).
func v6rbCopyRequest(req *service.CompletionRequest) *service.CompletionRequest {
	out := *req
	out.Messages = append([]service.Message(nil), req.Messages...)
	for i, msg := range out.Messages {
		out.Messages[i].Attachments = append([]service.MediaAttachment(nil), msg.Attachments...)
		for j, att := range out.Messages[i].Attachments {
			out.Messages[i].Attachments[j].Data = append([]byte(nil), att.Data...)
		}
	}
	return &out
}

// v6rbEnvelope decodes a request body into the fields the test asserts: the
// model and, per message, the role and the raw content.
type v6rbEnvelope struct {
	model    string
	roles    []string
	contents []json.RawMessage
}

func v6rbDecode(t *testing.T, body []byte) v6rbEnvelope {
	t.Helper()
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &doc), string(body))
	env := v6rbEnvelope{}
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
	for _, m := range msgs {
		env.roles = append(env.roles, m.Role)
		env.contents = append(env.contents, m.Content)
	}
	return env
}

// v6rbContentText decodes a string content.
func v6rbContentText(t *testing.T, content json.RawMessage) string {
	t.Helper()
	var s string
	require.NoError(t, json.Unmarshal(content, &s), "content deve ser string: %s", content)
	return s
}

// v6rbContentParts decodes a parts-array content.
func v6rbContentParts(t *testing.T, content json.RawMessage) []map[string]any {
	t.Helper()
	require.NotEmpty(t, content)
	require.Equal(t, byte('['), content[0], "content deve ser array de partes: %s", content)
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(content, &parts), string(content))
	return parts
}

// v6rbPartString reads a string field of a decoded part.
func v6rbPartString(t *testing.T, part map[string]any, key string) string {
	t.Helper()
	s, ok := part[key].(string)
	require.True(t, ok, "campo %q deve ser string: %v", key, part)
	return s
}

// v6rbLineCount counts the non-empty lines of a text joined with LF.
func v6rbLineCount(text string) int {
	count := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

// v6rbDecodeDataURL strips prefix and decodes the canonical base64 payload,
// rejecting line breaks.
func v6rbDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	require.NotContains(t, dataURL, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, dataURL, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

// v6rbAssertImage checks the inline image part: chat carries the data URL in an
// object, responses as a plain string.
func v6rbAssertImage(t *testing.T, style v6rbStyle, part map[string]any, payload []byte) {
	t.Helper()
	const prefix = "data:image/png;base64,"
	var dataURL string
	if style.responses {
		dataURL = v6rbPartString(t, part, "image_url")
	} else {
		obj, ok := part["image_url"].(map[string]any)
		require.True(t, ok, "image_url deve ser objeto no chat: %v", part)
		got, ok := obj["url"].(string)
		require.True(t, ok, "image_url.url deve ser string: %v", obj)
		dataURL = got
	}
	assert.Equal(t, payload, v6rbDecodeDataURL(t, dataURL, prefix), "imagem inline decodifica para os bytes do GET")
}

// v6rbAssertFile checks the inline file part: chat wraps file_data and filename
// in a file object, responses carries them as plain fields.
func v6rbAssertFile(t *testing.T, style v6rbStyle, part map[string]any, prefix, filename string, payload []byte) {
	t.Helper()
	var dataURL, gotName string
	if style.responses {
		dataURL = v6rbPartString(t, part, "file_data")
		gotName = v6rbPartString(t, part, "filename")
	} else {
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
	assert.Equal(t, payload, v6rbDecodeDataURL(t, dataURL, prefix), "arquivo inline decodifica para os bytes do GET")
}

// v6rbAssertAudio checks the audio part: chat inlines pure base64 with the
// canonical format, responses as a data URL with the format object (R4).
func v6rbAssertAudio(t *testing.T, style v6rbStyle, part map[string]any) {
	t.Helper()
	if style.responses {
		const prefix = "data:audio/wav;base64,"
		url := v6rbPartString(t, part, "audio_url")
		require.True(t, strings.HasPrefix(url, prefix), "prefixo data URL: %q", url)
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(url, prefix))
		require.NoError(t, err, "audio_url deve ser base64 padrão")
		assert.Equal(t, v6rbWAVPayload, decoded, "audio_url decodifica para os bytes do GET")
		format, ok := part["format"].(map[string]any)
		require.True(t, ok, "format deve ser objeto: %v", part)
		assert.Equal(t, "audio/wav", format["type"])
		return
	}
	obj, ok := part["input_audio"].(map[string]any)
	require.True(t, ok, "input_audio deve ser objeto: %v", part)
	assert.Equal(t, base64.StdEncoding.EncodeToString(v6rbWAVPayload), obj["data"])
	assert.Equal(t, "wav", obj["format"])
}

// v6rbAudioBytes extracts the inlined audio bytes of a mapped part, decoding the
// wire JSON: chat inlines base64 in input_audio.data, responses uses the
// audio_url data URL.
func v6rbAudioBytes(t *testing.T, style v6rbStyle, part any) []byte {
	t.Helper()
	raw, err := json.Marshal(part)
	require.NoError(t, err)
	var obj map[string]any
	require.NoError(t, json.Unmarshal(raw, &obj), string(raw))
	if style.responses {
		const prefix = "data:audio/wav;base64,"
		url, ok := obj["audio_url"].(string)
		require.True(t, ok, "audio_url deve ser string: %v", obj)
		require.True(t, strings.HasPrefix(url, prefix), "prefixo data URL: %q", url)
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(url, prefix))
		require.NoError(t, err, "audio_url deve ser base64 padrão")
		return decoded
	}
	inlined, ok := obj["input_audio"].(map[string]any)
	require.True(t, ok, "input_audio deve ser objeto: %v", obj)
	data, ok := inlined["data"].(string)
	require.True(t, ok, "input_audio.data deve ser string: %v", inlined)
	decoded, err := base64.StdEncoding.Strict().DecodeString(data)
	require.NoError(t, err, "input_audio.data deve ser base64 padrão")
	return decoded
}

// v6rbLogEvents returns the JSON log entries whose msg matches, in output order.
func v6rbLogEvents(t *testing.T, output, msg string) []map[string]any {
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

// TestV6Bodies pins the assembly and the reconstruction (R2–R5): mapMessages
// maps only the current user message's attachments inline, requestBody
// serializes the mapped messages for both styles, and the text-only retry
// reuses the same messages without downloading again.
func TestV6Bodies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)

	for _, style := range v6rbStyles {
		t.Run("matriz_"+style.name, func(t *testing.T) { v6rbMatrix(t, ctx, style) })
	}
	for _, style := range v6rbStyles {
		t.Run("somente_midia_"+style.name, func(t *testing.T) { v6rbMediaOnly(t, ctx, style) })
		t.Run("tudo_degradado_"+style.name, func(t *testing.T) { v6rbAllDegraded(t, ctx, style) })
		t.Run("orcamento_64mib_"+style.name, func(t *testing.T) { v6rbBudget(t, ctx, style) })
	}
	t.Run("cancelamento", func(t *testing.T) { v6rbCancelled(t) })
	t.Run("cancelamento_durante_get", func(t *testing.T) { v6rbCancelledInFlight(t) })
	t.Run("log_um_por_degradacao", func(t *testing.T) { v6rbLogPerDegradation(t, ctx) })
}

// v6rbMatrix pins the main inline matrix: all three attachments are inline —
// text first with no degradation note, then image, video as file and audio in
// received order; the retry keeps model and history, carries three retry notes
// (four lines) without media, uses three GETs in total (history never
// downloaded) and leaves the request untouched.
func v6rbMatrix(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	srv := newV6RBServer(t, map[string][]byte{
		"/foto.png":  v6rbPNGPayload,
		"/clip.mp4":  v6rbMP4Payload,
		"/audio.wav": v6rbWAVPayload,
	})
	p := v6rbProvider(srv.baseURL())
	req := v6rbRequest(srv)
	before := v6rbCopyRequest(req)

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	require.Len(t, msgs, 4)
	assert.Equal(t, 3, count, "imagem, vídeo e áudio são as três partes enviáveis")
	roles := make([]string, 0, len(msgs))
	for _, m := range msgs {
		roles = append(roles, m.role)
	}
	assert.Equal(t, []string{"system", "user", "assistant", "user"}, roles)
	assert.Equal(t, v6rbQuestion, msgs[3].text)
	assert.Empty(t, msgs[1].parts, "o anexo do histórico não vira parte")
	assert.Empty(t, msgs[3].notes, "nenhuma degradação no fixture inline")
	require.Len(t, msgs[3].retryNotes, 3, "uma retryNote por parte enviada")

	first, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, false)
	require.NoError(t, err)
	env := v6rbDecode(t, first)
	assert.Equal(t, v6rbModel, env.model)
	assert.Equal(t, []string{"system", "user", "assistant", "user"}, env.roles)
	assert.Equal(t, v6rbSystem, v6rbContentText(t, env.contents[0]))
	assert.Equal(t, v6rbHistory, v6rbContentText(t, env.contents[1]), "o anexo do histórico não sai no corpo")
	assert.Equal(t, v6rbAssistant, v6rbContentText(t, env.contents[2]), "o histórico inteiro é preservado")

	parts := v6rbContentParts(t, env.contents[3])
	require.Len(t, parts, 4, "texto + imagem + arquivo + áudio")
	assert.Equal(t, style.textType, v6rbPartString(t, parts[0], "type"))
	partText := v6rbPartString(t, parts[0], "text")
	assert.Equal(t, v6rbQuestion, partText, "texto original sem nota de degradação")
	for _, note := range msgs[3].retryNotes {
		assert.NotContains(t, partText, note, "retryNotes só pertencem ao corpo de retry")
	}

	assert.Equal(t, style.imageType, v6rbPartString(t, parts[1], "type"))
	assert.Equal(t, style.fileType, v6rbPartString(t, parts[2], "type"))
	assert.Equal(t, "input_audio", v6rbPartString(t, parts[3], "type"))
	v6rbAssertImage(t, style, parts[1], v6rbPNGPayload)
	v6rbAssertFile(t, style, parts[2], "data:video/mp4;base64,", "clip.mp4", v6rbMP4Payload)
	v6rbAssertAudio(t, style, parts[3])
	attURLs := []string{srv.url("/foto.png"), srv.url("/clip.mp4"), srv.url("/audio.wav")}
	for _, attURL := range attURLs {
		assert.NotContains(t, string(first), attURL, "primeiro corpo nunca leva URL do Linktor")
	}
	assert.NotContains(t, string(first), "file_url", "wire de entrada nunca emite file_url")

	retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
	require.NoError(t, err)
	renv := v6rbDecode(t, retry)
	assert.Equal(t, v6rbModel, renv.model, "mesmo modelo")
	assert.Equal(t, env.roles, renv.roles, "mesmo histórico de papéis")
	for i := range env.contents[:3] {
		assert.Equal(t, v6rbContentText(t, env.contents[i]), v6rbContentText(t, renv.contents[i]), "histórico idêntico")
	}
	for i, content := range renv.contents {
		require.NotEmpty(t, content)
		assert.Equal(t, byte('"'), content[0], "mensagem %d com content string", i)
	}
	retryText := v6rbContentText(t, renv.contents[3])
	assert.True(t, strings.HasPrefix(retryText, v6rbQuestion), "texto preservado: %q", retryText)
	assert.Equal(t, 4, v6rbLineCount(retryText), "texto + três notas, cada uma uma vez")
	for _, note := range msgs[3].retryNotes {
		assert.Contains(t, retryText, note)
	}
	assert.NotContains(t, string(retry), "data:", "retry texto-only não leva mídia inline")
	for _, attURL := range attURLs {
		assert.NotContains(t, string(retry), attURL, "retry não leva URL do Linktor")
	}

	assert.Equal(t, 3, srv.count(), "três GETs no total")
	assert.Equal(t, 1, srv.countPath("/foto.png"))
	assert.Equal(t, 1, srv.countPath("/clip.mp4"))
	assert.Equal(t, 1, srv.countPath("/audio.wav"))
	assert.Zero(t, srv.countPath("/historico.wav"), "o anexo do histórico nunca é baixado")
	assert.Equal(t, before, req, "a requisição original fica intacta")
}

// v6rbMediaOnly pins the media-only message: the image is downloaded once and
// sent inline with no empty text part, and the retry is still non-empty.
func v6rbMediaOnly(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	srv := newV6RBServer(t, map[string][]byte{"/foto.png": v6rbPNGPayload})
	p := v6rbProvider(srv.baseURL())
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role: "user",
			Attachments: []service.MediaAttachment{{
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      srv.url("/foto.png"),
			}},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	require.Len(t, msgs, 1)
	assert.Empty(t, msgs[0].text, "a mensagem não tem texto")
	assert.Empty(t, msgs[0].notes)
	require.Len(t, msgs[0].retryNotes, 1)

	body, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, false)
	require.NoError(t, err)
	parts := v6rbContentParts(t, v6rbDecode(t, body).contents[0])
	require.Len(t, parts, 1, "sem parte de texto vazia")
	assert.Equal(t, style.imageType, v6rbPartString(t, parts[0], "type"))
	v6rbAssertImage(t, style, parts[0], v6rbPNGPayload)
	assert.NotContains(t, string(body), srv.url("/foto.png"), "o corpo não leva a URL do Linktor")

	retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
	require.NoError(t, err)
	retryText := v6rbContentText(t, v6rbDecode(t, retry).contents[0])
	assert.NotEmpty(t, retryText, "o retry não pode ficar vazio")
	assert.NotContains(t, string(retry), "data:", "retry texto-only não leva mídia inline")

	assert.Equal(t, 1, srv.count(), "imagem inline baixada uma vez")
}

// v6rbAllDegraded pins the fully degraded message: 404 downloads degrade with
// fetch_failed, no part is sent, count zero means no retry, and the content is
// a string carrying the text plus one note per failed attachment.
func v6rbAllDegraded(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	srv := newV6RBServer(t, nil)
	p := v6rbProvider(srv.baseURL())
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{Type: "sticker", Filename: "figura.bin", URL: srv.url("/figura.bin")},
			},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	assert.Zero(t, count, "nada é enviável")
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].notes, 2, "uma nota por falha de fetch")
	for _, note := range msgs[0].notes {
		assert.Contains(t, note, "falha ao obter o arquivo", "nota do motivo fetch_failed: %q", note)
	}
	assert.Empty(t, msgs[0].parts)
	assert.Empty(t, msgs[0].retryNotes, "sem parte enviada, sem nota de retirada")

	body, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, false)
	require.NoError(t, err)
	text := v6rbContentText(t, v6rbDecode(t, body).contents[0])
	assert.True(t, strings.HasPrefix(text, v6rbQuestion), "texto preservado: %q", text)
	assert.Equal(t, 3, v6rbLineCount(text), "texto + duas notas")
	for _, note := range msgs[0].notes {
		assert.Contains(t, text, note)
	}
	assert.NotContains(t, string(body), "data:", "nada inline quando tudo degrada")

	retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
	require.NoError(t, err)
	assert.Equal(t, text, v6rbContentText(t, v6rbDecode(t, retry).contents[0]),
		"sem parte enviada o retry seria o mesmo texto-only")
	assert.Equal(t, 2, srv.count(), "dois GETs 404")
}

// v6rbBudget pins the aggregate inline budget (R4): two downloads summing above
// media.MaxMediaBytes leave only the first one sent inline, and the survivor
// is the first payload — not the second, which the Responses 50 MiB encoded
// cap would also reject on its own.
func v6rbBudget(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	first := v6rbWAVPayloadN(30 << 20)
	second := v6rbWAVPayloadN(35 << 20)
	// Cada áudio precisa caber no teto codificado do Responses (50 MiB, prefixo
	// incluso) para o veredito vir do orçamento agregado; a soma excede os
	// 64 MiB de media.MaxMediaBytes.
	require.Greater(t, len(first)+len(second), media.MaxMediaBytes, "a fixture precisa exceder o orçamento")
	for _, payload := range [][]byte{first, second} {
		require.Less(t, len("data:audio/wav;base64,")+base64.StdEncoding.EncodedLen(len(payload)),
			media.ResponsesAudioMaxBytes, "cada áudio precisa caber no teto codificado do Responses")
	}
	detected, ok := media.DetectMIME(first)
	require.True(t, ok, "a fixture precisa ser detectável")
	assert.Equal(t, "audio/wav", detected, "a fixture é áudio WAV")

	srv := newV6RBServer(t, map[string][]byte{
		"/a.wav": first,
		"/b.wav": second,
	})
	p := v6rbProvider(srv.baseURL())
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "audio", MimeType: "audio/wav", Filename: "a.wav", URL: srv.url("/a.wav")},
				{Type: "audio", MimeType: "audio/wav", Filename: "b.wav", URL: srv.url("/b.wav")},
			},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "só o primeiro cabe no orçamento")
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].parts, 1)
	assert.Len(t, msgs[0].notes, 1, "o segundo degrada por estourar o saldo")
	assert.Len(t, msgs[0].retryNotes, 1)
	assert.Contains(t, msgs[0].notes[0], "b.wav", "a nota identifica o anexo retirado")
	// A parte sobrevivente é a primeira: o áudio inlined decodifica para o
	// payload de /a.wav, não para o de /b.wav.
	assert.Equal(t, first, v6rbAudioBytes(t, style, msgs[0].parts[0]), "a parte que sobrou é a primeira")
	assert.Equal(t, 2, srv.count(), "os dois downloads acontecem")
	assert.Equal(t, 1, srv.countPath("/a.wav"))
	assert.Equal(t, 1, srv.countPath("/b.wav"))
}

// v6rbCancelled pins the cancellation: a cancelled context stops the mapping
// before any download and reports the context error.
func v6rbCancelled(t *testing.T) {
	t.Helper()

	srv := newV6RBServer(t, map[string][]byte{"/audio.wav": v6rbWAVPayload})
	p := v6rbProvider(srv.baseURL())
	cancelled, stop := context.WithCancel(context.Background())
	stop()

	msgs, count, err := p.mapMessages(cancelled, v6rbRequest(srv), false)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, msgs)
	assert.Zero(t, count)
	assert.Zero(t, srv.count(), "contexto cancelado não chega ao servidor")
}

// v6rbCancelledInFlight pins the cancellation with a GET in flight (R4: the
// context is checked after the download too). The cancelled attachment yields no
// part, no note and no degradation log: a transport failure caused by the
// cancellation is not a degradation.
func v6rbCancelledInFlight(t *testing.T) {
	t.Helper()

	const childEnv = "V6_RB_CANCEL_CHILD"
	if os.Getenv(childEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6Bodies$/^cancelamento_durante_get$")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		assert.NotContains(t, string(out), "ai_attachment_degraded",
			"cancelamento durante o GET não pode virar degradação logada")
		return
	}

	// O handler sinaliza que o GET está em voo e só então bloqueia até o
	// contexto do pedido morrer; uma goroutine cancela logo após o sinal.
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	base, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(base)
	defer cancel()

	go func() {
		<-started
		cancel()
	}()

	p := v6rbProvider(srv.URL + "/v1/")
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{{
				Type:     "audio",
				MimeType: "audio/wav",
				Filename: "audio.wav",
				URL:      srv.URL + "/audio.wav",
			}},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled, "cancelar durante o GET é erro de contexto")
	assert.Empty(t, msgs, "nenhuma mensagem com parte ou nota do anexo cancelado")
	assert.Zero(t, count)
}

// v6rbLogPerDegradation pins the degradation log (R4/R9): one
// ai_attachment_degraded event per fetch_failed attachment, and the text-only
// retry does not log it again.
func v6rbLogPerDegradation(t *testing.T, ctx context.Context) {
	t.Helper()

	const childEnv = "V6_RB_LOG_CHILD"
	if os.Getenv(childEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6Bodies$/^log_um_por_degradacao$")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)

		events := v6rbLogEvents(t, string(out), "ai_attachment_degraded")
		require.Len(t, events, 2, "um evento por falha de fetch, sem duplicar no retry")
		for _, entry := range events {
			assert.Equal(t, "fetch_failed", entry["reason"], "a degradação registra o motivo fechado")
			_, hasConversation := entry["conversation_id"]
			assert.False(t, hasConversation, "conversation_id nunca entra no log do adapter")
			_, hasAttachment := entry["attachment_id"]
			assert.False(t, hasAttachment, "attachment_id nunca entra no log do adapter")
		}
		for _, forbidden := range []string{"127.0.0.1", "clip.mp4", "figura.bin", "video/mp4"} {
			assert.NotContains(t, string(out), forbidden, "log sem URL, filename ou MIME bruto")
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	srv := newV6RBServer(t, nil)
	p := v6rbProvider(srv.baseURL())
	// Duas falhas de fetch 404 na mesma mensagem: o contador só prova "um log
	// por degradação" quando há mais de uma.
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{Type: "sticker", Filename: "figura.bin", URL: srv.url("/figura.bin")},
			},
		}},
	}

	msgs, _, err := p.mapMessages(ctx, req, false)
	require.NoError(t, err)
	require.Len(t, msgs[0].notes, 2, "as duas falhas geram nota")
	_, err = requestBody(msgs, v6rbModel, 7, 0.4, false, false)
	require.NoError(t, err)
	_, err = requestBody(msgs, v6rbModel, 7, 0.4, false, true)
	require.NoError(t, err)
}

// TestRetryAttachmentNoteSignedProxyURL pins the retry note of both custom
// styles: a signed media-proxy URL is appended to the note, while an unsigned
// proxy URL of another sent attachment stays out of the retry text.
func TestRetryAttachmentNoteSignedProxyURL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)

	for _, style := range v6rbStyles {
		t.Run(style.name, func(t *testing.T) {
			srv := newV6RBServer(t, map[string][]byte{
				"/api/v1/media/attachments/t/foto.png": v6rbPNGPayload,
				"/api/v1/media/attachments/t/doc.pdf":  []byte("%PDF-1.4\nv6rb-pdf\n"),
			})
			signed := srv.url("/api/v1/media/attachments/t/foto.png?exp=1700000000&sig=deadbeef")
			durable := srv.url("/api/v1/media/attachments/t/doc.pdf")
			p := v6rbProvider(srv.baseURL())
			req := &service.CompletionRequest{Messages: []service.Message{{
				Role: "user", Content: v6rbQuestion,
				Attachments: []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: signed},
					{Type: "document", MimeType: "application/pdf", Filename: "doc.pdf", URL: durable},
				},
			}}}

			msgs, count, err := p.mapMessages(ctx, req, style.responses)
			require.NoError(t, err)
			assert.Equal(t, 2, count)

			retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
			require.NoError(t, err)
			retryText := v6rbContentText(t, v6rbDecode(t, retry).contents[0])
			assert.Equal(t, 3, v6rbLineCount(retryText), "texto + duas notas, cada uma numa linha")
			assert.Contains(t, retryText,
				`[Anexo image "foto.png" retirado nesta tentativa somente texto. Disponível para download em: `+signed+`]`)
			assert.Contains(t, retryText,
				`[Anexo document "doc.pdf" retirado nesta tentativa somente texto.]`)
			assert.NotContains(t, retryText, durable, "URL durável sem assinatura fica fora da nota")
			assert.NotContains(t, string(retry), "data:", "retry texto-only não leva mídia inline")
		})
	}
}
