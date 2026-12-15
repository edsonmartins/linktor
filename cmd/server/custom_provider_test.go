package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type realHTTPBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r realHTTPBotRepo) FindByID(context.Context, string) (*entity.Bot, error) {
	return r.bot, nil
}

func TestCustomProviderFactory_RealHTTP(t *testing.T) {
	const model = "modelo-1"
	headersCh := make(chan http.Header, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		var request struct{ Model string `json:"model"` }
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, model, request.Model)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":     "chatcmpl-1",
			"object": "chat.completion",
			"model":  model,
			"choices": []map[string]interface{}{{
				"index":         0,
				"message":       map[string]string{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	defer srv.Close()

	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider {
		return buildCustomAIProvider(bot, true)
	})
	defer service.SetCustomProviderBuilder(nil)

	factory := service.NewAIProviderFactory()
	bot := &entity.Bot{
		Provider: entity.AIProviderCustom,
		Model:    model,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1/",
			CustomAPIKey:  "sk-real",
		},
	}

	svc := service.NewBotService(realHTTPBotRepo{bot: bot}, nil, nil, nil, factory, nil)
	resp, err := svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	h := <-headersCh
	assert.Equal(t, "Bearer sk-real", h.Get("Authorization"))

	// Without a token the real HTTP request omits Authorization.
	bot.Config.CustomAPIKey = ""
	_, err = svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	h = <-headersCh
	_, ok := h["Authorization"]
	require.False(t, ok)
}