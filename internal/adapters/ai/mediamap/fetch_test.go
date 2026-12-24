package mediamap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

type fetchTestServer struct {
	mu     sync.Mutex
	gets   int
	method string
	auth   bool
	status int
	body   []byte
	srv    *httptest.Server
}

func newFetchTestServer(status int, body []byte) *fetchTestServer {
	s := &fetchTestServer{status: status, body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets++
		s.method = r.Method
		_, s.auth = r.Header["Authorization"]
		s.mu.Unlock()
		if s.status != http.StatusOK {
			w.WriteHeader(s.status)
		}
		_, _ = w.Write(s.body)
	}))
	return s
}

func (s *fetchTestServer) close() { s.srv.Close() }

func (s *fetchTestServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func (s *fetchTestServer) sawAuth() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth
}

func (s *fetchTestServer) host() string { return strings.TrimPrefix(s.srv.URL, "http://") }

func fetchTestCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestFetchWithBudget(t *testing.T) {
	const payload = "01234567"
	balance := len(payload)
	newAtt := func(url string) service.MediaAttachment {
		return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "a.png", URL: url}
	}
	allow := egress.Policy{AllowLocal: true}
	deny := egress.Policy{AllowLocal: false}

	srv := newFetchTestServer(http.StatusOK, []byte(payload))
	defer srv.close()
	ctx := fetchTestCtx(t)

	t.Run("url_invalida_sem_get", func(t *testing.T) {
		for _, raw := range []string{
			"http://v6im_user:v6im_pass@" + srv.host() + "/a.png",
			"http:///sem-host.png",
			"http://" + srv.host() + "/a.png#v6im_fragment",
			"ftp://" + srv.host() + "/a.png",
		} {
			data, reason := FetchWithBudget(ctx, newAtt(raw), balance, allow)
			assert.Empty(t, data, raw)
			assert.Equal(t, ReasonInvalidURL, reason, raw)
		}
	})
	assert.Zero(t, srv.count(), "URL inválida não pode chegar ao servidor")

	t.Run("loopback_negado_sem_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := FetchWithBudget(fetchTestCtx(t), newAtt(s.srv.URL+"/a.png"), balance, deny)
		assert.Empty(t, data)
		assert.Equal(t, ReasonFetchFailed, reason)
		assert.Zero(t, s.count(), "AllowLocal=false bloqueia o dial antes do GET")
	})

	t.Run("allow_local_sem_credencial", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := FetchWithBudget(fetchTestCtx(t), newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.Equal(t, payload, string(data))
		assert.Empty(t, reason)
		assert.Equal(t, 1, s.count())
		assert.Equal(t, http.MethodGet, s.method)
		assert.False(t, s.sawAuth(), "o download não envia credencial")
	})

	t.Run("nao_encontrado", func(t *testing.T) {
		s := newFetchTestServer(http.StatusNotFound, []byte("corpo"))
		defer s.close()
		data, reason := FetchWithBudget(ctx, newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonFetchFailed, reason)
	})

	t.Run("download_vazio", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, nil)
		defer s.close()
		data, reason := FetchWithBudget(ctx, newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonEmptyDownload, reason)
	})

	t.Run("declarado_acima_do_teto_sem_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = media.MaxMediaBytes + 1
		data, reason := FetchWithBudget(ctx, att, int(media.MaxMediaBytes), allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonTooLarge, reason)
		assert.Zero(t, s.count(), "SizeBytes acima do teto não faz GET")
	})

	t.Run("declarado_acima_do_saldo_sem_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = int64(balance + 1)
		data, reason := FetchWithBudget(ctx, att, balance, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonTooLarge, reason)
		assert.Zero(t, s.count())
	})

	t.Run("real_acima_do_saldo_pos_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := FetchWithBudget(ctx, newAtt(s.srv.URL+"/a.png"), balance-1, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonTooLarge, reason)
		assert.Equal(t, 1, s.count())
	})

	t.Run("saldo_exato", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = int64(balance)
		data, reason := FetchWithBudget(ctx, att, balance, allow)
		require.NoError(t, nil)
		assert.Equal(t, payload, string(data))
		assert.Empty(t, reason)
	})

	t.Run("ctx_cancelado", func(t *testing.T) {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		_, reason := FetchWithBudget(cctx, newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.NotEmpty(t, reason)
	})
}
