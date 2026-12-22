package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomProviderFactory_StyleRouting(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/responses":
			_, _ = w.Write([]byte(`{"model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok-responses"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
		default:
			_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok-chat"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
		}
	}))
	defer srv.Close()

	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider {
		return buildCustomAIProvider(bot, true)
	})
	defer service.SetCustomProviderBuilder(nil)

	factory := service.NewAIProviderFactory()
	bot := &entity.Bot{
		Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1", CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	svc := service.NewBotService(realHTTPBotRepo{bot: bot}, nil, nil, nil, factory, nil)

	resp, err := svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Equal(t, "ok-responses", resp.Content)

	// Legacy bot without custom_api_style stays on chat/completions.
	bot.Config.CustomAPIStyle = ""
	resp, err = svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Equal(t, "ok-chat", resp.Content)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"/v1/responses", "/v1/chat/completions"}, paths)
}
