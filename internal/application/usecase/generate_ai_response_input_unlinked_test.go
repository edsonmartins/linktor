package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_UnlinkedSkipsAudit(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	for _, tc := range []struct {
		name string
		repo *mmMessageRepo
	}{
		{"foreign_conversation", &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "other-conv"}}}},
		{"missing_message", &mmMessageRepo{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMMStore()
			p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))},
			}}}
			uc, audit := mmSetup(t, "webchat", tc.repo, p, store, nil)
			in := mmInput()
			in.Bot = mmBot(entity.AIProviderCustom)
			out, err := uc.Execute(context.Background(), in)
			require.NoError(t, err)
			assert.Equal(t, "veja", out.Response, "the delivered text remains")
			assert.Nil(t, audit.last, "neither prompt nor response may be attributed to the rejected message")
		})
	}
}

func TestGenerateAIResponse_MultimodalInput_UnlinkedDoesNotRevealAttachments(t *testing.T) {
	const note = "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]"
	for _, provider := range []entity.AIProviderType{entity.AIProviderCustom, entity.AIProviderOpenAI} {
		t.Run(string(provider), func(t *testing.T) {
			repo := &mmMessageRepo{msgs: make(map[string]*entity.Message)}
			p := &mmProvider{name: provider, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
			uc, _ := mmSetup(t, "webchat", repo, p, newMMStore(), nil)
			in := mmInput()
			in.Bot = mmBot(provider)
			run := func() *service.CompletionRequest {
				t.Helper()
				_, err := uc.Execute(context.Background(), in)
				require.NoError(t, err)
				require.NotNil(t, p.lastReq)
				require.NotEmpty(t, p.lastReq.Messages)
				return p.lastReq
			}
			baseline := run()
			foreign := &entity.Message{ID: in.MessageID, ConversationID: "other-conv"}
			repo.msgs[in.MessageID] = foreign
			without := run()
			foreign.Attachments = []*entity.MessageAttachment{{ID: "att-foreign", Type: "image", MimeType: "image/png", Filename: "f.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/f.png"}}
			with := run()
			require.Equal(t, without, with, "foreign attachment metadata must not affect the provider request")
			assert.NotContains(t, repo.order, "message", "invalid link must not trigger FindByID/attachment load")
			for _, m := range with.Messages {
				assert.Empty(t, m.Attachments)
			}
			assert.Equal(t, in.MessageID, with.MessageID)
			if provider == entity.AIProviderCustom {
				last := len(with.Messages) - 1
				assert.Equal(t, baseline.Messages[last].Content+"\n"+note, with.Messages[last].Content)
				assert.Equal(t, baseline.Messages[:last], with.Messages[:last])
			} else {
				assert.Equal(t, baseline, with, "non-custom keeps the original text-only prompt")
			}
		})
	}
}
