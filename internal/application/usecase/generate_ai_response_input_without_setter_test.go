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

func TestGenerateAIResponse_MultimodalInput_WithoutSetterStaysTextOnly(t *testing.T) {
	provider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), nil, &mmResponseRepo{},
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "ok", out.Response)
	require.NotNil(t, provider.lastReq)
	for _, m := range provider.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
}
