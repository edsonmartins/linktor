package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

const (
	ntvKey       = "sk-ntv-key"
	ntvModel     = "ntv-model"
	ntvSecret    = "ntv-corpo-segredo"
	ntvMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	ntvConvID    = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
	ntvAttachID  = "6ba7b812-9dad-11d1-80b4-00c04fd430c8"

	ntvChatOK   = `{"id":"chatcmpl-ntv","object":"chat.completion","created":1,"model":"ntv-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	ntvFailBody = `{"error":{"message":"` + ntvSecret + `"}}`
)

var (
	ntvPNG = []byte("\x89PNG\r\n\x1a\nntv-png")
	ntvWAV = []byte("RIFF\x18\x00\x00\x00WAVEntv")
	ntvMP4 = []byte("\x00\x00\x00\x18ftypmp42ntv-mp4")
	ntvPDF = []byte("%PDF-1.4\nntv-pdf\n")
)

// ntvCall records one POST that reached the test API server.
type ntvCall struct {
	method string
	path   string
	body   string
}

// ntvReply is one scripted API reply; the last reply repeats. gate/arrived
// hold a reply in flight for the admission tests.
type ntvReply struct {
	status  int
	body    string
	gate    <-chan struct{}
	arrived chan<- struct{}
}

// ntvServer serves attachment GETs from media (404 when absent; an empty
// payload is served as 200 with zero bytes) and scripted POST replies,
// counting GETs per path and recording every POST.
type ntvServer struct {
	mu         sync.Mutex
	calls      []ntvCall
	gets       map[string]int
	posts      int
	replies    []ntvReply
	media      map[string][]byte
	getGate    <-chan struct{}
	getArrived chan<- struct{}
	srv        *httptest.Server
}

func newNtvServer(t *testing.T, media map[string][]byte, replies ...ntvReply) *ntvServer {
	t.Helper()
	if replies == nil {
		replies = []ntvReply{{status: http.StatusOK, body: ntvChatOK}}
	}
	s := &ntvServer{media: media, replies: replies, gets: map[string]int{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			s.gets[r.URL.Path]++
			gate, arrived := s.getGate, s.getArrived
			s.mu.Unlock()
			if arrived != nil {
				select {
				case arrived <- struct{}{}:
				default:
				}
			}
			if gate != nil {
				<-gate
			}
			payload, ok := s.media[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(payload)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, ntvCall{method: r.Method, path: r.URL.Path, body: string(body)})
		s.posts++
		index := s.posts - 1
		s.mu.Unlock()
		reply := s.replies[len(s.replies)-1]
		if index < len(s.replies) {
			reply = s.replies[index]
		}
		if reply.arrived != nil {
			select {
			case reply.arrived <- struct{}{}:
			default:
			}
		}
		if reply.gate != nil {
			<-reply.gate
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ntvServer) url(path string) string { return s.srv.URL + path }

func (s *ntvServer) setGetGate(gate <-chan struct{}, arrived chan<- struct{}) {
	s.mu.Lock()
	s.getGate, s.getArrived = gate, arrived
	s.mu.Unlock()
}

func (s *ntvServer) postsCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posts
}

func (s *ntvServer) getsTotal() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

func (s *ntvServer) getsPath(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets[path]
}

func (s *ntvServer) allCalls() []ntvCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ntvCall(nil), s.calls...)
}

func ntvProvider(t *testing.T, serverURL string, allowLocal bool) *Provider {
	t.Helper()
	// Native CreateChatCompletion concatenates baseURL+"/chat/completions"
	// without path normalization (client.go:276): no trailing slash here, or
	// the path becomes /v1//chat/completions.
	return NewProvider(&ProviderConfig{
		APIKey:              ntvKey,
		BaseURL:             serverURL + "/v1",
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		AllowLocalEndpoints: allowLocal,
	})
}

func ntvComplete(t *testing.T, p *Provider, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return p.Complete(ctx, req)
}

func ntvImageAtt(url string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: url}
}

func ntvImageRequest(url string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:     ntvModel,
		MessageID: ntvMessageID,
		Messages: []service.Message{{
			Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{ntvImageAtt(url)},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

type ntvWireMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func ntvWireMessages(t *testing.T, body string) []ntvWireMessage {
	t.Helper()
	var wire struct {
		Messages []ntvWireMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &wire), body)
	return wire.Messages
}

func ntvLastContent(t *testing.T, body string) json.RawMessage {
	t.Helper()
	msgs := ntvWireMessages(t, body)
	require.NotEmpty(t, msgs, "corpo sem mensagens: %s", body)
	return msgs[len(msgs)-1].Content
}

func ntvChatParts(t *testing.T, body string) []mediamap.ChatPart {
	t.Helper()
	raw := ntvLastContent(t, body)
	require.NotEmpty(t, raw)
	require.Equal(t, byte('['), raw[0], "com anexos enviados o content é array: %s", raw)
	var parts []mediamap.ChatPart
	require.NoError(t, json.Unmarshal(raw, &parts), string(raw))
	return parts
}

func ntvChatText(t *testing.T, body string) string {
	t.Helper()
	raw := ntvLastContent(t, body)
	require.NotEmpty(t, raw)
	require.Equal(t, byte('"'), raw[0], "texto-only/retry mantém content string: %s", raw)
	var text string
	require.NoError(t, json.Unmarshal(raw, &text), string(raw))
	return text
}

func ntvDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	require.NotContains(t, dataURL, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, dataURL, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

func ntvLogEvents(t *testing.T, output, msg string) []map[string]any {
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

// ntvHoldDefaultPermits takes n permits from the shared DefaultAdmission and
// returns their aggregate release; each release is idempotent and also runs in
// t.Cleanup so a failed assertion never leaks a permit to another test.
func ntvHoldDefaultPermits(t *testing.T, n int) func() {
	t.Helper()
	releases := make([]func(), 0, n)
	for i := 0; i < n; i++ {
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		releases = append(releases, rel)
		t.Cleanup(rel)
	}
	return func() {
		for _, rel := range releases {
			rel()
		}
	}
}

// ntvAcquireAllNow proves that n permits are free: it takes all of them with a
// short timeout and releases them.
func ntvAcquireAllNow(t *testing.T, n int) {
	t.Helper()
	releases := make([]func(), 0, n)
	for i := 0; i < n; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		rel, err := mediamap.DefaultAdmission.Acquire(ctx)
		cancel()
		require.NoError(t, err, "permissão %d deveria estar livre (vazamento de release?)", i)
		releases = append(releases, rel)
		t.Cleanup(rel)
	}
	for _, rel := range releases {
		rel()
	}
}

func TestNativeMultimodalMappingTextOnly(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, true)

	t.Run("sem_anexos_mensagens_intactas", func(t *testing.T) {
		req := &service.CompletionRequest{
			SystemPrompt: "sys",
			Messages: []service.Message{
				{Role: "user", Content: "u1"},
				{Role: "assistant", Content: "a1"},
				{Role: "user", Content: "u2"},
			},
		}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Zero(t, sent)
		want := []ChatMessage{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "u1"},
			{Role: "assistant", Content: "a1"},
			{Role: "user", Content: "u2"},
		}
		assert.Equal(t, want, first, "content string idêntico ao atual")
		assert.Equal(t, want, retry)
		assert.Zero(t, mediaSrv.getsTotal())
		assert.Nil(t, nativeCurrentAttachments(req))
	})

	t.Run("sem_mensagens_listas_vazias", func(t *testing.T) {
		req := &service.CompletionRequest{}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Zero(t, sent)
		assert.NotNil(t, first)
		assert.NotNil(t, retry)
		assert.Empty(t, first)
		assert.Empty(t, retry)
		assert.Nil(t, nativeCurrentAttachments(req))
	})

	t.Run("anexos_do_historico_ignorados", func(t *testing.T) {
		req := &service.CompletionRequest{Messages: []service.Message{
			{Role: "user", Content: "antiga", Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))}},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "atual"},
		}}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Zero(t, sent, "somente a mensagem atual mapeia anexos")
		assert.Zero(t, mediaSrv.getsTotal(), "anexo do histórico não é buscado")
		assert.Nil(t, nativeCurrentAttachments(req))
		want := []ChatMessage{
			{Role: "user", Content: "antiga"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "atual"},
		}
		assert.Equal(t, want, first)
		assert.Equal(t, want, retry)
	})
}

func TestNativeMultimodalMappingParts(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{
		"/foto.png":  ntvPNG,
		"/audio.wav": ntvWAV,
		"/clip.mp4":  ntvMP4,
		"/doc.pdf":   ntvPDF,
		"/fig.png":   ntvPNG,
	})
	p := ntvProvider(t, mediaSrv.srv.URL, true)

	t.Run("imagem_audio_video_arquivo_em_ordem", func(t *testing.T) {
		req := &service.CompletionRequest{Messages: []service.Message{{
			Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: mediaSrv.url("/foto.png")},
				{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: mediaSrv.url("/audio.wav")},
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: mediaSrv.url("/clip.mp4")},
				{Type: "document", MimeType: "application/pdf", Filename: "rel/a'b.pdf", URL: mediaSrv.url("/doc.pdf")},
				{Type: "sticker", MimeType: "image/png", Filename: "fig.png", URL: mediaSrv.url("/fig.png")},
			},
		}}}
		before := mediaSrv.getsTotal()
		first, _, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, 5, sent)
		assert.Equal(t, before+5, mediaSrv.getsTotal(), "um GET por anexo")
		require.Len(t, first, 1)
		parts, ok := first[0].Content.([]mediamap.ChatPart)
		require.True(t, ok, "com partes enviadas o content é []mediamap.ChatPart: %T", first[0].Content)
		require.Len(t, parts, 6, "parte texto + cinco mídias na ordem dos anexos")
		assert.Equal(t, mediamap.ChatPart{Type: "text", Text: "olha"}, parts[0])
		require.NotNil(t, parts[1].ImageURL)
		assert.Equal(t, "image_url", parts[1].Type)
		assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(ntvPNG), parts[1].ImageURL.URL)
		require.NotNil(t, parts[2].InputAudio)
		assert.Equal(t, "input_audio", parts[2].Type)
		assert.Equal(t, base64.StdEncoding.EncodeToString(ntvWAV), parts[2].InputAudio.Data, "input_audio leva base64 puro")
		assert.Equal(t, "wav", parts[2].InputAudio.Format)
		require.NotNil(t, parts[3].File)
		assert.Equal(t, "file", parts[3].Type)
		assert.Equal(t, "data:video/mp4;base64,"+base64.StdEncoding.EncodeToString(ntvMP4), parts[3].File.FileData)
		assert.Equal(t, "clip.mp4", parts[3].File.Filename)
		require.NotNil(t, parts[4].File)
		assert.Equal(t, "file", parts[4].Type)
		assert.Equal(t, "data:application/pdf;base64,"+base64.StdEncoding.EncodeToString(ntvPDF), parts[4].File.FileData)
		assert.Equal(t, "rel_a_b.pdf", parts[4].File.Filename, "filename sanitizado")
		require.NotNil(t, parts[5].File)
		assert.Equal(t, "file", parts[5].Type, "tipo desconhecido também é enviado como file (SupportsAll)")
		assert.Equal(t, "fig.png", parts[5].File.Filename)
		assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(ntvPNG), parts[5].File.FileData)
	})

	t.Run("sem_texto_nao_emite_parte_text", func(t *testing.T) {
		req := &service.CompletionRequest{Messages: []service.Message{{
			Role:        "user",
			Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))},
		}}}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, 1, sent)
		parts, ok := first[0].Content.([]mediamap.ChatPart)
		require.True(t, ok)
		require.Len(t, parts, 1, "sem texto/notas não há parte text")
		assert.Equal(t, "image_url", parts[0].Type)
		retryText, ok := retry[0].Content.(string)
		require.True(t, ok, "retry é string")
		assert.Equal(t, `[Anexo image "foto.png" retirado nesta tentativa somente texto.]`, retryText)
	})
}

// TestNativeRetryAttachmentNoteSignedProxyURL pins the native Chat retry note:
// a signed media-proxy URL is appended to the note and the retry stays a single
// line per note.
func TestNativeRetryAttachmentNoteSignedProxyURL(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/api/v1/media/attachments/t/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, true)
	signed := mediaSrv.url("/api/v1/media/attachments/t/foto.png?exp=1700000000&sig=deadbeef")
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role: "user", Content: "olha",
		Attachments: []service.MediaAttachment{{
			Type: "image", MimeType: "image/png", Filename: "foto.png", URL: signed,
		}},
	}}}

	first, retry, sent, err := p.nativeMessages(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, sent)
	require.Len(t, first, 1)
	require.Len(t, retry, 1)
	retryText, ok := retry[0].Content.(string)
	require.True(t, ok, "retry é content string: %T", retry[0].Content)
	assert.Equal(t,
		"olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto. Disponível para download em: "+signed+"]",
		retryText)
	assert.Equal(t, 1, mediaSrv.getsTotal(), "um GET no total, nenhum no retry")
}

func TestNativeMultimodalMappingDegradation(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{
		"/ok.png":    ntvPNG,
		"/empty.bin": {},
		"/first.png": ntvPNG,
	})
	p := ntvProvider(t, mediaSrv.srv.URL, true)
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role: "user", Content: "olha",
		Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "inv.png", URL: "ftp://example.invalid/inv.png"},
			{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: mediaSrv.url("/ok.png"), SizeBytes: media.MaxMediaBytes + 1},
			{Type: "image", MimeType: "image/png", Filename: "sumiu.png", URL: mediaSrv.url("/sumiu.png")},
			{Type: "document", MimeType: "application/octet-stream", Filename: "vazio.bin", URL: mediaSrv.url("/empty.bin")},
			{Type: "image", MimeType: "image/png", Filename: "primeira.png", URL: mediaSrv.url("/first.png"), SizeBytes: media.MaxMediaBytes},
			{Type: "image", MimeType: "image/png", Filename: "depois.png", URL: mediaSrv.url("/ok.png"), SizeBytes: media.MaxMediaBytes - 5},
		},
	}}}
	first, retry, sent, err := p.nativeMessages(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, sent, "só a primeira imagem dentro do saldo é enviada")
	assert.Equal(t, 3, mediaSrv.getsTotal(), "GETs: /sumiu.png (404), /empty.bin (vazio) e /first.png")
	assert.Equal(t, 1, mediaSrv.getsPath("/sumiu.png"))
	assert.Equal(t, 1, mediaSrv.getsPath("/empty.bin"))
	assert.Equal(t, 1, mediaSrv.getsPath("/first.png"))
	assert.Zero(t, mediaSrv.getsPath("/ok.png"), "URL inválida e acima do teto/saldo não fazem GET")

	require.Len(t, first, 1)
	parts, ok := first[0].Content.([]mediamap.ChatPart)
	require.True(t, ok, "com uma parte enviada o content é array")
	require.Len(t, parts, 2, "parte texto com notas + imagem enviada")
	assert.Equal(t, "text", parts[0].Type)
	lines := strings.Split(parts[0].Text, "\n")
	require.Len(t, lines, 6, "texto + cinco notas de degradação")
	assert.Equal(t, "olha", lines[0])
	assert.Contains(t, lines[1], "URL inválida")
	assert.Contains(t, lines[2], "tamanho acima do limite")
	assert.Contains(t, lines[2], "grande.pdf")
	assert.Contains(t, lines[3], "falha ao obter o arquivo")
	assert.Contains(t, lines[4], "arquivo vazio")
	assert.Contains(t, lines[5], "tamanho acima do limite")
	assert.Contains(t, lines[5], "depois.png")
	assert.NotContains(t, parts[0].Text, "tipo não suportado pelo provedor", "SupportsAll não emite unsupported_media")
	assert.Equal(t, "image_url", parts[1].Type)

	retryText, ok := retry[0].Content.(string)
	require.True(t, ok, "retry é content string: %T", retry[0].Content)
	retryLines := strings.Split(retryText, "\n")
	require.Len(t, retryLines, 7, "texto + cinco notas de degradação + nota de retirada")
	assert.Equal(t, "olha", retryLines[0])
	assert.Equal(t, `[Anexo image "primeira.png" retirado nesta tentativa somente texto.]`, retryLines[6])
}

func TestNativeMultimodalMappingPolicy(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, false) // política restritiva: loopback bloqueado
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role:        "user",
		Content:     "olha",
		Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))},
	}}}
	first, retry, sent, err := p.nativeMessages(context.Background(), req)
	require.NoError(t, err)
	assert.Zero(t, sent, "política restritiva degrada antes de enviar")
	assert.Zero(t, mediaSrv.getsTotal(), "o GET de loopback é bloqueado no dial")
	text, ok := first[0].Content.(string)
	require.True(t, ok, "tudo degradado mantém content string")
	assert.Contains(t, text, "falha ao obter o arquivo")
	assert.Equal(t, first, retry, "sem parte enviada, retry não muda o conteúdo")
}

func TestNativeMultimodalMappingCancel(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role:        "user",
		Content:     "olha",
		Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))},
	}}}
	first, retry, sent, err := p.nativeMessages(ctx, req)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, first)
	assert.Nil(t, retry)
	assert.Zero(t, sent)
	assert.Zero(t, mediaSrv.getsTotal())
}
