package ollama

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/logger"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProvider_RetryTextOnly(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nretry-image")
	b64 := base64.StdEncoding.EncodeToString(payload)

	t.Run("4xx_com_anexos_faz_um_retry_texto_only", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusOK}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)

		resp, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		posts := api.posts()
		require.Len(t, posts, 2, "4xx com anexo enviado faz exatamente um retry")

		first := decodeOllamaRequest(t, posts[0])
		require.Len(t, first.Messages, 1)
		assert.Equal(t, "ola", first.Messages[0].Content)
		require.Len(t, first.Messages[0].Images, 1)
		assert.Equal(t, b64, first.Messages[0].Images[0])

		second := decodeOllamaRequest(t, posts[1])
		require.Len(t, second.Messages, 1)
		assert.Equal(t, "ola\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]", second.Messages[0].Content)
		assert.Empty(t, second.Messages[0].Images)
		assert.NotContains(t, posts[1], `"images"`)
		assert.Equal(t, 1, media.total(), "GET não se repete no retry")
	})

	t.Run("4xx_preserva_nota_de_degradacao_no_retry", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusOK}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		audio := service.MediaAttachment{
			Type: "audio", MimeType: "audio/wav", Filename: "a.wav",
			URL: media.srv.URL + "/a.wav",
		}

		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{
					ollamaImageAtt(media.srv.URL+"/a.png", "foto.png"),
					audio,
				},
			}},
		})
		require.NoError(t, err)
		posts := api.posts()
		require.Len(t, posts, 2)
		first := decodeOllamaRequest(t, posts[0])
		assert.Equal(t, "ola\n[Anexo audio \"a.wav\" não enviado ao modelo: tipo não suportado pelo provedor.]", first.Messages[0].Content)
		require.Len(t, first.Messages[0].Images, 1)
		second := decodeOllamaRequest(t, posts[1])
		assert.Equal(t, "ola\n[Anexo audio \"a.wav\" não enviado ao modelo: tipo não suportado pelo provedor.]\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]", second.Messages[0].Content)
		assert.Empty(t, second.Messages[0].Images)
		assert.Equal(t, 1, media.total(), "só a imagem faz GET; retry não repete GET")
	})

	t.Run("4xx_sem_anexos_nao_repete", func(t *testing.T) {
		api := newOllamaChatServer(t, []int{http.StatusBadRequest}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.Error(t, err)
		assert.Len(t, api.posts(), 1)
	})

	t.Run("5xx_com_anexos_nao_repete", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		api := newOllamaChatServer(t, []int{http.StatusInternalServerError}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		require.Error(t, err)
		assert.Len(t, api.posts(), 1)
		assert.Equal(t, 1, media.total())
	})

	t.Run("4xx_sem_anexos_enviados_nao_repete", func(t *testing.T) {
		api := newOllamaChatServer(t, []int{http.StatusBadRequest}, nil)
		p := newTestOllamaProvider(api.srv.URL, true)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{{
					Type: "audio", MimeType: "audio/wav", Filename: "a.wav",
					URL: "https://cdn.v6o4.example/a.wav",
				}},
			}},
		})
		require.Error(t, err)
		assert.Len(t, api.posts(), 1, "todos degradados: nenhum anexo enviado, sem retry")
	})

	t.Run("ctx_cancelado_nao_repete", func(t *testing.T) {
		media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		p := &Provider{
			client: &Client{
				httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					cancel()
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"error":"rejected"}`)),
						Request:    r,
					}, nil
				})},
				baseURL:     "http://ollama.invalid",
				rateLimiter: rate.NewLimiter(rate.Inf, 1),
			},
			policy:       egress.Policy{AllowLocal: true},
			defaultModel: "m",
		}

		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		require.Error(t, err)
		assert.Equal(t, 1, calls, "ctx cancelado não pode tentar o retry")
		var statusErr mediamap.StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
		assert.Contains(t, err.Error(), "API error (400)")
	})
}

func TestProvider_RetryFailureDoesNotLeakUpstream(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nhostile-media")
	b64 := base64.StdEncoding.EncodeToString(payload)
	const secret = "sk-v6o4-upstream-secret"
	hostile := `{"error":"echo ` + secret + ` ` + b64 + ` data:image/png;base64,` + b64 + `"}`
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusBadGateway}, []string{hostile, hostile})
	p := newTestOllamaProvider(api.srv.URL, true)

	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
		}},
	})
	require.Error(t, err)
	require.Len(t, api.posts(), 2, "o retry falho acontece uma vez e não repete de novo")
	for _, forbidden := range []string{secret, b64, "data:image", "echo"} {
		assert.NotContains(t, err.Error(), forbidden)
	}
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadGateway, statusErr.HTTPStatus())
}

func TestOllamaRetryLog(t *testing.T) {
	const messageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	if os.Getenv("OLLAMA_RETRY_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOllamaRetryLog$")
		cmd.Env = append(os.Environ(), "OLLAMA_RETRY_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		for _, field := range []string{
			`"msg":"ai_multimodal_retry_text_only"`,
			`"status":400`,
			`"attachment_count":1`,
			`"message_id":"` + messageID + `"`,
		} {
			assert.Contains(t, text, field)
		}
		for _, forbidden := range []string{
			"6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			"6ba7b812-9dad-11d1-80b4-00c04fd430c8",
			"v6o4_signed", "http://", "127.0.0.1", "foto.png",
			"v6o4_media_bytes", "djZvNF9tZWRpYV9ieXRlcw==",
			"conversation_id", "attachment_id",
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	payload := []byte("v6o4_media_bytes")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, []int{http.StatusBadRequest, http.StatusOK}, nil)
	p := newTestOllamaProvider(api.srv.URL, true)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		MessageID:      messageID,
		ConversationID: "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{{
				ID:       "6ba7b812-9dad-11d1-80b4-00c04fd430c8",
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      media.srv.URL + "/a.png?sig=v6o4_signed",
			}},
		}},
	})
	require.NoError(t, err)
}
