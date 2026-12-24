package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// v6ciServer serves one fixed status/body and counts every GET that arrives,
// so the test can prove each attachment performs exactly one GET.
type v6ciServer struct {
	mu   sync.Mutex
	gets int
	srv  *httptest.Server
}

func newV6CIServer(t *testing.T, status int, body []byte) *v6ciServer {
	t.Helper()
	s := &v6ciServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			s.gets++
			s.mu.Unlock()
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6ciServer) baseURL() string { return s.srv.URL + "/v1/" }

func (s *v6ciServer) url(path string) string { return s.srv.URL + path }

func (s *v6ciServer) host() string { return strings.TrimPrefix(s.srv.URL, "http://") }

func (s *v6ciServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func newV6CIProvider(baseURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6ci-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
}

func v6ciCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6ciRequest puts the attachment on the current (last) user message, the only
// place mapMessages maps attachments from.
func v6ciRequest(att service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		MessageID: "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		Messages: []service.Message{{
			Role:        "user",
			Content:     "olá",
			Attachments: []service.MediaAttachment{att},
		}},
	}
}

// v6ciJSON marshals a mapped part so assertions stay on the wire shape and can
// also prove the original attachment URL never appears in the body.
func v6ciJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

// v6ciPart decodes the mapped part through JSON, so the assertions stay on the
// wire shape and never on the concrete Go type. Chat media parts omit the text
// key; only the text part carries it, always present even empty (Task 1
// contract in custom_types_test.go).
func v6ciPart(t *testing.T, part any) map[string]any {
	t.Helper()
	raw := v6ciJSON(t, part)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &got), raw)
	return got
}

// v6ciDataURL decodes a standard base64 data URL into its MIME and bytes,
// rejecting line breaks so the wire carries canonical base64.
func v6ciDataURL(t *testing.T, raw string) (string, []byte) {
	t.Helper()
	assert.NotContains(t, raw, "\n", "data URL não pode ter quebras de linha")
	assert.NotContains(t, raw, "\r", "data URL não pode ter quebras de linha")
	prefix, encoded, ok := strings.Cut(raw, ",")
	require.True(t, ok, "data URL deve conter vírgula: %q", raw)
	const scheme = "data:"
	const suffix = ";base64"
	require.True(t, strings.HasPrefix(prefix, scheme), "data URL deve começar com data:: %q", prefix)
	require.True(t, strings.HasSuffix(prefix, suffix), "data URL deve usar base64: %q", prefix)
	data, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err, "data URL deve carregar base64 padrão: %q", raw)
	return strings.TrimSuffix(strings.TrimPrefix(prefix, scheme), suffix), data
}

// TestV6ChatInput pins the Chat inline contract: every attachment kind is
// downloaded once, debited by its real size and sent inline — image as a data
// URL, audio as pure standard base64 with the format from inlineAudioFormat,
// and any other kind as a file data URL with a filename from inlineFilename.
// Local failures keep degrading to a nil part with zero debit and a closed
// reason; no unsupported-kind or unsupported-MIME refusal remains on the send
// path.
func TestV6ChatInput(t *testing.T) {
	balance := media.MaxMediaBytes

	// mapAtt maps one attachment through a provider whose BaseURL points at the
	// test server, so any GET the mapping performs is observable.
	mapAtt := func(t *testing.T, baseURL string, att service.MediaAttachment, left int) (any, int, string) {
		t.Helper()
		p := newV6CIProvider(baseURL)
		return p.mapChatAttachment(v6ciCtx(t), v6ciRequest(att), att, left)
	}

	for _, tc := range []struct {
		name    string
		mime    string
		payload []byte
		want    string
	}{
		{"image_inline_declared_alias", "image/jpg", v6ciPNGPayload, "image/jpeg"},
		{"image_inline_empty_mime_detects_png", "", v6ciPNGPayload, "image/png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, tc.payload)
			att := service.MediaAttachment{
				Type:     "image",
				MimeType: tc.mime,
				Filename: "foto.png",
				URL:      srv.url("/foto.png?sig=v6ci_signed_query"),
			}
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			require.NotNil(t, part)
			assert.Empty(t, reason)
			assert.Equal(t, 1, srv.count(), "imagem é baixada uma vez")
			assert.Equal(t, len(tc.payload), used, "inline debita o tamanho real baixado")
			wire := v6ciPart(t, part)
			assert.Equal(t, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": "data:" + tc.want + ";base64," + base64.StdEncoding.EncodeToString(tc.payload)},
			}, wire, "imagem inline como data URL com o MIME resolvido")
			obj, ok := wire["image_url"].(map[string]any)
			require.True(t, ok, "image_url deve ser objeto no Chat: %v", wire)
			rawURL, ok := obj["url"].(string)
			require.True(t, ok, "image_url.url deve ser string: %v", obj)
			mime, data := v6ciDataURL(t, rawURL)
			assert.Equal(t, tc.want, mime, "MIME resolvido no data URL")
			assert.Equal(t, tc.payload, data, "data URL decodifica para os bytes do GET")
			assert.NotContains(t, v6ciJSON(t, part), att.URL, "a URL do anexo não vai no corpo")
		})
	}

	for _, tc := range []struct {
		name    string
		mime    string
		format  string
		payload []byte
	}{
		{"wav", "audio/wav", "wav", v6ciWAVPayload},
		{"x_wav_alias", "audio/x-wav", "wav", v6ciWAVPayload},
		{"mpeg", "audio/mpeg", "mp3", v6ciMP3Payload},
		{"mp3_alias", "audio/mp3", "mp3", v6ciMP3Payload},
		{"ogg", "audio/ogg", "ogg", v6ciOGGPayload},
		{"opus", "audio/opus", "opus", v6ciOPUSPayload},
		{"empty_mime_detects_wav", "", "wav", v6ciWAVPayload},
	} {
		t.Run("audio_"+tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, tc.payload)
			att := service.MediaAttachment{
				Type:     "audio",
				MimeType: tc.mime,
				Filename: "audio.bin",
				URL:      srv.url("/audio"),
			}
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			require.NotNil(t, part)
			assert.Empty(t, reason)
			assert.Equal(t, 1, srv.count(), "áudio é baixado uma vez")
			assert.Equal(t, len(tc.payload), used, "inline debita o tamanho real baixado")
			wire := v6ciPart(t, part)
			assert.Equal(t, map[string]any{
				"type": "input_audio",
				"input_audio": map[string]any{
					"data":   base64.StdEncoding.EncodeToString(tc.payload),
					"format": tc.format,
				},
			}, wire, "áudio inline com format de inlineAudioFormat e base64 padrão puro")
			obj, ok := wire["input_audio"].(map[string]any)
			require.True(t, ok, "input_audio deve ser objeto: %v", wire)
			dataField, ok := obj["data"].(string)
			require.True(t, ok, "input_audio.data deve ser string: %v", obj)
			decoded, err := base64.StdEncoding.DecodeString(dataField)
			require.NoError(t, err, "input_audio.data deve ser base64 padrão puro")
			assert.Equal(t, tc.payload, decoded, "data decodifica para os bytes do GET")
			assert.NotContains(t, v6ciJSON(t, part), att.URL, "a URL do anexo não vai no corpo")
		})
	}

	for _, tc := range []struct {
		name     string
		kind     string
		mime     string
		filename string
		payload  []byte
		wantMIME string
		wantName string
	}{
		{"pdf_sanitized_name", "document", "application/pdf", "rel/a'b.pdf", v6ciPDFPayload, "application/pdf", "rel_a_b.pdf"},
		{"pdf_fallback_name", "document", "application/pdf", "", v6ciPDFPayload, "application/pdf", "document.pdf"},
		{"zip_non_pdf_inline", "document", "application/zip", "arquivo.zip", v6ciZIPPayload, "application/zip", "arquivo.zip"},
		{"zip_empty_mime_detects_zip", "document", "", "arquivo.zip", v6ciZIPPayload, "application/zip", "arquivo.zip"},
		{"video_type_inline", "video", "video/mp4", "clip.mp4", v6ciMP4Payload, "video/mp4", "clip.mp4"},
		{"unknown_type_sticker_file", "sticker", "image/png", "fig/ura.png", v6ciPNGPayload, "image/png", "fig_ura.png"},
		{"unknown_type_sticker_fallback", "sticker", "", "", v6ciOpaquePayload, "application/octet-stream", "document.bin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, tc.payload)
			att := service.MediaAttachment{
				Type:     tc.kind,
				MimeType: tc.mime,
				Filename: tc.filename,
				URL:      srv.url("/doc"),
			}
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			require.NotNil(t, part)
			assert.Empty(t, reason)
			assert.Equal(t, 1, srv.count(), "arquivo é baixado uma vez")
			assert.Equal(t, len(tc.payload), used, "inline debita o tamanho real baixado")
			wire := v6ciPart(t, part)
			assert.Equal(t, map[string]any{
				"type": "file",
				"file": map[string]any{
					"file_data": "data:" + tc.wantMIME + ";base64," + base64.StdEncoding.EncodeToString(tc.payload),
					"filename":  tc.wantName,
				},
			}, wire, "arquivo inline como data URL com filename resolvido")
			obj, ok := wire["file"].(map[string]any)
			require.True(t, ok, "file deve ser objeto no Chat: %v", wire)
			rawData, ok := obj["file_data"].(string)
			require.True(t, ok, "file.file_data deve ser string: %v", obj)
			mime, data := v6ciDataURL(t, rawData)
			assert.Equal(t, tc.wantMIME, mime, "MIME resolvido no data URL")
			assert.Equal(t, tc.payload, data, "data URL decodifica para os bytes do GET")
			assert.NotContains(t, v6ciJSON(t, part), att.URL, "a URL do anexo não vai no corpo")
		})
	}

	t.Run("negative_invalid_url", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciPNGPayload)
		att := service.MediaAttachment{
			Type:     "image",
			MimeType: "image/png",
			Filename: "foto.png",
			URL:      "http://v6ci_user:v6ci_pass@" + srv.host() + "/foto.png",
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.Equal(t, degradeInvalidURL, reason)
		assert.Zero(t, srv.count(), "URL com credencial não chega ao servidor")
	})

	t.Run("negative_empty_download", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, nil)
		att := service.MediaAttachment{
			Type:     "audio",
			MimeType: "audio/wav",
			Filename: "audio.wav",
			URL:      srv.url("/audio.wav"),
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.Equal(t, degradeEmptyDownload, reason)
		assert.Equal(t, 1, srv.count(), "download vazio vem de um GET com corpo vazio")
	})

	t.Run("negative_over_balance", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciWAVPayload)
		att := service.MediaAttachment{
			Type:     "audio",
			MimeType: "audio/wav",
			Filename: "audio.wav",
			URL:      srv.url("/audio.wav"),
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, len(v6ciWAVPayload)-1)
		assert.Nil(t, part, "corpo acima do saldo não produz parte")
		assert.Zero(t, used, "corpo acima do saldo não consome saldo")
		assert.Equal(t, degradeTooLarge, reason)
		assert.Equal(t, 1, srv.count(), "saldo real só é conhecido depois do GET")
	})

	t.Run("negative_declared_size_above_cap", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciPNGPayload)
		att := service.MediaAttachment{
			Type:      "image",
			MimeType:  "image/png",
			Filename:  "foto.png",
			URL:       srv.url("/foto.png"),
			SizeBytes: media.MaxMediaBytes + 1,
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.Equal(t, degradeTooLarge, reason)
		assert.Zero(t, srv.count(), "SizeBytes acima do teto não faz GET")
	})
}

// Payloads are fetchable bytes; declared MIME wins when present, so only the
// empty-MIME cases depend on byte detection (PNG, WAV, ZIP and opaque zeros).
var (
	v6ciWAVPayload    = []byte("RIFF\x18\x00\x00\x00WAVEv6ci-wav")
	v6ciMP3Payload    = []byte("ID3\x03\x00\x00\x00\x00\x00\x00v6ci-mp3")
	v6ciPDFPayload    = []byte("%PDF-1.4\nv6ci-pdf\n")
	v6ciPNGPayload    = []byte("\x89PNG\r\n\x1a\nv6ci-png")
	v6ciZIPPayload    = []byte("PK\x03\x04v6ci-zip")
	v6ciOGGPayload    = []byte("OggS\x00\x02v6ci-ogg")
	v6ciOPUSPayload   = []byte("OggS\x00\x02OpusHeadv6ci")
	v6ciMP4Payload    = []byte("\x00\x00\x00\x18ftypisomv6ci-mp4")
	v6ciOpaquePayload = make([]byte, 32)
)
