package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type v7swMessageRepo struct{ repository.MessageRepository }

func (v7swMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func (v7swMessageRepo) FindByID(context.Context, string) (*entity.Message, error) {
	return &entity.Message{ID: "msg-1", ConversationID: "conv-1"}, nil
}

type v7swChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7swChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type v7swConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7swConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type v7swBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7swBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7swContextRepo struct {
	repository.ConversationContextRepository
}

func (v7swContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (v7swContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type v7swResponseRepo struct {
	repository.AIResponseRepository
}

func (v7swResponseRepo) Create(context.Context, *entity.AIResponse) error { return nil }

type v7swStore struct{}

func (v7swStore) Upload(_ context.Context, key string, _ []byte, _ string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (v7swStore) Delete(context.Context, string) error { return nil }
func (v7swStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (v7swStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

type v7swProvider struct{ service.AIProvider }

func (v7swProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (v7swProvider) IsAvailable() bool           { return true }
func (v7swProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{
		Content: "veja", Model: "m",
		Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\npngdata"), SizeBytes: 14}},
	}, nil
}

type v7swBlockingProvider struct {
	service.AIProvider
	release chan struct{}
	done    chan struct{}
}

func (p *v7swBlockingProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *v7swBlockingProvider) IsAvailable() bool           { return true }
func (p *v7swBlockingProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	<-p.release
	close(p.done)
	return nil, context.DeadlineExceeded
}

func v7swHandler(t *testing.T) *handlers.AIHandler {
	t.Helper()
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7swBotRepo{bot: bot}, v7swResponseRepo{},
		service.NewConversationContextService(v7swContextRepo{}, nil), nil, testutil.NewMockProducer(),
		v7swChannelRepo{ch: ch}, v7swConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(v7swMessageRepo{}, v7swStore{}, storage.NewMediaSigner("secret", "https://api.test", time.Hour), egress.Policy{AllowLocal: true}, "https://api.test"))
	return handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})
}

func v7swAuth(t *testing.T) (*service.AuthService, string) {
	t.Helper()
	userRepo := testutil.NewMockUserRepository()
	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.MinCost)
	require.NoError(t, err)
	user := &entity.User{
		ID: "user-1", TenantID: "tenant-1", Email: "admin@test.com",
		PasswordHash: string(hash), Name: "Admin", Role: entity.UserRoleAdmin, Status: entity.UserStatusActive,
	}
	userRepo.Users[user.ID] = user
	tenantRepo := testutil.NewMockTenantRepository()
	tenantRepo.Tenants["tenant-1"] = &entity.Tenant{ID: "tenant-1", Status: entity.TenantStatusActive}
	authService := service.NewAuthService(userRepo, &config.JWTConfig{
		Secret:          "test-secret-key-for-jwt-signing",
		AccessTokenTTL:  15,
		RefreshTokenTTL: 168,
		Issuer:          "linktor-test",
	}, tenantRepo)
	login, err := authService.Login(t.Context(), "admin@test.com", "password123")
	require.NoError(t, err)
	return authService, login.AccessToken
}

func v7swRouter(t *testing.T, h *handlers.AIHandler) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery())
	authService, token := v7swAuth(t)
	authMiddleware := middleware.NewAuthMiddleware(authService, nil)
	api := router.Group("/api/v1")
	protected := api.Group("")
	protected.Use(authMiddleware.Authenticate())
	// Production route registration (same function cmd/server/main.go calls),
	// including the ai:use scope gate on the protected group.
	registerAIRoutes(protected, authMiddleware, h, handlers.NewBotHandler(nil))
	return router, token
}

func TestNewHTTPServer_PreservesTimeoutsAndWrapsRouter(t *testing.T) {
	var sawDeadline bool
	router := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, sawDeadline = r.Context().Deadline()
	})
	srv := newHTTPServer("127.0.0.1:0", router)
	assert.Equal(t, 15*time.Second, srv.ReadTimeout)
	assert.Equal(t, 15*time.Second, srv.WriteTimeout)
	assert.Equal(t, 60*time.Second, srv.IdleTimeout)
	require.NotNil(t, srv.Handler)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/ai/generate-response", nil))
	assert.True(t, sawDeadline, "published AI generate path must enter WithAIGenerateWriteBudget")
}

func TestPublishedAIRoute_GenerateResponseAndNoAlias(t *testing.T) {
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return v7swProvider{} })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	h := v7swHandler(t)
	router, token := v7swRouter(t, h)
	srv := newHTTPServer("", router)
	ts := httptest.NewUnstartedServer(srv.Handler)
	ts.Start()
	t.Cleanup(ts.Close)

	const reqBody = `{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`
	do := func(path string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(reqBody))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := ts.Client().Do(req)
		require.NoError(t, err)
		return resp
	}
	resp := do("/api/v1/ai/generate-response")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var envelope struct {
		Data struct {
			Response    string `json:"response"`
			Attachments []struct {
				URL      string `json:"url"`
				MimeType string `json:"mime_type"`
			} `json:"attachments"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	assert.Equal(t, "veja", envelope.Data.Response)
	require.Len(t, envelope.Data.Attachments, 1)
	assert.Contains(t, envelope.Data.Attachments[0].URL, "sig=")
	assert.Contains(t, envelope.Data.Attachments[0].URL, "exp=")
	assert.Equal(t, "image/png", envelope.Data.Attachments[0].MimeType)

	alias := do("/api/v1/ai/generate")
	defer alias.Body.Close()
	assert.Equal(t, http.StatusNotFound, alias.StatusCode, "contract is aligned to the published route; no alias")
}

func TestHTTPGenerateResponse_TimeoutWritesWithinMargin(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	releaseProvider := func() { once.Do(func() { close(release) }) }
	provider := &v7swBlockingProvider{release: release, done: make(chan struct{})}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	h := v7swHandler(t)
	router, token := v7swRouter(t, h)
	srv := newHTTPServer("", router)
	ts := httptest.NewUnstartedServer(srv.Handler)
	ts.Config.WriteTimeout = time.Second
	ts.Config.ReadTimeout = 15 * time.Second
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(func() {
		releaseProvider()
		select {
		case <-provider.done:
		case <-time.After(2 * time.Second):
		}
	})

	client := ts.Client()
	client.Timeout = 3 * time.Second
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ai/generate-response", strings.NewReader(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	start := time.Now()
	resp, err := client.Do(req)
	require.NoError(t, err, "client must read the 502 before the server WriteTimeout")
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Less(t, time.Since(start), 2*time.Second)
	var envelope struct {
		Success bool `json:"success"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	require.NotNil(t, envelope.Error)
	assert.Equal(t, "BAD_GATEWAY", envelope.Error.Code)
	assert.Equal(t, "AI generation timed out or was canceled", envelope.Error.Message)
}
