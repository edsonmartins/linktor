package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// v6riServer serves one fixed status/body for any GET and counts arrivals, so
// a test can prove a URL was never fetched or was fetched exactly once.
type v6riServer struct {
	mu     sync.Mutex
	gets   int
	status int
	body   []byte
	srv    *httptest.Server
}

func newV6RIServer(status int, body []byte) *v6riServer {
	s := &v6riServer{status: status, body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.gets++
		s.mu.Unlock()
		if s.status != http.StatusOK {
			w.WriteHeader(s.status)
		}
		_, _ = w.Write(s.body)
	}))
	return s
}

func (s *v6riServer) close() { s.srv.Close() }

func (s *v6riServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func v6riProvider(baseURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6ri-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
}

func v6riCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6riPayload returns n deterministic bytes.
func v6riPayload(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return b
}

func v6riAtt(kind, mime, filename, url string, sizeBytes int64) service.MediaAttachment {
	return service.MediaAttachment{
		ID:        "v6ri_id_local",
		Type:      kind,
		MimeType:  mime,
		Filename:  filename,
		URL:       url,
		SizeBytes: sizeBytes,
	}
}

// v6riPartObject marshals the mapped part and decodes it as a JSON object:
// the contract is the wire JSON, never the concrete Go type (R2). Exact-map
// comparison also pins that inapplicable fields and local ids are omitted.
func v6riPartObject(t *testing.T, part any) map[string]any {
	t.Helper()
	require.NotNil(t, part, "deve haver parte")
	raw, err := json.Marshal(part)
	require.NoError(t, err, "parte deve serializar")
	var obj map[string]any
	require.NoError(t, json.Unmarshal(raw, &obj), "parte deve ser objeto JSON: %s", raw)
	return obj
}

// v6riDecodeDataURL strips prefix and decodes the canonical base64 payload.
func v6riDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

// TestV6ResponsesInput fixa a matriz inline do Responses (R4 -> A1): todo
// anexo é baixado uma vez via fetchAttachmentMedia e enviado inline como data
// URL — imagem em input_image.image_url, áudio em input_audio.audio_url com o
// MIME resolvido em format.type, qualquer outro tipo em input_file.file_data
// com filename seguro — com débito dos bytes reais e sem URL do Linktor nem
// file_url no wire. O teto codificado de áudio (media.ResponsesAudioMaxBytes,
// prefixo incluso) é mantido; falhas degradam com motivo fechado e débito
// zero.
func TestV6ResponsesInput(t *testing.T) {
	req := &service.CompletionRequest{
		Model: "v6ri-modelo",
		Messages: []service.Message{{
			Role:    "user",
			Content: "descreva o anexo",
		}},
	}

	pngPayload := []byte("\x89PNG\r\n\x1a\npngdata")
	wavPayload := []byte("RIFF\x24\x00\x00\x00WAVEfmt data")
	pdfPayload := []byte("%PDF-1.4\nresponses-pdf\n")
	zipPayload := []byte("PK\x03\x04zipdata")
	plainPayload := v6riPayload(64)
	undetectable := make([]byte, 32)

	t.Run("image_inline", func(t *testing.T) {
		cases := []struct {
			name     string
			declared string
			payload  []byte
			wantMIME string
		}{
			{"declared_normalized", "Image/PNG; charset=binary", plainPayload, "image/png"},
			{"declared_alias_jpg", "image/jpg", plainPayload, "image/jpeg"},
			{"empty_detects_png", "", pngPayload, "image/png"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, tc.payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt("image", tc.declared, "photo.png", srv.srv.URL+"/photo.png?sig=v6ri_signed", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(tc.payload), accepted, "imagem inline debita os bytes reais do GET")
				assert.Equal(t, 1, srv.count(), "um GET por imagem inline")

				prefix := "data:" + tc.wantMIME + ";base64,"
				obj := v6riPartObject(t, part)
				assert.Equal(t, map[string]any{
					"type":      "input_image",
					"image_url": prefix + base64.StdEncoding.EncodeToString(tc.payload),
				}, obj)
				assert.NotContains(t, obj, "file_url", "wire nunca emite file_url")
				imageURL, ok := obj["image_url"].(string)
				require.True(t, ok, "image_url deve ser string")
				assert.Equal(t, tc.payload, v6riDecodeDataURL(t, imageURL, prefix))
				raw, err := json.Marshal(part)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), att.URL, "wire nunca leva a URL do Linktor")
			})
		}
	})

	t.Run("file_inline", func(t *testing.T) {
		cases := []struct {
			name         string
			kind         string
			declared     string
			filename     string
			payload      []byte
			wantMIME     string
			wantFilename string
		}{
			{"pdf", "document", "application/pdf", "report final.pdf", pdfPayload, "application/pdf", "report final.pdf"},
			{"sanitized_name", "document", "application/pdf", "../a b;.pdf", pdfPayload, "application/pdf", media.SafeFilename("../a b;.pdf")},
			{"fallback_pdf", "document", "application/pdf", "", pdfPayload, "application/pdf", "document.pdf"},
			{"not_pdf_zip", "document", "application/zip", "archive.zip", zipPayload, "application/zip", "archive.zip"},
			{"fallback_bin", "document", "application/zip", "", zipPayload, "application/zip", "document.bin"},
			{"video_as_file", "video", "video/mp4", "clip.mp4", plainPayload, "video/mp4", "clip.mp4"},
			{"unknown_kind", "sticker", "", "", undetectable, "application/octet-stream", "document.bin"},
			{"empty_kind_pdf", "", "application/pdf", "doc.pdf", pdfPayload, "application/pdf", "doc.pdf"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, tc.payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt(tc.kind, tc.declared, tc.filename, srv.srv.URL+"/asset.dat?sig=v6ri_signed", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(tc.payload), accepted, "arquivo inline debita os bytes reais do GET")
				assert.Equal(t, 1, srv.count(), "um GET por arquivo inline")

				prefix := "data:" + tc.wantMIME + ";base64,"
				obj := v6riPartObject(t, part)
				assert.Equal(t, map[string]any{
					"type":      "input_file",
					"file_data": prefix + base64.StdEncoding.EncodeToString(tc.payload),
					"filename":  tc.wantFilename,
				}, obj)
				assert.NotContains(t, obj, "file_url", "input_file nunca leva file_url")
				fileData, ok := obj["file_data"].(string)
				require.True(t, ok, "file_data deve ser string")
				assert.Equal(t, tc.payload, v6riDecodeDataURL(t, fileData, prefix))
				raw, err := json.Marshal(part)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), att.URL, "wire nunca leva a URL do Linktor")
			})
		}
	})

	t.Run("audio_matrix", func(t *testing.T) {
		paddingPayload := v6riPayload(62) // 62 bytes exercita o padding do base64 padrão
		cases := []struct {
			name     string
			declared string
			payload  []byte
			want     string
		}{
			{"wav", "audio/wav", paddingPayload, "audio/wav"},
			{"x_wav", "audio/x-wav", paddingPayload, "audio/wav"},
			{"mpeg", "audio/mpeg", paddingPayload, "audio/mpeg"},
			{"mp3", "audio/mp3", paddingPayload, "audio/mpeg"},
			{"mp4", "audio/mp4", paddingPayload, "audio/mp4"},
			{"webm", "audio/webm", paddingPayload, "audio/webm"},
			{"ogg", "audio/ogg", paddingPayload, "audio/ogg"},
			{"wav_case_parameters", "Audio/Wav; codecs=PCM", paddingPayload, "audio/wav"},
			{"ogg_codecs_opus", "audio/ogg; codecs=opus", paddingPayload, "audio/ogg"},
			{"upper_mpeg", "AUDIO/MPEG", paddingPayload, "audio/mpeg"},
			{"opus_inline", "audio/opus", paddingPayload, "audio/opus"},
			{"aac_inline", "audio/aac", paddingPayload, "audio/aac"},
			{"empty_detects_wav", "", wavPayload, "audio/wav"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, tc.payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt("audio", tc.declared, "audio.dat", srv.srv.URL+"/audio.dat?sig=v6ri_signed", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(tc.payload), accepted, "áudio inline debita os bytes reais do GET")
				assert.Equal(t, 1, srv.count(), "um GET por áudio")

				prefix := "data:" + tc.want + ";base64,"
				obj := v6riPartObject(t, part)
				assert.Equal(t, map[string]any{
					"type":      "input_audio",
					"audio_url": prefix + base64.StdEncoding.EncodeToString(tc.payload),
					"format":    map[string]any{"type": tc.want},
				}, obj)
				assert.NotContains(t, obj, "file_url", "wire nunca emite file_url")
				audioURL, ok := obj["audio_url"].(string)
				require.True(t, ok, "audio_url deve ser string")
				assert.Equal(t, tc.payload, v6riDecodeDataURL(t, audioURL, prefix))
				raw, err := json.Marshal(part)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), att.URL, "wire nunca leva a URL do Linktor")
			})
		}
	})

	t.Run("audio_cap_50mib", func(t *testing.T) {
		const prefix = "data:audio/wav;base64,"
		maxRaw := 3 * ((media.ResponsesAudioMaxBytes - len(prefix)) / 4)

		// O teto vale sobre o URL codificado, prefixo incluso: maxRaw é o
		// maior bruto que cabe; +1 byte excede.
		require.LessOrEqual(t, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw), media.ResponsesAudioMaxBytes)
		require.Greater(t, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw+1), media.ResponsesAudioMaxBytes)
		assert.Equal(t, media.ResponsesAudioMaxBytes-2, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw),
			"maxRaw é o maior tamanho bruto que cabe")

		big := v6riPayload(maxRaw + 1)
		srvFits := newV6RIServer(http.StatusOK, big[:maxRaw])
		defer srvFits.close()
		srvOver := newV6RIServer(http.StatusOK, big)
		defer srvOver.close()
		p := v6riProvider(srvFits.srv.URL + "/v1/")

		// Tamanho desconhecido (SizeBytes=0): o veredito vem do comprimento
		// real depois do GET.
		attFits := v6riAtt("audio", "audio/wav", "audio.wav", srvFits.srv.URL+"/audio.wav", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, attFits, media.MaxMediaBytes)
		require.Empty(t, reason)
		assert.Equal(t, maxRaw, accepted)
		assert.Equal(t, 1, srvFits.count())
		obj := v6riPartObject(t, part)
		assert.Equal(t, "input_audio", obj["type"])
		assert.Equal(t, map[string]any{"type": "audio/wav"}, obj["format"])
		audioURL, ok := obj["audio_url"].(string)
		require.True(t, ok, "audio_url deve ser string")
		assert.True(t, strings.HasPrefix(audioURL, prefix), "prefixo data URL canônico: %q", audioURL)
		assert.LessOrEqual(t, len(audioURL), media.ResponsesAudioMaxBytes, "audio_url codificado cabe em 50 MiB")
		assert.Equal(t, big[:maxRaw], v6riDecodeDataURL(t, audioURL, prefix), "audio_url decodifica para os bytes do GET")

		part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req,
			v6riAtt("audio", "audio/wav", "audio.wav", srvOver.srv.URL+"/audio.wav", 0), media.MaxMediaBytes)
		assert.Nil(t, part, "+1 byte não produz parte")
		assert.Zero(t, accepted, "excesso não consome saldo")
		assert.Equal(t, "too_large", reason)
		assert.Equal(t, 1, srvOver.count(), "tamanho desconhecido exige o GET antes do veredito")

		// Tamanho declarado conhecido: dentro do limite bruto de 64 MiB, mas o
		// codificado (prefixo incluso) já excede 50 MiB — recusado antes do GET.
		for _, declared := range []int64{int64(maxRaw + 1), 40 << 20, int64(1) << 62} {
			srvDeclared := newV6RIServer(http.StatusOK, big)
			attDeclared := v6riAtt("audio", "audio/wav", "audio.wav", srvDeclared.srv.URL+"/audio.wav", declared)
			part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attDeclared, media.MaxMediaBytes)
			assert.Nil(t, part, "SizeBytes=%d não produz parte", declared)
			assert.Zero(t, accepted, "SizeBytes=%d não consome saldo", declared)
			assert.Equal(t, "too_large", reason, "SizeBytes=%d", declared)
			assert.Zero(t, srvDeclared.count(), "SizeBytes=%d é recusado antes do GET", declared)
			srvDeclared.close()
		}

		// MIME declarado vazio: a checagem pré-GET é conservadora (só o
		// SizeBytes bruto contra ResponsesAudioMaxBytes).
		srvEmptyOver := newV6RIServer(http.StatusOK, wavPayload)
		attEmptyOver := v6riAtt("audio", "", "audio.wav", srvEmptyOver.srv.URL+"/audio.wav", int64(media.ResponsesAudioMaxBytes)+1)
		emptyPart, emptyAccepted, emptyReason := p.mapResponsesAttachment(v6riCtx(t), req, attEmptyOver, media.MaxMediaBytes)
		assert.Nil(t, emptyPart, "MIME declarado vazio acima do teto bruto não produz parte")
		assert.Zero(t, emptyAccepted, "MIME declarado vazio acima do teto bruto não consome saldo")
		assert.Equal(t, "too_large", emptyReason)
		assert.Zero(t, srvEmptyOver.count(), "MIME declarado vazio acima do teto bruto é recusado antes do GET")
		srvEmptyOver.close()

		// MIME declarado vazio com SizeBytes abaixo do teto bruto: o GET
		// acontece e o veredito final usa o MIME detectado (audio/wav) e o
		// tamanho real.
		wavBig := append(append([]byte{}, wavPayload...), v6riPayload(maxRaw+1-len(wavPayload))...)
		srvWavOver := newV6RIServer(http.StatusOK, wavBig)
		defer srvWavOver.close()
		srvWavFits := newV6RIServer(http.StatusOK, wavBig[:maxRaw])
		defer srvWavFits.close()

		attWavOver := v6riAtt("audio", "", "audio.wav", srvWavOver.srv.URL+"/audio.wav", int64(maxRaw+1))
		part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attWavOver, media.MaxMediaBytes)
		assert.Nil(t, part, "+1 byte detectado não produz parte")
		assert.Zero(t, accepted, "excesso detectado não consome saldo")
		assert.Equal(t, "too_large", reason)
		assert.Equal(t, 1, srvWavOver.count(), "MIME declarado vazio exige o GET para o veredito exato")

		attWavFits := v6riAtt("audio", "", "audio.wav", srvWavFits.srv.URL+"/audio.wav", int64(maxRaw))
		part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attWavFits, media.MaxMediaBytes)
		require.Empty(t, reason)
		assert.Equal(t, maxRaw, accepted)
		assert.Equal(t, 1, srvWavFits.count())
		obj = v6riPartObject(t, part)
		assert.Equal(t, map[string]any{"type": "audio/wav"}, obj["format"])
		wavURL, ok := obj["audio_url"].(string)
		require.True(t, ok, "audio_url deve ser string")
		assert.True(t, strings.HasPrefix(wavURL, prefix), "prefixo usa o MIME detectado: %q", wavURL)
		assert.LessOrEqual(t, len(wavURL), media.ResponsesAudioMaxBytes)
		assert.Equal(t, wavBig[:maxRaw], v6riDecodeDataURL(t, wavURL, prefix))
	})

	t.Run("negatives", func(t *testing.T) {
		t.Run("invalid_url_no_get", func(t *testing.T) {
			for _, kind := range []string{"image", "document", "audio", "video"} {
				srv := newV6RIServer(http.StatusOK, pngPayload)
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt(kind, "image/png", "asset.png", srv.srv.URL+"/asset.png#frag", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				assert.Nil(t, part, kind)
				assert.Zero(t, accepted, kind)
				assert.Equal(t, "invalid_url", reason, kind)
				assert.Zero(t, srv.count(), "URL inválida é recusada antes do GET: %s", kind)
				srv.close()
			}
		})

		t.Run("empty_download", func(t *testing.T) {
			for _, kind := range []string{"image", "document", "audio"} {
				srv := newV6RIServer(http.StatusOK, nil)
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt(kind, "application/pdf", "asset.pdf", srv.srv.URL+"/asset.pdf", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				assert.Nil(t, part, kind)
				assert.Zero(t, accepted, kind)
				assert.Equal(t, "empty_download", reason, kind)
				assert.Equal(t, 1, srv.count(), kind)
				srv.close()
			}
		})

		t.Run("insufficient_balance", func(t *testing.T) {
			payload := v6riPayload(64)

			// Tamanho desconhecido: o tamanho real é conferido contra o saldo
			// depois do GET.
			srv := newV6RIServer(http.StatusOK, payload)
			defer srv.close()
			p := v6riProvider(srv.srv.URL + "/v1/")
			att := v6riAtt("image", "image/png", "photo.png", srv.srv.URL+"/photo.png", 0)
			part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, 10)
			assert.Nil(t, part)
			assert.Zero(t, accepted)
			assert.Equal(t, "too_large", reason)
			assert.Equal(t, 1, srv.count())

			// Tamanho declarado acima do saldo: recusado antes do GET.
			srvDeclared := newV6RIServer(http.StatusOK, payload)
			defer srvDeclared.close()
			attDeclared := v6riAtt("document", "application/pdf", "doc.pdf", srvDeclared.srv.URL+"/doc.pdf", 100)
			part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attDeclared, 10)
			assert.Nil(t, part)
			assert.Zero(t, accepted)
			assert.Equal(t, "too_large", reason)
			assert.Zero(t, srvDeclared.count(), "tamanho declarado acima do saldo é recusado antes do GET")
		})
	})
}
