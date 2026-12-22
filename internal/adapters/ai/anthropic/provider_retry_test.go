package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

const anthRetryLogEnv = "ANTH_P3_RETRY_LOG_CHILD"

type anthRoundTripFunc func(*http.Request) (*http.Response, error)

func (f anthRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestProviderRetryTextOnly(t *testing.T) {
	if os.Getenv(anthRetryLogEnv) == "1" {
		require.NoError(t, logger.Init("warn", "json"))
		anthRunRetrySuccess(t)
		anthRunNoRetryCases(t)
		return
	}
	anthRunRetrySuccess(t)
	anthRunNoRetryCases(t)

	text := anthLogChildOutput(t, "TestProviderRetryTextOnly", anthRetryLogEnv)
	events := anthLogEvents(t, text, "ai_multimodal_retry_text_only")
	require.Len(t, events, 1, "exactly one retry event: the successful retry scenario only")
	ev := events[0]
	assert.EqualValues(t, http.StatusBadRequest, ev["status"])
	assert.EqualValues(t, 1, ev["attachment_count"], "only the attachment actually sent")
	assert.Equal(t, anthMessageID, ev["message_id"])
	assert.NotContains(t, ev, "conversation_id")
	assert.NotContains(t, ev, "attachment_id")
	for _, forbidden := range []string{
		anthConvID, anthAttachID, anthOtherAttachID,
		"foto.png", "audio.wav", "audio/wav", "image/png",
		"127.0.0.1", "https://", "anth-test-key",
	} {
		assert.NotContains(t, text, forbidden, "retry log must not carry URL, credential, media or non-canonical ids")
	}
}

func anthRunRetrySuccess(t *testing.T) {
	t.Helper()
	srv := newAnthServer(t,
		map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"invalid_request_error","message":"too many images"}}`},
		anthReply{status: http.StatusOK, body: anthOKBody},
	)
	p := newAnthProvider(srv.srv.URL)
	image := service.MediaAttachment{
		ID: anthAttachID, Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png"),
	}
	audio := service.MediaAttachment{
		ID: anthOtherAttachID, Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: srv.url("/audio.wav"),
	}
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:          "claude-3-5-sonnet-20241022",
		MessageID:      anthMessageID,
		ConversationID: anthConvID,
		SystemPrompt:   "sistema",
		Messages: []service.Message{
			{Role: "user", Content: "antes"},
			{Role: "assistant", Content: "resposta antes"},
			{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{image, audio}},
		},
		MaxTokens: 32,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "ok", resp.Content)

	calls := srv.posts()
	require.Len(t, calls, 2, "4xx with sent attachments retries exactly once")
	assert.Equal(t, 1, srv.downloads(), "the retry never repeats the media GET")

	first := anthDecodeRequest(t, calls[0].body)
	assert.Equal(t, "sistema", first.System)
	require.Len(t, first.Messages, 3)
	assert.Equal(t, `[{"type":"text","text":"antes"}]`, string(first.Messages[0].Content))
	firstBlocks := anthContentBlocks(t, first.Messages[2].Content)
	require.Len(t, firstBlocks, 2, "text with the degradation note plus the image block")
	var firstText struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(firstBlocks[0], &firstText))
	assert.Equal(t, "text", firstText.Type)
	assert.Equal(t, mediamap.CombineTextNotes("olha", []string{
		mediamap.AttachmentNote(audio, mediamap.ReasonUnsupportedMedia),
	}), firstText.Text)
	assert.Equal(t, `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+
		base64.StdEncoding.EncodeToString(anthPNG)+`"}}`, string(firstBlocks[1]))

	second := anthDecodeRequest(t, calls[1].body)
	assert.Equal(t, "sistema", second.System)
	require.Len(t, second.Messages, 3)
	assert.Equal(t, `[{"type":"text","text":"antes"}]`, string(second.Messages[0].Content))
	assert.Equal(t, `[{"type":"text","text":"resposta antes"}]`, string(second.Messages[1].Content))
	secondBlocks := anthContentBlocks(t, second.Messages[2].Content)
	require.Len(t, secondBlocks, 1, "the retry is text-only")
	var retryText struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(secondBlocks[0], &retryText))
	assert.Equal(t, "text", retryText.Type)
	assert.Equal(t, mediamap.CombineTextNotes("olha", []string{
		mediamap.AttachmentNote(audio, mediamap.ReasonUnsupportedMedia),
		mediamap.RetryAttachmentNote(image),
	}), retryText.Text)
	assert.NotContains(t, calls[1].body, `"source"`, "retry body carries no media block")
	assert.NotContains(t, calls[1].body, base64.StdEncoding.EncodeToString(anthPNG))
}

func anthRunNoRetryCases(t *testing.T) {
	t.Helper()
	imageAtt := func(url string) service.MediaAttachment {
		return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: url}
	}
	okReply := anthReply{status: http.StatusOK, body: anthOKBody}

	t.Run("4xx_without_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, nil,
			anthReply{status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`})
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model:    "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "só texto"}},
		})
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusBadRequest, statusErr.StatusCode)
		assert.Len(t, srv.posts(), 1, "no sent attachments means no retry")
	})

	t.Run("5xx_with_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
			anthReply{status: http.StatusInternalServerError, body: `{"type":"error","error":{"type":"api_error","message":"boom"}}`},
			okReply)
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(srv.url("/foto.png"))}}},
		})
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusInternalServerError, statusErr.StatusCode)
		assert.Len(t, srv.posts(), 1, "5xx is not a media rejection")
		assert.Equal(t, 1, srv.downloads())
	})

	t.Run("ambiguous_status_with_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
			anthReply{status: 399, body: `{"type":"error","error":{"type":"invalid_request_error","message":"?"}}`},
			okReply)
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(srv.url("/foto.png"))}}},
		})
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, 399, statusErr.StatusCode)
		assert.Len(t, srv.posts(), 1, "status outside 4xx does not retry")
	})

	t.Run("malformed_success_with_attachments_does_not_retry", func(t *testing.T) {
		srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
			anthReply{status: http.StatusOK, body: `{"content":[`},
			okReply)
		p := newAnthProvider(srv.srv.URL)
		_, err := p.Complete(context.Background(), &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(srv.url("/foto.png"))}}},
		})
		require.Error(t, err)
		assert.Len(t, srv.posts(), 1, "a failure without a status does not retry")
	})

	t.Run("canceled_ctx_after_4xx_does_not_retry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var mu sync.Mutex
		posts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write(anthPNG)
				return
			}
			mu.Lock()
			posts++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"reject"}}`)
		}))
		defer server.Close()

		p := newAnthProvider(server.URL)
		base := p.client.httpClient.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		p.client.httpClient.Transport = anthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(req)
			if err == nil && req.Method == http.MethodPost {
				cancel()
			}
			return resp, err
		})

		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{imageAtt(server.URL + "/foto.png")}}},
		})
		require.Error(t, err)
		mu.Lock()
		assert.Equal(t, 1, posts, "a ctx canceled after the 4xx does not retry")
		mu.Unlock()
	})
}

func TestProviderAdmissionLimitAndCancellation(t *testing.T) {
	held := make([]func(), 0, mediamap.AdmissionLimit)
	t.Cleanup(func() {
		for _, rel := range held {
			rel()
		}
	})
	for i := 0; i < mediamap.AdmissionLimit; i++ {
		acqCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
		cancel()
		require.NoError(t, err)
		held = append(held, rel)
	}

	srv := newAnthServer(t, map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusOK, body: anthOKBody})
	p := newAnthProvider(srv.srv.URL)
	req := func() *service.CompletionRequest {
		return &service.CompletionRequest{
			Model: "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "olha",
				Attachments: []service.MediaAttachment{{
					Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png"),
				}}}},
		}
	}

	t.Run("media_blocks_until_release", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := p.Complete(ctx, req())
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Zero(t, srv.downloads(), "admission is acquired before the first GET")
		assert.Empty(t, srv.posts())
	})

	t.Run("canceled_ctx_fails_immediately", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := p.Complete(ctx, req())
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, srv.downloads())
		assert.Empty(t, srv.posts())
	})

	t.Run("text_only_never_acquires", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := p.Complete(ctx, &service.CompletionRequest{
			Model:    "claude-3-5-sonnet-20241022",
			Messages: []service.Message{{Role: "user", Content: "só texto"}},
		})
		require.NoError(t, err, "text-only completion never waits on admission")
		assert.Len(t, srv.posts(), 1)
	})

	for _, rel := range held {
		rel()
	}
	held = nil

	t.Run("media_succeeds_after_release", func(t *testing.T) {
		_, err := p.Complete(context.Background(), req())
		require.NoError(t, err)
		assert.Equal(t, 1, srv.downloads())
		assert.Len(t, srv.posts(), 2)
	})
}

func TestProviderAdmissionHeldUntilRetryEnds(t *testing.T) {
	old := mediamap.DefaultAdmission
	mediamap.DefaultAdmission = mediamap.NewAdmission(1)
	t.Cleanup(func() { mediamap.DefaultAdmission = old })

	var mu sync.Mutex
	gets, posts := 0, 0
	heldErr := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			mu.Lock()
			gets++
			mu.Unlock()
			_, _ = w.Write(anthPNG)
			return
		}
		mu.Lock()
		posts++
		attempt := posts
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"reject"}}`)
			return
		}
		acqCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
		cancel()
		if err == nil {
			rel()
		}
		heldErr <- err
		_, _ = io.WriteString(w, anthOKBody)
	}))
	defer server.Close()

	p := newAnthProvider(server.URL)
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "claude-3-5-sonnet-20241022",
		Messages: []service.Message{{Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{{
				Type: "image", MimeType: "image/png", Filename: "foto.png", URL: server.URL + "/foto.png",
			}}}},
	})
	require.NoError(t, err)
	require.Error(t, <-heldErr, "the permit must stay held during the retry")

	mu.Lock()
	assert.Equal(t, 2, posts)
	assert.Equal(t, 1, gets)
	mu.Unlock()

	acqCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
	require.NoError(t, err, "the permit must be released after the retry ends")
	rel()
}

func TestProviderRetryFailureSanitizedAndReleasesAdmission(t *testing.T) {
	old := mediamap.DefaultAdmission
	mediamap.DefaultAdmission = mediamap.NewAdmission(1)
	t.Cleanup(func() { mediamap.DefaultAdmission = old })

	const (
		echoSecret = "anth-media-echo-secret"
		urlSecret  = "anth-url-sig"
	)
	mediaBase64 := base64.StdEncoding.EncodeToString(anthPNG)
	reject := `{"type":"error","error":{"type":"invalid_request_error","message":"` + echoSecret + ` ` + urlSecret + ` foto.png ` + mediaBase64 + `"}}`
	srv := newAnthServer(t,
		map[string][]byte{"/foto.png": anthPNG},
		anthReply{status: http.StatusBadRequest, body: reject},
		anthReply{status: http.StatusBadRequest, body: reject},
	)
	p := newAnthProvider(srv.srv.URL)
	att := service.MediaAttachment{
		ID: anthAttachID, Type: "image", MimeType: "image/png", Filename: "foto.png",
		URL: srv.url("/foto.png") + "?sig=" + urlSecret,
	}
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:     "claude-3-5-sonnet-20241022",
		MessageID: anthMessageID,
		Messages: []service.Message{{Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{att}}},
	})
	require.Error(t, err)
	assert.Equal(t, "Anthropic completion failed: API error (400): invalid_request_error", err.Error())
	calls := srv.posts()
	require.Len(t, calls, 2, "one retry only: exactly two POSTs")
	require.Contains(t, calls[0].body, mediaBase64, "the rejection echoes the original media")
	assert.Equal(t, 1, srv.downloads(), "the failed retry never repeats the media GET")
	assert.NotContains(t, calls[1].body, `"source"`, "the retry body is text-only")
	assert.NotContains(t, calls[1].body, `"type":"image"`, "the retry body carries no media block")
	for _, forbidden := range []string{
		echoSecret, urlSecret, mediaBase64,
		"foto.png", "127.0.0.1", "anth-test-key", "http://", "https://",
	} {
		assert.NotContains(t, err.Error(), forbidden, "final error must not echo media, URL or credential")
	}
	acqCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rel, err := mediamap.DefaultAdmission.Acquire(acqCtx)
	require.NoError(t, err, "the permit must be released after the failed retry")
	rel()
}
