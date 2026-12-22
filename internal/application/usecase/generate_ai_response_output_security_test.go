package usecase_test

import (
	"context"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputSecurityAndFilename(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	p := &mmProvider{out: &service.CompletionResponse{
		Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 1, Reason: "invalid_media"}},
		Attachments: []service.MediaAttachment{
			{MimeType: "image/png", Filename: "../../evil\r\nX-Injected: 1\".png", Data: []byte("<html><script>alert(1)</script></html>")},
			{MimeType: "image/svg+xml", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
			{MimeType: "image/png", Filename: "../evil\r\nX-Injected: 1\".png", Data: png},
		},
	}}
	store := newMMStore()
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 1)
	require.Len(t, store.snap().objects, 1)
	name := out.Attachments[0].Filename
	assert.NotContains(t, name, "\r")
	assert.NotContains(t, name, "\n")
	assert.NotContains(t, name, "\"")
	assert.NotContains(t, name, "/")
	assert.NotContains(t, name, "\\")
	assert.True(t, strings.HasSuffix(name, ".png"))
	assert.Contains(t, out.Response, "conteúdo ativo não permitido")
	assert.Contains(t, out.Response, "mídia inválida")

	t.Run("storage_nil", func(t *testing.T) {
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, nil, nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "armazenamento de mídia indisponível")
	})
	t.Run("upload_failure", func(t *testing.T) {
		st := newMMStore()
		st.fail = true
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, st, nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "falha ao salvar no armazenamento")
	})
	t.Run("invalid_output_url", func(t *testing.T) {
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", URL: "ftp://bad/x.png"}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, newMMStore(), nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "URL inválida")
	})
}
