package mediamap

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

var (
	preparePNG = []byte("\x89PNG\r\n\x1a\nprepare-png")
	prepareWAV = []byte("RIFF\x18\x00\x00\x00WAVEprepare")
)

func prepareTestServer(t *testing.T, payloads map[string][]byte) (string, func() int) {
	t.Helper()
	var mu sync.Mutex
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		body, ok := payloads[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() int {
		mu.Lock()
		defer mu.Unlock()
		return gets
	}
}

func prepareAtt(base, path, kind, mime, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: kind, MimeType: mime, Filename: name, URL: base + path}
}

func TestSupportsPredicates(t *testing.T) {
	t.Run("all", func(t *testing.T) {
		for _, k := range []string{"image", "audio", "video", "document", ""} {
			for _, m := range []string{"", "image/png", "application/pdf", "text/html", "video/mp4"} {
				assert.True(t, SupportsAll(k, m))
			}
		}
	})
	t.Run("anthropic", func(t *testing.T) {
		for _, m := range []string{"image/jpeg", "image/png", "image/gif", "image/webp"} {
			assert.True(t, SupportsAnthropic("image", m), m)
		}
		for _, tc := range [][2]string{
			{"image", "image/bmp"}, {"image", "image/svg+xml"}, {"image", ""},
			{"document", "application/pdf"}, {"document", "text/plain"},
			{"audio", "audio/wav"}, {"video", "video/mp4"}, {"", "image/png"}, {"", ""},
		} {
			want := tc[0] == "document" && tc[1] == "application/pdf"
			assert.Equal(t, want, SupportsAnthropic(tc[0], tc[1]), "%v", tc)
		}
	})
	t.Run("ollama", func(t *testing.T) {
		assert.True(t, SupportsOllama("image", "image/png"))
		assert.True(t, SupportsOllama("image", ""))
		assert.False(t, SupportsOllama("audio", "audio/wav"))
		assert.False(t, SupportsOllama("document", "application/pdf"))
		assert.False(t, SupportsOllama("video", "video/mp4"))
		assert.False(t, SupportsOllama("", ""))
	})
}

func TestPrepareChatMessageOrderAndBudget(t *testing.T) {
	pngA := []byte("\x89PNG\r\n\x1a\nprepare-a")
	pngB := []byte("\x89PNG\r\n\x1a\nprepare-b")
	base, gets := prepareTestServer(t, map[string][]byte{
		"/a.png": pngA,
		"/b.png": pngB,
		"/c.wav": prepareWAV,
	})
	req := &service.CompletionRequest{}
	atts := []service.MediaAttachment{
		prepareAtt(base, "/a.png", "image", "image/png", "a.png"),
		prepareAtt(base, "/b.png", "image", "image/png", "b.png"),
		prepareAtt(base, "/c.wav", "audio", "audio/wav", "c.wav"),
	}
	budget := NewBudget()
	require.Equal(t, media.MaxMediaBytes, budget.Remaining)
	prepared, err := PrepareChatMessage(context.Background(), req, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll)
	require.NoError(t, err)
	assert.Equal(t, 3, gets())
	require.Len(t, prepared.Sent, 3)
	assert.Equal(t, "a.png", prepared.Sent[0].Filename)
	assert.Equal(t, "b.png", prepared.Sent[1].Filename)
	assert.Equal(t, "c.wav", prepared.Sent[2].Filename)
	debit := len(pngA) + len(pngB) + len(prepareWAV)
	assert.Equal(t, media.MaxMediaBytes-debit, budget.Remaining)
	assert.Equal(t, budget.Remaining, prepared.Remaining)
	require.Len(t, prepared.Parts, 3, "PrepareChatMessage devolve somente partes de mídia")
	assert.Equal(t, "image_url", prepared.Parts[0].Type)
	assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngA), prepared.Parts[0].ImageURL.URL)
	assert.Equal(t, "image_url", prepared.Parts[1].Type)
	assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngB), prepared.Parts[1].ImageURL.URL)
	assert.Equal(t, "input_audio", prepared.Parts[2].Type)
	assert.Equal(t, base64.StdEncoding.EncodeToString(prepareWAV), prepared.Parts[2].InputAudio.Data)
	assert.Equal(t, "wav", prepared.Parts[2].InputAudio.Format)
	assert.Empty(t, prepared.Notes)

	content := ChatContentParts("olha", prepared.Notes, prepared.Parts)
	require.Len(t, content, 4, "parte text primeiro, depois as partes de mídia em ordem")
	assert.Equal(t, "text", content[0].Type)
	assert.Equal(t, "olha", content[0].Text)
	assert.Equal(t, "image_url", content[1].Type)
	assert.Equal(t, "image_url", content[2].Type)
	assert.Equal(t, "input_audio", content[3].Type)
	assert.Len(t, ChatContentParts("", nil, prepared.Parts), 3, "sem texto/notas não há parte text")
}

func TestPrepareChatMessageSemTexto(t *testing.T) {
	base, _ := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	atts := []service.MediaAttachment{prepareAtt(base, "/a.png", "image", "image/png", "a.png")}
	prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{}, atts, NewBudget(), egress.Policy{AllowLocal: true}, SupportsAll)
	require.NoError(t, err)
	require.Len(t, prepared.Parts, 1)
	assert.Equal(t, "image_url", prepared.Parts[0].Type)
	assert.Len(t, ChatContentParts("", nil, prepared.Parts), 1, "sem texto/notas não há parte text")
}

func TestPrepareSupportsFalseSemGet(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.wav": prepareWAV, "/b.png": preparePNG})
	supports := func(kind, mime string) bool { return kind == "image" && mime == "image/png" }
	atts := []service.MediaAttachment{
		prepareAtt(base, "/a.wav", "audio", "audio/wav", "a.wav"),
		prepareAtt(base, "/b.png", "image", "image/png", "b.png"),
	}
	budget := NewBudget()
	prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, supports)
	require.NoError(t, err)
	assert.Equal(t, 1, gets(), "só a imagem suportada pode ir ao GET")
	require.Len(t, prepared.Sent, 1)
	require.Len(t, prepared.Notes, 1)
	assert.Contains(t, prepared.Notes[0], "tipo não suportado pelo provedor")
	assert.Equal(t, media.MaxMediaBytes-len(preparePNG), budget.Remaining)
	require.Len(t, prepared.Parts, 1)
	assert.Equal(t, "image_url", prepared.Parts[0].Type)
	content := ChatContentParts("oi", prepared.Notes, prepared.Parts)
	require.Len(t, content, 2)
	assert.Equal(t, "text", content[0].Type)
	assert.Contains(t, content[0].Text, "tipo não suportado pelo provedor")
	assert.Equal(t, "image_url", content[1].Type)
}

func TestPrepareDegradacaoESaldo(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "i.png", URL: "ftp://example.invalid/i.png"}
	tooLarge := prepareAtt(base, "/a.png", "image", "image/png", "grande.png")
	tooLarge.SizeBytes = media.MaxMediaBytes + 1
	overBudget := prepareAtt(base, "/a.png", "image", "image/png", "a.png")
	atts := []service.MediaAttachment{invalid, tooLarge, overBudget}
	budget := &Budget{Remaining: len(preparePNG) - 1}
	prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll)
	require.NoError(t, err)
	assert.Equal(t, 1, gets(), "URL inválida e SizeBytes acima do teto não fazem GET; só o anexo acima do saldo baixa")
	assert.Empty(t, prepared.Sent)
	assert.Empty(t, prepared.Parts, "nenhuma parte de mídia sobrevive")
	require.Len(t, prepared.Notes, 3)
	assert.Contains(t, prepared.Notes[0], "URL inválida")
	assert.Contains(t, prepared.Notes[1], "tamanho acima do limite")
	assert.Contains(t, prepared.Notes[2], "tamanho acima do limite")
	assert.Equal(t, len(preparePNG)-1, budget.Remaining, "nada é debitado em degradação")
	content := ChatContentParts("olha", prepared.Notes, prepared.Parts)
	require.Len(t, content, 1, "só a parte text com o texto + notas")
	assert.Equal(t, "text", content[0].Type)
	assert.Contains(t, content[0].Text, "URL inválida")
}

func TestPrepareCancellation(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	atts := []service.MediaAttachment{prepareAtt(base, "/a.png", "image", "image/png", "a.png")}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	budget := NewBudget()
	prepared, err := PrepareChatMessage(ctx, &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, prepared.Parts)
	assert.Empty(t, prepared.Notes)
	assert.Empty(t, prepared.Sent)
	assert.Zero(t, gets())
	assert.Equal(t, media.MaxMediaBytes, budget.Remaining)

	base2, gets2 := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG, "/b.png": preparePNG})
	atts2 := []service.MediaAttachment{
		prepareAtt(base2, "/a.png", "image", "image/png", "a.png"),
		prepareAtt(base2, "/b.png", "image", "image/png", "b.png"),
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	budget2 := NewBudget()
	prepared2, err := Prepare(ctx2, &service.CompletionRequest{}, atts2, budget2, egress.Policy{AllowLocal: true}, SupportsAll,
		func(att service.MediaAttachment, data []byte, mime string) (string, int, string) {
			cancel2()
			return "p", len(data), ""
		})
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, prepared2.Parts)
	assert.Empty(t, prepared2.Notes)
	assert.Equal(t, 1, gets2(), "o anexo seguinte não pode ser buscado após o cancelamento")
	assert.Equal(t, media.MaxMediaBytes, budget2.Remaining)
}

func TestPrepareGenericBuilderReason(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG, "/b.png": preparePNG})
	atts := []service.MediaAttachment{
		prepareAtt(base, "/a.png", "image", "image/png", "a.png"),
		prepareAtt(base, "/b.png", "image", "image/png", "b.png"),
	}
	budget := NewBudget()
	prepared, err := Prepare(context.Background(), &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll,
		func(att service.MediaAttachment, data []byte, mime string) (string, int, string) {
			if att.Filename == "b.png" {
				return "", 0, ReasonProviderRejected
			}
			return base64.StdEncoding.EncodeToString(data), len(data), ""
		})
	require.NoError(t, err)
	assert.Equal(t, 2, gets())
	require.Len(t, prepared.Parts, 1)
	require.Len(t, prepared.Sent, 1)
	assert.Equal(t, "a.png", prepared.Sent[0].Filename)
	require.Len(t, prepared.Notes, 1)
	assert.Contains(t, prepared.Notes[0], "o provedor rejeitou")
	assert.Equal(t, media.MaxMediaBytes-len(preparePNG), budget.Remaining)
}

func TestRetryAttachmentNote(t *testing.T) {
	signed := "https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf?exp=1700000000&sig=deadbeef"
	assert.Equal(t,
		`[Anexo image "a_b.png" retirado nesta tentativa somente texto.]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "image", Filename: "a/b.png"}))
	assert.Equal(t,
		`[Anexo desconhecido "anexo" retirado nesta tentativa somente texto.]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "sticker", Filename: ""}))
	assert.Equal(t,
		`[Anexo document "arquivo.pdf" retirado nesta tentativa somente texto. Disponível para download em: `+signed+`]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "document", Filename: "arquivo.pdf", URL: signed}))
	assert.NotContains(t,
		RetryAttachmentNote(service.MediaAttachment{Type: "document", Filename: "arquivo.pdf", URL: signed}), "\n",
		"nota continua em uma linha")
	for _, raw := range []string{
		"",
		"https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf",
		"https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf?exp=1700000000",
		"https://api.test/api/v1/media/attachments/tenant-1/arquivo.pdf?sig=deadbeef",
		"https://cdn.example/arquivo.pdf?exp=1700000000&sig=deadbeef",
		"data:application/pdf;base64,AAAA",
	} {
		assert.Equal(t,
			`[Anexo document "arquivo.pdf" retirado nesta tentativa somente texto.]`,
			RetryAttachmentNote(service.MediaAttachment{Type: "document", Filename: "arquivo.pdf", URL: raw}), raw)
	}
}

// TestPrepareChatMessagePartSelection pins the Chat part matrix through
// PrepareChatMessage: image as an image_url data URL with the resolved MIME,
// audio as input_audio with pure standard base64 and format, and any other
// kind as a file data URL with the resolved filename.
func TestPrepareChatMessagePartSelection(t *testing.T) {
	opaque := make([]byte, 32)
	cases := []struct {
		name     string
		kind     string
		mime     string
		filename string
		payload  []byte
		wantType string
		wantMIME string
		wantName string
		wantFmt  string
	}{
		{"image_declared_alias", "image", "image/jpg", "foto.png", preparePNG, "image_url", "image/jpeg", "", ""},
		{"image_empty_mime_detects_png", "image", "", "foto.png", preparePNG, "image_url", "image/png", "", ""},
		{"audio_wav", "audio", "audio/wav", "audio.bin", prepareWAV, "input_audio", "audio/wav", "", "wav"},
		{"audio_empty_mime_detects_wav", "audio", "", "audio.bin", prepareWAV, "input_audio", "audio/wav", "", "wav"},
		{"file_pdf_sanitized_name", "document", "application/pdf", "rel/a'b.pdf", []byte("%PDF-1.4\nprepare-pdf\n"), "file", "application/pdf", "rel_a_b.pdf", ""},
		{"file_pdf_fallback_name", "document", "application/pdf", "", []byte("%PDF-1.4\nprepare-pdf\n"), "file", "application/pdf", "document.pdf", ""},
		{"file_zip_non_pdf", "document", "application/zip", "arquivo.zip", []byte("PK\x03\x04prepare-zip"), "file", "application/zip", "arquivo.zip", ""},
		{"file_zip_empty_mime_detects_zip", "document", "", "arquivo.zip", []byte("PK\x03\x04prepare-zip"), "file", "application/zip", "arquivo.zip", ""},
		{"file_video", "video", "video/mp4", "clip.mp4", []byte("\x00\x00\x00\x18ftypisomprepare"), "file", "video/mp4", "clip.mp4", ""},
		{"file_unknown_type_sticker", "sticker", "image/png", "fig/ura.png", preparePNG, "file", "image/png", "fig_ura.png", ""},
		{"file_unknown_type_fallback", "sticker", "", "", opaque, "file", "application/octet-stream", "document.bin", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base, gets := prepareTestServer(t, map[string][]byte{"/asset": tc.payload})
			att := prepareAtt(base, "/asset", tc.kind, tc.mime, tc.filename)
			budget := NewBudget()
			prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{},
				[]service.MediaAttachment{att}, budget, egress.Policy{AllowLocal: true}, SupportsAll)
			require.NoError(t, err)
			assert.Equal(t, 1, gets(), "um GET por anexo")
			assert.Empty(t, prepared.Notes)
			require.Len(t, prepared.Parts, 1)
			require.Len(t, prepared.Sent, 1)
			assert.Equal(t, media.MaxMediaBytes-len(tc.payload), budget.Remaining, "debita o tamanho real baixado")
			part := prepared.Parts[0]
			assert.Equal(t, tc.wantType, part.Type)
			switch tc.wantType {
			case "image_url":
				assert.Equal(t, "data:"+tc.wantMIME+";base64,"+base64.StdEncoding.EncodeToString(tc.payload), part.ImageURL.URL)
			case "input_audio":
				assert.Equal(t, base64.StdEncoding.EncodeToString(tc.payload), part.InputAudio.Data)
				assert.Equal(t, tc.wantFmt, part.InputAudio.Format)
			case "file":
				assert.Equal(t, "data:"+tc.wantMIME+";base64,"+base64.StdEncoding.EncodeToString(tc.payload), part.File.FileData)
				assert.Equal(t, tc.wantName, part.File.Filename)
			}
		})
	}
}
