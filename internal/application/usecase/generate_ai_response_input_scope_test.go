package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom(t *testing.T) {
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkedForFailure := &mmMessageRepo{lookupErr: errors.New("db unavailable"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1"}}}
	uc, _ := mmSetup(t, "webchat", linkedForFailure, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, p.lastReq)
	assert.Equal(t, []string{"link", "message"}, linkedForFailure.order)

	// An operational failure must stop before attachment loading or inference.
	linkFailing := &mmMessageRepo{linkErr: errors.New("db down"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png"}}}}}
	lp := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	lc, _ := mmSetup(t, "webchat", linkFailing, lp, newMMStore(), nil)
	li := mmInput()
	li.Bot = mmBot(entity.AIProviderCustom)
	_, err = lc.Execute(context.Background(), li)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, lp.lastReq)
	assert.Equal(t, []string{"link"}, linkFailing.order, "link lookup failure must not trigger FindByID/attachment load")

	for _, raw := range []string{
		"https://api.test/api/v1/media/attachments/other/x.png",
		"https://api.test/api/v1/media/inbound/webchat/other/x.png",
		"https://foreign.test/api/v1/media/attachments/tenant-1/x.png",
	} {
		repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "a", Type: "image", URL: raw}}}}}
		pp := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
		u, audit := mmSetup(t, "webchat", repo, pp, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		_, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		last := pp.lastReq.Messages[len(pp.lastReq.Messages)-1]
		require.Empty(t, last.Attachments)
		assert.Contains(t, last.Content, "fora do escopo")
		body, err := json.Marshal(audit.last.Prompt)
		require.NoError(t, err)
		assert.NotContains(t, string(body), raw)
	}

	nonCustom := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png"}}}}}
	unc, audit := mmSetup(t, "webchat", repo, nonCustom, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
	inc := mmInput()
	inc.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = unc.Execute(context.Background(), inc)
	require.NoError(t, err)
	require.NotEmpty(t, nonCustom.lastReq.Messages)
	last := nonCustom.lastReq.Messages[len(nonCustom.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, "att-1", last.Attachments[0].ID)
	assert.Contains(t, last.Attachments[0].URL, "sig=")
	assert.Contains(t, last.Attachments[0].URL, "exp=")
	body, err := json.Marshal(audit.last.Prompt)
	require.NoError(t, err)
	assert.Contains(t, string(body), "https://api.test/api/v1/media/attachments/tenant-1/a.png")
	assert.NotContains(t, string(body), "sig=")
	assert.NotContains(t, string(body), "exp=")
}
