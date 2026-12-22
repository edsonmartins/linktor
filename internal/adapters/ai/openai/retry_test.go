package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// v6rtFirstBody is the multimodal payload; v6rtTextBody is what the
	// rebuild must produce for the single text-only retry.
	v6rtFirstBody = `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"ola"}]}]}`
	v6rtTextBody  = `{"model":"m","messages":[{"role":"user","content":"ola"}]}`
	v6rtSuccess   = `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":1}}`
	v6rtSecret    = "sk-v6rt-upstream-secret"
	v6rtKey       = "sk-v6rt-key"

	// Canonical lowercase UUIDs of the revision-2 control case.
	v6rtMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	v6rtConvID    = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
	v6rtAttachID  = "6ba7b812-9dad-11d1-80b4-00c04fd430c8"

	v6rtLogChild = "V6_RETRY_LOG_CHILD"
	v6rtRetryLog = "ai_multimodal_retry_text_only"
)

// v6rtCall records one request that reached the server.
type v6rtCall struct {
	method string
	path   string
	body   string
}

// v6rtServer answers each request with the next status of its list (the last
// one repeats) and records every request, so a test can count attempts and
// compare the bodies sent.
type v6rtServer struct {
	mu       sync.Mutex
	calls    []v6rtCall
	statuses []int
	srv      *httptest.Server
}

func newV6RTServer(statuses ...int) *v6rtServer {
	s := &v6rtServer{statuses: statuses}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		index := len(s.calls)
		s.calls = append(s.calls, v6rtCall{method: r.Method, path: r.URL.Path, body: string(body)})
		s.mu.Unlock()

		status := s.statuses[len(s.statuses)-1]
		if index < len(s.statuses) {
			status = s.statuses[index]
		}
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"upstream said %s"}}`, v6rtSecret)
			return
		}
		_, _ = io.WriteString(w, v6rtSuccess)
	}))
	return s
}

func (s *v6rtServer) close() { s.srv.Close() }

func (s *v6rtServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *v6rtServer) all() []v6rtCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v6rtCall(nil), s.calls...)
}

func v6rtClient(serverURL string) *Client {
	return NewClient(&ClientConfig{
		APIKey:              v6rtKey,
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
	})
}

func v6rtAttachment() service.MediaAttachment {
	return service.MediaAttachment{
		ID:        v6rtAttachID,
		Type:      "image",
		MimeType:  "image/png",
		Filename:  "foto.png",
		URL:       "https://cdn.v6rt.example/foto.png?sig=v6rt_signed_query",
		Data:      []byte("v6rt-bytes"),
		SizeBytes: 1234,
	}
}

// v6rtRequest builds the request the retry path receives: the attachment sits
// on the last message, as the revision-2 log matrix requires.
func v6rtRequest(messageID string, att service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		Messages: []service.Message{{
			Role:        "user",
			Content:     "ola",
			Attachments: []service.MediaAttachment{att},
		}},
		MessageID:      messageID,
		ConversationID: v6rtConvID,
	}
}

// v6rtPositive drives one retry: the server answers firstStatus and then 200,
// and the test demands two POSTs, exactly one rebuild and the filled
// destination.
func v6rtPositive(t *testing.T, ctx context.Context, firstStatus int) {
	t.Helper()

	srv := newV6RTServer(firstStatus, http.StatusOK)
	defer srv.close()

	rebuilds := 0
	var dest json.RawMessage
	err := v6rtClient(srv.srv.URL).postWithRetry(ctx,
		v6rtRequest(v6rtMessageID, v6rtAttachment()), "/chat/completions",
		[]byte(v6rtFirstBody),
		func() ([]byte, error) {
			rebuilds++
			return []byte(v6rtTextBody), nil
		}, 2, &dest, false)
	require.NoError(t, err)

	calls := srv.all()
	require.Len(t, calls, 2, "deve haver duas chamadas ao servidor")
	assert.Equal(t, 1, rebuilds, "deve haver exatamente uma reconstrução")
	assert.Equal(t, v6rtFirstBody, calls[0].body, "a primeira tentativa envia o corpo multimodal")
	assert.Equal(t, v6rtTextBody, calls[1].body, "a segunda tentativa envia o corpo reconstruído")
	for _, call := range calls {
		assert.Equal(t, http.MethodPost, call.method)
		assert.Equal(t, "/v1/chat/completions", call.path)
	}
	assert.Equal(t, json.RawMessage(v6rtSuccess), dest, "o destino recebe a resposta de sucesso")
}

// v6rtNoRebuild drives a case that must not rebuild: the call fails, nothing
// is rebuilt and the destination stays empty.
func v6rtNoRebuild(t *testing.T, ctx context.Context, srv *v6rtServer, count int) {
	t.Helper()

	rebuilds := 0
	var dest json.RawMessage
	err := v6rtClient(srv.srv.URL).postWithRetry(ctx,
		v6rtRequest(v6rtMessageID, v6rtAttachment()), "/chat/completions",
		[]byte(v6rtFirstBody),
		func() ([]byte, error) {
			rebuilds++
			return []byte(v6rtTextBody), nil
		}, count, &dest, false)
	require.Error(t, err)
	assert.Zero(t, rebuilds, "nenhuma reconstrução")
	assert.Empty(t, dest)
}

// v6rtLogEvents returns the JSON entries whose msg matches, in output order.
func v6rtLogEvents(t *testing.T, output, msg string) []map[string]any {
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

func TestV6Retry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	t.Run("400_then_200_retries_once", func(t *testing.T) {
		v6rtPositive(t, ctx, http.StatusBadRequest)
	})

	t.Run("499_then_200_retries_once", func(t *testing.T) {
		v6rtPositive(t, ctx, 499)
	})

	// The second attempt fails: the error reports the second status, never the
	// first, and there is no third attempt.
	t.Run("second_422_ends_with_second_status", func(t *testing.T) {
		srv := newV6RTServer(http.StatusBadRequest, http.StatusUnprocessableEntity)
		defer srv.close()

		rebuilds := 0
		var dest json.RawMessage
		err := v6rtClient(srv.srv.URL).postWithRetry(ctx,
			v6rtRequest(v6rtMessageID, v6rtAttachment()), "/chat/completions",
			[]byte(v6rtFirstBody),
			func() ([]byte, error) {
				rebuilds++
				return []byte(v6rtTextBody), nil
			}, 2, &dest, false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "422", "o erro externo é do segundo status")
		assert.NotContains(t, err.Error(), "400")
		assert.NotContains(t, err.Error(), v6rtSecret)
		assert.Equal(t, 2, srv.count(), "nenhuma terceira tentativa")
		assert.Equal(t, 1, rebuilds)
		assert.Empty(t, dest)
	})

	t.Run("rebuild_failure_makes_no_second_post", func(t *testing.T) {
		srv := newV6RTServer(http.StatusBadRequest)
		defer srv.close()

		rebuilds := 0
		var dest json.RawMessage
		err := v6rtClient(srv.srv.URL).postWithRetry(ctx,
			v6rtRequest(v6rtMessageID, v6rtAttachment()), "/chat/completions",
			[]byte(v6rtFirstBody),
			func() ([]byte, error) {
				rebuilds++
				return nil, errors.New("v6rt rebuild failed")
			}, 2, &dest, false)
		require.Error(t, err)
		assert.Equal(t, 1, srv.count(), "nenhum segundo POST quando a reconstrução falha")
		assert.Equal(t, 1, rebuilds)
		assert.Empty(t, dest)
	})

	t.Run("status_399_without_redirect_does_not_rebuild", func(t *testing.T) {
		srv := newV6RTServer(399)
		defer srv.close()
		v6rtNoRebuild(t, ctx, srv, 2)
		assert.Equal(t, 1, srv.count())
	})

	t.Run("status_500_does_not_rebuild", func(t *testing.T) {
		srv := newV6RTServer(http.StatusInternalServerError)
		defer srv.close()
		v6rtNoRebuild(t, ctx, srv, 2)
		assert.Equal(t, 1, srv.count())
	})

	// R5: only a really sent part allows the retry; with zero parts the 4xx
	// stands.
	t.Run("zero_parts_does_not_rebuild", func(t *testing.T) {
		srv := newV6RTServer(http.StatusBadRequest)
		defer srv.close()
		v6rtNoRebuild(t, ctx, srv, 0)
		assert.Equal(t, 1, srv.count())
	})

	t.Run("cancelled_context_does_not_rebuild", func(t *testing.T) {
		srv := newV6RTServer(http.StatusBadRequest)
		defer srv.close()
		cancelled, stop := context.WithCancel(context.Background())
		stop()
		v6rtNoRebuild(t, cancelled, srv, 2)
		assert.LessOrEqual(t, srv.count(), 1)
	})

	// Revision-2 matrix: the retry log carries status and part count only, one
	// event per retry, and no URL, token, credential, base64 or hostile ID.
	t.Run("log_matriz", func(t *testing.T) {
		if os.Getenv(v6rtLogChild) != "1" {
			cmd := exec.Command(os.Args[0], "-test.run=^TestV6Retry$/^log_matriz$")
			cmd.Env = append(os.Environ(), v6rtLogChild+"=1")
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			text := string(out)

			events := v6rtLogEvents(t, text, v6rtRetryLog)
			require.Len(t, events, 7, "um evento por retry: controle + 6 mutações da matriz")
			for _, entry := range events {
				assert.EqualValues(t, http.StatusBadRequest, entry["status"])
				assert.EqualValues(t, 2, entry["attachment_count"])
				_, hasConversation := entry["conversation_id"]
				assert.False(t, hasConversation, "conversation_id nunca entra no log do adapter")
				_, hasAttachment := entry["attachment_id"]
				assert.False(t, hasAttachment, "attachment_id nunca entra no log do adapter")
			}
			assert.Contains(t, text, `"message_id":"`+v6rtMessageID+`"`)

			for _, forbidden := range []string{
				"conversation_id", "attachment_id", v6rtConvID, v6rtAttachID,
				"v6rt_msg_sig", "v6rt_msg_token",
				"v6rt_conv_sig", "v6rt_conv_token",
				"v6rt_att_sig", "v6rt_att_token",
				"v6rt_signed_query", "cdn.v6rt.example", "https://",
				v6rtKey, v6rtSecret,
				"image/png", "foto.png", "v6rt-bytes",
				base64.StdEncoding.EncodeToString([]byte("v6rt-bytes")),
			} {
				assert.NotContains(t, text, forbidden)
			}
			return
		}

		require.NoError(t, logger.Init("warn", "json"))

		// run performs one retry (400 → 200) with the attachment mutated by the
		// given function, so each ID field is exercised in isolation.
		run := func(mutate func(*service.MediaAttachment, *service.CompletionRequest)) {
			srv := newV6RTServer(http.StatusBadRequest, http.StatusOK)
			defer srv.close()

			att := v6rtAttachment()
			req := v6rtRequest(v6rtMessageID, att)
			if mutate != nil {
				mutate(&att, req)
				req.Messages[0].Attachments = []service.MediaAttachment{att}
			}
			var dest json.RawMessage
			require.NoError(t, v6rtClient(srv.srv.URL).postWithRetry(ctx, req, "/chat/completions",
				[]byte(v6rtFirstBody),
				func() ([]byte, error) { return []byte(v6rtTextBody), nil }, 2, &dest, false))
		}

		run(nil) // controle: três UUIDs canônicos
		for _, mutate := range []func(*service.MediaAttachment, *service.CompletionRequest){
			func(_ *service.MediaAttachment, r *service.CompletionRequest) {
				r.MessageID = "https://cdn.v6rt.example/a.png?sig=v6rt_msg_sig"
			},
			func(_ *service.MediaAttachment, r *service.CompletionRequest) {
				r.MessageID = "Bearer v6rt_msg_token"
			},
			func(_ *service.MediaAttachment, r *service.CompletionRequest) {
				r.ConversationID = "https://cdn.v6rt.example/a.png?sig=v6rt_conv_sig"
			},
			func(_ *service.MediaAttachment, r *service.CompletionRequest) {
				r.ConversationID = "Bearer v6rt_conv_token"
			},
			func(a *service.MediaAttachment, _ *service.CompletionRequest) {
				a.ID = "https://cdn.v6rt.example/a.png?sig=v6rt_att_sig"
			},
			func(a *service.MediaAttachment, _ *service.CompletionRequest) {
				a.ID = "Bearer v6rt_att_token"
			},
		} {
			run(mutate)
		}
	})
}
