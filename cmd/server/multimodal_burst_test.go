package main

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type v7burstProvider struct{ service.AIProvider }

func (*v7burstProvider) Name() entity.AIProviderType { return entity.AIProviderOpenAI }
func (*v7burstProvider) IsAvailable() bool           { return true }

func (*v7burstProvider) Complete(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{Content: req.Messages[len(req.Messages)-1].Content, Model: "m", FinishReason: "stop"}, nil
}

type v7burstMessageRepo struct {
	repository.MessageRepository
	convID string
}

func (r v7burstMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return r.convID, nil
}

func (r v7burstMessageRepo) FindByID(_ context.Context, id string) (*entity.Message, error) {
	return &entity.Message{ID: id, ConversationID: r.convID}, nil
}

type v7burstBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7burstBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) {
	return r.bot, nil
}

type v7burstChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7burstChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.ch, nil
}

type v7burstConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7burstConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type v7burstResponseRepo struct {
	repository.AIResponseRepository
}

func (v7burstResponseRepo) Create(context.Context, *entity.AIResponse) error { return nil }

type v7burstContextRepo struct {
	repository.ConversationContextRepository
	mu       sync.Mutex
	windows  map[string][]entity.ContextMessage
	updating chan string
	release  <-chan struct{}
}

func (r *v7burstContextRepo) FindByConversation(_ context.Context, id string) (*entity.ConversationContext, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &entity.ConversationContext{
		ID: "ctx-" + id, ConversationID: id,
		ContextWindow: append([]entity.ContextMessage(nil), r.windows[id]...),
	}, nil
}

func (r *v7burstContextRepo) Update(ctx context.Context, c *entity.ConversationContext) error {
	last := c.ContextWindow[len(c.ContextWindow)-1].Content
	r.updating <- last
	if last == "native-1" {
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.windows[c.ConversationID] = append([]entity.ContextMessage(nil), c.ContextWindow...)
	return nil
}

func TestGenerateAIResponse_IntegrationSameConversationBurst(t *testing.T) {
	endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL")
	if endpoint == "" {
		t.Skip("AI_MULTIMODAL_TEST_NATS_URL não definido")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := nats.NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)
	t.Cleanup(client.Close)
	ai := nats.NewAIConsumer(client)
	require.NoError(t, ai.EnsureStream(ctx))

	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFirst := func() { releaseOnce.Do(func() { close(release) }) }

	runID := uuid.NewString()
	tenant := "tenant-" + runID
	channelID := "ch-" + runID
	convID := "conv-" + runID
	ch := &entity.Channel{ID: channelID, TenantID: tenant, Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: convID, TenantID: tenant, ChannelID: channelID}
	bot := &entity.Bot{
		ID: "bot-" + runID, TenantID: tenant, Status: entity.BotStatusActive, Provider: entity.AIProviderOpenAI,
		Model: "m", Channels: []string{channelID},
		Config: entity.BotConfig{ConfidenceThreshold: 0.99, ContextWindowSize: 10},
	}
	repo := &v7burstContextRepo{
		windows:  map[string][]entity.ContextMessage{},
		updating: make(chan string, 4),
		release:  release,
	}
	factory := service.NewAIProviderFactory()
	factory.Register(&v7burstProvider{})
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, v7burstBotRepo{bot: bot}, v7burstResponseRepo{},
		service.NewConversationContextService(repo, nil), nil, testutil.NewMockProducer(),
		v7burstChannelRepo{ch: ch}, v7burstConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(v7burstMessageRepo{convID: convID}, nil, nil, egress.Policy{}, ""))

	subject := nats.SubjectBotResponse(tenant)
	t.Cleanup(func() {
		ai.Stop()
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelCleanup()
		stream, err := client.JetStream().Stream(cleanupCtx, nats.StreamAI)
		if err != nil {
			return
		}
		_ = stream.DeleteConsumer(cleanupCtx, nats.ConsumerAIResponder)
		_ = stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(subject))
	})

	done := make(chan error, 2)
	callback := botResponseCallback(uc, nil)
	require.NoError(t, ai.SubscribeBotResponse(ctx, func(deliveryCtx context.Context, req *nats.BotResponseRequest) error {
		err := callback(deliveryCtx, req)
		done <- err
		return err
	}))
	consumer, err := client.JetStream().Consumer(ctx, nats.StreamAI, nats.ConsumerAIResponder)
	require.NoError(t, err)

	producer := nats.NewProducer(client)
	publish := func(id string) {
		t.Helper()
		require.NoError(t, producer.PublishBotResponse(ctx, &nats.BotResponseRequest{
			TenantID: tenant, ChannelID: channelID, ConversationID: convID, MessageID: id, Content: id, BotID: bot.ID,
		}))
	}
	expectUpdate := func(want string) {
		t.Helper()
		select {
		case got := <-repo.updating:
			require.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	publish("native-1")
	expectUpdate("native-1")
	publish("native-2")
	// Confirm through JetStream that the second delivery is in-flight and
	// awaiting ACK while the first callback is still blocked on the release.
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.NumAckPending == 2 && info.NumPending == 0
	}, 5*time.Second, 20*time.Millisecond, "second delivery must be pending ACK while the first is blocked")
	select {
	case got := <-repo.updating:
		t.Fatalf("second response updated the context before the first finished: %s", got)
	default:
	}
	releaseFirst()
	expectUpdate("native-2")
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.NumAckPending == 0 && info.NumPending == 0 &&
			info.Delivered.Consumer >= 2 && info.AckFloor.Consumer == info.Delivered.Consumer
	}, 5*time.Second, 20*time.Millisecond)

	window, err := repo.FindByConversation(ctx, convID)
	require.NoError(t, err)
	require.Len(t, window.ContextWindow, 2)
	assert.Equal(t, "native-1", window.ContextWindow[0].Content)
	assert.Equal(t, "native-2", window.ContextWindow[1].Content)
}
