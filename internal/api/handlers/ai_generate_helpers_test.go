package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type hgaResponseRepo struct {
	repository.AIResponseRepository
	mu   sync.Mutex
	last *entity.AIResponse
}

func (r *hgaResponseRepo) Create(ctx context.Context, resp *entity.AIResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	r.last = resp
	r.mu.Unlock()
	return nil
}

func (r *hgaResponseRepo) lastResponse() *entity.AIResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

type hgaBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r hgaBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type hgaMessageRepo struct{ repository.MessageRepository }

func (hgaMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func (hgaMessageRepo) FindByID(_ context.Context, id string) (*entity.Message, error) {
	return &entity.Message{ID: id, ConversationID: "conv-1"}, nil
}

type hgaChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r hgaChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type hgaConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r hgaConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type hgaContextRepo struct {
	repository.ConversationContextRepository
}

func (hgaContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (hgaContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type hgaStore struct {
	data []byte
	key  string
}

func (s *hgaStore) Upload(_ context.Context, key string, data []byte, _ string) (string, error) {
	s.key = key
	s.data = append([]byte(nil), data...)
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *hgaStore) Delete(context.Context, string) error { return nil }
func (s *hgaStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *hgaStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

type hgaProvider struct{ service.AIProvider }

func (hgaProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (hgaProvider) IsAvailable() bool           { return true }
func (hgaProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{
		Content: "veja", Model: "m",
		Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\npngdata"), SizeBytes: 14}},
	}, nil
}

type dlProvider struct {
	service.AIProvider
	complete func(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error)
}

func (dlProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (dlProvider) IsAvailable() bool           { return true }
func (p dlProvider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	return p.complete(ctx, req)
}

type dlSlowBody struct {
	io.ReadCloser
	delay func()
	once  sync.Once
}

func (b *dlSlowBody) Read(p []byte) (int, error) {
	b.once.Do(b.delay)
	return b.ReadCloser.Read(p)
}

func dlServer(t *testing.T, factory *service.AIProviderFactory, kind entity.AIProviderType, slowBind bool) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: kind,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, hgaBotRepo{bot: bot}, &hgaResponseRepo{},
		service.NewConversationContextService(hgaContextRepo{}, nil), nil, testutil.NewMockProducer(),
		hgaChannelRepo{ch: ch}, hgaConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(hgaMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	h := handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})

	router := gin.New()
	router.Use(gin.Recovery())
	api := router.Group("/api/v1")
	api.Use(func(c *gin.Context) {
		c.Set(middleware.TenantIDKey, "tenant-1")
		if slowBind {
			c.Request.Body = &dlSlowBody{ReadCloser: c.Request.Body, delay: func() {
				// Leave ~200 ms out of the initial 800 ms generation budget.
				time.Sleep(600 * time.Millisecond)
			}}
		}
	})
	api.POST("/ai/generate-response", h.GenerateResponse)
	srv := httptest.NewUnstartedServer(handlers.WithAIGenerateWriteBudget(router))
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	srv.Client().Timeout = 3 * time.Second
	t.Cleanup(srv.Close)
	return srv
}

func dlPost(t *testing.T, srv *httptest.Server, content string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"message_id": "msg-1", "conversation_id": "conv-1", "channel_id": "ch-1", "content": content,
	})
	require.NoError(t, err)
	resp, err := srv.Client().Post(srv.URL+"/api/v1/ai/generate-response", "application/json", bytes.NewReader(body))
	require.NoError(t, err, "the client must receive an HTTP response before WriteTimeout")
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func dlError(t *testing.T, resp *http.Response, status int, code, message string) string {
	t.Helper()
	require.Equal(t, status, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var envelope handlers.Response
	require.NoError(t, json.Unmarshal(body, &envelope))
	require.NotNil(t, envelope.Error)
	assert.False(t, envelope.Success)
	assert.Equal(t, code, envelope.Error.Code)
	assert.Equal(t, message, envelope.Error.Message)
	return string(body)
}

// dlBlockingCredentialStore mimics a dependency that ignores ctx, blocking
// past request cancellation so pending-slot accounting can be exercised.
type dlBlockingCredentialStore struct {
	block   chan struct{}
	entered chan struct{}
}

func (s *dlBlockingCredentialStore) GetGlobalCredential(context.Context, entity.AIProviderType) (service.GlobalCredential, error) {
	select {
	case s.entered <- struct{}{}:
	case <-s.block:
		return service.GlobalCredential{}, errors.New("store unavailable")
	}
	<-s.block
	return service.GlobalCredential{}, errors.New("store unavailable")
}
func (s *dlBlockingCredentialStore) SetGlobalCredential(context.Context, entity.AIProviderType, string, string) error {
	return nil
}
func (s *dlBlockingCredentialStore) DeleteGlobalCredential(context.Context, entity.AIProviderType) error {
	return nil
}
