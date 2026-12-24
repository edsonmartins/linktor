package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mmSetupUnconfigured builds the use case as F0 wires it (no
// SetMultimodalDeps) while keeping the custom provider builder for the test
// provider.
func mmSetupUnconfigured(t *testing.T, provider *mmProvider) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo) {
	t.Helper()
	factory := service.NewAIProviderFactory()
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelType("webchat"), ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	respRepo := &mmResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, nil, respRepo,
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	return uc, respRepo
}

func TestGenerateAIResponse_OutputUnconfigured(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()

	t.Run("sem_setter_preserva_texto_sem_download", func(t *testing.T) {
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "remote.png", URL: srv.URL + "/out.png", SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "inline.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetupUnconfigured(t, p)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.Equal(t, "veja", out.Response)
		assert.Empty(t, out.Attachments)
		assert.Zero(t, atomic.LoadInt32(&hits), "sem wiring não pode haver GET de saída")
		require.NotNil(t, audit.last)
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})

	t.Run("storage_nil_zero_get_com_nota", func(t *testing.T) {
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "remote.png", URL: srv.URL + "/out.png", SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, nil, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.Empty(t, out.Attachments)
		assert.Contains(t, out.Response, "armazenamento de mídia indisponível")
		assert.Zero(t, atomic.LoadInt32(&hits), "storage ausente não pode baixar a mídia")
	})
}
