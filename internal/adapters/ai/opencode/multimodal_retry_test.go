package opencode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

func TestOpencodeMultimodalRetryTextOnlyOnce(t *testing.T) {
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "quebrado.png", URL: "ftp://example.invalid/quebrado.png"}
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"no session"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	})
	logs := captureWarnLogs(t)
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), requestWithAttachments("olha",
		imageAttachment(f.mediaURL("/foto.png"), "foto.png"), invalid))
	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Content)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "um retry texto-only")
	assert.Equal(t, 1, f.getCount(), "GET não se repete no retry")

	bodies := f.postBodies()
	first := decodeWireMessages(t, bodies[0])
	require.Len(t, first, 1)
	firstParts := contentParts(t, first[0].Content)
	require.Len(t, firstParts, 2)
	assert.Equal(t, map[string]any{
		"type": "text",
		"text": "olha\n[Anexo image \"quebrado.png\" não enviado ao modelo: URL inválida.]",
	}, firstParts[0])
	assert.Equal(t, map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG)},
	}, firstParts[1])

	second := decodeWireMessages(t, bodies[1])
	require.Len(t, second, 1)
	wantRetry := "olha\n[Anexo image \"quebrado.png\" não enviado ao modelo: URL inválida.]\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]"
	assert.Equal(t, wantRetry, contentString(t, second[0].Content))
	assert.NotContains(t, bodies[1], "data:", "retry texto-only não carrega mídia")
	assert.NotContains(t, bodies[1], base64.StdEncoding.EncodeToString(testPNG))

	headers := f.postHeaders()
	assert.Equal(t, []string{"conv-1"}, headers[0].Values(sessionHeader), "sessão preservada na primeira tentativa")
	assert.Equal(t, []string{"conv-1"}, headers[1].Values(sessionHeader), "sessão preservada no retry")

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"status":400`)
	assert.Contains(t, logged, `"attachment_count":1`)
	assert.Contains(t, logged, `"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`)
	for _, forbidden := range []string{
		"sk-oc-test", "data:", base64.StdEncoding.EncodeToString(testPNG),
		"foto.png", "quebrado.png", f.mediaSrv.URL, "conv-1",
	} {
		assert.NotContains(t, logged, forbidden)
	}
}

func TestOpencodeMultimodalRetrySecondFailurePropagates(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"still rejected"}}`))
	})
	logs := captureWarnLogs(t)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.Error(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "exatamente um retry")
	assert.Equal(t, 1, f.getCount())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus(), "status final continua tipado")
	assert.Contains(t, err.Error(), "API error (400)")
	assert.NotContains(t, err.Error(), "still rejected")
	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
}

func TestOpencodeMultimodalRetryMatrixWithoutRetry(t *testing.T) {
	t.Run("4xx sem anexos propaga sem retry", func(t *testing.T) {
		f := newMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"rejected"}}`))
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("oi"))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 0, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("4xx com anexos todos degradados propaga sem retry", func(t *testing.T) {
		f := newMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"rejected"}}`))
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"}
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", invalid))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 0, f.getCount())
		messages := decodeWireMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		assert.Equal(t, "olha\n[Anexo image \"invalido.png\" não enviado ao modelo: URL inválida.]", contentString(t, messages[0].Content))
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("5xx com anexos propaga sem retry e sem texto upstream", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"type":"AuthError","message":"upstream exploded"}}`))
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, err.Error(), "upstream exploded")
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("timeout com anexos propaga sem retry", func(t *testing.T) {
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(_ http.ResponseWriter, r *http.Request, _ int, _ string) {
			<-r.Context().Done()
		})
		logs := captureWarnLogs(t)
		p := f.providerWithTimeout(true, 20*time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount(), "mídia baixada uma única vez")
		var urlErr *url.Error
		require.ErrorAs(t, err, &urlErr)
		assert.True(t, urlErr.Timeout())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})

	t.Run("cancelamento com anexos propaga sem retry", func(t *testing.T) {
		received := make(chan struct{}, 1)
		f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(_ http.ResponseWriter, r *http.Request, _ int, _ string) {
			select {
			case received <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		})
		logs := captureWarnLogs(t)
		p := f.provider(true)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			done <- err
		}()
		select {
		case <-received:
		case <-time.After(2 * time.Second):
			t.Fatal("POST multimodal não chegou ao servidor")
		}
		cancel()
		err := <-done
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
	})
}

func TestOpencodeMultimodalRetryTruncated(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			writeTruncatedBadRequest(w)
			return
		}
		_, _ = w.Write([]byte(okChatBody))
	})
	logs := captureWarnLogs(t)
	_, err := f.provider(true).Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	require.Equal(t, 2, f.postCount())
	assert.Equal(t, 1, f.getCount())
	bodies := f.postBodies()
	assert.Contains(t, bodies[0], "data:image/png;base64,")
	retry := decodeWireMessages(t, bodies[1])
	require.Len(t, retry, 1)
	assert.Equal(t, "olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]", contentString(t, retry[0].Content))
	logged := logs()
	assert.Equal(t, 1, strings.Count(logged, "ai_multimodal_retry_text_only"))
	assert.Contains(t, logged, `"status":400`)
	assert.NotContains(t, logged, "private-upstream-text")
}

// chat defers Close until after ReadHTTPError has returned.
type cancelOnCloseTransport struct{ cancel context.CancelFunc }

func (tr cancelOnCloseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusBadRequest {
		resp.Body = cancelOnCloseBody{resp.Body, tr.cancel}
	}
	return resp, err
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnCloseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func TestOpencodeMultimodalRetryCanceledAfterRead(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error"}}`))
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := f.provider(true)
	p.client.httpClient.Transport = cancelOnCloseTransport{cancel}
	logs := captureWarnLogs(t)
	_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, f.postCount())
	assert.Equal(t, 1, f.getCount())
	assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
}

func TestOpencodeMultimodalRetryNoRetryBodyReadFailure(t *testing.T) {
	newHangingFixture := func(t *testing.T) *multimodalFixture {
		t.Helper()
		return newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, r *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		})
	}

	t.Run("timeout apos headers 4xx propaga sem retry", func(t *testing.T) {
		f := newHangingFixture(t)
		logs := captureWarnLogs(t)
		p := f.providerWithTimeout(true, 100*time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		logged := logs()
		assert.Equal(t, 1, f.postCount(), "timeout na leitura impede retry")
		assert.Equal(t, 1, f.getCount())
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		var timeoutErr interface{ Timeout() bool }
		require.ErrorAs(t, err, &timeoutErr)
		assert.True(t, timeoutErr.Timeout())
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr), "sem status 4xx retryable")
		assert.False(t, mediamap.RetryEligible(err, 1))
		assert.Contains(t, err.Error(), "API error (400)")
		assert.Contains(t, err.Error(), "body unavailable")
		assert.NotContains(t, err.Error(), "sk-oc-test")
		assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
	})

	t.Run("cancelamento apos headers 4xx propaga sem retry", func(t *testing.T) {
		f := newHangingFixture(t)
		logs := captureWarnLogs(t)
		p := f.provider(true)
		gate := &readGateTransport{base: http.DefaultTransport, readCh: make(chan struct{})}
		p.client.httpClient.Transport = gate
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := p.Complete(ctx, requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			done <- err
		}()
		select {
		case <-gate.readCh:
		case <-time.After(2 * time.Second):
			t.Fatal("leitura do corpo 4xx não iniciou")
		}
		cancel()
		err := <-done
		require.Error(t, err)
		logged := logs()
		assert.Equal(t, 1, f.postCount(), "cancelamento na leitura impede retry")
		assert.Equal(t, 1, f.getCount())
		assert.ErrorIs(t, err, context.Canceled)
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr))
		assert.False(t, mediamap.RetryEligible(err, 1))
		assert.Contains(t, err.Error(), "API error (400)")
		assert.Contains(t, err.Error(), "body unavailable")
		assert.NotContains(t, err.Error(), "sk-oc-test")
		assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
	})
}

func TestOpencodeMultimodalAdmissionHeldThroughRetry(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblockRetry := func() { releaseOnce.Do(func() { close(releaseRetry) }) }
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"MissingSessionID","message":"retry please"}}`))
			return
		}
		startOnce.Do(func() { close(retryStarted) })
		<-releaseRetry
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okChatBody))
	})
	// Registered after the fixture so LIFO cleanup unblocks the handler before
	// httptest.Server.Close waits for it, and frees any permit an unexpected
	// grant could have left held.
	var permits []func()
	t.Cleanup(func() {
		unblockRetry()
		for _, release := range permits {
			if release != nil {
				release()
			}
		}
	})
	p := f.provider(true)
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		done <- err
	}()
	select {
	case <-retryStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("retry texto-only não iniciou")
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	extraRelease, err := mediamap.DefaultAdmission.Acquire(waitCtx)
	if extraRelease != nil {
		permits = append(permits, extraRelease)
	}
	assert.ErrorIs(t, err, context.DeadlineExceeded, "permissão permanece retida durante o retry")
	require.Nil(t, extraRelease, "permissão concedida durante o retry")
	unblockRetry()
	require.NoError(t, <-done)
	afterCtx, afterCancel := context.WithTimeout(context.Background(), time.Second)
	defer afterCancel()
	afterRelease, err := mediamap.DefaultAdmission.Acquire(afterCtx)
	require.NoError(t, err, "permissão liberada ao fim do retry")
	permits = append(permits, afterRelease)
	afterRelease()
}

func TestOpencodeMultimodalHostileEchoDoesNotLeak(t *testing.T) {
	mediaB64 := base64.StdEncoding.EncodeToString(testPNG)
	const echoedURL = "https://cdn.example/echo?sig=HOSTILE"
	echoBody := fmt.Sprintf(`{"type":"error","error":{"type":"AuthError","message":"secret sk-oc-secret echo %s %s UPSTREAM-MEDIA-ECHO"}}`, mediaB64, echoedURL)
	f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(echoBody))
	})
	cfg := &ProviderConfig{APIKey: "sk-oc-secret", baseURL: f.apiSrv.URL, AllowLocalEndpoints: true}
	p := NewGoProvider(cfg)
	logs := captureWarnLogs(t)
	_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.Error(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "4xx com anexos enviados tenta um retry")
	assert.Equal(t, 1, f.getCount())
	bodies := f.postBodies()
	require.Len(t, bodies, 2)
	assert.NotContains(t, bodies[1], "data:", "retry texto-only não reenvia mídia")
	assert.NotContains(t, bodies[1], mediaB64)

	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	for _, text := range []string{err.Error(), diag.SanitizedUpstreamDiagnostic()} {
		assert.Contains(t, text, "API error (400)")
		for _, forbidden := range []string{
			"sk-oc-secret", mediaB64, "UPSTREAM-MEDIA-ECHO", echoedURL, "HOSTILE", f.mediaSrv.URL, "data:image", "foto.png",
		} {
			assert.NotContains(t, text, forbidden)
		}
	}
	for _, forbidden := range []string{
		"sk-oc-secret", mediaB64, "UPSTREAM-MEDIA-ECHO", echoedURL, "HOSTILE", f.mediaSrv.URL, "data:", "foto.png", "conv-1",
	} {
		assert.NotContains(t, logged, forbidden)
	}
	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`)
}

func TestOpencodeMultimodalRedirectBlocksExternalHost(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var targetHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				targetHits.Add(1)
				_, _ = w.Write([]byte(okChatBody))
			}))
			defer target.Close()
			f := newMultimodalFixture(t, map[string][]byte{"/foto.png": testPNG}, func(w http.ResponseWriter, r *http.Request, _ int, _ string) {
				http.Redirect(w, r, target.URL+"/chat/completions", status)
			})
			p := f.provider(true)
			_, err := p.Complete(context.Background(), requestWithAttachments("olha", imageAttachment(f.mediaURL("/foto.png"), "foto.png")))
			require.Error(t, err)
			assert.Zero(t, targetHits.Load(), "redirect externo não pode receber o POST")
			assert.Equal(t, 1, f.postCount())
			assert.Equal(t, 1, f.getCount(), "mídia baixada uma única vez antes do POST")
			assert.Contains(t, err.Error(), "transport error")
			var diag interface{ SanitizedUpstreamDiagnostic() string }
			require.ErrorAs(t, err, &diag)
			for _, text := range []string{err.Error(), diag.SanitizedUpstreamDiagnostic()} {
				for _, forbidden := range []string{target.URL, "sk-oc-test", base64.StdEncoding.EncodeToString(testPNG), "data:image"} {
					assert.NotContains(t, text, forbidden)
				}
			}
		})
	}
}

func TestOpencodeMultimodalDebitReal(t *testing.T) {
	f := newMultimodalFixture(t, map[string][]byte{"/a.png": testPNG, "/b.png": testPNG}, nil)
	p := f.provider(true)
	budget := &mediamap.Budget{Remaining: len(testPNG)}
	first := imageAttachment(f.mediaURL("/a.png"), "a.png")
	first.SizeBytes = 1 // menor que o real: o débito usa len(data)
	second := imageAttachment(f.mediaURL("/b.png"), "b.png")
	messages, retryLast, sent, err := p.chatMessages(context.Background(),
		requestWithAttachments("olha", first, second), budget)
	require.NoError(t, err)
	assert.Equal(t, 2, f.getCount(), "o segundo anexo é baixado antes da checagem do saldo real")
	assert.Zero(t, budget.Remaining, "débito do tamanho real, não do declarado")
	assert.Equal(t, 1, sent)
	require.NotNil(t, retryLast)
	require.Len(t, messages, 1)
	raw, err := json.Marshal(messages[0].Content)
	require.NoError(t, err)
	parts := contentParts(t, raw)
	require.Len(t, parts, 2, "parte text com a nota do segundo + imagem do primeiro")
	assert.Equal(t, map[string]any{
		"type": "text",
		"text": "olha\n[Anexo image \"b.png\" não enviado ao modelo: tamanho acima do limite.]",
	}, parts[0])
	assert.Equal(t, map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG)},
	}, parts[1])
}
