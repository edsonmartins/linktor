package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateResponse_HTTPDeadlineContainsExecutePanic(t *testing.T) {
	const secret = "panic with private provider data"
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return dlProvider{complete: func(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
			if req.Messages[len(req.Messages)-1].Content == "panic" {
				panic(secret)
			}
			return &service.CompletionResponse{Content: "ok", Model: "m"}, nil
		}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	srv := dlServer(t, service.NewAIProviderFactory(), entity.AIProviderCustom, false)
	body := dlError(t, dlPost(t, srv, "panic"), http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred")
	assert.NotContains(t, body, secret)
	assert.NotContains(t, body, "goroutine")
	require.Equal(t, http.StatusOK, dlPost(t, srv, "next request").StatusCode)
}
