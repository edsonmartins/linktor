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

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// v6ciServer serves one fixed status/body and counts every request that
// arrives, so the test can prove a kind never fetched a URL it should not.
type v6ciServer struct {
	mu   sync.Mutex
	gets int
	srv  *httptest.Server
}

func newV6CIServer(t *testing.T, status int, body []byte) *v6ciServer {
	t.Helper()
	s := &v6ciServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets++
		s.mu.Unlock()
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

// v6ciPart decodes the mapped part through JSON, so the assertions stay on the
// wire shape and never on the concrete Go type. Chat media parts omit the text
// key; only the text part carries it, always present even empty (Task 1
// contract in custom_types_test.go).
func v6ciPart(t *testing.T, part any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(part)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got), string(raw))
	return got
}

// TestV6ChatInput pins the Chat input matrix (R4): image travels by URL with no
// GET, audio is inlined as pure base64 with the canonical wav/mp3 format, PDF is
// inlined as a data URL with a sanitized filename, and every unsupported kind
// (video, unknown type, Ogg, non-PDF, invalid URL, empty download, over balance)
// degrades to a nil part with zero debit and no GET.
func TestV6ChatInput(t *testing.T) {
	balance := media.MaxMediaBytes

	// mapAtt maps one attachment through a provider whose BaseURL points at the
	// test server, so any GET the mapping performs is observable.
	mapAtt := func(t *testing.T, baseURL string, att service.MediaAttachment, left int) (any, int, string) {
		t.Helper()
		p := newV6CIProvider(baseURL)
		return p.mapChatAttachment(v6ciCtx(t), v6ciRequest(att), att, left)
	}

	t.Run("imagem_url_sem_get", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, nil)
		att := service.MediaAttachment{
			Type:     "image",
			MimeType: "image/png",
			Filename: "foto.png",
			URL:      srv.url("/foto.png"),
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		require.NotNil(t, part)
		assert.Empty(t, reason, "parte aceita não devolve motivo")
		assert.Zero(t, used, "parte por URL não consome saldo")
		assert.Equal(t, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": att.URL},
		}, v6ciPart(t, part), "imagem viaja como image_url com a URL original")
		assert.Zero(t, srv.count(), "imagem por URL não faz GET")
	})

	// audio/wav, audio/x-wav, audio/mpeg and audio/mp3 all normalize to the
	// canonical wav/mp3 format and inline the exact bytes the GET returned.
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
			assert.Equal(t, map[string]any{
				"type": "input_audio",
				"input_audio": map[string]any{
					"data":   base64.StdEncoding.EncodeToString(tc.payload),
					"format": tc.format,
				},
			}, v6ciPart(t, part), "áudio inline com format canônico e base64 padrão puro")
		})
	}

	t.Run("pdf_inline_nome_sanitize", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciPDFPayload)
		att := service.MediaAttachment{
			Type:     "document",
			MimeType: "application/pdf",
			Filename: "rel/a'b.pdf",
			URL:      srv.url("/doc.pdf"),
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		require.NotNil(t, part)
		assert.Empty(t, reason)
		assert.Equal(t, 1, srv.count())
		assert.Equal(t, len(v6ciPDFPayload), used, "inline debita o tamanho real baixado")
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{
				"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(v6ciPDFPayload),
				"filename":  "rel_a_b.pdf",
			},
		}, v6ciPart(t, part), "PDF inline com data URL prefixada e nome sanitizado")
	})

	t.Run("pdf_nome_inutil_fallback", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciPDFPayload)
		att := service.MediaAttachment{
			Type:     "document",
			MimeType: "application/pdf",
			URL:      srv.url("/doc.pdf"),
		}
		part, _, reason := mapAtt(t, srv.baseURL(), att, balance)
		require.NotNil(t, part)
		assert.Empty(t, reason)
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{
				"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(v6ciPDFPayload),
				"filename":  "document.pdf",
			},
		}, v6ciPart(t, part), "nome inutilizável cai no fallback document.pdf")
	})

	// Unsupported kinds never reach the server: no GET, no part, no debit.
	for _, tc := range []struct {
		name string
		kind service.MediaAttachment
	}{
		{"video", service.MediaAttachment{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4"}},
		{"tipo_desconhecido", service.MediaAttachment{Type: "sticker", Filename: "figura.bin"}},
		{"ogg", service.MediaAttachment{Type: "audio", MimeType: "audio/ogg", Filename: "audio.ogg"}},
		{"documento_nao_pdf", service.MediaAttachment{Type: "document", MimeType: "application/zip", Filename: "arquivo.zip"}},
	} {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, v6ciWAVPayload)
			att := tc.kind
			att.URL = srv.url("/midia")
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			assert.Nil(t, part, "kind não suportado não produz parte")
			assert.Zero(t, used, "kind não suportado não consome saldo")
			assert.NotEmpty(t, reason, "degradação devolve motivo fechado")
			assert.Zero(t, srv.count(), "kind não suportado não faz GET")
		})
	}

	t.Run("neg_url_invalida", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, nil)
		att := service.MediaAttachment{
			Type:     "image",
			MimeType: "image/png",
			Filename: "foto.png",
			URL:      "http://v6ci_user:v6ci_pass@" + srv.host() + "/foto.png",
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.NotEmpty(t, reason)
		assert.Zero(t, srv.count(), "URL com credencial não chega ao servidor")
	})

	t.Run("neg_download_vazio", func(t *testing.T) {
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
		assert.NotEmpty(t, reason)
	})

	t.Run("neg_acima_do_saldo", func(t *testing.T) {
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
		assert.NotEmpty(t, reason)
	})
}

// Payloads only have to be fetchable: input mapping never inspects bytes (R6
// MIME detection is an output rule), so only their length and base64 matter.
var (
	v6ciWAVPayload = []byte("RIFF\x18\x00\x00\x00WAVEv6ci-wav")
	v6ciMP3Payload = []byte("ID3\x03\x00\x00\x00\x00\x00\x00v6ci-mp3")
	v6ciPDFPayload = []byte("%PDF-1.4\nv6ci-pdf\n")
)
