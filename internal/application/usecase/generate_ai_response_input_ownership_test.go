package usecase_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning(t *testing.T) {
	own := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=old"}}}
	repo2 := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": own}}
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	p2 := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc2, audit := mmSetup(t, "webchat", repo2, p2, newMMStore(), signer)
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc2.Execute(context.Background(), in2)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(p2.lastReq.Messages), 2, "history message must be present to exercise text-only history")
	assert.Equal(t, "msg-1", p2.lastReq.MessageID)
	assert.Equal(t, []string{"link", "message"}, repo2.order, "ownership is checked before loading attachments")
	assert.Equal(t, "pergunta anterior", p2.lastReq.Messages[0].Content)
	last := p2.lastReq.Messages[len(p2.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, "att-1", last.Attachments[0].ID)
	assert.Contains(t, last.Attachments[0].URL, "exp=")
	assert.Contains(t, last.Attachments[0].URL, "sig=")
	for _, m := range p2.lastReq.Messages[:len(p2.lastReq.Messages)-1] {
		assert.Empty(t, m.Attachments)
	}
	require.NotNil(t, audit.last)
	promptJSON, err := json.Marshal(audit.last.Prompt["messages"])
	require.NoError(t, err)
	assert.NotContains(t, string(promptJSON), "exp=")
	assert.NotContains(t, string(promptJSON), "sig=")
	assert.Contains(t, string(promptJSON), "https://api.test/api/v1/media/attachments/tenant-1/a.png")
}

func TestGenerateAIResponse_MultimodalInput_SanitizesFilename(t *testing.T) {
	hostile := "../evil\r\nX-Injected: 1\".png"
	repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: hostile, URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png"}}}}}
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc, audit := mmSetup(t, "webchat", repo, p, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)

	want := media.SafeFilename(hostile)
	require.NotEmpty(t, want)
	require.NotNil(t, p.lastReq)
	last := p.lastReq.Messages[len(p.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, want, last.Attachments[0].Filename)
	require.NotNil(t, audit.last)
	promptJSON, err := json.Marshal(audit.last.Prompt["messages"])
	require.NoError(t, err)
	assert.Contains(t, string(promptJSON), `"filename":"`+want+`"`)
	assert.NotContains(t, string(promptJSON), `evil\r\n`)
}
