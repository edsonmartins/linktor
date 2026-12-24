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

func TestGenerateAIResponse_OutputCleanupLateAudit(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	store.failAt = 2       // Enfileira uma exclusão antes de expirar a geração.
	store.waitUploadAt = 3 // Só retorna quando o contexto da geração expira.
	store.waitDeleteCtx = true
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "survivor.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "failed.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "slow.png", Data: png, SizeBytes: int64(len(png))},
	}}}
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := uc.Execute(ctx, in)
	require.NoError(t, err)
	require.NoError(t, ctx.Err(), "callback must retain time for outbound send")
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	require.Greater(t, time.Until(deadline), 150*time.Millisecond, "leave a usable send budget")
	require.Eventually(t, func() bool {
		s := store.snap()
		return len(s.deleteAttempts) == 2 && s.deleteLive == 2
	}, time.Second, 5*time.Millisecond, "shared and detached cleanup must both start under a live context")
	s := store.snap()
	require.Equal(t, 3, s.uploads)
	// One shared cleanup (failed.png) + one detached cleanup for the upload
	// that expired with ctx error (slow.png, achado 4).
	require.Len(t, s.objects, 1)
	require.Len(t, out.Attachments, 1)
	assert.Equal(t, "survivor.png", out.Attachments[0].Filename)
	assert.Contains(t, out.Response, `[Anexo "failed.png" não enviado:`)
	assert.Contains(t, out.Response, `[Anexo "slow.png" não enviado:`)
	require.NotNil(t, audit.last, "the repository rejects writes with an expired generation context")
	refs, ok := audit.last.Prompt["output_attachments"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, refs, 1)
	require.NotEmpty(t, out.Attachments[0].URL)
	assert.Equal(t, out.Attachments[0].URL, refs[0]["url"])
	assert.Equal(t, "survivor.png", refs[0]["filename"])
}
