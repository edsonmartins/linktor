package ollama

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

func TestProvider_AdmissionLimitBlocksBeforeGet(t *testing.T) {
	rel1, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	rel2, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() {
		rel1()
		rel2()
	})

	payload := []byte("\x89PNG\r\n\x1a\nadmission")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, true)

	// Limite cheio: Complete com anexo espera a admissão e cancela via ctx
	// antes de qualquer GET ou POST.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err = p.Complete(ctx, &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
		}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Zero(t, media.total(), "admissão é adquirida antes do primeiro GET")
	assert.Empty(t, api.posts(), "admissão é adquirida antes do POST")

	// Texto-only nunca adquire: completa mesmo com o limite cheio.
	textCtx, cancelText := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelText()
	resp, err := p.Complete(textCtx, &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{Role: "user", Content: "ola"}},
	})
	require.NoError(t, err, "texto-only não pode adquirir admissão")
	require.NotNil(t, resp)
	assert.Len(t, api.posts(), 1)
}

func TestProvider_AdmissionCanceledContext(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nadmission-cancel")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})
	api := newOllamaChatServer(t, nil, nil)
	p := newTestOllamaProvider(api.srv.URL, true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model: "m", MaxTokens: 10, Temperature: 0.5,
		Messages: []service.Message{{
			Role: "user", Content: "ola",
			Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "a.png")},
		}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, media.total())
	assert.Empty(t, api.posts())
}

func TestProvider_AdmissionHeldThroughRetryAndReleased(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	held, err := mediamap.DefaultAdmission.Acquire(ctx)
	require.NoError(t, err)
	t.Cleanup(held)

	payload := []byte("\x89PNG\r\n\x1a\nadmission-retry")
	media := newOllamaMediaServer(t, map[string][]byte{"/a.png": payload})

	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var mu sync.Mutex
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/tags" {
			_, _ = w.Write([]byte(`{"models":[]}`))
			return
		}
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"rejected"}`))
			return
		}
		close(retryStarted)
		<-releaseRetry
		_, _ = w.Write([]byte(ollamaTestChatOK))
	}))
	defer srv.Close()
	var once sync.Once
	unblockRetry := func() { once.Do(func() { close(releaseRetry) }) }
	defer unblockRetry()

	p := newTestOllamaProvider(srv.URL, true)
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model: "m", MaxTokens: 10, Temperature: 0.5,
			Messages: []service.Message{{
				Role: "user", Content: "ola",
				Attachments: []service.MediaAttachment{ollamaImageAtt(media.srv.URL+"/a.png", "foto.png")},
			}},
		})
		done <- err
	}()

	select {
	case <-retryStarted:
	case err := <-done:
		t.Fatalf("Complete terminou antes do retry começar: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("retry não iniciou (segundo POST não chegou ao servidor)")
	}

	// Opção 1 do revisor: durante o retry (segundo POST retido), a admissão
	// continua ocupada — held ocupa 1 vaga e o Complete ocupa a outra; uma nova
	// aquisição precisa EXPIRAR. Se houvesse liberação antecipada, esta aquisição
	// teria sucesso e o teste falharia aqui.
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer probeCancel()
	probeRel, probeErr := mediamap.DefaultAdmission.Acquire(probeCtx)
	assert.ErrorIs(t, probeErr, context.DeadlineExceeded, "admissão deve permanecer ocupada durante o retry")
	if probeRel != nil {
		probeRel()
	}

	unblockRetry()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatalf("Complete não terminou após liberar o retry: %v", ctx.Err())
	}

	mu.Lock()
	assert.Equal(t, 2, attempts, "primeiro POST (400) + retry texto-only (200)")
	mu.Unlock()

	// Após o retry concluir, a vaga da completion é liberada: sobra 1 vaga (held).
	afterCtx, afterCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer afterCancel()
	relCheck, err := mediamap.DefaultAdmission.Acquire(afterCtx)
	require.NoError(t, err, "release da completion deve ocorrer ao final do retry")
	relCheck()
	held()

	// Capacidade total de volta (2 vagas).
	allCtx, allCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer allCancel()
	rel1, err := mediamap.DefaultAdmission.Acquire(allCtx)
	require.NoError(t, err)
	rel2, err := mediamap.DefaultAdmission.Acquire(allCtx)
	require.NoError(t, err)
	rel1()
	rel2()
}
