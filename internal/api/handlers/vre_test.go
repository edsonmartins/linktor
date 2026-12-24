package handlers_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

func TestVREHandler_RenderAndSendRejectsChannelOfAnotherTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := testutil.NewMockChannelRepository()
	ch := entity.NewChannel("tenant-2", entity.ChannelTypeWhatsApp, "b", "")
	ch.ID = "chan-b"
	repo.Channels[ch.ID] = ch

	producer := testutil.NewMockProducer()
	vre, err := service.NewVREService(&service.VREServiceConfig{TemplatesPath: t.TempDir(), ChromePoolSize: 1}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = vre.Close() })
	h := handlers.NewVREHandler(vre, producer, repo)

	router := gin.New()
	api := router.Group("/api/v1")
	api.Use(func(c *gin.Context) { c.Set(middleware.TenantIDKey, "tenant-1") })
	api.POST("/vre/render-and-send", h.RenderAndSend)

	body := `{"svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"10\" height=\"10\"></svg>","channel":"whatsapp","channel_id":"chan-b","send_to":"5511999999999","caption":"x"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/vre/render-and-send", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Empty(t, producer.OutboundMessages, "canal de outro tenant não pode ser publicado")
}
