package usecase_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mmScopedMediaURL = "https://api.test/api/v1/media/attachments/tenant-1/a.png"

var mmNonCustomProviders = []entity.AIProviderType{
	entity.AIProviderOpenAI,
	entity.AIProviderAnthropic,
	entity.AIProviderOpenRouter,
	entity.AIProviderOllama,
	entity.AIProviderOpenCodeGo,
	entity.AIProviderOpenCodeZen,
}

func TestGenerateAIResponse_MultimodalInput_ForwardsAttachmentsToAllNonCustomProviders(t *testing.T) {
	for _, provider := range mmNonCustomProviders {
		t.Run(string(provider), func(t *testing.T) {
			repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {
				ID: "msg-1", ConversationID: "conv-1",
				Attachments: []*entity.MessageAttachment{{
					ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png",
					URL: mmScopedMediaURL, SizeBytes: 12,
				}},
			}}}
			p := &mmProvider{name: provider, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
			uc, audit := mmSetup(t, "webchat", repo, p, newMMStore(),
				storage.NewMediaSigner("secret", "https://api.test", time.Hour))
			in := mmInput()
			in.Bot = mmBot(provider)
			_, err := uc.Execute(context.Background(), in)
			require.NoError(t, err)
			require.NotNil(t, p.lastReq)
			require.GreaterOrEqual(t, len(p.lastReq.Messages), 2)
			last := p.lastReq.Messages[len(p.lastReq.Messages)-1]
			require.Equal(t, "user", last.Role)
			assert.Equal(t, "analise", last.Content)
			require.Len(t, last.Attachments, 1)
			att := last.Attachments[0]
			assert.Equal(t, "att-1", att.ID)
			assert.Equal(t, "image", att.Type)
			assert.Equal(t, "image/png", att.MimeType)
			assert.Equal(t, "a.png", att.Filename)
			assert.Equal(t, int64(12), att.SizeBytes)
			assert.Contains(t, att.URL, "exp=")
			assert.Contains(t, att.URL, "sig=")
			assert.NotEqual(t, mmScopedMediaURL, att.URL)
			for _, m := range p.lastReq.Messages[:len(p.lastReq.Messages)-1] {
				assert.Empty(t, m.Attachments, "histórico não carrega anexos")
			}
			require.NotNil(t, audit.last)
			promptJSON, err := json.Marshal(audit.last.Prompt["messages"])
			require.NoError(t, err)
			assert.Contains(t, string(promptJSON), mmScopedMediaURL)
			assert.NotContains(t, string(promptJSON), "sig=")
			assert.NotContains(t, string(promptJSON), "exp=")
		})
	}
}

func TestGenerateAIResponse_MultimodalInput_RejectedNotesExtendedToNonCustom(t *testing.T) {
	cases := []struct {
		name     string
		repo     *mmMessageRepo
		wantNote string
	}{
		{
			name: "foreign_conversation",
			repo: &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {
				ID: "msg-1", ConversationID: "other-conv",
				Attachments: []*entity.MessageAttachment{{
					ID: "att-1", Type: "image", MimeType: "image/png", Filename: "f.png", URL: mmScopedMediaURL,
				}},
			}}},
			wantNote: "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]",
		},
		{
			name: "media_out_of_scope",
			repo: &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {
				ID: "msg-1", ConversationID: "conv-1",
				Attachments: []*entity.MessageAttachment{{
					ID: "att-1", Type: "image", MimeType: "image/png", Filename: "f.png",
					URL: "https://api.test/api/v1/media/attachments/other/x.png",
				}},
			}}},
			wantNote: "[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]",
		},
		{
			name: "missing_message",
			repo: &mmMessageRepo{},
		},
	}
	for _, provider := range mmNonCustomProviders {
		for _, tc := range cases {
			t.Run(string(provider)+"/"+tc.name, func(t *testing.T) {
				p := &mmProvider{name: provider, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
				uc, _ := mmSetup(t, "webchat", tc.repo, p, newMMStore(),
					storage.NewMediaSigner("secret", "https://api.test", time.Hour))
				in := mmInput()
				in.Bot = mmBot(provider)
				_, err := uc.Execute(context.Background(), in)
				require.NoError(t, err)
				require.NotNil(t, p.lastReq)
				require.NotEmpty(t, p.lastReq.Messages)
				last := p.lastReq.Messages[len(p.lastReq.Messages)-1]
				assert.Empty(t, last.Attachments)
				want := "analise"
				if tc.wantNote != "" {
					want += "\n" + tc.wantNote
				}
				assert.Equal(t, want, last.Content)
			})
		}
	}
}
