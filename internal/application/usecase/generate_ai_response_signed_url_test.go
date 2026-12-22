package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := storage.NewLocalClient(t.TempDir(), "/uploads/media")
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	p := &mmProvider{out: &service.CompletionResponse{Content: "", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, signer)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 1)
	durable := out.Attachments[0].URL
	assert.NotContains(t, durable, "?")
	signed := signer.SignURL(durable)
	assert.Contains(t, signed, "exp=")
	assert.Contains(t, signed, "sig=")
	assert.Empty(t, out.Response)
	key, ok := storage.MediaKeyFromURL(durable)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(key, "attachments/tenant-1/ai/"))

	h := handlers.NewMediaHandler(store, handlers.MediaAccess{Signer: signer, UnsignedUntil: time.Now().Add(-time.Hour)})
	router := gin.New()
	router.GET("/api/v1/media/*key", h.Serve)
	u, err := url.Parse(signed)
	require.NoError(t, err)
	serve := func(rawPath string) int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, rawPath, nil))
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, serve(u.RequestURI()))
	assert.Equal(t, http.StatusUnauthorized, serve(u.Path))
}
