package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputNonCustomIgnored(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	p := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderOpenAI)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	assert.Empty(t, out.Attachments, "non-custom providers must not output attachments")
	assert.Equal(t, "veja", out.Response)
	assert.Empty(t, store.snap().objects, "non-custom providers must not persist output objects")
	require.NotNil(t, audit.last)
	assert.NotContains(t, audit.last.Prompt, "output_attachments")
}
