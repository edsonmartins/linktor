package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateResponse_HTTPDeadlineLeavesWriteMargin(t *testing.T) {
	deadlineCh := make(chan time.Duration, 1)
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return dlProvider{complete: func(ctx context.Context, _ *service.CompletionRequest) (*service.CompletionResponse, error) {
			if deadline, ok := ctx.Deadline(); ok {
				deadlineCh <- time.Until(deadline)
			}
			// Fail before the 800ms cap: blocking until ctx.Done() races the
			// handler's select, which may answer 502 before the fallback lands.
			time.Sleep(600 * time.Millisecond)
			return nil, errors.New("provider failed")
		}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	srv := dlServer(t, service.NewAIProviderFactory(), entity.AIProviderCustom, false)
	resp := dlPost(t, srv, "analise")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var envelope struct {
		Data struct {
			Response       string `json:"response"`
			ShouldEscalate bool   `json:"should_escalate"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	assert.True(t, envelope.Data.ShouldEscalate)

	select {
	case remaining := <-deadlineCh:
		assert.Positive(t, remaining)
		assert.LessOrEqual(t, remaining, 800*time.Millisecond, "custom generation must leave both finalize and write margins")
	default:
		t.Fatal("provider did not receive a deadline")
	}
}

func TestGenerateResponse_HTTPDeadlineNativeResolutionIgnoringContext(t *testing.T) {
	for _, tc := range []struct {
		name     string
		slowBind bool
	}{{"native_resolution", false}, {"window_already_consumed_in_bind", true}} {
		t.Run(tc.name, func(t *testing.T) {
			block, entered := make(chan struct{}), make(chan struct{}, 1)
			defer close(block)
			factory := service.NewAIProviderFactory()
			factory.SetCredentialStore(&dlBlockingCredentialStore{block: block, entered: entered})
			factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider { return dlProvider{} })
			srv := dlServer(t, factory, entity.AIProviderOpenAI, tc.slowBind)

			// With a fresh 800 ms cap after the slow bind, the server's 1 s
			// socket deadline would cut the response (600 + 800 > 1000).
			resp := dlPost(t, srv, "analise")
			select {
			case <-entered:
			default:
				t.Fatal("native credential resolution was never reached")
			}
			dlError(t, resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
		})
	}
}

func TestGenerateResponse_HTTPDeadlineNativeResolutionPendingLimit(t *testing.T) {
	const limit = 8
	type result struct {
		resp *http.Response
		err  error
	}
	waitIdle := func() {
		require.Eventually(t, func() bool {
			return handlers.PendingAIGenerationsForTest() == 0
		}, 3*time.Second, 10*time.Millisecond)
	}
	waitIdle()
	for range 2 {
		block, entered := make(chan struct{}), make(chan struct{}, limit+1)
		unblock := sync.OnceFunc(func() { close(block) })
		defer unblock()
		factory := service.NewAIProviderFactory()
		factory.SetCredentialStore(&dlBlockingCredentialStore{block: block, entered: entered})
		factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider { return dlProvider{} })
		srv := dlServer(t, factory, entity.AIProviderOpenAI, false)
		body := []byte(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise"}`)
		results := make(chan result, limit)
		for range limit {
			go func() {
				resp, err := srv.Client().Post(srv.URL+"/api/v1/ai/generate-response", "application/json", bytes.NewReader(body))
				results <- result{resp, err}
			}()
		}
		for range limit {
			res := <-results
			require.NoError(t, res.err)
			defer res.resp.Body.Close()
			dlError(t, res.resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
			require.True(t, res.resp.Close, "HTTP/1 timeout must prevent connection reuse")
		}
		// No execution can leave the store until unblock, even after the 502s.
		require.Len(t, entered, limit)
		require.Equal(t, limit, handlers.PendingAIGenerationsForTest())
		start := time.Now()
		limited := dlPost(t, srv, "analise")
		dlError(t, limited, http.StatusTooManyRequests, "RATE_LIMITED", "AI generation is busy")
		require.Less(t, time.Since(start), 500*time.Millisecond)
		require.Len(t, entered, limit)
		unblock()
		waitIdle()
	}
}

type dlCancelStore struct {
	dlBlockingCredentialStore
	immediate error
	observed  chan error
}

func (s *dlCancelStore) GetGlobalCredential(ctx context.Context, _ entity.AIProviderType) (service.GlobalCredential, error) {
	err := s.immediate
	if err == nil {
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(2 * time.Second):
			err = errors.New("store did not receive cancellation")
		}
		s.observed <- err
	}
	return service.GlobalCredential{}, fmt.Errorf("private-store-detail: %w", err)
}

func TestGenerateResponse_HTTPDeadlineNativeResolutionCancellation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		immediate error
	}{
		{"request_deadline", nil},
		{"ready_deadline", context.DeadlineExceeded},
		{"ready_cancel", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &dlCancelStore{immediate: tc.immediate, observed: make(chan error, 1)}
			factory := service.NewAIProviderFactory()
			factory.SetCredentialStore(store)
			factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider { return dlProvider{} })
			srv := dlServer(t, factory, entity.AIProviderOpenAI, false)
			resp := dlPost(t, srv, "analise")
			body := dlError(t, resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
			require.True(t, resp.Close)
			require.NotContains(t, body, "private-store-detail")
			require.NotContains(t, body, "failed to get AI provider")
			if tc.immediate == nil {
				select {
				case err := <-store.observed:
					require.True(t, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
				case <-time.After(time.Second):
					t.Fatal("credential lookup did not observe HTTP cancellation")
				}
			}
		})
	}
}
