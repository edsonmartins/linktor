package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupBounded(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("cleanup_uses_bounded_context", func(t *testing.T) {
		store := newMMStore()
		store.fail = true
		store.waitDeleteCtx = true
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := uc.Execute(ctx, in); done <- err }()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("Execute blocked on cleanup after context deadline")
		}
		require.Eventually(t, func() bool {
			s := store.snap()
			return len(s.deleteAttempts) == 2 && s.deleteLive == 2
		}, time.Second, 5*time.Millisecond, "every discarded object must get a bounded removal attempt")
	})
	t.Run("effective_cleanup_after_generation_timeout", func(t *testing.T) {
		store := newMMStore()
		store.waitUploadAt = 2
		full := make([]byte, (5<<20)-10)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "sms", mmLinkedRepo(), p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		// A geração usa só metade deste prazo curto. A nota do deadline do
		// segundo upload revalida o primeiro já gravado e o descarta.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := uc.Execute(ctx, in)
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
		require.Eventually(t, func() bool {
			s := store.snap()
			return len(s.deleteAttempts) == 2 && len(s.objects) == 0
		}, time.Second, 5*time.Millisecond, "detached cleanup of the expired upload must also be attempted")
		s := store.snap()
		assert.Empty(t, out.Attachments)
		assert.Empty(t, s.objects, "uploaded object must be removed after the generation deadline")
		assert.NotEmpty(t, s.deleted)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
		require.NotNil(t, audit.last, "audit must still run in the reserved window")
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})
}
