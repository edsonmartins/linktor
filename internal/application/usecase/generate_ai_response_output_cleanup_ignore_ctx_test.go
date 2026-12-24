package usecase_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupIgnoringCtx(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	// LocalClient Upload/Delete ignore ctx. The first upload blocks past
	// the whole reserve: Execute must still return within the caller
	// deadline with audit preserved, never start the second upload, and
	// remove the object once the abandoned upload finally succeeds.
	base := newMMStore()
	store := &localCtxStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(store.block) })
	defer unblock()
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
	}}}
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	// Caller budget 2s: generation deadline ~1s, finalize cutoff ~1.8s.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type result struct {
		count int
		resp  string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		o, err := uc.Execute(ctx, in)
		r := result{err: err}
		if o != nil {
			r.count = len(o.Attachments)
			r.resp = o.Response
		}
		done <- r
	}()
	select {
	case <-store.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first upload never started")
	}
	var res result
	select {
	case res = <-done:
	case <-time.After(1700 * time.Millisecond):
		t.Fatal("Execute blocked on a storage operation that ignores ctx")
	}
	require.NoError(t, res.err)
	require.NoError(t, ctx.Err(), "caller budget must survive for finalize/send")
	assert.Zero(t, res.count)
	assert.Contains(t, res.resp, `[Anexo "a.png" não enviado:`)
	assert.Contains(t, res.resp, `[Anexo "b.png" não enviado:`)
	require.NotNil(t, audit.last, "audit must still run in the reserved finalize window")
	// Cancel the caller before the abandoned upload finishes: cleanup must
	// still remove the late object with its own bounded context.
	cancel()
	unblock()
	require.Eventually(t, func() bool {
		s := base.snap()
		return s.uploads == 1 && len(s.objects) == 0 && len(s.deleted) == 1
	}, 2*time.Second, 10*time.Millisecond, "late upload object must be removed without orphan")
}

// localCtxStore mimics LocalClient (MEDIA_UPLOAD_DIR): Upload ignores ctx and
// only finishes when block is closed, then stores the object.
type localCtxStore struct {
	*mmStore
	started chan struct{}
	block   chan struct{}
	once    sync.Once
}

func (s *localCtxStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.once.Do(func() { close(s.started) })
	<-s.block
	return s.mmStore.Upload(ctx, key, data, contentType)
}
