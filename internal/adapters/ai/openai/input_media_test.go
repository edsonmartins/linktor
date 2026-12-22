package openai

import (
	"context"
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
	"github.com/msgfy/linktor/pkg/logger"
)

// v6imServer serves one fixed status/body and records every request that
// arrives, so a test can prove a URL was never fetched.
type v6imServer struct {
	mu      sync.Mutex
	gets    int
	method  string
	auth    string
	authKey bool
	status  int
	body    []byte
	srv     *httptest.Server
}

func newV6IMServer(status int, body []byte) *v6imServer {
	s := &v6imServer{status: status, body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets++
		s.method = r.Method
		s.auth = r.Header.Get("Authorization")
		_, s.authKey = r.Header["Authorization"]
		s.mu.Unlock()
		if s.status != http.StatusOK {
			w.WriteHeader(s.status)
		}
		_, _ = w.Write(s.body)
	}))
	return s
}

func (s *v6imServer) baseURL() string { return s.srv.URL + "/v1/" }

func (s *v6imServer) host() string { return strings.TrimPrefix(s.srv.URL, "http://") }

func (s *v6imServer) close() { s.srv.Close() }

func (s *v6imServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func (s *v6imServer) lastMethod() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.method
}

// sawAuth reports whether an Authorization header arrived, even an empty one.
func (s *v6imServer) sawAuth() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authKey || s.auth != ""
}

func v6imProvider(baseURL string, allowLocal bool) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6im-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: allowLocal,
		RateLimit:           100000,
	})
}

func v6imCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestV6Fetch(t *testing.T) {
	const payload = "01234567"
	balance := len(payload)
	newAtt := func(url string) service.MediaAttachment {
		return service.MediaAttachment{
			Type:     "image",
			MimeType: "image/png",
			Filename: "a.png",
			URL:      url,
		}
	}

	srv := newV6IMServer(http.StatusOK, []byte(payload))
	defer srv.close()
	p := v6imProvider(srv.baseURL(), true)
	ctx := v6imCtx(t)

	t.Run("url_invalida_sem_get", func(t *testing.T) {
		for _, raw := range []string{
			"http://v6im_user:v6im_pass@" + srv.host() + "/a.png",
			"http:///sem-host.png",
			"http://" + srv.host() + "/a.png#v6im_fragment",
			"ftp://" + srv.host() + "/a.png",
		} {
			data, reason := p.fetchAttachmentMedia(ctx, newAtt(raw), balance)
			assert.Empty(t, data, raw)
			assert.Equal(t, "invalid_url", reason, raw)
		}
	})
	assert.Zero(t, srv.count(), "URL inválida não pode chegar ao servidor")

	t.Run("loopback_negado", func(t *testing.T) {
		s := newV6IMServer(http.StatusOK, []byte(payload))
		defer s.close()
		denied := v6imProvider(s.baseURL(), false)
		data, reason := denied.fetchAttachmentMedia(v6imCtx(t), newAtt(s.srv.URL+"/a.png"), balance)
		assert.Empty(t, data)
		assert.Equal(t, "fetch_failed", reason)
		assert.Zero(t, s.count(), "AllowLocal=false bloqueia o dial antes do GET")
	})

	t.Run("allow_local_sem_credencial", func(t *testing.T) {
		s := newV6IMServer(http.StatusOK, []byte(payload))
		defer s.close()
		allowed := v6imProvider(s.baseURL(), true)
		data, reason := allowed.fetchAttachmentMedia(v6imCtx(t), newAtt(s.srv.URL+"/a.png"), balance)
		assert.Equal(t, payload, string(data))
		assert.Empty(t, reason)
		assert.Equal(t, 1, s.count())
		assert.Equal(t, http.MethodGet, s.lastMethod())
		assert.False(t, s.sawAuth(), "o download não pode enviar a credencial do endpoint")
	})

	t.Run("nao_encontrado", func(t *testing.T) {
		s := newV6IMServer(http.StatusNotFound, []byte("v6im_corpo_erro"))
		defer s.close()
		data, reason := p.fetchAttachmentMedia(ctx, newAtt(s.srv.URL+"/a.png"), balance)
		assert.Empty(t, data)
		assert.Equal(t, "fetch_failed", reason)
	})

	t.Run("download_vazio", func(t *testing.T) {
		s := newV6IMServer(http.StatusOK, nil)
		defer s.close()
		data, reason := p.fetchAttachmentMedia(ctx, newAtt(s.srv.URL+"/a.png"), balance)
		assert.Empty(t, data)
		assert.Equal(t, "empty_download", reason)
	})

	t.Run("saldo_declarado_acima", func(t *testing.T) {
		s := newV6IMServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = int64(balance + 1)
		data, reason := p.fetchAttachmentMedia(ctx, att, balance)
		assert.Empty(t, data)
		assert.Equal(t, "too_large", reason)
		assert.Zero(t, s.count(), "SizeBytes conhecido é checado antes do GET")
	})

	t.Run("saldo_efetivo_acima", func(t *testing.T) {
		s := newV6IMServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := p.fetchAttachmentMedia(ctx, newAtt(s.srv.URL+"/a.png"), balance-1)
		assert.Empty(t, data)
		assert.Equal(t, "too_large", reason)
		assert.Equal(t, 1, s.count())
	})

	t.Run("saldo_exato", func(t *testing.T) {
		s := newV6IMServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = int64(balance)
		data, reason := p.fetchAttachmentMedia(ctx, att, balance)
		assert.Equal(t, payload, string(data))
		assert.Empty(t, reason)
	})
}

func TestV6Notes(t *testing.T) {
	t.Run("nota_nome_sanitize", func(t *testing.T) {
		att := service.MediaAttachment{
			Type:      "document",
			MimeType:  "application/pdf",
			Filename:  "a/b.pdf",
			URL:       "https://cdn.v6im.example/a/b.pdf?sig=v6im_signed_query",
			SizeBytes: 987654321,
		}
		note := attachmentNote(att, "too_large")
		require.NotEmpty(t, note)
		assert.Contains(t, note, "a_b.pdf")
		assert.NotContains(t, note, "a/b.pdf")
		assert.NotContains(t, note, "v6im_signed_query")
		assert.NotContains(t, note, "cdn.v6im.example")
		assert.NotContains(t, note, "https://")
		assert.NotEqual(t, note, attachmentNote(att, "fetch_failed"), "a nota depende do motivo fechado")
	})

	t.Run("nota_sem_tipo_hostil", func(t *testing.T) {
		att := service.MediaAttachment{
			Type:     "v6im_hostile_type",
			MimeType: "text_html; x_v6im_evil=1",
			Filename: "evil.html",
			URL:      "https://cdn.v6im.example/e.html?sig=v6im_signed_query",
		}
		note := attachmentNote(att, "too_large")
		require.NotEmpty(t, note)
		assert.Contains(t, note, "tamanho acima do limite", "nota usa o detalhe do motivo fechado")
		assert.NotContains(t, note, "v6im_hostile_type")
		assert.NotContains(t, note, "x_v6im_evil")
		assert.NotContains(t, note, "v6im_signed_query")
		assert.NotContains(t, note, "cdn.v6im.example")
		assert.NotContains(t, note, "unsupported", "motivo removido do vocabulário não vira detalhe")
	})

	t.Run("unsupported_reason_rejected", func(t *testing.T) {
		for _, reason := range []string{"unsupported_type", "unsupported_mime"} {
			assert.False(t, isClosedDegradeReason(reason),
				"motivo fora do vocabulário não é aceito: %q", reason)
			assert.Equal(t, "anexo não suportado", degradeReasonDetail(reason),
				"motivo fora do vocabulário cai no detalhe genérico: %q", reason)
		}
	})

	t.Run("juncao_lf", func(t *testing.T) {
		assert.Equal(t, "n1\nn2", combineTextNotes("", []string{"n1", "n2"}), "sem linha inicial vazia")
		assert.Equal(t, "  texto  \nn1", combineTextNotes("  texto  ", []string{"n1"}), "conteúdo preservado sem trim")
		assert.Equal(t, "texto\nn1", combineTextNotes("texto", []string{"", "n1"}), "nota vazia ignorada")
		assert.Equal(t, "texto", combineTextNotes("texto", nil))
		assert.Equal(t, "", combineTextNotes("", nil))
	})

	t.Run("log_matriz", func(t *testing.T) {
		// Três UUIDs canônicos minúsculos distintos: o controle precisa provar que
		// conversation_id/attachment_id não saem mesmo quando o valor seria aceito.
		const (
			validMessageID    = "3f2504e0-4f89-11d3-9a0c-0305e82c3828"
			validConversation = "3f2504e0-4f89-11d3-9a0c-0305e82c3829"
			validAttachmentID = "3f2504e0-4f89-11d3-9a0c-0305e82c3830"
		)
		if os.Getenv("V6_INPUT_MEDIA_LOG_CHILD") != "1" {
			cmd := exec.Command(os.Args[0], "-test.run=^TestV6Notes$/^log_matriz$")
			cmd.Env = append(os.Environ(), "V6_INPUT_MEDIA_LOG_CHILD=1")
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			text := string(out)

			for _, field := range []string{
				`"msg":"ai_attachment_degraded"`,
				`"type":"image"`,
				`"reason":"too_large"`,
				`"message_id":"` + validMessageID + `"`,
			} {
				assert.Contains(t, text, field)
			}
			for _, forbidden := range []string{
				"conversation_id", "attachment_id",
				validConversation, validAttachmentID,
				"v6im_msg_sig", "v6im_msg_token",
				"v6im_conv_sig", "v6im_conv_token",
				"v6im_att_sig", "v6im_att_token",
				"v6im_signed_query", "cdn.v6im.example", "https://",
				"image/png", "x_v6im_evil", "v6im_bytes", "987654321",
				"v6im_hostile_type", "v6im_hostile_reason", "v6im_hostile_sig",
				"unsupported_type", "unsupported_mime",
			} {
				assert.NotContains(t, text, forbidden)
			}
			for _, line := range strings.Split(text, "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasPrefix(line, "{") {
					continue
				}
				var entry map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
				assert.Equal(t, "ai_attachment_degraded", entry["msg"])
				_, hasConversation := entry["conversation_id"]
				assert.False(t, hasConversation, "conversation_id nunca entra no log do adapter")
				_, hasAttachment := entry["attachment_id"]
				assert.False(t, hasAttachment, "attachment_id nunca entra no log do adapter")
			}
			return
		}

		require.NoError(t, logger.Init("warn", "json"))
		base := func() (*service.CompletionRequest, service.MediaAttachment) {
			req := &service.CompletionRequest{
				MessageID:      validMessageID,
				ConversationID: validConversation,
			}
			att := service.MediaAttachment{
				ID:        validAttachmentID,
				Type:      "image",
				MimeType:  "image/png; x_v6im_evil=1",
				Filename:  "foto.png",
				URL:       "https://cdn.v6im.example/foto.png?sig=v6im_signed_query",
				Data:      []byte("v6im_bytes"),
				SizeBytes: 987654321,
			}
			return req, att
		}

		// Controle: os três IDs são UUID canônico e só message_id pode entrar.
		req, att := base()
		logAttachmentDegraded(req, att, "too_large")

		// Cada campo de ID recebe, isoladamente, URL assinada e credencial Bearer.
		for _, mutate := range []func(*service.CompletionRequest, *service.MediaAttachment){
			func(r *service.CompletionRequest, _ *service.MediaAttachment) {
				r.MessageID = "https://cdn.v6im.example/a.png?sig=v6im_msg_sig"
			},
			func(r *service.CompletionRequest, _ *service.MediaAttachment) {
				r.MessageID = "Bearer v6im_msg_token"
			},
			func(r *service.CompletionRequest, _ *service.MediaAttachment) {
				r.ConversationID = "https://cdn.v6im.example/a.png?sig=v6im_conv_sig"
			},
			func(r *service.CompletionRequest, _ *service.MediaAttachment) {
				r.ConversationID = "Bearer v6im_conv_token"
			},
			func(_ *service.CompletionRequest, a *service.MediaAttachment) {
				a.ID = "https://cdn.v6im.example/a.png?sig=v6im_att_sig"
			},
			func(_ *service.CompletionRequest, a *service.MediaAttachment) {
				a.ID = "Bearer v6im_att_token"
			},
		} {
			req, att := base()
			mutate(req, &att)
			logAttachmentDegraded(req, att, "too_large")
		}

		// Tipo e motivo hostis não podem vazar.
		req, att = base()
		att.Type = "v6im_hostile_type"
		logAttachmentDegraded(req, att, "v6im_hostile_reason?sig=v6im_hostile_sig")

		// Motivos removidos do vocabulário fechado são omitidos do log.
		req, att = base()
		logAttachmentDegraded(req, att, "unsupported_type")
		logAttachmentDegraded(req, att, "unsupported_mime")
	})
}
