package usecase_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// partialWriteStore mimics LocalClient's os.WriteFile: it publishes a partial
// object at the key and can return an error after the caller deadline.
type partialWriteStore struct {
	*mmStore
	started chan struct{}
	block   chan struct{}
	once    sync.Once
	err     error
	blocked bool
}

func (s *partialWriteStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.mu.Lock()
	s.objects[key] = append([]byte(nil), data[:len(data)/2]...)
	s.types[key] = contentType
	s.uploads++
	s.mu.Unlock()
	s.once.Do(func() { close(s.started) })
	if s.blocked {
		<-s.block
	}
	return "", s.err
}

func TestGenerateAIResponse_PartialWriteErrorCleanup(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("error_after_deadline_removes_partial_object", func(t *testing.T) {
		base := newMMStore()
		store := &partialWriteStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{}), err: errors.New("write failed"), blocked: true}
		unblock := sync.OnceFunc(func() { close(store.block) })
		defer unblock()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		// Caller budget 2s: generation deadline ~1s, finalize ~1.8s.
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
			t.Fatal("upload never started")
		}
		require.Len(t, base.snap().objects, 1, "partial file exists while the upload is blocked")

		var res result
		select {
		case res = <-done:
		case <-time.After(1700 * time.Millisecond):
			t.Fatal("Execute blocked on an upload that ignores ctx")
		}
		require.NoError(t, res.err)
		require.NoError(t, ctx.Err(), "caller budget must survive for finalize/send")
		assert.Zero(t, res.count)
		assert.Contains(t, res.resp, `[Anexo "a.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, res.resp, `[Anexo "b.png" não enviado:`)
		require.NotNil(t, audit.last, "audit must still run in the reserved finalize window")
		// The abandoned upload finishes with an error after the deadline: the
		// partial object must still be removed, without blocking Execute.
		cancel()
		unblock()
		require.Eventually(t, func() bool {
			s := base.snap()
			return len(s.objects) == 0 && len(s.deleted) == 1 && len(s.deleteAttempts) == 1
		}, 2*time.Second, 10*time.Millisecond, "partial object from failed late upload must be removed")
	})
	t.Run("error_before_deadline_removes_partial_object", func(t *testing.T) {
		base := newMMStore()
		store := &partialWriteStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{}), err: errors.New("write failed")}
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.Empty(t, out.Attachments)
		assert.Contains(t, out.Response, `[Anexo "a.png" não enviado: falha ao salvar no armazenamento`)
		s := base.snap()
		assert.Empty(t, s.objects, "partial object from failed upload must be removed")
		require.Len(t, s.deleted, 1)
	})
}
