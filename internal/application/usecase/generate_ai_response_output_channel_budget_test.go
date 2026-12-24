package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputChannelBudget(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("channel_rejection_individual", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "ok.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 28)...), SizeBytes: 44},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		assert.Equal(t, "image", out.Attachments[0].Type)
		assert.Contains(t, out.Response, "não é suportado no canal Webchat")
		assert.Contains(t, out.Response, `[Anexo "no.wav" não enviado:`)
		require.Len(t, store.snap().objects, 1)
	})
	t.Run("first_remaining_budget_uses_final_body", func(t *testing.T) {
		store := newMMStore()
		full := make([]byte, 5<<20)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{
			Content: strings.Repeat("t", 1<<20), Model: "m",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
				{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
			},
		}}
		uc, _ := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		s := store.snap()
		require.Len(t, s.objects, 1)
		assert.Equal(t, "second.png", out.Attachments[0].Filename)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
		assert.Empty(t, s.deleted, "first was rejected before upload")
	})
	t.Run("late_budget_rejection_removes_uploaded_object", func(t *testing.T) {
		store := newMMStore()
		store.failAt = 2
		full := make([]byte, (5<<20)-10)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		s := store.snap()
		assert.Empty(t, out.Attachments)
		assert.Empty(t, s.objects)
		assert.GreaterOrEqual(t, len(s.deleted), 1)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
	})
	t.Run("aggregate_output_limit_skips_excess", func(t *testing.T) {
		store := newMMStore()
		first := make([]byte, 33<<20)
		copy(first, png)
		second := make([]byte, 32<<20)
		copy(second, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: first, SizeBytes: int64(len(first))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: second, SizeBytes: int64(len(second))},
		}}}
		uc, _ := mmSetup(t, "teams", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		assert.Equal(t, "first.png", out.Attachments[0].Filename)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: tamanho acima do limite no canal Teams.]`)
		assert.Len(t, store.snap().objects, 1)
	})
}

func TestGenerateAIResponse_OutputURLFetchRespectsRemainingBudget(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	big := make([]byte, media.MaxMediaBytes-len(png))
	copy(big, png)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(append(append([]byte(nil), png...), 'x'))
	}))
	defer srv.Close()
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "big.png", Data: big, SizeBytes: int64(len(big))},
		{Type: "image", MimeType: "image/png", Filename: "remote.png", URL: srv.URL + "/a.png", SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "small.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "remote2.png", URL: srv.URL + "/b.png", SizeBytes: int64(len(png))},
	}}}
	uc, _ := mmSetup(t, "teams", &mmMessageRepo{}, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 2)
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits), "sem orçamento restante a URL não é buscada")
	assert.Contains(t, out.Response, `[Anexo "remote.png" não enviado: tamanho acima do limite no canal Teams.]`)
	assert.Contains(t, out.Response, `[Anexo "remote2.png" não enviado: tamanho acima do limite no canal Teams.]`)
}
