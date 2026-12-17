package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAIProvider struct {
	service.AIProvider
	lastReq *service.CompletionRequest
}

func (p *fakeAIProvider) Name() entity.AIProviderType {
	return entity.AIProviderOpenAI
}

func (p *fakeAIProvider) IsAvailable() bool {
	return true
}

func (p *fakeAIProvider) Complete(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	p.lastReq = req
	return &service.CompletionResponse{Content: "ok", Model: req.Model}, nil
}

type conversationAIChannels struct {
	repository.ChannelRepository
}

func (r conversationAIChannels) FindByID(context.Context, string) (*entity.Channel, error) {
	return &entity.Channel{ID: "ch-1", TenantID: "tenant-1"}, nil
}

type conversationAIConversations struct {
	repository.ConversationRepository
}

func (r conversationAIConversations) FindByID(context.Context, string) (*entity.Conversation, error) {
	return &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}, nil
}

type conversationAIContexts struct {
	repository.ConversationContextRepository
}

func (r conversationAIContexts) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{
		ID:             "ctx-1",
		ConversationID: "conv-1",
		ContextWindow:  []entity.ContextMessage{},
	}, nil
}

func (r conversationAIContexts) Update(context.Context, *entity.ConversationContext) error {
	return nil
}

type conversationAIResponses struct {
	repository.AIResponseRepository
}

func (r conversationAIResponses) Create(context.Context, *entity.AIResponse) error {
	return nil
}

func TestGenerateAIResponseUseCase_Execute_PopulatesConversationID(t *testing.T) {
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
	assert.Equal(t, "ok", out.Response)
	require.NotNil(t, fake.lastReq)
	assert.Equal(t, "conv-1", fake.lastReq.ConversationID)
}
