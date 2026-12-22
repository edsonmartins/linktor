package openai

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/msgfy/linktor/internal/application/service"
)

func TestInlineMediaMIME(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\npngdata")
	wavBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt data")
	pdfBytes := []byte("%PDF-1.4\ninline-media-pdf\n")
	zipBytes := []byte("PK\x03\x04zipdata")
	undetectable := make([]byte, 32)

	cases := []struct {
		name string
		att  service.MediaAttachment
		data []byte
		want string
	}{
		{"declarado_caixa_parameters", service.MediaAttachment{MimeType: " Image/PNG; charset=binary "}, pngBytes, "image/png"},
		{"declarado_alias_mp3", service.MediaAttachment{MimeType: "AUDIO/MP3; charset=binary"}, nil, "audio/mpeg"},
		{"declarado_alias_x_wav", service.MediaAttachment{MimeType: "audio/x-wav"}, nil, "audio/wav"},
		{"declarado_alias_jpg", service.MediaAttachment{MimeType: "image/jpg"}, nil, "image/jpeg"},
		{"declarado_fora_whitelist", service.MediaAttachment{MimeType: "text/html; charset=utf-8"}, pngBytes, "text/html"},
		{"declarado_octet_stream_vence", service.MediaAttachment{MimeType: "application/octet-stream"}, pdfBytes, "application/octet-stream"},
		{"declarado_vence_deteccao", service.MediaAttachment{MimeType: "image/jpeg"}, pngBytes, "image/jpeg"},
		{"vazio_detecta_png", service.MediaAttachment{}, pngBytes, "image/png"},
		{"vazio_detecta_wav", service.MediaAttachment{}, wavBytes, "audio/wav"},
		{"vazio_detecta_pdf", service.MediaAttachment{}, pdfBytes, "application/pdf"},
		{"vazio_detecta_zip", service.MediaAttachment{}, zipBytes, "application/zip"},
		{"vazio_indetectavel", service.MediaAttachment{}, undetectable, "application/octet-stream"},
		{"vazio_sem_bytes", service.MediaAttachment{}, nil, "application/octet-stream"},
		{"espacos_detecta", service.MediaAttachment{MimeType: "   "}, wavBytes, "audio/wav"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveInlineMIME(tc.att, tc.data))
		})
	}
}

func TestInlineMediaDataURL(t *testing.T) {
	payload62 := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")

	cases := []struct {
		name     string
		mimeType string
		data     []byte
		want     string
	}{
		{"exata", "image/png", []byte("abc"), "data:image/png;base64,YWJj"},
		{"normaliza_mime", " Image/PNG; charset=binary ", []byte("abc"), "data:image/png;base64,YWJj"},
		{"alias_wav", "audio/x-wav", []byte("abc"), "data:audio/wav;base64,YWJj"},
		{"mime_vazio", "", []byte("abc"), "data:application/octet-stream;base64,YWJj"},
		{"mime_espacos", "   ", []byte("abc"), "data:application/octet-stream;base64,YWJj"},
		{"padding_62_bytes", "image/png", payload62, "data:image/png;base64,MDEyMzQ1Njc4OWFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inlineDataURL(tc.mimeType, tc.data)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "\n", "base64 padrão não pode ter quebras de linha")
			assert.NotContains(t, got, "\r", "base64 padrão não pode ter quebras de linha")
		})
	}
}

func TestInlineMediaAudioFormat(t *testing.T) {
	cases := []struct {
		name     string
		mimeType string
		want     string
	}{
		{"wav", "audio/wav", "wav"},
		{"x_wav", "audio/x-wav", "wav"},
		{"mpeg", "audio/mpeg", "mp3"},
		{"mp3", "audio/mp3", "mp3"},
		{"ogg", "audio/ogg", "ogg"},
		{"opus", "audio/opus", "opus"},
		{"mp4", "audio/mp4", "mp4"},
		{"webm", "audio/webm", "webm"},
		{"wav_caixa_parameters", "Audio/Wav; codecs=PCM", "wav"},
		{"vazio", "", "bin"},
		{"octet_stream", "application/octet-stream", "bin"},
		{"fora_audio", "image/png", "bin"},
		{"audio_sem_subtipo", "audio/", "bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, inlineAudioFormat(tc.mimeType))
		})
	}
}

func TestInlineMediaFilename(t *testing.T) {
	cases := []struct {
		name     string
		att      service.MediaAttachment
		mimeType string
		want     string
	}{
		{"sanitiza_path", service.MediaAttachment{Filename: "a/b.pdf"}, "application/pdf", "a_b.pdf"},
		{"sanitiza_aspas", service.MediaAttachment{Filename: `rel"atorio.pdf`}, "application/pdf", "rel_atorio.pdf"},
		{"sanitiza_controls", service.MediaAttachment{Filename: "a\r\nb.pdf"}, "application/pdf", "a__b.pdf"},
		{"sanitiza_apostrofo", service.MediaAttachment{Filename: "O'Brien.pdf"}, "application/pdf", "O_Brien.pdf"},
		{"nome_utilizavel", service.MediaAttachment{Filename: " foto.png "}, "image/png", "foto.png"},
		{"fallback_pdf", service.MediaAttachment{}, "application/pdf", "document.pdf"},
		{"fallback_pdf_normalizado", service.MediaAttachment{Filename: " .. "}, "Application/PDF; charset=binary", "document.pdf"},
		{"fallback_bin_octet_stream", service.MediaAttachment{}, "application/octet-stream", "document.bin"},
		{"fallback_bin_zip", service.MediaAttachment{Filename: "\r\n"}, "application/zip", "document.bin"},
		{"fallback_bin_mime_vazio", service.MediaAttachment{Filename: ""}, "", "document.bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inlineFilename(tc.att, tc.mimeType)
			assert.Equal(t, tc.want, got)
			for _, bad := range []string{"/", `\`, `"`, "'", "\r", "\n"} {
				assert.NotContains(t, got, bad, "filename não pode conter %q", bad)
			}
		})
	}
}
