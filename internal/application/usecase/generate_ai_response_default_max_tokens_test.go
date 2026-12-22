package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponseUseCase_Execute_MaxTokensDefaultAndOverride(t *testing.T) {
	cases := []struct {
		name      string
		maxTokens int
		want      int
	}{
		{name: "zero uses shared default", maxTokens: 0, want: 64000},
		{name: "positive override preserved", maxTokens: 512, want: 512},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAIProvider{}
			factory := service.NewAIProviderFactory()
			factory.Register(fake)

			bot := &entity.Bot{
				ID:       "bot-1",
				TenantID: "tenant-1",
				Status:   entity.BotStatusActive,
				Provider: entity.AIProviderOpenAI,
				Model:    "gpt-4",
				Channels: []string{"ch-1"},
				Config:   entity.BotConfig{MaxTokens: tc.maxTokens},
			}
			uc := usecase.NewGenerateAIResponseUseCase(
				factory,
				nil,
				conversationAIResponses{},
				service.NewConversationContextService(conversationAIContexts{}, nil),
				nil,
				testutil.NewMockProducer(),
				conversationAIChannels{},
				conversationAIConversations{},
			)

			out, err := uc.Execute(context.Background(), &usecase.GenerateAIResponseInput{
				MessageID:      "msg-1",
				ConversationID: "conv-1",
				TenantID:       "tenant-1",
				ChannelID:      "ch-1",
				Content:        "hi",
				Bot:            bot,
			})

			require.NoError(t, err)
			require.NotNil(t, out)
			require.NotNil(t, fake.lastReq)
			assert.Equal(t, tc.want, fake.lastReq.MaxTokens)
		})
	}
}
