package usecase_test

import (
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

func mmSetup(t *testing.T, channelType string, repo *mmMessageRepo, provider *mmProvider, store storage.Client, signer *storage.MediaSigner) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo) {
	t.Helper()
	return mmSetupPolicy(t, channelType, repo, provider, store, signer, egress.Policy{AllowLocal: true})
}

func mmSetupPolicy(t *testing.T, channelType string, repo *mmMessageRepo, provider *mmProvider, store storage.Client, signer *storage.MediaSigner, policy egress.Policy) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo) {
	t.Helper()
	factory := service.NewAIProviderFactory()
	if provider.Name() == entity.AIProviderCustom {
		service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
		t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	} else {
		factory.Register(provider)
	}
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelType(channelType), ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	respRepo := &mmResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, nil, respRepo,
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(repo, store, signer, policy, "https://api.test"))
	return uc, respRepo
}
