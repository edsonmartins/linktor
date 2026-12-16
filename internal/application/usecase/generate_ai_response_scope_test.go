package usecase_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

type scopeBots struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r scopeBots) FindByChannel(context.Context, string) (*entity.Bot, error) {
	return r.bot, nil
}

type scopeChannels struct {
	repository.ChannelRepository
	channel *entity.Channel
}

func (r scopeChannels) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.channel, nil
}

type scopeConversations struct {
	repository.ConversationRepository
	conversation *entity.Conversation
}

func (r scopeConversations) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conversation, nil
}

func TestGenerateAIResponseRejectsOutOfScope(t *testing.T) {
	for _, tt := range []struct {
		name, botTenant, botChannel, channelTenant, conversationTenant, conversationChannel string
	}{
		{"foreign_bot", "tenant-b", "channel-a", "tenant-a", "tenant-a", "channel-a"},
		{"bot_on_other_channel", "tenant-a", "channel-b", "tenant-a", "tenant-a", "channel-a"},
		{"foreign_channel", "tenant-a", "channel-a", "tenant-b", "tenant-a", "channel-a"},
		{"foreign_conversation", "tenant-a", "channel-a", "tenant-a", "tenant-b", "channel-a"},
		{"conversation_on_other_channel", "tenant-a", "channel-a", "tenant-a", "tenant-a", "channel-b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const secret = "sk-tenant-private"
			bot := &entity.Bot{
				TenantID: tt.botTenant, Status: entity.BotStatusActive,
				Provider: entity.AIProviderCustom, Channels: []string{tt.botChannel},
				Config: entity.BotConfig{CustomAPIKey: secret, CustomBaseURL: "https://example.com/v1"},
			}
			factory := service.NewAIProviderFactory()
			service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
				t.Fatal("out-of-scope request resolved the custom provider")
				return nil
			})
			t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
			// No context service: attempting to read history also fails this test.
			uc := usecase.NewGenerateAIResponseUseCase(factory, scopeBots{bot: bot}, nil, nil, nil, nil,
				scopeChannels{channel: &entity.Channel{TenantID: tt.channelTenant}},
				scopeConversations{conversation: &entity.Conversation{
					TenantID: tt.conversationTenant, ChannelID: tt.conversationChannel,
				}},
			)
			out, err := uc.Execute(context.Background(), &usecase.GenerateAIResponseInput{
				MessageID: "m", ConversationID: "c", TenantID: "tenant-a", ChannelID: "channel-a", Content: "hello",
			})
			var scoped *apperrors.AppError
			require.ErrorAs(t, err, &scoped)
			require.Equal(t, apperrors.ErrCodeNotFound, scoped.Code)
			require.Equal(t, http.StatusNotFound, scoped.StatusCode)
			require.NotContains(t, err.Error(), secret)
			require.Nil(t, out)
		})
	}
}
