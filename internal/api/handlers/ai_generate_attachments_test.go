package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAIHandler_GenerateResponse_ExposesAttachments(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return hgaProvider{} })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	store := &hgaStore{}
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	respRepo := &hgaResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), hgaBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(hgaContextRepo{}, nil), nil, testutil.NewMockProducer(),
		hgaChannelRepo{ch: ch}, hgaConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(hgaMessageRepo{}, store, signer, egress.Policy{AllowLocal: true}, "https://api.test"))
	const durable = "https://api.test/api/v1/media/attachments/tenant-1/ai/test.png"
	original := &usecase.GenerateAIResponseOutput{Attachments: []*usecase.AttachmentInput{{URL: durable}}}
	projection := uc.HTTPOutput(original)
	require.Len(t, projection.Attachments, 1)
	assert.Contains(t, projection.Attachments[0].URL, "sig=")
	assert.Equal(t, durable, original.Attachments[0].URL, "HTTP projection must not mutate the durable result")
	h := handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})

	router := gin.New()
	api := router.Group("/api/v1")
	// Test stand-in for the auth middleware: sets the tenant key the handler reads.
	api.Use(func(c *gin.Context) { c.Set(middleware.TenantIDKey, "tenant-1") })
	ai := api.Group("/ai")
	// Real published route: cmd/server/main.go:1248,1545,1556.
	ai.POST("/generate-response", h.GenerateResponse)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	post := func(body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/ai/generate-response", bytes.NewBufferString(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		return resp
	}

	resp := post(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var envelope struct {
		Data struct {
			Response    string `json:"response"`
			Attachments []struct {
				Type      string `json:"type"`
				URL       string `json:"url"`
				Filename  string `json:"filename"`
				MimeType  string `json:"mime_type"`
				SizeBytes int64  `json:"size_bytes"`
				Data      string `json:"data"`
			} `json:"attachments"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	assert.Equal(t, "veja", envelope.Data.Response)
	require.Len(t, envelope.Data.Attachments, 1)
	att := envelope.Data.Attachments[0]
	assert.Equal(t, "image", att.Type)
	assert.Contains(t, att.URL, "sig=")
	assert.Contains(t, att.URL, "exp=")
	assert.Equal(t, "image/png", att.MimeType)
	assert.Equal(t, int64(15), att.SizeBytes)
	assert.True(t, strings.Contains(att.URL, "/api/v1/media/attachments/tenant-1/ai/"))
	assert.True(t, strings.HasPrefix(att.Filename, "image-1"))
	assert.Empty(t, att.Data)
	// The stored result keeps the durable unsigned URL; only the HTTP copy is signed.
	require.NotNil(t, respRepo.lastResponse(), "audit must record the stored output attachments")
	refs, ok := respRepo.lastResponse().Prompt["output_attachments"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, refs, 1)
	assert.NotContains(t, refs[0]["url"], "sig=")
	assert.Equal(t, "image-1.png", refs[0]["filename"])

	empty := post(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":""}`)
	defer empty.Body.Close()
	assert.Equal(t, http.StatusBadRequest, empty.StatusCode)
}
