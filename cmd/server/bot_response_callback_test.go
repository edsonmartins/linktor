package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type v7cbMessageRepo struct {
	repository.MessageRepository
	mu      sync.Mutex
	created []*entity.Message
}

func (r *v7cbMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func (r *v7cbMessageRepo) FindByID(context.Context, string) (*entity.Message, error) {
	return &entity.Message{ID: "msg-1", ConversationID: "conv-1"}, nil
}

func (r *v7cbMessageRepo) Create(_ context.Context, m *entity.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, m)
	return nil
}

func (r *v7cbMessageRepo) CreateAttachment(context.Context, *entity.MessageAttachment) error {
	return nil
}

func (r *v7cbMessageRepo) UpdateStatus(context.Context, string, entity.MessageStatus, string) error {
	return nil
}

type v7cbChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7cbChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type v7cbConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7cbConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

func (r v7cbConversationRepo) Update(context.Context, *entity.Conversation) error { return nil }

type v7cbBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7cbBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7cbContactRepo struct {
	repository.ContactRepository
	contact *entity.Contact
}

func (r v7cbContactRepo) FindByID(context.Context, string) (*entity.Contact, error) {
	return r.contact, nil
}

func (r v7cbContactRepo) FindIdentitiesByContact(context.Context, string) ([]*entity.ContactIdentity, error) {
	return []*entity.ContactIdentity{{ChannelType: string(entity.ChannelTypeWebChat), Identifier: "visitor-1"}}, nil
}

type v7cbContextRepo struct {
	repository.ConversationContextRepository
}

func (r v7cbContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (r v7cbContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type v7cbResponseRepo struct {
	repository.AIResponseRepository
}

func (r v7cbResponseRepo) Create(ctx context.Context, _ *entity.AIResponse) error {
	return ctx.Err()
}

func v7cbFixture() (*entity.Channel, *entity.Conversation, *entity.Contact, *entity.Bot) {
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", ContactID: "contact-1"}
	contact := &entity.Contact{ID: "contact-1", TenantID: "tenant-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1", CustomAPIKey: "sk-test"},
	}
	return ch, conv, contact, bot
}

type v7cbBlockingProvider struct {
	service.AIProvider
	started chan struct{}
}

func (p *v7cbBlockingProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *v7cbBlockingProvider) IsAvailable() bool           { return true }

func (p *v7cbBlockingProvider) Complete(ctx context.Context, _ *service.CompletionRequest) (*service.CompletionResponse, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

type v7cbFixedProvider struct {
	service.AIProvider
	resp *service.CompletionResponse
}

func (p *v7cbFixedProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *v7cbFixedProvider) IsAvailable() bool           { return true }

func (p *v7cbFixedProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return p.resp, nil
}

func TestBotResponseSendInput(t *testing.T) {
	req := &nats.BotResponseRequest{TenantID: "tenant-1", ConversationID: "conv-1", BotID: "bot-1"}
	atts := []*usecase.AttachmentInput{{Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/ai/x.png", Filename: "x.png", MimeType: "image/png", SizeBytes: 10}}

	t.Run("text_and_attachments", func(t *testing.T) {
		in, ok := botResponseSendInput(req, &usecase.GenerateAIResponseOutput{Response: "veja", Model: "m", Confidence: 0.9, Attachments: atts})
		require.True(t, ok)
		require.NotNil(t, in)
		assert.Equal(t, "tenant-1", in.TenantID)
		assert.Equal(t, "conv-1", in.ConversationID)
		assert.Equal(t, "bot-1", in.SenderID)
		assert.Equal(t, entity.SenderTypeBot, in.SenderType)
		assert.Equal(t, entity.ContentTypeText, in.ContentType)
		assert.Equal(t, "veja", in.Content)
		assert.Equal(t, atts, in.Attachments)
		assert.Equal(t, "m", in.Metadata["ai_model"])
		assert.Equal(t, "0.90", in.Metadata["ai_confidence"])
	})

	t.Run("attachments_only_first_valid_type", func(t *testing.T) {
		atts := []*usecase.AttachmentInput{nil, {Type: ""}, {Type: "document", URL: "https://api.test/api/v1/media/attachments/tenant-1/ai/d.pdf"}}
		in, ok := botResponseSendInput(req, &usecase.GenerateAIResponseOutput{Model: "m", Confidence: 0.4, Attachments: atts})
		require.True(t, ok)
		require.NotNil(t, in)
		assert.Equal(t, entity.ContentTypeDocument, in.ContentType)
		assert.Empty(t, in.Content)
		require.Len(t, in.Attachments, 1)
		assert.Same(t, atts[2], in.Attachments[0])
		assert.Equal(t, "m", in.Metadata["ai_model"])
		assert.Equal(t, "0.40", in.Metadata["ai_confidence"])
	})

	t.Run("not_sent", func(t *testing.T) {
		for _, result := range []*usecase.GenerateAIResponseOutput{
			nil,
			{Response: "x", ShouldEscalate: true, Attachments: atts},
			{Response: ""},
			{Response: "", Attachments: []*usecase.AttachmentInput{nil, {Type: ""}}},
		} {
			in, ok := botResponseSendInput(req, result)
			assert.False(t, ok)
			assert.Nil(t, in)
		}
	})
}

func TestBotResponseCallback_TotalDeadline(t *testing.T) {
	assert.Equal(t, 50*time.Second, botResponseTimeout)
	assert.Less(t, botResponseTimeout, 60*time.Second, "callback timeout must stay below the 60s JetStream AckWait")

	provider := &v7cbBlockingProvider{started: make(chan struct{}, 1)}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch, conv, _, bot := v7cbFixture()
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
		service.NewConversationContextService(v7cbContextRepo{}, nil), nil, testutil.NewMockProducer(),
		v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(&v7cbMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	callback := botResponseCallbackWithTimeout(uc, nil, 80*time.Millisecond)
	start := time.Now()
	err := callback(context.Background(), &nats.BotResponseRequest{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "x",
	})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), time.Second)
	select {
	case <-provider.started:
	default:
		t.Fatal("provider não foi chamado")
	}
}

func TestBotResponseCallback_SendsTextResponse(t *testing.T) {
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return &v7cbFixedProvider{resp: &service.CompletionResponse{Content: "veja", Model: "m", FinishReason: "stop", TokensUsed: 3}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch, conv, contact, bot := v7cbFixture()
	msgRepo := &v7cbMessageRepo{}
	producer := testutil.NewMockProducer()
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
		service.NewConversationContextService(v7cbContextRepo{}, nil), nil, producer,
		v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(msgRepo, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, v7cbConversationRepo{conv: conv}, v7cbChannelRepo{ch: ch}, v7cbContactRepo{contact: contact}, producer)

	err := botResponseCallback(uc, sendUC)(context.Background(), &nats.BotResponseRequest{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "oi",
	})
	require.NoError(t, err)
	require.Len(t, producer.OutboundMessages, 1)
	ob := producer.OutboundMessages[0]
	assert.Equal(t, "veja", ob.Content)
	assert.Equal(t, string(entity.ContentTypeText), ob.ContentType)
	assert.Equal(t, "m", ob.Metadata["ai_model"])
	assert.Equal(t, "0.85", ob.Metadata["ai_confidence"])
	msgRepo.mu.Lock()
	defer msgRepo.mu.Unlock()
	require.Len(t, msgRepo.created, 1)
	assert.Equal(t, "veja", msgRepo.created[0].Content)
	assert.Equal(t, entity.SenderTypeBot, msgRepo.created[0].SenderType)
}

func TestBotResponseCallback_DoesNotSendEscalatedOrEmpty(t *testing.T) {
	cases := []struct {
		name      string
		threshold float64
		resp      *service.CompletionResponse
	}{
		{"escalated", 0.5, &service.CompletionResponse{Content: "escalou", Model: "m", FinishReason: "content_filter", TokensUsed: 1}},
		{"empty", 0, &service.CompletionResponse{Model: "m", FinishReason: "stop", TokensUsed: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
				return &v7cbFixedProvider{resp: tc.resp}
			})
			t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

			ch, conv, _, bot := v7cbFixture()
			bot.Config.ConfidenceThreshold = tc.threshold
			uc := usecase.NewGenerateAIResponseUseCase(
				service.NewAIProviderFactory(), v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
				service.NewConversationContextService(v7cbContextRepo{}, nil), nil, testutil.NewMockProducer(),
				v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
			)
			require.NoError(t, uc.SetMultimodalDeps(&v7cbMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
			err := botResponseCallback(uc, nil)(context.Background(), &nats.BotResponseRequest{
				MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "oi",
			})
			require.NoError(t, err)
		})
	}
}

type v7cbBlockingCredentialStore struct {
	started  chan struct{}
	canceled chan struct{}
}

func (s *v7cbBlockingCredentialStore) GetGlobalCredential(ctx context.Context, _ entity.AIProviderType) (service.GlobalCredential, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		close(s.canceled)
		return service.GlobalCredential{}, ctx.Err()
	case <-time.After(2 * time.Second):
		return service.GlobalCredential{}, context.DeadlineExceeded
	}
}

func (s *v7cbBlockingCredentialStore) SetGlobalCredential(context.Context, entity.AIProviderType, string, string) error {
	return nil
}

func (s *v7cbBlockingCredentialStore) DeleteGlobalCredential(context.Context, entity.AIProviderType) error {
	return nil
}

func TestBotResponseCallback_CancelsCredentialResolution(t *testing.T) {
	store := &v7cbBlockingCredentialStore{started: make(chan struct{}, 1), canceled: make(chan struct{})}
	factory := service.NewAIProviderFactory()
	factory.SetCredentialStore(store)
	factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider {
		return &v7cbFixedProvider{resp: &service.CompletionResponse{Content: "não deve gerar", Model: "m"}}
	})

	ch, conv, _, bot := v7cbFixture()
	bot.Provider = entity.AIProviderOpenAI
	bot.Config.ProviderAPIKey = "sk-bot"
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
		service.NewConversationContextService(v7cbContextRepo{}, nil), nil, testutil.NewMockProducer(),
		v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(&v7cbMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))

	callback := botResponseCallbackWithTimeout(uc, nil, 80*time.Millisecond)
	start := time.Now()
	err := callback(context.Background(), &nats.BotResponseRequest{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "x",
	})
	require.Error(t, err)
	assert.Less(t, time.Since(start), time.Second)
	select {
	case <-store.started:
	default:
		t.Fatal("credential query was not reached")
	}
	select {
	case <-store.canceled:
	default:
		t.Fatal("credential query did not observe the callback timeout")
	}
}
