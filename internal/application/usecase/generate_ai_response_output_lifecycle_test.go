package usecase_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputLifecycle(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("escalation_stores_nothing", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "talvez", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		in.Bot.Config.ConfidenceThreshold = 0.99
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.True(t, out.ShouldEscalate)
		assert.Empty(t, out.Attachments)
		assert.Empty(t, store.snap().objects)
		require.NotNil(t, audit.last)
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})
	t.Run("accepted_object_referenced_by_audit_and_output", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		s := store.snap()
		require.Len(t, s.objects, 1)
		var storedKey string
		for k := range s.objects {
			storedKey = k
		}
		assert.Contains(t, out.Attachments[0].URL, storedKey)
		require.NotNil(t, audit.last)
		refs, ok := audit.last.Prompt["output_attachments"]
		require.True(t, ok)
		raw, err := json.Marshal(refs)
		require.NoError(t, err)
		assert.Contains(t, string(raw), out.Attachments[0].URL)
		assert.NotContains(t, string(raw), "pngdata")
	})
}
