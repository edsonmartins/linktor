package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_AuditFailureKeepsOutput(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
	audit.failErr = errors.New("db down")
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "ok", out.Response)
	assert.False(t, out.ShouldEscalate)
	require.Len(t, out.Attachments, 1)
	assert.Equal(t, "out.png", out.Attachments[0].Filename)
	assert.Len(t, store.snap().objects, 1, "valid output attachment survives an audit failure")
	assert.Nil(t, audit.last)
}
